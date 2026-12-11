package keeper

import (
	"testing"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"

	"github.com/bnb-chain/greenfield/types/resource"
	"github.com/bnb-chain/greenfield/x/storage/types"
)

func newGVGReferenceTestKeeper(t *testing.T) (*Keeper, sdk.Context, *types.MockPermissionKeeper) {
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	transientKey := storetypes.NewTransientStoreKey(types.TStoreKey)
	ctx := testutil.DefaultContextWithDB(t, storeKey, transientKey).Ctx
	permissionKeeper := types.NewMockPermissionKeeper(gomock.NewController(t))
	k := NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), storeKey, transientKey,
		nil, nil, nil, permissionKeeper, nil, nil, "")
	return k, ctx, permissionKeeper
}

func requireGVGReference(t *testing.T, k *Keeper, ctx sdk.Context, gvgID uint32, want bool) {
	t.Helper()
	found, err := k.HasGVGReferences(ctx, gvgID)
	require.NoError(t, err)
	require.Equal(t, want, found, "GVG %d", gvgID)
}

func activatedGVGReferenceContext(ctx sdk.Context) sdk.Context {
	return sdk.NewContext(ctx.MultiStore(), ctx.BlockHeader(), false,
		func(_ sdk.Context, name string) bool { return name == types.GVGReferenceIndexUpgrade }, ctx.Logger())
}

func TestGVGReferenceIndexBackfillsExistingBuckets(t *testing.T) {
	k, ctx, _ := newGVGReferenceTestKeeper(t)
	legacyBucketID := math.NewUintFromString("18446744073709551616")
	legacyInfo := &types.InternalBucketInfo{
		TotalChargeSize: 1024,
		LocalVirtualGroups: []*types.LocalVirtualGroup{
			{Id: 1, GlobalVirtualGroupId: 7, StoredSize: 0, TotalChargeSize: 1024},
			{Id: 2, GlobalVirtualGroupId: 8},
		},
	}
	store := ctx.KVStore(k.storeKey)
	store.Set(types.GetInternalBucketInfoKey(math.NewUint(1)), k.cdc.MustMarshal(&types.InternalBucketInfo{}))
	store.Set(types.GetInternalBucketInfoKey(legacyBucketID), k.cdc.MustMarshal(legacyInfo))

	requireGVGReference(t, k, ctx, 7, false)
	activatedCtx := activatedGVGReferenceContext(ctx)
	_, err := k.HasGVGReferences(activatedCtx, 7)
	require.Error(t, err)

	require.NoError(t, k.MigrateGVGReferenceIndex(activatedCtx))
	require.NoError(t, k.MigrateGVGReferenceIndex(activatedCtx))
	requireGVGReference(t, k, activatedCtx, 7, true)
	requireGVGReference(t, k, ctx, 7, false)
	requireGVGReference(t, k, activatedCtx, 8, true)
	requireGVGReference(t, k, activatedCtx, 9, false)

	k.SetInternalBucketInfo(activatedCtx, legacyBucketID, &types.InternalBucketInfo{})
	requireGVGReference(t, k, activatedCtx, 7, false)
	requireGVGReference(t, k, activatedCtx, 8, false)
}

func TestGVGReferenceIndexFollowsRebindingAndBucketDeletion(t *testing.T) {
	k, ctx, permissionKeeper := newGVGReferenceTestKeeper(t)
	ctx = activatedGVGReferenceContext(ctx)
	require.NoError(t, k.MigrateGVGReferenceIndex(ctx))

	firstBucketID := math.NewUint(1)
	first := &types.InternalBucketInfo{LocalVirtualGroups: []*types.LocalVirtualGroup{
		{Id: 1, GlobalVirtualGroupId: 7},
		{Id: 2, GlobalVirtualGroupId: 7},
	}}
	k.SetInternalBucketInfo(ctx, firstBucketID, first)
	requireGVGReference(t, k, ctx, 7, true)

	first.LocalVirtualGroups[0].GlobalVirtualGroupId = 8
	k.SetInternalBucketInfo(ctx, firstBucketID, first)
	requireGVGReference(t, k, ctx, 7, true)
	requireGVGReference(t, k, ctx, 8, true)

	second := &types.BucketInfo{Id: math.NewUint(2), BucketName: "second"}
	k.SetBucketInfo(ctx, second)
	k.SetInternalBucketInfo(ctx, second.Id, &types.InternalBucketInfo{LocalVirtualGroups: []*types.LocalVirtualGroup{
		{Id: 1, GlobalVirtualGroupId: 7},
	}})

	first.LocalVirtualGroups[1].GlobalVirtualGroupId = 8
	k.SetInternalBucketInfo(ctx, firstBucketID, first)
	requireGVGReference(t, k, ctx, 7, true)

	permissionKeeper.EXPECT().ExistAccountPolicyForResource(gomock.Any(), resource.RESOURCE_TYPE_BUCKET, second.Id).Return(false)
	permissionKeeper.EXPECT().ExistGroupPolicyForResource(gomock.Any(), resource.RESOURCE_TYPE_BUCKET, second.Id).Return(false)
	require.NoError(t, k.doDeleteBucket(ctx, sdk.AccAddress(make([]byte, 20)), second))

	_, found := k.GetInternalBucketInfo(ctx, second.Id)
	require.False(t, found)
	requireGVGReference(t, k, ctx, 7, false)
	requireGVGReference(t, k, ctx, 8, true)
}

func TestGVGReferenceIndexBackfillIsAtomic(t *testing.T) {
	k, ctx, _ := newGVGReferenceTestKeeper(t)
	ctx = activatedGVGReferenceContext(ctx)
	store := ctx.KVStore(k.storeKey)
	k.SetInternalBucketInfo(ctx, math.NewUint(1), &types.InternalBucketInfo{
		LocalVirtualGroups: []*types.LocalVirtualGroup{{Id: 1, GlobalVirtualGroupId: 7}},
	})
	invalidKey := types.GetInternalBucketInfoKey(math.NewUint(2))
	store.Set(invalidKey, []byte{0xff})

	require.Error(t, k.MigrateGVGReferenceIndex(ctx))
	require.False(t, store.Has(types.GVGReferenceIndexReadyKey))
	iter := sdk.KVStorePrefixIterator(store, types.GetGVGReferencePrefix(7))
	require.False(t, iter.Valid())
	require.NoError(t, iter.Close())

	store.Delete(invalidKey)
	require.NoError(t, k.MigrateGVGReferenceIndex(ctx))
	requireGVGReference(t, k, ctx, 7, true)
}
