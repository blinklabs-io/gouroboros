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

package cbor

import (
	"errors"
	"fmt"

	_cbor "github.com/fxamacker/cbor/v2"
)

// rawMapPresizePairs caps the capacity DecodeRawMap reserves from a declared
// pair count. It covers every transaction body and protocol parameter update
// field map without growth, while a larger declared count costs only the
// entries that actually decode.
const rawMapPresizePairs = 32

// RawMapKey lists the key types DecodeRawMap accepts. Every one is hashable
// whatever its value, so a decoded key can always index the result.
type RawMapKey interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~string
}

// DecodeRawMap decodes the CBOR map at the start of data into a map of
// undecoded values, applying the same well-formedness, collection limit, and
// duplicate-key rules as DecodeLedgerMap. It returns the map and the number of
// bytes read. A CBOR null yields a nil map, and tags wrapping the map are
// accepted or rejected as DecodeLedgerMap would. It stops at the first key that
// does not decode as K, so memory grows only with entries that decode, never
// with the pair count the input declares.
func DecodeRawMap[K RawMapKey](data []byte) (map[K]RawMessage, int, error) {
	return DecodeMapIncremental[K, RawMessage](data, nil)
}

// DecodeRawMapView is like DecodeRawMap, but values reference data directly,
// with any leading self-described CBOR tags removed as DecodeRawMap does.
// The caller must keep data immutable while using the returned map.
func DecodeRawMapView[K RawMapKey](data []byte) (map[K]RawMessage, int, error) {
	return decodeMapIncremental[K, RawMessage](data, nil, true, nil)
}

// DecodeRawMapViewChecked is like DecodeRawMapView, but calls checkField
// with each key and its original encoded value before storing the field.
// The value includes any leading tags that the returned view may strip.
func DecodeRawMapViewChecked[K RawMapKey](
	data []byte,
	checkField func(K, []byte) error,
) (map[K]RawMessage, int, error) {
	return decodeMapIncremental[K, RawMessage](data, nil, true, checkField)
}

// DecodeMapIncremental decodes the CBOR map at the start of data into a Go map
// with DecodeRawMap's rules, decoding each value as V. It calls checkKey, when
// not nil, with every key as it decodes and stops with its error, so a caller
// can refuse an unwanted key before any later pair is read. V decodes through
// its own UnmarshalCBOR when it has one, so an invalid value stops the walk
// too. K must be a type whose values are always hashable, such as an integer,
// string, or byte array.
func DecodeMapIncremental[K comparable, V any](
	data []byte,
	checkKey func(K) error,
) (map[K]V, int, error) {
	return decodeMapIncremental[K, V](data, checkKey, false, nil)
}

func decodeMapIncremental[K comparable, V any](
	data []byte,
	checkKey func(K) error,
	borrowRaw bool,
	checkField func(K, []byte) error,
) (map[K]V, int, error) {
	content := SkipTags(data)
	tagsSize := len(data) - len(content)
	count, headerSize, indefinite := MapInfo(content)
	if count < 0 {
		// Without a map head there is no pair count to size from, so the
		// full decoder can report null, another type, or a bad head.
		var fields map[K]V
		n, err := DecodeLedgerMap(data, &fields)
		if err != nil {
			return nil, 0, err
		}
		return fields, n, nil
	}
	decMode, err := getDecMode()
	if err != nil {
		return nil, 0, err
	}
	if decMode == nil {
		return nil, 0, errors.New("CBOR decoder mode not initialized")
	}
	// Decoding into a Go map would not do: fxamacker sizes a nil map from
	// the declared count, and on a bad key records an error per pair and
	// keeps walking. Validating the whole item first keeps the limits a full
	// decode applies, and lets the walk below index without bounds checks.
	var item listItem
	rest, err := decMode.UnmarshalFirst(data, &item)
	if err != nil {
		return nil, 0, err
	}
	n := len(data) - len(rest)
	if tagsSize > 0 {
		// Whether a tag may wrap a map does not depend on its contents, so
		// the same tags around an empty map get the full decoder's verdict
		// without sizing anything from the declared count.
		probe := make([]byte, tagsSize+1)
		copy(probe, data[:tagsSize])
		probe[tagsSize] = 0xa0
		var empty map[K]V
		if _, err := decMode.UnmarshalFirst(probe, &empty); err != nil {
			return nil, 0, err
		}
	}
	fields := make(map[K]V, min(count, rawMapPresizePairs))
	pos := tagsSize + int(headerSize)
	var key, zeroKey K
	if borrowRaw {
		// Keep the raw value out of the address-taken V used by the copying
		// path, and strip self-described tags as RawMessage decoding does.
		for i := 0; indefinite || i < count; i++ {
			if indefinite && data[pos] == 0xff {
				break
			}
			key = zeroKey
			if rest, err = decMode.UnmarshalFirst(data[pos:n], &key); err != nil {
				return nil, 0, err
			}
			pos = n - len(rest)
			if checkKey != nil {
				if err := checkKey(key); err != nil {
					return nil, 0, err
				}
			}
			start := pos
			if rest, err = decMode.UnmarshalFirst(data[pos:n], &item); err != nil {
				return nil, 0, err
			}
			pos = n - len(rest)
			if checkField != nil {
				if err := checkField(key, data[start:pos]); err != nil {
					return nil, 0, err
				}
			}
			for start < pos && data[start]>>5 == CborTypeTag>>5 {
				if number, _ := tagNumber(data[start:pos]); number != selfDescribedTag {
					break
				}
				start += tagHeadSize(data[start])
			}
			if _, found := fields[key]; found {
				return nil, 0, &_cbor.DupMapKeyError{Key: key, Index: i}
			}
			fields[key] = any(RawMessage(data[start:pos:pos])).(V)
		}
		return fields, n, nil
	}
	// Declared once: each pointer handed to UnmarshalFirst escapes, so
	// per-pair variables would cost two heap allocations per pair.
	var value, zeroValue V
	for i := 0; indefinite || i < count; i++ {
		if indefinite && data[pos] == 0xff {
			break
		}
		key = zeroKey
		if rest, err = decMode.UnmarshalFirst(data[pos:n], &key); err != nil {
			return nil, 0, err
		}
		pos = n - len(rest)
		if checkKey != nil {
			if err := checkKey(key); err != nil {
				return nil, 0, err
			}
		}
		// RawMessage decodes by appending to its receiver, so a value
		// must start zeroed to avoid sharing the previous backing array.
		value = zeroValue
		if rest, err = decMode.UnmarshalFirst(data[pos:n], &value); err != nil {
			return nil, 0, err
		}
		pos = n - len(rest)
		if _, found := fields[key]; found {
			return nil, 0, &_cbor.DupMapKeyError{Key: key, Index: i}
		}
		fields[key] = value
	}
	return fields, n, nil
}

