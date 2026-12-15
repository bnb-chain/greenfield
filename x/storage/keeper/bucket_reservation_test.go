package keeper_test

import (
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/golang/mock/gomock"

	"github.com/bnb-chain/greenfield/testutil/sample"
	"github.com/bnb-chain/greenfield/types/resource"
	paymenttypes "github.com/bnb-chain/greenfield/x/payment/types"
	sptypes "github.com/bnb-chain/greenfield/x/sp/types"
	"github.com/bnb-chain/greenfield/x/storage/types"
	vgtypes "github.com/bnb-chain/greenfield/x/virtualgroup/types"
)

func (s *TestSuite) sponsoredReservationContext() sdk.Context {
	createdAt := s.ctx.BlockTime().Unix()
	s.Require().NoError(s.storageKeeper.SetVersionedParamsWithTs(s.ctx.WithBlockTime(time.Unix(createdAt-1, 0)), types.VersionedParams{MinChargeSize: 10}))
	return sdk.NewContext(s.ctx.MultiStore(), s.ctx.BlockHeader(), false, func(_ sdk.Context, name string) bool {
		return name == types.SponsorPaymentProtectionUpgrade || name == upgradetypes.Erdos || name == upgradetypes.Pawnee || name == upgradetypes.Serengeti
	}, s.ctx.Logger())
}

func (s *TestSuite) TestSponsoredQuotaIncreaseAccountsForPendingReservation() {
	ctx := s.sponsoredReservationContext()
	owner, payer, receiver := sample.RandAccAddress(), sample.RandAccAddress(), sample.RandAccAddress()
	bucket := &types.BucketInfo{Id: sdk.NewUint(1), BucketName: "sponsored-bucket", Owner: owner.String(), PaymentAddress: payer.String(), GlobalVirtualGroupFamilyId: 1}
	createdAt := ctx.BlockTime().Unix()
	internal := &types.InternalBucketInfo{PriceTime: createdAt}
	s.storageKeeper.StoreBucketInfo(ctx, bucket)
	s.storageKeeper.SetInternalBucketInfo(ctx, bucket.Id, internal)

	s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), createdAt).Return(sptypes.GlobalSpStorePrice{
		ReadPrice: sdk.OneDec(), PrimaryStorePrice: sdk.OneDec(), SecondaryStorePrice: sdk.ZeroDec(),
	}, nil).AnyTimes()
	s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), createdAt).Return(paymenttypes.VersionedParams{
		ReserveTime: 100, ValidatorTaxRate: sdk.ZeroDec(),
	}, nil).AnyTimes()
	s.virtualGroupKeeper.EXPECT().GetGVGFamily(gomock.Any(), uint32(1)).Return(&vgtypes.GlobalVirtualGroupFamily{VirtualPaymentAddress: receiver.String()}, true).AnyTimes()
	s.paymentKeeper.EXPECT().IsPaymentAccountOwner(gomock.Any(), payer, payer).Return(true)
	s.Require().NoError(s.storageKeeper.SetBucketFlowRateLimit(ctx, payer, owner, payer, bucket.BucketName, sdk.NewInt(10)))
	shadow := &types.ShadowObjectInfo{Id: sdk.NewUint(1), PayloadSize: 10, UpdatedAt: createdAt}
	lock := paymenttypes.NewDefaultStreamRecordChangeWithAddr(payer).WithLockBalanceChange(sdk.NewInt(1000))
	s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), lock).Return(&paymenttypes.StreamRecord{StaticBalance: sdk.ZeroInt()}, nil)
	s.Require().NoError(s.storageKeeper.LockShadowObjectStoreFee(ctx, bucket, shadow, "object"))
	additionalObject := &types.ObjectInfo{Id: sdk.NewUint(2), PayloadSize: 10, CreateAt: createdAt, ObjectName: "next-object"}
	s.Require().ErrorContains(s.storageKeeper.LockObjectStoreFee(ctx, bucket, additionalObject), "greater than the flow rate limit")

	candidateBucket, candidateInternal := *bucket, *internal
	s.Require().ErrorContains(s.storageKeeper.UpdateBucketInfoAndCharge(ctx, &candidateBucket, &candidateInternal, payer.String(), 1), "greater than the flow rate limit")

	s.paymentKeeper.EXPECT().GetStreamRecord(gomock.Any(), payer).Return(&paymenttypes.StreamRecord{}, true)
	unlock := paymenttypes.NewDefaultStreamRecordChangeWithAddr(payer).WithLockBalanceChange(sdk.NewInt(-1000))
	s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), unlock).Return(nil, nil)
	s.Require().NoError(s.storageKeeper.UnlockShadowObjectStoreFee(ctx, bucket, shadow))
	s.paymentKeeper.EXPECT().ApplyUserFlowsList(gomock.Any(), gomock.Any()).Return(nil)
	s.Require().NoError(s.storageKeeper.UpdateBucketInfoAndCharge(ctx, bucket, internal, payer.String(), 1))
}

