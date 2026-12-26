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
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"

	_cbor "github.com/fxamacker/cbor/v2"
)

// alternativeToTag converts a constructor/alternative number to its CBOR tag number.
// Returns the tag number and whether the fields must be wrapped as [alt_number, fields]
// (true for alternatives 128+).
func alternativeToTag(alt uint) (uint64, bool) {
	switch {
	case alt <= 6:
		return uint64(alt) + CborTagAlternative1Min, false
	case alt <= 127:
		return uint64(alt) - 7 + CborTagAlternative2Min, false
	default:
		return PlutusConstrGeneral, true
	}
}

// IsAlternativeTag returns true if the given CBOR tag number represents
// a constructor/alternative (tags 121-127, 1280-1400, or 102).
func IsAlternativeTag(tagNum uint64) bool {
	return (tagNum >= CborTagAlternative1Min && tagNum <= CborTagAlternative1Max) ||
		(tagNum >= CborTagAlternative2Min && tagNum <= CborTagAlternative2Max) ||
		tagNum == PlutusConstrGeneral
}

// ConstructorEncoder builds a CBOR constructor/alternative for encoding.
// Use this when constructing a new constructor value from typed fields.
type ConstructorEncoder struct {
	tag    uint
	fields any
}

// NewConstructorEncoder creates a ConstructorEncoder with the given alternative
// number and fields value. The fields value is typically a []any.
func NewConstructorEncoder(tag uint, fields any) ConstructorEncoder {
	return ConstructorEncoder{tag: tag, fields: fields}
}

// Tag returns the alternative/constructor number.
func (ce ConstructorEncoder) Tag() uint {
	return ce.tag
}

// MarshalCBOR encodes the constructor as a CBOR tagged value.
//
// The fields are written as plutus's encodeData writes Data: every list
// (a Go slice or array other than bytes, or an IndefLengthList, at any
// depth) as an indefinite-length list when non-empty and an empty definite
// list (0x80) otherwise, and every byte string longer than 64 bytes, or
// bignum magnitude longer than 64 bytes, as an indefinite-length byte string
// of 64-byte chunks. A map (a Go map, Map or IndefLengthMap) is a definite
// map whose keys and values are written the same way; a Go map has no order,
// so its pairs follow their encoded keys. Items are matched by kind: any
// byte slice or byte array, named or not, is a byte string, and a big.Int
// value is an integer, unless the type has its own MarshalCBOR. A nil fields
// value is an empty list. Any other value, including one with its own
// MarshalCBOR, is encoded as given, and must encode as a list: a plutus
// constructor's fields are a list, and ConstructorDecoder refuses any other
// fields.
func (ce ConstructorEncoder) MarshalCBOR() ([]byte, error) {
	tagNum, wrap := alternativeToTag(ce.tag)
	fieldData, err := Encode(plutusFieldList(ce.fields))
	if err != nil {
		return nil, fmt.Errorf(
			"ConstructorEncoder.MarshalCBOR: encode: %w",
			err,
		)
	}
	if len(fieldData) == 0 || fieldData[0]&CborTypeMask != CborTypeArray {
		return nil, errors.New("constructor fields are not a CBOR list")
	}
	fields := RawMessage(fieldData)
	var content any
	if wrap {
		content = []any{ce.tag, fields}
	} else {
		content = fields
	}
	tmpTag := Tag{Number: tagNum, Content: content}
	return Encode(&tmpTag)
}

// plutusChunkSize is the longest byte string plutus writes in one piece.
const plutusChunkSize = 64

func plutusFieldList(fields any) any {
	if fields == nil {
		return []any{}
	}
	items, ok := plutusListItems(fields)
	if !ok {
		return fields
	}
	return plutusList(items)
}

// plutusListItems returns the items of a value that encodes as a Data
// list: an IndefLengthList, or a slice or array whose elements are not
// bytes and which has no MarshalCBOR of its own.
func plutusListItems(value any) ([]any, bool) {
	switch list := value.(type) {
	case IndefLengthList:
		return list, true
	case []any:
		return list, true
	case _cbor.Marshaler:
		return nil, false
	}
	v := reflect.ValueOf(value)
	if (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) ||
		v.Type().Elem().Kind() == reflect.Uint8 {
		return nil, false
	}
	items := make([]any, v.Len())
	for i := range items {
		items[i] = v.Index(i).Interface()
	}
	return items, true
}

func plutusList(items []any) any {
	if len(items) == 0 {
		return []any{}
	}
	list := make(IndefLengthList, len(items))
	for i, item := range items {
		list[i] = plutusItem(item)
	}
	return list
}

