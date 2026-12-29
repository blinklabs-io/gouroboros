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

package conway

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

type ConwayProtocolParameters struct {
	cbor.StructAsArray
	MinFeeA                    uint
	MinFeeB                    uint
	MaxBlockBodySize           uint
	MaxTxSize                  uint
	MaxBlockHeaderSize         uint
	KeyDeposit                 uint
	PoolDeposit                uint
	MaxEpoch                   uint
	NOpt                       uint
	A0                         *cbor.Rat
	Rho                        *cbor.Rat
	Tau                        *cbor.Rat
	ProtocolVersion            common.ProtocolParametersProtocolVersion
	MinPoolCost                uint64
	AdaPerUtxoByte             uint64
	CostModels                 map[uint][]int64
	ExecutionCosts             common.ExUnitPrice
	MaxTxExUnits               common.ExUnits
	MaxBlockExUnits            common.ExUnits
	MaxValueSize               uint
	CollateralPercentage       uint
	MaxCollateralInputs        uint
	PoolVotingThresholds       PoolVotingThresholds
	DRepVotingThresholds       DRepVotingThresholds
	MinCommitteeSize           uint
	CommitteeTermLimit         uint64
	GovActionValidityPeriod    uint64
	GovActionDeposit           uint64
	DRepDeposit                uint64
	DRepInactivityPeriod       uint64
	MinFeeRefScriptCostPerByte *cbor.Rat
}

// conwayCostModelsIndex is the position of CostModels in the encoded
// ConwayProtocolParameters array.
const conwayCostModelsIndex = 15

// MarshalCBOR encodes the parameters as an array, writing CostModels with the
// cardano-ledger list and map length rules (see common.EncodeCostModels).
func (p ConwayProtocolParameters) MarshalCBOR() ([]byte, error) {
	type tConwayProtocolParameters ConwayProtocolParameters
	encoded, err := cbor.Encode(tConwayProtocolParameters(p))
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameters.MarshalCBOR: encode tConwayProtocolParameters: %w",
			err,
		)
	}
	return common.ReplaceCostModelsArrayItem(
		encoded,
		conwayCostModelsIndex,
		p.CostModels,
	)
}

var _ common.CommitteeMaxTermLengthProvider = (*ConwayProtocolParameters)(nil)

// ProtocolMajorVersion returns the active major protocol version.
func (p *ConwayProtocolParameters) ProtocolMajorVersion() uint {
	return p.ProtocolVersion.Major
}

// CommitteeMaxTermLength returns the configured maximum constitutional
// committee term in epochs. A nil receiver represents an unavailable
// parameter, while zero remains a present and enforceable limit.
func (p *ConwayProtocolParameters) CommitteeMaxTermLength() (uint64, bool) {
	if p == nil {
		return 0, false
	}
	return p.CommitteeTermLimit, true
}

// KeyDepositAmount returns the key deposit as a *big.Int
func (p *ConwayProtocolParameters) KeyDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.KeyDeposit))
}

// PoolDepositAmount returns the pool deposit as a *big.Int
func (p *ConwayProtocolParameters) PoolDepositAmount() *big.Int {
	return new(big.Int).SetUint64(uint64(p.PoolDeposit))
}

// MinPoolCostAmount returns the minimum pool cost as a *big.Int
func (p *ConwayProtocolParameters) MinPoolCostAmount() *big.Int {
	return new(big.Int).SetUint64(p.MinPoolCost)
}

// AdaPerUtxoByteAmount returns the ada per utxo byte as a *big.Int
func (p *ConwayProtocolParameters) AdaPerUtxoByteAmount() *big.Int {
	return new(big.Int).SetUint64(p.AdaPerUtxoByte)
}

// GovActionDepositAmount returns the governance action deposit as a *big.Int
func (p *ConwayProtocolParameters) GovActionDepositAmount() *big.Int {
	return new(big.Int).SetUint64(p.GovActionDeposit)
}

// DRepDepositAmount returns the DRep deposit as a *big.Int
func (p *ConwayProtocolParameters) DRepDepositAmount() *big.Int {
	return new(big.Int).SetUint64(p.DRepDeposit)
}

