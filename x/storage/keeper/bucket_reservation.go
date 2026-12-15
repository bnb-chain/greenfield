package keeper

import (
	"encoding/binary"
	"fmt"

	sdkmath "cosmossdk.io/math"
	storetypes "github.com/cosmos/cosmos-sdk/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/bnb-chain/greenfield/x/storage/types"
)

func (k Keeper) getBucketReservation(ctx sdk.Context, bucketID sdkmath.Uint) (rate sdkmath.Int, count uint64) {
	value := ctx.KVStore(k.storeKey).Get(types.GetBucketReservationKey(bucketID))
	if value == nil {
		return sdkmath.ZeroInt(), 0
	}
	count = binary.BigEndian.Uint64(value)
	rate, ok := sdkmath.NewIntFromString(string(value[8:]))
	if !ok {
		panic(fmt.Errorf("invalid reservation rate for bucket %s", bucketID))
	}
	return rate, count
}

func (k Keeper) changeBucketReservation(ctx sdk.Context, bucketID sdkmath.Uint, rate sdkmath.Int, reserve bool) error {
	total, count := k.getBucketReservation(ctx, bucketID)
	if reserve {
		total = total.Add(rate)
		count++
	} else {
		if count == 0 || total.LT(rate) {
			return fmt.Errorf("bucket %s has no matching object fee reservation", bucketID)
		}
		total = total.Sub(rate)
		count--
	}

	store := ctx.KVStore(k.storeKey)
	key := types.GetBucketReservationKey(bucketID)
	if count == 0 {
		if !total.IsZero() {
			return fmt.Errorf("bucket %s has a reservation rate without pending objects", bucketID)
		}
		store.Delete(key)
		return nil
	}

	value := make([]byte, 8)
	binary.BigEndian.PutUint64(value, count)
	store.Set(key, append(value, total.String()...))
	return nil
}

func (k Keeper) hasBucketReservations(ctx sdk.Context, bucketID sdkmath.Uint) bool {
	_, count := k.getBucketReservation(ctx, bucketID)
	return count != 0 || k.hasUnreconciledBucketReservations(ctx, bucketID)
}

func (k Keeper) hasUnreconciledBucketReservations(ctx sdk.Context, bucketID sdkmath.Uint) bool {
	return ctx.KVStore(k.storeKey).Has(types.GetUnreconciledBucketReservationsKey(bucketID))
}

func (k Keeper) checkUnreconciledBucketReservations(ctx sdk.Context, bucket *types.BucketInfo, rate sdkmath.Int) error {
	if ctx.IsUpgraded(types.SponsorPaymentProtectionUpgrade) && rate.IsPositive() && k.hasUnreconciledBucketReservations(ctx, bucket.Id) {
		return fmt.Errorf("the bucket %s has unreconciled object fee reservations", bucket.BucketName)
	}
	return nil
}

func (k Keeper) markUnreconciledBucketReservation(ctx sdk.Context, bucketID sdkmath.Uint, object *types.ObjectInfo, reason string) {
	store := ctx.KVStore(k.storeKey)
	store.Set(types.GetUnreconciledBucketReservationsKey(bucketID), []byte{1})
	store.Set(types.GetUnreconciledObjectReservationKey(object.Id), []byte{1})
	ctx.Logger().Error("unreconciled pending object reservation", "bucket", object.BucketName, "object_id", object.Id, "reason", reason)
}

func (k Keeper) checkReconciledObjectReservation(ctx sdk.Context, objectID sdkmath.Uint) error {
	if ctx.IsUpgraded(types.SponsorPaymentProtectionUpgrade) && ctx.KVStore(k.storeKey).Has(types.GetUnreconciledObjectReservationKey(objectID)) {
		return fmt.Errorf("object %s has an unreconciled fee reservation", objectID)
	}
	return nil
}

func (k Keeper) releaseReconciledReservationOnCleanup(ctx sdk.Context, bucket *types.BucketInfo, object *types.ObjectInfo, forUpdate bool) error {
	if err := k.checkReconciledObjectReservation(ctx, object.Id); err != nil {
		ctx.Logger().Error("force-deleting object without releasing its unreconciled fee reservation", "bucket", bucket.BucketName, "object_id", object.Id)
		return nil
	}
	if forUpdate {
		shadow := k.MustGetShadowObjectInfo(ctx, bucket.BucketName, object.ObjectName)
		return k.UnlockShadowObjectFeeAndDeleteShadowObjectInfo(ctx, bucket, shadow, object.ObjectName)
	}
	return k.UnlockObjectStoreFee(ctx, bucket, object)
}

