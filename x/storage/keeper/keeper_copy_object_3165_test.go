package keeper_test

import (
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/golang/mock/gomock"

	"github.com/bnb-chain/greenfield/testutil/sample"
	gnfdtypes "github.com/bnb-chain/greenfield/types"
	"github.com/bnb-chain/greenfield/types/common"
	"github.com/bnb-chain/greenfield/types/resource"
	paymenttypes "github.com/bnb-chain/greenfield/x/payment/types"
	permtypes "github.com/bnb-chain/greenfield/x/permission/types"
	sptypes "github.com/bnb-chain/greenfield/x/sp/types"
	"github.com/bnb-chain/greenfield/x/storage/types"
	vgtypes "github.com/bnb-chain/greenfield/x/virtualgroup/types"
)

func (s *TestSuite) TestCopyObjectDestinationAuthorization() {
	const payloadSize uint64 = 100
	for _, tc := range []struct {
		name             string
		payloadSize      uint64
		ownsDestination  bool
		nameExists       bool
		destinationQuota uint64
		wantErr          error
	}{
		{name: "public-bucket-requires-write-permission-for-empty-object", wantErr: types.ErrAccessDenied},
		{name: "public-bucket-requires-write-permission-for-nonempty-object", payloadSize: payloadSize, wantErr: types.ErrAccessDenied},
		{name: "unauthorized-caller-cannot-discover-existing-name", payloadSize: payloadSize, nameExists: true, wantErr: types.ErrAccessDenied},
		{name: "owner-cannot-overwrite-existing-name", payloadSize: payloadSize, ownsDestination: true, nameExists: true, wantErr: types.ErrObjectAlreadyExists},
		{name: "owner-may-copy-to-new-name", payloadSize: payloadSize, ownsDestination: true},
		{name: "create-grant-charges-payload-to-quota", payloadSize: payloadSize, destinationQuota: payloadSize + 10},
		{name: "create-grant-with-insufficient-quota-is-rejected", payloadSize: payloadSize, destinationQuota: payloadSize - 1, wantErr: types.ErrAccessDenied},
	} {
		s.Run(tc.name, func() {
			s.SetupTest()
			ctx := s.ctxWithUpgrades(upgradetypes.Serengeti, gnfdtypes.CopyObjectAuthorizationUpgrade).
				WithMultiStore(s.ctx.MultiStore()).
				WithBlockTime(s.ctx.BlockTime().Add(time.Second)).
				WithTxBytes([]byte{1})
			operator, destinationOwner := sample.RandAccAddress(), sample.RandAccAddress()
			if tc.ownsDestination {
				destinationOwner = operator
			}
			src := &types.BucketInfo{Id: sdk.NewUint(10), BucketName: "source-bucket", Owner: operator.String()}
			dst := &types.BucketInfo{
				Id: sdk.NewUint(11), BucketName: "target-bucket", Owner: destinationOwner.String(), PaymentAddress: destinationOwner.String(),
				BucketStatus: types.BUCKET_STATUS_CREATED, Visibility: types.VISIBILITY_TYPE_PUBLIC_READ,
			}
			s.storageKeeper.StoreBucketInfo(ctx, src)
			s.storageKeeper.StoreBucketInfo(ctx, dst)
			source := &types.ObjectInfo{
				Id: sdk.NewUint(100), BucketName: src.BucketName, ObjectName: "original", Owner: operator.String(),
				PayloadSize: tc.payloadSize, ObjectStatus: types.OBJECT_STATUS_SEALED,
			}
			s.storageKeeper.StoreObjectInfo(ctx, source)
			const dstName = "copy"
			var existing *types.ObjectInfo
			if tc.nameExists {
				existing = &types.ObjectInfo{
					Id: sdk.NewUint(200), BucketName: dst.BucketName, ObjectName: dstName, Owner: destinationOwner.String(),
					PayloadSize: 200, ObjectStatus: types.OBJECT_STATUS_SEALED, Visibility: types.VISIBILITY_TYPE_PRIVATE,
				}
				s.storageKeeper.StoreObjectInfo(ctx, existing)
			}
			family := &vgtypes.GlobalVirtualGroupFamily{Id: dst.GlobalVirtualGroupFamilyId, PrimarySpId: 1}
			provider := &sptypes.StorageProvider{Id: family.PrimarySpId, Status: sptypes.STATUS_IN_SERVICE}
			familyLookup := s.virtualGroupKeeper.EXPECT().GetGVGFamily(gomock.Any(), family.Id).Return(family, true)
			providerLookup := s.spKeeper.EXPECT().MustGetStorageProvider(gomock.Any(), provider.Id).Return(provider)
			if tc.wantErr != nil {
				familyLookup.MaxTimes(1)
				providerLookup.MaxTimes(1)
			}
			if !tc.ownsDestination {
				if tc.destinationQuota == 0 {
					s.permissionKeeper.EXPECT().GetPolicyForAccount(gomock.Any(), dst.Id, resource.RESOURCE_TYPE_BUCKET, operator).Return(nil, false)
					s.permissionKeeper.EXPECT().GetPolicyGroupForResource(gomock.Any(), dst.Id, resource.RESOURCE_TYPE_BUCKET).Return(nil, false)
				} else {
					policy := &permtypes.Policy{Statements: []*permtypes.Statement{{
						Effect: permtypes.EFFECT_ALLOW, Actions: []permtypes.ActionType{permtypes.ACTION_CREATE_OBJECT},
						LimitSize: &common.UInt64Value{Value: tc.destinationQuota},
					}}}
					s.permissionKeeper.EXPECT().GetPolicyForAccount(gomock.Any(), dst.Id, resource.RESOURCE_TYPE_BUCKET, operator).Return(policy, true)
					if tc.wantErr == nil {
						s.permissionKeeper.EXPECT().PutPolicy(gomock.Any(), gomock.Any()).DoAndReturn(func(_ sdk.Context, updated *permtypes.Policy) (sdk.Uint, error) {
							s.Require().Equal(tc.destinationQuota-tc.payloadSize, updated.Statements[0].LimitSize.Value)
							return sdk.NewUint(1), nil
						})
					}
				}
			}
			if tc.wantErr == nil {
				s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), gomock.Any()).Return(sptypes.GlobalSpStorePrice{
					ReadPrice: sdk.NewDec(1), PrimaryStorePrice: sdk.NewDec(2), SecondaryStorePrice: sdk.NewDec(1),
				}, nil)
				s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), gomock.Any()).Return(paymenttypes.VersionedParams{
					ReserveTime: 10000, ValidatorTaxRate: sdk.NewDec(1),
				}, nil)
				s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), gomock.Any()).DoAndReturn(
					func(_ sdk.Context, change *paymenttypes.StreamRecordChange) (*paymenttypes.StreamRecord, error) {
						s.Require().Equal(destinationOwner, change.Addr)
						s.Require().True(change.LockBalanceChange.IsPositive())
						return &paymenttypes.StreamRecord{StaticBalance: sdk.NewInt(100)}, nil
					},
				)
			}

			eventCount := len(ctx.EventManager().Events())
			id, err := s.storageKeeper.CopyObject(ctx, operator, src.BucketName, source.ObjectName, dst.BucketName, dstName, types.CopyObjectOptions{})
			if tc.wantErr == nil {
				s.Require().NoError(err)
				stored, found := s.storageKeeper.GetObjectInfo(ctx, dst.BucketName, dstName)
				s.Require().True(found)
				s.Require().Equal(id, stored.Id)
				s.Require().Equal(tc.payloadSize, stored.PayloadSize)
				return
			}

			s.Require().ErrorIs(err, tc.wantErr)
			s.Require().True(id.IsZero())
			s.Require().Len(ctx.EventManager().Events(), eventCount)
			// No payment calls are expected on rejected copies. The index and sequence are unchanged.
			stored, found := s.storageKeeper.GetObjectInfo(ctx, dst.BucketName, dstName)
			if existing == nil {
				s.Require().False(found)
			} else {
				s.Require().True(found)
				s.Require().Equal(existing, stored)
				byID, foundByID := s.storageKeeper.GetObjectInfoById(ctx, existing.Id)
				s.Require().True(foundByID)
				s.Require().Equal(existing, byID)
			}
			s.Require().Equal(sdk.NewUint(1), s.storageKeeper.GenNextObjectID(ctx))
		})
	}
}