func (p *ConwayProtocolParameters) UtxorpcV1Alpha() (*utxorpc.PParams, error) {
	requiredRational := func(name string, r *cbor.Rat) (*utxorpc.RationalNumber, error) {
		if r == nil || r.Rat == nil {
			return nil, fmt.Errorf("invalid %s rational number values", name)
		}
		ret, err := common.ToUtxorpcRationalNumber(r.Rat)
		if err != nil {
			return nil, fmt.Errorf(
				"invalid %s rational number values: %w",
				name,
				err,
			)
		}
		return ret, nil
	}
	poolInfluence, err := requiredRational("A0", p.A0)
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameters.Utxorpc: required rational: %w",
			err,
		)
	}
	monetaryExpansion, err := requiredRational("Rho", p.Rho)
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameters.Utxorpc: required rational: %w",
			err,
		)
	}
	treasuryExpansion, err := requiredRational("Tau", p.Tau)
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameters.Utxorpc: required rational: %w",
			err,
		)
	}
	memoryPrice, err := requiredRational(
		"memory price",
		p.ExecutionCosts.MemPrice,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameters.Utxorpc: required rational: %w",
			err,
		)
	}
	stepPrice, err := requiredRational("step price", p.ExecutionCosts.StepPrice)
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameters.Utxorpc: required rational: %w",
			err,
		)
	}
	if p.MaxTxExUnits.Memory < 0 || p.MaxTxExUnits.Steps < 0 ||
		p.MaxBlockExUnits.Memory < 0 || p.MaxBlockExUnits.Steps < 0 {
		return nil, errors.New("invalid execution unit values")
	}
	// p.MinCommitteeSize is a uint (64 bits wide on a 64-bit build) decoded
	// straight from CBOR key 27 and assigned unchecked in Update(); the
	// struct literal below narrows it to utxorpc.PParams.MinCommitteeSize's
	// uint32 with a plain conversion. Without this check, a value like
	// 1<<32 silently becomes 0 -- a real, materially different governance
	// parameter turned invisible to any comparison built on this field,
	// the same failure mode every other guard in this function exists to
	// reject rather than let through.
	if uint64(p.MinCommitteeSize) > math.MaxUint32 {
		return nil, errors.New("invalid MinCommitteeSize value")
	}
	// minFeeRefScriptCost, poolVotingThresholds, and drepVotingThresholds are
	// resolved before constructing the reply below so malformed values outside
	// the ledger's Word64 domain fail the whole projection consistently.
	minFeeRefScriptCost, err := ratPtrToUtxorpcRationalNumber(
		p.MinFeeRefScriptCostPerByte,
	)
	if err != nil {
		return nil, fmt.Errorf("invalid MinFeeRefScriptCostPerByte: %w", err)
	}
	poolVotingThresholds, err := poolVotingThresholdsUtxorpc(
		p.PoolVotingThresholds,
	)
	if err != nil {
		return nil, fmt.Errorf("invalid pool voting thresholds: %w", err)
	}
	drepVotingThresholds, err := drepVotingThresholdsUtxorpc(
		p.DRepVotingThresholds,
	)
	if err != nil {
		return nil, fmt.Errorf("invalid drep voting thresholds: %w", err)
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
		PoolInfluence:            poolInfluence,
		MonetaryExpansion:        monetaryExpansion,
		TreasuryExpansion:        treasuryExpansion,
		ProtocolVersion: &utxorpc.ProtocolVersion{
			Major: uint32(p.ProtocolVersion.Major),
			Minor: uint32(p.ProtocolVersion.Minor),
		},
		MaxValueSize:         uint64(p.MaxValueSize),
		CollateralPercentage: uint64(p.CollateralPercentage),
		MaxCollateralInputs:  uint64(p.MaxCollateralInputs),
		CostModels: common.ConvertToUtxorpcCardanoCostModels(
			p.CostModels,
		),
		Prices: &utxorpc.ExPrices{Memory: memoryPrice, Steps: stepPrice},
		MaxExecutionUnitsPerTransaction: &utxorpc.ExUnits{
			Memory: uint64(p.MaxTxExUnits.Memory),
			Steps:  uint64(p.MaxTxExUnits.Steps),
		},
		MaxExecutionUnitsPerBlock: &utxorpc.ExUnits{
			Memory: uint64(p.MaxBlockExUnits.Memory),
			Steps:  uint64(p.MaxBlockExUnits.Steps),
		},
		MinFeeScriptRefCostPerByte:     minFeeRefScriptCost,
		PoolVotingThresholds:           poolVotingThresholds,
		DrepVotingThresholds:           drepVotingThresholds,
		MinCommitteeSize:               uint32(p.MinCommitteeSize),
		CommitteeTermLimit:             p.CommitteeTermLimit,
		GovernanceActionValidityPeriod: p.GovActionValidityPeriod,
		GovernanceActionDeposit: common.ToUtxorpcBigInt(
			p.GovActionDeposit,
		),
		DrepDeposit:          common.ToUtxorpcBigInt(p.DRepDeposit),
		DrepInactivityPeriod: p.DRepInactivityPeriod,
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (p *ConwayProtocolParameters) Utxorpc() (*utxorpc.PParams, error) {
	return p.UtxorpcV1Alpha()
}

// ratToUtxorpcRationalNumber converts a cbor.Rat to a *utxorpc.RationalNumber.
// It returns (nil, nil) when the rational is unset (embedded *big.Rat is
// nil), which happens for a ConwayProtocolParameters value that was never
// populated with this particular threshold (e.g. constructed directly
// rather than decoded from a full on-chain protocol-parameters value or
// genesis).
// Valid ledger Word64 values are preserved exactly when the UTxO-RPC schema
// can carry them and approximated within its bounds otherwise.
func ratToUtxorpcRationalNumber(r cbor.Rat) (*utxorpc.RationalNumber, error) {
	if r.Rat == nil {
		return nil, nil
	}
	return common.ToUtxorpcRationalNumber(r.Rat)
}

// ratPtrToUtxorpcRationalNumber is the nil-safe pointer variant of
// ratToUtxorpcRationalNumber, for the optional *cbor.Rat protocol-parameter
// fields (e.g. MinFeeRefScriptCostPerByte). A non-nil *cbor.Rat whose
// embedded *big.Rat is itself nil is treated the same as an unset field
// (returns (nil, nil), not a panic on the nil embedded value): both mean
// "this ConwayProtocolParameters value was never populated with this
// threshold."
func ratPtrToUtxorpcRationalNumber(
	r *cbor.Rat,
) (*utxorpc.RationalNumber, error) {
	if r == nil {
		return nil, nil
	}
	return ratToUtxorpcRationalNumber(*r)
}

type rationalNumberConverter func(
	*cbor.Rat,
) (*utxorpc.RationalNumber, error)

// poolVotingThresholdsUtxorpc converts PoolVotingThresholds into the flat
// utxorpc.VotingThresholds list. The order matches the field order of this
// repo's own PoolVotingThresholds struct, which in turn matches the named
// utxorpc.PoolVotingThresholds genesis message
// (github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano): MotionNoConfidence,
// CommitteeNormal, CommitteeNoConfidence, HardForkInitiation,
// PpSecurityGroup.
//
// Returns (nil, nil) unless every threshold is populated: utxorpc.PParams
// only supports one flat, position-based list, so a partially populated set
// of thresholds (not expected for a fully decoded on-chain
// protocol-parameters value) cannot be represented without corrupting the
// positions of the thresholds that are present. Returns an error instead if
// any populated threshold is outside the ledger's Word64 domain.
func poolVotingThresholdsUtxorpc(
	t PoolVotingThresholds,
) (*utxorpc.VotingThresholds, error) {
	return poolVotingThresholdsUtxorpcWith(
		t,
		ratPtrToUtxorpcRationalNumber,
	)
}

func poolVotingThresholdsUtxorpcWith(
	t PoolVotingThresholds,
	convert rationalNumberConverter,
) (*utxorpc.VotingThresholds, error) {
	rats := [...]cbor.Rat{
		t.MotionNoConfidence,
		t.CommitteeNormal,
		t.CommitteeNoConfidence,
		t.HardForkInitiation,
		t.PpSecurityGroup,
	}
	thresholds := make([]*utxorpc.RationalNumber, len(rats))
	allPopulated := true
	for i, r := range rats {
		rn, err := convert(&r)
		if err != nil {
			return nil, fmt.Errorf("threshold %d: %w", i, err)
		}
		if rn == nil {
			allPopulated = false
			continue
		}
		thresholds[i] = rn
	}
	if !allPopulated {
		return nil, nil
	}
	return &utxorpc.VotingThresholds{Thresholds: thresholds}, nil
}

// drepVotingThresholdsUtxorpc converts DRepVotingThresholds into the flat
// utxorpc.VotingThresholds list. The order matches the field order of this
// repo's own DRepVotingThresholds struct, which in turn matches the named
// utxorpc.DRepVotingThresholds genesis message
// (github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano): MotionNoConfidence,
// CommitteeNormal, CommitteeNoConfidence, UpdateToConstitution,
// HardForkInitiation, PpNetworkGroup, PpEconomicGroup, PpTechnicalGroup,
// PpGovGroup, TreasuryWithdrawal.
//
// Returns (nil, nil) unless every threshold is populated, and an error if
// any populated threshold is out of range; see poolVotingThresholdsUtxorpc
// for both.
func drepVotingThresholdsUtxorpc(
	t DRepVotingThresholds,
) (*utxorpc.VotingThresholds, error) {
	return drepVotingThresholdsUtxorpcWith(
		t,
		ratPtrToUtxorpcRationalNumber,
	)
}

func drepVotingThresholdsUtxorpcWith(
	t DRepVotingThresholds,
	convert rationalNumberConverter,
) (*utxorpc.VotingThresholds, error) {
	rats := [...]cbor.Rat{
		t.MotionNoConfidence,
		t.CommitteeNormal,
		t.CommitteeNoConfidence,
		t.UpdateToConstitution,
		t.HardForkInitiation,
		t.PpNetworkGroup,
		t.PpEconomicGroup,
		t.PpTechnicalGroup,
		t.PpGovGroup,
		t.TreasuryWithdrawal,
	}
	thresholds := make([]*utxorpc.RationalNumber, len(rats))
	allPopulated := true
	for i, r := range rats {
		rn, err := convert(&r)
		if err != nil {
			return nil, fmt.Errorf("threshold %d: %w", i, err)
		}
		if rn == nil {
			allPopulated = false
			continue
		}
		thresholds[i] = rn
	}
	if !allPopulated {
		return nil, nil
	}
	return &utxorpc.VotingThresholds{Thresholds: thresholds}, nil
}

// Update validates and applies a Conway protocol-parameter update. It is
// equivalent to ApplyUpdate; on error the parameters are left unchanged.
func (p *ConwayProtocolParameters) Update(
	paramUpdate *ConwayProtocolParameterUpdate,
) error {
	return p.ApplyUpdate(paramUpdate)
}

// ApplyUpdate validates and applies a Conway protocol-parameter update.
func (p *ConwayProtocolParameters) ApplyUpdate(
	paramUpdate *ConwayProtocolParameterUpdate,
) error {
	if paramUpdate == nil {
		return nil
	}
	if err := validateConwayProtocolParameterUpdate(paramUpdate); err != nil {
		return fmt.Errorf(
			"ConwayProtocolParameters.ApplyUpdate: validate conway protocol parameter update: %w",
			err,
		)
	}
	p.updateUnchecked(paramUpdate)
	return nil
}

func (p *ConwayProtocolParameters) updateUnchecked(
	paramUpdate *ConwayProtocolParameterUpdate,
) {
	if paramUpdate == nil {
		return
	}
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
		p.ProtocolVersion = *paramUpdate.ProtocolVersion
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
	if paramUpdate.PoolVotingThresholds != nil {
		p.PoolVotingThresholds = *paramUpdate.PoolVotingThresholds
	}
	if paramUpdate.DRepVotingThresholds != nil {
		p.DRepVotingThresholds = *paramUpdate.DRepVotingThresholds
	}
	if paramUpdate.MinCommitteeSize != nil {
		p.MinCommitteeSize = *paramUpdate.MinCommitteeSize
	}
	if paramUpdate.CommitteeTermLimit != nil {
		p.CommitteeTermLimit = *paramUpdate.CommitteeTermLimit
	}
	if paramUpdate.GovActionValidityPeriod != nil {
		p.GovActionValidityPeriod = *paramUpdate.GovActionValidityPeriod
	}
	if paramUpdate.GovActionDeposit != nil {
		p.GovActionDeposit = *paramUpdate.GovActionDeposit
	}
	if paramUpdate.DRepDeposit != nil {
		p.DRepDeposit = *paramUpdate.DRepDeposit
	}
	if paramUpdate.DRepInactivityPeriod != nil {
		p.DRepInactivityPeriod = *paramUpdate.DRepInactivityPeriod
	}
	if paramUpdate.MinFeeRefScriptCostPerByte != nil {
		p.MinFeeRefScriptCostPerByte = paramUpdate.MinFeeRefScriptCostPerByte
	}
}

func (p *ConwayProtocolParameters) UpdateFromGenesis(
	genesis *ConwayGenesis,
) error {
	if genesis == nil {
		return nil
	}
	p.MinCommitteeSize = genesis.MinCommitteeSize
	p.CommitteeTermLimit = genesis.CommitteeTermLimit
	p.GovActionValidityPeriod = genesis.GovActionValidityPeriod
	p.GovActionDeposit = genesis.GovActionDeposit
	p.DRepDeposit = genesis.DRepDeposit
	p.DRepInactivityPeriod = genesis.DRepInactivityPeriod
	if genesis.MinFeeRefScriptCostPerByte != nil {
		p.MinFeeRefScriptCostPerByte = &cbor.Rat{
			Rat: genesis.MinFeeRefScriptCostPerByte.Rat,
		}
	}
	if len(genesis.PlutusV3CostModel) > 0 {
		if p.CostModels == nil {
			p.CostModels = make(map[uint][]int64)
		}
		p.CostModels[2] = slices.Clone(genesis.PlutusV3CostModel)
	}
	if genesis.PoolVotingThresholds.MotionNoConfidence != nil {
		p.PoolVotingThresholds.MotionNoConfidence = cbor.Rat{
			Rat: genesis.PoolVotingThresholds.MotionNoConfidence.Rat,
		}
	}
	if genesis.PoolVotingThresholds.CommitteeNormal != nil {
		p.PoolVotingThresholds.CommitteeNormal = cbor.Rat{
			Rat: genesis.PoolVotingThresholds.CommitteeNormal.Rat,
		}
	}
	if genesis.PoolVotingThresholds.CommitteeNoConfidence != nil {
		p.PoolVotingThresholds.CommitteeNoConfidence = cbor.Rat{
			Rat: genesis.PoolVotingThresholds.CommitteeNoConfidence.Rat,
		}
	}
	if genesis.PoolVotingThresholds.HardForkInitiation != nil {
		p.PoolVotingThresholds.HardForkInitiation = cbor.Rat{
			Rat: genesis.PoolVotingThresholds.HardForkInitiation.Rat,
		}
	}
	if genesis.PoolVotingThresholds.PpSecurityGroup != nil {
		p.PoolVotingThresholds.PpSecurityGroup = cbor.Rat{
			Rat: genesis.PoolVotingThresholds.PpSecurityGroup.Rat,
		}
	}
	if genesis.DRepVotingThresholds.MotionNoConfidence != nil {
		p.DRepVotingThresholds.MotionNoConfidence = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.MotionNoConfidence.Rat,
		}
	}
	if genesis.DRepVotingThresholds.CommitteeNormal != nil {
		p.DRepVotingThresholds.CommitteeNormal = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.CommitteeNormal.Rat,
		}
	}
	if genesis.DRepVotingThresholds.CommitteeNoConfidence != nil {
		p.DRepVotingThresholds.CommitteeNoConfidence = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.CommitteeNoConfidence.Rat,
		}
	}
	if genesis.DRepVotingThresholds.UpdateToConstitution != nil {
		p.DRepVotingThresholds.UpdateToConstitution = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.UpdateToConstitution.Rat,
		}
	}
	if genesis.DRepVotingThresholds.HardForkInitiation != nil {
		p.DRepVotingThresholds.HardForkInitiation = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.HardForkInitiation.Rat,
		}
	}
	if genesis.DRepVotingThresholds.PpNetworkGroup != nil {
		p.DRepVotingThresholds.PpNetworkGroup = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.PpNetworkGroup.Rat,
		}
	}
	if genesis.DRepVotingThresholds.PpEconomicGroup != nil {
		p.DRepVotingThresholds.PpEconomicGroup = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.PpEconomicGroup.Rat,
		}
	}
	if genesis.DRepVotingThresholds.PpTechnicalGroup != nil {
		p.DRepVotingThresholds.PpTechnicalGroup = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.PpTechnicalGroup.Rat,
		}
	}
	if genesis.DRepVotingThresholds.PpGovGroup != nil {
		p.DRepVotingThresholds.PpGovGroup = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.PpGovGroup.Rat,
		}
	}
	if genesis.DRepVotingThresholds.TreasuryWithdrawal != nil {
		p.DRepVotingThresholds.TreasuryWithdrawal = cbor.Rat{
			Rat: genesis.DRepVotingThresholds.TreasuryWithdrawal.Rat,
		}
	}
	return nil
}

