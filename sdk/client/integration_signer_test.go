package client

import (
	"encoding/hex"
	"os"
	"testing"

	"github.com/cosmos/cosmos-sdk/crypto/keys/eth/ethsecp256k1"

	"github.com/bnb-chain/greenfield/sdk/keys"
)

func localIntegrationSigner(t *testing.T) keys.KeyManager {
	t.Helper()
	raw := os.Getenv("GREENFIELD_TEST_PRIVATE_KEY")
	if raw == "" {
		t.Skip("set GREENFIELD_TEST_PRIVATE_KEY for a funded local test account")
	}
	key, err := keys.NewPrivateKeyManager(raw)
	if err != nil {
		t.Fatal("invalid GREENFIELD_TEST_PRIVATE_KEY")
	}
	return key
}

func ephemeralIntegrationSigner(t *testing.T) keys.KeyManager {
	t.Helper()
	raw, err := ethsecp256k1.GenPrivKey()
	if err != nil {
		t.Fatal("could not generate test key")
	}
	key, err := keys.NewPrivateKeyManager(hex.EncodeToString(raw.Bytes()))
	if err != nil {
		t.Fatal("could not initialize test signer")
	}
	return key
}
