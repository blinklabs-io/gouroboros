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
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

const (
	// anyPathElement matches any array index or map key in an opaque path.
	anyPathElement = -1
	// mapKeyPathElement stands for a map key, which is never opaque.
	mapKeyPathElement = -2
	// maxPathElement caps an array index or map key stored in a path.
	maxPathElement = 1 << 30
)

// Paths of the items each decoder leaves to the type that retains them. A
// type that keeps its own wire bytes, or whose bytes are hashed, normalizes
// its input itself, so its parent hands it the original encoding.
var (
	bodyOpaquePaths = [][]int{
		// Outputs, collateral return, guards and sub-transactions.
		{1},
		{14},
		{16},
		{23},
		// Required top-level guard datums are Plutus data.
		{24, anyPathElement},
	}
	witnessSetOpaquePaths = [][]int{
		// Native scripts, Plutus data and redeemers.
		{1}, {4}, {5},
	}
	// Redeemer data is Plutus data.
	redeemersOpaquePaths = [][]int{{anyPathElement, 0}}
)

// errIndefiniteFound stops the scan pass at the first indefinite-length item.
var errIndefiniteFound = errors.New("indefinite-length item found")

// errIndefiniteByteString is returned for an indefinite-length byte string
// outside Plutus data and metadata. It is an encoding the ledger does not
// accept, which the decoder read in full, so a caller that classifies decode
// failures keeps it a rejection.
var errIndefiniteByteString = fmt.Errorf(
	"%w: indefinite-length byte string is not allowed: "+
		"expected a definite-length byte string",
	common.ErrDecodeNotAccepted,
)

// DefiniteLengthContainers returns raw with every indefinite-length array and
// map rewritten to its definite-length encoding, for decoding a standalone
// value, such as a certificate or a governance action id, under Dijkstra
// rules. The reference ledger reads these containers in either form from
// protocol version 12, while the shared decoders of the earlier eras accept
// only the definite form. Byte and text strings are passed through as
// written; whether an indefinite string is accepted is up to the decoder that
// reads the result, and the reference ledger accepts an indefinite byte
// string only in Plutus data and metadata. raw is returned as is when it
// holds no indefinite container.
//
// The result is for decoding only. A value whose hash covers its encoding
// must keep the original bytes; the Dijkstra block, header, transaction and
// witness decoders do this themselves.
func DefiniteLengthContainers(raw []byte) ([]byte, error) {
	return definiteLengthForm(raw)
}

// definiteLengthForm returns raw with every indefinite-length array and map
// rewritten to its definite-length encoding. The reference ledger reads
// these containers in either form from protocol version 12, while this
// package's shared decoders accept only the definite form, so a Dijkstra
// decoder normalizes its input once and decodes the result. Byte and text
// strings are passed through as written. raw is returned as is when it holds
// no indefinite-length container.
//
// The result is for decoding only: a value that is hashed or re-encoded from
// its wire bytes must keep the original encoding.
//
// Items at the given paths are copied verbatim. A path lists the array
// indexes and map keys (unsigned integers only) leading to an item, with
// anyPathElement matching any one element. Items whose own encoding is hashed
// or retained, such as Plutus data and native scripts, are listed as opaque.
//
// Input that is malformed before its first indefinite-length container is
// returned unchanged so the caller's decoder reports it.
func definiteLengthForm(raw []byte, opaque ...[]int) ([]byte, error) {
	if !hasIndefiniteContainer(raw) {
		return raw, nil
	}
	scan := &definiteWalker{opaque: opaque}
	if _, err := scan.walk(raw, 0, nil, 0); !errors.Is(
		err,
		errIndefiniteFound,
	) {
		return raw, nil
	}
	rewrite := &definiteWalker{opaque: opaque}
	out := make([]byte, 0, len(raw))
	end, err := rewrite.walk(raw, 0, &out, 0)
	if err != nil {
		return nil, fmt.Errorf("definiteLengthForm: walk: %w", err)
	}
	if end != len(raw) {
		return nil, errors.New("trailing data after CBOR item")
	}
	return rewrite.applyHeads(out), nil
}

// wireDefiniteForm is definiteLengthForm for the input of a Dijkstra decoder.
// The reference ledger's decodeBytes accepts only definite-length byte
// strings, including from protocol version 12, so it first refuses an
// indefinite-length byte string outside the opaque paths. Plutus data and
// metadata are read by decoders that accept one, and the decoder that retains
// an opaque item applies its own rule to it.
func wireDefiniteForm(raw []byte, opaque ...[]int) ([]byte, error) {
	if err := rejectIndefiniteByteStrings(raw, opaque); err != nil {
		return nil, err
	}
	return definiteLengthForm(raw, opaque...)
}