type ConwayProtocolParameterUpdate struct {
	cbor.DecodeStoreCbor
	MinFeeA                    *uint                                     `cbor:"0,keyasint,omitempty"`
	MinFeeB                    *uint                                     `cbor:"1,keyasint,omitempty"`
	MaxBlockBodySize           *uint                                     `cbor:"2,keyasint,omitempty"`
	MaxTxSize                  *uint                                     `cbor:"3,keyasint,omitempty"`
	MaxBlockHeaderSize         *uint                                     `cbor:"4,keyasint,omitempty"`
	KeyDeposit                 *uint                                     `cbor:"5,keyasint,omitempty"`
	PoolDeposit                *uint                                     `cbor:"6,keyasint,omitempty"`
	MaxEpoch                   *uint                                     `cbor:"7,keyasint,omitempty"`
	NOpt                       *uint                                     `cbor:"8,keyasint,omitempty"`
	A0                         *cbor.Rat                                 `cbor:"9,keyasint,omitempty"`
	Rho                        *cbor.Rat                                 `cbor:"10,keyasint,omitempty"`
	Tau                        *cbor.Rat                                 `cbor:"11,keyasint,omitempty"`
	ProtocolVersion            *common.ProtocolParametersProtocolVersion `cbor:"14,keyasint,omitempty"`
	MinPoolCost                *uint64                                   `cbor:"16,keyasint,omitempty"`
	AdaPerUtxoByte             *uint64                                   `cbor:"17,keyasint,omitempty"`
	CostModels                 map[uint][]int64                          `cbor:"18,keyasint,omitempty"`
	ExecutionCosts             *common.ExUnitPrice                       `cbor:"19,keyasint,omitempty"`
	MaxTxExUnits               *common.ExUnits                           `cbor:"20,keyasint,omitempty"`
	MaxBlockExUnits            *common.ExUnits                           `cbor:"21,keyasint,omitempty"`
	MaxValueSize               *uint                                     `cbor:"22,keyasint,omitempty"`
	CollateralPercentage       *uint                                     `cbor:"23,keyasint,omitempty"`
	MaxCollateralInputs        *uint                                     `cbor:"24,keyasint,omitempty"`
	PoolVotingThresholds       *PoolVotingThresholds                     `cbor:"25,keyasint,omitempty"`
	DRepVotingThresholds       *DRepVotingThresholds                     `cbor:"26,keyasint,omitempty"`
	MinCommitteeSize           *uint                                     `cbor:"27,keyasint,omitempty"`
	CommitteeTermLimit         *uint64                                   `cbor:"28,keyasint,omitempty"`
	GovActionValidityPeriod    *uint64                                   `cbor:"29,keyasint,omitempty"`
	GovActionDeposit           *uint64                                   `cbor:"30,keyasint,omitempty"`
	DRepDeposit                *uint64                                   `cbor:"31,keyasint,omitempty"`
	DRepInactivityPeriod       *uint64                                   `cbor:"32,keyasint,omitempty"`
	MinFeeRefScriptCostPerByte *cbor.Rat                                 `cbor:"33,keyasint,omitempty"`
}

