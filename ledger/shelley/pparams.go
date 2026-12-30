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

package shelley

import (
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

type ShelleyProtocolParameters struct {
	cbor.StructAsArray
	MinFeeA            uint
	MinFeeB            uint
	MaxBlockBodySize   uint
	MaxTxSize          uint
	MaxBlockHeaderSize uint
	KeyDeposit         uint
	PoolDeposit        uint
	MaxEpoch           uint
	NOpt               uint
	A0                 *cbor.Rat
	Rho                *cbor.Rat
	Tau                *cbor.Rat
	Decentralization   *cbor.Rat
	ExtraEntropy       common.Nonce
	ProtocolMajor      uint
	ProtocolMinor      uint
	MinUtxoValue       uint
	MinPoolCost        uint64
}

// Item counts of the encoded ShelleyProtocolParameters array. The reference
// layout nests the protocol version as [major, minor]. The legacy layout, which
// earlier releases wrote, has the two numbers as separate items.
const (
	shelleyPParamsItems       = 17
	shelleyPParamsItemsLegacy = 18
)

// shelleyPParamsCbor is the reference layout of ShelleyProtocolParameters,
// in the order of eraPParams in
// eras/shelley/impl/src/Cardano/Ledger/Shelley/PParams.hs.
type shelleyPParamsCbor struct {
	cbor.StructAsArray
	MinFeeA            uint
	MinFeeB            uint
	MaxBlockBodySize   uint
	MaxTxSize          uint
	MaxBlockHeaderSize uint
	KeyDeposit         uint
	PoolDeposit        uint
	MaxEpoch           uint
	NOpt               uint
	A0                 *cbor.Rat
	Rho                *cbor.Rat
	Tau                *cbor.Rat
	Decentralization   *cbor.Rat
	ExtraEntropy       common.Nonce
	ProtocolVersion    common.ProtocolParametersProtocolVersion
	MinUtxoValue       uint
	MinPoolCost        uint64
}

// MarshalCBOR encodes the parameters in the reference layout.
func (p ShelleyProtocolParameters) MarshalCBOR() ([]byte, error) {
	encoded, err := cbor.Encode(shelleyPParamsCbor{
		MinFeeA:            p.MinFeeA,
		MinFeeB:            p.MinFeeB,
		MaxBlockBodySize:   p.MaxBlockBodySize,
		MaxTxSize:          p.MaxTxSize,
		MaxBlockHeaderSize: p.MaxBlockHeaderSize,
		KeyDeposit:         p.KeyDeposit,
		PoolDeposit:        p.PoolDeposit,
		MaxEpoch:           p.MaxEpoch,
		NOpt:               p.NOpt,
		A0:                 p.A0,
		Rho:                p.Rho,
		Tau:                p.Tau,
		Decentralization:   p.Decentralization,
		ExtraEntropy:       p.ExtraEntropy,
		ProtocolVersion:    p.ProtocolParametersProtocolVersion(),
		MinUtxoValue:       p.MinUtxoValue,
		MinPoolCost:        p.MinPoolCost,
	})
	if err != nil {
		return nil, fmt.Errorf(
			"ShelleyProtocolParameters.MarshalCBOR: encode shelleyPParamsCbor: %w",
			err,
		)
	}
	return encoded, nil
}

// UnmarshalCBOR decodes the parameters from the reference layout, or from the
// legacy one so that parameters stored by earlier releases stay readable. The
// item count tells the two apart.
func (p *ShelleyProtocolParameters) UnmarshalCBOR(cborData []byte) error {
	count, err := cbor.ListLength(cborData)
	if err != nil {
		return fmt.Errorf(
			"ShelleyProtocolParameters.UnmarshalCBOR: cbor list length: %w",
			err,
		)
	}
	switch count {
	case shelleyPParamsItems:
		var tmp shelleyPParamsCbor
		if _, err := cbor.Decode(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"ShelleyProtocolParameters.UnmarshalCBOR: decode shelleyPParamsCbor: %w",
				err,
			)
		}
		*p = ShelleyProtocolParameters{
			MinFeeA:            tmp.MinFeeA,
			MinFeeB:            tmp.MinFeeB,
			MaxBlockBodySize:   tmp.MaxBlockBodySize,
			MaxTxSize:          tmp.MaxTxSize,
			MaxBlockHeaderSize: tmp.MaxBlockHeaderSize,
			KeyDeposit:         tmp.KeyDeposit,
			PoolDeposit:        tmp.PoolDeposit,
			MaxEpoch:           tmp.MaxEpoch,
			NOpt:               tmp.NOpt,
			A0:                 tmp.A0,
			Rho:                tmp.Rho,
			Tau:                tmp.Tau,
			Decentralization:   tmp.Decentralization,
			ExtraEntropy:       tmp.ExtraEntropy,
			ProtocolMajor:      tmp.ProtocolVersion.Major,
			ProtocolMinor:      tmp.ProtocolVersion.Minor,
			MinUtxoValue:       tmp.MinUtxoValue,
			MinPoolCost:        tmp.MinPoolCost,
		}
	case shelleyPParamsItemsLegacy:
		// The exported fields are in the legacy order.
		type tShelleyProtocolParameters ShelleyProtocolParameters
		var tmp tShelleyProtocolParameters
		if _, err := cbor.Decode(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"ShelleyProtocolParameters.UnmarshalCBOR: decode tShelleyProtocolParameters: %w",
				err,
			)
		}
		*p = ShelleyProtocolParameters(tmp)
	default:
		return fmt.Errorf(
			"ShelleyProtocolParameters.UnmarshalCBOR: expected %d or %d items, got %d",
			shelleyPParamsItems,
			shelleyPParamsItemsLegacy,
			count,
		)
	}
	return nil
}

