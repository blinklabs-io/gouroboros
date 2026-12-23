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
	"math"
	"testing"
	"time"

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

// The rewrite writes into a buffer sized for the input, and a 24-element
// container's definite head takes as many bytes as its indefinite head and
// break, so the cost of shifting descendants shows up as time, not as
// allocation.
func TestDijkstraHeaderNormalizationIsLinearInDepth(t *testing.T) {
	t.Parallel()
	const (
		leafSize     = 1 << 20
		shallowDepth = 4
		deepDepth    = 256
	)
	measure := func(depth int) time.Duration {
		data := nestedWideIndefinite(depth, leafSize)
		best := time.Duration(math.MaxInt64)
		for range 7 {
			var h DijkstraBlockHeader
			start := time.Now()
			// The shape is invalid; the work done before rejecting it is
			// what is measured.
			err := h.UnmarshalCBOR(data)
			best = min(best, time.Since(start))
			require.Error(t, err)
		}
		return best
	}
	shallow, deep := measure(shallowDepth), measure(deepDepth)
	// The leaf dominates a linear rewrite, so both depths cost about the
	// same; shifting the leaf once per level makes the deep input cost
	// roughly deepDepth/shallowDepth times as much.
	require.Less(
		t,
		deep,
		shallow*4,
		"normalizing took %s at depth %d and %s at depth %d",
		shallow, shallowDepth, deep, deepDepth,
	)
}
