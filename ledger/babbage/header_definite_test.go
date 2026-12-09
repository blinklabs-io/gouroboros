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

package babbage

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// indefiniteArray rewrites a definite-length array whose head is a single
// byte as an indefinite-length array.
func indefiniteArray(t *testing.T, definite []byte) []byte {
	t.Helper()
	require.NotEmpty(t, definite)
	require.Equal(t, byte(0x80), definite[0]&0xe0)
	require.Less(t, definite[0]&0x1f, byte(24))
	return append(append([]byte{0x9f}, definite[1:]...), 0xff)
}

// The header, its body and the body's VRF result are fixed-shape records that
// the reference ledger reads with definite-length array heads. The operational
// certificate and the protocol version accept either form.
func TestBabbageBlockHeaderArrayLengthForms(t *testing.T) {
	t.Parallel()
	headerCbor, bodyCbor := encodeBabbageHeaderWithPrevHash(
		t,
		cbor.RawMessage{0xf6},
	)
	bodyFields := make([]cbor.RawMessage, 10)
	_, err := cbor.Decode(bodyCbor, &bodyFields)
	require.NoError(t, err)

	headerWithBody := func(body []byte) []byte {
		out, err := cbor.Encode([]any{
			cbor.RawMessage(body),
			make([]byte, 448),
		})
		require.NoError(t, err)
		return out
	}
	bodyWithField := func(index int, field []byte) []byte {
		fields := append([]cbor.RawMessage(nil), bodyFields...)
		fields[index] = field
		out, err := cbor.Encode(fields)
		require.NoError(t, err)
		return out
	}

	cases := []struct {
		name   string
		header []byte
		valid  bool
	}{
		{"definite", headerCbor, true},
		{"indefinite header", indefiniteArray(t, headerCbor), false},
		{
			"indefinite body",
			headerWithBody(indefiniteArray(t, bodyCbor)),
			false,
		},
		{
			"indefinite VRF result",
			headerWithBody(
				bodyWithField(5, indefiniteArray(t, bodyFields[5])),
			),
			false,
		},
		{
			"indefinite operational certificate",
			headerWithBody(
				bodyWithField(8, indefiniteArray(t, bodyFields[8])),
			),
			true,
		},
		{
			"indefinite protocol version",
			headerWithBody(
				bodyWithField(9, indefiniteArray(t, bodyFields[9])),
			),
			true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var header BabbageBlockHeader
			_, err := cbor.Decode(tc.header, &header)
			if tc.valid {
				require.NoError(t, err)
				assert.Equal(t, tc.header, header.Cbor())
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), "definite")
		})
	}
}
