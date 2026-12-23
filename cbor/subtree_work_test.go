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

package cbor_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

const (
	subtreePayloadSize  = 64 * 1024
	subtreeShallowDepth = 8
	subtreeDeepDepth    = 64
)

// nestedWrapped wraps a byte string of subtreePayloadSize bytes in depth
// singleton collections introduced by header.
func nestedWrapped(header []byte, depth int) []byte {
	data := make([]byte, 0, depth*len(header)+subtreePayloadSize+8)
	for range depth {
		data = append(data, header...)
	}
	data = append(data, 0x5a, 0x00, 0x01, 0x00, 0x00)
	data = append(data, bytes.Repeat([]byte{0xab}, subtreePayloadSize)...)
	return data
}

// bytesPerOp reports the bytes allocated by one call of fn.
func bytesPerOp(fn func()) int64 {
	return testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			fn()
		}
	}).AllocedBytesPerOp()
}

// requireDepthIndependentBytes fails when allocation grows with the number of
// wrapping levels, which means each level copies the subtree below it. The
// payload dominates the cost, so a linear decoder allocates about the same
// at both depths while a copying one allocates in proportion to the depth.
func requireDepthIndependentBytes(
	t *testing.T,
	header []byte,
	run func(t *testing.T, data []byte),
) {
	t.Helper()
	measure := func(depth int) int64 {
		data := nestedWrapped(header, depth)
		run(t, data)
		return bytesPerOp(func() { run(t, data) })
	}
	shallow := measure(subtreeShallowDepth)
	deep := measure(subtreeDeepDepth)
	require.Less(
		t,
		deep,
		shallow*2,
		"allocation at depth %d (%d B/op) must not scale with depth against depth %d (%d B/op)",
		subtreeDeepDepth, deep, subtreeShallowDepth, shallow,
	)
}

// Not t.Parallel: it measures process-wide allocation with testing.Benchmark.
func TestNestedSetDecodeDoesNotCopySubtreePerLevel(t *testing.T) {
	requireDepthIndependentBytes(
		t,
		[]byte{0xd9, 0x01, 0x02, 0x81},
		func(t *testing.T, data []byte) {
			var v cbor.Value
			_, err := cbor.Decode(data, &v)
			require.NoError(t, err)
		},
	)
}

// Not t.Parallel: it measures process-wide allocation with testing.Benchmark.
func TestNestedConstructorJSONDoesNotDecodeSubtreePerLevel(t *testing.T) {
	// Tag 121 holding a one-element array, repeated.
	requireDepthIndependentJSONBytes(t, []byte{0xd8, 0x79, 0x81})
}

// Not t.Parallel: it measures process-wide allocation with testing.Benchmark.
func TestSelfDescribeWrappedConstructorJSONDoesNotDecodeSubtreePerLevel(
	t *testing.T,
) {
	// The same chain with a self-describe tag before every constructor.
	requireDepthIndependentJSONBytes(
		t,
		[]byte{0xd9, 0xd9, 0xf7, 0xd8, 0x79, 0x81},
	)
}

// Not t.Parallel: it measures process-wide allocation with testing.Benchmark.
func TestSelfDescribeWrappedSetDoesNotCopySubtreePerLevel(t *testing.T) {
	requireDepthIndependentBytes(
		t,
		[]byte{0xd9, 0xd9, 0xf7, 0xd9, 0x01, 0x02, 0x81},
		func(t *testing.T, data []byte) {
			var v cbor.Value
			_, err := cbor.Decode(data, &v)
			require.NoError(t, err)
		},
	)
}

func requireDepthIndependentJSONBytes(t *testing.T, header []byte) {
	t.Helper()
	measure := func(depth int) int64 {
		data := nestedWrapped(header, depth)
		var v cbor.Value
		_, err := cbor.Decode(data, &v)
		require.NoError(t, err)
		_, err = v.MarshalJSON()
		require.NoError(t, err)
		return bytesPerOp(func() {
			if _, err := v.MarshalJSON(); err != nil {
				t.Fatal(err)
			}
		})
	}
	shallow := measure(subtreeShallowDepth)
	deep := measure(subtreeDeepDepth)
	require.Less(
		t,
		deep,
		shallow*2,
		"rendering at depth %d (%d B/op) must not scale with depth against depth %d (%d B/op)",
		subtreeDeepDepth, deep, subtreeShallowDepth, shallow,
	)
}

