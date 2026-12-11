package keeper_test

import (
	"encoding/binary"
	"time"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/golang/mock/gomock"

	"github.com/bnb-chain/greenfield/testutil/sample"
	paymenttypes "github.com/bnb-chain/greenfield/x/payment/types"
	sptypes "github.com/bnb-chain/greenfield/x/sp/types"
	"github.com/bnb-chain/greenfield/x/storage/keeper"
	"github.com/bnb-chain/greenfield/x/storage/types"
	vgtypes "github.com/bnb-chain/greenfield/x/virtualgroup/types"
)

func (s *TestSuite) TestEndBlockQuarantinesBucketWithUnreconciledCharges() {
	header := s.ctx.BlockHeader()
	header.ChainID = upgradetypes.MainnetChainID
	header.Height = 1
	ctx := sdk.NewContext(s.ctx.MultiStore(), header, false, func(_ sdk.Context, name string) bool {
		switch name {
		case upgradetypes.Serengeti, upgradetypes.Erdos, upgradetypes.Pawnee, types.DiscontinuedBucketAccountingUpgrade:
			return true
		default:
			return false
		}
	}, s.ctx.Logger())
	params := types.DefaultParams()
	params.DiscontinueDeletionMax = 2
	s.Require().NoError(s.storageKeeper.SetParams(ctx, params))
	ctx = ctx.WithBlockTime(ctx.BlockTime().Add(2 * time.Second))

	provider := &sptypes.StorageProvider{Id: 1, OperatorAddress: sample.RandAccAddress().String()}
	family := &vgtypes.GlobalVirtualGroupFamily{Id: 1, PrimarySpId: provider.Id}
	s.virtualGroupKeeper.EXPECT().GetGVGFamily(gomock.Any(), family.Id).Return(family, true).Times(2)
	s.spKeeper.EXPECT().MustGetStorageProvider(gomock.Any(), provider.Id).Return(provider).Times(2)
	s.permissionKeeper.EXPECT().ExistAccountPolicyForResource(gomock.Any(), gomock.Any(), gomock.Any()).Return(false).Times(2)
	s.permissionKeeper.EXPECT().ExistGroupPolicyForResource(gomock.Any(), gomock.Any(), gomock.Any()).Return(false).Times(2)

	affected := &types.BucketInfo{
		Id: sdkmath.NewUint(1), BucketName: "pending-accounting-repair", BucketStatus: types.BUCKET_STATUS_DISCONTINUED,
		GlobalVirtualGroupFamilyId: family.Id, PaymentAddress: sample.RandAccAddress().String(),
	}
	healthy := &types.BucketInfo{
		Id: sdkmath.NewUint(2), BucketName: "ready-for-deletion", BucketStatus: types.BUCKET_STATUS_DISCONTINUED,
		GlobalVirtualGroupFamilyId: family.Id, PaymentAddress: sample.RandAccAddress().String(),
	}
	s.storageKeeper.StoreBucketInfo(ctx, affected)
	s.storageKeeper.StoreBucketInfo(ctx, healthy)
	s.storageKeeper.SetInternalBucketInfo(ctx, affected.Id, &types.InternalBucketInfo{TotalChargeSize: 15})
	s.storageKeeper.SetInternalBucketInfo(ctx, healthy.Id, &types.InternalBucketInfo{})

	pending := &types.ObjectInfo{
		Id: sdkmath.NewUint(1), BucketName: affected.BucketName, ObjectName: "pending-object",
		PayloadSize: 50, CreateAt: ctx.BlockTime().Unix() - 1, ObjectStatus: types.OBJECT_STATUS_CREATED,
	}
	s.storageKeeper.StoreObjectInfo(ctx, pending)
	s.storageKeeper.IncreaseLockedObjectCount(ctx, affected.Id)

	price := sptypes.GlobalSpStorePrice{PrimaryStorePrice: sdk.OneDec(), SecondaryStorePrice: sdk.OneDec()}
	s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), pending.CreateAt).Return(price, nil)
	s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), pending.CreateAt).
		Return(paymenttypes.DefaultParams().VersionedParams, nil)
	paymentWriteKey := []byte{0xfa}
	s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), gomock.Any()).DoAndReturn(
		func(deleteCtx sdk.Context, _ *paymenttypes.StreamRecordChange) (*paymenttypes.StreamRecord, error) {
			deleteCtx.KVStore(s.storeKey).Set(paymentWriteKey, []byte{1})
			return nil, nil
		},
	)

	// Seed the maintenance queue directly to exercise processing of existing ledger data.
	store := ctx.KVStore(s.storeKey)
	due := ctx.BlockTime().Unix()
	dueKey := types.GetDiscontinueBucketIdsKey(due)
	store.Set(dueKey, s.cdc.MustMarshal(&types.Ids{Id: []types.Uint{affected.Id, healthy.Id}}))
	keeper.EndBlocker(ctx, *s.storageKeeper)

	quarantineKey := types.GetQuarantinedDiscontinueBucketKey(affected.Id)
	dueTime := store.Get(quarantineKey)
	s.Require().Len(dueTime, 8)
	s.Require().Equal(uint64(due), binary.BigEndian.Uint64(dueTime))
	s.Require().False(store.Has(paymentWriteKey))
	s.Require().Empty(ctx.EventManager().Events())
	_, found := s.storageKeeper.GetBucketInfoById(ctx, affected.Id)
	s.Require().True(found)
	_, found = s.storageKeeper.GetObjectInfo(ctx, affected.BucketName, pending.ObjectName)
	s.Require().True(found)
	s.Require().Equal(uint64(1), s.storageKeeper.GetLockedObjectCount(ctx, affected.Id))
	s.Require().Equal(uint64(15), s.storageKeeper.MustGetInternalBucketInfo(ctx, affected.Id).TotalChargeSize)

	var queued types.Ids
	s.cdc.MustUnmarshal(store.Get(dueKey), &queued)
	s.Require().Equal([]types.Uint{healthy.Id}, queued.Id)
	keeper.EndBlocker(ctx.WithBlockHeight(2), *s.storageKeeper)

	_, found = s.storageKeeper.GetBucketInfoById(ctx, healthy.Id)
	s.Require().False(found)
	s.Require().False(store.Has(dueKey))
	s.Require().True(store.Has(quarantineKey))
	s.Require().Len(ctx.EventManager().Events(), 2)
}
