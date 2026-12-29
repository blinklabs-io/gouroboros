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

// TestDijkstraDecodeMusashiTxWithIndefiniteNativeScriptKeyHashes decodes
// transaction 914 (zero-based) of endorser block
// e88834bfd0402ae928ff948d3bbfc6e9047a9d63f0dca6bed0b1e267738e1566 (slot
// 378312), certified on the Musashi Leios devnet by a node running an earlier
// ledger version. Its auxiliary data holds 42 native scripts in which 18 key
// hashes and 13 require-guard credential hashes are indefinite-length byte
// strings. The reference ledger's decodeBytes accepts only definite-length
// byte strings, so the transaction is refused as written and decodes once
// those 31 byte strings are definite-length.
func TestDijkstraDecodeMusashiTxWithIndefiniteNativeScriptKeyHashes(
	t *testing.T,
) {
	t.Parallel()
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
	wrap := func(tx []byte) []byte {
		return slices.Concat([]byte{0x83, 0x81}, tx, []byte{0xf6, 0xf6})
	}
	var rejected DijkstraBlockBody
	require.ErrorContains(
		t,
		rejected.UnmarshalCBOR(wrap(txCbor)),
		definiteBytesError,
	)

	definite, _, count := coalesceIndefiniteByteStrings(t, txCbor, 0)
	require.Equal(t, 31, count)
	var body DijkstraBlockBody
	require.NoError(t, body.UnmarshalCBOR(wrap(definite)))
	require.Len(t, body.Transactions, 1)
	tx := &body.Transactions[0]
	require.True(t, tx.IsValid())
	require.NotNil(t, tx.AuxiliaryData())
	scripts, err := tx.AuxiliaryData().NativeScripts()
	require.NoError(t, err)
	require.Len(t, scripts, 42)
	for _, era := range []common.AuxiliaryDataEra{
		common.AuxiliaryDataEraConway,
		common.AuxiliaryDataEraDijkstra,
	} {
		// The auxiliary data of the as-written transaction.
		_, err = common.DecodeAuxiliaryDataForEra(auxDataOf(t, txCbor), era)
		require.ErrorContains(t, err, definiteBytesError)
	}
}

// auxDataOf returns the auxiliary data of a block_transaction.
func auxDataOf(t *testing.T, tx []byte) []byte {
	t.Helper()
	var parts []cbor.RawMessage
	_, err := cbor.Decode(tx, &parts)
	require.NoError(t, err)
	require.Len(t, parts, 4)
	return parts[2]
}

// TestWitnessSetIndefiniteNativeScriptKeyHashEra decodes a witness set
// holding a native script with an indefinite-length key hash as Conway and as
// Dijkstra. Neither accepts it.
func TestWitnessSetIndefiniteNativeScriptKeyHashEra(t *testing.T) {
	t.Parallel()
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
	require.ErrorContains(t, err, "expected a definite-length byte string")
}
