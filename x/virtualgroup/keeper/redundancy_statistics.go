package keeper

import (
	"sort"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/bnb-chain/greenfield/x/virtualgroup/types"
)

func hasPrimarySecondaryOverlap(gvg *types.GlobalVirtualGroup) bool {
	for _, id := range gvg.SecondarySpIds {
		if id == gvg.PrimarySpId {
			return true
		}
	}
	return false
}

// RebuildGVGRoleStatistics derives role counters from live GVGs at the coordinated
// upgrade. It also clears records for SPs whose last role has already disappeared.
// SecondaryCount counts slots, while redundancy counts each GVG only once.
func (k Keeper) RebuildGVGRoleStatistics(ctx sdk.Context) {
	store := ctx.KVStore(k.storeKey)
	stats := make(map[uint32]*types.GVGStatisticsWithinSP)
	iterator := sdk.KVStorePrefixIterator(store, types.GVGStatisticsWithinSPKey)
	for ; iterator.Valid(); iterator.Next() {
		var stat types.GVGStatisticsWithinSP
		k.cdc.MustUnmarshal(iterator.Value(), &stat)
		stat.PrimaryCount = 0
		stat.SecondaryCount = 0
		stat.BreakRedundancyReqmtGvgCount = 0
		stats[stat.StorageProviderId] = &stat
	}
	iterator.Close()

	getStat := func(id uint32) *types.GVGStatisticsWithinSP {
		if stats[id] == nil {
			stats[id] = &types.GVGStatisticsWithinSP{StorageProviderId: id}
		}
		return stats[id]
	}
	iterator = sdk.KVStorePrefixIterator(store, types.GVGKey)
	for ; iterator.Valid(); iterator.Next() {
		var gvg types.GlobalVirtualGroup
		k.cdc.MustUnmarshal(iterator.Value(), &gvg)
		primary := getStat(gvg.PrimarySpId)
		primary.PrimaryCount++
		if hasPrimarySecondaryOverlap(&gvg) {
			primary.BreakRedundancyReqmtGvgCount++
		}
		for _, id := range gvg.SecondarySpIds {
			getStat(id).SecondaryCount++
		}
	}
	iterator.Close()

	// Never write to the store in map iteration order.
	ids := make([]uint32, 0, len(stats))
	for id := range stats {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		k.SetGVGStatisticsWithSP(ctx, stats[id])
	}
}
