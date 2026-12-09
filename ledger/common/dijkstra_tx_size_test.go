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

package common_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/stretchr/testify/require"
)

// A Dijkstra transaction is measured as a one-byte array header plus its
// body, witness set and auxiliary data, whichever valid envelope carried it:
// the mempool form with or without IsValid before the auxiliary data, or the
// block form with IsValid after it, under any outer-array framing.
func TestTxSizeFromCborDijkstraIgnoresEnvelopeAndFraming(t *testing.T) {
	t.Parallel()
	body := []byte{0xa3, 0x00, 0x80, 0x01, 0x80, 0x02, 0x00}
	witnessSet := []byte{0xa0}
	auxiliaries := [][]byte{{0xf6}, {0xa1, 0x00, 0x00}}
	forms := []struct {
		name       string
		components func(aux []byte) [][]byte
	}{
		{"mempool without IsValid", func(aux []byte) [][]byte {
			return [][]byte{body, witnessSet, aux}
		}},
		{"mempool with IsValid", func(aux []byte) [][]byte {
			return [][]byte{body, witnessSet, {0xf5}, aux}
		}},
		{"block", func(aux []byte) [][]byte {
			return [][]byte{body, witnessSet, aux, {0xf5}}
		}},
	}
	framings := []struct {
		name   string
		header func(n byte) []byte
		end    []byte
	}{
		{"definite", func(n byte) []byte { return []byte{0x80 + n} }, nil},
		{"wide definite", func(n byte) []byte { return []byte{0x98, n} }, nil},
		{
			"widest definite",
			func(n byte) []byte { return []byte{0x99, 0x00, n} },
			nil,
		},
		{"indefinite", func(byte) []byte { return []byte{0x9f} }, []byte{0xff}},
	}
	for _, form := range forms {
		for _, aux := range auxiliaries {
			want := 1 + len(body) + len(witnessSet) + len(aux)
			components := form.components(aux)
			for _, framing := range framings {
				parts := append(
					[][]byte{framing.header(byte(len(components)))},
					components...,
				)
				wire := concatenateBytes(append(parts, framing.end)...)
				require.Equal(
					t,
					want,
					common.TxSizeFromCbor(dijkstra.TxTypeDijkstra, wire),
					"%s, %s framing, aux % x",
					form.name,
					framing.name,
					aux,
				)
			}
		}
	}
}

// CBOR that is not a Dijkstra transaction envelope keeps its received length.
func TestTxSizeFromCborDijkstraKeepsLengthOutsideEnvelope(t *testing.T) {
	t.Parallel()
	body := []byte{0xa0}
	witnessSet := []byte{0xa0}
	cases := map[string][]byte{
		"not CBOR": {0xff},
		"two components": concatenateBytes(
			[]byte{0x82}, body, witnessSet,
		),
		"four components without IsValid": concatenateBytes(
			[]byte{0x84}, body, witnessSet, []byte{0xf6, 0xf6},
		),
		"trailing bytes": concatenateBytes(
			[]byte{0x83}, body, witnessSet, []byte{0xf6, 0x00},
		),
	}
	for name, wire := range cases {
		require.Equal(
			t,
			len(wire),
			common.TxSizeFromCbor(dijkstra.TxTypeDijkstra, wire),
			name,
		)
	}
}
