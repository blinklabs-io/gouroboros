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

// Package cbortags checks where CBOR tags appear in an encoded item.
//
// The typed decoder drops tag 55799 in front of any value, skips an
// unregistered tag in front of a value of a plain Go type, and converts a
// tag 2 bignum into an integer. cardano-ledger decodes with cborg, which
// accepts a tag only where its decoder asks for one. A Rule describes, for
// one ledger structure, the positions where a tag may appear; everywhere
// else a tag is refused.
//
// Rules read the raw bytes and never decode values, so they are meant to
// run alongside the typed decoder, not to replace its shape checks. A rule
// that meets a value of a shape it does not describe checks that value for
// tags as a whole.
package cbortags

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

const (
	majorUint  = 0
	majorBytes = 2
	majorText  = 3
	majorArray = 4
	majorMap   = 5
	majorTag   = 6

	breakByte = 0xff
	nullByte  = 0xf6

	// TagSet marks a set in Conway CDDL (set, nonempty_set, oset).
	TagSet = 258
	// TagCbor marks embedded CBOR (datums and reference scripts).
	TagCbor = 24
	// TagRational marks a rational (unit_interval, nonnegative_interval).
	TagRational = 30

	tagPositiveBignum = 2
	tagNegativeBignum = 3
)

var errTruncated = errors.New("truncated CBOR")

// Rule checks the first item in data and returns its encoded length.
type Rule func(data []byte) (int, error)

type head struct {
	major      byte
	arg        uint64
	size       int
	indefinite bool
}

func readHead(data []byte) (head, error) {
	if len(data) == 0 {
		return head{}, errTruncated
	}
	h := head{major: data[0] >> 5, size: 1}
	info := data[0] & 0x1f
	switch {
	case info < 24:
		h.arg = uint64(info)
	case info == 24:
		if len(data) < 2 {
			return head{}, errTruncated
		}
		h.arg, h.size = uint64(data[1]), 2
	case info == 25:
		if len(data) < 3 {
			return head{}, errTruncated
		}
		h.arg, h.size = uint64(binary.BigEndian.Uint16(data[1:])), 3
	case info == 26:
		if len(data) < 5 {
			return head{}, errTruncated
		}
		h.arg, h.size = uint64(binary.BigEndian.Uint32(data[1:])), 5
	case info == 27:
		if len(data) < 9 {
			return head{}, errTruncated
		}
		h.arg, h.size = binary.BigEndian.Uint64(data[1:]), 9
	case info == 31:
		switch h.major {
		case majorBytes, majorText, majorArray, majorMap:
			h.indefinite = true
		default:
			return head{}, fmt.Errorf("invalid CBOR head 0x%02x", data[0])
		}
	default:
		return head{}, fmt.Errorf("invalid CBOR head 0x%02x", data[0])
	}
	return h, nil
}

func tagError(number uint64) error {
	return fmt.Errorf(
		"%w: CBOR tag %d is not allowed here",
		common.ErrDecodeNotAccepted,
		number,
	)
}

// walk returns the length of the first item in data, refusing any tag in
// it when rejectTags is set. It keeps an explicit stack, so its depth is not
// bounded by the Go stack.
func walk(data []byte, rejectTags bool) (int, error) {
	// Each frame counts the items still owed by a definite collection, or
	// is -1 for an indefinite one that ends at a break.
	stack := []int64{1}
	pos := 0
	for len(stack) > 0 {
		top := len(stack) - 1
		if stack[top] == 0 {
			stack = stack[:top]
			continue
		}
		if pos >= len(data) {
			return 0, errTruncated
		}
		if data[pos] == breakByte {
			if stack[top] != -1 {
				return 0, errors.New("unexpected CBOR break")
			}
			pos++
			stack = stack[:top]
			continue
		}
		if stack[top] > 0 {
			stack[top]--
		}
		h, err := readHead(data[pos:])
		if err != nil {
			return 0, err
		}
		pos += h.size
		remaining := uint64(len(data) - pos) //nolint:gosec // pos <= len(data)
		switch h.major {
		case majorBytes, majorText:
			if h.indefinite {
				stack = append(stack, -1)
				continue
			}
			if h.arg > remaining {
				return 0, errTruncated
			}
			pos += int(h.arg) //nolint:gosec // h.arg <= remaining
		case majorArray, majorMap:
			if h.indefinite {
				stack = append(stack, -1)
				continue
			}
			// Every item takes at least one byte.
			if h.arg > remaining {
				return 0, errTruncated
			}
			count := int64(h.arg) //nolint:gosec // h.arg <= remaining
			if h.major == majorMap {
				count *= 2
			}
			stack = append(stack, count)
		case majorTag:
			if rejectTags {
				return 0, tagError(h.arg)
			}
			stack = append(stack, 1)
		}
	}
	return pos, nil
}

