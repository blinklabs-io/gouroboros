// Copyright 2024 Blink Labs Software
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
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/big"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

type ProtocolParameterUpdate interface {
	IsProtocolParameterUpdate()
	Cbor() []byte
}

// ProtocolParameterUpdateVersionValidator validates fields whose reference
// domain depends on the active protocol version.
type ProtocolParameterUpdateVersionValidator interface {
	ValidateProtocolParameterUpdateVersion(
		ProtocolParametersProtocolVersion,
	) error
}

// ProtocolParameterUpdateCostModelProvider reports cost models requiring
// protocol-version-dependent validation.
type ProtocolParameterUpdateCostModelProvider interface {
	ProtocolParameterUpdateCostModels() map[uint][]int64
}

// ProtocolParameterVersionUpdateProvider exposes a proposed protocol version
// from a protocol parameter update.
type ProtocolParameterVersionUpdateProvider interface {
	ProtocolParameterVersionUpdate() *ProtocolParametersProtocolVersion
}

// ProtocolParametersProtocolVersion stores the major and minor protocol
// version used when validating version-dependent updates.
type ProtocolParametersProtocolVersion struct {
	cbor.StructAsArray
	Major uint
	Minor uint
}

// ProtocolParametersProtocolVersionProvider exposes the active protocol
// version from protocol parameters.
type ProtocolParametersProtocolVersionProvider interface {
	ProtocolParametersProtocolVersion() ProtocolParametersProtocolVersion
}

type ProtocolParameters interface {
	// Utxorpc is the legacy conversion, an alias for UtxorpcV1Alpha. Use
	// ProtocolParametersUtxorpcV1Alpha for the explicit v1alpha conversion.
	Utxorpc() (*cardano.PParams, error)
}

// ValidateCostModelLanguageIDs enforces the Word8 wire domain used by
// cardano-ledger while retaining unknown language IDs for forward
// compatibility.
func ValidateCostModelLanguageIDs(models map[uint][]int64) error {
	for languageID := range models {
		if languageID > 255 {
			return fmt.Errorf(
				"cost-model language ID %d exceeds Word8 maximum 255",
				languageID,
			)
		}
	}
	return nil
}

// ValidateNonNegativeBoundedRatCBOR verifies the raw tag-30 integer pair used
// by reference NonNegativeInterval and UnitInterval values. The Word64
// bounds apply to the normalized numerator and denominator.
func ValidateNonNegativeBoundedRatCBOR(raw []byte) error {
	return ValidateNonNegativeBoundedRatCBORForVersion(raw, 11)
}

// ValidateNonNegativeBoundedRatCBORForVersion checks the rational wire domain
// for a decoder version. Version 12 bounds the raw Word64 components;
// earlier versions normalize arbitrary integers before checking the bounds.
func ValidateNonNegativeBoundedRatCBORForVersion(raw []byte, version uint) error {
	var tagged cbor.RawTag
	if _, err := cbor.Decode(raw, &tagged); err != nil {
		return fmt.Errorf(
			"ValidateNonNegativeBoundedRatCBORForVersion: decode cbor.RawTag: %w",
			err,
		)
	}
	if tagged.Number != cbor.CborTagRational {
		return fmt.Errorf("expected CBOR rational tag, got %d", tagged.Number)
	}
	content := cbor.SkipTags(tagged.Content)
	count, _, indefinite := cbor.ArrayInfo(content)
	if indefinite {
		var err error
		count, err = cbor.ListLength(content)
		if err != nil {
			return fmt.Errorf(
				"ValidateNonNegativeBoundedRatCBORForVersion: cbor list length: %w",
				err,
			)
		}
	}
	if count >= 0 && count != 2 {
		return errors.New("expected rational numerator and denominator")
	}
	var components [2]cbor.RawMessage
	if _, err := cbor.Decode(tagged.Content, &components); err != nil {
		return fmt.Errorf(
			"ValidateNonNegativeBoundedRatCBORForVersion: decode CBOR array: %w",
			err,
		)
	}
	if version >= 12 {
		if len(components[0]) == 0 || components[0][0]>>5 != 0 {
			return errors.New("rational numerator must be a Word64")
		}
		var numerator uint64
		if _, err := cbor.DecodeExact(components[0], &numerator); err != nil {
			return fmt.Errorf("decode rational numerator: %w", err)
		}
		if len(components[1]) == 0 || components[1][0]>>5 != 0 {
			return errors.New("rational denominator must be a positive Word64")
		}
		var denominator uint64
		if _, err := cbor.DecodeExact(components[1], &denominator); err != nil {
			return fmt.Errorf("decode rational denominator: %w", err)
		}
		if denominator == 0 {
			return errors.New("rational denominator must be a positive Word64")
		}
		return nil
	}
	numerator, err := rawCBORInteger(components[0])
	if err != nil {
		return fmt.Errorf("decode rational numerator: %w", err)
	}
	denominator, err := rawCBORInteger(components[1])
	if err != nil {
		return fmt.Errorf("decode rational denominator: %w", err)
	}
	if _, _, err := reduceWord64Rational(numerator, denominator); err != nil {
		return describeRationalReductionError(err, numerator, denominator)
	}
	return nil
}

