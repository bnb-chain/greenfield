package keeper_test

import (
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/bnb-chain/greenfield/x/storage/types"
)

func (s *TestSuite) TestHasGVGReferences() {
	const gvgID uint32 = 7
	ctx := sdk.NewContext(s.ctx.MultiStore(), s.ctx.BlockHeader(), false,
		func(_ sdk.Context, name string) bool { return name == types.GVGReferenceIndexUpgrade }, s.ctx.Logger())
	s.Require().NoError(s.storageKeeper.MigrateGVGReferenceIndex(ctx))
	checkReference := func(want bool) {
		found, err := s.storageKeeper.HasGVGReferences(ctx, gvgID)
		s.Require().NoError(err)
		s.Require().Equal(want, found)
	}
	checkReference(false)

	// An unrelated bucket must not prevent deletion. Put the matching LVG in a different bucket.
	s.storageKeeper.SetInternalBucketInfo(ctx, math.NewUint(1), &types.InternalBucketInfo{
		LocalVirtualGroups: []*types.LocalVirtualGroup{{Id: 1, GlobalVirtualGroupId: 8}},
	})
	checkReference(false)
	info := &types.InternalBucketInfo{
		TotalChargeSize: 1024,
		LocalVirtualGroups: []*types.LocalVirtualGroup{
			{Id: 1, GlobalVirtualGroupId: 8},
			{Id: 2, GlobalVirtualGroupId: gvgID, StoredSize: 0, TotalChargeSize: 1024},
		},
	}
	s.storageKeeper.SetInternalBucketInfo(ctx, math.NewUint(2), info)
	checkReference(true)

	// Even a zero-charge LVG is a reference; readers still dereference its GVG.
	info.TotalChargeSize = 0
	info.LocalVirtualGroups[1].TotalChargeSize = 0
	s.storageKeeper.SetInternalBucketInfo(ctx, math.NewUint(2), info)
	checkReference(true)

	// Removing/rebinding the last reference makes the old GVG deletable again.
	info.LocalVirtualGroups[1].GlobalVirtualGroupId = 9
	s.storageKeeper.SetInternalBucketInfo(ctx, math.NewUint(2), info)
	checkReference(false)
}