func plutusItem(item any) any {
	switch value := item.(type) {
	case []byte:
		return plutusBytes(value)
	case ByteString:
		return plutusBytes(value.Bytes())
	case *big.Int:
		return plutusInteger(value)
	case big.Int:
		return plutusInteger(&value)
	case IndefLengthMap:
		return plutusMap(value)
	case nil, bool, string, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, float32, float64:
		// A scalar is encoded as given; only slices, arrays and maps of
		// unknown type need the reflection below.
		return item
	}
	if data, ok := plutusByteKind(item); ok {
		return plutusBytes(data)
	}
	if items, ok := plutusListItems(item); ok {
		return plutusList(items)
	}
	if v := reflect.ValueOf(item); v.Kind() == reflect.Map {
		if _, ok := item.(_cbor.Marshaler); !ok {
			pairs := make(map[any]any, v.Len())
			for it := v.MapRange(); it.Next(); {
				pairs[it.Key().Interface()] = it.Value().Interface()
			}
			return plutusMap(pairs)
		}
	}
	return item
}

// plutusByteKind returns the bytes of a byte slice or byte array of any
// named type without its own MarshalCBOR, which the encoder writes as a byte
// string.
func plutusByteKind(item any) ([]byte, bool) {
	if _, ok := item.(_cbor.Marshaler); ok {
		return nil, false
	}
	v := reflect.ValueOf(item)
	if (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) ||
		v.Type().Elem().Kind() != reflect.Uint8 {
		return nil, false
	}
	// reflect.Copy needs identical element types, and the element may be a
	// named uint8 type.
	data := make([]byte, v.Len())
	for i := range data {
		data[i] = byte(v.Index(i).Uint()) //nolint:gosec // the element kind is uint8
	}
	return data, true
}

// plutusMap is a Data map: a definite map whose keys and values are
// converted like any other item, its pairs in the order of their encoded
// keys.
type plutusMap map[any]any

func (m plutusMap) MarshalCBOR() ([]byte, error) {
	type pair struct{ key, value []byte }
	pairs := make([]pair, 0, len(m))
	for key, value := range m {
		keyData, err := Encode(plutusItem(key))
		if err != nil {
			return nil, fmt.Errorf("plutusMap.MarshalCBOR: encode: %w", err)
		}
		valueData, err := Encode(plutusItem(value))
		if err != nil {
			return nil, fmt.Errorf("plutusMap.MarshalCBOR: encode: %w", err)
		}
		pairs = append(pairs, pair{keyData, valueData})
	}
	sort.Slice(pairs, func(a, b int) bool {
		return bytes.Compare(pairs[a].key, pairs[b].key) < 0
	})
	ret := mapHead(uint64(len(pairs)))
	for _, p := range pairs {
		ret = append(ret, p.key...)
		ret = append(ret, p.value...)
	}
	return ret, nil
}

// mapHead is the shortest head of a definite map of n pairs.
func mapHead(n uint64) []byte {
	switch {
	case n < 24:
		return []byte{CborTypeMap | byte(n)}
	case n <= math.MaxUint8:
		return []byte{CborTypeMap | 24, byte(n)}
	case n <= math.MaxUint16:
		return binary.BigEndian.AppendUint16([]byte{CborTypeMap | 25}, uint16(n))
	case n <= math.MaxUint32:
		return binary.BigEndian.AppendUint32([]byte{CborTypeMap | 26}, uint32(n))
	default:
		return binary.BigEndian.AppendUint64([]byte{CborTypeMap | 27}, n)
	}
}

// plutusBytes writes a byte string longer than plutusChunkSize as an
// indefinite-length byte string of chunks of at most that size.
func plutusBytes(data []byte) any {
	if len(data) <= plutusChunkSize {
		return data
	}
	chunks := make(IndefLengthByteString, 0, (len(data)+plutusChunkSize-1)/plutusChunkSize)
	for len(data) > plutusChunkSize {
		chunks = append(chunks, data[:plutusChunkSize])
		data = data[plutusChunkSize:]
	}
	return append(chunks, data)
}

// plutusInteger writes an integer whose bignum magnitude is longer than
// plutusChunkSize as tag 2 or 3 around chunked bytes. Shorter integers are
// written by the encoder as they are.
func plutusInteger(n *big.Int) any {
	if n == nil {
		return n
	}
	tagNum := uint64(2) // positive bignum
	magnitude := n
	if n.Sign() < 0 {
		tagNum = 3 // negative bignum
		magnitude = new(big.Int).Sub(new(big.Int).Neg(n), big.NewInt(1))
	}
	data := magnitude.Bytes()
	if len(data) <= plutusChunkSize {
		return n
	}
	return Tag{Number: tagNum, Content: plutusBytes(data)}
}

