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
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

func BenchmarkDijkstraLeiosTransactionDecode(b *testing.B) {
	hexData, err := os.ReadFile(
		"testdata/cardano_ledger_dijkstra_w30_tx.hex",
	)
	require.NoError(b, err)
	txCbor, err := hex.DecodeString(strings.TrimSpace(string(hexData)))
	require.NoError(b, err)
	placeholder := []byte{0x42, 0x7b, 0x7d}
	validHash := append([]byte{0x58, 0x20}, make([]byte, 32)...)
	txCbor = bytes.ReplaceAll(txCbor, placeholder, validHash)
	txCbor = stripLegacyAccountBalanceIntervals(b, txCbor)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, err := NewDijkstraTransactionFromCbor(txCbor)
		require.NoError(b, err)
	}
}

func BenchmarkDijkstraMusashiBlockTransactionDecode(b *testing.B) {
	txCbor := loadMusashiBlockTransactionCbor(b)
	b.SetBytes(int64(len(txCbor)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, err := NewDijkstraBlockTransactionFromCbor(txCbor)
		require.NoError(b, err)
	}
}

func BenchmarkDijkstraMusashiBlockBodyDecode(b *testing.B) {
	txCbor := loadMusashiBlockTransactionCbor(b)
	blockBody := make([]byte, 0, len(txCbor)+4)
	blockBody = append(blockBody, 0x83, 0x81)
	blockBody = append(blockBody, txCbor...)
	blockBody = append(blockBody, 0xf6, 0xf6)
	b.SetBytes(int64(len(blockBody)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var body DijkstraBlockBody
		require.NoError(b, body.UnmarshalCBOR(blockBody))
	}
}

// loadMusashiBlockTransactionCbor returns the Musashi devnet transaction with
// its native script hashes, which the devnet wrote as indefinite-length byte
// strings, written as definite-length byte strings, the only form the decoders
// accept.
func loadMusashiBlockTransactionCbor(t testing.TB) []byte {
	t.Helper()
	hexData, err := os.ReadFile(
		"testdata/musashi_eb_e88834bf_tx914.hex",
	)
	require.NoError(t, err)
	txCbor, err := hex.DecodeString(strings.TrimSpace(string(hexData)))
	require.NoError(t, err)
	definite, _, _ := coalesceIndefiniteByteStrings(t, txCbor, 0)
	return definite
}

func TestDijkstraMusashiBlockTransactionDecodeMatchesBlockBody(t *testing.T) {
	txCbor := loadMusashiBlockTransactionCbor(t)
	direct, err := NewDijkstraBlockTransactionFromCbor(txCbor)
	require.NoError(t, err)
	bodyCbor := make([]byte, 0, len(txCbor)+4)
	bodyCbor = append(bodyCbor, 0x83, 0x81)
	bodyCbor = append(bodyCbor, txCbor...)
	bodyCbor = append(bodyCbor, 0xf6, 0xf6)
	var body DijkstraBlockBody
	require.NoError(t, body.UnmarshalCBOR(bodyCbor))
	require.Len(t, body.Transactions, 1)
	require.Equal(t, body.Transactions[0].Cbor(), direct.Cbor())
	require.Equal(t, body.Transactions[0].Body.Cbor(), direct.Body.Cbor())
	require.Equal(t, body.Transactions[0].WitnessSet.Cbor(), direct.WitnessSet.Cbor())
	require.Equal(t, body.Transactions[0].Id(), direct.Id())
	require.Equal(t, body.Transactions[0].TxIsValid, direct.TxIsValid)
}

// The decoders scan their input for indefinite-length containers before
// decoding, so these inputs have none and measure the cost of that scan.
func BenchmarkDijkstraBlockDecodeDefinite(b *testing.B) {
	for _, fixture := range musashiCertRbFixtures {
		blockCbor := mustLoadCertRb(b, fixture.file)
		b.Run(fixture.file, func(b *testing.B) {
			b.SetBytes(int64(len(blockCbor)))
			b.ReportAllocs()
			for b.Loop() {
				_, err := NewDijkstraBlockFromCbor(
					blockCbor,
					common.VerifyConfig{SkipBodyHashValidation: true},
				)
				require.NoError(b, err)
			}
		})
	}
}

func BenchmarkDijkstraHeaderDecodeDefinite(b *testing.B) {
	blockCbor := mustLoadCertRb(b, musashiCertRbFixtures[0].file)
	var top []cbor.RawMessage
	_, err := cbor.Decode(blockCbor, &top)
	require.NoError(b, err)
	require.Len(b, top, 2)
	b.SetBytes(int64(len(top[0])))
	b.ReportAllocs()
	for b.Loop() {
		var header DijkstraBlockHeader
		require.NoError(b, header.UnmarshalCBOR(top[0]))
	}
}

func mustLoadCertRb(b *testing.B, file string) []byte {
	b.Helper()
	hexData, err := os.ReadFile(filepath.Join("testdata", file))
	require.NoError(b, err)
	wrapped, err := hex.DecodeString(strings.TrimSpace(string(hexData)))
	require.NoError(b, err)
	var wrapper []cbor.RawMessage
	_, err = cbor.DecodeExact(wrapped, &wrapper)
	require.NoError(b, err)
	require.Len(b, wrapper, 2)
	return wrapper[1]
}
