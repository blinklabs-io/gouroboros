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
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
)

// ledgerLengthThreshold is lengthThreshold in cardano-ledger-binary
// (Cardano.Ledger.Binary.Encoding.Encoder): encodeList and encodeMap write a
// definite-length head for at most this many items and an indefinite-length
// head and break above it.
const ledgerLengthThreshold = 23

func appendLedgerMapHeader(dst []byte, length uint64) []byte {
	if length > ledgerLengthThreshold {
		return append(dst, 0xbf)
	}
	return appendCBORMapHeader(dst, length)
}

func appendLedgerMapBreak(dst []byte, length uint64) []byte {
	if length > ledgerLengthThreshold {
		return append(dst, 0xff)
	}
	return dst
}

// appendLedgerInt64List appends values as cardano-ledger-binary encodeList
// writes them.
func appendLedgerInt64List(dst []byte, values []int64) ([]byte, error) {
	// A nil slice would encode as CBOR null, which the ledger's list decoder
	// rejects.
	if values == nil {
		values = []int64{}
	}
	encoded, err := cbor.Encode(values)
	if err != nil {
		return nil, fmt.Errorf(
			"appendLedgerInt64List: encode CBOR array: %w",
			err,
		)
	}
	if len(values) <= ledgerLengthThreshold {
		return append(dst, encoded...), nil
	}
	headerSize := cborHeaderSize(uint64(len(values)))
	dst = append(dst, 0x9f)
	dst = append(dst, encoded[headerSize:]...)
	return append(dst, 0xff), nil
}

// EncodeCostModels encodes cost models as the cardano-ledger CostModels
// EncCBOR instance does: flattenCostModels yields a Map Word8 [Int64], so the
// map goes through encodeMap and each parameter list through encodeList. The
// map and each list are definite-length up to 23 entries and indefinite-length
// above, which makes every real cost model's list indefinite-length. A nil map
// encodes as CBOR null, a nil parameter list as an empty list, and a language
// key above 255 is an error because the ledger decodes keys as Word8.
func EncodeCostModels(models map[uint][]int64) ([]byte, error) {
	if models == nil {
		return cbor.Encode(models)
	}
	keys := slices.Sorted(maps.Keys(models))
	if len(keys) > 0 && keys[len(keys)-1] > math.MaxUint8 {
		return nil, fmt.Errorf(
			"cost model language %d exceeds the ledger's Word8 range",
			keys[len(keys)-1],
		)
	}
	ret := appendLedgerMapHeader(nil, uint64(len(keys)))
	for _, key := range keys {
		encodedKey, err := cbor.Encode(key)
		if err != nil {
			return nil, fmt.Errorf("EncodeCostModels: cbor encode: %w", err)
		}
		ret = append(ret, encodedKey...)
		ret, err = appendLedgerInt64List(ret, models[key])
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeCostModels: append ledger int64 list: %w",
				err,
			)
		}
	}
	return appendLedgerMapBreak(ret, uint64(len(keys))), nil
}

// ReplaceCostModelsArrayItem returns the CBOR array encoded with its item at
// index replaced by EncodeCostModels(models). Eras whose protocol parameters
// encode as an array use it after a generic struct encoding, which writes
// cost-model lists definite-length.
func ReplaceCostModelsArrayItem(
	encoded []byte,
	index int,
	models map[uint][]int64,
) ([]byte, error) {
	var items []cbor.RawMessage
	if _, err := cbor.Decode(encoded, &items); err != nil {
		return nil, fmt.Errorf(
			"ReplaceCostModelsArrayItem: decode CBOR array: %w",
			err,
		)
	}
	if index < 0 || index >= len(items) {
		return nil, fmt.Errorf(
			"cost models index %d out of range for %d-item array",
			index,
			len(items),
		)
	}
	costModels, err := EncodeCostModels(models)
	if err != nil {
		return nil, fmt.Errorf(
			"ReplaceCostModelsArrayItem: encode CBOR map: %w",
			err,
		)
	}
	items[index] = costModels
	return cbor.Encode(items)
}

// ReplaceCostModelsMapItem returns the CBOR map encoded, keyed by unsigned
// integers, with the value under key replaced by EncodeCostModels(models).
// Protocol parameter updates use it after a generic struct encoding. A map
// without key is returned unchanged.
func ReplaceCostModelsMapItem(
	encoded []byte,
	key uint,
	models map[uint][]int64,
) ([]byte, error) {
	var fields map[uint]cbor.RawMessage
	if _, err := cbor.Decode(encoded, &fields); err != nil {
		return nil, fmt.Errorf(
			"ReplaceCostModelsMapItem: decode CBOR map: %w",
			err,
		)
	}
	if _, ok := fields[key]; !ok {
		return encoded, nil
	}
	costModels, err := EncodeCostModels(models)
	if err != nil {
		return nil, fmt.Errorf(
			"ReplaceCostModelsMapItem: encode CBOR map: %w",
			err,
		)
	}
	fields[key] = costModels
	return cbor.Encode(fields)
}
