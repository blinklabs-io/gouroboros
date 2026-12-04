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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

// TestOutputUtxorpcDatumPresence checks that every era's output leaves the
// UTxO RPC Datum unset when the output has no datum, and sets it when the
// output carries a datum hash or an inline datum.
func TestOutputUtxorpcDatumPresence(t *testing.T) {
	t.Parallel()
	addr := append(
		[]byte{0x60},
		bytes.Repeat([]byte{0x01}, common.AddressHashSize)...,
	)
	datumHash := bytes.Repeat([]byte{0x02}, 32)
	inlineDatum := []byte{0xd8, 0x79, 0x9f, 0x18, 0x2a, 0xff}
	enc := func(v any) []byte {
		ret, err := cbor.Encode(v)
		require.NoError(t, err)
		return ret
	}
	arrayNoDatum := enc([]any{addr, uint64(1_000_000)})
	arrayHash := enc([]any{addr, uint64(1_000_000), datumHash})
	mapNoDatum := enc(map[uint]any{0: addr, 1: uint64(1_000_000)})
	mapHash := enc(map[uint]any{
		0: addr,
		1: uint64(1_000_000),
		2: []any{uint64(0), datumHash},
	})
	mapInline := enc(map[uint]any{
		0: addr,
		1: uint64(1_000_000),
		2: []any{
			uint64(1),
			cbor.Tag{Number: cbor.CborTagCbor, Content: inlineDatum},
		},
	})
	decode := map[string]func([]byte) (common.TransactionOutput, error){
		"Shelley": func(d []byte) (common.TransactionOutput, error) {
			return shelley.NewShelleyTransactionOutputFromCbor(d)
		},
		"Mary": func(d []byte) (common.TransactionOutput, error) {
			return mary.NewMaryTransactionOutputFromCbor(d)
		},
		"Alonzo": func(d []byte) (common.TransactionOutput, error) {
			return alonzo.NewAlonzoTransactionOutputFromCbor(d)
		},
		"Babbage": func(d []byte) (common.TransactionOutput, error) {
			return babbage.NewBabbageTransactionOutputFromCbor(d)
		},
		"Dijkstra": func(d []byte) (common.TransactionOutput, error) {
			var o dijkstra.DijkstraTransactionOutput
			_, err := cbor.Decode(d, &o)
			return &o, err
		},
	}
	testDefs := []struct {
		name      string
		era       string
		cbor      []byte
		wantDatum bool
	}{
		{"Shelley array", "Shelley", arrayNoDatum, false},
		{"Mary array", "Mary", arrayNoDatum, false},
		{"Alonzo array no datum", "Alonzo", arrayNoDatum, false},
		{"Alonzo array datum hash", "Alonzo", arrayHash, true},
		{"Babbage array no datum", "Babbage", arrayNoDatum, false},
		{"Babbage array datum hash", "Babbage", arrayHash, true},
		{"Babbage map no datum", "Babbage", mapNoDatum, false},
		{"Babbage map datum hash", "Babbage", mapHash, true},
		{"Babbage map inline datum", "Babbage", mapInline, true},
		{"Dijkstra array no datum", "Dijkstra", arrayNoDatum, false},
		{"Dijkstra array datum hash", "Dijkstra", arrayHash, true},
		{"Dijkstra map no datum", "Dijkstra", mapNoDatum, false},
		{"Dijkstra map datum hash", "Dijkstra", mapHash, true},
		{"Dijkstra map inline datum", "Dijkstra", mapInline, true},
	}
	for _, testDef := range testDefs {
		t.Run(testDef.name, func(t *testing.T) {
			t.Parallel()
			output, err := decode[testDef.era](testDef.cbor)
			require.NoError(t, err)
			got, err := output.Utxorpc()
			require.NoError(t, err)
			if !testDef.wantDatum {
				require.Nil(t, got.Datum)
				return
			}
			require.NotNil(t, got.Datum)
			require.Equal(t, output.DatumHash().Bytes(), got.Datum.Hash)
			if output.Datum() != nil {
				require.Equal(t, inlineDatum, got.Datum.OriginalCbor)
			} else {
				require.Nil(t, got.Datum.Payload)
			}
		})
	}
}