// KeyDepositAmount returns the key deposit as a *big.Int
func (p *ShelleyProtocolParameters) KeyDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.KeyDeposit))
}

// PoolDepositAmount returns the pool deposit as a *big.Int
func (p *ShelleyProtocolParameters) PoolDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.PoolDeposit))
}

// MinUtxoValueAmount returns the minimum UTxO value as a *big.Int
func (p *ShelleyProtocolParameters) MinUtxoValueAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.MinUtxoValue))
}

func (p *ShelleyProtocolParameters) Update(
	paramUpdate *ShelleyProtocolParameterUpdate,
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
	if paramUpdate.Decentralization != nil {
		p.Decentralization = paramUpdate.Decentralization
	}
	if paramUpdate.ProtocolVersion != nil {
		p.ProtocolMajor = paramUpdate.ProtocolVersion.Major
		p.ProtocolMinor = paramUpdate.ProtocolVersion.Minor
	}
	if paramUpdate.ExtraEntropy != nil {
		p.ExtraEntropy = *paramUpdate.ExtraEntropy
	}
	if paramUpdate.MinUtxoValue != nil {
		p.MinUtxoValue = *paramUpdate.MinUtxoValue
	}
	if paramUpdate.MinPoolCost != nil {
		p.MinPoolCost = *paramUpdate.MinPoolCost
	}
}

func (p *ShelleyProtocolParameters) UpdateFromGenesis(
	genesis *ShelleyGenesis,
) error {
	if genesis == nil {
		return nil
	}
	genesisParams := genesis.ProtocolParameters
	p.MinFeeA = genesisParams.MinFeeA
	p.MinFeeB = genesisParams.MinFeeB
	p.MaxBlockBodySize = genesisParams.MaxBlockBodySize
	p.MaxTxSize = genesisParams.MaxTxSize
	p.MaxBlockHeaderSize = genesisParams.MaxBlockHeaderSize
	p.KeyDeposit = genesisParams.KeyDeposit
	p.PoolDeposit = genesisParams.PoolDeposit
	p.MaxEpoch = genesisParams.MaxEpoch
	p.NOpt = genesisParams.NOpt
	if genesisParams.A0 != nil {
		p.A0 = &cbor.Rat{Rat: new(big.Rat).Set(genesisParams.A0.Rat)}
	}
	if genesisParams.Rho != nil {
		p.Rho = &cbor.Rat{Rat: new(big.Rat).Set(genesisParams.Rho.Rat)}
	}
	if genesisParams.Tau != nil {
		p.Tau = &cbor.Rat{Rat: new(big.Rat).Set(genesisParams.Tau.Rat)}
	}
	if genesisParams.Decentralization != nil {
		p.Decentralization = &cbor.Rat{
			Rat: new(big.Rat).Set(genesisParams.Decentralization.Rat),
		}
	}
	p.ExtraEntropy = genesisParams.ExtraEntropy
	p.ProtocolMajor = genesisParams.ProtocolVersion.Major
	p.ProtocolMinor = genesisParams.ProtocolVersion.Minor
	p.MinUtxoValue = genesisParams.MinUtxoValue
	p.MinPoolCost = uint64(genesisParams.MinPoolCost)
	return nil
}

