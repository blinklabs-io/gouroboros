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

package chainsync

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// taggedNulls is a tag 24 item wrapping a definite array of 100000 nulls
// (0x0186a0), within the message limits.
func taggedNulls() []byte {
	out := []byte{0xd8, 0x18, 0x9a, 0x00, 0x01, 0x86, 0xa0}
	return append(out, bytes.Repeat([]byte{0xf6}, 100000)...)
}

func wrapperTestTip() []byte {
	tip := []byte{0x82, 0x82, 0x01, 0x58, 0x20}
	tip = append(tip, bytes.Repeat([]byte{0xab}, 32)...)
	return append(tip, 0x01)
}

func requireBoundedReject(
	t *testing.T,
	mode protocol.ProtocolMode,
	wire []byte,
) {
	t.Helper()
	const runs = 20
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		_, _ = NewMsgFromCbor(mode, MessageTypeRollForward, wire)
	}
	runtime.ReadMemStats(&after)
	perOp := (after.TotalAlloc - before.TotalAlloc) / runs
	// Copying the wire once is expected; a generic decode of the tag content
	// costs about sixteen times the wire size.
	require.LessOrEqual(t, perOp, uint64(2*len(wire)))
	msg, err := NewMsgFromCbor(mode, MessageTypeRollForward, wire)
	require.ErrorContains(t, err, "byte string")
	require.Nil(t, msg)
}

// Not t.Parallel: the allocation bound reads process-wide allocation counters.
func TestRollForwardWrapperRejectsNonBytesBeforeDecode(t *testing.T) {
	tag := taggedNulls()
	tip := wrapperTestTip()

	t.Run("ntc block", func(t *testing.T) {
		wire := append([]byte{0x83, 0x02}, tag...)
		wire = append(wire, tip...)
		requireBoundedReject(t, protocol.ProtocolModeNodeToClient, wire)
	})
	t.Run("ntn header", func(t *testing.T) {
		wire := append([]byte{0x83, 0x02, 0x82, 0x06}, tag...)
		wire = append(wire, tip...)
		requireBoundedReject(t, protocol.ProtocolModeNodeToNode, wire)
	})
	t.Run("ntn byron header", func(t *testing.T) {
		wire := append(
			[]byte{0x83, 0x02, 0x82, 0x00, 0x82, 0x82, 0x01, 0x01},
			tag...,
		)
		wire = append(wire, tip...)
		requireBoundedReject(t, protocol.ProtocolModeNodeToNode, wire)
	})
}

func TestRollForwardWrapperAcceptsIndefiniteByteString(t *testing.T) {
	t.Parallel()
	inner := []byte{0x82, 0x06, 0x41, 0xaa}
	wire := []byte{0x83, 0x02, 0xd8, 0x18, 0x5f, 0x44}
	wire = append(wire, inner...)
	wire = append(wire, 0xff)
	wire = append(wire, wrapperTestTip()...)
	msg, err := NewMsgFromCborNtC(MessageTypeRollForward, wire)
	require.NoError(t, err)
	rf, ok := msg.(*MsgRollForwardNtC)
	require.True(t, ok)
	require.Equal(t, uint(6), rf.BlockType())
	require.Equal(t, []byte{0x41, 0xaa}, rf.BlockCbor())
}
