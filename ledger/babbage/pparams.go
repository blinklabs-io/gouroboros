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

package babbage

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

// BabbageProtocolParameters represents the current Babbage protocol parameters as seen in local-state-query
type BabbageProtocolParameters struct {
	cbor.StructAsArray
	MinFeeA              uint
	MinFeeB              uint
	MaxBlockBodySize     uint
	MaxTxSize            uint
	MaxBlockHeaderSize   uint
	KeyDeposit           uint
	PoolDeposit          uint
	MaxEpoch             uint
	NOpt                 uint
	A0                   *cbor.Rat
	Rho                  *cbor.Rat
	Tau                  *cbor.Rat
	ProtocolMajor        uint
	ProtocolMinor        uint
	MinPoolCost          uint64
	AdaPerUtxoByte       uint64
	CostModels           map[uint][]int64
	ExecutionCosts       common.ExUnitPrice
	MaxTxExUnits         common.ExUnits
	MaxBlockExUnits      common.ExUnits
	MaxValueSize         uint
	CollateralPercentage uint
	MaxCollateralInputs  uint
}

// Item counts of the encoded BabbageProtocolParameters array. The reference
// layout nests the protocol version as [major, minor]. The legacy layout, which
// earlier releases wrote, has the two numbers as separate items.
const (
	babbagePParamsItems       = 22
	babbagePParamsItemsLegacy = 23
)

// babbageCostModelsIndex is the position of CostModels in the encoded
// BabbageProtocolParameters array.
const babbageCostModelsIndex = 15

// babbagePParamsCbor is the reference layout of BabbageProtocolParameters,
// in the order of eraPParams in
// eras/babbage/impl/src/Cardano/Ledger/Babbage/PParams.hs.
type babbagePParamsCbor struct {
	cbor.StructAsArray
	MinFeeA              uint
	MinFeeB              uint
	MaxBlockBodySize     uint
	MaxTxSize            uint
	MaxBlockHeaderSize   uint
	KeyDeposit           uint
	PoolDeposit          uint
	MaxEpoch             uint
	NOpt                 uint
	A0                   *cbor.Rat
	Rho                  *cbor.Rat
	Tau                  *cbor.Rat
	ProtocolVersion      common.ProtocolParametersProtocolVersion
	MinPoolCost          uint64
	AdaPerUtxoByte       uint64
	CostModels           map[uint][]int64
	ExecutionCosts       common.ExUnitPrice
	MaxTxExUnits         common.ExUnits
	MaxBlockExUnits      common.ExUnits
	MaxValueSize         uint
	CollateralPercentage uint
	MaxCollateralInputs  uint
}

// MarshalCBOR encodes the parameters in the reference layout, writing
// CostModels with the cardano-ledger list and map length rules (see
// common.EncodeCostModels).
func (p BabbageProtocolParameters) MarshalCBOR() ([]byte, error) {
	encoded, err := cbor.Encode(babbagePParamsCbor{
		MinFeeA:              p.MinFeeA,
		MinFeeB:              p.MinFeeB,
		MaxBlockBodySize:     p.MaxBlockBodySize,
		MaxTxSize:            p.MaxTxSize,
		MaxBlockHeaderSize:   p.MaxBlockHeaderSize,
		KeyDeposit:           p.KeyDeposit,
		PoolDeposit:          p.PoolDeposit,
		MaxEpoch:             p.MaxEpoch,
		NOpt:                 p.NOpt,
		A0:                   p.A0,
		Rho:                  p.Rho,
		Tau:                  p.Tau,
		ProtocolVersion:      p.ProtocolParametersProtocolVersion(),
		MinPoolCost:          p.MinPoolCost,
		AdaPerUtxoByte:       p.AdaPerUtxoByte,
		CostModels:           p.CostModels,
		ExecutionCosts:       p.ExecutionCosts,
		MaxTxExUnits:         p.MaxTxExUnits,
		MaxBlockExUnits:      p.MaxBlockExUnits,
		MaxValueSize:         p.MaxValueSize,
		CollateralPercentage: p.CollateralPercentage,
		MaxCollateralInputs:  p.MaxCollateralInputs,
	})
	if err != nil {
		return nil, fmt.Errorf(
			"BabbageProtocolParameters.MarshalCBOR: encode babbagePParamsCbor: %w",
			err,
		)
	}
	return common.ReplaceCostModelsArrayItem(
		encoded,
		babbageCostModelsIndex,
		p.CostModels,
	)
}

