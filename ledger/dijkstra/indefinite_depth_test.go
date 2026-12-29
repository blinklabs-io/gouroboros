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
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// nestedWideIndefinite wraps a leaf of leafSize bytes in depth indefinite
// arrays of 24 elements each, so every level's definite head needs two bytes
// where the rewrite writes a one-byte placeholder.
func nestedWideIndefinite(depth, leafSize int) []byte {
	var out []byte
	for range depth {
		out = append(out, 0x9f)
		out = append(out, bytes.Repeat([]byte{0x00}, 23)...)
	}
	out = append(out, 0x5a, byte(leafSize>>24), byte(leafSize>>16), byte(leafSize>>8), byte(leafSize))
	out = append(out, bytes.Repeat([]byte{0xab}, leafSize)...)
	for range depth {
		out = append(out, 0xff)
	}
	return out
}

// nestedWideDefinite is nestedWideIndefinite in definite-length form.
func nestedWideDefinite(depth, leafSize int) []byte {
	var out []byte
	for range depth {
		out = append(out, 0x98, 24)
		out = append(out, bytes.Repeat([]byte{0x00}, 23)...)
	}
	out = append(out, 0x5a, byte(leafSize>>24), byte(leafSize>>16), byte(leafSize>>8), byte(leafSize))
	out = append(out, bytes.Repeat([]byte{0xab}, leafSize)...)
	return out
}

// Each container's definite head needs two bytes where the rewrite writes a
// one-byte placeholder. Shifting the written descendants to make room would
// move the leaf once per level, so the walk must leave everything it has
// written in place and defer the longer heads to a single final pass. The
// bytes the walk has written are therefore exactly the input less the one
// byte each container saves, whatever the depth.
func TestDijkstraHeaderNormalizationIsLinearInDepth(t *testing.T) {
	t.Parallel()
	const leafSize = 1 << 10
	for _, depth := range []int{4, 256} {
		t.Run(fmt.Sprintf("depth %d", depth), func(t *testing.T) {
			t.Parallel()
			raw := nestedWideIndefinite(depth, leafSize)
			walker := &definiteWalker{}
			out := make([]byte, 0, len(raw))
			end, err := walker.walk(raw, 0, &out, 0)
			require.NoError(t, err)
			require.Equal(t, len(raw), end)
			require.Len(
				t,
				walker.heads,
				depth,
				"every container's head is applied once, after the walk",
			)
			require.Len(
				t,
				out,
				len(raw)-depth,
				"the walk wrote %d bytes for %d input bytes; extra bytes mean "+
					"descendants were shifted to widen a head",
				len(out), len(raw),
			)
			require.Equal(
				t,
				nestedWideDefinite(depth, leafSize),
				walker.applyHeads(out),
			)
		})
	}
}
