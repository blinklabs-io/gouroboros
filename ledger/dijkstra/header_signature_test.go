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
	"github.com/stretchr/testify/require"
)

// The KES signature of a header is a definite-length byte string of exactly
// 448 bytes.
func TestDijkstraBlockHeaderSignatureShape(t *testing.T) {
	t.Parallel()
	valid, err := hex.DecodeString(dijkstraNetFirstHeaderHex)
	require.NoError(t, err)
	var parts []cbor.RawMessage
	_, err = cbor.Decode(valid, &parts)
	require.NoError(t, err)
	require.Len(t, parts, 2)

	withSignature := func(signature any) []byte {
		out, err := cbor.Encode([]any{parts[0], signature})
		require.NoError(t, err)
		return out
	}
	for _, tc := range []struct {
		name   string
		header []byte
		valid  bool
	}{
		{"448 bytes", valid, true},
		{"449 bytes", withSignature(make([]byte, 449)), false},
		{"447 bytes", withSignature(make([]byte, 447)), false},
		{"null", withSignature(nil), false},
		{"integer", withSignature(uint64(0)), false},
		{
			"indefinite 448 bytes",
			withSignature(cbor.IndefLengthByteString{
				make([]byte, 224),
				make([]byte, 224),
			}),
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var header DijkstraBlockHeader
			_, err := cbor.Decode(tc.header, &header)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}

// The Dijkstra reference decodes the 64-byte VRF output of a header at its
// exact size, unlike the earlier eras, which keep any length for consensus to
// check.
func TestDijkstraBlockHeaderVrfOutputSize(t *testing.T) {
	t.Parallel()
	valid, err := hex.DecodeString(dijkstraNetFirstHeaderHex)
	require.NoError(t, err)
	var parts []cbor.RawMessage
	_, err = cbor.Decode(valid, &parts)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	var body []cbor.RawMessage
	_, err = cbor.Decode(parts[0], &body)
	require.NoError(t, err)
	require.Len(t, body, 10)
	var vrf struct {
		cbor.StructAsArray
		Output []byte
		Proof  []byte
	}
	_, err = cbor.Decode(body[5], &vrf)
	require.NoError(t, err)

	withOutput := func(size int) []byte {
		fields := append([]cbor.RawMessage(nil), body...)
		fields[5], err = cbor.Encode([]any{make([]byte, size), vrf.Proof})
		require.NoError(t, err)
		bodyCbor, err := cbor.Encode(fields)
		require.NoError(t, err)
		out, err := cbor.Encode([]any{
			cbor.RawMessage(bodyCbor),
			make([]byte, 448),
		})
		require.NoError(t, err)
		return out
	}
	for _, tc := range []struct {
		size  int
		valid bool
	}{
		{64, true},
		{63, false},
		{65, false},
		{0, false},
	} {
		var header DijkstraBlockHeader
		_, err := cbor.Decode(withOutput(tc.size), &header)
		if tc.valid {
			require.NoError(t, err, "size %d", tc.size)
			continue
		}
		require.ErrorContains(t, err, "VRF output", "size %d", tc.size)
	}
}

// From protocol version 12 the reference reads the VRF result of a header in
// either array length form, so a Dijkstra header keeps accepting the
// indefinite form that a Babbage or Conway header refuses.
func TestDijkstraBlockHeaderIndefiniteVrfResult(t *testing.T) {
	t.Parallel()
	valid, err := hex.DecodeString(dijkstraNetFirstHeaderHex)
	require.NoError(t, err)
	var parts []cbor.RawMessage
	_, err = cbor.Decode(valid, &parts)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	var body []cbor.RawMessage
	_, err = cbor.Decode(parts[0], &body)
	require.NoError(t, err)
	require.Len(t, body, 10)
	var vrf []cbor.RawMessage
	_, err = cbor.Decode(body[5], &vrf)
	require.NoError(t, err)
	require.Len(t, vrf, 2)
	fields := append([]cbor.RawMessage(nil), body...)
	fields[5], err = cbor.Encode(cbor.IndefLengthList{vrf[0], vrf[1]})
	require.NoError(t, err)
	bodyCbor, err := cbor.Encode(fields)
	require.NoError(t, err)
	wire, err := cbor.Encode([]any{cbor.RawMessage(bodyCbor), parts[1]})
	require.NoError(t, err)

	var header DijkstraBlockHeader
	_, err = cbor.Decode(wire, &header)
	require.NoError(t, err)
	require.Equal(t, wire, header.Cbor())
	require.Equal(t, bodyCbor, header.Body.Cbor())
}

// An indefinite-length VRF result is refused by its length before its
// elements are copied, so an oversized one costs no allocation per element.
// Not t.Parallel: testing.AllocsPerRun counts allocations process-wide.
func TestDijkstraBlockHeaderOversizedIndefiniteVrfResult(t *testing.T) {
	valid, err := hex.DecodeString(dijkstraNetFirstHeaderHex)
	require.NoError(t, err)
	var parts []cbor.RawMessage
	_, err = cbor.Decode(valid, &parts)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	var body []cbor.RawMessage
	_, err = cbor.Decode(parts[0], &body)
	require.NoError(t, err)
	require.Len(t, body, 10)
	vrfResult := append([]byte{0x9f}, make([]byte, 60000)...)
	vrfResult = append(vrfResult, 0xff)
	fields := append([]cbor.RawMessage(nil), body...)
	fields[5] = vrfResult
	bodyCbor, err := cbor.Encode(fields)
	require.NoError(t, err)
	wire, err := cbor.Encode([]any{cbor.RawMessage(bodyCbor), parts[1]})
	require.NoError(t, err)

	var header DijkstraBlockHeader
	require.Error(t, header.UnmarshalCBOR(wire))
	allocs := testing.AllocsPerRun(3, func() {
		var header DijkstraBlockHeader
		_ = header.UnmarshalCBOR(wire)
	})
	require.Less(t, allocs, float64(1000))
}