// UnmarshalCBOR decodes the parameters from the reference layout, or from the
// legacy one so that parameters stored by earlier releases stay readable. The
// item count tells the two apart.
func (p *BabbageProtocolParameters) UnmarshalCBOR(cborData []byte) error {
	count, err := cbor.ListLength(cborData)
	if err != nil {
		return fmt.Errorf(
			"BabbageProtocolParameters.UnmarshalCBOR: cbor list length: %w",
			err,
		)
	}
	switch count {
	case babbagePParamsItems:
		var tmp babbagePParamsCbor
		if _, err := cbor.Decode(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"BabbageProtocolParameters.UnmarshalCBOR: decode babbagePParamsCbor: %w",
				err,
			)
		}
		*p = BabbageProtocolParameters{
			MinFeeA:              tmp.MinFeeA,
			MinFeeB:              tmp.MinFeeB,
			MaxBlockBodySize:     tmp.MaxBlockBodySize,
			MaxTxSize:            tmp.MaxTxSize,
			MaxBlockHeaderSize:   tmp.MaxBlockHeaderSize,
			KeyDeposit:           tmp.KeyDeposit,
			PoolDeposit:          tmp.PoolDeposit,
			MaxEpoch:             tmp.MaxEpoch,
			NOpt:                 tmp.NOpt,
			A0:                   tmp.A0,
			Rho:                  tmp.Rho,
			Tau:                  tmp.Tau,
			ProtocolMajor:        tmp.ProtocolVersion.Major,
			ProtocolMinor:        tmp.ProtocolVersion.Minor,
			MinPoolCost:          tmp.MinPoolCost,
			AdaPerUtxoByte:       tmp.AdaPerUtxoByte,
			CostModels:           tmp.CostModels,
			ExecutionCosts:       tmp.ExecutionCosts,
			MaxTxExUnits:         tmp.MaxTxExUnits,
			MaxBlockExUnits:      tmp.MaxBlockExUnits,
			MaxValueSize:         tmp.MaxValueSize,
			CollateralPercentage: tmp.CollateralPercentage,
			MaxCollateralInputs:  tmp.MaxCollateralInputs,
		}
	case babbagePParamsItemsLegacy:
		// The exported fields are in the legacy order.
		type tBabbageProtocolParameters BabbageProtocolParameters
		var tmp tBabbageProtocolParameters
		if _, err := cbor.Decode(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"BabbageProtocolParameters.UnmarshalCBOR: decode tBabbageProtocolParameters: %w",
				err,
			)
		}
		*p = BabbageProtocolParameters(tmp)
	default:
		return fmt.Errorf(
			"BabbageProtocolParameters.UnmarshalCBOR: expected %d or %d items, got %d",
			babbagePParamsItems,
			babbagePParamsItemsLegacy,
			count,
		)
	}
	return nil
}

// KeyDepositAmount returns the key deposit as a *big.Int
func (p *BabbageProtocolParameters) KeyDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.KeyDeposit))
}

// PoolDepositAmount returns the pool deposit as a *big.Int
func (p *BabbageProtocolParameters) PoolDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.PoolDeposit))
}

// MinPoolCostAmount returns the minimum pool cost as a *big.Int
func (p *BabbageProtocolParameters) MinPoolCostAmount() *big.Int {
	return new(big.Int).SetUint64(p.MinPoolCost)
}

// AdaPerUtxoByteAmount returns the ADA per UTxO byte as a *big.Int
func (p *BabbageProtocolParameters) AdaPerUtxoByteAmount() *big.Int {
	return new(big.Int).SetUint64(p.AdaPerUtxoByte)
}

