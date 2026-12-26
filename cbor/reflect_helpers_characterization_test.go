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
	"math"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type (
	charNamedInt    int16
	charNamedString string
	charNamedBytes  []byte
)

// charGenericStruct has its own Marshal/Unmarshal that EncodeGeneric and
// DecodeGeneric must bypass, and fields they must skip.
type charGenericStruct struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	First    uint64
	Second   string
	Third    []uint64
	notShown int //nolint:unused // must be ignored by the generic helpers
}

func (c *charGenericStruct) MarshalCBOR() ([]byte, error) {
	return []byte{0xf6}, nil
}

func (c *charGenericStruct) UnmarshalCBOR([]byte) error {
	c.First = 999
	return nil
}

func TestGenericHelpersBypassCustomCodecAndKeepFieldOrder(t *testing.T) {
	t.Parallel()
	src := &charGenericStruct{First: 1, Second: "ab", Third: []uint64{2, 3}}

	// array(3) [1, "ab", [2, 3]]
	expected := []byte{0x83, 0x01, 0x62, 'a', 'b', 0x82, 0x02, 0x03}
	data, err := cbor.EncodeGeneric(src)
	require.NoError(t, err)
	assert.Equal(t, expected, data)

	// The type's own MarshalCBOR is what Encode uses.
	custom, err := cbor.Encode(src)
	require.NoError(t, err)
	assert.Equal(t, []byte{0xf6}, custom)

	dest := &charGenericStruct{}
	require.NoError(t, cbor.DecodeGeneric(expected, dest))
	assert.Equal(t, uint64(1), dest.First)
	assert.Equal(t, "ab", dest.Second)
	assert.Equal(t, []uint64{2, 3}, dest.Third)
	assert.Empty(t, dest.Cbor(), "DecodeStoreCbor is not populated")
}

func TestDecodeGenericErrors(t *testing.T) {
	t.Parallel()
	dest := &charGenericStruct{}
	// A map cannot fill a toarray struct, and a truncated array is invalid.
	require.Error(t, cbor.DecodeGeneric([]byte{0xa0}, dest))
	require.Error(t, cbor.DecodeGeneric([]byte{0x83}, dest))
	var notStruct uint64
	require.Error(t, cbor.DecodeGeneric([]byte{0x01}, &notStruct))
}

func TestConstructorEncoderScalarFieldKinds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		fields any
		want   []byte
	}{
		{
			"builtin scalars",
			[]any{uint64(1), int64(-2), "abc", true, nil},
			[]byte{0xd8, 0x79, 0x9f, 0x01, 0x21, 0x63, 'a', 'b', 'c', 0xf5, 0xf6, 0xff},
		},
		{
			"named scalar kinds",
			[]any{charNamedInt(5), charNamedString("a"), uint8(7), int(300)},
			[]byte{0xd8, 0x79, 0x9f, 0x05, 0x61, 'a', 0x07, 0x19, 0x01, 0x2c, 0xff},
		},
		{
			"named byte slice is a byte string",
			[]any{charNamedBytes{1, 2}, [2]byte{3, 4}},
			[]byte{0xd8, 0x79, 0x9f, 0x42, 1, 2, 0x42, 3, 4, 0xff},
		},
		{
			"nested typed slice and map",
			[]any{[]uint64{1, 2}, map[uint64]uint64{1: 2}},
			[]byte{0xd8, 0x79, 0x9f, 0x9f, 0x01, 0x02, 0xff, 0xa1, 0x01, 0x02, 0xff},
		},
		{
			"empty fields",
			[]any{},
			[]byte{0xd8, 0x79, 0x80},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := cbor.Encode(cbor.NewConstructorEncoder(0, tc.fields))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValueMapKeyKinds(t *testing.T) {
	t.Parallel()
	// {1: 10, "a": 11, h'01': 12, [1,2]: 13, NaN: 14}
	data := []byte{
		0xa5,
		0x01, 0x0a,
		0x61, 'a', 0x0b,
		0x41, 0x01, 0x0c,
		0x82, 0x01, 0x02, 0x0d,
		0xf9, 0x7e, 0x00, 0x0e,
	}
	var v cbor.Value
	_, err := cbor.Decode(data, &v)
	require.NoError(t, err)
	m, ok := v.Value().(map[any]any)
	require.True(t, ok)
	// A NaN key does not equal itself, and a composite key is not hashable
	// by value, so both are stored under pointer keys.
	assert.Len(t, m, 5)
	assert.Equal(t, uint64(10), m[uint64(1)])
	assert.Equal(t, uint64(11), m["a"])
	var nan, composite int
	for k, val := range m {
		switch key := k.(type) {
		case *any:
			if f, isFloat := (*key).(float64); isFloat && math.IsNaN(f) {
				nan++
				assert.Equal(t, uint64(14), val)
			} else {
				composite++
				assert.Equal(t, uint64(13), val)
			}
		}
	}
	assert.Equal(t, 1, nan)
	assert.Equal(t, 1, composite)
}
