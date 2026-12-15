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

func (s *TestSuite) TestCopyObjectDestination3456() {
	for _, name := range []string{"unauthorized", "existing-created", "existing-sealed", "self-copy", "owner-new", "grantee-new", "quota-exceeded"} {
		s.Run(name, func() {
			s.SetupTest()
			ctx := s.ctxWithUpgrades(upgradetypes.Serengeti, gnfdtypes.CopyObjectAuthorizationUpgrade).
				WithMultiStore(s.ctx.MultiStore()).
				WithBlockTime(s.ctx.BlockTime().Add(time.Second))
			operator := sample.RandAccAddress()
			owner := sample.RandAccAddress()
			if name == "owner-new" || name == "existing-created" || name == "existing-sealed" {
				owner = operator
			}
			src := &types.BucketInfo{Id: sdk.NewUint(10), Owner: operator.String(), BucketName: "source-bucket"}
			dst := &types.BucketInfo{Id: sdk.NewUint(11), Owner: owner.String(), BucketName: "target-bucket", PaymentAddress: owner.String()}
			s.storageKeeper.StoreBucketInfo(ctx, src)
			s.storageKeeper.StoreBucketInfo(ctx, dst)
			source := &types.ObjectInfo{Id: sdk.NewUint(100), Owner: operator.String(), BucketName: src.BucketName,
				ObjectName: "source", PayloadSize: 100, ObjectStatus: types.OBJECT_STATUS_SEALED}
			s.storageKeeper.StoreObjectInfo(ctx, source)
			dstName := "target"
			var existing *types.ObjectInfo
			if name == "existing-created" || name == "existing-sealed" {
				status := types.OBJECT_STATUS_CREATED
				if name == "existing-sealed" {
					status = types.OBJECT_STATUS_SEALED
				}
				existing = &types.ObjectInfo{Id: sdk.NewUint(200), Owner: owner.String(), BucketName: dst.BucketName,
					ObjectName: dstName, PayloadSize: 200, ObjectStatus: status}
				s.storageKeeper.StoreObjectInfo(ctx, existing)
			}
			if name == "self-copy" {
				dst, dstName, existing = src, source.ObjectName, source
			}
			s.virtualGroupKeeper.EXPECT().GetGVGFamily(gomock.Any(), gomock.Any()).Return(&vgtypes.GlobalVirtualGroupFamily{}, true)
			s.spKeeper.EXPECT().MustGetStorageProvider(gomock.Any(), gomock.Any()).Return(&sptypes.StorageProvider{Status: sptypes.STATUS_IN_SERVICE})
			if name == "unauthorized" {
				s.permissionKeeper.EXPECT().GetPolicyForAccount(gomock.Any(), dst.Id, resource.RESOURCE_TYPE_BUCKET, operator).Return(nil, false)
				s.permissionKeeper.EXPECT().GetPolicyGroupForResource(gomock.Any(), dst.Id, resource.RESOURCE_TYPE_BUCKET).Return(nil, false)
			}
			if name == "grantee-new" || name == "quota-exceeded" {
				quota := uint64(101)
				if name == "quota-exceeded" {
					quota = 99
				}
				policy := &permtypes.Policy{Statements: []*permtypes.Statement{{Effect: permtypes.EFFECT_ALLOW,
					Actions: []permtypes.ActionType{permtypes.ACTION_CREATE_OBJECT}, LimitSize: &common.UInt64Value{Value: quota}}}}
				s.permissionKeeper.EXPECT().GetPolicyForAccount(gomock.Any(), dst.Id, resource.RESOURCE_TYPE_BUCKET, operator).Return(policy, true)
				if name == "grantee-new" {
					ctx = ctx.WithTxBytes([]byte{1})
					s.permissionKeeper.EXPECT().PutPolicy(gomock.Any(), gomock.Any()).DoAndReturn(func(_ sdk.Context, p *permtypes.Policy) (sdk.Uint, error) {
						s.Require().Equal(uint64(1), p.Statements[0].LimitSize.Value)
						return sdk.NewUint(1), nil
					})
				}
			}
			success := name == "owner-new" || name == "grantee-new"
			if success {
				s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), gomock.Any()).Return(sptypes.GlobalSpStorePrice{
					ReadPrice: sdk.NewDec(1), PrimaryStorePrice: sdk.NewDec(2), SecondaryStorePrice: sdk.NewDec(1)}, nil)
				s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), gomock.Any()).Return(paymenttypes.VersionedParams{
					ReserveTime: 10000, ValidatorTaxRate: sdk.NewDec(1)}, nil)
				s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), gomock.Any()).Return(&paymenttypes.StreamRecord{StaticBalance: sdk.NewInt(100)}, nil)
			}
			beforeEvents := len(ctx.EventManager().Events())
			id, err := s.storageKeeper.CopyObject(ctx, operator, src.BucketName, source.ObjectName, dst.BucketName, dstName, types.CopyObjectOptions{})
			if success {
				s.Require().NoError(err)
				obj, found := s.storageKeeper.GetObjectInfo(ctx, dst.BucketName, dstName)
				s.Require().True(found)
				s.Require().Equal(id, obj.Id)
				s.Require().Equal(source.PayloadSize, obj.PayloadSize)
				return
			}
			if existing != nil {
				s.Require().ErrorIs(err, types.ErrObjectAlreadyExists)
				byName, found := s.storageKeeper.GetObjectInfo(ctx, dst.BucketName, dstName)
				s.Require().True(found)
				s.Require().Equal(existing, byName)
				byID, found := s.storageKeeper.GetObjectInfoById(ctx, existing.Id)
				s.Require().True(found)
				s.Require().Equal(existing, byID)
			} else {
				s.Require().ErrorIs(err, types.ErrAccessDenied)
				_, found := s.storageKeeper.GetObjectInfo(ctx, dst.BucketName, dstName)
				s.Require().False(found)
			}
			s.Require().Equal(beforeEvents, len(ctx.EventManager().Events()))
			// Rejection must not allocate an ID or reach payment mocks.
			s.Require().Equal(sdk.NewUint(1), s.storageKeeper.GenNextObjectID(ctx))
		})
	}
}
