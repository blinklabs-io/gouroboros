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
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"

	_cbor "github.com/fxamacker/cbor/v2"
)

const (
	// Useful tag numbers
	CborTagCbor     = 24
	CborTagRational = 30
	CborTagSet      = 258
	CborTagMap      = 259

	// CborTagSelfDescribe is the self-describe wrapper, which carries no
	// meaning of its own
	CborTagSelfDescribe = 55799

	// Tag ranges for "alternatives"
	// https://www.ietf.org/archive/id/draft-bormann-cbor-notable-tags-07.html#name-enumerated-alternative-data
	CborTagAlternative1Min = 121
	CborTagAlternative1Max = 127
	CborTagAlternative2Min = 1280
	CborTagAlternative2Max = 1400
	CborTagAlternative3    = 101
)

var customTagSet _cbor.TagSet

func init() {
	// Build custom tagset
	customTagSet = _cbor.NewTagSet()
	tagOpts := _cbor.TagOptions{
		EncTag: _cbor.EncTagRequired,
		DecTag: _cbor.DecTagRequired,
	}
	// Wrapped CBOR
	if err := customTagSet.Add(
		tagOpts,
		reflect.TypeFor[WrappedCbor](),
		CborTagCbor,
	); err != nil {
		panic(err)
	}
	// Rational numbers
	if err := customTagSet.Add(
		tagOpts,
		reflect.TypeFor[Rat](),
		CborTagRational,
	); err != nil {
		panic(err)
	}
	// Sets
	if err := customTagSet.Add(
		tagOpts,
		reflect.TypeFor[Set](),
		CborTagSet,
	); err != nil {
		panic(err)
	}
	// Maps
	if err := customTagSet.Add(
		tagOpts,
		reflect.TypeFor[Map](),
		CborTagMap,
	); err != nil {
		panic(err)
	}
}

// WrappedCbor corresponds to CBOR tag 24 and is used to encode nested CBOR data
type WrappedCbor []byte

func (w WrappedCbor) Bytes() []byte {
	return w[:]
}

// Rat corresponds to CBOR tag 30 and is used to represent a rational number
type Rat struct {
	*big.Rat
}

func (r *Rat) UnmarshalCBOR(cborData []byte) error {
	// Exactly one tag 30 comes before the list. Every ledger rational is a
	// bounded ratio, which requires the tag at every protocol version; an
	// untagged list, another tag number or a second tag is refused.
	content := cborData
	if len(content) == 0 || content[0]&CborTypeMask != CborTypeTag {
		return errors.New("invalid cbor.Rat: missing tag 30")
	}
	if number, found := tagNumber(content); !found ||
		number != CborTagRational {
		return errors.New("invalid cbor.Rat: tag other than 30")
	}
	content = content[1:]
	if info := cborData[0] & 0x1f; info >= 24 {
		content = content[1<<(info-24):]
	}
	if len(content) > 0 && content[0]&CborTypeMask == CborTypeTag {
		return errors.New("invalid cbor.Rat: more than one tag")
	}
	// Check the item count before decoding so an oversized array is rejected
	// without building it. An indefinite-length array declares no count, so
	// ListLength walks its items without retaining them.
	count, _, indefinite := ArrayInfo(content)
	if indefinite {
		var err error
		if count, err = ListLength(content); err != nil {
			return fmt.Errorf("Rat.UnmarshalCBOR: list length: %w", err)
		}
	}
	if count >= 0 && count != 2 {
		return fmt.Errorf(
			"invalid cbor.Rat: expected exactly 2 elements [numerator, denominator], got %d elements",
			count,
		)
	}
	// The items stay raw and are decoded straight into big.Int, which takes
	// an integer or a bignum and rejects anything else from its header.
	// Decoding them as any would build an item that is an array before its
	// type is checked.
	var tmpRat [2]RawMessage
	if _, err := Decode(content, &tmpRat); err != nil {
		return fmt.Errorf("Rat.UnmarshalCBOR: decode CBOR array: %w", err)
	}
	tmpNum, err := decodeRatInt(tmpRat[0], "numerator")
	if err != nil {
		return fmt.Errorf("Rat.UnmarshalCBOR: decode rat int: %w", err)
	}
	tmpDenom, err := decodeRatInt(tmpRat[1], "denominator")
	if err != nil {
		return fmt.Errorf("Rat.UnmarshalCBOR: decode rat int: %w", err)
	}
	// Check for zero denominator
	if tmpDenom.Sign() == 0 {
		return errors.New("invalid cbor.Rat: denominator cannot be zero")
	}
	reducedNum, reducedDenom, err := reduceRatComponents(tmpNum, tmpDenom)
	if err != nil {
		return err
	}
	// The components are coprime, so SetFrac has no reduction left to do.
	r.Rat = new(big.Rat)
	r.SetFrac(reducedNum, reducedDenom)
	return nil
}

