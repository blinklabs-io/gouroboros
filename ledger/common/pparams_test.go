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
	"encoding/hex"
	"reflect"
	"runtime"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

func TestBoundedRationalChecksReducedComponents(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		hex     string
		valid11 bool
		valid12 bool
	}{
		{"bounded ratio", "d81e820102", true, true},
		{"bignum numerator", "d81e82c2410102", true, false},
		{"bignum denominator", "d81e8201c24102", true, false},
		{"double negative", "d81e822021", true, false},
		{
			"wide numerator reduces",
			"d81e82c24901000000000000000002",
			true,
			false,
		},
		{
			"wide ratio reduces",
			"d81e82c249020000000000000000c249040000000000000000",
			true,
			false,
		},
		{"negative ratio", "d81e822002", false, false},
		{"zero denominator", "d81e820100", false, false},
		{
			"irreducible wide numerator",
			"d81e82c24901000000000000000001",
			false,
			false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := hex.DecodeString(test.hex)
			if err != nil {
				t.Fatal(err)
			}
			err = ValidateNonNegativeBoundedRatCBOR(raw)
			if (err == nil) != test.valid11 {
				t.Fatalf("version 11 valid=%t, error=%v", test.valid11, err)
			}
			err = ValidateNonNegativeBoundedRatCBORForVersion(raw, 12)
			if (err == nil) != test.valid12 {
				t.Fatalf("version 12 valid=%t, error=%v", test.valid12, err)
			}
		})
	}
}

