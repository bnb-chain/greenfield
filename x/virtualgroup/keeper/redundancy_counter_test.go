package keeper_test

import (
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/golang/mock/gomock"

	"github.com/bnb-chain/greenfield/testutil/sample"
	sptypes "github.com/bnb-chain/greenfield/x/sp/types"
	"github.com/bnb-chain/greenfield/x/virtualgroup/keeper"
	"github.com/bnb-chain/greenfield/x/virtualgroup/types"
)

// Establish overlap through the supported exit-takeover APIs, without injecting
// a malformed GVG or a fabricated nonzero redundancy counter.
func (s *TestSuite) setupRedundancyTakeover() (sdk.Context, *sptypes.StorageProvider, *sptypes.StorageProvider) {
	ctx := sdk.NewContext(s.ctx.MultiStore(), s.ctx.BlockHeader(), false,
		func(_ sdk.Context, name string) bool {
			return name == types.RedundancyCounterUpgrade || name == upgradetypes.Prairie || name == upgradetypes.Manchurian || name == upgradetypes.Hulunbeier
		}, s.ctx.Logger())
	old, overlap, gvg, _ := s.setupGVGForDelete(ctx)
	old.Status = sptypes.STATUS_GRACEFUL_EXITING
	overlap.Status = sptypes.STATUS_IN_SERVICE
	overlap.OperatorAddress = sample.RandAccAddress().String()
	gvg.TotalDeposit = math.ZeroInt()
	gvg.SecondarySpIds = []uint32{2, 3, 4, 5, 6, 7}
	for _, id := range gvg.SecondarySpIds[1:] {
		s.virtualgroupKeeper.SetGVGStatisticsWithSP(ctx, &types.GVGStatisticsWithinSP{StorageProviderId: id, SecondaryCount: 1})
	}
	s.virtualgroupKeeper.SetGVG(ctx, gvg)
	s.paymentKeeper.EXPECT().QueryDynamicBalance(gomock.Any(), gomock.Any()).Return(math.ZeroInt(), nil).AnyTimes()
	s.spKeeper.EXPECT().GetStorageProvider(gomock.Any(), old.Id).Return(old, true)
	s.Require().NoError(s.virtualgroupKeeper.SwapIn(ctx, 1, 0, overlap.Id, old, 100))
	s.Require().NoError(s.virtualgroupKeeper.CompleteSwapIn(ctx, 1, 0, overlap))
	stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
	s.Require().Equal(uint32(1), stat.BreakRedundancyReqmtGvgCount)
	// Verify the actual message gate, not just the raw counter.
	s.spKeeper.EXPECT().GetStorageProviderByOperatorAddr(gomock.Any(), sdk.MustAccAddressFromHex(overlap.OperatorAddress)).Return(overlap, true).AnyTimes()
	_, err := keeper.NewMsgServerImpl(*s.virtualgroupKeeper).StorageProviderExit(sdk.WrapSDKContext(ctx), &types.MsgStorageProviderExit{StorageProvider: overlap.OperatorAddress})
	s.Require().ErrorIs(err, types.ErrSPCanNotExit)
	return ctx, overlap, &sptypes.StorageProvider{Id: 8, Status: sptypes.STATUS_IN_SERVICE, FundingAddress: sample.RandAccAddress().String()}
}

func (s *TestSuite) requireRedundancyExitAllowed(ctx sdk.Context, sp *sptypes.StorageProvider) {
	stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, sp.Id)
	s.Require().Zero(stat.BreakRedundancyReqmtGvgCount)
	s.spKeeper.EXPECT().GetAllStorageProviders(gomock.Any()).Return([]sptypes.StorageProvider{*sp})
	s.spKeeper.EXPECT().SetStorageProvider(gomock.Any(), gomock.Any())
	_, err := keeper.NewMsgServerImpl(*s.virtualgroupKeeper).StorageProviderExit(sdk.WrapSDKContext(ctx), &types.MsgStorageProviderExit{StorageProvider: sp.OperatorAddress})
	s.Require().NoError(err)
	s.Require().Equal(sptypes.STATUS_GRACEFUL_EXITING, sp.Status)
}

