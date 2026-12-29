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
	"errors"
	"math"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

func TestImmutableCursorPositions(t *testing.T) {
	raw := func() any { return new(cbor.RawMessage) }
	number := func() any { return new(uint64) }
	numbers := func() any { return new([]uint64) }

	for _, tc := range []struct {
		name     string
		wire     []byte
		dest     func() any
		skip     bool
		position int
	}{
		{"raw", []byte{0xa0, 7}, raw, false, 1},
		{"structural skip tag", []byte{0xc2, 1, 7}, nil, true, 2},
		{"validated raw tag", []byte{0xc2, 1, 7}, raw, false, 2},
		{"type mismatch", []byte{0x82, 1, 2, 7}, number, false, 3},
		{"partial array", []byte{0x82, 1, 0x61, 'a', 7}, numbers, false, 4},
		{"truncated raw", []byte{0x82, 1}, raw, false, 0},
		{"truncated skip", []byte{0x82, 1}, nil, true, 0},
		{"empty raw", nil, raw, false, 0},
		{"empty skip", nil, nil, true, 0},
		{"nil destination", []byte{1, 7}, func() any { return nil }, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, err := cbor.NewStreamDecoder(tc.wire)
			require.NoError(t, err)
			cur, err := cbor.NewImmutableCursor(tc.wire)
			require.NoError(t, err)
			var wantErr, gotErr error
			if tc.skip {
				var wantStart, wantLen, gotStart, gotLen int
				wantStart, wantLen, wantErr = old.Skip()
				gotStart, gotLen, gotErr = cur.Skip()
				require.Equal(t, wantStart, gotStart)
				require.Equal(t, wantLen, gotLen)
			} else {
				wantValue, gotValue := tc.dest(), tc.dest()
				var wantStart, gotStart int
				var wantRaw, gotRaw []byte
				wantStart, wantRaw, wantErr = old.DecodeRaw(wantValue)
				gotStart, gotRaw, gotErr = cur.DecodeRaw(gotValue)
				require.Equal(t, wantStart, gotStart)
				require.Equal(t, wantRaw, gotRaw)
				require.Equal(t, wantValue, gotValue)
			}
			if wantErr == nil {
				require.NoError(t, gotErr)
			} else {
				require.IsType(t, wantErr, gotErr)
				require.EqualError(t, gotErr, wantErr.Error())
			}
			require.Equal(t, tc.position, old.Position())
			require.Equal(t, old.Position(), cur.Position())
			if tc.position > 0 && tc.position < len(tc.wire) {
				var next uint64
				_, _, err = cur.Decode(&next)
				require.NoError(t, err)
				require.Equal(t, uint64(7), next)
			}
		})
	}
}

func TestImmutableCursorAdvance(t *testing.T) {
	cursor, err := cbor.NewImmutableCursor([]byte{1, 2})
	require.NoError(t, err)
	require.NoError(t, cursor.Advance(1))
	for _, invalid := range []int{-1, 2, math.MaxInt} {
		require.Error(t, cursor.Advance(invalid))
		require.Equal(t, 1, cursor.Position())
	}
	require.NoError(t, cursor.Advance(1))
	require.NoError(t, cursor.Advance(0))
	require.Equal(t, 2, cursor.Position())
}

func TestImmutableCursorDecodeRawView(t *testing.T) {
	wire := []byte{0x82, 0x01, 0x02, 0x07}
	cur, err := cbor.NewImmutableCursor(wire)
	require.NoError(t, err)
	start, raw, err := cur.DecodeRawView()
	require.NoError(t, err)
	require.Equal(t, 0, start)
	require.Equal(t, wire[:3], raw)
	require.Same(t, &wire[0], &raw[0])
	require.Equal(t, 3, cur.Position())
	var next uint64
	_, _, err = cur.Decode(&next)
	require.NoError(t, err)
	require.Equal(t, uint64(7), next)

	truncated := []byte{0x82, 0x01}
	view, err := cbor.NewImmutableCursor(truncated)
	require.NoError(t, err)
	copying, err := cbor.NewImmutableCursor(truncated)
	require.NoError(t, err)
	_, _, viewErr := view.DecodeRawView()
	var discarded cbor.RawMessage
	_, _, copyingErr := copying.DecodeRaw(&discarded)
	require.EqualError(t, viewErr, copyingErr.Error())
	require.Equal(t, copying.Position(), view.Position())
}

func TestImmutableArrayItemCursorCountsOuterArray(t *testing.T) {
	limit := cbor.MaxNestedLevels
	for _, tc := range []struct {
		name  string
		depth int
		valid bool
	}{
		{"at limit", limit - 1, true},
		{"over limit", limit, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := append(bytes.Repeat([]byte{0x81}, tc.depth), 0x00)
			cursor, err := cbor.NewImmutableArrayItemCursor(item)
			require.NoError(t, err)
			_, _, err = cursor.DecodeRawView()
			if tc.valid {
				require.NoError(t, err)
				require.Equal(t, len(item), cursor.Position())
			} else {
				require.ErrorContains(t, err, "exceeded max nested level")
			}
		})
	}
}

type editingItem struct{ calls int }

func (m *editingItem) UnmarshalCBOR(data []byte) error {
	m.calls++
	data[0] = 0
	return errors.New("callback")
}

func TestImmutableCursorIsolatesCustomDestinations(t *testing.T) {
	original := []byte{0x81, 0x01, 0x07}
	for _, nested := range []bool{true, false} {
		wire := bytes.Clone(original)
		cur, err := cbor.NewImmutableCursor(wire)
		require.NoError(t, err)
		var item editingItem
		if nested {
			var items []editingItem
			_, _, err = cur.Decode(&items)
			require.Len(t, items, 1)
			item = items[0]
		} else {
			require.NoError(t, cur.Advance(1))
			_, _, err = cur.Decode(&item)
		}
		require.EqualError(t, err, "callback")
		require.Equal(t, 1, item.calls)
		require.Equal(t, original, wire)
		require.Equal(t, 2, cur.Position())
		var next uint64
		_, _, err = cur.Decode(&next)
		require.NoError(t, err)
		require.Equal(t, uint64(7), next)
	}
}