func TestValidateNonNegativeBoundedRatArrayCBORRequiresArray(t *testing.T) {
	for name, value := range map[string]any{
		"null":    nil,
		"integer": 1,
		"map":     map[int]any{},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := cbor.Encode(value)
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidateNonNegativeBoundedRatArrayCBOR(raw); err == nil {
				t.Fatal("expected non-array CBOR value to be rejected")
			}
		})
	}
	raw, err := cbor.Encode([]any{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateNonNegativeBoundedRatArrayCBOR(raw); err != nil {
		t.Fatalf("empty array: %v", err)
	}
}

func TestExUnitPriceRejectsIndefiniteArray(t *testing.T) {
	definite := []byte{
		0x82,
		0xd8, 0x1e, 0x82, 0x00, 0x01,
		0xd8, 0x1e, 0x82, 0x00, 0x01,
	}
	var price ExUnitPrice
	if _, err := cbor.DecodeExact(definite, &price); err != nil {
		t.Fatalf("rejected definite execution prices: %v", err)
	}

	indefinite := append([]byte{0x9f}, definite[1:]...)
	indefinite = append(indefinite, 0xff)
	if _, err := cbor.DecodeExact(indefinite, &price); err == nil {
		t.Fatal("accepted indefinite execution prices")
	}
}

// TestConvertToUtxorpcCardanoCostModels_Mapping pins the real cardano-ledger
// wire convention for the cost-models map: 0-indexed language keys
// (0=PlutusV1, 1=PlutusV2, 2=PlutusV3, 3=PlutusV4). Key 0 is exercised
// explicitly since it is the most common real-world value (PlutusV1) and was
// previously dropped by an off-by-one mapping. See the same fixture values
// used against a real on-chain transaction in
// ledger/babbage/script_data_hash_used_languages_test.go (cost models keyed
// 0 and 1 for PlutusV1/PlutusV2).
func TestConvertToUtxorpcCardanoCostModels_Mapping(t *testing.T) {
	models := map[uint][]int64{
		0:  {10, 20},
		1:  {30},
		2:  {40, 50, 60},
		3:  {70, 80},
		99: {999}, // unsupported, should be ignored
	}

	cm := ConvertToUtxorpcCardanoCostModels(models)
	if cm == nil {
		t.Fatal("expected non-nil CostModels")
	}
	if cm.PlutusV1 == nil ||
		!reflect.DeepEqual(cm.PlutusV1.Values, []int64{10, 20}) {
		t.Fatalf("PlutusV1 not mapped correctly: %+v", cm.PlutusV1)
	}
	if cm.PlutusV2 == nil ||
		!reflect.DeepEqual(cm.PlutusV2.Values, []int64{30}) {
		t.Fatalf("PlutusV2 not mapped correctly: %+v", cm.PlutusV2)
	}
	if cm.PlutusV3 == nil ||
		!reflect.DeepEqual(cm.PlutusV3.Values, []int64{40, 50, 60}) {
		t.Fatalf("PlutusV3 not mapped correctly: %+v", cm.PlutusV3)
	}
	if cm.PlutusV4 == nil ||
		!reflect.DeepEqual(cm.PlutusV4.Values, []int64{70, 80}) {
		t.Fatalf("PlutusV4 not mapped correctly: %+v", cm.PlutusV4)
	}
}

func TestCostModelsToPlutusDataRejectsLanguageIDsOutsideWord8(t *testing.T) {
	if err := ValidateCostModelLanguageIDs(map[uint][]int64{255: {1}}); err != nil {
		t.Fatalf("unknown in-domain language ID rejected: %v", err)
	}
	pd, err := CostModelsToPlutusData(map[uint][]int64{255: {1}})
	if err != nil {
		t.Fatalf("in-domain language ID rejected: %v", err)
	}
	if pd == nil {
		t.Fatal("in-domain language ID produced nil ChangedParameters data")
	}
	if err := ValidateCostModelLanguageIDs(map[uint][]int64{256: {1}}); err == nil {
		t.Fatal("out-of-domain language ID accepted")
	}
	_, err = CostModelsToPlutusData(map[uint][]int64{256: {1}})
	if err == nil {
		t.Fatal(
			"ChangedParameters conversion accepted out-of-domain language ID",
		)
	}
}

// TestConvertToUtxorpcCardanoCostModels_KeyZeroIsPlutusV1 is a focused
// regression test for the specific bug found by the node-parity audit: cost
// model key 0 (real-world PlutusV1) must not be silently dropped. Before the
// fix, the switch only handled keys 1/2/3 and key 0 fell into the "default"
// branch, logging "unsupported cost model version" and omitting PlutusV1
// entirely from every comparison.
func TestConvertToUtxorpcCardanoCostModels_KeyZeroIsPlutusV1(t *testing.T) {
	models := map[uint][]int64{
		0: {197209, 0},
	}
	cm := ConvertToUtxorpcCardanoCostModels(models)
	if cm.PlutusV1 == nil ||
		!reflect.DeepEqual(cm.PlutusV1.Values, []int64{197209, 0}) {
		t.Fatalf("key 0 not mapped to PlutusV1: %+v", cm.PlutusV1)
	}
	if cm.PlutusV2 != nil || cm.PlutusV3 != nil || cm.PlutusV4 != nil {
		t.Fatalf(
			"expected only PlutusV1 to be populated: %+v",
			cm,
		)
	}
}

func TestConvertToUtxorpcCardanoCostModels_Empty(t *testing.T) {
	cm := ConvertToUtxorpcCardanoCostModels(map[uint][]int64{})
	if cm == nil {
		t.Fatal("expected non-nil CostModels")
	}
	if cm.PlutusV1 != nil || cm.PlutusV2 != nil || cm.PlutusV3 != nil ||
		cm.PlutusV4 != nil {
		t.Fatalf("expected all nil cost model fields for empty input: %+v", cm)
	}
	// ensure it is a *cardano.CostModels
	if _, ok := any(cm).(*cardano.CostModels); !ok {
		t.Fatalf("expected *cardano.CostModels, got %T", cm)
	}
}

// TestCloneCostModels checks that CloneCostModels deep-copies the map and every
// value slice, so changing the source afterwards cannot change the clone.
// Nil stays nil and empty maps and slices stay non-nil.
func TestCloneCostModels(t *testing.T) {
	t.Run("nil stays nil", func(t *testing.T) {
		assert.Nil(t, CloneCostModels(nil))
	})
	t.Run("empty stays non-nil", func(t *testing.T) {
		got := CloneCostModels(map[uint][]int64{})
		assert.NotNil(t, got)
		assert.Empty(t, got)
	})
	t.Run("copy is independent of source", func(t *testing.T) {
		src := map[uint][]int64{0: {1, 2}, 1: {3, 4}, 2: {5, 6}, 3: {7, 8}}
		got := CloneCostModels(src)
		assert.Equal(t, src, got)
		for k := range src {
			src[k][0] = -1
		}
		src[9] = []int64{9}
		for k, want := range map[uint][]int64{
			0: {1, 2}, 1: {3, 4}, 2: {5, 6}, 3: {7, 8},
		} {
			assert.Equal(t, want, got[k], "model %d", k)
		}
		assert.NotContains(t, got, uint(9))
	})
	t.Run("empty slice stays non-nil", func(t *testing.T) {
		got := CloneCostModels(map[uint][]int64{0: {}})
		assert.NotNil(t, got[0])
	})
}

// TestRationalCountCheckedBeforeDecoding checks that the rational validators
// read the declared component count through every leading tag before
// decoding, so a header declaring a million components is rejected without
// building them.
func TestRationalCountCheckedBeforeDecoding(t *testing.T) {
	// Each header is tag 30 around array(1000000), the second one through an
	// extra tag (55799), followed by one-byte items (0).
	headers := map[string][]byte{
		"tagged": {0xd8, 0x1e, 0x9a, 0x00, 0x0f, 0x42, 0x40},
		"nested tags": {
			0xd8, 0x1e, 0xd9, 0xd9, 0xf7, 0x9a, 0x00, 0x0f, 0x42, 0x40,
		},
	}
	validators := map[string]func([]byte) error{
		"ValidateNonNegativeBoundedRatCBOR": ValidateNonNegativeBoundedRatCBOR,
		"validatePoolMarginCBOR": func(data []byte) error {
			return validatePoolMarginCBOR(data, false)
		},
	}
	for vname, validate := range validators {
		for hname, header := range headers {
			t.Run(vname+"/"+hname, func(t *testing.T) {
				data := append(header, make([]byte, 1_000_000)...)
				var before, after runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&before)
				err := validate(data)
				runtime.ReadMemStats(&after)

				assert.Error(t, err)
				// Building the components as raw messages costs about
				// 24 MB; the payload is 1 MB.
				assert.Less(
					t,
					after.TotalAlloc-before.TotalAlloc,
					uint64(4<<20),
				)
			})
		}
	}
}