func (s *TestSuite) TestRedundancyCounterDeleteAfterTakeover() {
	ctx, overlap, _ := s.setupRedundancyTakeover()
	s.storageKeeper.EXPECT().HasGVGReferences(gomock.Any(), uint32(1)).Return(false, nil)
	s.paymentKeeper.EXPECT().IsEmptyNetFlow(gomock.Any(), gomock.Any()).Return(true).Times(2)
	s.Require().NoError(s.virtualgroupKeeper.DeleteGVG(ctx, overlap, 1))
	_, found := s.virtualgroupKeeper.GetGVG(ctx, 1)
	s.Require().False(found)
	stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
	s.Require().Zero(stat.PrimaryCount)
	s.Require().Zero(stat.SecondaryCount)
	s.requireRedundancyExitAllowed(ctx, overlap)
	// With all roles removed, graceful exit reaches the full deposit refund.
	overlap.TotalDeposit = math.NewInt(123)
	s.spKeeper.EXPECT().DepositDenomForSP(gomock.Any()).Return("BNB")
	s.bankKeeper.EXPECT().SendCoinsFromModuleToAccount(gomock.Any(), sptypes.ModuleName,
		sdk.MustAccAddressFromHex(overlap.FundingAddress), sdk.NewCoins(sdk.NewCoin("BNB", overlap.TotalDeposit))).Return(nil)
	s.spKeeper.EXPECT().Exit(gomock.Any(), overlap).Return(nil)
	_, err := keeper.NewMsgServerImpl(*s.virtualgroupKeeper).CompleteStorageProviderExit(sdk.WrapSDKContext(ctx), &types.MsgCompleteStorageProviderExit{StorageProvider: overlap.OperatorAddress})
	s.Require().NoError(err)
}

func (s *TestSuite) TestRedundancyCounterSecondarySwapOutAfterTakeover() {
	ctx, overlap, next := s.setupRedundancyTakeover()
	s.Require().NoError(s.virtualgroupKeeper.SetSwapOutInfo(ctx, 0, []uint32{1}, overlap.Id, next.Id))
	s.spKeeper.EXPECT().GetStorageProvider(gomock.Any(), overlap.Id).Return(overlap, true)
	s.Require().NoError(s.virtualgroupKeeper.CompleteSwapOut(ctx, 0, []uint32{1}, next))
	gvg, found := s.virtualgroupKeeper.GetGVG(ctx, 1)
	s.Require().True(found)
	s.Require().Equal(overlap.Id, gvg.PrimarySpId)
	s.Require().Equal([]uint32{next.Id, 3, 4, 5, 6, 7}, gvg.SecondarySpIds)
	s.Require().Zero(s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id).SecondaryCount)
	s.Require().Equal(uint32(1), s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, next.Id).SecondaryCount)
	s.requireRedundancyExitAllowed(ctx, overlap)
}

func (s *TestSuite) TestRedundancyCounterPrimarySwapOutAfterTakeover() {
	ctx, overlap, next := s.setupRedundancyTakeover()
	s.Require().NoError(s.virtualgroupKeeper.SwapAsPrimarySP(ctx, overlap, next, 1, false))
	gvg, _ := s.virtualgroupKeeper.GetGVG(ctx, 1)
	s.Require().Equal(next.Id, gvg.PrimarySpId)
	s.Require().Equal([]uint32{overlap.Id, 3, 4, 5, 6, 7}, gvg.SecondarySpIds)
	s.requireRedundancyExitAllowed(ctx, overlap)
}