// UtxorpcV1Alpha converts the parameters this update sets. A parameter the update
// leaves unchanged is left unset in the result.
func (u ConwayProtocolParameterUpdate) UtxorpcV1Alpha() (*utxorpc.PParams, error) {
	convertRational := ratPtrToUtxorpcRationalNumber
	ret := &utxorpc.PParams{}
	var err error
	bigUint := func(v *uint) *utxorpc.BigInt {
		if v == nil {
			return nil
		}
		return common.ToUtxorpcBigInt(uint64(*v))
	}
	bigUint64 := func(v *uint64) *utxorpc.BigInt {
		if v == nil {
			return nil
		}
		return common.ToUtxorpcBigInt(*v)
	}
	scalar := func(v *uint) uint64 {
		if v == nil {
			return 0
		}
		return uint64(*v)
	}
	exUnits := func(v *common.ExUnits) (*utxorpc.ExUnits, error) {
		if v == nil {
			return nil, nil
		}
		if v.Memory < 0 || v.Steps < 0 {
			return nil, errors.New("invalid execution unit values")
		}
		return &utxorpc.ExUnits{
			Memory: uint64(v.Memory),
			Steps:  uint64(v.Steps),
		}, nil
	}
	ret.MinFeeCoefficient = bigUint(u.MinFeeA)
	ret.MinFeeConstant = bigUint(u.MinFeeB)
	ret.MaxBlockBodySize = scalar(u.MaxBlockBodySize)
	ret.MaxTxSize = scalar(u.MaxTxSize)
	ret.MaxBlockHeaderSize = scalar(u.MaxBlockHeaderSize)
	ret.StakeKeyDeposit = bigUint(u.KeyDeposit)
	ret.PoolDeposit = bigUint(u.PoolDeposit)
	ret.PoolRetirementEpochBound = scalar(u.MaxEpoch)
	ret.DesiredNumberOfPools = scalar(u.NOpt)
	if ret.PoolInfluence, err = convertRational(u.A0); err != nil {
		return nil, fmt.Errorf("invalid A0: %w", err)
	}
	if ret.MonetaryExpansion, err = convertRational(u.Rho); err != nil {
		return nil, fmt.Errorf("invalid Rho: %w", err)
	}
	if ret.TreasuryExpansion, err = convertRational(u.Tau); err != nil {
		return nil, fmt.Errorf("invalid Tau: %w", err)
	}
	if u.ProtocolVersion != nil {
		if uint64(u.ProtocolVersion.Major) > math.MaxUint32 ||
			uint64(u.ProtocolVersion.Minor) > math.MaxUint32 {
			return nil, errors.New("protocol version exceeds uint32 range")
		}
		ret.ProtocolVersion = &utxorpc.ProtocolVersion{
			Major: uint32(u.ProtocolVersion.Major), // #nosec G115
			Minor: uint32(u.ProtocolVersion.Minor), // #nosec G115
		}
	}
	ret.MinPoolCost = bigUint64(u.MinPoolCost)
	ret.CoinsPerUtxoByte = bigUint64(u.AdaPerUtxoByte)
	if u.CostModels != nil {
		ret.CostModels = common.ConvertToUtxorpcCardanoCostModels(u.CostModels)
	}
	if u.ExecutionCosts != nil {
		if u.ExecutionCosts.MemPrice == nil ||
			u.ExecutionCosts.MemPrice.Rat == nil ||
			u.ExecutionCosts.StepPrice == nil ||
			u.ExecutionCosts.StepPrice.Rat == nil {
			return nil, errors.New(
				"execution costs require memory and step prices",
			)
		}
		memory, err := convertRational(u.ExecutionCosts.MemPrice)
		if err != nil {
			return nil, fmt.Errorf("invalid memory price: %w", err)
		}
		steps, err := convertRational(u.ExecutionCosts.StepPrice)
		if err != nil {
			return nil, fmt.Errorf("invalid step price: %w", err)
		}
		ret.Prices = &utxorpc.ExPrices{Memory: memory, Steps: steps}
	}
	if ret.MaxExecutionUnitsPerTransaction, err = exUnits(u.MaxTxExUnits); err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameterUpdate.Utxorpc: ex units: %w",
			err,
		)
	}
	if ret.MaxExecutionUnitsPerBlock, err = exUnits(u.MaxBlockExUnits); err != nil {
		return nil, fmt.Errorf(
			"ConwayProtocolParameterUpdate.Utxorpc: ex units: %w",
			err,
		)
	}
	ret.MaxValueSize = scalar(u.MaxValueSize)
	ret.CollateralPercentage = scalar(u.CollateralPercentage)
	ret.MaxCollateralInputs = scalar(u.MaxCollateralInputs)
	if u.PoolVotingThresholds != nil {
		if ret.PoolVotingThresholds, err = poolVotingThresholdsUtxorpcWith(
			*u.PoolVotingThresholds,
			convertRational,
		); err != nil {
			return nil, fmt.Errorf("invalid pool voting thresholds: %w", err)
		}
	}
	if u.DRepVotingThresholds != nil {
		if ret.DrepVotingThresholds, err = drepVotingThresholdsUtxorpcWith(
			*u.DRepVotingThresholds,
			convertRational,
		); err != nil {
			return nil, fmt.Errorf("invalid drep voting thresholds: %w", err)
		}
	}
	if u.MinCommitteeSize != nil {
		if *u.MinCommitteeSize > math.MaxUint16 {
			return nil, errors.New(
				"minimum committee size exceeds uint16 range",
			)
		}
		ret.MinCommitteeSize = uint32(*u.MinCommitteeSize) // #nosec G115
	}
	if u.CommitteeTermLimit != nil {
		ret.CommitteeTermLimit = *u.CommitteeTermLimit
	}
	if u.GovActionValidityPeriod != nil {
		ret.GovernanceActionValidityPeriod = *u.GovActionValidityPeriod
	}
	ret.GovernanceActionDeposit = bigUint64(u.GovActionDeposit)
	ret.DrepDeposit = bigUint64(u.DRepDeposit)
	if u.DRepInactivityPeriod != nil {
		ret.DrepInactivityPeriod = *u.DRepInactivityPeriod
	}
	if ret.MinFeeScriptRefCostPerByte, err = convertRational(
		u.MinFeeRefScriptCostPerByte,
	); err != nil {
		return nil, fmt.Errorf("invalid MinFeeRefScriptCostPerByte: %w", err)
	}
	return ret, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (u ConwayProtocolParameterUpdate) Utxorpc() (*utxorpc.PParams, error) {
	return u.UtxorpcV1Alpha()
}

