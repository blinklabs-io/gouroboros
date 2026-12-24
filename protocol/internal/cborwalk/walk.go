// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cborwalk

import (
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
)

type Head struct {
	Major       byte
	Additional  byte
	Argument    uint64
	Indefinite  bool
	IsBreak     bool
	EncodedSize int
}

func ReadHead(data []byte, offset int) (Head, bool, error) {
	if offset >= len(data) {
		return Head{}, false, nil
	}
	first := data[offset]
	head := Head{Major: first >> 5, Additional: first & 0x1f}
	switch {
	case head.Additional < 24:
		head.Argument, head.EncodedSize = uint64(head.Additional), 1
	case head.Additional == 24:
		if len(data)-offset < 2 {
			return Head{}, false, nil
		}
		head.Argument, head.EncodedSize = uint64(data[offset+1]), 2
	case head.Additional == 25:
		if len(data)-offset < 3 {
			return Head{}, false, nil
		}
		head.Argument = uint64(data[offset+1])<<8 | uint64(data[offset+2])
		head.EncodedSize = 3
	case head.Additional == 26:
		if len(data)-offset < 5 {
			return Head{}, false, nil
		}
		head.Argument = uint64(
			data[offset+1],
		)<<24 | uint64(
			data[offset+2],
		)<<16 | uint64(
			data[offset+3],
		)<<8 | uint64(
			data[offset+4],
		)
		head.EncodedSize = 5
	case head.Additional == 27:
		if len(data)-offset < 9 {
			return Head{}, false, nil
		}
		for i := 1; i <= 8; i++ {
			head.Argument = head.Argument<<8 | uint64(data[offset+i])
		}
		head.EncodedSize = 9
	case head.Additional == 31:
		if head.Major == 7 {
			head.IsBreak, head.EncodedSize = true, 1
			return head, true, nil
		}
		if head.Major < 2 || head.Major > 5 {
			return Head{}, false, errors.New("invalid indefinite CBOR item")
		}
		head.Indefinite, head.EncodedSize = true, 1
	case head.Additional >= 28:
		return Head{}, false, errors.New("invalid CBOR additional information")
	}
	return head, true, nil
}

type frame struct {
	remaining   uint64
	indefinite  bool
	stringMajor byte
}

// ItemLength validates one complete CBOR item without recursion and returns
// its encoded length. The explicit stack keeps peer-controlled nesting off the
// Go call stack.
func ItemLength(data []byte) (int, error) {
	return ItemLengthWithin(data, cbor.MaxUntrustedNestedLevels)
}

// ItemLengthWithin validates one complete CBOR item without recursion and
// rejects structures deeper than maxDepth. A scalar has depth zero; each
// enclosing array, map, tag, or indefinite string adds one level.
func ItemLengthWithin(data []byte, maxDepth int) (int, error) {
	if maxDepth < 0 {
		return 0, errors.New("invalid CBOR nesting limit")
	}
	frames := []frame{{remaining: 1}}
	pos := 0
	for len(frames) > 0 {
		top := &frames[len(frames)-1]
		if !top.indefinite && top.remaining == 0 {
			frames = frames[:len(frames)-1]
			continue
		}
		if pos >= len(data) {
			return 0, errors.New("truncated CBOR item")
		}
		if top.indefinite && data[pos] == 0xff {
			pos++
			frames = frames[:len(frames)-1]
			continue
		}
		head, ok, err := ReadHead(data, pos)
		if err != nil {
			return 0, err
		}
		if !ok {
			return 0, errors.New("truncated CBOR item header")
		}
		if head.IsBreak {
			return 0, errors.New("unexpected CBOR break")
		}
		if top.stringMajor != 0 &&
			(head.Major != top.stringMajor || head.Indefinite) {
			return 0, errors.New("invalid CBOR indefinite string chunk")
		}
		if !top.indefinite {
			top.remaining--
		}
		pos += head.EncodedSize
		push := func(f frame) error {
			if len(frames) > maxDepth {
				return fmt.Errorf(
					"CBOR nesting exceeds maximum depth %d",
					maxDepth,
				)
			}
			frames = append(frames, f)
			return nil
		}
		switch head.Major {
		case 0, 1, 7:
		case 2, 3:
			if head.Indefinite {
				if err := push(frame{indefinite: true, stringMajor: head.Major}); err != nil {
					return 0, err
				}
			} else if head.Argument > uint64(len(data)-pos) { // #nosec G115 -- pos is within data
				return 0, errors.New("truncated CBOR string")
			} else {
				pos += int(head.Argument) // #nosec G115 -- bounded by remaining input
			}
		case 4:
			if err := push(frame{remaining: head.Argument, indefinite: head.Indefinite}); err != nil {
				return 0, err
			}
		case 5:
			if !head.Indefinite && head.Argument > ^uint64(0)/2 {
				return 0, errors.New("CBOR map length overflows")
			}
			if err := push(frame{remaining: head.Argument * 2, indefinite: head.Indefinite}); err != nil {
				return 0, err
			}
		case 6:
			if head.Indefinite {
				return 0, errors.New("invalid CBOR tag")
			}
			if err := push(frame{remaining: 1}); err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("invalid CBOR major type %d", head.Major)
		}
	}
	return pos, nil
}

// skipTags returns the offset after any run of tag heads at the start of data,
// without reading the tagged content. The CBOR decoder skips such tags before
// an array, so a caller gating a decode must see the same item.
func skipTags(data []byte, selfDescribeOnly bool) (int, error) {
	offset := 0
	for {
		head, ok, err := ReadHead(data, offset)
		if err != nil {
			return 0, err
		}
		if !ok || head.Major != 6 {
			return offset, nil
		}
		if selfDescribeOnly && head.Argument != cbor.CborTagSelfDescribe {
			return offset, nil
		}
		offset += head.EncodedSize
	}
}

// ArrayElement returns data starting at the index'th element of the array at
// the start of data, skipping the earlier elements without decoding them. Tags
// before the array head are skipped.
func ArrayElement(data []byte, index uint64) ([]byte, error) {
	start, err := skipTags(data, false)
	if err != nil {
		return nil, err
	}
	data = data[start:]
	head, ok, err := ReadHead(data, 0)
	if err != nil {
		return nil, err
	}
	if !ok || head.Major != 4 {
		return nil, errors.New("CBOR item is not an array")
	}
	if !head.Indefinite && head.Argument <= index {
		return nil, errors.New("CBOR array element is missing")
	}
	offset := head.EncodedSize
	for range index {
		length, err := ItemLength(data[offset:])
		if err != nil {
			return nil, err
		}
		offset += length
	}
	if offset >= len(data) || data[offset] == 0xff {
		return nil, errors.New("CBOR array element is missing")
	}
	return data[offset:], nil
}

// RequireTaggedByteString reports an error unless data starts with a tag
// whose content is a byte string, definite or indefinite. Leading self-describe
// tags are skipped, as the CBOR decoder skips them before a wrapper tag. It
// reads only the item heads, so a caller can reject other content before any
// decoder materializes it.
func RequireTaggedByteString(data []byte) error {
	start, err := skipTags(data, true)
	if err != nil {
		return err
	}
	data = data[start:]
	tag, ok, err := ReadHead(data, 0)
	if err != nil {
		return err
	}
	if !ok || tag.Major != 6 {
		return errors.New("CBOR item is not a tag")
	}
	content, ok, err := ReadHead(data, tag.EncodedSize)
	if err != nil {
		return err
	}
	if !ok || content.Major != 2 {
		return errors.New("CBOR tag content must be a byte string")
	}
	return nil
}