func (s *TestSuite) TestRedundancyCounterNormalDeletionPreservesOtherGroups() {
	primary, secondary, _, _ := s.setupGVGForDelete(s.ctx)
	stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(s.ctx, secondary.Id)
	stat.BreakRedundancyReqmtGvgCount = 2 // overlaps belong to other GVGs
	s.virtualgroupKeeper.SetGVGStatisticsWithSP(s.ctx, stat)
	s.storageKeeper.EXPECT().HasGVGReferences(gomock.Any(), uint32(1)).Return(false, nil)
	s.paymentKeeper.EXPECT().IsEmptyNetFlow(gomock.Any(), gomock.Any()).Return(true).Times(2)
	s.bankKeeper.EXPECT().SendCoinsFromModuleToAccount(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	s.Require().NoError(s.virtualgroupKeeper.DeleteGVG(s.ctx, primary, 1))
	s.Require().Equal(uint32(2), s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(s.ctx, secondary.Id).BreakRedundancyReqmtGvgCount)
}

func (s *TestSuite) TestRedundancyCounterSwapOutDoesNotUnderflow() {
	ctx, overlap, next := s.setupRedundancyTakeover()
	stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
	stat.BreakRedundancyReqmtGvgCount = 0
	s.virtualgroupKeeper.SetGVGStatisticsWithSP(ctx, stat)
	s.Require().NoError(s.virtualgroupKeeper.SwapOutAsSecondarySP(ctx, overlap, next, 1))
	s.requireRedundancyExitAllowed(ctx, overlap)
}

func (s *TestSuite) TestRedundancyCounterDeletePreservesRemainingOverlap() {
	ctx, overlap, _ := s.setupRedundancyTakeover()
	// A second family still has a primary/secondary overlap for this SP.
	gvg, _ := s.virtualgroupKeeper.GetGVG(ctx, 1)
	gvg.Id, gvg.FamilyId = 2, 2
	s.virtualgroupKeeper.SetGVG(ctx, gvg)
	s.virtualgroupKeeper.SetGVGFamily(ctx, &types.GlobalVirtualGroupFamily{
		Id: 2, PrimarySpId: overlap.Id, GlobalVirtualGroupIds: []uint32{2},
		VirtualPaymentAddress: sample.RandAccAddress().String(),
	})
	stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
	stat.PrimaryCount++
	stat.SecondaryCount++
	stat.BreakRedundancyReqmtGvgCount++
	s.virtualgroupKeeper.SetGVGStatisticsWithSP(ctx, stat)
	s.storageKeeper.EXPECT().HasGVGReferences(gomock.Any(), uint32(1)).Return(false, nil)
	s.paymentKeeper.EXPECT().IsEmptyNetFlow(gomock.Any(), gomock.Any()).Return(true).Times(2)
	s.Require().NoError(s.virtualgroupKeeper.DeleteGVG(ctx, overlap, 1))
	stat = s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
	s.Require().Equal(uint32(1), stat.BreakRedundancyReqmtGvgCount)
	_, err := keeper.NewMsgServerImpl(*s.virtualgroupKeeper).StorageProviderExit(sdk.WrapSDKContext(ctx), &types.MsgStorageProviderExit{StorageProvider: overlap.OperatorAddress})
	s.Require().ErrorIs(err, types.ErrSPCanNotExit)
}

func (s *TestSuite) checkRedundancySecondarySwapIn(zeroCount bool) {
	ctx, overlap, next := s.setupRedundancyTakeover()
	if zeroCount {
		stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
		stat.BreakRedundancyReqmtGvgCount = 0
		s.virtualgroupKeeper.SetGVGStatisticsWithSP(ctx, stat)
	}
	s.Require().NoError(s.virtualgroupKeeper.SwapIn(ctx, 0, 1, next.Id, overlap, 100))
	s.spKeeper.EXPECT().GetStorageProvider(gomock.Any(), overlap.Id).Return(overlap, true)
	s.Require().NoError(s.virtualgroupKeeper.CompleteSwapIn(ctx, 0, 1, next))
	s.requireRedundancyExitAllowed(ctx, overlap)
}

func (s *TestSuite) TestRedundancyCounterSecondarySwapInAfterTakeover() {
	s.checkRedundancySecondarySwapIn(false)
}

func (s *TestSuite) TestRedundancyCounterSecondarySwapInDoesNotUnderflow() {
	s.checkRedundancySecondarySwapIn(true)
}

func (s *TestSuite) TestRedundancyCounterRebuildHistoricalStatistics() {
	ctx, overlap, _ := s.setupRedundancyTakeover()
	// Repair a historical self-overlap creation and a role-free wrapped counter.
	gvg, _ := s.virtualgroupKeeper.GetGVG(ctx, 1)
	gvg.SecondarySpIds = []uint32{overlap.Id, overlap.Id, 3}
	s.virtualgroupKeeper.SetGVG(ctx, gvg)
	s.virtualgroupKeeper.SetGVGStatisticsWithSP(ctx, &types.GVGStatisticsWithinSP{
		StorageProviderId: overlap.Id, PrimaryCount: 0, SecondaryCount: 99,
		BreakRedundancyReqmtGvgCount: 0,
	})
	s.virtualgroupKeeper.SetGVGStatisticsWithSP(ctx, &types.GVGStatisticsWithinSP{
		StorageProviderId: 99, PrimaryCount: 12, SecondaryCount: 34,
		BreakRedundancyReqmtGvgCount: ^uint32(0),
	})
	for i := 0; i < 2; i++ {
		s.virtualgroupKeeper.RebuildGVGRoleStatistics(ctx)
		stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
		s.Require().Equal(uint32(1), stat.PrimaryCount)
		s.Require().Equal(uint32(2), stat.SecondaryCount)
		s.Require().Equal(uint32(1), stat.BreakRedundancyReqmtGvgCount)
		s.Require().Equal(uint32(1), s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, 3).SecondaryCount)
		s.Require().Equal(&types.GVGStatisticsWithinSP{StorageProviderId: 99}, s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, 99))
	}
}