// rejectIndefiniteByteStrings returns errIndefiniteByteString when raw holds
// an indefinite-length byte string outside the opaque paths. Input that is
// malformed before such a byte string is accepted so the caller's decoder
// reports it.
func rejectIndefiniteByteStrings(raw []byte, opaque [][]int) error {
	if !hasIndefiniteByteString(raw) {
		return nil
	}
	scan := &definiteWalker{opaque: opaque, rejectBytes: true}
	if _, err := scan.walk(raw, 0, nil, 0); errors.Is(
		err,
		errIndefiniteByteString,
	) {
		return err
	}
	return nil
}

type definiteWalker struct {
	opaque [][]int
	// rejectBytes makes the walk fail on an indefinite-length byte string and
	// pass over indefinite containers.
	rejectBytes bool
	path        []int
	// heads holds the multi-byte definite heads still to be written in place
	// of the placeholder bytes, in the order their containers ended.
	heads []pendingHead
}

// pendingHead is a definite head longer than the one placeholder byte at pos.
type pendingHead struct {
	pos  int
	head []byte
}

// walk reads the item at raw[off:] and, when out is not nil, appends its
// definite-length form. Without out it only looks for an indefinite-length
// item. It returns the offset just past the item.
func (n *definiteWalker) walk(
	raw []byte,
	off int,
	out *[]byte,
	depth int,
) (int, error) {
	if depth > cbor.MaxNestedLevels {
		return 0, errors.New("CBOR nesting exceeds the decoder limit")
	}
	major, info, arg, headLen, err := readCBORHead(raw, off)
	if err != nil {
		return 0, err
	}
	indefinite := info == 31
	switch major {
	case 0, 1, 7:
		if indefinite {
			return 0, errors.New("unexpected indefinite or break head")
		}
		return n.copyRange(raw, off, off+headLen, out)
	case 6:
		if indefinite {
			return 0, errors.New("invalid indefinite tag head")
		}
		if out != nil {
			*out = append(*out, raw[off:off+headLen]...)
		}
		return n.walk(raw, off+headLen, out, depth+1)
	case 2, 3:
		if indefinite && major == 2 && n.rejectBytes {
			return 0, errIndefiniteByteString
		}
		return n.walkString(raw, off, arg, headLen, indefinite, out)
	default:
		return n.walkContainer(
			raw,
			off,
			major,
			arg,
			headLen,
			indefinite,
			out,
			depth,
		)
	}
}

func (n *definiteWalker) copyRange(
	raw []byte,
	start, end int,
	out *[]byte,
) (int, error) {
	if out != nil {
		*out = append(*out, raw[start:end]...)
	}
	return end, nil
}

func (n *definiteWalker) walkString(
	raw []byte,
	off int,
	arg uint64,
	headLen int,
	indefinite bool,
	out *[]byte,
) (int, error) {
	if !indefinite {
		end, err := stringEnd(raw, off+headLen, arg)
		if err != nil {
			return 0, fmt.Errorf(
				"definiteWalker.walkString: string end: %w",
				err,
			)
		}
		return n.copyRange(raw, off, end, out)
	}
	// An indefinite string stays as written; the destination decoder decides
	// whether to accept it.
	end, err := skipCBORItem(raw, off)
	if err != nil {
		return 0, fmt.Errorf(
			"definiteWalker.walkString: skip cbor item: %w",
			err,
		)
	}
	return n.copyRange(raw, off, end, out)
}

func (n *definiteWalker) walkContainer(
	raw []byte,
	off int,
	major byte,
	arg uint64,
	headLen int,
	indefinite bool,
	out *[]byte,
	depth int,
) (int, error) {
	pos := off + headLen
	headPos := -1
	if out != nil {
		if indefinite {
			headPos = len(*out)
			*out = append(*out, 0)
		} else {
			*out = append(*out, raw[off:pos]...)
		}
	} else if indefinite && !n.rejectBytes {
		return 0, errIndefiniteFound
	}
	count := uint64(0)
	for {
		if indefinite {
			if pos >= len(raw) {
				return 0, errors.New("unterminated indefinite container")
			}
			if raw[pos] == 0xff {
				pos++
				break
			}
		} else if count == arg {
			break
		}
		var err error
		if major == 5 {
			pos, err = n.walkPair(raw, pos, out, depth)
		} else {
			pos, err = n.walkElement(raw, pos, int(min(count, maxPathElement)), out, depth)
		}
		if err != nil {
			return 0, err
		}
		count++
	}
	if out != nil && headPos >= 0 {
		n.patchHead(*out, headPos, major, count)
	}
	return pos, nil
}

