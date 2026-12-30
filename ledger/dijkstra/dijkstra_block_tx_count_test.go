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
	"math"
	"strconv"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// minimalBlockTransaction is [{0: [], 1: [], 2: 0}, {}, null, true].
var minimalBlockTransaction = []byte{
	0x84, 0xa3, 0x00, 0x80, 0x01, 0x80, 0x02, 0x00, 0xa0, 0xf6, 0xf5,
}

// blockTransactionsWire encodes count minimal transactions as a definite- or
// indefinite-length array.
func blockTransactionsWire(count int, indefinite bool) []byte {
	var head []byte
	if indefinite {
		head = []byte{0x9f}
	} else {
		head = []byte{0x9a, 0, 0, 0, 0}
		head[1] = byte(count >> 24)
		head[2] = byte(count >> 16)
		head[3] = byte(count >> 8)
		head[4] = byte(count)
	}
	wire := append([]byte{}, head...)
	wire = append(
		wire,
		bytes.Repeat(minimalBlockTransaction, count)...,
	)
	if indefinite {
		wire = append(wire, 0xff)
	}
	return wire
}

func BenchmarkDecodeDijkstraBlockTransactions1000(b *testing.B) {
	wire := blockTransactionsWire(1000, false)
	b.SetBytes(int64(len(wire)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		txs, err := decodeDijkstraBlockTransactions(wire)
		if err != nil {
			b.Fatal(err)
		}
		if len(txs) != 1000 {
			b.Fatalf("decoded %d transactions", len(txs))
		}
	}
}

func BenchmarkDecodeDijkstraBlockTransactionsSmall(b *testing.B) {
	for _, count := range []int{0, 1, 10} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			wire := blockTransactionsWire(count, false)
			b.ReportAllocs()
			for b.Loop() {
				txs, err := decodeDijkstraBlockTransactions(wire)
				if err != nil {
					b.Fatal(err)
				}
				if len(txs) != count {
					b.Fatalf("decoded %d transactions", len(txs))
				}
			}
		})
	}
}

// distinctBlockTransactionsWire encodes count definite-array transactions
// whose fees are baseFee, baseFee+1, and so on.
func distinctBlockTransactionsWire(
	t *testing.T,
	count int,
	baseFee uint64,
) []byte {
	t.Helper()
	wire := []byte{
		0x9a, byte(count >> 24), byte(count >> 16),
		byte(count >> 8), byte(count),
	}
	for i := range count {
		fee, err := cbor.Encode(baseFee + uint64(i))
		require.NoError(t, err)
		wire = append(wire, 0x84, 0xa3, 0x00, 0x80, 0x01, 0x80, 0x02)
		wire = append(wire, fee...)
		wire = append(wire, 0xa0, 0xf6, 0xf5)
	}
	return wire
}

// Chunked decoding must reassemble transactions in wire order.
func TestDecodeDijkstraBlockTransactionsChunkOrder(t *testing.T) {
	t.Parallel()
	// 17 and 33 end in a partial chunk, 100 spans several full chunks.
	for _, count := range []int{17, 33, 100} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			t.Parallel()
			const baseFee = 1000
			txs, err := decodeDijkstraBlockTransactions(
				distinctBlockTransactionsWire(t, count, baseFee),
			)
			require.NoError(t, err)
			require.Len(t, txs, count)
			for i, tx := range txs {
				require.Equal(
					t,
					uint64(baseFee+i),
					tx.Fee().Uint64(),
					"transaction %d", i,
				)
			}
		})
	}
}

// Not t.Parallel: AllocsPerRun measures process-wide allocation counts.
func TestDecodeDijkstraBlockTransactionsAllocationCount(t *testing.T) {
	wire := blockTransactionsWire(1000, false)
	allocs := testing.AllocsPerRun(5, func() {
		if _, err := decodeDijkstraBlockTransactions(wire); err != nil {
			t.Fatal(err)
		}
	})
	// 32-bit builds allocate more objects per transaction.
	limit := 14500.0
	if strconv.IntSize == 32 {
		limit = 17500
	}
	if allocs >= limit {
		t.Fatalf("transaction decode allocated %.0f objects", allocs)
	}
}