// ConstructorDecoder decodes a CBOR constructor/alternative, keeping fields as
// raw CBOR bytes for type-safe deferred decoding. cbor.Value decodes any
// constructor tag into a ConstructorDecoder.
//
// Constructors are the Plutus Data encoding of a sum type. Alternative N is
// written as:
//   - tags 121-127 for alternatives 0-6, with the fields as the tag content;
//   - tags 1280-1400 for alternatives 7-127, with the fields as the tag content;
//   - tag 102 for alternatives 128 and above, with the content [N, fields].
//
// Ledger sum types (datum options, native scripts, certificates, governance
// actions and similar) do not use these tags. The CDDL encodes them as a list
// whose first element is the variant number, such as [0, hash] or
// [1, #6.24(data)], and must keep decoding with DecodeIdFromList.
//
// Embed ConstructorDecoder in a type that decodes a Plutus Data constructor
// and call Tag and DecodeFields to decode the fields into typed values:
//
//	type MyConstr struct {
//	    cbor.ConstructorDecoder
//	}
//
//	func (m *MyConstr) IsFirst() bool { return m.Tag() == 0 }
type ConstructorDecoder struct {
	DecodeStoreCbor
	tag    uint
	fields RawMessage
	// parsed holds the decoded fields of a constructor reached while
	// rendering, so each level is decoded once. It is nil otherwise.
	parsed []any
}

// Tag returns the alternative/constructor number.
func (cd ConstructorDecoder) Tag() uint {
	return cd.tag
}

// Fields returns the raw CBOR bytes of the constructor fields.
func (cd ConstructorDecoder) Fields() RawMessage {
	return cd.fields
}

// DecodeFields decodes the constructor fields into the destination.
// The destination should match the CBOR structure of the fields
// (e.g., a slice for an array, a struct with StructAsArray for a fixed-length array).
func (cd ConstructorDecoder) DecodeFields(dest any) error {
	_, err := Decode(cd.fields, dest)
	if err != nil {
		err = fmt.Errorf("ConstructorDecoder.DecodeFields: decode: %w", err)
	}
	return err
}

// ParsedFields parses the fields through Value for proper handling of
// CBOR types that need special Go representation (ByteStrings, nested constructors, etc.)
// and returns the result as []any.
func (cd ConstructorDecoder) ParsedFields() ([]any, error) {
	var tmpValue Value
	if _, err := Decode(cd.fields, &tmpValue); err != nil {
		return nil, fmt.Errorf(
			"ConstructorDecoder.ParsedFields: decode Value: %w",
			err,
		)
	}
	fields, ok := tmpValue.Value().([]any)
	if !ok {
		return nil, fmt.Errorf(
			"constructor fields are not an array, got %T",
			tmpValue.Value(),
		)
	}
	return fields, nil
}

// MarshalJSON produces Cardano-style AST JSON:
// {"constructor":N,"fields":[...]}
func (cd ConstructorDecoder) MarshalJSON() ([]byte, error) {
	buf, err := cd.appendAstJson(nil)
	if err != nil {
		// Wrap once here: appendAstJson recurses for nested constructors,
		// so a wrap inside it would repeat at every level.
		return nil, fmt.Errorf("ConstructorDecoder.MarshalJSON: %w", err)
	}
	return buf, nil
}

// renderFields returns the decoded fields for rendering. Constructors nested
// in them arrive already decoded, so rendering a chain of constructors decodes
// each field once. ParsedFields would decode everything below the fields again
// at every level.
func (cd ConstructorDecoder) renderFields() ([]any, error) {
	if cd.parsed != nil {
		return cd.parsed, nil
	}
	decMode, err := getDecMode()
	if err != nil {
		return nil, err
	}
	if decMode == nil {
		return nil, errors.New("CBOR decoder mode not initialized")
	}
	budget := newValueBudget(decMode)
	budget.expandConstructors = true
	var tmpValue Value
	if _, err := tmpValue.unmarshalCBORWithBudget(
		cd.fields,
		false,
		nil,
		nil,
		0,
		rejectDuplicateMapKeys,
		decMode,
		budget,
	); err != nil {
		return nil, err
	}
	fields, ok := tmpValue.value.([]any)
	if !ok {
		return nil, fmt.Errorf(
			"constructor fields are not an array, got %T",
			tmpValue.value,
		)
	}
	return fields, nil
}

