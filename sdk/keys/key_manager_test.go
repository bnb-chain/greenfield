package keys

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/cosmos/cosmos-sdk/crypto/keys/eth/ethsecp256k1"
	"github.com/cosmos/go-bip39"
	"github.com/prysmaticlabs/prysm/v5/crypto/bls"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateKeyManagerFromPrivateKeyHex(t *testing.T) {
	planText := []byte("Test")
	raw, err := ethsecp256k1.GenPrivKey()
	require.NoError(t, err)
	keyManager, err := NewPrivateKeyManager(hex.EncodeToString(raw.Bytes()))
	assert.NoError(t, err)
	sigs, err := keyManager.Sign(planText)
	assert.NoError(t, err)
	valid := keyManager.PubKey().VerifySignature(planText, sigs)
	assert.True(t, valid)
}

func TestCreateKeyManagerFromMnemonic(t *testing.T) {
	// BIP-39 zero-entropy test vector, Ethereum derivation path m/44'/60'/0'/0/0.
	mnemonic, err := bip39.NewMnemonic(make([]byte, 16))
	require.NoError(t, err)
	keyManager, err := NewMnemonicKeyManager(mnemonic)
	assert.NoError(t, err)
	address := keyManager.GetAddr().String()
	assert.Equal(t, "0x9858effd232b4033e47d90003d41ec34ecaeda94", strings.ToLower(address))
}

func TestCreateBlsKeyManagerFromPrivateKeyHex(t *testing.T) {
	blsPrivKey, _ := bls.RandKey()
	blsPubKey := hex.EncodeToString(blsPrivKey.PublicKey().Marshal())
	km, err := NewBlsPrivateKeyManager(hex.EncodeToString(blsPrivKey.Marshal()))
	assert.NoError(t, err)
	assert.Equal(t, blsPubKey, hex.EncodeToString(km.PubKey().Bytes()))
}

func TestStringDoesNotLeakMnemonic(t *testing.T) {
	mnemonic := newTestMnemonic(t)
	km, err := NewMnemonicKeyManager(mnemonic)
	assert.NoError(t, err)
	assert.NotContains(t, fmt.Sprintf("%v", km), mnemonic)

	blsMnemonic := newTestMnemonic(t)
	blsKm, err := NewBlsMnemonicKeyManager(blsMnemonic)
	assert.NoError(t, err)
	assert.NotContains(t, fmt.Sprintf("%v", blsKm), blsMnemonic)
}

func newTestMnemonic(t *testing.T) string {
	t.Helper()
	entropy, err := bip39.NewEntropy(256)
	require.NoError(t, err)
	mnemonic, err := bip39.NewMnemonic(entropy)
	require.NoError(t, err)
	return mnemonic
}
