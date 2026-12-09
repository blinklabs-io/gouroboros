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
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// dijkstraHeaderBodyHex is a twelve-field header_body whose block_body_size is
// the uint32 maximum and whose eb_announcement is null.
const dijkstraHeaderBodyHex = "8c1b67922ae9f9dd86241b37206247584ac74bf6582023294fbe5f56cb2444edc05850c3077b7dea0a23cfa9e3d73247efd4a1836b445820106e8641eadaee2a0aa354bf2b9809633e6004f06b6bfbf37a78fc5ae6f7ed738258407291022cb01a046c3a51fe58f943e09244a93e4298555c98750bad0c3335e74a1ff1fef424c2ecdb884067e08c5ee5c4420f02ecd3aecea69dbff107dc8e11ad5850867945b17afd3da2ac7dd00e0faa2caddc880ee6f21c340cef4155a80a31656cd4f6400b1e683363d6cb0c494a9016076b1faf5b7f784d2903b5fe06b2b7fa90056903fa792c89f559344d98126aa8801affffffff5820b9596c787294d7308e2d108e5e5565ad1c16688872444cdcce4a5b4de16717ef84582053164058dd7d66dddaaebc35ba68f0a3ce05984230eb7b5171b5da5e9318147d1b0973773da7988c521b53e6f7a5ff0c599258404d8e8d57b10887257ee59f1a83b63690dbcdbc6e11d88b5b3668fa6aacbab2c1aa06debedd7cd45359a7cfacd7af438e6dfa0bfe3377480ee39bd85389f1566b82051a1a8b23eaf4f6"

func dijkstraHeaderBodyFields(t *testing.T) []cbor.RawMessage {
	t.Helper()
	raw, err := hex.DecodeString(dijkstraHeaderBodyHex)
	require.NoError(t, err)
	var fields []cbor.RawMessage
	_, err = cbor.Decode(raw, &fields)
	require.NoError(t, err)
	require.Len(t, fields, 12)
	return fields
}

func TestDijkstraBlockHeaderBodyDecodesTwelveFields(t *testing.T) {
	t.Parallel()
	raw, err := hex.DecodeString(dijkstraHeaderBodyHex)
	require.NoError(t, err)

	var body DijkstraBlockHeaderBody
	require.NoError(t, body.UnmarshalCBOR(raw))
	require.Equal(t, uint64(0xffffffff), body.BlockBodySize)
	require.Equal(t, uint64(5), uint64(body.ProtoVersion.Major))
	require.False(t, body.LeiosCertified)
	require.Nil(t, body.EbAnnouncement)
	encoded, err := body.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, raw, encoded)
}

func TestDijkstraBlockHeaderBodyDecodesEbAnnouncement(t *testing.T) {
	t.Parallel()
	fields := dijkstraHeaderBodyFields(t)
	hash := make([]byte, 32)
	hash[0] = 0xeb
	announcement, err := cbor.Encode([]any{hash, uint64(1234)})
	require.NoError(t, err)
	raw, err := cbor.Encode([]any{
		fields[0], fields[1], fields[2], fields[3], fields[4], fields[5],
		fields[6], fields[7], fields[8], fields[9],
		true, cbor.RawMessage(announcement),
	})
	require.NoError(t, err)

	var body DijkstraBlockHeaderBody
	require.NoError(t, body.UnmarshalCBOR(raw))
	require.True(t, body.LeiosCertified)
	require.NotNil(t, body.EbAnnouncement)
	require.Equal(t, hash, body.EbAnnouncement.EbHash[:])
	require.Equal(t, uint32(1234), body.EbAnnouncement.EbSize)
}

// Without the retained bytes, the typed fields alone reproduce the body. The
// previous hash is set because the Babbage encoder writes a null one as 32
// zero bytes.
func TestDijkstraBlockHeaderBodyEncodesTypedFields(t *testing.T) {
	t.Parallel()
	fields := dijkstraHeaderBodyFields(t)
	prevHash, err := cbor.Encode(make([]byte, 32))
	require.NoError(t, err)
	hash := make([]byte, 32)
	hash[0] = 0xeb
	announcement, err := cbor.Encode([]any{hash, uint64(1234)})
	require.NoError(t, err)
	tests := map[string][]any{
		"null announcement": {false, nil},
		"announcement":      {true, cbor.RawMessage(announcement)},
	}
	for name, extension := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := make([]any, 0, dijkstraHeaderBodyFieldCount)
			for idx, field := range fields[:babbageHeaderBodyFieldCount] {
				if idx == 2 {
					field = prevHash
				}
				out = append(out, field)
			}
			raw, err := cbor.Encode(append(out, extension...))
			require.NoError(t, err)

			var body DijkstraBlockHeaderBody
			require.NoError(t, body.UnmarshalCBOR(raw))
			body.SetCbor(nil)
			if body.EbAnnouncement != nil {
				body.EbAnnouncement.SetCbor(nil)
			}
			encoded, err := body.MarshalCBOR()
			require.NoError(t, err)
			require.Equal(t, raw, encoded)
		})
	}
}

