// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package dijkstra

import (
	"encoding/hex"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/blake2b"
)

// indefiniteField reports whether field index of the CBOR array raw is an
// indefinite-length byte string. The transaction below uses non-canonical
// array and integer headers, so the field is located by decoding.
func indefiniteField(t *testing.T, raw []byte, index int) bool {
	t.Helper()
	fields := make([]cbor.RawMessage, 0, index+1)
	_, err := cbor.Decode(raw, &fields)
	require.NoError(t, err)
	if len(fields) <= index {
		t.Fatalf("CBOR array has %d fields, want index %d", len(fields), index)
	}
	field := fields[index]
	return len(field) > 0 && field[0] == 0x5f
}

// countIndefiniteHashes counts the pubkey key hashes ([0, (_ ...)]) and the
// require-guard credential hashes ([6, [type, (_ ...)]]) encoded as
// indefinite-length byte strings.
func countIndefiniteHashes(
	t *testing.T,
	scripts []common.NativeScript,
) (int, int) {
	t.Helper()
	pubkeys, guards := 0, 0
	for _, script := range scripts {
		var children []common.NativeScript
		switch item := script.Item().(type) {
		case *common.NativeScriptPubkey:
			if indefiniteField(t, script.Cbor(), 1) {
				pubkeys++
			}
		case *common.NativeScriptRequireGuard:
			if indefiniteField(t, item.Credential.Cbor(), 1) {
				guards++
			}
		case *common.NativeScriptAll:
			children = item.Scripts
		case *common.NativeScriptAny:
			children = item.Scripts
		case *common.NativeScriptNofK:
			children = item.Scripts
		}
		p, g := countIndefiniteHashes(t, children)
		pubkeys, guards = pubkeys+p, guards+g
	}
	return pubkeys, guards
}

// TestDijkstraDecodeMusashiTxWithIndefiniteNativeScriptKeyHashes decodes
// transaction 914 (zero-based) of endorser block
// e88834bfd0402ae928ff948d3bbfc6e9047a9d63f0dca6bed0b1e267738e1566 (slot
// 378312), certified on the Musashi Leios devnet and accepted by the reference
// nodes. Its auxiliary data holds 42 native scripts in which 18 key hashes
// and 13 require-guard credential hashes are indefinite-length byte strings.
// The reference ledger reads byte strings with decodeBytesDefOrIndef from
// protocol version 12, so the Dijkstra decoder must accept them; the same
// auxiliary data stays invalid in Conway.
func TestDijkstraDecodeMusashiTxWithIndefiniteNativeScriptKeyHashes(
	t *testing.T,
) {
	hexData, err := os.ReadFile(
		"testdata/musashi_eb_e88834bf_tx914.hex",
	)
	require.NoError(t, err)
	txCbor, err := hex.DecodeString(strings.TrimSpace(string(hexData)))
	require.NoError(t, err)
	// The endorser block lists the transaction by the Blake2b-256 hash of
	// its full CBOR.
	txHash := blake2b.Sum256(txCbor)
	require.Equal(
		t,
		"7ba7ca7946e04b2fcb5ef4b5239aee9162a315565b94f860981300007e95890d",
		hex.EncodeToString(txHash[:]),
	)

	// Endorser block transactions are block_transactions
	// ([body, witnesses, auxiliary data, is_valid]); decode it inside a block
	// body [[tx], nil, nil].
	blockBody := slices.Concat([]byte{0x83, 0x81}, txCbor, []byte{0xf6, 0xf6})
	var body DijkstraBlockBody
	require.NoError(t, body.UnmarshalCBOR(blockBody))
	require.Len(t, body.Transactions, 1)
	tx := &body.Transactions[0]
	require.True(t, tx.IsValid())
	require.NotNil(t, tx.AuxiliaryData())
	scripts, err := tx.AuxiliaryData().NativeScripts()
	require.NoError(t, err)
	require.Len(t, scripts, 42)
	pubkeys, guards := countIndefiniteHashes(t, scripts)
	require.Equal(t, 18, pubkeys)
	require.Equal(t, 13, guards)

	auxCbor := tx.AuxiliaryData().Cbor()
	_, err = common.DecodeAuxiliaryDataForEra(
		auxCbor,
		common.AuxiliaryDataEraDijkstra,
	)
	require.NoError(t, err)
	_, err = common.DecodeAuxiliaryDataForEra(
		auxCbor,
		common.AuxiliaryDataEraConway,
	)
	require.ErrorContains(t, err, "expected a definite-length byte string")
}

// TestWitnessSetIndefiniteNativeScriptKeyHashEra decodes the same witness
// set, holding a native script with an indefinite-length key hash, as Conway
// and as Dijkstra. Only Dijkstra accepts it.
func TestWitnessSetIndefiniteNativeScriptKeyHashEra(t *testing.T) {
	keyHash := make([]byte, common.Blake2b224Size)
	for i := range keyHash {
		keyHash[i] = byte(i + 1)
	}
	// {1: [[0, (_ h'<28 bytes>')]]}
	witnessSet := slices.Concat(
		[]byte{0xa1, 0x01, 0x81, 0x82, 0x00, 0x5f, 0x58, 0x1c},
		keyHash,
		[]byte{0xff},
	)

	var conwayWitnessSet conway.ConwayTransactionWitnessSet
	_, err := cbor.Decode(witnessSet, &conwayWitnessSet)
	require.ErrorContains(t, err, "expected a definite-length byte string")

	var dijkstraWitnessSet DijkstraTransactionWitnessSet
	_, err = cbor.Decode(witnessSet, &dijkstraWitnessSet)
	require.NoError(t, err)
	scripts := dijkstraWitnessSet.NativeScripts()
	require.Len(t, scripts, 1)
	pubkey, ok := scripts[0].Item().(*common.NativeScriptPubkey)
	require.True(t, ok)
	require.Equal(t, keyHash, pubkey.Hash)
}
