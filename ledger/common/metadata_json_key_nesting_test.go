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
	"math/big"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

// nestedDetailedJSON nests one container per level around a bytes leaf of
// leafBytes bytes. open and closeStr wrap each level; the next level (or the
// leaf) is spliced where open ends.
func nestedDetailedJSON(open, closeStr string, levels, leafBytes int) []byte {
	leaf := `{"bytes":"` + strings.Repeat("ab", leafBytes) + `"}`
	return []byte(
		`{"1":` + strings.Repeat(open, levels) + leaf +
			strings.Repeat(closeStr, levels) + `}`,
	)
}

// keyNestedDetailedJSON nests singleton maps through their keys.
func keyNestedDetailedJSON(levels, leafBytes int) []byte {
	return nestedDetailedJSON(
		`{"map":[{"v":{"int":1},"k":`, "}]}", levels, leafBytes,
	)
}

func TestMetadataJSONNestedContainersAreLinearInDepth(t *testing.T) {
	// Not t.Parallel: measures process-wide heap allocation (TotalAlloc),
	// which concurrent tests would inflate.
	const leafBytes = 32 * 1024
	// The deep documents open at most 960 containers, under
	// MetadataJSONMaxNestingDepth.
	const smallDepth, largeDepth = 40, 320
	shapes := []struct {
		name, open, closeStr string
	}{
		{"singleton map via key", `{"map":[{"v":{"int":1},"k":`, "}]}"},
		{
			"two-pair map via key",
			`{"map":[{"k":{"int":1},"v":{"int":1}},{"v":{"int":1},"k":`,
			"}]}",
		},
		{
			"two-pair map via value",
			`{"map":[{"k":{"int":1},"v":{"int":1}},{"k":{"int":2},"v":`,
			"}]}",
		},
		{"list", `{"list":[{"int":1},`, "]}"},
	}
	measure := func(work func()) uint64 {
		best := ^uint64(0)
		for range 3 {
			best = min(best, allocatedBytes(work))
		}
		return best
	}
	parse := func(input []byte) TransactionMetadatum {
		md, err := ParseCardanoCLIMetadataJSONDetailedSchema(input)
		require.NoError(t, err)
		return md
	}
	// Per-node overhead grows with depth in any implementation, so isolate
	// the bytes attributable to the leaf: the allocation difference against
	// the same document with an empty leaf. A linear implementation touches
	// the leaf a fixed number of times at every depth, while one that
	// copies the subtree at every level touches it once per level (8x here).
	requireFlat := func(name string, small, large uint64) {
		t.Helper()
		require.Less(
			t,
			large,
			small*3,
			"%s: leaf-attributable allocation was %d bytes at depth %d "+
				"and %d at depth %d",
			name, small, smallDepth, large, largeDepth,
		)
	}
	leafCost := func(
		name string,
		open, closeStr string,
		depth int,
		cost func(input []byte) uint64,
	) uint64 {
		withLeaf := cost(nestedDetailedJSON(open, closeStr, depth, leafBytes))
		empty := cost(nestedDetailedJSON(open, closeStr, depth, 0))
		require.Greater(t, withLeaf, empty, name)
		return withLeaf - empty
	}
	parseCost := func(input []byte) uint64 {
		return measure(func() { parse(input) })
	}
	encodeCost := func(input []byte) uint64 {
		md := parse(input)
		return measure(func() {
			_, err := cbor.Encode(md)
			require.NoError(t, err)
		})
	}
	for _, shape := range shapes {
		for _, op := range []struct {
			name string
			cost func(input []byte) uint64
		}{{"parse", parseCost}, {"encode", encodeCost}} {
			name := shape.name + " " + op.name
			requireFlat(
				name,
				leafCost(name, shape.open, shape.closeStr, smallDepth, op.cost),
				leafCost(name, shape.open, shape.closeStr, largeDepth, op.cost),
			)
		}
	}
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

func TestMetaMapMarshalOrdersUnsortedPairs(t *testing.T) {
	t.Parallel()
	text := func(v string) MetaText { return MetaText{Value: v} }
	num := func(v int64) MetaInt { return MetaInt{Value: big.NewInt(v)} }
	// Keys deliberately out of order at both levels: the inner map is a
	// value, the list sits in a key position.
	md := MetaMap{Pairs: []MetaPair{
		{Key: text("bb"), Value: num(1)},
		{Key: MetaList{Items: []TransactionMetadatum{num(7)}}, Value: num(2)},
		{Key: num(5), Value: MetaMap{Pairs: []MetaPair{
			{Key: text("b"), Value: num(1)},
			{Key: text("a"), Value: num(2)},
		}}},
		{Key: text("aa"), Value: num(3)},
	}}
	got, err := cbor.Encode(md)
	require.NoError(t, err)
	// {5: {"a": 2, "b": 1}, [7]: 2, "aa": 3, "bb": 1}
	require.Equal(
		t,
		"a405a2616102616201"+"810702"+"626161"+"03"+"626262"+"01",
		hex.EncodeToString(got),
	)
}

func TestMetaMapMarshalRejectsDuplicateKeys(t *testing.T) {
	t.Parallel()
	num := func(v int64) MetaInt { return MetaInt{Value: big.NewInt(v)} }
	md := MetaMap{Pairs: []MetaPair{
		{Key: num(1), Value: num(1)},
		{Key: num(3), Value: num(1)},
		{Key: num(2), Value: num(1)},
		{Key: num(3), Value: num(2)},
	}}
	_, err := cbor.Encode(md)
	require.ErrorContains(t, err, "duplicate metadata map key at index 3")
}

func TestMetaListMarshalEmptyAndNil(t *testing.T) {
	t.Parallel()
	got, err := cbor.Encode(MetaList{Items: []TransactionMetadatum{}})
	require.NoError(t, err)
	require.Equal(t, "80", hex.EncodeToString(got))
	got, err = cbor.Encode(MetaMap{})
	require.NoError(t, err)
	require.Equal(t, "a0", hex.EncodeToString(got))
	got, err = cbor.Encode(MetaList{})
	require.NoError(t, err)
	require.Equal(t, mustEncodeNilItems(t), got)
}

func mustEncodeNilItems(t *testing.T) []byte {
	t.Helper()
	got, err := cbor.Encode([]TransactionMetadatum(nil))
	require.NoError(t, err)
	return got
}

func TestMetadataJSONSortsAndRejectsTiedKeys(t *testing.T) {
	t.Parallel()
	// Four keys with equal encoded length force the bytewise tie-break.
	md, err := ParseCardanoCLIMetadataJSONNoSchema(
		[]byte(`{"1":{"d":1,"b":2,"c":3,"a":4}}`),
	)
	require.NoError(t, err)
	got, err := cbor.Encode(md)
	require.NoError(t, err)
	// {1: {"a": 4, "b": 2, "c": 3, "d": 1}}
	require.Equal(
		t,
		"a101a46161046162026163036164"+"01",
		hex.EncodeToString(got),
	)
	_, err = ParseCardanoCLIMetadataJSONDetailedSchema([]byte(
		`{"1":{"map":[` +
			`{"k":{"int":2},"v":{"int":1}},` +
			`{"k":{"int":3},"v":{"int":1}},` +
			`{"k":{"int":3},"v":{"int":2}},` +
			`{"k":{"int":2},"v":{"int":2}}]}}`,
	))
	require.ErrorContains(t, err, "at index 2")
}