func (p *BabbageProtocolParameters) Update(
	paramUpdate *BabbageProtocolParameterUpdate,
) {
	if paramUpdate.MinFeeA != nil {
		p.MinFeeA = *paramUpdate.MinFeeA
	}
	if paramUpdate.MinFeeB != nil {
		p.MinFeeB = *paramUpdate.MinFeeB
	}
	if paramUpdate.MaxBlockBodySize != nil {
		p.MaxBlockBodySize = *paramUpdate.MaxBlockBodySize
	}
	if paramUpdate.MaxTxSize != nil {
		p.MaxTxSize = *paramUpdate.MaxTxSize
	}
	if paramUpdate.MaxBlockHeaderSize != nil {
		p.MaxBlockHeaderSize = *paramUpdate.MaxBlockHeaderSize
	}
	if paramUpdate.KeyDeposit != nil {
		p.KeyDeposit = *paramUpdate.KeyDeposit
	}
	if paramUpdate.PoolDeposit != nil {
		p.PoolDeposit = *paramUpdate.PoolDeposit
	}
	if paramUpdate.MaxEpoch != nil {
		p.MaxEpoch = *paramUpdate.MaxEpoch
	}
	if paramUpdate.NOpt != nil {
		p.NOpt = *paramUpdate.NOpt
	}
	if paramUpdate.A0 != nil {
		p.A0 = paramUpdate.A0
	}
	if paramUpdate.Rho != nil {
		p.Rho = paramUpdate.Rho
	}
	if paramUpdate.Tau != nil {
		p.Tau = paramUpdate.Tau
	}
	if paramUpdate.ProtocolVersion != nil {
		p.ProtocolMajor = paramUpdate.ProtocolVersion.Major
		p.ProtocolMinor = paramUpdate.ProtocolVersion.Minor
	}
	if paramUpdate.MinPoolCost != nil {
		p.MinPoolCost = *paramUpdate.MinPoolCost
	}
	if paramUpdate.AdaPerUtxoByte != nil {
		p.AdaPerUtxoByte = *paramUpdate.AdaPerUtxoByte
	}
	if paramUpdate.CostModels != nil {
		if p.CostModels == nil {
			p.CostModels = make(map[uint][]int64)
		}
		maps.Copy(p.CostModels, common.CloneCostModels(paramUpdate.CostModels))
	}
	if paramUpdate.ExecutionCosts != nil {
		p.ExecutionCosts = *paramUpdate.ExecutionCosts
	}
	if paramUpdate.MaxTxExUnits != nil {
		p.MaxTxExUnits = *paramUpdate.MaxTxExUnits
	}
	if paramUpdate.MaxBlockExUnits != nil {
		p.MaxBlockExUnits = *paramUpdate.MaxBlockExUnits
	}
	if paramUpdate.MaxValueSize != nil {
		p.MaxValueSize = *paramUpdate.MaxValueSize
	}
	if paramUpdate.CollateralPercentage != nil {
		p.CollateralPercentage = *paramUpdate.CollateralPercentage
	}
	if paramUpdate.MaxCollateralInputs != nil {
		p.MaxCollateralInputs = *paramUpdate.MaxCollateralInputs
	}
}

type BabbageProtocolParameterUpdate struct {
	cbor.DecodeStoreCbor
	MinFeeA              *uint                                     `cbor:"0,keyasint"`
	MinFeeB              *uint                                     `cbor:"1,keyasint"`
	MaxBlockBodySize     *uint                                     `cbor:"2,keyasint"`
	MaxTxSize            *uint                                     `cbor:"3,keyasint"`
	MaxBlockHeaderSize   *uint                                     `cbor:"4,keyasint"`
	KeyDeposit           *uint                                     `cbor:"5,keyasint"`
	PoolDeposit          *uint                                     `cbor:"6,keyasint"`
	MaxEpoch             *uint                                     `cbor:"7,keyasint"`
	NOpt                 *uint                                     `cbor:"8,keyasint"`
	A0                   *cbor.Rat                                 `cbor:"9,keyasint"`
	Rho                  *cbor.Rat                                 `cbor:"10,keyasint"`
	Tau                  *cbor.Rat                                 `cbor:"11,keyasint"`
	ProtocolVersion      *common.ProtocolParametersProtocolVersion `cbor:"14,keyasint"`
	MinPoolCost          *uint64                                   `cbor:"16,keyasint"`
	AdaPerUtxoByte       *uint64                                   `cbor:"17,keyasint"`
	CostModels           map[uint][]int64                          `cbor:"18,keyasint"`
	ExecutionCosts       *common.ExUnitPrice                       `cbor:"19,keyasint"`
	MaxTxExUnits         *common.ExUnits                           `cbor:"20,keyasint"`
	MaxBlockExUnits      *common.ExUnits                           `cbor:"21,keyasint"`
	MaxValueSize         *uint                                     `cbor:"22,keyasint"`
	CollateralPercentage *uint                                     `cbor:"23,keyasint"`
	MaxCollateralInputs  *uint                                     `cbor:"24,keyasint"`
}