func (cd ConstructorDecoder) appendAstJson(buf []byte) ([]byte, error) {
	fields, err := cd.renderFields()
	if err != nil {
		return nil, err
	}
	buf = append(buf, `{"constructor":`...)
	buf = strconv.AppendUint(buf, uint64(cd.tag), 10)
	buf = append(buf, `,"fields":[`...)
	for idx, val := range fields {
		if idx > 0 {
			buf = append(buf, ',')
		}
		if buf, err = appendAstJson(buf, val); err != nil {
			return nil, err
		}
	}
	return append(buf, `]}`...), nil
}

// UnmarshalCBOR decodes a CBOR constructor/alternative tag.
func (cd *ConstructorDecoder) UnmarshalCBOR(data []byte) error {
	cd.SetCbor(data)
	tmpTag := RawTag{}
	if _, err := Decode(data, &tmpTag); err != nil {
		return fmt.Errorf(
			"ConstructorDecoder.UnmarshalCBOR: decode RawTag: %w",
			err,
		)
	}
	switch {
	case tmpTag.Number >= CborTagAlternative1Min && tmpTag.Number <= CborTagAlternative1Max:
		// Alternatives 0-6 (tags 121-127)
		cd.tag = uint(tmpTag.Number - CborTagAlternative1Min)
		cd.fields = RawMessage(tmpTag.Content)
	case tmpTag.Number >= CborTagAlternative2Min && tmpTag.Number <= CborTagAlternative2Max:
		// Alternatives 7-127 (tags 1280-1400)
		cd.tag = uint(tmpTag.Number - CborTagAlternative2Min + 7)
		cd.fields = RawMessage(tmpTag.Content)
	case tmpTag.Number == PlutusConstrGeneral:
		// General constructors (tag 102): content is [constructor_number, fields]
		altNum, fields, err := decodeGeneralConstructor(tmpTag.Content)
		if err != nil {
			return fmt.Errorf(
				"ConstructorDecoder.UnmarshalCBOR: decode general constructor: %w",
				err,
			)
		}
		if altNum > uint64(^uint(0)) {
			return fmt.Errorf("alternative number %d overflows uint", altNum)
		}
		cd.tag = uint(altNum)
		cd.fields = fields
	default:
		return fmt.Errorf("unsupported constructor tag: %d", tmpTag.Number)
	}
	// Plutus decodes the fields with decodeListOf, so they must be a list.
	if len(cd.fields) == 0 || cd.fields[0]&CborTypeMask != CborTypeArray {
		return errors.New("constructor fields are not a CBOR list")
	}
	return nil
}

// decodeGeneralConstructor reads the [constructor_number, fields] content of
// a tag 102 constructor. The two items are read in place, so a content array
// of any other length is rejected without a slice sized from, or grown to,
// its item count.
func decodeGeneralConstructor(content []byte) (uint64, RawMessage, error) {
	altNum, rest, indefinite, err := generalConstructorHeader(content)
	if err != nil {
		return 0, nil, err
	}
	var fields RawMessage
	n, err := Decode(rest, &fields)
	if err != nil {
		return 0, nil, fmt.Errorf("decode alternative 128+ content: %w", err)
	}
	if err := generalConstructorEnd(rest[n:], indefinite); err != nil {
		return 0, nil, err
	}
	return altNum, fields, nil
}

// generalConstructorHeader reads the array header and the constructor number
// of a tag 102 content and returns what follows them.
func generalConstructorHeader(
	content []byte,
) (altNum uint64, rest []byte, indefinite bool, err error) {
	count, headerSize, indefinite := ArrayInfo(content)
	if count < 0 && !indefinite {
		return 0, nil, false, errors.New(
			"decode alternative 128+ content: expected an array",
		)
	}
	if !indefinite && count != 2 {
		return 0, nil, false, fmt.Errorf(
			"expected 2 elements for alternative 128+, got %d",
			count,
		)
	}
	rest = content[headerSize:]
	if len(rest) > 0 && rest[0] == cborBreak {
		return 0, nil, false, errors.New(
			"expected 2 elements for alternative 128+, got 0",
		)
	}
	n, err := Decode(rest, &altNum)
	if err != nil {
		return 0, nil, false, fmt.Errorf("decode alternative number: %w", err)
	}
	rest = rest[n:]
	if len(rest) > 0 && rest[0] == cborBreak {
		return 0, nil, false, errors.New(
			"expected 2 elements for alternative 128+, got 1",
		)
	}
	return altNum, rest, indefinite, nil
}