func (s *TestSuite) TestSponsorCancelsLegacyReservationOnFrozenPaymentAccount() {
	ctx := s.sponsoredReservationContext()
	owner, payer := sample.RandAccAddress(), sample.RandAccAddress()
	bucket := &types.BucketInfo{Id: sdk.NewUint(1), BucketName: "sponsored-bucket", Owner: owner.String(), PaymentAddress: payer.String(), GlobalVirtualGroupFamilyId: 1}
	object := &types.ObjectInfo{Id: sdk.NewUint(1), BucketName: bucket.BucketName, ObjectName: "pending", Owner: owner.String(),
		PayloadSize: 10, CreateAt: ctx.BlockTime().Unix(), ObjectStatus: types.OBJECT_STATUS_CREATED}
	s.storageKeeper.StoreBucketInfo(s.ctx, bucket)
	s.storageKeeper.StoreObjectInfo(s.ctx, object)
	s.Require().Zero(s.storageKeeper.GetLockedObjectCount(s.ctx, bucket.Id))

	s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), object.CreateAt).Return(sptypes.GlobalSpStorePrice{
		PrimaryStorePrice: sdk.OneDec(), SecondaryStorePrice: sdk.ZeroDec(),
	}, nil).Times(2)
	s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), object.CreateAt).Return(paymenttypes.VersionedParams{
		ReserveTime: 100, ValidatorTaxRate: sdk.ZeroDec(),
	}, nil).Times(2)
	s.Require().NoError(s.storageKeeper.BackfillBucketReservedRates(s.ctx))

	s.virtualGroupKeeper.EXPECT().GetGVGFamily(gomock.Any(), uint32(1)).Return(&vgtypes.GlobalVirtualGroupFamily{PrimarySpId: 1}, true)
	s.spKeeper.EXPECT().MustGetStorageProvider(gomock.Any(), uint32(1)).Return(&sptypes.StorageProvider{Id: 1})
	for _, resourceType := range []resource.ResourceType{resource.RESOURCE_TYPE_BUCKET, resource.RESOURCE_TYPE_OBJECT} {
		s.permissionKeeper.EXPECT().GetPolicyForAccount(gomock.Any(), object.Id, resourceType, payer).Return(nil, false)
		s.permissionKeeper.EXPECT().GetPolicyGroupForResource(gomock.Any(), object.Id, resourceType).Return(nil, false)
	}
	s.paymentKeeper.EXPECT().IsPaymentAccountOwner(gomock.Any(), payer, payer).Return(true)
	s.paymentKeeper.EXPECT().IsPaymentAccountOwner(gomock.Any(), payer, owner).Return(false)
	s.paymentKeeper.EXPECT().GetStreamRecord(gomock.Any(), payer).Return(&paymenttypes.StreamRecord{Status: paymenttypes.STREAM_ACCOUNT_STATUS_FROZEN}, true)
	unlock := paymenttypes.NewDefaultStreamRecordChangeWithAddr(payer).WithLockBalanceChange(sdk.NewInt(-1000))
	s.paymentKeeper.EXPECT().UpdateStreamRecordByAddr(gomock.Any(), unlock).DoAndReturn(
		func(paymentCtx sdk.Context, _ *paymenttypes.StreamRecordChange) (*paymenttypes.StreamRecord, error) {
			s.Require().Equal(true, paymentCtx.Value(paymenttypes.ForceUpdateStreamRecordKey))
			return nil, nil
		},
	)

	s.Require().NoError(s.storageKeeper.CancelCreateObject(ctx, payer, bucket.BucketName, object.ObjectName, types.CancelCreateObjectOptions{}))
	_, found := s.storageKeeper.GetObjectInfo(ctx, bucket.BucketName, object.ObjectName)
	s.Require().False(found)
}