// The Dijkstra CDDL bounds block_body transactions at
// `[0*65535 block_transaction]`.
func TestDijkstraBlockTransactionsCountBound(t *testing.T) {
	t.Parallel()
	const limit = 65535
	for _, indefinite := range []bool{false, true} {
		name := "definite"
		if indefinite {
			name = "indefinite"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			txs, err := decodeDijkstraBlockTransactions(
				blockTransactionsWire(limit, indefinite),
			)
			require.NoError(t, err)
			require.Len(t, txs, limit)

			_, err = decodeDijkstraBlockTransactions(
				blockTransactionsWire(limit+1, indefinite),
			)
			require.ErrorContains(t, err, "exceeds 65535")
		})
	}
}

func TestDijkstraBlockBodyRejectsOversizedTransactionList(t *testing.T) {
	t.Parallel()
	txs := blockTransactionsWire(65536, false)
	body := append([]byte{0x83}, txs...)
	body = append(body, 0xf6, 0xf6)
	var b DijkstraBlockBody
	err := b.UnmarshalCBOR(body)
	require.ErrorContains(t, err, "exceeds 65535")
}

// The encoder must not emit a block body the decoder refuses.
func TestDijkstraBlockBodyMarshalTransactionCountBound(t *testing.T) {
	t.Parallel()
	const limit = 65535
	txp, err := newDijkstraBlockTransactionFromCbor(minimalBlockTransaction)
	require.NoError(t, err)
	tx := *txp

	body := DijkstraBlockBody{Transactions: make([]DijkstraTransaction, limit)}
	for i := range body.Transactions {
		body.Transactions[i] = tx
	}
	encoded, err := body.MarshalCBOR()
	require.NoError(t, err)
	var decoded DijkstraBlockBody
	require.NoError(t, decoded.UnmarshalCBOR(encoded))
	require.Len(t, decoded.Transactions, limit)

	body.Transactions = append(body.Transactions, tx)
	_, err = body.MarshalCBOR()
	require.ErrorContains(t, err, "exceeds 65535")
}

// A bound violation on a readable layout must stay distinguishable from an
// unreadable layout, so callers cannot route the block around the verdict.
func TestDijkstraDecodeBoundViolationsAreMarked(t *testing.T) {
	t.Parallel()
	t.Run("definite transaction count", func(t *testing.T) {
		t.Parallel()
		_, err := decodeDijkstraBlockTransactions(
			blockTransactionsWire(maxDijkstraBlockTransactions+1, false),
		)
		require.ErrorIs(t, err, common.ErrDecodeBoundExceeded)
	})
	t.Run("indefinite transaction count", func(t *testing.T) {
		t.Parallel()
		_, err := decodeDijkstraBlockTransactions(
			blockTransactionsWire(maxDijkstraBlockTransactions+1, true),
		)
		require.ErrorIs(t, err, common.ErrDecodeBoundExceeded)
	})
	t.Run("signer bitfield", func(t *testing.T) {
		t.Parallel()
		signers := bytes.Repeat([]byte{0}, common.MaxLeiosSignerBitfieldSize+1)
		cert, err := cbor.Encode(
			[]any{signers, make([]byte, common.LeiosBlsSignatureSize)},
		)
		require.NoError(t, err)
		var c DijkstraLeiosCertificate
		err = c.UnmarshalCBOR(cert)
		require.ErrorIs(t, err, common.ErrDecodeBoundExceeded)
	})
	t.Run("announced eb size", func(t *testing.T) {
		t.Parallel()
		data, err := cbor.Encode([]any{
			make([]byte, common.Blake2b256Size),
			uint64(math.MaxUint32) + 1,
		})
		require.NoError(t, err)
		var a DijkstraEbAnnouncement
		err = a.UnmarshalCBOR(data)
		require.ErrorIs(t, err, common.ErrDecodeBoundExceeded)
	})
	t.Run("unreadable layout is not marked", func(t *testing.T) {
		t.Parallel()
		_, err := decodeDijkstraBlockTransactions([]byte{0x01})
		require.Error(t, err)
		require.NotErrorIs(t, err, common.ErrDecodeBoundExceeded)
	})
}
