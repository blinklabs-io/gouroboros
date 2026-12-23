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

package common

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

// keyNestedDetailedJSON nests singleton maps through their keys, levels deep,
// around a bytes leaf of leafBytes bytes.
func keyNestedDetailedJSON(levels, leafBytes int) []byte {
	leaf := `{"bytes":"` + strings.Repeat("ab", leafBytes) + `"}`
	return []byte(
		`{"1":` + strings.Repeat(`{"map":[{"v":{"int":1},"k":`, levels) +
			leaf + strings.Repeat("}]}", levels) + `}`,
	)
}

func TestMetadataJSONKeyNestedMapsAreLinearInDepth(t *testing.T) {
	// Not t.Parallel: measures process-wide heap allocation (TotalAlloc),
	// which concurrent tests would inflate.
	const leafBytes = 32 * 1024
	// The deep document opens 960 containers, under
	// MetadataJSONMaxNestingDepth.
	const small, large = 40, 320
	smallInput := keyNestedDetailedJSON(small, leafBytes)
	largeInput := keyNestedDetailedJSON(large, leafBytes)

	measure := func(input []byte, work func([]byte)) uint64 {
		best := ^uint64(0)
		for range 3 {
			best = min(best, allocatedBytes(func() { work(input) }))
		}
		return best
	}
	parse := func(input []byte) TransactionMetadatum {
		md, err := ParseCardanoCLIMetadataJSONDetailedSchema(input)
		require.NoError(t, err)
		return md
	}
	// The leaf dominates the cost, so a linear implementation allocates
	// about the same at both depths while one that copies the key subtree at
	// every level allocates in proportion to the depth (8x here).
	requireFlat := func(name string, smallBytes, largeBytes uint64) {
		t.Helper()
		require.Less(
			t,
			largeBytes,
			smallBytes*3,
			"%s allocated %d bytes at depth %d and %d at depth %d",
			name, smallBytes, small, largeBytes, large,
		)
	}
	requireFlat(
		"parse",
		measure(smallInput, func(in []byte) { parse(in) }),
		measure(largeInput, func(in []byte) { parse(in) }),
	)

	smallMd, largeMd := parse(smallInput), parse(largeInput)
	encode := func(md TransactionMetadatum) func([]byte) {
		return func([]byte) {
			_, err := cbor.Encode(md)
			require.NoError(t, err)
		}
	}
	requireFlat(
		"encode",
		measure(nil, encode(smallMd)),
		measure(nil, encode(largeMd)),
	)
}

func TestMetadataJSONKeyNestedMapsEncodeUnchanged(t *testing.T) {
	t.Parallel()
	md, err := ParseCardanoCLIMetadataJSONDetailedSchema(
		keyNestedDetailedJSON(2, 2),
	)
	require.NoError(t, err)
	got, err := cbor.Encode(md)
	require.NoError(t, err)
	// {1: {{h'abab': 1}: 1}}
	require.Equal(
		t,
		"a101a1a142abab0101",
		hex.EncodeToString(got),
	)
}