// SecurityGroupFields returns the names of the parameter fields that this
// update mutates and that belong to the Conway "security group": the only
// parameters a stake pool is allowed to vote on
// (Cardano.Ledger.Conway.Governance.Internal.votingStakePoolThresholdInternal
// treats a ParameterChange as NoVotingAllowed unless at least one modified
// parameter is security relevant). Order is stable to make error messages
// deterministic.
//
// The set is the parameters annotated 'SecurityGroup in the ConwayPParams
// record of cardano-ledger
// eras/conway/impl/src/Cardano/Ledger/Conway/PParams.hs: cppTxFeePerByte,
// cppTxFeeFixed, cppMaxBBSize, cppMaxTxSize, cppMaxBHSize,
// cppCoinsPerUTxOByte, cppMaxBlockExUnits, cppMaxValSize,
// cppGovActionDeposit, and cppMinFeeRefScriptCostPerByte. Every other
// parameter is 'NoStakePoolGroup, and the protocol version is not
// changeable by a ParameterChange action at all.
func (u ConwayProtocolParameterUpdate) SecurityGroupFields() []string {
	var fields []string
	if u.MinFeeA != nil {
		fields = append(fields, "MinFeeA")
	}
	if u.MinFeeB != nil {
		fields = append(fields, "MinFeeB")
	}
	if u.MaxBlockBodySize != nil {
		fields = append(fields, "MaxBlockBodySize")
	}
	if u.MaxTxSize != nil {
		fields = append(fields, "MaxTxSize")
	}
	if u.MaxBlockHeaderSize != nil {
		fields = append(fields, "MaxBlockHeaderSize")
	}
	if u.AdaPerUtxoByte != nil {
		fields = append(fields, "AdaPerUtxoByte")
	}
	if u.MaxBlockExUnits != nil {
		fields = append(fields, "MaxBlockExUnits")
	}
	if u.MaxValueSize != nil {
		fields = append(fields, "MaxValueSize")
	}
	if u.GovActionDeposit != nil {
		fields = append(fields, "GovActionDeposit")
	}
	if u.MinFeeRefScriptCostPerByte != nil {
		fields = append(fields, "MinFeeRefScriptCostPerByte")
	}
	return fields
}