func (s *TestSuite) TestLegacyZeroRateReservationPreventsPayerChange() {
	ctx := s.sponsoredReservationContext()
	owner, payer := sample.RandAccAddress(), sample.RandAccAddress()
	bucket := &types.BucketInfo{Id: sdk.NewUint(1), BucketName: "sponsored-bucket", Owner: owner.String(), PaymentAddress: payer.String(), GlobalVirtualGroupFamilyId: 1}
	object := &types.ObjectInfo{Id: sdk.NewUint(1), BucketName: bucket.BucketName, ObjectName: "pending", Owner: owner.String(),
		PayloadSize: 10, CreateAt: ctx.BlockTime().Unix(), ObjectStatus: types.OBJECT_STATUS_CREATED}
	s.storageKeeper.StoreBucketInfo(s.ctx, bucket)
	s.storageKeeper.StoreObjectInfo(s.ctx, object)
	s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), object.CreateAt).Return(sptypes.GlobalSpStorePrice{
		PrimaryStorePrice: sdk.ZeroDec(), SecondaryStorePrice: sdk.ZeroDec(),
	}, nil)
	s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), object.CreateAt).Return(paymenttypes.VersionedParams{
		ReserveTime: 100, ValidatorTaxRate: sdk.ZeroDec(),
	}, nil)
	s.Require().NoError(s.storageKeeper.BackfillBucketReservedRates(s.ctx))

	err := s.storageKeeper.UpdateBucketInfo(ctx, owner, bucket.BucketName, types.UpdateBucketOptions{PaymentAddress: owner.String()})
	s.Require().ErrorIs(err, types.ErrUpdatePaymentAccountFailed)
}

func (s *TestSuite) TestMissingLegacyShadowProtectsAffectedBucket() {
	ctx := s.sponsoredReservationContext()
	owner, payer := sample.RandAccAddress(), sample.RandAccAddress()
	bucket := &types.BucketInfo{Id: sdk.NewUint(1), BucketName: "sponsored-bucket", Owner: owner.String(), PaymentAddress: payer.String()}
	object := &types.ObjectInfo{Id: sdk.NewUint(1), BucketName: bucket.BucketName, ObjectName: "updating", Owner: owner.String(),
		PayloadSize: 10, CreateAt: ctx.BlockTime().Unix(), ObjectStatus: types.OBJECT_STATUS_SEALED, IsUpdating: true}
	s.storageKeeper.StoreBucketInfo(s.ctx, bucket)
	s.storageKeeper.StoreObjectInfo(s.ctx, object)
	s.Require().NoError(s.storageKeeper.BackfillBucketReservedRates(s.ctx))
	s.spKeeper.EXPECT().GetGlobalSpStorePriceByTime(gomock.Any(), object.CreateAt).Return(sptypes.GlobalSpStorePrice{
		PrimaryStorePrice: sdk.OneDec(), SecondaryStorePrice: sdk.ZeroDec(),
	}, nil)
	s.paymentKeeper.EXPECT().GetVersionedParamsWithTs(gomock.Any(), object.CreateAt).Return(paymenttypes.VersionedParams{
		ReserveTime: 100, ValidatorTaxRate: sdk.ZeroDec(),
	}, nil)

	newObject := &types.ObjectInfo{Id: sdk.NewUint(2), PayloadSize: 10, CreateAt: object.CreateAt, ObjectName: "new-object"}
	s.Require().ErrorContains(s.storageKeeper.LockObjectStoreFee(ctx, bucket, newObject), "unreconciled object fee reservations")
	err := s.storageKeeper.UpdateBucketInfo(ctx, owner, bucket.BucketName, types.UpdateBucketOptions{PaymentAddress: owner.String()})
	s.Require().ErrorIs(err, types.ErrUpdatePaymentAccountFailed)
}
