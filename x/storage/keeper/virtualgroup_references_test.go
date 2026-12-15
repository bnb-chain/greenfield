package keeper_test

import (
	"cosmossdk.io/math"

	"github.com/bnb-chain/greenfield/x/storage/types"
)

func (s *TestSuite) TestHasGVGReferences() {
	const gvgID uint32 = 7
	s.Require().False(s.storageKeeper.HasGVGReferences(s.ctx, gvgID))

	// An unrelated bucket must not prevent deletion. Put the matching LVG in
	// a later bucket to exercise iteration beyond the first entry.
	s.storageKeeper.SetInternalBucketInfo(s.ctx, math.NewUint(1), &types.InternalBucketInfo{
		LocalVirtualGroups: []*types.LocalVirtualGroup{{Id: 1, GlobalVirtualGroupId: 8}},
	})
	s.Require().False(s.storageKeeper.HasGVGReferences(s.ctx, gvgID))
	info := &types.InternalBucketInfo{
		TotalChargeSize: 1024,
		LocalVirtualGroups: []*types.LocalVirtualGroup{
			{Id: 1, GlobalVirtualGroupId: 8},
			{Id: 2, GlobalVirtualGroupId: gvgID, StoredSize: 0, TotalChargeSize: 1024},
		},
	}
	s.storageKeeper.SetInternalBucketInfo(s.ctx, math.NewUint(2), info)
	s.Require().True(s.storageKeeper.HasGVGReferences(s.ctx, gvgID))

	// Even a zero-charge LVG is a reference; readers still dereference its GVG.
	info.TotalChargeSize = 0
	info.LocalVirtualGroups[1].TotalChargeSize = 0
	s.storageKeeper.SetInternalBucketInfo(s.ctx, math.NewUint(2), info)
	s.Require().True(s.storageKeeper.HasGVGReferences(s.ctx, gvgID))

	// Removing/rebinding the last reference makes the old GVG deletable again.
	info.LocalVirtualGroups[1].GlobalVirtualGroupId = 9
	s.storageKeeper.SetInternalBucketInfo(s.ctx, math.NewUint(2), info)
	s.Require().False(s.storageKeeper.HasGVGReferences(s.ctx, gvgID))
}