// A self-describe tag carries no meaning, so a value wrapped in any number of
// them decodes and renders as the bare value does.
func TestSelfDescribeWrappedValueMatchesBare(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ wrapped, bare string }{
		"set of byte strings": {
			"d9d9f7d901028141aa", "d901028141aa",
		},
		"set with wrapped member": {
			"d9d9f7d9010281d9d9f741aa", "d901028141aa",
		},
		"set nested in set": {
			"d9d9f7d9010281d9d9f7d9010281d9d9f741aa",
			"d9010281d901028141aa",
		},
		"set with map keyed by array": {
			"d9d9f7d9010281a1810102", "d9010281a1810102",
		},
		"multiply wrapped set": {
			"d9d9f7d9d9f7d9d9f7d901028141aa", "d901028141aa",
		},
		"constructor in constructor": {
			"d87981d9d9f7d8668205d9d9f780", "d87981d8668205d9d9f780",
		},
		"wrapped constructor": {
			"d9d9f7d87981d9d9f7d9d9f7d8668205d9d9f780",
			"d87981d8668205d9d9f780",
		},
		"general constructor fields": {
			"d8668205d9d9f781d8668205d9d9f780",
			"d866820581d866820580",
		},
		"constructor in set": {
			"d9d9f7d9010281d9d9f7d87981d9d9f740",
			"d9010281d8798140",
		},
		"rational": {
			"d9d9f7d9d9f7d81e820102", "d81e820102",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			decode := func(h string) (cbor.Value, error) {
				data, err := hex.DecodeString(h)
				require.NoError(t, err)
				var v cbor.Value
				_, err = cbor.Decode(data, &v)
				return v, err
			}
			wrapped, wrappedErr := decode(tc.wrapped)
			bare, bareErr := decode(tc.bare)
			require.NoError(t, bareErr)
			require.NoError(t, wrappedErr)
			require.IsType(t, bare.Value(), wrapped.Value())
			wrappedJSON, wrappedJSONErr := wrapped.MarshalJSON()
			bareJSON, bareJSONErr := bare.MarshalJSON()
			require.Equal(t, bareJSONErr == nil, wrappedJSONErr == nil)
			if bareJSONErr != nil {
				return
			}
			render := func(b []byte) any {
				var out map[string]any
				require.NoError(t, json.Unmarshal(b, &out))
				return out["json"]
			}
			require.Equal(t, render(bareJSON), render(wrappedJSON))
		})
	}
}

// The set members keep the types the bare decode gives them.
func TestSelfDescribeWrappedSetMembers(t *testing.T) {
	t.Parallel()
	data, err := hex.DecodeString("d9d9f7d901028141aa")
	require.NoError(t, err)
	var v cbor.Value
	_, err = cbor.Decode(data, &v)
	require.NoError(t, err)
	set, ok := v.Value().(cbor.Set)
	require.True(t, ok)
	require.Len(t, set, 1)
	require.IsType(t, cbor.ByteString{}, set[0])
}

func TestNestedConstructorJSONRendering(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ cbor, json string }{
		"alternative in alternative": {
			"d87981d87a80",
			`{"constructor":0,"fields":[{"constructor":1,"fields":[]}]}`,
		},
		"general definite": {
			"d87981d8668205" + "80",
			`{"constructor":0,"fields":[{"constructor":5,"fields":[]}]}`,
		},
		"general indefinite": {
			"d87981d8669f0581" + "01ff",
			`{"constructor":0,"fields":[{"constructor":5,"fields":[{"int":1}]}]}`,
		},
		"through list and set": {
			"d8798182d9010281d87b80" + "01",
			`{"constructor":0,"fields":[{"list":[{"list":[{"constructor":2,"fields":[]}]},{"int":1}]}]}`,
		},
		"second alternative range": {
			"d87981d9050080",
			`{"constructor":0,"fields":[{"constructor":7,"fields":[]}]}`,
		},
		"general indefinite before sibling": {
			"d87982d8669f058101ff" + "01",
			`{"constructor":0,"fields":[{"constructor":5,"fields":[{"int":1}]},{"int":1}]}`,
		},
		"general indefinite empty before sibling": {
			"d87982d8669f188080ff" + "01",
			`{"constructor":0,"fields":[{"constructor":128,"fields":[]},{"int":1}]}`,
		},
		"general indefinite before parent break": {
			"d8799fd8669f058101ff" + "ff",
			`{"constructor":0,"fields":[{"constructor":5,"fields":[{"int":1}]}]}`,
		},
		"general indefinite in set before sibling": {
			"d87982d9010281d8669f058101ff" + "01",
			`{"constructor":0,"fields":[{"list":[{"constructor":5,"fields":[{"int":1}]}]},{"int":1}]}`,
		},
		"general indefinite in set before parent break": {
			"d8799fd9010281d8669f058101ff" + "ff",
			`{"constructor":0,"fields":[{"list":[{"constructor":5,"fields":[{"int":1}]}]}]}`,
		},
		"general indefinite in alternative before sibling": {
			"d87982d87a81d8669f058101ff" + "01",
			`{"constructor":0,"fields":[{"constructor":1,"fields":[{"constructor":5,"fields":[{"int":1}]}]},{"int":1}]}`,
		},
		"general indefinite in general indefinite": {
			"d87981d8669f0581d8669f0680ff" + "ff",
			`{"constructor":0,"fields":[{"constructor":5,"fields":[{"constructor":6,"fields":[]}]}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := hex.DecodeString(tc.cbor)
			require.NoError(t, err)
			var v cbor.Value
			_, err = cbor.Decode(data, &v)
			require.NoError(t, err)
			out, err := json.Marshal(v.Value())
			require.NoError(t, err)
			require.JSONEq(t, tc.json, string(out))
		})
	}
}

// An indefinite tag 102 content with a third item is rejected even when a
// sibling follows the constructor.
func TestNestedGeneralConstructorExtraItemRejected(t *testing.T) {
	t.Parallel()
	for _, h := range []string{
		"d87981d8669f05800102ff",
		"d87982d8669f058001ff01",
	} {
		data, err := hex.DecodeString(h)
		require.NoError(t, err)
		var v cbor.Value
		_, err = cbor.Decode(data, &v)
		require.NoError(t, err)
		_, err = json.Marshal(v.Value())
		require.ErrorContains(t, err, "got more", h)
	}
}