// maxRatReducedBits is the widest numerator or denominator a rational may
// have once reduced. It leaves wide room over the exact ratio of any float64,
// whose denominator needs at most 1074 bits, and over the 64-bit quantities
// Cardano rationals are built from.
const maxRatReducedBits = 4096

// maxRatEuclidSteps bounds the Euclidean algorithm run on untrusted
// components. Euclid on (g*p, g*q) takes the steps it takes on (p, q), and k
// steps imply min(p, q) >= F(k+1), so a reduced form of at most
// maxRatReducedBits bits needs fewer than 5903 of them.
const maxRatEuclidSteps = 5904

// reduceRatComponents returns n/d in lowest terms. The components are
// untrusted and unbounded, and big.Rat.SetFrac reduces them with a cost that
// grows faster than their size. Here the Euclidean algorithm is step limited
// and every division has a quotient of at most maxRatReducedBits bits, so the
// cost stays linear in the operand length. A rational whose reduced form is
// wider than maxRatReducedBits is rejected.
func reduceRatComponents(n, d *big.Int) (*big.Int, *big.Int, error) {
	errTooWide := fmt.Errorf(
		"invalid cbor.Rat: reduced numerator or denominator exceeds %d bits",
		maxRatReducedBits,
	)
	if n.Sign() == 0 {
		return new(big.Int), big.NewInt(1), nil
	}
	a := new(big.Int).Abs(n)
	b := new(big.Int).Abs(d)
	rem := new(big.Int)
	for steps := 0; b.Sign() != 0; steps++ {
		// A quotient of maxRatReducedBits bits or more puts a reduced
		// component past the limit, and a wide quotient makes the division
		// superlinear.
		if steps == maxRatEuclidSteps ||
			a.BitLen() > b.BitLen()+maxRatReducedBits {
			return nil, nil, errTooWide
		}
		rem.Rem(a, b)
		a, b, rem = b, rem, a
	}
	// a is now the greatest common divisor.
	num := new(big.Int).Quo(n, a)
	den := new(big.Int).Quo(d, a)
	if num.BitLen() > maxRatReducedBits || den.BitLen() > maxRatReducedBits {
		return nil, nil, errTooWide
	}
	return num, den, nil
}

// decodeRatInt decodes one item of a rational, which must be an integer or
// a bignum (tag 2 or 3). big.Int alone is too lenient: it decodes null and
// undefined as zero and strips an unregistered tag, so the header is checked
// first. A self-describe tag never reaches here, because the decode mode
// strips it from each item.
func decodeRatInt(item RawMessage, what string) (*big.Int, error) {
	if len(item) == 0 {
		return nil, fmt.Errorf("missing %s for cbor.Rat", what)
	}
	// Major types 0 and 1 are the unsigned and negative integers.
	ok := item[0]>>5 <= 1
	if item[0]&CborTypeMask == CborTypeTag {
		// A tag header need not be minimal, so read the number at any width.
		number, found := tagNumber(item)
		ok = found && (number == 2 || number == 3)
	}
	if !ok {
		return nil, fmt.Errorf(
			"unsupported %s type for cbor.Rat: CBOR initial byte 0x%02x",
			what,
			item[0],
		)
	}
	ret := new(big.Int)
	if _, err := Decode(item, ret); err != nil {
		return nil, fmt.Errorf("unsupported %s for cbor.Rat: %w", what, err)
	}
	return ret, nil
}

