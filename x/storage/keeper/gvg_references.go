package keeper

import (
	"fmt"
	"slices"

	storetypes "github.com/cosmos/cosmos-sdk/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/bnb-chain/greenfield/x/storage/types"
)

// HasGVGReferences reports whether any persisted LVG still points to gvgID
// once index-based deletion checks have been activated.
func (k Keeper) HasGVGReferences(ctx sdk.Context, gvgID uint32) (bool, error) {
	if !ctx.IsUpgraded(types.GVGReferenceIndexUpgrade) {
		return false, nil
	}
	store := ctx.KVStore(k.storeKey)
	if !store.Has(types.GVGReferenceIndexReadyKey) {
		return false, types.ErrVirtualGroupOperateFailed.Wrap("GVG reference index is not initialized")
	}

	iter := sdk.KVStorePrefixIterator(store, types.GetGVGReferencePrefix(gvgID))
	defer iter.Close()
	return iter.Valid(), nil
}

// MigrateGVGReferenceIndex builds the index from all existing internal bucket
// records. The ready marker and the index become visible together.
func (k Keeper) MigrateGVGReferenceIndex(ctx sdk.Context) error {
	if ctx.KVStore(k.storeKey).Has(types.GVGReferenceIndexReadyKey) {
		return nil
	}
	cacheCtx, commit := ctx.CacheContext()
	store := cacheCtx.KVStore(k.storeKey)
	if err := k.backfillGVGReferences(store); err != nil {
		return err
	}
	store.Set(types.GVGReferenceIndexReadyKey, []byte{1})
	commit()
	return nil
}

func (k Keeper) backfillGVGReferences(store storetypes.KVStore) error {
	iter := sdk.KVStorePrefixIterator(store, types.InternalBucketInfoPrefix)
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		var info types.InternalBucketInfo
		if err := k.cdc.Unmarshal(iter.Value(), &info); err != nil {
			return fmt.Errorf("decode internal bucket info at key %x: %w", iter.Key(), err)
		}
		bucketKey := iter.Key()[len(types.InternalBucketInfoPrefix):]
		updateGVGReferences(store, bucketKey, nil, &info)
	}
	return nil
}

// Store one entry per bucket and GVG. Rebinding can leave more than one LVG in
// a bucket pointing to the same GVG, so only changes in membership are written.
func updateGVGReferences(store storetypes.KVStore, bucketKey []byte, previous, current *types.InternalBucketInfo) {
	before := referencedGVGIDs(previous)
	after := referencedGVGIDs(current)
	var changed []uint32
	for id := range before {
		if _, kept := after[id]; !kept {
			changed = append(changed, id)
		}
	}
	for id := range after {
		if _, kept := before[id]; !kept {
			changed = append(changed, id)
		}
	}
	slices.Sort(changed)
	for _, id := range changed {
		key := append(types.GetGVGReferencePrefix(id), bucketKey...)
		if _, added := after[id]; added {
			store.Set(key, []byte{1})
		} else {
			store.Delete(key)
		}
	}
}

func referencedGVGIDs(info *types.InternalBucketInfo) map[uint32]struct{} {
	if info == nil || len(info.LocalVirtualGroups) == 0 {
		return nil
	}
	ids := make(map[uint32]struct{}, len(info.LocalVirtualGroups))
	for _, lvg := range info.LocalVirtualGroups {
		ids[lvg.GlobalVirtualGroupId] = struct{}{}
	}
	return ids
}
