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

package localtxsubmission

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// Not t.Parallel: the allocation bound reads process-wide allocation counters.
func TestSubmitTxRejectsNonBytesWrapperBeforeDecode(t *testing.T) {
	// Tag 24 around a definite array of 100000 (0x0186a0) nulls.
	wire := []byte{0x82, 0x00, 0x82, 0x06, 0xd8, 0x18, 0x9a, 0x00, 0x01, 0x86, 0xa0}
	wire = append(wire, bytes.Repeat([]byte{0xf6}, 100000)...)
	const runs = 20
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		_, _ = NewMsgFromCbor(MessageTypeSubmitTx, wire)
	}
	runtime.ReadMemStats(&after)
	perOp := (after.TotalAlloc - before.TotalAlloc) / runs
	// A generic decode of the tag content costs about sixteen times the wire
	// size.
	require.LessOrEqual(t, perOp, uint64(len(wire)))
	msg, err := NewMsgFromCbor(MessageTypeSubmitTx, wire)
	require.ErrorContains(t, err, "byte string")
	require.Nil(t, msg)
}

func TestSubmitTxAcceptsWrappedBytes(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string][]byte{
		"definite":   {0x82, 0x00, 0x82, 0x06, 0xd8, 0x18, 0x42, 0xa0, 0xf6},
		"indefinite": {0x82, 0x00, 0x82, 0x06, 0xd8, 0x18, 0x5f, 0x41, 0xa0, 0x41, 0xf6, 0xff},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			msg, err := NewMsgFromCbor(MessageTypeSubmitTx, wire)
			require.NoError(t, err)
			submit, ok := msg.(*MsgSubmitTx)
			require.True(t, ok)
			require.Equal(t, uint16(6), submit.Transaction.EraId)
			require.Equal(t, uint64(24), submit.Transaction.Raw.Number)
			require.Equal(t, []byte{0xa0, 0xf6}, submit.Transaction.Raw.Content)
		})
	}
}

func TestSubmitTxAcceptsIgnoredTags(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string][]byte{
		// Tag 100 around the transaction array.
		"tagged envelope": {
			0x82, 0x00, 0xd8, 0x64, 0x82, 0x06, 0xd8, 0x18, 0x41, 0xa0,
		},
		// Tag 55799 before the tag 24 wrapper.
		"self-describe wrapper": {
			0x82, 0x00, 0x82, 0x06, 0xd9, 0xd9, 0xf7, 0xd8, 0x18, 0x41, 0xa0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			msg, err := NewMsgFromCbor(MessageTypeSubmitTx, wire)
			require.NoError(t, err)
			submit, ok := msg.(*MsgSubmitTx)
			require.True(t, ok)
			require.Equal(t, uint16(6), submit.Transaction.EraId)
			require.Equal(t, uint64(24), submit.Transaction.Raw.Number)
			require.Equal(t, []byte{0xa0}, submit.Transaction.Raw.Content)
		})
	}
}

func TestSubmitTxRejectsNonBytesBehindIgnoredTags(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string][]byte{
		"tagged envelope": {
			0x82, 0x00, 0xd8, 0x64, 0x82, 0x06, 0xd8, 0x18, 0x80,
		},
		"self-describe wrapper": {
			0x82, 0x00, 0x82, 0x06, 0xd9, 0xd9, 0xf7, 0xd8, 0x18, 0x80,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			msg, err := NewMsgFromCbor(MessageTypeSubmitTx, wire)
			require.ErrorContains(t, err, "byte string")
			require.Nil(t, msg)
		})
	}
}