// MarshalCBOR returns the stored CBOR of a decoded update verbatim. Otherwise
// it encodes the update as a map, writing CostModels with the cardano-ledger
// list and map length rules (see common.EncodeCostModels).
func (u ConwayProtocolParameterUpdate) MarshalCBOR() ([]byte, error) {
	if raw := u.Cbor(); raw != nil {
		return raw, nil
	}
	type tConwayProtocolParameterUpdate ConwayProtocolParameterUpdate
	encoded, err := cbor.Encode(tConwayProtocolParameterUpdate(u))
	if err != nil || u.CostModels == nil {
		if err != nil {
			err = fmt.Errorf(
				"ConwayProtocolParameterUpdate.MarshalCBOR: encode tConwayProtocolParameterUpdate: %w",
				err,
			)
		}
		return encoded, err
	}
	return common.ReplaceCostModelsMapItem(encoded, 18, u.CostModels)
}

func (u *ConwayProtocolParameterUpdate) UnmarshalCBOR(cborData []byte) error {
	allowedTags := map[int]struct{}{
		0: {}, 1: {}, 2: {}, 3: {}, 4: {}, 5: {}, 6: {}, 7: {}, 8: {},
		9: {}, 10: {}, 11: {}, 16: {}, 17: {}, 18: {}, 19: {},
		20: {}, 21: {}, 22: {}, 23: {}, 24: {}, 25: {}, 26: {}, 27: {},
		28: {}, 29: {}, 30: {}, 31: {}, 32: {}, 33: {},
	}
	fields, _, err := cbor.DecodeMapIncremental[int, cbor.RawMessage](
		cborData,
		func(key int) error {
			if _, ok := allowedTags[key]; !ok {
				return ConwayProtocolParameterUpdateError{
					FieldName: fmt.Sprintf("protocol parameter tag %d", key),
					Reason:    "unknown field",
				}
			}
			return nil
		},
	)
	if err != nil {
		return fmt.Errorf(
			"ConwayProtocolParameterUpdate.UnmarshalCBOR: cbor decode map incremental: %w",
			err,
		)
	}
	if raw, ok := fields[19]; ok {
		if err := common.ValidateDefiniteCBORArrayLength(
			raw,
			2,
			"protocol parameter tag 19",
		); err != nil {
			return ConwayProtocolParameterUpdateError{
				FieldName: "protocol parameter tag 19",
				Reason:    err.Error(),
			}
		}
	}
	for _, field := range []struct {
		key      int
		arrayLen int
	}{
		{20, 2}, {21, 2}, {25, 5}, {26, 10},
	} {
		if raw, ok := fields[field.key]; ok {
			if err := common.ValidateCBORArrayLength(
				raw,
				field.arrayLen,
				fmt.Sprintf("protocol parameter tag %d", field.key),
			); err != nil {
				return ConwayProtocolParameterUpdateError{
					FieldName: fmt.Sprintf(
						"protocol parameter tag %d",
						field.key,
					),
					Reason: err.Error(),
				}
			}
		}
	}
	for _, key := range []int{9, 10, 11, 33} {
		if raw, ok := fields[key]; ok {
			if err := common.ValidateNonNegativeBoundedRatCBOR(raw); err != nil {
				return ConwayProtocolParameterUpdateError{
					FieldName: fmt.Sprintf("protocol parameter tag %d", key),
					Reason:    err.Error(),
				}
			}
		}
	}
	for _, key := range []int{19, 25, 26} {
		if raw, ok := fields[key]; ok {
			if err := common.ValidateNonNegativeBoundedRatArrayCBOR(raw); err != nil {
				return ConwayProtocolParameterUpdateError{
					FieldName: fmt.Sprintf("protocol parameter tag %d", key),
					Reason:    err.Error(),
				}
			}
		}
	}
	type tConwayProtocolParameterUpdate ConwayProtocolParameterUpdate
	var tmp tConwayProtocolParameterUpdate
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ConwayProtocolParameterUpdate.UnmarshalCBOR: decode tConwayProtocolParameterUpdate: %w",
			err,
		)
	}
	if _, ok := fields[19]; ok {
		// The CDDL requires both execution prices. A CBOR null can otherwise
		// leave either pointer nil and panic during ToPlutusData.
		if tmp.ExecutionCosts == nil ||
			tmp.ExecutionCosts.MemPrice == nil ||
			tmp.ExecutionCosts.StepPrice == nil {
			return ConwayProtocolParameterUpdateError{
				FieldName: "executionCosts",
				Reason:    "execution prices cannot be null",
			}
		}
	}
	for _, field := range []struct {
		key  int
		name string
	}{
		{0, "minFeeA"},
		{1, "minFeeB"},
		{2, "maxBlockBodySize"},
		{3, "maxTxSize"},
		{4, "maxBlockHeaderSize"},
		{5, "keyDeposit"},
		{6, "poolDeposit"},
		{7, "maxEpoch"},
		{8, "nOpt"},
		{9, "a0"},
		{10, "rho"},
		{11, "tau"},
		{16, "minPoolCost"},
		{17, "adaPerUtxoByte"},
		{18, "costModels"},
		{20, "maxTxExUnits"},
		{21, "maxBlockExUnits"},
		{22, "maxValueSize"},
		{23, "collateralPercentage"},
		{24, "maxCollateralInputs"},
		{25, "poolVotingThresholds"},
		{26, "dRepVotingThresholds"},
		{27, "minCommitteeSize"},
		{28, "committeeTermLimit"},
		{29, "govActionValidityPeriod"},
		{30, "govActionDeposit"},
		{31, "dRepDeposit"},
		{32, "dRepInactivityPeriod"},
		{33, "minFeeRefScriptCostPerByte"},
	} {
		if raw, ok := fields[field.key]; ok && len(raw) == 1 &&
			(raw[0] == 0xf6 || raw[0] == 0xf7) {
			return ConwayProtocolParameterUpdateError{
				FieldName: field.name,
				Reason:    "cannot be null or undefined",
			}
		}
	}
	conwayUpdate := ConwayProtocolParameterUpdate(tmp)
	if err := validateConwayProtocolParameterUpdate(&conwayUpdate); err != nil {
		return fmt.Errorf(
			"ConwayProtocolParameterUpdate.UnmarshalCBOR: validate conway protocol parameter update: %w",
			err,
		)
	}
	*u = conwayUpdate
	u.SetCbor(cborData)
	return nil
}

