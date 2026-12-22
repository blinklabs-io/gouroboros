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

package conway_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

func TestInputSetTagHandling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		wire       []byte
		conwayErr  string
		shelleyErr string
	}{
		{name: "untagged", wire: []byte{0x80}},
		{
			name: "set tag", wire: []byte{0xd9, 0x01, 0x02, 0x80},
			shelleyErr: "did not expect CBOR tag",
		},
		{
			name: "other tag", wire: []byte{0xd9, 0x01, 0x03, 0x80},
			conwayErr:  "unexpected tag type",
			shelleyErr: "did not expect CBOR tag",
		},
		{
			name: "truncated tag", wire: []byte{0xd9, 0x01},
			conwayErr: "unexpected EOF", shelleyErr: "unexpected EOF",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var conwaySet conway.ConwayTransactionInputSet
			conwayErr := conwaySet.UnmarshalCBOR(tc.wire)
			if tc.conwayErr == "" {
				require.NoError(t, conwayErr)
			} else {
				require.ErrorContains(t, conwayErr, tc.conwayErr)
			}
			var shelleySet shelley.ShelleyTransactionInputSet
			shelleyErr := shelleySet.UnmarshalCBOR(tc.wire)
			if tc.shelleyErr == "" {
				require.NoError(t, shelleyErr)
			} else {
				require.ErrorContains(t, shelleyErr, tc.shelleyErr)
			}
			var genericSet cbor.SetType[uint64]
			genericErr := genericSet.UnmarshalCBOR(tc.wire)
			if tc.conwayErr == "" {
				require.NoError(t, genericErr)
			} else {
				require.ErrorContains(t, genericErr, tc.conwayErr)
			}
		})
	}
}