// NoTags refuses a tag anywhere in the item.
func NoTags(data []byte) (int, error) {
	return walk(data, true)
}

// Any accepts the item whatever tags it holds. It is for positions whose
// own decoder governs tags, such as Plutus data and metadata.
func Any(data []byte) (int, error) {
	return walk(data, false)
}

// Untagged refuses a tag in front of the item and leaves its contents to
// the decoder that owns them.
func Untagged(data []byte) (int, error) {
	h, err := readHead(data)
	if err != nil {
		return 0, err
	}
	if h.major == majorTag {
		return 0, tagError(h.arg)
	}
	return Any(data)
}

// OptionalTag accepts tag number in front of an item checked by inner, or
// the item alone.
func OptionalTag(number uint64, inner Rule) Rule {
	return func(data []byte) (int, error) {
		h, err := readHead(data)
		if err != nil {
			return 0, err
		}
		if h.major != majorTag {
			return inner(data)
		}
		if h.arg != number {
			return 0, tagError(h.arg)
		}
		n, err := inner(data[h.size:])
		if err != nil {
			return 0, err
		}
		return h.size + n, nil
	}
}

// Set accepts an array of items checked by elem, optionally under tag 258.
func Set(elem Rule) Rule {
	return OptionalTag(TagSet, ArrayOf(elem))
}

// Integer accepts an integer: an unsigned or negative integer, or a byte
// string under tag 2 or 3, the bignums cardano-ledger's decodeInteger reads.
func Integer(data []byte) (int, error) {
	h, err := readHead(data)
	if err != nil {
		return 0, err
	}
	if h.major != majorTag || (h.arg != tagPositiveBignum &&
		h.arg != tagNegativeBignum) {
		return NoTags(data)
	}
	inner, err := readHead(data[h.size:])
	if err != nil {
		return 0, err
	}
	if inner.major != majorBytes {
		return 0, tagError(h.arg)
	}
	n, err := NoTags(data[h.size:])
	if err != nil {
		return 0, err
	}
	return h.size + n, nil
}

// Rational accepts a rational, optionally under tag 30. cardano-ledger reads
// its numerator and denominator with decodeInteger, so each may be a bignum.
var Rational = OptionalTag(TagRational, Tuple(Integer, Integer))

// container walks the items of an untagged array or map, calling item with
// each item's index and bytes. For a map, items alternate key and value.
func container(
	data []byte,
	major byte,
	item func(index int, data []byte) (int, error),
) (int, error) {
	h, err := readHead(data)
	if err != nil {
		return 0, err
	}
	if h.major != major {
		return NoTags(data)
	}
	count := h.arg
	if major == majorMap && !h.indefinite {
		if count > uint64(len(data)) {
			return 0, errTruncated
		}
		count *= 2
	}
	pos := h.size
	for i := 0; h.indefinite || uint64(i) < count; i++ {
		if pos >= len(data) {
			return 0, errTruncated
		}
		if h.indefinite && data[pos] == breakByte {
			return pos + 1, nil
		}
		n, err := item(i, data[pos:])
		if err != nil {
			return 0, err
		}
		pos += n
	}
	return pos, nil
}