// ToPlutusData converts the update to PlutusData. It returns an error if the
// cost models contain a language ID outside the Word8 domain, so the result
// never differs from the update.
func (u ConwayProtocolParameterUpdate) ToPlutusData() (
	data.PlutusData,
	error,
) {
	var costModels data.PlutusData
	if u.CostModels != nil {
		cm, err := common.CostModelsToPlutusData(u.CostModels)
		if err != nil {
			return nil, err
		}
		costModels = cm
	}
	return u.plutusData(costModels), nil
}

// plutusData builds the update's PlutusData map. A non-nil costModels is
// stored as entry 18.
func (u ConwayProtocolParameterUpdate) plutusData(
	costModels data.PlutusData,
) data.PlutusData {
	tmpPairs := make([][2]data.PlutusData, 0, 33)
	push := func(idx int, pd data.PlutusData) {
		tmpPairs = append(
			tmpPairs,
			[2]data.PlutusData{
				data.NewInteger(new(big.Int).SetInt64(int64(idx))),
				pd,
			},
		)
	}
	if u.MinFeeA != nil {
		push(0, data.NewInteger(new(big.Int).SetUint64(uint64(*u.MinFeeA))))
	}
	if u.MinFeeB != nil {
		push(1, data.NewInteger(new(big.Int).SetUint64(uint64(*u.MinFeeB))))
	}
	if u.MaxBlockBodySize != nil {
		push(
			2,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.MaxBlockBodySize)),
			),
		)
	}
	if u.MaxTxSize != nil {
		push(3, data.NewInteger(new(big.Int).SetUint64(uint64(*u.MaxTxSize))))
	}
	if u.MaxBlockHeaderSize != nil {
		push(
			4,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.MaxBlockHeaderSize)),
			),
		)
	}
	if u.KeyDeposit != nil {
		push(5, data.NewInteger(new(big.Int).SetUint64(uint64(*u.KeyDeposit))))
	}
	if u.PoolDeposit != nil {
		push(6, data.NewInteger(new(big.Int).SetUint64(uint64(*u.PoolDeposit))))
	}
	if u.MaxEpoch != nil {
		push(7, data.NewInteger(new(big.Int).SetUint64(uint64(*u.MaxEpoch))))
	}
	if u.NOpt != nil {
		push(8, data.NewInteger(new(big.Int).SetUint64(uint64(*u.NOpt))))
	}
	if u.A0 != nil {
		push(9,
			data.NewList(
				data.NewInteger(u.A0.Num()),
				data.NewInteger(u.A0.Denom()),
			),
		)
	}
	if u.Rho != nil {
		push(10,
			data.NewList(
				data.NewInteger(u.Rho.Num()),
				data.NewInteger(u.Rho.Denom()),
			),
		)
	}
	if u.Tau != nil {
		push(11,
			data.NewList(
				data.NewInteger(u.Tau.Num()),
				data.NewInteger(u.Tau.Denom()),
			),
		)
	}
	if u.MinPoolCost != nil {
		push(
			16,
			data.NewInteger(new(big.Int).SetUint64(uint64(*u.MinPoolCost))),
		)
	}
	if u.AdaPerUtxoByte != nil {
		push(
			17,
			data.NewInteger(new(big.Int).SetUint64(uint64(*u.AdaPerUtxoByte))),
		)
	}
	if costModels != nil {
		push(18, costModels)
	}
	if u.ExecutionCosts != nil {
		push(19,
			data.NewList(
				data.NewList(
					data.NewInteger(u.ExecutionCosts.MemPrice.Num()),
					data.NewInteger(u.ExecutionCosts.MemPrice.Denom()),
				),
				data.NewList(
					data.NewInteger(u.ExecutionCosts.StepPrice.Num()),
					data.NewInteger(u.ExecutionCosts.StepPrice.Denom()),
				),
			),
		)
	}
	if u.MaxTxExUnits != nil {
		push(20,
			data.NewList(
				data.NewInteger(big.NewInt(u.MaxTxExUnits.Memory)),
				data.NewInteger(big.NewInt(u.MaxTxExUnits.Steps)),
			),
		)
	}
	if u.MaxBlockExUnits != nil {
		push(21,
			data.NewList(
				data.NewInteger(big.NewInt(u.MaxBlockExUnits.Memory)),
				data.NewInteger(big.NewInt(u.MaxBlockExUnits.Steps)),
			),
		)
	}
	if u.MaxValueSize != nil {
		push(
			22,
			data.NewInteger(new(big.Int).SetUint64(uint64(*u.MaxValueSize))),
		)
	}
	if u.CollateralPercentage != nil {
		push(
			23,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.CollateralPercentage)),
			),
		)
	}
	if u.MaxCollateralInputs != nil {
		push(
			24,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.MaxCollateralInputs)),
			),
		)
	}
	if u.PoolVotingThresholds != nil {
		push(25, u.PoolVotingThresholds.ToPlutusData())
	}
	if u.DRepVotingThresholds != nil {
		push(26, u.DRepVotingThresholds.ToPlutusData())
	}
	if u.MinCommitteeSize != nil {
		push(
			27,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.MinCommitteeSize)),
			),
		)
	}
	if u.CommitteeTermLimit != nil {
		push(28, data.NewInteger(new(big.Int).SetUint64(*u.CommitteeTermLimit)))
	}
	if u.GovActionValidityPeriod != nil {
		push(
			29,
			data.NewInteger(new(big.Int).SetUint64(*u.GovActionValidityPeriod)),
		)
	}
	if u.GovActionDeposit != nil {
		push(30, data.NewInteger(new(big.Int).SetUint64(*u.GovActionDeposit)))
	}
	if u.DRepDeposit != nil {
		push(31, data.NewInteger(new(big.Int).SetUint64(*u.DRepDeposit)))
	}
	if u.DRepInactivityPeriod != nil {
		push(
			32,
			data.NewInteger(new(big.Int).SetUint64(*u.DRepInactivityPeriod)),
		)
	}
	if u.MinFeeRefScriptCostPerByte != nil {
		push(33,
			data.NewList(
				data.NewInteger(u.MinFeeRefScriptCostPerByte.Num()),
				data.NewInteger(u.MinFeeRefScriptCostPerByte.Denom()),
			),
		)
	}
	return data.NewMap(tmpPairs)
}

