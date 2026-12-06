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

package leiosfetch

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

// referenceEndorserBlockHash is the hash of the endorser block in
// testdata/rc-2026w49a-endorser-block-259245.hex, an endorser block of slot
// 259245 as stored by a Leios rc-2026w49a node.
const referenceEndorserBlockHash = "eb3894af44854c5d668c52456c2d74be06ed7ab722712c6421dd1a035ca29abf"

func referenceEndorserBlock(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(
		filepath.Join("testdata", "rc-2026w49a-endorser-block-259245.hex"),
	)
	require.NoError(t, err)
	eb, err := hex.DecodeString(strings.TrimSpace(string(data)))
	require.NoError(t, err)
	require.Len(t, eb, 704)
	return eb
}

// referenceBlockWire returns the MsgLeiosBlock the reference node sends for
// eb: [2, #6.24(bytes .cbor eb)] (ouroboros-consensus LeiosFetch/Type.hs
// codecLeiosFetch with Leios/Types.hs encodeSerialisedEndorserBlock, which is
// encodeNestedCborBytes). eb is 704 bytes, so its byte string header is 0x59
// with a two-byte length.
func referenceBlockWire(eb []byte) []byte {
	wire := []byte{
		0x82, MessageTypeBlock,
		0xd8, 0x18,
		0x59, byte(len(eb) >> 8), byte(len(eb)),
	}
	return append(wire, eb...)
}

func referenceBlockRequest(t *testing.T) *MsgBlockRequest {
	t.Helper()
	hash, err := hex.DecodeString(referenceEndorserBlockHash)
	require.NoError(t, err)
	return NewMsgBlockRequest(pcommon.NewPoint(259245, hash))
}

// TestBlockReplyFromReferenceNodeValidates decodes the MsgLeiosBlock a
// reference node sends, with the endorser block wrapped in tag 24, and checks
// that it answers the request for that block.
func TestBlockReplyFromReferenceNodeValidates(t *testing.T) {
	eb := referenceEndorserBlock(t)
	require.Equal(
		t,
		referenceEndorserBlockHash,
		lcommon.Blake2b256Hash(eb).String(),
		"the endorser block hash is taken over the unwrapped bytes",
	)
	wire := referenceBlockWire(eb)

	msg, err := NewMsgFromCbor(MessageTypeBlock, wire)
	require.NoError(t, err)
	block, ok := msg.(*MsgBlock)
	require.True(t, ok)
	req := referenceBlockRequest(t)
	require.NoError(t, validateBlock(req, block))
	require.Equal(t, cbor.RawMessage(eb), block.BlockRaw)
	require.Equal(t, wire, block.Cbor())

	hash, err := validateResponse(req, block)
	require.NoError(t, err)
	require.Nil(t, hash)

	client := &Client{}
	msg, err = client.messageFromCbor(MessageTypeBlock, wire)
	require.NoError(t, err)
	require.NoError(t, validateBlock(req, msg.(*MsgBlock)))
}

// TestMsgBlockEncodesReferenceWireForm checks that a block this package serves
// is the byte-for-byte form the reference node decodes, which requires the tag
// 24 wrapping (decodeNestedCborBytes), and that it round-trips.
func TestMsgBlockEncodesReferenceWireForm(t *testing.T) {
	eb := referenceEndorserBlock(t)
	want := referenceBlockWire(eb)

	encoded, err := cbor.Encode(NewMsgBlock(eb))
	require.NoError(t, err)
	require.Equal(t, want, encoded)

	decoded, err := NewMsgFromCbor(MessageTypeBlock, encoded)
	require.NoError(t, err)
	require.Equal(t, cbor.RawMessage(eb), decoded.(*MsgBlock).BlockRaw)
	reencoded, err := cbor.Encode(decoded)
	require.NoError(t, err)
	require.Equal(t, want, reencoded)

	// A small block takes the one-byte byte string header.
	small, err := cbor.Encode(NewMsgBlock([]byte{0x82, 0x01, 0x02}))
	require.NoError(t, err)
	require.Equal(
		t,
		[]byte{0x82, 0x02, 0xd8, 0x18, 0x43, 0x82, 0x01, 0x02},
		small,
	)
}

// TestMsgBlockAcceptsBareEndorserBlock keeps the unwrapped form earlier
// versions of this package sent decodable.
func TestMsgBlockAcceptsBareEndorserBlock(t *testing.T) {
	eb := referenceEndorserBlock(t)
	wire := append([]byte{0x82, MessageTypeBlock}, eb...)

	msg, err := NewMsgFromCbor(MessageTypeBlock, wire)
	require.NoError(t, err)
	block := msg.(*MsgBlock)
	require.Equal(t, cbor.RawMessage(eb), block.BlockRaw)
	require.NoError(t, validateBlock(referenceBlockRequest(t), block))
}

func TestMsgBlockRejectsMalformedWrapping(t *testing.T) {
	inner := []byte{0x82, 0x01, 0x02}
	tests := []struct {
		name  string
		block []byte
		want  string
	}{
		{
			name:  "other tag",
			block: append([]byte{0xd8, 0x19, 0x43}, inner...),
			want:  "not a tag 24 wrapped endorser block",
		},
		{
			name:  "tag 24 over a text string",
			block: append([]byte{0xd8, 0x18, 0x63}, inner...),
			want:  "does not wrap a definite byte string",
		},
		{
			name: "tag 24 over an indefinite byte string",
			block: append(
				append([]byte{0xd8, 0x18, 0x5f, 0x43}, inner...),
				0xff,
			),
			want: "does not wrap a definite byte string",
		},
		{
			name:  "wrapped bytes are two items",
			block: []byte{0xd8, 0x18, 0x42, 0x01, 0x02},
			want:  "not exactly one CBOR item",
		},
		{
			name:  "wrapped bytes are a truncated item",
			block: []byte{0xd8, 0x18, 0x42, 0x82, 0x01},
			want:  "not exactly one CBOR item",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wire := append([]byte{0x82, MessageTypeBlock}, test.block...)
			msg, err := NewMsgFromCbor(MessageTypeBlock, wire)
			require.ErrorContains(t, err, test.want)
			require.Nil(t, msg)
		})
	}
}

func TestMsgBlockRejectsEmptyBlockOnEncode(t *testing.T) {
	_, err := cbor.Encode(NewMsgBlock(nil))
	require.ErrorContains(t, err, "endorser block is empty")
}