// walkElement reads an item at the path element and copies it as is when the
// resulting path is opaque.
func (n *definiteWalker) walkElement(
	raw []byte,
	pos int,
	element int,
	out *[]byte,
	depth int,
) (int, error) {
	n.path = append(n.path, element)
	defer func() { n.path = n.path[:len(n.path)-1] }()
	if n.isOpaque() {
		end, err := skipCBORItem(raw, pos)
		if err != nil {
			return 0, err
		}
		return n.copyRange(raw, pos, end, out)
	}
	return n.walk(raw, pos, out, depth+1)
}

// walkPair reads one map entry. Only the value can be opaque.
func (n *definiteWalker) walkPair(
	raw []byte,
	pos int,
	out *[]byte,
	depth int,
) (int, error) {
	keyMajor, _, keyArg, _, err := readCBORHead(raw, pos)
	if err != nil {
		return 0, err
	}
	element := anyPathElement
	if keyMajor == 0 {
		element = int(min(keyArg, maxPathElement))
	}
	valuePos, err := n.walkElement(raw, pos, mapKeyPathElement, out, depth)
	if err != nil {
		return 0, err
	}
	return n.walkElement(raw, valuePos, element, out, depth)
}

func (n *definiteWalker) isOpaque() bool {
	for _, pattern := range n.opaque {
		if n.matches(pattern) {
			return true
		}
	}
	return false
}

func (n *definiteWalker) matches(pattern []int) bool {
	if len(pattern) != len(n.path) {
		return false
	}
	for i, element := range pattern {
		if n.path[i] == mapKeyPathElement ||
			(element != anyPathElement && element != n.path[i]) {
			return false
		}
	}
	return true
}

// readCBORHead decodes the item head at raw[off:]. For an indefinite-length
// head, info is 31 and arg is zero.
func readCBORHead(
	raw []byte,
	off int,
) (major, info byte, arg uint64, headLen int, err error) {
	if off >= len(raw) {
		return 0, 0, 0, 0, errors.New("truncated CBOR item")
	}
	major = raw[off] >> 5
	info = raw[off] & 0x1f
	headLen = 1
	switch {
	case info < 24:
		arg = uint64(info)
	case info <= 27:
		size := 1 << (info - 24)
		if off+1+size > len(raw) {
			return 0, 0, 0, 0, errors.New("truncated CBOR head")
		}
		for _, b := range raw[off+1 : off+1+size] {
			arg = arg<<8 | uint64(b)
		}
		headLen += size
	case info == 31:
	default:
		return 0, 0, 0, 0, fmt.Errorf(
			"invalid CBOR additional information %d",
			info,
		)
	}
	return major, info, arg, headLen, nil
}

func stringEnd(raw []byte, start int, length uint64) (int, error) {
	if length > uint64(len(raw)-start) { //nolint:gosec // start <= len(raw)
		return 0, errors.New("CBOR string exceeds data")
	}
	return start + int(length), nil // #nosec G115 -- bounded above
}

func appendCBORHead(dst []byte, major byte, arg uint64) []byte {
	m := major << 5
	switch {
	case arg < 24:
		return append(dst, m|byte(arg)) //nolint:gosec // below 24
	case arg <= math.MaxUint8:
		return append(dst, m|24, byte(arg)) //nolint:gosec // fits a byte
	case arg <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(
			append(dst, m|25),
			uint16(arg), //nolint:gosec // fits 16 bits
		)
	case arg <= math.MaxUint32:
		return binary.BigEndian.AppendUint32(
			append(dst, m|26),
			uint32(arg), //nolint:gosec // fits 32 bits
		)
	default:
		return binary.BigEndian.AppendUint64(append(dst, m|27), arg)
	}
}

// patchHead replaces the placeholder byte at headPos with the definite head
// for count items (pairs for a map). A head longer than one byte is recorded
// for applyHeads, because shifting the items already written would copy every
// descendant again for each enclosing container.
func (n *definiteWalker) patchHead(
	dst []byte,
	headPos int,
	major byte,
	count uint64,
) {
	head := appendCBORHead(nil, major, count)
	dst[headPos] = head[0]
	if len(head) > 1 {
		n.heads = append(n.heads, pendingHead{pos: headPos, head: head})
	}
}