type PoolVotingThresholds struct {
	cbor.StructAsArray
	MotionNoConfidence    cbor.Rat
	CommitteeNormal       cbor.Rat
	CommitteeNoConfidence cbor.Rat
	HardForkInitiation    cbor.Rat
	PpSecurityGroup       cbor.Rat
}

func (t PoolVotingThresholds) ToPlutusData() data.PlutusData {
	return data.NewList(
		data.NewList(
			data.NewInteger(t.MotionNoConfidence.Num()),
			data.NewInteger(t.MotionNoConfidence.Denom()),
		),
		data.NewList(
			data.NewInteger(t.CommitteeNormal.Num()),
			data.NewInteger(t.CommitteeNormal.Denom()),
		),
		data.NewList(
			data.NewInteger(t.CommitteeNoConfidence.Num()),
			data.NewInteger(t.CommitteeNoConfidence.Denom()),
		),
		data.NewList(
			data.NewInteger(t.HardForkInitiation.Num()),
			data.NewInteger(t.HardForkInitiation.Denom()),
		),
		data.NewList(
			data.NewInteger(t.PpSecurityGroup.Num()),
			data.NewInteger(t.PpSecurityGroup.Denom()),
		),
	)
}

type DRepVotingThresholds struct {
	cbor.StructAsArray
	MotionNoConfidence    cbor.Rat
	CommitteeNormal       cbor.Rat
	CommitteeNoConfidence cbor.Rat
	UpdateToConstitution  cbor.Rat
	HardForkInitiation    cbor.Rat
	PpNetworkGroup        cbor.Rat
	PpEconomicGroup       cbor.Rat
	PpTechnicalGroup      cbor.Rat
	PpGovGroup            cbor.Rat
	TreasuryWithdrawal    cbor.Rat
}

func (t DRepVotingThresholds) ToPlutusData() data.PlutusData {
	return data.NewList(
		data.NewList(
			data.NewInteger(t.MotionNoConfidence.Num()),
			data.NewInteger(t.MotionNoConfidence.Denom()),
		),
		data.NewList(
			data.NewInteger(t.CommitteeNormal.Num()),
			data.NewInteger(t.CommitteeNormal.Denom()),
		),
		data.NewList(
			data.NewInteger(t.CommitteeNoConfidence.Num()),
			data.NewInteger(t.CommitteeNoConfidence.Denom()),
		),
		data.NewList(
			data.NewInteger(t.UpdateToConstitution.Num()),
			data.NewInteger(t.UpdateToConstitution.Denom()),
		),
		data.NewList(
			data.NewInteger(t.HardForkInitiation.Num()),
			data.NewInteger(t.HardForkInitiation.Denom()),
		),
		data.NewList(
			data.NewInteger(t.PpNetworkGroup.Num()),
			data.NewInteger(t.PpNetworkGroup.Denom()),
		),
		data.NewList(
			data.NewInteger(t.PpEconomicGroup.Num()),
			data.NewInteger(t.PpEconomicGroup.Denom()),
		),
		data.NewList(
			data.NewInteger(t.PpTechnicalGroup.Num()),
			data.NewInteger(t.PpTechnicalGroup.Denom()),
		),
		data.NewList(
			data.NewInteger(t.PpGovGroup.Num()),
			data.NewInteger(t.PpGovGroup.Denom()),
		),
		data.NewList(
			data.NewInteger(t.TreasuryWithdrawal.Num()),
			data.NewInteger(t.TreasuryWithdrawal.Denom()),
		),
	)
}

func UpgradePParams(
	prevPParams babbage.BabbageProtocolParameters,
) ConwayProtocolParameters {
	ret := ConwayProtocolParameters{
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
		ProtocolVersion: common.ProtocolParametersProtocolVersion{
			Major: prevPParams.ProtocolMajor,
			Minor: prevPParams.ProtocolMinor,
		},
		MinPoolCost:          prevPParams.MinPoolCost,
		AdaPerUtxoByte:       prevPParams.AdaPerUtxoByte,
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

// MinPoolCostValue returns the minPoolCost protocol parameter.
func (p *ConwayProtocolParameters) MinPoolCostValue() uint64 {
	return p.MinPoolCost
}

// PoolRetirementMaxEpoch returns the eMax protocol parameter.
func (p *ConwayProtocolParameters) PoolRetirementMaxEpoch() uint64 {
	return uint64(p.MaxEpoch)
}