// describeRationalReductionError reports a reduceWord64Rational failure
// without printing the components, which are peer controlled and unbounded.
func describeRationalReductionError(
	err error,
	numerator, denominator *big.Int,
) error {
	if errors.Is(err, errRationalNotWord64) {
		return fmt.Errorf(
			"%w (numerator %d bits, denominator %d bits)",
			err,
			numerator.BitLen(),
			denominator.BitLen(),
		)
	}
	return err
}

// maxBoundedRatArrayItems is the widest rational record in a protocol
// parameter update: the ten DRep voting thresholds. Execution prices hold two
// and pool voting thresholds five; the typed decoders enforce exact lengths.
const maxBoundedRatArrayItems = 10

// ValidateNonNegativeBoundedRatArrayCBOR validates every raw tag-30 rational
// in a struct-as-array CBOR value.
func ValidateNonNegativeBoundedRatArrayCBOR(raw []byte) error {
	return ValidateNonNegativeBoundedRatArrayCBORForVersion(raw, 11)
}

// ValidateNonNegativeBoundedRatArrayCBORForVersion validates every raw tag-30
// rational in a struct-as-array CBOR value for a decoder version.
func ValidateNonNegativeBoundedRatArrayCBORForVersion(
	raw []byte,
	version uint,
) error {
	if len(raw) == 0 || raw[0]>>5 != 4 {
		return errors.New("expected CBOR array")
	}
	// Count before decoding: the decode below retains every item, and a
	// peer can declare or stream far more items than any rational record
	// holds. ListLength answers a definite array from its header and walks
	// an indefinite one without retaining items.
	count, err := cbor.ListLength(raw)
	if err != nil {
		return fmt.Errorf(
			"ValidateNonNegativeBoundedRatArrayCBORForVersion: cbor list length: %w",
			err,
		)
	}
	if count > maxBoundedRatArrayItems {
		return fmt.Errorf(
			"expected at most %d rationals, got %d",
			maxBoundedRatArrayItems,
			count,
		)
	}
	var values []cbor.RawMessage
	if _, err := cbor.Decode(raw, &values); err != nil {
		return fmt.Errorf(
			"ValidateNonNegativeBoundedRatArrayCBORForVersion: decode CBOR array: %w",
			err,
		)
	}
	for index, value := range values {
		if err := ValidateNonNegativeBoundedRatCBORForVersion(
			value,
			version,
		); err != nil {
			return fmt.Errorf("rational at array index %d: %w", index, err)
		}
	}
	return nil
}

func rawCBORInteger(raw []byte) (*big.Int, error) {
	// An integer or bignum is a major type 0, 1 or 2 item under any tags.
	// Anything else is rejected from its header, because decoding a
	// registered tag such as a nested rational into an interface runs its
	// unbounded decoder.
	if item := cbor.SkipTags(raw); len(item) == 0 || item[0]>>5 > 2 {
		return nil, errors.New("expected integer")
	}
	var value any
	if _, err := cbor.Decode(raw, &value); err != nil {
		return nil, fmt.Errorf("rawCBORInteger: cbor decode: %w", err)
	}
	result := new(big.Int)
	switch integer := value.(type) {
	case int64:
		result.SetInt64(integer)
	case uint64:
		result.SetUint64(integer)
	case big.Int:
		result.Set(&integer)
	default:
		return nil, fmt.Errorf("expected integer, got %T", value)
	}
	return result, nil
}

// PoolRuleProtocolParameters is the protocol-parameter view required by the
// Shelley POOL rules. Every protocol parameter type in this repository from
// Shelley onwards implements it, so it is an internal accessor rather than a
// capability a consumer has to supply. Byron has no POOL rule.
//
// Reference: poolTransition in
// eras/shelley/impl/src/Cardano/Ledger/Shelley/Rules/Pool.hs reads
// ppProtocolVersionL, ppMinPoolCostL and ppEMaxL.
type PoolRuleProtocolParameters interface {
	// ProtocolMajorVersion returns the active major protocol version, used
	// to gate the era-dependent POOL predicates.
	ProtocolMajorVersion() uint
	// MinPoolCostValue returns the minPoolCost protocol parameter.
	MinPoolCostValue() uint64
	// PoolRetirementMaxEpoch returns the eMax protocol parameter, the
	// number of epochs after the current one within which a scheduled pool
	// retirement must fall.
	PoolRetirementMaxEpoch() uint64
}

