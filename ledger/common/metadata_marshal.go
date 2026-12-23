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
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
)

func (m MetaInt) MarshalCBOR() ([]byte, error) {
	if raw := m.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	if m.Value == nil {
		return nil, errors.New("metadata int has nil value")
	}
	return cbor.Encode(m.Value)
}

func (m MetaBytes) MarshalCBOR() ([]byte, error) {
	if raw := m.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	return cbor.Encode(m.Value)
}

func (m MetaText) MarshalCBOR() ([]byte, error) {
	if raw := m.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	return cbor.Encode(m.Value)
}

func (m MetaList) MarshalCBOR() ([]byte, error) {
	return m.appendCBOR(nil)
}

// appendCBOR appends the encoding of m to dst. Items are written straight
// into dst, so nesting lists copies each level's bytes once rather than once
// per enclosing level.
func (m MetaList) appendCBOR(dst []byte) ([]byte, error) {
	if raw := m.Cbor(); len(raw) > 0 {
		return append(dst, raw...), nil
	}
	if m.Items == nil {
		encoded, err := cbor.Encode(m.Items)
		if err != nil {
			return nil, err
		}
		return append(dst, encoded...), nil
	}
	dst = appendCBORHeader(dst, cborMajorArray, uint64(len(m.Items)))
	for _, item := range m.Items {
		var err error
		dst, err = appendMetaDatumCBOR(dst, item)
		if err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func (m MetaMap) MarshalCBOR() ([]byte, error) {
	ret, err := m.appendCBOR(nil)
	if err != nil {
		return nil, fmt.Errorf(
			"MetaMap.MarshalCBOR: encode CBOR map: %w",
			err,
		)
	}
	return ret, nil
}

// appendCBOR appends the encoding of m to dst. Keys and values are written
// straight into dst in pair order, so nesting maps through keys or values
// copies each level's bytes once rather than once per enclosing level.
//
// Canonical order is strictly increasing by (encoded length, bytes). Maps
// built by the metadata JSON parser already hold their pairs in that order,
// which the check below confirms from the bytes already written. Only a map
// assembled out of order pays for reordering the bytes of its own level.
func (m MetaMap) appendCBOR(dst []byte) ([]byte, error) {
	if raw := m.Cbor(); len(raw) > 0 {
		return append(dst, raw...), nil
	}
	dst = appendCBORHeader(dst, cborMajorMap, uint64(len(m.Pairs)))
	bodyStart := len(dst)
	spans := make([]encodedMetaPair, 0, len(m.Pairs))
	inOrder := true
	for idx, pair := range m.Pairs {
		var err error
		span := encodedMetaPair{keyStart: len(dst)}
		dst, err = appendMetaDatumCBOR(dst, pair.Key)
		if err != nil {
			return nil, fmt.Errorf("encode metadata map key %d: %w", idx, err)
		}
		span.valueStart = len(dst)
		dst, err = appendMetaDatumCBOR(dst, pair.Value)
		if err != nil {
			return nil, fmt.Errorf(
				"encode metadata map value %d: %w",
				idx,
				err,
			)
		}
		span.end = len(dst)
		if idx > 0 &&
			compareMetaMapKeys(
				dst[spans[idx-1].keyStart:spans[idx-1].valueStart],
				dst[span.keyStart:span.valueStart],
			) >= 0 {
			inOrder = false
		}
		spans = append(spans, span)
	}
	if inOrder {
		return dst, nil
	}
	order, dupIdx := orderMetaMapKeys(
		len(spans),
		func(i, j int) int {
			return compareMetaMapKeys(
				dst[spans[i].keyStart:spans[i].valueStart],
				dst[spans[j].keyStart:spans[j].valueStart],
			)
		},
	)
	if dupIdx >= 0 {
		return nil, fmt.Errorf("duplicate metadata map key at index %d", dupIdx)
	}
	sorted := make([]byte, 0, len(dst)-bodyStart)
	for _, idx := range order {
		sorted = append(sorted, dst[spans[idx].keyStart:spans[idx].end]...)
	}
	copy(dst[bodyStart:], sorted)
	return dst, nil
}

func appendMetaDatumCBOR(
	dst []byte,
	datum TransactionMetadatum,
) ([]byte, error) {
	switch d := datum.(type) {
	case MetaMap:
		return d.appendCBOR(dst)
	case MetaList:
		return d.appendCBOR(dst)
	}
	encoded, err := cbor.Encode(datum)
	if err != nil {
		return nil, err
	}
	return append(dst, encoded...), nil
}

// encodedMetaPair locates one pair's key and value encodings within a buffer.
type encodedMetaPair struct {
	keyStart   int
	valueStart int
	end        int
}

// compareMetaMapKeys orders encoded keys by length, then bytewise.
func compareMetaMapKeys(left, right []byte) int {
	if len(left) != len(right) {
		if len(left) < len(right) {
			return -1
		}
		return 1
	}
	return bytes.Compare(left, right)
}

// orderMetaMapKeys returns the indexes 0..n-1 sorted by cmp. When two keys
// compare equal it also returns the input index at which a duplicate is first
// seen, or -1 if all keys are distinct.
func orderMetaMapKeys(n int, cmp func(i, j int) int) ([]int, int) {
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, cmp)
	dupIdx := -1
	for i := 1; i < n; i++ {
		if cmp(order[i-1], order[i]) != 0 {
			continue
		}
		// The sort is stable, so the first member of a run of equal keys has
		// the lowest input index and the second is where the duplicate is
		// first seen.
		if i < 2 || cmp(order[i-2], order[i-1]) != 0 {
			if dupIdx < 0 || order[i] < dupIdx {
				dupIdx = order[i]
			}
		}
	}
	return order, dupIdx
}

const (
	cborMajorArray = 0x80
	cborMajorMap   = 0xa0
)

// appendCBORHeader appends a definite-length head of the given major type.
func appendCBORHeader(dst []byte, major byte, length uint64) []byte {
	switch {
	case length <= 23:
		return append(dst, major|byte(length))
	case length <= 0xff:
		return append(dst, major|24, byte(length))
	case length <= 0xffff:
		dst = append(dst, major|25, 0, 0)
		binary.BigEndian.PutUint16(dst[len(dst)-2:], uint16(length))
		return dst
	case length <= 0xffffffff:
		dst = append(dst, major|26, 0, 0, 0, 0)
		binary.BigEndian.PutUint32(dst[len(dst)-4:], uint32(length))
		return dst
	default:
		dst = append(dst, major|27, 0, 0, 0, 0, 0, 0, 0, 0)
		binary.BigEndian.PutUint64(dst[len(dst)-8:], length)
		return dst
	}
}

// cborHeaderLen is the length of a definite-length head for length.
func cborHeaderLen(length uint64) int {
	switch {
	case length <= 23:
		return 1
	case length <= 0xff:
		return 2
	case length <= 0xffff:
		return 3
	case length <= 0xffffffff:
		return 5
	default:
		return 9
	}
}

func appendCBORMapHeader(dst []byte, length uint64) []byte {
	return appendCBORHeader(dst, cborMajorMap, length)
}