// tagNumber returns the number of the tag header at the start of data.
func tagNumber(data []byte) (uint64, bool) {
	info := data[0] & 0x1f
	if info < 24 {
		return uint64(info), true
	}
	if info > 27 {
		return 0, false
	}
	width := 1 << (info - 24)
	if len(data) < 1+width {
		return 0, false
	}
	var number uint64
	for _, b := range data[1 : 1+width] {
		number = number<<8 | uint64(b)
	}
	return number, true
}

func (r *Rat) MarshalCBOR() ([]byte, error) {
	if r == nil || r.Rat == nil {
		return nil, errors.New("invalid cbor.Rat: nil big.Rat")
	}
	tmpContent := make([]any, 2)
	// Numerator
	if r.Num().IsUint64() {
		tmpContent[0] = r.Num().Uint64()
	} else if r.Num().IsInt64() {
		tmpContent[0] = r.Num().Int64()
	} else {
		return nil, errors.New("numerator cannot be represented at int64/uint64")
	}
	// Denominator
	if r.Denom().IsUint64() {
		tmpContent[1] = r.Denom().Uint64()
	} else if r.Denom().IsInt64() {
		tmpContent[1] = r.Denom().Int64()
	} else {
		return nil, errors.New("numerator cannot be represented at int64/uint64")
	}
	tmpData := _cbor.Tag{
		Number:  CborTagRational,
		Content: tmpContent,
	}
	return Encode(&tmpData)
}

func (r *Rat) UnmarshalJSON(data []byte) error {
	// Try as ratio
	var tmpData struct {
		Numerator   int64 `json:"numerator"`
		Denominator int64 `json:"denominator"`
	}
	if err := json.Unmarshal(data, &tmpData); err == nil {
		if tmpData.Denominator == 0 {
			return errors.New("invalid cbor.Rat: denominator cannot be zero")
		}
		r.Rat = big.NewRat(tmpData.Numerator, tmpData.Denominator)
		return nil
	}
	// Try as decimal value
	r.Rat = new(big.Rat)
	if _, ok := r.SetString(string(data)); !ok {
		return fmt.Errorf("math/big: cannot unmarshal %q into a *big.Rat", data)
	}
	return nil
}

func (r *Rat) ToBigRat() *big.Rat {
	return r.Rat
}

// Set corresponds to CBOR tag 258 and is used to represent a mathematical finite set
type Set []any

// Map corresponds to CBOR tag 259 and is used to represent a map with key/value operations
type Map map[any]any

// SetType is a generic type for wrapping other types in an optional CBOR set tag
type SetType[T any] struct {
	DecodeStoreCbor
	items  []T
	useTag bool
}

func NewSetType[T any](items []T, useTag bool) SetType[T] {
	return SetType[T]{
		items:  items,
		useTag: useTag,
	}
}

func (t *SetType[T]) UnmarshalCBOR(data []byte) error {
	// Store original CBOR for later retrieval
	t.SetCbor(data)

	// Check if the set is wrapped in a CBOR tag
	// This is mostly needed so we can remember whether it was Set-wrapped for CBOR encoding
	var tmpTag RawTag
	t.useTag = false
	if len(data) == 0 || data[0]&CborTypeMask != CborTypeArray {
		if _, err := Decode(data, &tmpTag); err == nil {
			if tmpTag.Number != CborTagSet {
				return errors.New("unexpected tag type")
			}
			data = []byte(tmpTag.Content)
			t.useTag = true
		}
	}
	var tmpData []T
	if _, err := Decode(data, &tmpData); err != nil {
		return fmt.Errorf("SetType.UnmarshalCBOR: decode CBOR array: %w", err)
	}
	t.items = tmpData
	return nil
}