// ArrayOf accepts an untagged array whose items are checked by elem.
func ArrayOf(elem Rule) Rule {
	return func(data []byte) (int, error) {
		return container(data, majorArray, func(_ int, d []byte) (int, error) {
			return elem(d)
		})
	}
}

// Tuple accepts an untagged array whose items are checked by position.
// Items past the given rules must hold no tags.
func Tuple(elems ...Rule) Rule {
	return func(data []byte) (int, error) {
		return container(data, majorArray, func(i int, d []byte) (int, error) {
			if i < len(elems) {
				return elems[i](d)
			}
			return NoTags(d)
		})
	}
}

// MapOf accepts an untagged map whose keys and values are checked by key and
// value.
func MapOf(key, value Rule) Rule {
	return func(data []byte) (int, error) {
		return container(data, majorMap, func(i int, d []byte) (int, error) {
			if i%2 == 0 {
				return key(d)
			}
			return value(d)
		})
	}
}

// Fields accepts an untagged map with unsigned integer keys. The value of a
// key listed in fields is checked by its rule; any other value must hold no
// tags.
func Fields(fields map[uint64]Rule) Rule {
	return func(data []byte) (int, error) {
		var rule Rule
		return container(data, majorMap, func(i int, d []byte) (int, error) {
			if i%2 == 0 {
				rule = NoTags
				h, err := readHead(d)
				if err != nil {
					return 0, err
				}
				if h.major == majorUint {
					if r, ok := fields[h.arg]; ok {
						rule = r
					}
				}
				n, err := NoTags(d)
				if err != nil {
					return 0, fmt.Errorf("map key: %w", err)
				}
				return n, nil
			}
			n, err := rule(d)
			if err != nil {
				return 0, fmt.Errorf("map value: %w", err)
			}
			return n, nil
		})
	}
}

// ByKind accepts an untagged array whose first item is an unsigned integer
// selecting the rule for the whole array. Other arrays, and kinds missing
// from kinds, must hold no tags.
func ByKind(kinds map[uint64]Rule) Rule {
	return func(data []byte) (int, error) {
		h, err := readHead(data)
		if err != nil {
			return 0, err
		}
		if h.major != majorArray || h.size >= len(data) {
			return NoTags(data)
		}
		first, err := readHead(data[h.size:])
		if err != nil {
			return 0, err
		}
		if first.major == majorUint {
			if rule, ok := kinds[first.arg]; ok {
				return rule(data)
			}
		}
		return NoTags(data)
	}
}

// ByCount accepts an array checked by the rule for its item count, which may
// be encoded with any length form, or by fallback for other items and counts.
func ByCount(rules map[int]Rule, fallback Rule) Rule {
	return func(data []byte) (int, error) {
		count := 0
		if _, err := container(data, majorArray, func(_ int, d []byte) (int, error) {
			count++
			return Any(d)
		}); err != nil {
			return 0, err
		}
		h, err := readHead(data)
		if err != nil {
			return 0, err
		}
		if rule, ok := rules[count]; ok && h.major == majorArray {
			return rule(data)
		}
		return fallback(data)
	}
}

// MapOrArray checks a map with mapRule and anything else with arrayRule.
func MapOrArray(mapRule, arrayRule Rule) Rule {
	return func(data []byte) (int, error) {
		if len(data) > 0 && data[0]>>5 == majorMap {
			return mapRule(data)
		}
		return arrayRule(data)
	}
}

// Nullable accepts CBOR null, or an item checked by inner.
func Nullable(inner Rule) Rule {
	return func(data []byte) (int, error) {
		if len(data) > 0 && data[0] == nullByte {
			return 1, nil
		}
		return inner(data)
	}
}

// Check runs rule over data, which must hold exactly one item.
func Check(rule Rule, data []byte) error {
	n, err := rule(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return fmt.Errorf(
			"unexpected trailing CBOR data: %d bytes",
			len(data)-n,
		)
	}
	return nil
}
