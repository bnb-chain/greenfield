package app_test

import (
	"testing"

	dbm "github.com/cometbft/cometbft-db"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/libs/log"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/upgrade"
	"github.com/stretchr/testify/require"

	"github.com/bnb-chain/greenfield/sdk/client/test"
	"github.com/bnb-chain/greenfield/testutil"
	storagetypes "github.com/bnb-chain/greenfield/x/storage/types"
)

func TestSponsorPaymentProtectionActivatesAtUpgradeHeight(t *testing.T) {
	const height = 10
	logger := log.NewNopLogger()
	app, _, err := testutil.NewTestApp(logger, dbm.NewMemDB(), nil, true, test.TEST_CHAIN_ID)
	require.NoError(t, err)
	cfg := serverconfig.Config{Upgrade: []serverconfig.UpgradeConfig{{
		Name:   storagetypes.SponsorPaymentProtectionUpgrade,
		Height: height,
	}}}
	require.NoError(t, app.RegisterUpgradeHandlers(test.TEST_CHAIN_ID, &cfg))

	ctx := sdk.NewContext(app.CommitMultiStore(), tmproto.Header{ChainID: test.TEST_CHAIN_ID, Height: height - 1},
		false, app.UpgradeKeeper.IsUpgraded, logger)
	upgrade.BeginBlocker(app.UpgradeKeeper, ctx, abci.RequestBeginBlock{})
	require.False(t, ctx.IsUpgraded(storagetypes.SponsorPaymentProtectionUpgrade))

	ctx = ctx.WithBlockHeight(height)
	upgrade.BeginBlocker(app.UpgradeKeeper, ctx, abci.RequestBeginBlock{})
	require.True(t, ctx.IsUpgraded(storagetypes.SponsorPaymentProtectionUpgrade))
	require.EqualValues(t, height, app.UpgradeKeeper.GetDoneHeight(ctx, storagetypes.SponsorPaymentProtectionUpgrade))
}
