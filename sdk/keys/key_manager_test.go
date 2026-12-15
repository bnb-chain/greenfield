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
	// Public 24-word BIP-39 test vector for m/44'/60'/0'/0/0.
	mnemonic, err := bip39.NewMnemonic(make([]byte, 32))
	require.NoError(t, err)
	keyManager, err := NewMnemonicKeyManager(mnemonic)
	require.NoError(t, err)
	address := keyManager.GetAddr().String()
	assert.Equal(t, "0xF278cF59F82eDcf871d630F28EcC8056f25C1cdb", address)
}

func TestCreateBlsKeyManagerFromPrivateKeyHex(t *testing.T) {
	blsPrivKey, _ := bls.RandKey()
	blsPubKey := hex.EncodeToString(blsPrivKey.PublicKey().Marshal())
	km, err := NewBlsPrivateKeyManager(hex.EncodeToString(blsPrivKey.Marshal()))
	assert.NoError(t, err)
	assert.Equal(t, blsPubKey, hex.EncodeToString(km.PubKey().Bytes()))
}

func TestStringDoesNotLeakMnemonic(t *testing.T) {
	entropy, err := bip39.NewEntropy(256)
	require.NoError(t, err)
	mnemonic, err := bip39.NewMnemonic(entropy)
	require.NoError(t, err)
	km, err := NewMnemonicKeyManager(mnemonic)
	require.NoError(t, err)
	assert.False(t, strings.Contains(fmt.Sprintf("%v", km), mnemonic))

	blsKm, err := NewBlsMnemonicKeyManager(mnemonic)
	require.NoError(t, err)
	assert.False(t, strings.Contains(fmt.Sprintf("%v", blsKm), mnemonic))
}