// selfDescribedTag is the CBOR tag number the decoder strips before a value.
const selfDescribedTag = 55799

// tagHeadSize returns the size of the tag head that begins with first.
func tagHeadSize(first byte) int {
	if info := first & 0x1f; info >= 24 {
		return 1 + 1<<(info-24)
	}
	return 1
}

// ValidateMapFields checks required integer keys and rejects explicitly empty
// array, map, or set values for selected fields in a CBOR map.
func ValidateMapFields(
	data []byte,
	requiredKeys []uint64,
	nonEmptyKeys []uint64,
) error {
	fields, _, err := DecodeRawMapView[uint64](data)
	if err != nil {
		return fmt.Errorf("decode CBOR integer-keyed map: %w", err)
	}
	for _, key := range requiredKeys {
		if _, found := fields[key]; !found {
			return fmt.Errorf("required CBOR map field %d is missing", key)
		}
	}
	for _, key := range nonEmptyKeys {
		field, found := fields[key]
		if !found {
			continue
		}
		empty, collection, err := emptyCollection(field)
		if err != nil {
			return fmt.Errorf("decode CBOR map field %d: %w", key, err)
		}
		if !collection {
			return fmt.Errorf(
				"CBOR map field %d is not an array, map, or set",
				key,
			)
		}
		if empty {
			return fmt.Errorf("CBOR map field %d must not be empty", key)
		}
	}
	return nil
}

func emptyCollection(data []byte) (empty, collection bool, err error) {
	if len(data) == 0 {
		return false, false, errors.New("empty CBOR value")
	}
	major := data[0] >> 5
	additional := data[0] & 31
	if major == 6 {
		headerSize := 1
		switch additional {
		case 24:
			headerSize += 1
		case 25:
			headerSize += 2
		case 26:
			headerSize += 4
		case 27:
			headerSize += 8
		case 31:
			return false, false, errors.New("indefinite CBOR tag")
		}
		if len(data) <= headerSize {
			return false, false, errors.New("truncated CBOR tag")
		}
		return emptyCollection(data[headerSize:])
	}
	if major != 4 && major != 5 {
		return false, false, nil
	}
	if additional == 31 {
		return len(data) > 1 && data[1] == 0xff, true, nil
	}
	if additional < 24 {
		return additional == 0, true, nil
	}
	var length uint64
	headerSize := 1
	var width int
	switch additional {
	case 24:
		width = 1
	case 25:
		width = 2
	case 26:
		width = 4
	case 27:
		width = 8
	default:
		return false, false, errors.New("invalid CBOR collection length")
	}
	headerSize += width
	if len(data) < headerSize {
		return false, false, errors.New("truncated CBOR collection")
	}
	for _, b := range data[1:headerSize] {
		length = length<<8 | uint64(b)
	}
	return length == 0, true, nil
}
