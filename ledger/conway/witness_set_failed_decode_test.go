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

package conway

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// A failed decode must leave a previously decoded witness set, including its
// stored CBOR, exactly as it was.
func TestConwayWitnessSetFailedDecodeKeepsPreviousValue(t *testing.T) {
	t.Parallel()

	seedKeyHash := make([]byte, 28)
	seedKeyHash[0] = 0xaa
	seed, err := cbor.Encode(map[uint]any{
		1: []any{[]any{uint64(0), seedKeyHash}},
		3: []any{[]byte{0x01}},
	})
	require.NoError(t, err)

	badKeyHash := make([]byte, 28)
	badNative, err := cbor.Encode(map[uint]any{
		// Constructor 6 is not supported in the Conway era.
		1: []any{[]any{uint64(6), []any{uint64(0), badKeyHash}}},
	})
	require.NoError(t, err)
	badRedeemerTag, err := cbor.Encode(map[uint]any{
		5: map[common.RedeemerKey]any{
			{Tag: common.RedeemerTagObserve}: []any{uint64(0), []uint64{0, 0}},
		},
	})
	require.NoError(t, err)

	tests := []struct {
		name    string
		input   []byte
		wantErr string
	}{
		{
			name: "decode failure",
			// Field 0 holds an integer instead of a vkey witness.
			input:   []byte{0xa1, 0x00, 0x81, 0x01},
			wantErr: "vkey witness must be a CBOR array",
		},
		{
			name:    "native script constructor",
			input:   badNative,
			wantErr: "native script constructor 6",
		},
		{
			name:    "redeemer tag",
			input:   badRedeemerTag,
			wantErr: "unsupported redeemer tag 6",
		},
		{
			name: "duplicate plutus script",
			input: duplicateTaggedWitnessSetFieldCbor(
				0x03,
				[]byte{0x41, 0x02},
			),
			wantErr: "duplicate member in set",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var ws ConwayTransactionWitnessSet
			require.NoError(t, ws.UnmarshalCBOR(seed))
			require.Len(t, ws.NativeScripts(), 1)
			require.Len(t, ws.PlutusV1Scripts(), 1)
			require.Equal(t, seed, ws.Cbor())
			previous := ws

			err := ws.UnmarshalCBOR(tt.input)
			require.Error(t, err)
			require.ErrorContains(t, err, tt.wantErr)

			require.Equal(t, seed, ws.Cbor())
			require.Len(t, ws.NativeScripts(), 1)
			require.Len(t, ws.PlutusV1Scripts(), 1)
			require.Equal(t, previous.NativeScripts(), ws.NativeScripts())
			require.Equal(t, previous.PlutusV1Scripts(), ws.PlutusV1Scripts())
			require.Equal(t, previous, ws)
		})
	}
}
