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
	"bytes"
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

// TestInputSetTagNonEmpty checks that decoding a non-empty set yields the
// element and that re-encoding keeps the tagged or untagged form. The
// Conway set re-encodes from its items using the remembered form; the
// generic set and the Shelley set return the bytes they were decoded from.
func TestInputSetTagNonEmpty(t *testing.T) {
	t.Parallel()
	txHash := bytes.Repeat([]byte{0x11}, 32)
	// [[h'11..11', 1]]
	untagged := append([]byte{0x81, 0x82, 0x58, 0x20}, txHash...)
	untagged = append(untagged, 0x01)
	// 258([[h'11..11', 1]])
	tagged := append([]byte{0xd9, 0x01, 0x02}, untagged...)

	for _, tc := range []struct {
		name string
		wire []byte
	}{
		{name: "untagged", wire: untagged},
		{name: "tagged", wire: tagged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var conwaySet conway.ConwayTransactionInputSet
			require.NoError(t, conwaySet.UnmarshalCBOR(tc.wire))
			conwayItems := conwaySet.Items()
			require.Len(t, conwayItems, 1)
			require.Equal(t, txHash, conwayItems[0].Id().Bytes())
			require.Equal(t, uint32(1), conwayItems[0].Index())
			conwayOut, err := conwaySet.MarshalCBOR()
			require.NoError(t, err)
			require.Equal(t, tc.wire, conwayOut)

			var genericSet cbor.SetType[shelley.ShelleyTransactionInput]
			require.NoError(t, genericSet.UnmarshalCBOR(tc.wire))
			genericItems := genericSet.Items()
			require.Len(t, genericItems, 1)
			require.Equal(t, txHash, genericItems[0].Id().Bytes())
			require.Equal(t, uint32(1), genericItems[0].Index())
			genericOut, err := genericSet.MarshalCBOR()
			require.NoError(t, err)
			require.Equal(t, tc.wire, genericOut)

			var shelleySet shelley.ShelleyTransactionInputSet
			shelleyErr := shelleySet.UnmarshalCBOR(tc.wire)
			if bytes.Equal(tc.wire, tagged) {
				require.ErrorContains(t, shelleyErr, "did not expect CBOR tag")
				return
			}
			require.NoError(t, shelleyErr)
			shelleyItems := shelleySet.Items()
			require.Len(t, shelleyItems, 1)
			require.Equal(t, txHash, shelleyItems[0].Id().Bytes())
			shelleyOut, err := shelleySet.MarshalCBOR()
			require.NoError(t, err)
			require.Equal(t, tc.wire, shelleyOut)
		})
	}
}

// TestInputSetRejectsNullAndUndefined checks that untagged CBOR null and
// undefined are refused rather than decoded as an empty set.
func TestInputSetRejectsNullAndUndefined(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		wire []byte
	}{
		{name: "null", wire: []byte{0xf6}},
		{name: "undefined", wire: []byte{0xf7}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var conwaySet conway.ConwayTransactionInputSet
			require.Error(t, conwaySet.UnmarshalCBOR(tc.wire))
			var shelleySet shelley.ShelleyTransactionInputSet
			require.Error(t, shelleySet.UnmarshalCBOR(tc.wire))
			var genericSet cbor.SetType[shelley.ShelleyTransactionInput]
			require.Error(t, genericSet.UnmarshalCBOR(tc.wire))
		})
	}
}
