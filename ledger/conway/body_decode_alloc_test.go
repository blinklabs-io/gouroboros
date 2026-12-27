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
	"runtime"
	"testing"
	"unsafe"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func minimalConwayBody(t testing.TB) []byte {
	data, err := cbor.Encode(map[uint]any{
		0: []any{},
		1: []any{},
		2: uint64(1),
	})
	require.NoError(t, err)
	return data
}

// Decoding allocates the field map and decoder state, but no temporary typed
// body. Those other allocations are about the size of one body, so a temporary
// pushes the total past one and a half times that size.
//
// Not t.Parallel: runtime.MemStats counts allocations process-wide.
func TestConwayTransactionBodyDecodeAllocatedBytes(t *testing.T) {
	const runs = 1000
	data := minimalConwayBody(t)
	body := new(conway.ConwayTransactionBody)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		if err := body.UnmarshalCBOR(data); err != nil {
			t.Fatal(err)
		}
	}
	runtime.ReadMemStats(&after)
	perDecode := (after.TotalAlloc - before.TotalAlloc) / runs
	require.Less(t, perDecode, uint64(3*unsafe.Sizeof(*body)/2))
}

// Every body in the real Conway block decodes to the same value and keeps its
// original bytes whether the receiver is new or already populated.
func TestConwayTransactionBodyDecodeOverwritesReceiver(t *testing.T) {
	t.Parallel()
	block, err := conway.NewConwayBlockFromCbor(
		testdata.MustDecodeHex(testdata.ConwayBlockHex),
	)
	require.NoError(t, err)
	require.NotEmpty(t, block.TransactionBodies)
	reused := new(conway.ConwayTransactionBody)
	for _, original := range block.TransactionBodies {
		wire := original.Cbor()
		var fresh conway.ConwayTransactionBody
		require.NoError(t, fresh.UnmarshalCBOR(wire))
		require.NoError(t, reused.UnmarshalCBOR(wire))
		assert.Equal(t, wire, reused.Cbor())
		assert.Equal(t, fresh.Id(), reused.Id())
		// Maps with pointer keys never compare equal, so compare the fields
		// through their re-encoding.
		fresh.SetCbor(nil)
		reused.SetCbor(nil)
		want, err := fresh.MarshalCBOR()
		require.NoError(t, err)
		got, err := reused.MarshalCBOR()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestConwayTransactionBodyDecodeErrorKeepsReceiver(t *testing.T) {
	t.Parallel()
	body := new(conway.ConwayTransactionBody)
	require.NoError(t, body.UnmarshalCBOR(minimalConwayBody(t)))
	want := *body
	// A duplicate required signer is rejected after the fields are decoded.
	signer := make([]byte, 28)
	invalid, err := cbor.Encode(map[uint]any{
		0:  []any{},
		1:  []any{},
		2:  uint64(9),
		14: []any{signer, signer},
	})
	require.NoError(t, err)
	require.ErrorContains(t, body.UnmarshalCBOR(invalid), "TxRequiredSigners")
	assert.Equal(t, want, *body)
}

func BenchmarkConwayTransactionBodyDecode(b *testing.B) {
	data := minimalConwayBody(b)
	body := new(conway.ConwayTransactionBody)
	b.ReportAllocs()
	for b.Loop() {
		if err := body.UnmarshalCBOR(data); err != nil {
			b.Fatal(err)
		}
	}
}
