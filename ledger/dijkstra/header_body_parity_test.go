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

// A header body decodes the same whether it arrives inside a header or on its
// own: both accept or both refuse it, and both keep the wire bytes the KES
// signature covers.
func TestDijkstraBlockHeaderBodyMatchesHeaderDecode(t *testing.T) {
	t.Parallel()
	hash32 := make([]byte, 32)
	hash32[0] = 0xeb
	header := dijkstraHeaderWithBodyFields(
		t, true, []any{hash32, uint64(5)},
	)
	var top []cbor.RawMessage
	_, err := cbor.Decode(header, &top)
	require.NoError(t, err)
	require.Len(t, top, 2)
	definiteBody := []byte(top[0])
	var fields []cbor.RawMessage
	_, err = cbor.Decode(definiteBody, &fields)
	require.NoError(t, err)
	require.Len(t, fields, dijkstraHeaderBodyFieldCount)
	var vrf []cbor.RawMessage
	_, err = cbor.Decode(fields[5], &vrf)
	require.NoError(t, err)
	require.Len(t, vrf, 2)

	encode := func(value any) []byte {
		out, err := cbor.Encode(value)
		require.NoError(t, err)
		return out
	}
	withField := func(index int, value []byte) []byte {
		out := append([]cbor.RawMessage(nil), fields...)
		out[index] = value
		return encode(out)
	}
	indefiniteOuter := func() []byte {
		out := []byte{0x9f}
		for _, field := range fields {
			out = append(out, field...)
		}
		return append(out, 0xff)
	}
	oversizedVrf := append([]byte{0x9f}, make([]byte, 600)...)
	oversizedVrf = append(oversizedVrf, 0xff)

	tests := map[string]struct {
		body  []byte
		valid bool
	}{
		"definite":                   {definiteBody, true},
		"indefinite outer array":     {indefiniteOuter(), true},
		"indefinite vrf result":      {withField(5, encode(cbor.IndefLengthList{vrf[0], vrf[1]})), true},
		"every container indefinite": {indefinitize(t, definiteBody), true},
		"indefinite eb_announcement": {withField(11, indefinitize(t, fields[11])), true},
		"indefinite vrf, 63-byte output": {
			withField(5, encode(cbor.IndefLengthList{make([]byte, 63), vrf[1]})),
			false,
		},
		"oversized indefinite vrf": {withField(5, oversizedVrf), false},
		"indefinite vrf, three elements": {
			withField(5, encode(cbor.IndefLengthList{vrf[0], vrf[1], vrf[1]})),
			false,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wire := encode([]any{cbor.RawMessage(tc.body), top[1]})
			var h DijkstraBlockHeader
			headerErr := h.UnmarshalCBOR(wire)
			var b DijkstraBlockHeaderBody
			bodyErr := b.UnmarshalCBOR(tc.body)
			if !tc.valid {
				require.Error(t, headerErr, "header")
				require.Error(t, bodyErr, "standalone")
				return
			}
			require.NoError(t, headerErr, "header")
			require.NoError(t, bodyErr, "standalone")

			require.Equal(t, tc.body, h.Body.Cbor())
			require.Equal(t, tc.body, b.Cbor())
			out, err := b.MarshalCBOR()
			require.NoError(t, err)
			require.Equal(t, tc.body, out)

			require.Equal(t, h.Body.BlockNumber, b.BlockNumber)
			require.Equal(t, h.Body.Slot, b.Slot)
			require.Equal(t, h.Body.PrevHash, b.PrevHash)
			require.Equal(t, h.Body.IssuerVkey, b.IssuerVkey)
			require.Equal(t, h.Body.VrfKey, b.VrfKey)
			require.Equal(t, h.Body.VrfResult, b.VrfResult)
			require.Equal(t, h.Body.BlockBodySize, b.BlockBodySize)
			require.Equal(t, h.Body.BlockBodyHash, b.BlockBodyHash)
			require.Equal(t, h.Body.OpCert, b.OpCert)
			require.Equal(t, h.Body.ProtoVersion, b.ProtoVersion)

			certified, present := h.LeiosCertified()
			require.True(t, present)
			require.Equal(t, certified, b.LeiosCertified)
			ebHash, ebSize, ok := h.LeiosAnnouncement()
			require.True(t, ok)
			require.NotNil(t, b.EbAnnouncement)
			require.Equal(t, ebHash, b.EbAnnouncement.EbHash)
			require.Equal(t, ebSize, uint64(b.EbAnnouncement.EbSize))
			require.Equal(t, []byte(h.LeiosHeaderExtension[1]), b.EbAnnouncement.Cbor())
		})
	}
}