func (BabbageProtocolParameterUpdate) IsProtocolParameterUpdate() {}

func (u BabbageProtocolParameterUpdate) ProtocolParameterUpdateCostModels() map[uint][]int64 {
	return u.CostModels
}

func (u BabbageProtocolParameterUpdate) ProtocolParameterVersionUpdate() *common.ProtocolParametersProtocolVersion {
	return u.ProtocolVersion
}

func (u BabbageProtocolParameterUpdate) ValidateProtocolParameterUpdateVersion(
	currentVersion common.ProtocolParametersProtocolVersion,
) error {
	v1Count, _ := alonzo.PlutusCostModelParameterCount(alonzo.PlutusV1Key)
	v2Count, _ := alonzo.PlutusCostModelParameterCount(alonzo.PlutusV2Key)
	return common.ValidateClassicCostModelUpdate(
		u.CostModels,
		currentVersion.Major,
		map[uint]int{
			alonzo.PlutusV1Key: v1Count,
			alonzo.PlutusV2Key: v2Count,
		},
	)
}

// MarshalCBOR returns the stored CBOR of a decoded update verbatim. Otherwise
// it encodes the update as a map, writing CostModels with the cardano-ledger
// list and map length rules (see common.EncodeCostModels).
func (u BabbageProtocolParameterUpdate) MarshalCBOR() ([]byte, error) {
	if raw := u.Cbor(); raw != nil {
		return raw, nil
	}
	type tBabbageProtocolParameterUpdate BabbageProtocolParameterUpdate
	encoded, err := cbor.Encode(tBabbageProtocolParameterUpdate(u))
	if err != nil || u.CostModels == nil {
		if err != nil {
			err = fmt.Errorf(
				"BabbageProtocolParameterUpdate.MarshalCBOR: encode tBabbageProtocolParameterUpdate: %w",
				err,
			)
		}
		return encoded, err
	}
	return common.ReplaceCostModelsMapItem(encoded, 18, u.CostModels)
}

func (u *BabbageProtocolParameterUpdate) UnmarshalCBOR(cborData []byte) error {
	if _, err := common.ValidateProtocolParameterUpdateDomains(
		cborData,
		common.ProtocolParameterUpdateEraBabbage,
	); err != nil {
		return fmt.Errorf(
			"BabbageProtocolParameterUpdate.UnmarshalCBOR: common validate protocol parameter update domains: %w",
			err,
		)
	}
	type tBabbageProtocolParameterUpdate BabbageProtocolParameterUpdate
	var tmp tBabbageProtocolParameterUpdate
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"BabbageProtocolParameterUpdate.UnmarshalCBOR: decode tBabbageProtocolParameterUpdate: %w",
			err,
		)
	}
	*u = BabbageProtocolParameterUpdate(tmp)
	u.SetCbor(cborData)
	return nil
}

// ratOutOfRange reports whether r's numerator or denominator cannot be
// represented in utxorpc.RationalNumber's int32/uint32 fields. Compares the
// underlying *big.Int values directly against the bounds, not via Int64()
// first: Int64() is undefined for a value that does not fit in int64 at all
// (silently wraps rather than erroring, per math/big's own documentation),
// so a value far outside range (e.g. 2^64+1) could pass an
// Int64()-based comparison completely undetected (blinklabs-io/gouroboros#2296,
// porting the fix from conway.ratOutOfRange).
// r itself must be non-nil; every caller already guards that separately
// (e.g. "p.A0 == nil ||", short-circuiting before this runs).
func ratOutOfRange(r *big.Rat) bool {
	return r.Num().Cmp(big.NewInt(math.MinInt32)) < 0 ||
		r.Num().Cmp(big.NewInt(math.MaxInt32)) > 0 ||
		r.Denom().Sign() < 0 ||
		r.Denom().Cmp(new(big.Int).SetUint64(math.MaxUint32)) > 0
}