type ShelleyProtocolParameterUpdate struct {
	cbor.DecodeStoreCbor
	MinFeeA            *uint                                     `cbor:"0,keyasint"`
	MinFeeB            *uint                                     `cbor:"1,keyasint"`
	MaxBlockBodySize   *uint                                     `cbor:"2,keyasint"`
	MaxTxSize          *uint                                     `cbor:"3,keyasint"`
	MaxBlockHeaderSize *uint                                     `cbor:"4,keyasint"`
	KeyDeposit         *uint                                     `cbor:"5,keyasint"`
	PoolDeposit        *uint                                     `cbor:"6,keyasint"`
	MaxEpoch           *uint                                     `cbor:"7,keyasint"`
	NOpt               *uint                                     `cbor:"8,keyasint"`
	A0                 *cbor.Rat                                 `cbor:"9,keyasint"`
	Rho                *cbor.Rat                                 `cbor:"10,keyasint"`
	Tau                *cbor.Rat                                 `cbor:"11,keyasint"`
	Decentralization   *cbor.Rat                                 `cbor:"12,keyasint"`
	ExtraEntropy       *common.Nonce                             `cbor:"13,keyasint"`
	ProtocolVersion    *common.ProtocolParametersProtocolVersion `cbor:"14,keyasint"`
	MinUtxoValue       *uint                                     `cbor:"15,keyasint"`
	MinPoolCost        *uint64                                   `cbor:"16,keyasint"`
}

func (ShelleyProtocolParameterUpdate) IsProtocolParameterUpdate() {}

func (u ShelleyProtocolParameterUpdate) ProtocolParameterVersionUpdate() *common.ProtocolParametersProtocolVersion {
	return u.ProtocolVersion
}

func (u *ShelleyProtocolParameterUpdate) UnmarshalCBOR(cborData []byte) error {
	if _, err := common.ValidateProtocolParameterUpdateDomains(
		cborData,
		common.ProtocolParameterUpdateEraShelley,
	); err != nil {
		return fmt.Errorf(
			"ShelleyProtocolParameterUpdate.UnmarshalCBOR: common validate protocol parameter update domains: %w",
			err,
		)
	}
	type tShelleyProtocolParameterUpdate ShelleyProtocolParameterUpdate
	var tmp tShelleyProtocolParameterUpdate
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ShelleyProtocolParameterUpdate.UnmarshalCBOR: decode tShelleyProtocolParameterUpdate: %w",
			err,
		)
	}
	*u = ShelleyProtocolParameterUpdate(tmp)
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

func (p *ShelleyProtocolParameters) UtxorpcV1Alpha() (*utxorpc.PParams, error) {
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
	// #nosec G115
	return &utxorpc.PParams{
		MaxTxSize:                uint64(p.MaxTxSize),
		MinFeeCoefficient:        common.ToUtxorpcBigInt(uint64(p.MinFeeA)),
		MinFeeConstant:           common.ToUtxorpcBigInt(uint64(p.MinFeeB)),
		MaxBlockBodySize:         uint64(p.MaxBlockBodySize),
		MaxBlockHeaderSize:       uint64(p.MaxBlockHeaderSize),
		StakeKeyDeposit:          common.ToUtxorpcBigInt(uint64(p.KeyDeposit)),
		PoolDeposit:              common.ToUtxorpcBigInt(uint64(p.PoolDeposit)),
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
		MinPoolCost: common.ToUtxorpcBigInt(p.MinPoolCost),
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (p *ShelleyProtocolParameters) Utxorpc() (*utxorpc.PParams, error) {
	return p.UtxorpcV1Alpha()
}

func UpgradePParams(prevPParams any) ShelleyProtocolParameters {
	// No upgrade from Byron
	return ShelleyProtocolParameters{}
}

// ProtocolMajorVersion returns the active major protocol version.
func (p *ShelleyProtocolParameters) ProtocolMajorVersion() uint {
	return p.ProtocolMajor
}

func (p *ShelleyProtocolParameters) ProtocolParametersProtocolVersion() common.ProtocolParametersProtocolVersion {
	return common.ProtocolParametersProtocolVersion{
		Major: p.ProtocolMajor,
		Minor: p.ProtocolMinor,
	}
}

// MinPoolCostValue returns the minPoolCost protocol parameter.
//
// minPoolCost is a Shelley-era protocol parameter: ppMinPoolCost, listed in
// shelleyPParams and carrying PParamUpdate key 16, in
// eras/shelley/impl/src/Cardano/Ledger/Shelley/PParams.hs. It is read by
// poolTransition's StakePoolCostTooLowPOOL check.
func (p *ShelleyProtocolParameters) MinPoolCostValue() uint64 {
	return p.MinPoolCost
}

// PoolRetirementMaxEpoch returns the eMax protocol parameter.
func (p *ShelleyProtocolParameters) PoolRetirementMaxEpoch() uint64 {
	return uint64(p.MaxEpoch)
}
