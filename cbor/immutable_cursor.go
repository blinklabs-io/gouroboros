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
	"bytes"
	"errors"
	"reflect"

	_cbor "github.com/fxamacker/cbor/v2"
)

// ImmutableCursor walks successive items in a caller-owned immutable slice.
type ImmutableCursor struct {
	data []byte
	pos  int
	mode _cbor.DecMode
}

// NewImmutableCursor creates a cursor over data. The caller must keep data
// immutable while using the cursor or any view returned by DecodeRaw.
func NewImmutableCursor(data []byte) (*ImmutableCursor, error) {
	mode, err := getDecMode()
	if err != nil {
		return nil, err
	}
	return &ImmutableCursor{data: data, mode: mode}, nil
}

// NewImmutableArrayItemCursor creates a cursor for items inside an array
// whose header was already consumed. The array still counts toward the
// configured nesting limit.
func NewImmutableArrayItemCursor(data []byte) (*ImmutableCursor, error) {
	mode, err := getDecMode()
	if err != nil {
		return nil, err
	}
	if mode == nil {
		return nil, errors.New("CBOR decoder mode not initialized")
	}
	itemMode, err := arrayItemDecMode(mode)
	if err != nil {
		return nil, err
	}
	return &ImmutableCursor{data: data, mode: itemMode}, nil
}

// Position returns the offset of the next item.
func (c *ImmutableCursor) Position() int { return c.pos }

// Advance moves the cursor forward by n bytes.
func (c *ImmutableCursor) Advance(n int) error {
	if n < 0 {
		return errors.New("cannot advance by negative amount")
	}
	if n > len(c.data)-c.pos {
		return errors.New("advance would exceed data bounds")
	}
	c.pos += n
	return nil
}

// Skip advances past an item with well-formed syntax and returns its offset
// and length. It leaves the cursor in place if the item cannot be skipped.
func (c *ImmutableCursor) Skip() (int, int, error) {
	start := c.pos
	rest, err := c.mode.UnmarshalFirst(c.data[start:], &listItem{})
	if err == nil {
		c.pos = len(c.data) - len(rest)
	} else {
		// The structural skip also accepts some items rejected by Decode.
		dec := c.mode.NewDecoder(bytes.NewReader(c.data[start:]))
		if err := dec.Skip(); err != nil {
			return 0, 0, err
		}
		c.pos += dec.NumBytesRead()
	}
	return start, c.pos - start, nil
}

// Decode reads an item and returns its offset and length. On error the
// position follows StreamDecoder.Decode, so decoding may have consumed the
// item even when it could not be stored in dest.
func (c *ImmutableCursor) Decode(dest any) (int, int, error) {
	start := c.pos
	data := c.data[start:]
	switch dest.(type) {
	case *int, *uint, *uint64, *RawMessage, *[]RawMessage, *[]uint64:
		rest, err := c.mode.UnmarshalFirst(data, dest)
		if err == nil {
			c.pos = len(c.data) - len(rest)
			return start, c.pos - start, nil
		}
		// The slice API drops the remainder on error. The stream API
		// supplies the original error and consumption. Use a fresh target
		// to preserve partial results from the first decode.
		v := reflect.ValueOf(dest)
		if !v.IsNil() {
			dest = reflect.New(v.Type().Elem()).Interface()
		}
	}
	// Unknown targets can implement UnmarshalCBOR at any level. Give those
	// callbacks the same private input buffer as the original stream.
	dec := c.mode.NewDecoder(bytes.NewReader(data))
	err := dec.Decode(dest)
	c.pos += dec.NumBytesRead()
	if err != nil {
		return 0, 0, err
	}
	return start, c.pos - start, nil
}

// DecodeRaw decodes an item and returns a view into the original input.
func (c *ImmutableCursor) DecodeRaw(dest any) (int, []byte, error) {
	start, n, err := c.Decode(dest)
	if err != nil {
		return 0, nil, err
	}
	return start, c.data[start : start+n : start+n], nil
}

// DecodeRawView validates the next item and returns a view without copying it.
func (c *ImmutableCursor) DecodeRawView() (int, []byte, error) {
	start := c.pos
	rest, err := c.mode.UnmarshalFirst(c.data[start:], &listItem{})
	if err != nil {
		// Match DecodeRaw's error and position for malformed input.
		var discarded RawMessage
		return c.DecodeRaw(&discarded)
	}
	c.pos = len(c.data) - len(rest)
	return start, c.data[start:c.pos:c.pos], nil
}
