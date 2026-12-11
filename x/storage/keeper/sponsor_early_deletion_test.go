package keeper_test

import (
	"errors"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/golang/mock/gomock"

	"github.com/bnb-chain/greenfield/testutil/sample"
	paymenttypes "github.com/bnb-chain/greenfield/x/payment/types"
	sptypes "github.com/bnb-chain/greenfield/x/sp/types"
	"github.com/bnb-chain/greenfield/x/storage/types"
	vgtypes "github.com/bnb-chain/greenfield/x/virtualgroup/types"
)

func (s *TestSuite) TestSponsorEarlyDeletionBilling() {
	const reserveTime = 100
	testCases := []struct {
		name       string
		age        int64
		selfFunded bool
		forced     bool
		failDebit  bool
		zeroRate   bool
	}{
		{name: "sponsored before reserve ends", age: 1},
		{name: "sponsored before reserve ends with zero marginal fee", age: 1, zeroRate: true},
		{name: "sponsored at reserve boundary", age: reserveTime},
		{name: "sponsored forced cleanup", age: 1, forced: true},
		{name: "self-funded early deletion", age: 1, selfFunded: true},
		{name: "self-funded forced cleanup", age: 1, selfFunded: true, forced: true},
		{name: "failed debit during forced cleanup", age: 1, selfFunded: true, forced: true, failDebit: true},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			s.SetupTest()
			owner, payer, receiver := sample.RandAccAddress(), sample.RandAccAddress(), sample.RandAccAddress()
			createdAt := s.ctx.BlockTime().Unix()
			paramsCtx := s.ctx.WithBlockTime(time.Unix(createdAt-1, 0))
			s.Require().NoError(s.storageKeeper.SetVersionedParamsWithTs(paramsCtx, types.DefaultParams().VersionedParams))
			ctx := sdk.NewContext(s.ctx.MultiStore(), s.ctx.BlockHeader(), false, func(_ sdk.Context, name string) bool {
				return name == types.SponsorPaymentProtectionUpgrade
			}, s.ctx.Logger()).WithBlockTime(time.Unix(createdAt+tc.age, 0))
			if tc.forced {
				ctx = ctx.WithValue(paymenttypes.ForceUpdateStreamRecordKey, true)
			}
			bucket := &types.BucketInfo{Id: sdk.NewUint(1), BucketName: "sponsored-bucket", Owner: owner.String(), PaymentAddress: payer.String(), GlobalVirtualGroupFamilyId: 1}
			object := &types.ObjectInfo{ObjectName: "stored-object", CreateAt: createdAt, LocalVirtualGroupId: 1, PayloadSize: types.DefaultMinChargeSize}
			internal := &types.InternalBucketInfo{PriceTime: createdAt, TotalChargeSize: object.PayloadSize, LocalVirtualGroups: []*types.LocalVirtualGroup{
				{Id: 1, GlobalVirtualGroupId: 1, TotalChargeSize: object.PayloadSize},
			}}
			params := paymenttypes.VersionedParams{ReserveTime: reserveTime, ValidatorTaxRate: sdk.ZeroDec()}
			s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), createdAt).Return(params, nil)
			if tc.age < reserveTime {
				s.paymentKeeper.EXPECT().IsPaymentAccountOwner(gomock.Any(), payer, owner).Return(tc.selfFunded)
			}
			billReads := 1
			price := sdk.OneDec()
			if tc.zeroRate {
				price = sdk.NewDecWithPrec(1, 12)
				billReads++
			}
			s.virtualGroupKeeper.EXPECT().GetGVGFamily(gomock.Any(), uint32(1)).Return(&vgtypes.GlobalVirtualGroupFamily{VirtualPaymentAddress: receiver.String()}, true).Times(billReads)
			s.virtualGroupKeeper.EXPECT().GetGVG(gomock.Any(), uint32(1)).Return(&vgtypes.GlobalVirtualGroup{}, true).Times(billReads)
			s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), createdAt).Return(sptypes.GlobalSpStorePrice{
				PrimaryStorePrice: price, SecondaryStorePrice: sdk.ZeroDec(),
			}, nil).Times(billReads)
			s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), createdAt).Return(params, nil).Times(billReads)
			if tc.age < reserveTime && !tc.selfFunded && !tc.forced && !tc.zeroRate {
				err := s.storageKeeper.UnChargeObjectStoreFee(ctx, bucket, internal, object)
				s.Require().ErrorIs(err, types.ErrChargeFailed)
				s.Require().Equal(object.PayloadSize, internal.TotalChargeSize)
				return
			}

			s.paymentKeeper.EXPECT().ApplyUserFlowsList(gomock.Any(), gomock.Any()).Return(nil)
			s.paymentKeeper.EXPECT().MergeOutFlows(gomock.Any()).DoAndReturn(func(flows []paymenttypes.OutFlow) []paymenttypes.OutFlow { return flows })
			if tc.selfFunded {
				amount := sdk.NewIntFromUint64(object.PayloadSize).MulRaw(reserveTime - tc.age)
				credit := paymenttypes.NewDefaultStreamRecordChangeWithAddr(receiver).WithStaticBalanceChange(amount)
				debit := paymenttypes.NewDefaultStreamRecordChangeWithAddr(payer).WithStaticBalanceChange(amount.Neg())
				s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), credit).DoAndReturn(
					func(feeCtx sdk.Context, _ *paymenttypes.StreamRecordChange) (*paymenttypes.StreamRecord, error) {
						s.Require().NotEqual(true, feeCtx.Value(paymenttypes.ForceUpdateStreamRecordKey))
						feeCtx.EventManager().EmitEvent(sdk.NewEvent("settled_fee"))
						return nil, nil
					},
				)
				var debitErr error
				if tc.failDebit {
					debitErr = errors.New("insufficient fee balance")
				}
				s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), debit).Return(nil, debitErr)
			}

			s.Require().NoError(s.storageKeeper.UnChargeObjectStoreFee(ctx, bucket, internal, object))
			s.Require().Zero(internal.TotalChargeSize)
			if tc.selfFunded && !tc.failDebit {
				s.Require().Len(ctx.EventManager().Events(), 1)
			} else {
				s.Require().Empty(ctx.EventManager().Events())
			}
		})
	}
}