// CommitteeMaxTermLengthProvider is the optional protocol-parameter
// capability exposing the constitutional committee maximum term length, used
// by the Conway committee-term ratification predicate. The boolean is false
// when the parameter is unavailable; zero is a present, valid limit.
type CommitteeMaxTermLengthProvider interface {
	CommitteeMaxTermLength() (uint64, bool)
}

type ExUnitPrice struct {
	cbor.StructAsArray
	MemPrice  *cbor.Rat
	StepPrice *cbor.Rat
}

// UnmarshalCBOR decodes exactly two execution prices from a definite array.
func (p *ExUnitPrice) UnmarshalCBOR(cborData []byte) error {
	if p == nil {
		return errors.New("nil ExUnitPrice receiver")
	}
	if err := ValidateDefiniteCBORArrayLength(
		cborData,
		2,
		"execution prices",
	); err != nil {
		return fmt.Errorf(
			"ExUnitPrice.UnmarshalCBOR: validate definite cbor array length: %w",
			err,
		)
	}
	type tExUnitPrice ExUnitPrice
	var decoded tExUnitPrice
	if _, err := cbor.Decode(cborData, &decoded); err != nil {
		return fmt.Errorf("decode execution prices: %w", err)
	}
	*p = ExUnitPrice(decoded)
	return nil
}

// CloneCostModels returns a deep copy of a cost-models map, including each
// model's value slice. Protocol-parameter upgrades and updates use it so that
// mutating one era's cost models cannot change another's. A nil map stays nil.
func CloneCostModels(models map[uint][]int64) map[uint][]int64 {
	if models == nil {
		return nil
	}
	ret := make(map[uint][]int64, len(models))
	for k, v := range models {
		ret[k] = slices.Clone(v)
	}
	return ret
}

// ConvertToUtxorpcCardanoCostModels converts a map of cost models for Plutus
// scripts into cardano.CostModels.
//
// NOTE: the map keys follow the real cardano-ledger wire convention for the
// protocol-parameter cost-models map (`Map language pv -> CostModel`), which
// is 0-indexed: PlutusV1=0, PlutusV2=1, PlutusV3=2, PlutusV4=3. This matches
// the same 0-indexed keys used throughout this repo's own genesis loading
// (e.g. ledger/alonzo/pparams.go's PlutusV1Key/PlutusV2Key/PlutusV3Key
// constants) and script-execution cost-model lookups (e.g.
// ledger/conway/rules.go, ledger/dijkstra/rules.go), and is verified against
// a real on-chain transaction fixture in
// ledger/babbage/script_data_hash_used_languages_test.go. Do not shift this
// back to 1-indexed keys.
func ConvertToUtxorpcCardanoCostModels(
	models map[uint][]int64,
) *cardano.CostModels {
	costModels := &cardano.CostModels{}
	for k, v := range models {
		costModel := &cardano.CostModel{Values: v}
		switch k {
		case 0:
			costModels.PlutusV1 = costModel
		case 1:
			costModels.PlutusV2 = costModel
		case 2:
			costModels.PlutusV3 = costModel
		case 3:
			costModels.PlutusV4 = costModel
		default:
			slog.Warn("unsupported cost model version", "version", k)
		}
	}
	return costModels
}

// CostModelsToPlutusData converts ledger cost-model updates to a PlutusData map.
// It returns an error if a language ID is outside the Word8 domain.
func CostModelsToPlutusData(
	models map[uint][]int64,
) (data.PlutusData, error) {
	if err := ValidateCostModelLanguageIDs(models); err != nil {
		return nil, err
	}
	keys := slices.Collect(maps.Keys(models))
	slices.Sort(keys)
	pairs := make([][2]data.PlutusData, 0, len(keys))
	for _, key := range keys {
		values := models[key]
		valueItems := make([]data.PlutusData, len(values))
		for i, value := range values {
			valueItems[i] = data.NewInteger(big.NewInt(value))
		}
		pairs = append(
			pairs,
			[2]data.PlutusData{
				data.NewInteger(new(big.Int).SetUint64(uint64(key))),
				data.NewList(valueItems...),
			},
		)
	}
	return data.NewMap(pairs), nil
}