func (t *SetType[T]) MarshalCBOR() ([]byte, error) {
	// Prefer the original stored CBOR (set on decode via SetCbor) so that
	// re-marshaling round-trips exactly, rather than potentially producing
	// different bytes if an item's own re-encoding is non-canonical
	// relative to how it was originally encoded on the wire.
	if cborData := t.Cbor(); cborData != nil {
		return cborData, nil
	}
	tmpItems := make([]any, len(t.items))
	for i, item := range t.items {
		tmpItems[i] = item
	}
	if len(tmpItems) > 23 {
		encodedItems, err := Encode(IndefLengthList(tmpItems))
		if err != nil {
			return nil, fmt.Errorf(
				"SetType.MarshalCBOR: encode IndefLengthList: %w",
				err,
			)
		}
		if !t.useTag {
			return encodedItems, nil
		}
		return Encode(RawTag{
			Number:  CborTagSet,
			Content: encodedItems,
		})
	}
	var tmpData any = tmpItems
	if t.useTag {
		tmpData = Set(tmpItems)
	}
	return Encode(tmpData)
}

func (t *SetType[T]) Items() []T {
	ret := make([]T, len(t.items))
	copy(ret, t.items)
	return ret
}

// CheckForDuplicates returns an error if the set was decoded from a CBOR tag-258
// set and contains duplicate members (compared by CBOR encoding).
// Untagged arrays are not checked so that pre-Dijkstra eras are unaffected.
func (t *SetType[T]) CheckForDuplicates() error {
	if !t.useTag {
		return nil
	}
	return t.checkForDuplicates()
}

// CheckForDuplicatesAlways rejects duplicate members regardless of the
// optional tag-258 wrapper. Conway and later decoders require this for all
// set encodings.
func (t *SetType[T]) CheckForDuplicatesAlways() error {
	return t.checkForDuplicates()
}

func (t *SetType[T]) checkForDuplicates() error {
	return CheckForDuplicateCBORMembers(t.items)
}

// CheckForDuplicateCBORMembers rejects duplicate values compared by their
// canonical CBOR encoding.
func CheckForDuplicateCBORMembers[T any](items []T) error {
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		encoded, err := Encode(item)
		if err != nil {
			return fmt.Errorf("CheckForDuplicateCBORMembers: encode: %w", err)
		}
		key := string(encoded)
		if _, exists := seen[key]; exists {
			return errors.New("duplicate member in set")
		}
		seen[key] = struct{}{}
	}
	return nil
}

// CheckForDuplicateComparableSetMembers checks a decoded set whose members
// have distinct canonical CBOR encodings exactly when their Go values differ.
// It reads the set without copying its items or re-encoding each member.
func CheckForDuplicateComparableSetMembers[T comparable](
	set *SetType[T],
) error {
	if len(set.items) < 2 {
		return nil
	}
	seen := make(map[T]struct{}, len(set.items))
	for _, item := range set.items {
		if _, exists := seen[item]; exists {
			return errors.New("duplicate member in set")
		}
		seen[item] = struct{}{}
	}
	return nil
}

func (t SetType[T]) MarshalJSON() ([]byte, error) {
	if t.items == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(t.items)
}

func (t *SetType[T]) UnmarshalJSON(data []byte) error {
	t.useTag = false
	t.SetCbor(nil)
	return json.Unmarshal(data, &t.items)
}

// SkipTags returns data with any leading CBOR tag headers removed. It reads
// only the headers, so it allocates nothing and does not validate the tagged
// content. Data that does not start with a well-formed tag header is
// returned unchanged from that point.
func SkipTags(data []byte) []byte {
	for len(data) > 0 && data[0]>>5 == CborTypeTag>>5 {
		var headerLen int
		switch info := data[0] & 0x1f; {
		case info < 24:
			headerLen = 1
		case info == 24:
			headerLen = 2
		case info == 25:
			headerLen = 3
		case info == 26:
			headerLen = 5
		case info == 27:
			headerLen = 9
		default:
			return data
		}
		if len(data) < headerLen {
			return data
		}
		data = data[headerLen:]
	}
	return data
}