func (s *TestSuite) TestSponsorEarlyOverwriteRejectedBeforeStaging() {
	owner, payer, spOperator := sample.RandAccAddress(), sample.RandAccAddress(), sample.RandAccAddress()
	ctx := sdk.NewContext(s.ctx.MultiStore(), s.ctx.BlockHeader(), false, func(_ sdk.Context, name string) bool {
		return name == types.SponsorPaymentProtectionUpgrade || name == upgradetypes.Taiga
	}, s.ctx.Logger())
	createdAt := ctx.BlockTime().Unix()
	paramsCtx := ctx.WithBlockTime(time.Unix(createdAt-1, 0))
	s.Require().NoError(s.storageKeeper.SetVersionedParamsWithTs(paramsCtx, types.DefaultParams().VersionedParams))
	bucket := &types.BucketInfo{Id: sdk.NewUint(1), BucketName: "sponsored-bucket", Owner: owner.String(), PaymentAddress: payer.String(), GlobalVirtualGroupFamilyId: 1}
	object := &types.ObjectInfo{
		Id: sdk.NewUint(1), Owner: owner.String(), ObjectName: "stored-object", BucketName: bucket.BucketName,
		CreateAt: createdAt, ObjectStatus: types.OBJECT_STATUS_SEALED, PayloadSize: types.DefaultMinChargeSize, LocalVirtualGroupId: 1,
	}
	s.storageKeeper.StoreBucketInfo(ctx, bucket)
	s.storageKeeper.StoreObjectInfo(ctx, object)
	s.storageKeeper.SetInternalBucketInfo(ctx, bucket.Id, &types.InternalBucketInfo{PriceTime: createdAt, TotalChargeSize: object.PayloadSize,
		LocalVirtualGroups: []*types.LocalVirtualGroup{{Id: 1, GlobalVirtualGroupId: 1, TotalChargeSize: object.PayloadSize}},
	})
	s.virtualGroupKeeper.EXPECT().GetGVGFamily(gomock.Any(), uint32(1)).Return(&vgtypes.GlobalVirtualGroupFamily{PrimarySpId: 1}, true).Times(4)
	s.virtualGroupKeeper.EXPECT().GetGVG(gomock.Any(), uint32(1)).Return(&vgtypes.GlobalVirtualGroup{}, true).Times(2)
	s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), createdAt).Return(sptypes.GlobalSpStorePrice{
		PrimaryStorePrice: sdk.OneDec(), SecondaryStorePrice: sdk.ZeroDec(),
	}, nil).Times(2)
	s.spKeeper.EXPECT().MustGetStorageProvider(gomock.Any(), uint32(1)).Return(&sptypes.StorageProvider{
		Id: 1, Status: sptypes.STATUS_IN_SERVICE, OperatorAddress: spOperator.String(),
	}).Times(2)
	s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), createdAt).Return(paymenttypes.VersionedParams{ReserveTime: 100, ValidatorTaxRate: sdk.ZeroDec()}, nil).Times(4)
	s.paymentKeeper.EXPECT().IsPaymentAccountOwner(gomock.Any(), payer, owner).Return(false).Times(2)

	err := s.storageKeeper.UpdateObjectContent(ctx, owner, bucket.BucketName, object.ObjectName, 0, types.UpdateObjectOptions{})
	s.Require().ErrorIs(err, types.ErrChargeFailed)
	err = s.storageKeeper.UpdateObjectContent(ctx, spOperator, bucket.BucketName, object.ObjectName, 1, types.UpdateObjectOptions{Delegated: true, Updater: owner})
	s.Require().ErrorIs(err, types.ErrChargeFailed)
	stored, found := s.storageKeeper.GetObjectInfo(ctx, bucket.BucketName, object.ObjectName)
	s.Require().True(found)
	s.Require().False(stored.IsUpdating)
	_, found = s.storageKeeper.GetShadowObjectInfo(ctx, bucket.BucketName, object.ObjectName)
	s.Require().False(found)
}