func (p *BabbageProtocolParameters) UtxorpcV1Alpha() (*utxorpc.PParams, error) {
	// sanity check
	//
	// Checks the embedded *big.Rat for nil separately from the *cbor.Rat
	// pointer itself: a non-nil *cbor.Rat with a nil embedded Rat must be
	// rejected as invalid rather than reaching ratOutOfRange's Num()/Denom()
	// calls, which require their receiver to be non-nil
	// (blinklabs-io/gouroboros#2296, porting the fix from conway.Utxorpc).
	if p.A0 == nil || p.A0.Rat == nil || ratOutOfRange(p.A0.Rat) {
		return nil, errors.New("invalid A0 rational number values")
	}
	if p.Rho == nil || p.Rho.Rat == nil || ratOutOfRange(p.Rho.Rat) {
		return nil, errors.New("invalid Rho rational number values")
	}
	if p.Tau == nil || p.Tau.Rat == nil || ratOutOfRange(p.Tau.Rat) {
		return nil, errors.New("invalid Tau rational number values")
	}
	if p.ExecutionCosts.MemPrice == nil ||
		p.ExecutionCosts.MemPrice.Rat == nil ||
		ratOutOfRange(p.ExecutionCosts.MemPrice.Rat) {
		return nil, errors.New("invalid memory price rational number values")
	}
	if p.ExecutionCosts.StepPrice == nil ||
		p.ExecutionCosts.StepPrice.Rat == nil ||
		ratOutOfRange(p.ExecutionCosts.StepPrice.Rat) {
		return nil, errors.New("invalid step price rational number values")
	}
	if p.MaxTxExUnits.Memory < 0 || p.MaxTxExUnits.Steps < 0 ||
		p.MaxBlockExUnits.Memory < 0 || p.MaxBlockExUnits.Steps < 0 {
		return nil, errors.New("invalid execution unit values")
	}
	// #nosec G115
	return &utxorpc.PParams{
		CoinsPerUtxoByte:         common.ToUtxorpcBigInt(p.AdaPerUtxoByte),
		MaxTxSize:                uint64(p.MaxTxSize),
		MinFeeCoefficient:        common.ToUtxorpcBigInt(uint64(p.MinFeeA)),
		MinFeeConstant:           common.ToUtxorpcBigInt(uint64(p.MinFeeB)),
		MaxBlockBodySize:         uint64(p.MaxBlockBodySize),
		MaxBlockHeaderSize:       uint64(p.MaxBlockHeaderSize),
		StakeKeyDeposit:          common.ToUtxorpcBigInt(uint64(p.KeyDeposit)),
		PoolDeposit:              common.ToUtxorpcBigInt(uint64(p.PoolDeposit)),
		MinPoolCost:              common.ToUtxorpcBigInt(p.MinPoolCost),
		PoolRetirementEpochBound: uint64(p.MaxEpoch),
		DesiredNumberOfPools:     uint64(p.NOpt),
		PoolInfluence: &utxorpc.RationalNumber{
			Numerator:   int32(p.A0.Num().Int64()),
			Denominator: uint32(p.A0.Denom().Int64()),
		},
		MonetaryExpansion: &utxorpc.RationalNumber{
			Numerator:   int32(p.Rho.Num().Int64()),
			Denominator: uint32(p.Rho.Denom().Int64()),
		},
		TreasuryExpansion: &utxorpc.RationalNumber{
			Numerator:   int32(p.Tau.Num().Int64()),
			Denominator: uint32(p.Tau.Denom().Int64()),
		},
		ProtocolVersion: &utxorpc.ProtocolVersion{
			Major: uint32(p.ProtocolMajor),
			Minor: uint32(p.ProtocolMinor),
		},
		MaxValueSize:         uint64(p.MaxValueSize),
		CollateralPercentage: uint64(p.CollateralPercentage),
		MaxCollateralInputs:  uint64(p.MaxCollateralInputs),
		CostModels: common.ConvertToUtxorpcCardanoCostModels(
			p.CostModels,
		),
		Prices: &utxorpc.ExPrices{
			Memory: &utxorpc.RationalNumber{
				Numerator:   int32(p.ExecutionCosts.MemPrice.Num().Int64()),
				Denominator: uint32(p.ExecutionCosts.MemPrice.Denom().Int64()),
			},
			Steps: &utxorpc.RationalNumber{
				Numerator:   int32(p.ExecutionCosts.StepPrice.Num().Int64()),
				Denominator: uint32(p.ExecutionCosts.StepPrice.Denom().Int64()),
			},
		},
		MaxExecutionUnitsPerTransaction: &utxorpc.ExUnits{
			Memory: uint64(p.MaxTxExUnits.Memory),
			Steps:  uint64(p.MaxTxExUnits.Steps),
		},
		MaxExecutionUnitsPerBlock: &utxorpc.ExUnits{
			Memory: uint64(p.MaxBlockExUnits.Memory),
			Steps:  uint64(p.MaxBlockExUnits.Steps),
		},
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (p *BabbageProtocolParameters) Utxorpc() (*utxorpc.PParams, error) {
	return p.UtxorpcV1Alpha()
}

// UpgradePParams derives the Babbage protocol parameters from the preceding
// Alonzo ones. Alonzo's key 17 is a price per 8-byte word, so it is divided by
// 8 here to become Babbage's per-byte price rather than carried across
// unchanged.
//
// Reference: coinsPerUTxOWordToCoinsPerUTxOByte in
// eras/babbage/impl/src/Cardano/Ledger/Babbage/PParams.hs.
func UpgradePParams(
	prevPParams alonzo.AlonzoProtocolParameters,
) BabbageProtocolParameters {
	ret := BabbageProtocolParameters{
		MinFeeA:              prevPParams.MinFeeA,
		MinFeeB:              prevPParams.MinFeeB,
		MaxBlockBodySize:     prevPParams.MaxBlockBodySize,
		MaxTxSize:            prevPParams.MaxTxSize,
		MaxBlockHeaderSize:   prevPParams.MaxBlockHeaderSize,
		KeyDeposit:           prevPParams.KeyDeposit,
		PoolDeposit:          prevPParams.PoolDeposit,
		MaxEpoch:             prevPParams.MaxEpoch,
		NOpt:                 prevPParams.NOpt,
		A0:                   prevPParams.A0,
		Rho:                  prevPParams.Rho,
		Tau:                  prevPParams.Tau,
		ProtocolMajor:        prevPParams.ProtocolMajor,
		ProtocolMinor:        prevPParams.ProtocolMinor,
		MinPoolCost:          prevPParams.MinPoolCost,
		AdaPerUtxoByte:       prevPParams.AdaPerUtxoByte / 8,
		CostModels:           common.CloneCostModels(prevPParams.CostModels),
		ExecutionCosts:       prevPParams.ExecutionCosts,
		MaxTxExUnits:         prevPParams.MaxTxExUnits,
		MaxBlockExUnits:      prevPParams.MaxBlockExUnits,
		MaxValueSize:         prevPParams.MaxValueSize,
		CollateralPercentage: prevPParams.CollateralPercentage,
		MaxCollateralInputs:  prevPParams.MaxCollateralInputs,
	}
	return ret
}

// ProtocolMajorVersion returns the active major protocol version.
func (p *BabbageProtocolParameters) ProtocolMajorVersion() uint {
	return p.ProtocolMajor
}

func (p *BabbageProtocolParameters) ProtocolParametersProtocolVersion() common.ProtocolParametersProtocolVersion {
	return common.ProtocolParametersProtocolVersion{
		Major: p.ProtocolMajor,
		Minor: p.ProtocolMinor,
	}
}

// MinPoolCostValue returns the minPoolCost protocol parameter.
func (p *BabbageProtocolParameters) MinPoolCostValue() uint64 {
	return p.MinPoolCost
}

// PoolRetirementMaxEpoch returns the eMax protocol parameter.
func (p *BabbageProtocolParameters) PoolRetirementMaxEpoch() uint64 {
	return uint64(p.MaxEpoch)
}
