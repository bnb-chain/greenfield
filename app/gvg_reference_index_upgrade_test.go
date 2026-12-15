package app_test

import (
	"testing"

	"cosmossdk.io/math"
	dbm "github.com/cometbft/cometbft-db"
	"github.com/cometbft/cometbft/libs/log"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/stretchr/testify/require"

	"github.com/bnb-chain/greenfield/testutil"
	storagetypes "github.com/bnb-chain/greenfield/x/storage/types"
)

func TestGVGReferenceIndexUpgrade(t *testing.T) {
	const chainID = "gvg-reference-index-test"
	app, _, err := testutil.NewTestApp(log.NewNopLogger(), dbm.NewMemDB(), nil, true, chainID)
	require.NoError(t, err)
	ctx := sdk.NewContext(app.CommitMultiStore(), tmproto.Header{ChainID: chainID, Height: 2},
		false, app.UpgradeKeeper.IsUpgraded, app.Logger())
	app.StorageKeeper.SetInternalBucketInfo(ctx, math.NewUint(1), &storagetypes.InternalBucketInfo{
		LocalVirtualGroups: []*storagetypes.LocalVirtualGroup{{Id: 1, GlobalVirtualGroupId: 7}},
	})
	require.Equal(t, uint64(1), app.UpgradeKeeper.GetModuleVersionMap(ctx)[storagetypes.ModuleName])

	app.UpgradeKeeper.ApplyUpgrade(ctx, upgradetypes.Plan{Name: storagetypes.GVGReferenceIndexUpgrade, Height: ctx.BlockHeight()})
	require.True(t, ctx.IsUpgraded(storagetypes.GVGReferenceIndexUpgrade))
	require.Equal(t, uint64(2), app.UpgradeKeeper.GetModuleVersionMap(ctx)[storagetypes.ModuleName])
	found, err := app.StorageKeeper.HasGVGReferences(ctx, 7)
	require.NoError(t, err)
	require.True(t, found)
}