// A body built around a decoded Babbage header body still encodes all twelve
// fields: the embedded body's retained bytes are the ten-field form.
func TestDijkstraBlockHeaderBodyEncodesFromEmbeddedBabbageBody(t *testing.T) {
	t.Parallel()
	fields := dijkstraHeaderBodyFields(t)
	praosCbor, err := cbor.Encode(fields[:babbageHeaderBodyFieldCount])
	require.NoError(t, err)
	var praos babbage.BabbageBlockHeaderBody
	_, err = cbor.Decode(praosCbor, &praos)
	require.NoError(t, err)
	require.Equal(t, praosCbor, praos.Cbor())

	hash := make([]byte, 32)
	hash[0] = 0xeb
	body := DijkstraBlockHeaderBody{
		BabbageBlockHeaderBody: praos,
		LeiosCertified:         true,
		EbAnnouncement: &DijkstraEbAnnouncement{
			EbHash: common.NewBlake2b256(hash),
			EbSize: 1234,
		},
	}
	encoded, err := body.MarshalCBOR()
	require.NoError(t, err)

	var decoded DijkstraBlockHeaderBody
	require.NoError(t, decoded.UnmarshalCBOR(encoded))
	require.True(t, decoded.LeiosCertified)
	require.NotNil(t, decoded.EbAnnouncement)
	require.Equal(t, uint32(1234), decoded.EbAnnouncement.EbSize)
	require.Equal(t, praos.BlockBodySize, decoded.BlockBodySize)
}

func TestDijkstraBlockHeaderBodyRejectsMalformedBodies(t *testing.T) {
	t.Parallel()
	fields := dijkstraHeaderBodyFields(t)
	withFields := func(fields []cbor.RawMessage) []byte {
		raw, err := cbor.Encode(fields)
		require.NoError(t, err)
		return raw
	}
	replace := func(index int, value any) []byte {
		out := append([]cbor.RawMessage(nil), fields...)
		raw, err := cbor.Encode(value)
		require.NoError(t, err)
		out[index] = raw
		return withFields(out)
	}
	vrfResult := func(output int) []byte {
		raw, err := cbor.Encode([]any{make([]byte, output), make([]byte, 80)})
		require.NoError(t, err)
		return raw
	}
	withVrfResult := func(output int) []byte {
		out := append([]cbor.RawMessage(nil), fields...)
		out[5] = vrfResult(output)
		return withFields(out)
	}
	tests := map[string][]byte{
		"vrf output 63 bytes": withVrfResult(63),
		"vrf output 65 bytes": withVrfResult(65),
		"ten fields":          withFields(fields[:10]),
		"eleven fields":       withFields(fields[:11]),
		"thirteen fields":     withFields(append(append([]cbor.RawMessage(nil), fields...), fields[10])),
		"certified null":      replace(10, nil),
		"certified uint":      replace(10, uint64(1)),
		"announcement uint":   replace(11, uint64(1)),
		"announcement size above uint32": replace(
			11, []any{make([]byte, 32), uint64(1) << 32},
		),
		"announcement short hash": replace(
			11, []any{make([]byte, 31), uint64(1)},
		),
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var body DijkstraBlockHeaderBody
			require.Error(t, body.UnmarshalCBOR(raw))
		})
	}
}

func TestDijkstraEbAnnouncementDecodes(t *testing.T) {
	t.Parallel()
	raw, err := hex.DecodeString(
		"82582028ad9040a63482707ef9a93b996847a74a960559a32ff97d2afc3f56197cff741affffffff",
	)
	require.NoError(t, err)

	var announcement DijkstraEbAnnouncement
	require.NoError(t, announcement.UnmarshalCBOR(raw))
	require.Equal(t, uint32(0xffffffff), announcement.EbSize)
	require.Equal(t, byte(0x28), announcement.EbHash[0])
	encoded, err := announcement.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, raw, encoded)
}

func TestDijkstraEbAnnouncementRejectsMalformed(t *testing.T) {
	t.Parallel()
	hash := make([]byte, 32)
	tests := map[string]any{
		"not array":   uint64(0),
		"one entry":   []any{hash},
		"three":       []any{hash, uint64(1), uint64(2)},
		"negative":    []any{hash, int64(-1)},
		"size > u32":  []any{hash, uint64(1) << 32},
		"short hash":  []any{hash[:31], uint64(1)},
		"long hash":   []any{append(hash, 0), uint64(1)},
		"hash is int": []any{uint64(1), uint64(1)},
		"hash is array of 32 ints": []any{
			make([]uint64, 32), uint64(1),
		},
		"size null":      []any{hash, nil},
		"size undefined": []any{hash, cbor.RawMessage{0xf7}},
		"size bytes":     []any{hash, []byte{1}},
	}
	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, err := cbor.Encode(value)
			require.NoError(t, err)
			var announcement DijkstraEbAnnouncement
			require.Error(t, announcement.UnmarshalCBOR(raw))
		})
	}
}

// The VRF output is bytes .size 64.
func TestDijkstraBlockHeaderRejectsWrongVrfOutputSize(t *testing.T) {
	t.Parallel()
	full := dijkstraHeaderWithBodyFields(t, true, nil)
	var top []cbor.RawMessage
	_, err := cbor.Decode(full, &top)
	require.NoError(t, err)
	require.Len(t, top, 2)
	var body []cbor.RawMessage
	_, err = cbor.Decode(top[0], &body)
	require.NoError(t, err)
	require.Len(t, body, dijkstraHeaderBodyFieldCount)

	var valid DijkstraBlockHeader
	require.NoError(t, valid.UnmarshalCBOR(full))

	vrf, err := cbor.Encode([]any{make([]byte, 1), make([]byte, 80)})
	require.NoError(t, err)
	badBody := append([]cbor.RawMessage(nil), body...)
	badBody[5] = vrf
	withVrf, err := cbor.Encode([]any{badBody, top[1]})
	require.NoError(t, err)

	var h DijkstraBlockHeader
	require.ErrorContains(t, h.UnmarshalCBOR(withVrf), "vrf output")
}
