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

package ledger_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// indefiniteTxArray re-frames a definite-length transaction array (0x83 or
// 0x84 header) as an indefinite-length one with the same components.
func indefiniteTxArray(t *testing.T, txCbor []byte) []byte {
	t.Helper()
	require.Contains(t, []byte{0x83, 0x84}, txCbor[0])
	ret := make([]byte, 0, len(txCbor)+1)
	ret = append(ret, 0x9f)
	ret = append(ret, txCbor[1:]...)
	return append(ret, 0xff)
}

func TestDetermineTransactionTypeIndefiniteArray(t *testing.T) {
	t.Parallel()
	dijkstraTx, err := cbor.Encode([]any{
		map[uint]any{
			0: []any{},
			1: []any{},
			2: uint64(0),
			25: map[cbor.ByteString]uint64{
				cbor.NewByteString(
					append(
						[]byte{0xe0},
						bytes.Repeat([]byte{0x01}, common.AddressHashSize)...,
					),
				): 100,
			},
		},
		map[uint]any{},
		nil,
	})
	require.NoError(t, err)
	testDefs := []struct {
		name   string
		txCbor []byte
		txType uint
	}{
		{"Shelley", mustHex(t, shelleyTxCborHex), ledger.TxTypeShelley},
		{"Allegra", mustHex(t, allegraTxCborHex), ledger.TxTypeShelley},
		{"Mary", mustHex(t, maryTxCborHex), ledger.TxTypeShelley},
		{"Alonzo", mustHex(t, alonzoTxCborHex), ledger.TxTypeConway},
		{"Babbage", mustHex(t, babbageTxCborHex), ledger.TxTypeConway},
		{"Conway", mustHex(t, conwayTxCborHex), ledger.TxTypeConway},
		{"Dijkstra", dijkstraTx, ledger.TxTypeDijkstra},
	}
	for _, testDef := range testDefs {
		t.Run(testDef.name, func(t *testing.T) {
			t.Parallel()
			definiteType, err := ledger.DetermineTransactionType(
				testDef.txCbor,
			)
			require.NoError(t, err)
			require.Equal(t, testDef.txType, definiteType)

			indefCbor := indefiniteTxArray(t, testDef.txCbor)
			txType, err := ledger.DetermineTransactionType(indefCbor)
			require.NoError(t, err)
			require.Equal(t, definiteType, txType)

			tx, err := ledger.NewTransactionFromCbor(txType, indefCbor)
			require.NoError(t, err)
			require.Equal(t, indefCbor, tx.Cbor())
			definiteTx, err := ledger.NewTransactionFromCbor(
				definiteType,
				testDef.txCbor,
			)
			require.NoError(t, err)
			require.Equal(t, definiteTx.Hash(), tx.Hash())
		})
	}
}

func TestDetermineTransactionTypeIndefiniteArrayRejectsMalformed(
	t *testing.T,
) {
	t.Parallel()
	conway := mustHex(t, conwayTxCborHex)
	indef := indefiniteTxArray(t, conway)
	for name, data := range map[string][]byte{
		"unterminated":   indef[:len(indef)-1],
		"trailing bytes": append(append([]byte(nil), indef...), 0x00),
		"empty":          {0x9f, 0xff},
	} {
		_, err := ledger.DetermineTransactionType(data)
		require.Error(t, err, name)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	ret, err := hex.DecodeString(s)
	require.NoError(t, err)
	return ret
}
