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

package mary

import (
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

type MaryProtocolParameters struct {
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

// Item counts of the encoded MaryProtocolParameters array. The reference
// layout nests the protocol version as [major, minor]. The legacy layout, which
// earlier releases wrote, has the two numbers as separate items.
const (
	maryPParamsItems       = 17
	maryPParamsItemsLegacy = 18
)

// maryPParamsCbor is the reference layout of MaryProtocolParameters,
// in the order of eraPParams in
// eras/shelley/impl/src/Cardano/Ledger/Shelley/PParams.hs.
type maryPParamsCbor struct {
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
func (p MaryProtocolParameters) MarshalCBOR() ([]byte, error) {
	encoded, err := cbor.Encode(maryPParamsCbor{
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
			"MaryProtocolParameters.MarshalCBOR: encode maryPParamsCbor: %w",
			err,
		)
	}
	return encoded, nil
}

// UnmarshalCBOR decodes the parameters from the reference layout, or from the
// legacy one so that parameters stored by earlier releases stay readable. The
// item count tells the two apart.
func (p *MaryProtocolParameters) UnmarshalCBOR(cborData []byte) error {
	count, err := cbor.ListLength(cborData)
	if err != nil {
		return fmt.Errorf(
			"MaryProtocolParameters.UnmarshalCBOR: cbor list length: %w",
			err,
		)
	}
	switch count {
	case maryPParamsItems:
		var tmp maryPParamsCbor
		if _, err := cbor.Decode(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"MaryProtocolParameters.UnmarshalCBOR: decode maryPParamsCbor: %w",
				err,
			)
		}
		*p = MaryProtocolParameters{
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
	case maryPParamsItemsLegacy:
		// The exported fields are in the legacy order.
		type tMaryProtocolParameters MaryProtocolParameters
		var tmp tMaryProtocolParameters
		if _, err := cbor.Decode(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"MaryProtocolParameters.UnmarshalCBOR: decode tMaryProtocolParameters: %w",
				err,
			)
		}
		*p = MaryProtocolParameters(tmp)
	default:
		return fmt.Errorf(
			"MaryProtocolParameters.UnmarshalCBOR: expected %d or %d items, got %d",
			maryPParamsItems,
			maryPParamsItemsLegacy,
			count,
		)
	}
	return nil
}

// KeyDepositAmount returns the key deposit as a *big.Int
func (p *MaryProtocolParameters) KeyDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.KeyDeposit))
}

// PoolDepositAmount returns the pool deposit as a *big.Int
func (p *MaryProtocolParameters) PoolDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.PoolDeposit))
}

// MinUtxoValueAmount returns the minimum UTxO value as a *big.Int
func (p *MaryProtocolParameters) MinUtxoValueAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.MinUtxoValue))
}

// MinPoolCostAmount returns the minimum pool cost as a *big.Int
func (p *MaryProtocolParameters) MinPoolCostAmount() *big.Int {
	return new(big.Int).SetUint64(p.MinPoolCost)
}

func (p *MaryProtocolParameters) Update(
	paramUpdate *MaryProtocolParameterUpdate,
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
		p.A0 = &cbor.Rat{Rat: new(big.Rat).Set(paramUpdate.A0.Rat)}
	}
	if paramUpdate.Rho != nil {
		p.Rho = &cbor.Rat{Rat: new(big.Rat).Set(paramUpdate.Rho.Rat)}
	}
	if paramUpdate.Tau != nil {
		p.Tau = &cbor.Rat{Rat: new(big.Rat).Set(paramUpdate.Tau.Rat)}
	}
	if paramUpdate.Decentralization != nil {
		p.Decentralization = &cbor.Rat{
			Rat: new(big.Rat).Set(paramUpdate.Decentralization.Rat),
		}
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

type MaryProtocolParameterUpdate struct {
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

func (MaryProtocolParameterUpdate) IsProtocolParameterUpdate() {}

func (u MaryProtocolParameterUpdate) ProtocolParameterVersionUpdate() *common.ProtocolParametersProtocolVersion {
	return u.ProtocolVersion
}

func (u *MaryProtocolParameterUpdate) UnmarshalCBOR(cborData []byte) error {
	if _, err := common.ValidateProtocolParameterUpdateDomains(
		cborData,
		common.ProtocolParameterUpdateEraMary,
	); err != nil {
		return fmt.Errorf(
			"MaryProtocolParameterUpdate.UnmarshalCBOR: common validate protocol parameter update domains: %w",
			err,
		)
	}
	type tMaryProtocolParameterUpdate MaryProtocolParameterUpdate
	var tmp tMaryProtocolParameterUpdate
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"MaryProtocolParameterUpdate.UnmarshalCBOR: decode tMaryProtocolParameterUpdate: %w",
			err,
		)
	}
	*u = MaryProtocolParameterUpdate(tmp)
	u.SetCbor(cborData)
	return nil
}

func (p *MaryProtocolParameterUpdate) MarshalCBOR() ([]byte, error) {
	// Return the stored CBOR if available
	if p.Cbor() != nil {
		return p.Cbor(), nil
	}
	// Otherwise, encode the fields
	type tMaryProtocolParameterUpdate MaryProtocolParameterUpdate
	return cbor.Encode((*tMaryProtocolParameterUpdate)(p))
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

func (p *MaryProtocolParameters) UtxorpcV1Alpha() (*utxorpc.PParams, error) {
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
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (p *MaryProtocolParameters) Utxorpc() (*utxorpc.PParams, error) {
	return p.UtxorpcV1Alpha()
}

func UpgradePParams(
	prevPParams shelley.ShelleyProtocolParameters,
) MaryProtocolParameters {
	return MaryProtocolParameters{
		MinFeeA:            prevPParams.MinFeeA,
		MinFeeB:            prevPParams.MinFeeB,
		MaxBlockBodySize:   prevPParams.MaxBlockBodySize,
		MaxTxSize:          prevPParams.MaxTxSize,
		MaxBlockHeaderSize: prevPParams.MaxBlockHeaderSize,
		KeyDeposit:         prevPParams.KeyDeposit,
		PoolDeposit:        prevPParams.PoolDeposit,
		MaxEpoch:           prevPParams.MaxEpoch,
		NOpt:               prevPParams.NOpt,
		A0:                 prevPParams.A0,
		Rho:                prevPParams.Rho,
		Tau:                prevPParams.Tau,
		Decentralization:   prevPParams.Decentralization,
		ExtraEntropy:       prevPParams.ExtraEntropy,
		ProtocolMajor:      prevPParams.ProtocolMajor,
		ProtocolMinor:      prevPParams.ProtocolMinor,
		MinUtxoValue:       prevPParams.MinUtxoValue,
		MinPoolCost:        prevPParams.MinPoolCost,
	}
}

// ProtocolMajorVersion returns the active major protocol version.
func (p *MaryProtocolParameters) ProtocolMajorVersion() uint {
	return p.ProtocolMajor
}

func (p *MaryProtocolParameters) ProtocolParametersProtocolVersion() common.ProtocolParametersProtocolVersion {
	return common.ProtocolParametersProtocolVersion{
		Major: p.ProtocolMajor,
		Minor: p.ProtocolMinor,
	}
}

// MinPoolCostValue returns the minPoolCost protocol parameter.
func (p *MaryProtocolParameters) MinPoolCostValue() uint64 {
	return p.MinPoolCost
}

// PoolRetirementMaxEpoch returns the eMax protocol parameter.
func (p *MaryProtocolParameters) PoolRetirementMaxEpoch() uint64 {
	return uint64(p.MaxEpoch)
}