func (s *TestSuite) TestRedundancyCounterRejectSelfOverlapCreation() {
	ctx := sdk.NewContext(s.ctx.MultiStore(), s.ctx.BlockHeader(), false,
		func(_ sdk.Context, name string) bool { return name == types.RedundancyCounterUpgrade }, s.ctx.Logger())
	sp := &sptypes.StorageProvider{Id: 2, Status: sptypes.STATUS_IN_SERVICE, OperatorAddress: sample.RandAccAddress().String()}
	s.spKeeper.EXPECT().GetStorageProviderByOperatorAddr(gomock.Any(), sdk.MustAccAddressFromHex(sp.OperatorAddress)).Return(sp, true)
	_, err := keeper.NewMsgServerImpl(*s.virtualgroupKeeper).CreateGlobalVirtualGroup(sdk.WrapSDKContext(ctx), &types.MsgCreateGlobalVirtualGroup{
		StorageProvider: sp.OperatorAddress, SecondarySpIds: []uint32{2, 3},
	})
	s.Require().ErrorIs(err, types.ErrDuplicateSecondarySP)
	_, found := s.virtualgroupKeeper.GetGVGStatisticsWithinSP(ctx, sp.Id)
	s.Require().False(found)
}

func (s *TestSuite) TestRedundancyCounterDuplicateLegacySecondary() {
	ctx, overlap, next := s.setupRedundancyTakeover()
	gvg, _ := s.virtualgroupKeeper.GetGVG(ctx, 1)
	gvg.SecondarySpIds = []uint32{overlap.Id, overlap.Id, 3}
	s.virtualgroupKeeper.SetGVG(ctx, gvg)
	s.virtualgroupKeeper.RebuildGVGRoleStatistics(ctx)
	s.Require().NoError(s.virtualgroupKeeper.SwapOutAsSecondarySP(ctx, overlap, next, 1))
	stat := s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id)
	s.Require().Equal(uint32(1), stat.BreakRedundancyReqmtGvgCount)
	s.Require().Equal(uint32(1), stat.SecondaryCount)
}

func (s *TestSuite) TestRedundancyCounterPreservesPreUpgradePrimarySwapOut() {
	ctx, overlap, next := s.setupRedundancyTakeover()
	oldCtx := sdk.NewContext(ctx.MultiStore(), ctx.BlockHeader(), false,
		func(_ sdk.Context, name string) bool {
			return name == upgradetypes.Prairie || name == upgradetypes.Manchurian || name == upgradetypes.Hulunbeier
		}, ctx.Logger())
	s.Require().NoError(s.virtualgroupKeeper.SwapAsPrimarySP(oldCtx, overlap, next, 1, false))
	s.Require().Equal(uint32(1), s.virtualgroupKeeper.MustGetGVGStatisticsWithinSP(ctx, overlap.Id).BreakRedundancyReqmtGvgCount)
	// The upgrade repairs the stale record from authoritative GVG roles.
	s.virtualgroupKeeper.RebuildGVGRoleStatistics(ctx)
	s.requireRedundancyExitAllowed(ctx, overlap)
}

func (s *TestSuite) TestRedundancyCounterRebuildAllowsRoleFreeSPExit() {
	ctx, _, _ := s.setupRedundancyTakeover()
	sp := &sptypes.StorageProvider{Id: 99, Status: sptypes.STATUS_IN_SERVICE, OperatorAddress: sample.RandAccAddress().String()}
	s.virtualgroupKeeper.SetGVGStatisticsWithSP(ctx, &types.GVGStatisticsWithinSP{
		StorageProviderId: sp.Id, BreakRedundancyReqmtGvgCount: ^uint32(0),
	})
	s.virtualgroupKeeper.RebuildGVGRoleStatistics(ctx)
	s.spKeeper.EXPECT().GetStorageProviderByOperatorAddr(gomock.Any(), sdk.MustAccAddressFromHex(sp.OperatorAddress)).Return(sp, true)
	s.requireRedundancyExitAllowed(ctx, sp)
}
