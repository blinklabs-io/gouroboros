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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

// fourComponentBodyCbor encodes block_body =
// [invalid_transactions / nil, [* transaction], leios_certificate / nil,
// peras_certificate / nil] with txCount three-field transactions.
func fourComponentBodyCbor(t *testing.T, invalid any, txCount int) []byte {
	t.Helper()
	txs := make([]any, txCount)
	for i := range txs {
		txs[i] = minimalTxParts()
	}
	raw, err := cbor.Encode([]any{invalid, txs, nil, nil})
	require.NoError(t, err)
	return raw
}

func TestDijkstraBlockBodyDecodesFourComponentBody(t *testing.T) {
	t.Parallel()
	raw := fourComponentBodyCbor(t, nil, 2)

	var body DijkstraBlockBody
	require.NoError(t, body.UnmarshalCBOR(raw))
	require.Len(t, body.Transactions, 2)
	require.Empty(t, body.InvalidTransactions)
	for _, tx := range body.Transactions {
		require.True(t, tx.IsValid())
	}
	require.Nil(t, body.LeiosCertificate)
	require.Nil(t, body.PerasCertificate)
	encoded, err := body.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, raw, encoded)
}

func TestDijkstraBlockBodyAppliesInvalidTransactionIndexSet(t *testing.T) {
	t.Parallel()
	tagged := cbor.RawMessage{0xd9, 0x01, 0x02, 0x82, 0x01, 0x00}
	for name, invalid := range map[string]any{
		"untagged unsorted": []uint64{1, 0},
		"tagged unsorted":   tagged,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw := fourComponentBodyCbor(t, invalid, 3)
			var body DijkstraBlockBody
			require.NoError(t, body.UnmarshalCBOR(raw))
			require.Len(t, body.Transactions, 3)
			require.False(t, body.Transactions[0].IsValid())
			require.False(t, body.Transactions[1].IsValid())
			require.True(t, body.Transactions[2].IsValid())
			require.ElementsMatch(t, []uint{0, 1}, body.InvalidTransactions)
			encoded, err := body.MarshalCBOR()
			require.NoError(t, err)
			require.Equal(t, raw, encoded)
		})
	}
}

func TestDijkstraBlockBodyRejectsMalformedFourComponentBody(t *testing.T) {
	t.Parallel()
	withIsValid := []any{
		minimalTxBody(), minimalWitnessSet(), true, nil,
	}
	isValidBody, err := cbor.Encode([]any{nil, []any{withIsValid}, nil, nil})
	require.NoError(t, err)
	trailingIsValid, err := cbor.Encode([]any{
		nil,
		[]any{[]any{minimalTxBody(), minimalWitnessSet(), nil, true}},
		nil,
		nil,
	})
	require.NoError(t, err)
	tests := map[string]struct {
		raw  []byte
		want string
	}{
		"index out of range": {
			fourComponentBodyCbor(t, []uint64{1}, 1), "out of range",
		},
		"index equals length": {
			fourComponentBodyCbor(t, []uint64{2}, 2), "out of range",
		},
		"duplicate index": {
			fourComponentBodyCbor(t, []uint64{0, 0}, 1), "duplicate",
		},
		"empty index set": {
			fourComponentBodyCbor(t, []uint64{}, 1), "must not be empty",
		},
		"index above uint16": {
			fourComponentBodyCbor(t, []uint64{65536}, 1),
			"decode Dijkstra invalid transactions",
		},
		"index set not array": {
			fourComponentBodyCbor(t, uint64(0), 1),
			"decode Dijkstra invalid transactions",
		},
		"mempool is_valid":  {isValidBody, "cannot include is_valid"},
		"trailing is_valid": {trailingIsValid, "cannot include is_valid"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var body DijkstraBlockBody
			require.ErrorContains(t, body.UnmarshalCBOR(test.raw), test.want)
		})
	}
}

// A four-component body carries its transactions in the second field, so the
// CertRB on-chain form must empty that field and keep the rest.
func TestOnChainBlockBodyCborEmptiesFourComponentTransactions(t *testing.T) {
	t.Parallel()
	certificate := encodeLeiosCertificate(t, 1)
	txs := []any{minimalTxParts()}
	raw, err := cbor.Encode([]any{
		nil, txs, cbor.RawMessage(certificate), nil,
	})
	require.NoError(t, err)
	var body DijkstraBlockBody
	require.NoError(t, body.UnmarshalCBOR(raw))
	block := &DijkstraBlock{BlockBody: body}

	onChain, err := block.OnChainBlockBodyCbor()
	require.NoError(t, err)
	want, err := cbor.Encode([]any{
		nil, []any{}, cbor.RawMessage(certificate), nil,
	})
	require.NoError(t, err)
	require.Equal(t, want, onChain)
}

// invalid_transactions indexes the transactions field, so a CertRB on-chain
// form that empties the transactions must null the index set too; a kept set
// points past the empty array and the rebuilt body no longer decodes.
func TestOnChainBlockBodyCborNullsFourComponentInvalidTransactions(
	t *testing.T,
) {
	t.Parallel()
	certificate := encodeLeiosCertificate(t, 1)
	tagged := cbor.RawMessage{0xd9, 0x01, 0x02, 0x81, 0x00}
	for name, invalid := range map[string]any{
		"untagged": []uint64{0},
		"tagged":   tagged,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, err := cbor.Encode([]any{
				invalid,
				[]any{minimalTxParts(), minimalTxParts()},
				cbor.RawMessage(certificate),
				nil,
			})
			require.NoError(t, err)
			var body DijkstraBlockBody
			require.NoError(t, body.UnmarshalCBOR(raw))
			require.Equal(t, []uint{0}, body.InvalidTransactions)
			block := &DijkstraBlock{BlockBody: body}

			onChain, err := block.OnChainBlockBodyCbor()
			require.NoError(t, err)
			want, err := cbor.Encode([]any{
				nil, []any{}, cbor.RawMessage(certificate), nil,
			})
			require.NoError(t, err)
			require.Equal(t, want, onChain)
			var rebuilt DijkstraBlockBody
			require.NoError(t, rebuilt.UnmarshalCBOR(onChain))
			require.Empty(t, rebuilt.Transactions)
			require.Empty(t, rebuilt.InvalidTransactions)
		})
	}
}

// The three-field body stays the form a constructed body encodes, and a
// decoded three-field body re-encodes to its original bytes.
func TestDijkstraBlockBodyThreeFieldFormIsCanonical(t *testing.T) {
	t.Parallel()
	raw, err := cbor.Encode(minimalBlockBodyParts(false))
	require.NoError(t, err)

	var decoded DijkstraBlockBody
	require.NoError(t, decoded.UnmarshalCBOR(raw))
	encoded, err := decoded.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, raw, encoded)

	// Decoding a four-field body, then dropping its stored bytes, encodes
	// the three-field form with the validity flags carried per transaction.
	four := fourComponentBodyCbor(t, []uint64{0}, 2)
	var fromFour DijkstraBlockBody
	require.NoError(t, fromFour.UnmarshalCBOR(four))
	fromFour.SetCbor(nil)
	reencoded, err := fromFour.MarshalCBOR()
	require.NoError(t, err)
	var fields []cbor.RawMessage
	_, err = cbor.Decode(reencoded, &fields)
	require.NoError(t, err)
	require.Len(t, fields, 3)
	var again DijkstraBlockBody
	require.NoError(t, again.UnmarshalCBOR(reencoded))
	require.False(t, again.Transactions[0].IsValid())
	require.True(t, again.Transactions[1].IsValid())
}