// generalConstructorEnd checks what follows the fields of a tag 102 content.
// The tag content is one complete item, so a definite array ends here and an
// indefinite one must have only its break left.
func generalConstructorEnd(rest []byte, indefinite bool) error {
	if indefinite && (len(rest) != 1 || rest[0] != cborBreak) {
		return errors.New(
			"expected 2 elements for alternative 128+, got more",
		)
	}
	return nil
}

// expandConstructor decodes the constructor tag at the start of data, whose
// header is headerLength bytes, together with its fields. The fields are read
// in place and stay referenced by the result, which is only for rendering:
// it holds no copy of the constructor's CBOR.
func expandConstructor(
	data []byte,
	number uint64,
	headerLength int,
	depth int,
	duplicateKeyPolicy duplicateMapKeyPolicy,
	decMode _cbor.DecMode,
	budget *valueBudget,
) (ConstructorDecoder, int, error) {
	var cd ConstructorDecoder
	content := data[headerLength:]
	consumed := headerLength
	fieldsData := content
	indefinite := false
	switch {
	case number >= CborTagAlternative1Min && number <= CborTagAlternative1Max:
		cd.tag = uint(number - CborTagAlternative1Min)
	case number >= CborTagAlternative2Min && number <= CborTagAlternative2Max:
		cd.tag = uint(number - CborTagAlternative2Min + 7)
	default:
		altNum, rest, indef, err := generalConstructorHeader(content)
		if err != nil {
			return cd, 0, err
		}
		if altNum > uint64(^uint(0)) {
			return cd, 0, fmt.Errorf(
				"alternative number %d overflows uint",
				altNum,
			)
		}
		cd.tag = uint(altNum)
		// The fields of a tag 102 content may carry self-describe tags.
		wrapperLength := selfDescribeLength(rest)
		fieldsData = rest[wrapperLength:]
		indefinite = indef
		consumed += len(content) - len(fieldsData)
	}
	if len(fieldsData) == 0 || fieldsData[0]&CborTypeMask != CborTypeArray {
		return cd, 0, errors.New("constructor fields are not a CBOR list")
	}
	var fields Value
	fieldsLength, err := fields.unmarshalCBORWithBudget(
		fieldsData,
		false,
		nil,
		nil,
		depth+1,
		duplicateKeyPolicy,
		decMode,
		budget,
	)
	if err != nil {
		return cd, 0, err
	}
	consumed += fieldsLength
	// data runs on past this constructor to its siblings and its parents'
	// breaks, so an indefinite content ends at the next byte rather than at
	// the end of data.
	if indefinite {
		rest := fieldsData[fieldsLength:]
		if len(rest) == 0 || rest[0] != cborBreak {
			return cd, 0, errors.New(
				"expected 2 elements for alternative 128+, got more",
			)
		}
		consumed++
	}
	cd.fields = RawMessage(fieldsData[:fieldsLength:fieldsLength])
	cd.parsed, _ = fields.value.([]any)
	if cd.parsed == nil {
		cd.parsed = []any{}
	}
	return cd, consumed, nil
}

// MarshalCBOR encodes the constructor as CBOR. If original bytes are available
// (from a previous UnmarshalCBOR), they are returned for perfect round-trip fidelity.
func (cd ConstructorDecoder) MarshalCBOR() ([]byte, error) {
	if stored := cd.Cbor(); len(stored) > 0 {
		return stored, nil
	}
	// Rebuild from tag + raw fields
	tagNum, wrap := alternativeToTag(cd.tag)
	if wrap {
		// Alternative 128+: content is [alt_number, fields]
		altBytes, err := Encode(uint64(cd.tag))
		if err != nil {
			return nil, fmt.Errorf(
				"ConstructorDecoder.MarshalCBOR: encode: %w",
				err,
			)
		}
		// Build CBOR array(2): header byte + alt_number_cbor + fields_cbor
		arrayContent := make([]byte, 0, 1+len(altBytes)+len(cd.fields))
		arrayContent = append(arrayContent, 0x82) // definite-length array of 2
		arrayContent = append(arrayContent, altBytes...)
		arrayContent = append(arrayContent, cd.fields...)
		tmpTag := RawTag{Number: tagNum, Content: RawMessage(arrayContent)}
		return Encode(&tmpTag)
	}
	tmpTag := RawTag{Number: tagNum, Content: cd.fields}
	return Encode(&tmpTag)
}