// applyHeads writes the recorded multi-byte heads into out, copying each
// byte once.
func (n *definiteWalker) applyHeads(out []byte) []byte {
	if len(n.heads) == 0 {
		return out
	}
	slices.SortFunc(n.heads, func(a, b pendingHead) int {
		return cmp.Compare(a.pos, b.pos)
	})
	extra := 0
	for _, h := range n.heads {
		extra += len(h.head) - 1
	}
	ret := make([]byte, 0, len(out)+extra)
	prev := 0
	for _, h := range n.heads {
		ret = append(ret, out[prev:h.pos]...)
		ret = append(ret, h.head...)
		prev = h.pos + 1
	}
	return append(ret, out[prev:]...)
}

// skipCBORItem returns the offset just past the item at raw[off:] without
// interpreting it.
func skipCBORItem(raw []byte, off int) (int, error) {
	// Each frame holds the items still owed by an open container, or -1 for
	// an indefinite one that ends at its break.
	var frames []int
	pos := off
	for {
		if pos >= len(raw) {
			return 0, errors.New("truncated CBOR item")
		}
		completed := true
		if raw[pos] == 0xff {
			if len(frames) == 0 || frames[len(frames)-1] != -1 {
				return 0, errors.New("unexpected CBOR break")
			}
			frames = frames[:len(frames)-1]
			pos++
		} else {
			major, info, arg, headLen, err := readCBORHead(raw, pos)
			if err != nil {
				return 0, fmt.Errorf("skipCBORItem: read cbor head: %w", err)
			}
			pos += headLen
			switch {
			case major == 6:
				frames = append(frames, 1)
				completed = false
			case major <= 1 || major == 7:
			case info == 31:
				frames = append(frames, -1)
				completed = false
			case major == 2 || major == 3:
				end, err := stringEnd(raw, pos, arg)
				if err != nil {
					return 0, fmt.Errorf("skipCBORItem: string end: %w", err)
				}
				pos = end
			default:
				items := arg
				remaining := uint64(len(raw) - pos) //nolint:gosec // pos <= len(raw)
				// Bound a map's pair count before doubling it, which could
				// wrap to zero.
				if major == 5 {
					if items > remaining/2 {
						return 0, errors.New("CBOR container exceeds data")
					}
					items *= 2
				}
				if items > remaining {
					return 0, errors.New("CBOR container exceeds data")
				}
				if items > 0 {
					frames = append(frames, int(items)) // #nosec G115 -- bounded above
					completed = false
				}
			}
		}
		for completed {
			if len(frames) == 0 {
				return pos, nil
			}
			top := len(frames) - 1
			if frames[top] == -1 {
				break
			}
			frames[top]--
			if frames[top] > 0 {
				break
			}
			frames = frames[:top]
		}
	}
}

// hasIndefiniteContainer reports whether raw holds an indefinite-length array
// or map anywhere, ignoring the opaque paths. Every item of a CBOR value
// follows its parent head in order, so one pass over the heads, skipping
// string contents, finds one without tracking nesting. It returns false for
// input it cannot read to the end, which the decoder then reports.
func hasIndefiniteContainer(raw []byte) bool {
	return hasIndefiniteHead(raw, 1<<4|1<<5)
}

// hasIndefiniteByteString reports whether raw holds an indefinite-length
// byte string anywhere, ignoring the opaque paths, under the same terms as
// hasIndefiniteContainer.
func hasIndefiniteByteString(raw []byte) bool {
	return hasIndefiniteHead(raw, 1<<2)
}

// hasIndefiniteHead reports whether raw holds an indefinite-length item
// whose major type has its bit set in majors.
func hasIndefiniteHead(raw []byte, majors uint8) bool {
	for pos := 0; pos < len(raw); {
		head := raw[pos]
		pos++
		major, info := head>>5, head&0x1f
		var arg uint64
		switch {
		case head == 0xff:
			continue
		case info < 24:
			arg = uint64(info)
		case info < 28:
			size := 1 << (info - 24)
			if size > len(raw)-pos {
				return false
			}
			for _, b := range raw[pos : pos+size] {
				arg = arg<<8 | uint64(b)
			}
			pos += size
		case info == 31:
			if majors&(1<<major) != 0 {
				return true
			}
			continue
		default:
			return false
		}
		if major == 2 || major == 3 {
			if arg > uint64(len(raw)-pos) { //nolint:gosec // pos <= len(raw)
				return false
			}
			pos += int(arg) // #nosec G115 -- bounded above
		}
	}
	return false
}