func (k Keeper) bucketCommittedRate(ctx sdk.Context, bucketID sdkmath.Uint, billedRate sdkmath.Int) sdkmath.Int {
	if ctx.IsUpgraded(types.SponsorPaymentProtectionUpgrade) {
		reservedRate, _ := k.getBucketReservation(ctx, bucketID)
		return billedRate.Add(reservedRate)
	}
	return billedRate
}

func (k Keeper) canCancelSponsoredReservation(ctx sdk.Context, bucket *types.BucketInfo, operator sdk.AccAddress) bool {
	if !ctx.IsUpgraded(types.SponsorPaymentProtectionUpgrade) {
		return false
	}
	payer := sdk.MustAccAddressFromHex(bucket.PaymentAddress)
	owner := sdk.MustAccAddressFromHex(bucket.Owner)
	return k.paymentKeeper.IsPaymentAccountOwner(ctx, payer, operator) && !k.paymentKeeper.IsPaymentAccountOwner(ctx, payer, owner)
}

// BackfillBucketReservedRates indexes reservations that were made before the upgrade.
// LockedObjectCount can omit pre-Pawnee objects, so use the objects themselves.
func (k Keeper) BackfillBucketReservedRates(ctx sdk.Context) error {
	store := ctx.KVStore(k.storeKey)
	iterator := storetypes.KVStorePrefixIterator(store, types.ObjectByIDPrefix)
	defer iterator.Close()

	for ; iterator.Valid(); iterator.Next() {
		var object types.ObjectInfo
		k.cdc.MustUnmarshal(iterator.Value(), &object)
		if !object.IsUpdating && object.ObjectStatus != types.OBJECT_STATUS_CREATED && object.ObjectStatus != types.OBJECT_STATUS_DISCONTINUED {
			continue
		}
		bucket, found := k.GetBucketInfo(ctx, object.BucketName)
		if !found {
			ctx.Logger().Error("cannot attribute a pending object reservation without a bucket", "object_id", object.Id, "bucket", object.BucketName)
			continue
		}
		if object.CreateAt < bucket.CreateAt {
			ctx.Logger().Error("pending object reservation predates the current bucket", "object_id", object.Id, "bucket", object.BucketName)
			continue
		}

		status := object.ObjectStatus
		if status == types.OBJECT_STATUS_DISCONTINUED {
			value := store.Get(types.GetDiscontinueObjectStatusKey(object.Id))
			if len(value) != 4 {
				k.markUnreconciledBucketReservation(ctx, bucket.Id, &object, "missing original status of discontinued object")
				continue
			}
			status = types.ObjectStatus(binary.BigEndian.Uint32(value))
		}
		if !object.IsUpdating && status != types.OBJECT_STATUS_CREATED {
			continue
		}

		canonicalID := store.Get(types.GetObjectKey(object.BucketName, object.ObjectName))
		if canonicalID == nil || !k.objectSeq.DecodeSequence(canonicalID).Equal(object.Id) {
			ctx.Logger().Error("indexed a legacy reservation without a matching object name", "object_id", object.Id, "bucket", object.BucketName)
		}
		priceTime, payloadSize := object.GetLatestUpdatedTime(), object.PayloadSize
		if object.IsUpdating {
			shadow, found := k.GetShadowObjectInfo(ctx, object.BucketName, object.ObjectName)
			if !found || !shadow.Id.Equal(object.Id) {
				k.markUnreconciledBucketReservation(ctx, bucket.Id, &object, "missing matching shadow metadata")
				continue
			}
			priceTime, payloadSize = shadow.UpdatedAt, shadow.PayloadSize
		}
		_, rate, err := k.GetObjectLockFee(ctx, priceTime, payloadSize)
		if err != nil {
			k.markUnreconciledBucketReservation(ctx, bucket.Id, &object, err.Error())
			continue
		}
		if err := k.changeBucketReservation(ctx, bucket.Id, rate, true); err != nil {
			return err
		}
	}
	return nil
}
