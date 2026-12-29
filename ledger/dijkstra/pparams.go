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
	"errors"
	"fmt"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

type DijkstraProtocolParameters struct {
	conway.ConwayProtocolParameters
	MaxRefScriptSizePerBlock         uint32
	MaxRefScriptSizePerTx            uint32
	RefScriptCostStride              uint32
	RefScriptCostMultiplier          *cbor.Rat
	MaxPledgeLeverage                *cbor.Rat
	MinPoolMargin                    *cbor.Rat
	LeiosAnnouncementPeriodLength    uint32
	LeiosVotePeriodLength            uint32
	LeiosDiffusionPeriodLength       uint32
	LeiosCommitteeSize               uint16
	LeiosQuorumStakeThreshold        *cbor.Rat
	MaxEndorserBlockReferencesSize   uint32
	MaxEndorserBlockTxsSize          uint32
	MaxEndorserBlockExUnits          common.ExUnits
	MaxRefScriptSizePerEndorserBlock uint32
	PerasMinCandidateBlockAge        uint32
	PerasHealingFactor               *cbor.Rat
	PerasCertBoost                   uint16
	PerasTargetCommitteeSize         uint16
	PerasBootstrapRound              *uint32
	PerasQuorumThresholdSafetyMargin *cbor.Rat
	RefInputsCostPerMultiAssetByte   uint64
	RefInputsCostPerDatumByte        uint64
	CommitteeStakeCoverage           *cbor.Rat
	QuorumStakeThreshold             *cbor.Rat
	// Deprecated: use RefInputsCostPerMultiAssetByte.
	RefInputsCostPerMultiAssetPolicy uint64
}

// RewardParams returns the Dijkstra protocol parameters consumed by the
// common pool reward calculator. Rational values are copied so a reward
// calculation cannot mutate the protocol parameter set through a shared
// big.Rat pointer.
func (p *DijkstraProtocolParameters) RewardParams() common.RewardParameters {
	if p == nil {
		return common.RewardParameters{}
	}
	return common.RewardParameters{
		ProtocolVersion:   p.ProtocolVersion,
		DesiredPools:      uint64(p.NOpt),
		ExpansionRate:     copyRewardRat(p.Rho),
		TreasuryRate:      copyRewardRat(p.Tau),
		MinPoolCost:       p.MinPoolCost,
		PoolInfluence:     copyRewardRat(p.A0),
		MaxPledgeLeverage: copyRewardRat(p.MaxPledgeLeverage),
		MinPoolMargin:     copyRewardRat(p.MinPoolMargin),
	}
}

func copyRewardRat(value *cbor.Rat) *big.Rat {
	if value == nil || value.Rat == nil {
		return nil
	}
	return new(big.Rat).Set(value.Rat)
}

func copyRat(value *cbor.Rat) *cbor.Rat {
	if value == nil || value.Rat == nil {
		return nil
	}
	return &cbor.Rat{Rat: new(big.Rat).Set(value.Rat)}
}

var errRefInputsCostPerMultiAssetNameConflict = errors.New(
	"refInputsCostPerMultiAssetByte conflicts with deprecated " +
		"refInputsCostPerMultiAssetPolicy",
)

func resolveRefInputsCostPerMultiAssetByte(
	canonical uint64,
	legacy uint64,
) (uint64, error) {
	if canonical != 0 && legacy != 0 && canonical != legacy {
		return 0, errRefInputsCostPerMultiAssetNameConflict
	}
	if canonical != 0 {
		return canonical, nil
	}
	return legacy, nil
}

func (p *DijkstraProtocolParameters) refInputsCostPerMultiAssetByte() uint64 {
	if p.RefInputsCostPerMultiAssetByte != 0 {
		return p.RefInputsCostPerMultiAssetByte
	}
	return p.RefInputsCostPerMultiAssetPolicy
}

var _ common.CommitteeMaxTermLengthProvider = (*DijkstraProtocolParameters)(nil)

// CommitteeMaxTermLength returns the configured committee term limit.
func (p *DijkstraProtocolParameters) CommitteeMaxTermLength() (uint64, bool) {
	if p == nil {
		return 0, false
	}
	return p.ConwayProtocolParameters.CommitteeMaxTermLength()
}

type dijkstraProtocolParametersCbor struct {
	cbor.StructAsArray
	MinFeeA                          uint
	MinFeeB                          uint
	MaxBlockBodySize                 uint
	MaxTxSize                        uint
	MaxBlockHeaderSize               uint
	KeyDeposit                       uint
	PoolDeposit                      uint
	MaxEpoch                         uint
	NOpt                             uint
	A0                               *cbor.Rat
	Rho                              *cbor.Rat
	Tau                              *cbor.Rat
	ProtocolVersion                  common.ProtocolParametersProtocolVersion
	MinPoolCost                      uint64
	AdaPerUtxoByte                   uint64
	CostModels                       map[uint][]int64
	ExecutionCosts                   common.ExUnitPrice
	MaxTxExUnits                     common.ExUnits
	MaxBlockExUnits                  common.ExUnits
	MaxValueSize                     uint
	CollateralPercentage             uint
	MaxCollateralInputs              uint
	PoolVotingThresholds             conway.PoolVotingThresholds
	DRepVotingThresholds             conway.DRepVotingThresholds
	MinCommitteeSize                 uint
	CommitteeTermLimit               uint64
	GovActionValidityPeriod          uint64
	GovActionDeposit                 uint64
	DRepDeposit                      uint64
	DRepInactivityPeriod             uint64
	MinFeeRefScriptCostPerByte       *cbor.Rat
	MaxRefScriptSizePerBlock         uint32
	MaxRefScriptSizePerTx            uint32
	RefScriptCostStride              uint32
	RefScriptCostMultiplier          *cbor.Rat
	MaxPledgeLeverage                *cbor.Rat
	MinPoolMargin                    *cbor.Rat
	LeiosAnnouncementPeriodLength    uint32
	LeiosVotePeriodLength            uint32
	LeiosDiffusionPeriodLength       uint32
	LeiosCommitteeSize               uint16
	LeiosQuorumStakeThreshold        *cbor.Rat
	MaxEndorserBlockReferencesSize   uint32
	MaxEndorserBlockTxsSize          uint32
	MaxEndorserBlockExUnits          common.ExUnits
	MaxRefScriptSizePerEndorserBlock uint32
	PerasMinCandidateBlockAge        uint32
	PerasHealingFactor               *cbor.Rat
	PerasCertBoost                   uint16
	PerasTargetCommitteeSize         uint16
	PerasBootstrapRound              []uint32
	PerasQuorumThresholdSafetyMargin *cbor.Rat
	RefInputsCostPerMultiAssetByte   uint64
	RefInputsCostPerDatumByte        uint64
}

type dijkstraProtocolParametersCborLegacy struct {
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
	PoolVotingThresholds       conway.PoolVotingThresholds
	DRepVotingThresholds       conway.DRepVotingThresholds
	MinCommitteeSize           uint
	CommitteeTermLimit         uint64
	GovActionValidityPeriod    uint64
	GovActionDeposit           uint64
	DRepDeposit                uint64
	DRepInactivityPeriod       uint64
	MinFeeRefScriptCostPerByte *cbor.Rat
	MaxRefScriptSizePerBlock   uint32
	MaxRefScriptSizePerTx      uint32
	RefScriptCostStride        uint32
	RefScriptCostMultiplier    *cbor.Rat
}

func decodeDijkstraProtocolParametersCbor(
	cborData []byte,
) (dijkstraProtocolParametersCbor, error) {
	arrayLen, _, indefinite := cbor.ArrayInfo(cborData)
	if arrayLen < 0 || indefinite {
		return dijkstraProtocolParametersCbor{}, errors.New(
			"decode Dijkstra protocol parameters: invalid array header",
		)
	}
	switch arrayLen {
	case 35:
		var legacy dijkstraProtocolParametersCborLegacy
		if _, err := cbor.Decode(cborData, &legacy); err != nil {
			return dijkstraProtocolParametersCbor{}, fmt.Errorf(
				"decodeDijkstraProtocolParametersCbor: decode dijkstraProtocolParametersCborLegacy: %w",
				err,
			)
		}
		return dijkstraProtocolParametersCbor{
			MinFeeA:                    legacy.MinFeeA,
			MinFeeB:                    legacy.MinFeeB,
			MaxBlockBodySize:           legacy.MaxBlockBodySize,
			MaxTxSize:                  legacy.MaxTxSize,
			MaxBlockHeaderSize:         legacy.MaxBlockHeaderSize,
			KeyDeposit:                 legacy.KeyDeposit,
			PoolDeposit:                legacy.PoolDeposit,
			MaxEpoch:                   legacy.MaxEpoch,
			NOpt:                       legacy.NOpt,
			A0:                         legacy.A0,
			Rho:                        legacy.Rho,
			Tau:                        legacy.Tau,
			ProtocolVersion:            legacy.ProtocolVersion,
			MinPoolCost:                legacy.MinPoolCost,
			AdaPerUtxoByte:             legacy.AdaPerUtxoByte,
			CostModels:                 legacy.CostModels,
			ExecutionCosts:             legacy.ExecutionCosts,
			MaxTxExUnits:               legacy.MaxTxExUnits,
			MaxBlockExUnits:            legacy.MaxBlockExUnits,
			MaxValueSize:               legacy.MaxValueSize,
			CollateralPercentage:       legacy.CollateralPercentage,
			MaxCollateralInputs:        legacy.MaxCollateralInputs,
			PoolVotingThresholds:       legacy.PoolVotingThresholds,
			DRepVotingThresholds:       legacy.DRepVotingThresholds,
			MinCommitteeSize:           legacy.MinCommitteeSize,
			CommitteeTermLimit:         legacy.CommitteeTermLimit,
			GovActionValidityPeriod:    legacy.GovActionValidityPeriod,
			GovActionDeposit:           legacy.GovActionDeposit,
			DRepDeposit:                legacy.DRepDeposit,
			DRepInactivityPeriod:       legacy.DRepInactivityPeriod,
			MinFeeRefScriptCostPerByte: legacy.MinFeeRefScriptCostPerByte,
			MaxRefScriptSizePerBlock:   legacy.MaxRefScriptSizePerBlock,
			MaxRefScriptSizePerTx:      legacy.MaxRefScriptSizePerTx,
			RefScriptCostStride:        legacy.RefScriptCostStride,
			RefScriptCostMultiplier:    legacy.RefScriptCostMultiplier,
		}, nil
	case 46:
		fields := make([]cbor.RawMessage, 0, 54)
		if _, err := cbor.Decode(cborData, &fields); err != nil {
			return dijkstraProtocolParametersCbor{}, fmt.Errorf(
				"decodeDijkstraProtocolParametersCbor: decode CBOR array: %w",
				err,
			)
		}
		fields = append(fields,
			cbor.RawMessage{0x00}, // perasMinCandidateBlockAge
			cbor.RawMessage{0xf6}, // perasHealingFactor
			cbor.RawMessage{0x00}, // perasCertBoost
			cbor.RawMessage{0x00}, // perasTargetCommitteeSize
			cbor.RawMessage{0x80}, // perasBootstrapRound
			cbor.RawMessage{0xf6}, // perasQuorumThresholdSafetyMargin
			cbor.RawMessage{0x00}, // refInputsCostPerMultiAssetByte
			cbor.RawMessage{0x00}, // refInputsCostPerDatumByte
		)
		extended, err := cbor.Encode(fields)
		if err != nil {
			return dijkstraProtocolParametersCbor{}, fmt.Errorf(
				"decodeDijkstraProtocolParametersCbor: encode CBOR array: %w",
				err,
			)
		}
		var current dijkstraProtocolParametersCbor
		if _, err := cbor.Decode(extended, &current); err != nil {
			return dijkstraProtocolParametersCbor{}, fmt.Errorf(
				"decodeDijkstraProtocolParametersCbor: decode dijkstraProtocolParametersCbor: %w",
				err,
			)
		}
		return current, nil
	case 54:
		var current dijkstraProtocolParametersCbor
		if _, err := cbor.Decode(cborData, &current); err != nil {
			return dijkstraProtocolParametersCbor{}, fmt.Errorf(
				"decodeDijkstraProtocolParametersCbor: decode dijkstraProtocolParametersCbor: %w",
				err,
			)
		}
		return current, nil
	default:
		return dijkstraProtocolParametersCbor{}, fmt.Errorf(
			"decode Dijkstra protocol parameters: unsupported array length %d",
			arrayLen,
		)
	}
}

func (p *DijkstraProtocolParameters) UnmarshalCBOR(cborData []byte) error {
	arrayLen, _, _ := cbor.ArrayInfo(cborData)
	tmp, err := decodeDijkstraProtocolParametersCbor(cborData)
	if err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.UnmarshalCBOR: decode dijkstra protocol parameters cbor: %w",
			err,
		)
	}
	if arrayLen != 54 {
		tmp.PerasHealingFactor, tmp.PerasQuorumThresholdSafetyMargin = defaultDijkstraPerasIntervals(
			tmp.PerasHealingFactor,
			tmp.PerasQuorumThresholdSafetyMargin,
		)
	}
	if err := validateDijkstraRewardParameterDomains(
		tmp.MaxPledgeLeverage,
		tmp.MinPoolMargin,
	); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.UnmarshalCBOR: validate dijkstra reward parameter domains: %w",
			err,
		)
	}
	if arrayLen == 54 {
		if err := validateDijkstraCurrentPerasParameterDomains(
			tmp.PerasHealingFactor,
			tmp.PerasQuorumThresholdSafetyMargin,
		); err != nil {
			return fmt.Errorf(
				"DijkstraProtocolParameters.UnmarshalCBOR: validate dijkstra current peras parameter domains: %w",
				err,
			)
		}
	} else {
		if err := validateDijkstraPerasParameterDomains(
			tmp.PerasHealingFactor,
			tmp.PerasQuorumThresholdSafetyMargin,
		); err != nil {
			return fmt.Errorf(
				"DijkstraProtocolParameters.UnmarshalCBOR: validate dijkstra peras parameter domains: %w",
				err,
			)
		}
	}
	if len(tmp.PerasBootstrapRound) > 1 {
		return errors.New("perasBootstrapRound must contain at most one round")
	}
	p.ConwayProtocolParameters = conway.ConwayProtocolParameters{
		MinFeeA:                    tmp.MinFeeA,
		MinFeeB:                    tmp.MinFeeB,
		MaxBlockBodySize:           tmp.MaxBlockBodySize,
		MaxTxSize:                  tmp.MaxTxSize,
		MaxBlockHeaderSize:         tmp.MaxBlockHeaderSize,
		KeyDeposit:                 tmp.KeyDeposit,
		PoolDeposit:                tmp.PoolDeposit,
		MaxEpoch:                   tmp.MaxEpoch,
		NOpt:                       tmp.NOpt,
		A0:                         tmp.A0,
		Rho:                        tmp.Rho,
		Tau:                        tmp.Tau,
		ProtocolVersion:            tmp.ProtocolVersion,
		MinPoolCost:                tmp.MinPoolCost,
		AdaPerUtxoByte:             tmp.AdaPerUtxoByte,
		CostModels:                 tmp.CostModels,
		ExecutionCosts:             tmp.ExecutionCosts,
		MaxTxExUnits:               tmp.MaxTxExUnits,
		MaxBlockExUnits:            tmp.MaxBlockExUnits,
		MaxValueSize:               tmp.MaxValueSize,
		CollateralPercentage:       tmp.CollateralPercentage,
		MaxCollateralInputs:        tmp.MaxCollateralInputs,
		PoolVotingThresholds:       tmp.PoolVotingThresholds,
		DRepVotingThresholds:       tmp.DRepVotingThresholds,
		MinCommitteeSize:           tmp.MinCommitteeSize,
		CommitteeTermLimit:         tmp.CommitteeTermLimit,
		GovActionValidityPeriod:    tmp.GovActionValidityPeriod,
		GovActionDeposit:           tmp.GovActionDeposit,
		DRepDeposit:                tmp.DRepDeposit,
		DRepInactivityPeriod:       tmp.DRepInactivityPeriod,
		MinFeeRefScriptCostPerByte: tmp.MinFeeRefScriptCostPerByte,
	}
	p.MaxRefScriptSizePerBlock = tmp.MaxRefScriptSizePerBlock
	p.MaxRefScriptSizePerTx = tmp.MaxRefScriptSizePerTx
	p.RefScriptCostStride = tmp.RefScriptCostStride
	p.RefScriptCostMultiplier = tmp.RefScriptCostMultiplier
	p.MaxPledgeLeverage = tmp.MaxPledgeLeverage
	p.MinPoolMargin = tmp.MinPoolMargin
	p.LeiosAnnouncementPeriodLength = tmp.LeiosAnnouncementPeriodLength
	p.LeiosVotePeriodLength = tmp.LeiosVotePeriodLength
	p.LeiosDiffusionPeriodLength = tmp.LeiosDiffusionPeriodLength
	p.LeiosCommitteeSize = tmp.LeiosCommitteeSize
	p.LeiosQuorumStakeThreshold = tmp.LeiosQuorumStakeThreshold
	p.MaxEndorserBlockReferencesSize = tmp.MaxEndorserBlockReferencesSize
	p.MaxEndorserBlockTxsSize = tmp.MaxEndorserBlockTxsSize
	p.MaxEndorserBlockExUnits = tmp.MaxEndorserBlockExUnits
	p.MaxRefScriptSizePerEndorserBlock = tmp.MaxRefScriptSizePerEndorserBlock
	p.PerasMinCandidateBlockAge = tmp.PerasMinCandidateBlockAge
	p.PerasHealingFactor = tmp.PerasHealingFactor
	p.PerasCertBoost = tmp.PerasCertBoost
	p.PerasTargetCommitteeSize = tmp.PerasTargetCommitteeSize
	p.PerasBootstrapRound = nil
	if len(tmp.PerasBootstrapRound) == 1 {
		p.PerasBootstrapRound = copyUint32(&tmp.PerasBootstrapRound[0])
	}
	p.PerasQuorumThresholdSafetyMargin = tmp.PerasQuorumThresholdSafetyMargin
	p.RefInputsCostPerMultiAssetByte = tmp.RefInputsCostPerMultiAssetByte
	p.RefInputsCostPerMultiAssetPolicy = tmp.RefInputsCostPerMultiAssetByte
	p.RefInputsCostPerDatumByte = tmp.RefInputsCostPerDatumByte
	return nil
}

func (p DijkstraProtocolParameters) MarshalCBOR() ([]byte, error) {
	refInputsCostPerMultiAssetByte, err := resolveRefInputsCostPerMultiAssetByte(
		p.RefInputsCostPerMultiAssetByte,
		p.RefInputsCostPerMultiAssetPolicy,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraProtocolParameters.MarshalCBOR: resolve ref inputs cost per multi asset byte: %w",
			err,
		)
	}
	p.RefInputsCostPerMultiAssetByte = refInputsCostPerMultiAssetByte
	p.RefInputsCostPerMultiAssetPolicy = refInputsCostPerMultiAssetByte
	p.PerasHealingFactor, p.PerasQuorumThresholdSafetyMargin = defaultDijkstraPerasIntervals(
		p.PerasHealingFactor,
		p.PerasQuorumThresholdSafetyMargin,
	)
	if err := validateDijkstraCurrentPerasParameterDomains(
		p.PerasHealingFactor,
		p.PerasQuorumThresholdSafetyMargin,
	); err != nil {
		return nil, fmt.Errorf(
			"DijkstraProtocolParameters.MarshalCBOR: validate dijkstra current peras parameter domains: %w",
			err,
		)
	}
	encoded, err := cbor.Encode(p.toCbor())
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraProtocolParameters.MarshalCBOR: encode dijkstraProtocolParametersCbor: %w",
			err,
		)
	}
	return common.ReplaceCostModelsArrayItem(
		encoded,
		dijkstraCostModelsIndex,
		p.CostModels,
	)
}

// dijkstraCostModelsIndex is the position of CostModels in the encoded
// dijkstraProtocolParametersCbor array.
const dijkstraCostModelsIndex = 15

func defaultDijkstraPerasIntervals(
	healingFactor *cbor.Rat,
	safetyMargin *cbor.Rat,
) (*cbor.Rat, *cbor.Rat) {
	if healingFactor == nil {
		healingFactor = &cbor.Rat{Rat: new(big.Rat).SetFrac(
			big.NewInt(1),
			new(big.Int).Exp(big.NewInt(10), big.NewInt(19), nil),
		)}
	}
	if safetyMargin == nil {
		safetyMargin = &cbor.Rat{Rat: big.NewRat(0, 1)}
	}
	return healingFactor, safetyMargin
}

func (p *DijkstraProtocolParameters) toCbor() dijkstraProtocolParametersCbor {
	return dijkstraProtocolParametersCbor{
		MinFeeA:                          p.MinFeeA,
		MinFeeB:                          p.MinFeeB,
		MaxBlockBodySize:                 p.MaxBlockBodySize,
		MaxTxSize:                        p.MaxTxSize,
		MaxBlockHeaderSize:               p.MaxBlockHeaderSize,
		KeyDeposit:                       p.KeyDeposit,
		PoolDeposit:                      p.PoolDeposit,
		MaxEpoch:                         p.MaxEpoch,
		NOpt:                             p.NOpt,
		A0:                               p.A0,
		Rho:                              p.Rho,
		Tau:                              p.Tau,
		ProtocolVersion:                  p.ProtocolVersion,
		MinPoolCost:                      p.MinPoolCost,
		AdaPerUtxoByte:                   p.AdaPerUtxoByte,
		CostModels:                       p.CostModels,
		ExecutionCosts:                   p.ExecutionCosts,
		MaxTxExUnits:                     p.MaxTxExUnits,
		MaxBlockExUnits:                  p.MaxBlockExUnits,
		MaxValueSize:                     p.MaxValueSize,
		CollateralPercentage:             p.CollateralPercentage,
		MaxCollateralInputs:              p.MaxCollateralInputs,
		PoolVotingThresholds:             p.PoolVotingThresholds,
		DRepVotingThresholds:             p.DRepVotingThresholds,
		MinCommitteeSize:                 p.MinCommitteeSize,
		CommitteeTermLimit:               p.CommitteeTermLimit,
		GovActionValidityPeriod:          p.GovActionValidityPeriod,
		GovActionDeposit:                 p.GovActionDeposit,
		DRepDeposit:                      p.DRepDeposit,
		DRepInactivityPeriod:             p.DRepInactivityPeriod,
		MinFeeRefScriptCostPerByte:       p.MinFeeRefScriptCostPerByte,
		MaxRefScriptSizePerBlock:         p.MaxRefScriptSizePerBlock,
		MaxRefScriptSizePerTx:            p.MaxRefScriptSizePerTx,
		RefScriptCostStride:              p.RefScriptCostStride,
		RefScriptCostMultiplier:          p.RefScriptCostMultiplier,
		MaxPledgeLeverage:                p.MaxPledgeLeverage,
		MinPoolMargin:                    p.MinPoolMargin,
		LeiosAnnouncementPeriodLength:    p.LeiosAnnouncementPeriodLength,
		LeiosVotePeriodLength:            p.LeiosVotePeriodLength,
		LeiosDiffusionPeriodLength:       p.LeiosDiffusionPeriodLength,
		LeiosCommitteeSize:               p.LeiosCommitteeSize,
		LeiosQuorumStakeThreshold:        p.LeiosQuorumStakeThreshold,
		MaxEndorserBlockReferencesSize:   p.MaxEndorserBlockReferencesSize,
		MaxEndorserBlockTxsSize:          p.MaxEndorserBlockTxsSize,
		MaxEndorserBlockExUnits:          p.MaxEndorserBlockExUnits,
		MaxRefScriptSizePerEndorserBlock: p.MaxRefScriptSizePerEndorserBlock,
		PerasMinCandidateBlockAge:        p.PerasMinCandidateBlockAge,
		PerasHealingFactor:               p.PerasHealingFactor,
		PerasCertBoost:                   p.PerasCertBoost,
		PerasTargetCommitteeSize:         p.PerasTargetCommitteeSize,
		PerasBootstrapRound: perasBootstrapRoundToCbor(
			p.PerasBootstrapRound,
		),
		PerasQuorumThresholdSafetyMargin: p.PerasQuorumThresholdSafetyMargin,
		RefInputsCostPerMultiAssetByte:   p.refInputsCostPerMultiAssetByte(),
		RefInputsCostPerDatumByte:        p.RefInputsCostPerDatumByte,
	}
}

func perasBootstrapRoundToCbor(round *uint32) []uint32 {
	if round == nil {
		return []uint32{}
	}
	return []uint32{*round}
}

// Update validates and applies a Dijkstra protocol-parameter update. It is
// equivalent to ApplyUpdate; on error the parameters are left unchanged.
func (p *DijkstraProtocolParameters) Update(
	paramUpdate *DijkstraProtocolParameterUpdate,
) error {
	return p.ApplyUpdate(paramUpdate)
}

func (p *DijkstraProtocolParameters) updateUnchecked(
	paramUpdate *DijkstraProtocolParameterUpdate,
) error {
	if paramUpdate == nil {
		return nil
	}
	if err := p.ConwayProtocolParameters.Update(
		paramUpdate.conwayUpdate(),
	); err != nil {
		return err
	}
	if paramUpdate.MaxRefScriptSizePerBlock != nil {
		p.MaxRefScriptSizePerBlock = *paramUpdate.MaxRefScriptSizePerBlock
	}
	if paramUpdate.MaxRefScriptSizePerTx != nil {
		p.MaxRefScriptSizePerTx = *paramUpdate.MaxRefScriptSizePerTx
	}
	if paramUpdate.RefScriptCostStride != nil {
		p.RefScriptCostStride = *paramUpdate.RefScriptCostStride
	}
	if paramUpdate.RefScriptCostMultiplier != nil {
		p.RefScriptCostMultiplier = paramUpdate.RefScriptCostMultiplier
	}
	if paramUpdate.MaxPledgeLeverageSet ||
		paramUpdate.MaxPledgeLeverage != nil {
		p.MaxPledgeLeverage = paramUpdate.MaxPledgeLeverage
	}
	if paramUpdate.MinPoolMargin != nil {
		p.MinPoolMargin = paramUpdate.MinPoolMargin
	}
	if paramUpdate.LeiosAnnouncementPeriodLength != nil {
		p.LeiosAnnouncementPeriodLength = *paramUpdate.LeiosAnnouncementPeriodLength
	}
	if paramUpdate.LeiosVotePeriodLength != nil {
		p.LeiosVotePeriodLength = *paramUpdate.LeiosVotePeriodLength
	}
	if paramUpdate.LeiosDiffusionPeriodLength != nil {
		p.LeiosDiffusionPeriodLength = *paramUpdate.LeiosDiffusionPeriodLength
	}
	if paramUpdate.LeiosCommitteeSize != nil {
		p.LeiosCommitteeSize = *paramUpdate.LeiosCommitteeSize
	}
	if paramUpdate.LeiosQuorumStakeThreshold != nil {
		p.LeiosQuorumStakeThreshold = paramUpdate.LeiosQuorumStakeThreshold
	}
	if paramUpdate.MaxEndorserBlockReferencesSize != nil {
		p.MaxEndorserBlockReferencesSize = *paramUpdate.MaxEndorserBlockReferencesSize
	}
	if paramUpdate.MaxEndorserBlockTxsSize != nil {
		p.MaxEndorserBlockTxsSize = *paramUpdate.MaxEndorserBlockTxsSize
	}
	if paramUpdate.MaxEndorserBlockExUnits != nil {
		p.MaxEndorserBlockExUnits = *paramUpdate.MaxEndorserBlockExUnits
	}
	if paramUpdate.MaxRefScriptSizePerEndorserBlock != nil {
		p.MaxRefScriptSizePerEndorserBlock = *paramUpdate.MaxRefScriptSizePerEndorserBlock
	}
	if paramUpdate.PerasMinCandidateBlockAge != nil {
		p.PerasMinCandidateBlockAge = *paramUpdate.PerasMinCandidateBlockAge
	}
	if paramUpdate.PerasHealingFactor != nil {
		p.PerasHealingFactor = copyRat(paramUpdate.PerasHealingFactor)
	}
	if paramUpdate.PerasCertBoost != nil {
		p.PerasCertBoost = *paramUpdate.PerasCertBoost
	}
	if paramUpdate.PerasTargetCommitteeSize != nil {
		p.PerasTargetCommitteeSize = *paramUpdate.PerasTargetCommitteeSize
	}
	if paramUpdate.PerasBootstrapRoundSet ||
		paramUpdate.PerasBootstrapRound != nil {
		p.PerasBootstrapRound = copyUint32(paramUpdate.PerasBootstrapRound)
	}
	if paramUpdate.PerasQuorumThresholdSafetyMargin != nil {
		p.PerasQuorumThresholdSafetyMargin = copyRat(
			paramUpdate.PerasQuorumThresholdSafetyMargin,
		)
	}
	if value := paramUpdate.refInputsCostPerMultiAssetByte(); value != nil {
		p.RefInputsCostPerMultiAssetByte = *value
		p.RefInputsCostPerMultiAssetPolicy = *value
	}
	if paramUpdate.RefInputsCostPerDatumByte != nil {
		p.RefInputsCostPerDatumByte = *paramUpdate.RefInputsCostPerDatumByte
	}
	return nil
}

func (p *DijkstraProtocolParameters) ApplyUpdate(
	paramUpdate *DijkstraProtocolParameterUpdate,
) error {
	if paramUpdate == nil {
		return nil
	}
	if err := validateDijkstraProtocolParameterUpdateDomains(paramUpdate); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.ApplyUpdate: validate dijkstra protocol parameter update domains: %w",
			err,
		)
	}
	committeeStakeCoverage := p.CommitteeStakeCoverage
	if paramUpdate.CommitteeStakeCoverage != nil {
		committeeStakeCoverage = paramUpdate.CommitteeStakeCoverage
	}
	quorumStakeThreshold := p.QuorumStakeThreshold
	if paramUpdate.QuorumStakeThreshold != nil {
		quorumStakeThreshold = paramUpdate.QuorumStakeThreshold
	}
	if err := validateLeiosCommitteeStakeParameters(
		committeeStakeCoverage,
		quorumStakeThreshold,
	); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.ApplyUpdate: validate leios committee stake parameters: %w",
			err,
		)
	}
	return p.updateUnchecked(paramUpdate)
}

func (p *DijkstraProtocolParameters) ValidateLeiosCommitteeParameters() error {
	return validateLeiosCommitteeStakeParameters(
		p.CommitteeStakeCoverage,
		p.QuorumStakeThreshold,
	)
}

func (p *DijkstraProtocolParameters) UtxorpcV1Alpha() (*utxorpc.PParams, error) {
	return p.ConwayProtocolParameters.UtxorpcV1Alpha()
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (p *DijkstraProtocolParameters) Utxorpc() (*utxorpc.PParams, error) {
	return p.UtxorpcV1Alpha()
}

func (p *DijkstraProtocolParameters) KeyDepositAmount() *big.Int {
	return p.ConwayProtocolParameters.KeyDepositAmount()
}

func (p *DijkstraProtocolParameters) PoolDepositAmount() *big.Int {
	return p.ConwayProtocolParameters.PoolDepositAmount()
}

func (p *DijkstraProtocolParameters) MinPoolCostAmount() *big.Int {
	return p.ConwayProtocolParameters.MinPoolCostAmount()
}

func (p *DijkstraProtocolParameters) AdaPerUtxoByteAmount() *big.Int {
	return p.ConwayProtocolParameters.AdaPerUtxoByteAmount()
}

func (p *DijkstraProtocolParameters) GovActionDepositAmount() *big.Int {
	return p.ConwayProtocolParameters.GovActionDepositAmount()
}

func (p *DijkstraProtocolParameters) DRepDepositAmount() *big.Int {
	return p.ConwayProtocolParameters.DRepDepositAmount()
}

type DijkstraProtocolParameterUpdate struct {
	cbor.DecodeStoreCbor
	MinFeeA                          *uint                                     `cbor:"0,keyasint"`
	MinFeeB                          *uint                                     `cbor:"1,keyasint"`
	MaxBlockBodySize                 *uint                                     `cbor:"2,keyasint"`
	MaxTxSize                        *uint                                     `cbor:"3,keyasint"`
	MaxBlockHeaderSize               *uint                                     `cbor:"4,keyasint"`
	KeyDeposit                       *uint                                     `cbor:"5,keyasint"`
	PoolDeposit                      *uint                                     `cbor:"6,keyasint"`
	MaxEpoch                         *uint                                     `cbor:"7,keyasint"`
	NOpt                             *uint                                     `cbor:"8,keyasint"`
	A0                               *cbor.Rat                                 `cbor:"9,keyasint"`
	Rho                              *cbor.Rat                                 `cbor:"10,keyasint"`
	Tau                              *cbor.Rat                                 `cbor:"11,keyasint"`
	ProtocolVersion                  *common.ProtocolParametersProtocolVersion `cbor:"14,keyasint"`
	MinPoolCost                      *uint64                                   `cbor:"16,keyasint"`
	AdaPerUtxoByte                   *uint64                                   `cbor:"17,keyasint"`
	CostModels                       map[uint][]int64                          `cbor:"18,keyasint"`
	ExecutionCosts                   *common.ExUnitPrice                       `cbor:"19,keyasint"`
	MaxTxExUnits                     *common.ExUnits                           `cbor:"20,keyasint"`
	MaxBlockExUnits                  *common.ExUnits                           `cbor:"21,keyasint"`
	MaxValueSize                     *uint                                     `cbor:"22,keyasint"`
	CollateralPercentage             *uint                                     `cbor:"23,keyasint"`
	MaxCollateralInputs              *uint                                     `cbor:"24,keyasint"`
	PoolVotingThresholds             *conway.PoolVotingThresholds              `cbor:"25,keyasint"`
	DRepVotingThresholds             *conway.DRepVotingThresholds              `cbor:"26,keyasint"`
	MinCommitteeSize                 *uint                                     `cbor:"27,keyasint"`
	CommitteeTermLimit               *uint64                                   `cbor:"28,keyasint"`
	GovActionValidityPeriod          *uint64                                   `cbor:"29,keyasint"`
	GovActionDeposit                 *uint64                                   `cbor:"30,keyasint"`
	DRepDeposit                      *uint64                                   `cbor:"31,keyasint"`
	DRepInactivityPeriod             *uint64                                   `cbor:"32,keyasint"`
	MinFeeRefScriptCostPerByte       *cbor.Rat                                 `cbor:"33,keyasint"`
	MaxRefScriptSizePerBlock         *uint32                                   `cbor:"34,keyasint"`
	MaxRefScriptSizePerTx            *uint32                                   `cbor:"35,keyasint"`
	RefScriptCostStride              *uint32                                   `cbor:"36,keyasint"`
	RefScriptCostMultiplier          *cbor.Rat                                 `cbor:"37,keyasint"`
	MaxPledgeLeverage                *cbor.Rat                                 `cbor:"38,keyasint"`
	MaxPledgeLeverageSet             bool                                      `cbor:"-"`
	MinPoolMargin                    *cbor.Rat                                 `cbor:"39,keyasint"`
	LeiosAnnouncementPeriodLength    *uint32                                   `cbor:"40,keyasint"`
	LeiosVotePeriodLength            *uint32                                   `cbor:"41,keyasint"`
	LeiosDiffusionPeriodLength       *uint32                                   `cbor:"42,keyasint"`
	LeiosCommitteeSize               *uint16                                   `cbor:"43,keyasint"`
	LeiosQuorumStakeThreshold        *cbor.Rat                                 `cbor:"44,keyasint"`
	MaxEndorserBlockReferencesSize   *uint32                                   `cbor:"45,keyasint"`
	MaxEndorserBlockTxsSize          *uint32                                   `cbor:"46,keyasint"`
	MaxEndorserBlockExUnits          *common.ExUnits                           `cbor:"47,keyasint"`
	MaxRefScriptSizePerEndorserBlock *uint32                                   `cbor:"48,keyasint"`
	PerasMinCandidateBlockAge        *uint32                                   `cbor:"49,keyasint"`
	PerasHealingFactor               *cbor.Rat                                 `cbor:"50,keyasint"`
	PerasCertBoost                   *uint16                                   `cbor:"51,keyasint"`
	PerasTargetCommitteeSize         *uint16                                   `cbor:"52,keyasint"`
	PerasBootstrapRound              *uint32                                   `cbor:"53,keyasint"`
	PerasBootstrapRoundSet           bool                                      `cbor:"-"`
	PerasQuorumThresholdSafetyMargin *cbor.Rat                                 `cbor:"54,keyasint"`
	RefInputsCostPerMultiAssetByte   *uint64                                   `cbor:"55,keyasint"`
	RefInputsCostPerDatumByte        *uint64                                   `cbor:"56,keyasint"`
	// These genesis-only settings are retained for source compatibility with
	// local Leios prototype configuration. They are not ledger parameters.
	CommitteeStakeCoverage *cbor.Rat `cbor:"-"`
	QuorumStakeThreshold   *cbor.Rat `cbor:"-"`
	// Deprecated: use RefInputsCostPerMultiAssetByte.
	RefInputsCostPerMultiAssetPolicy *uint64 `cbor:"-"`
}

func (u DijkstraProtocolParameterUpdate) refInputsCostPerMultiAssetByteChecked() (
	*uint64,
	error,
) {
	if u.RefInputsCostPerMultiAssetByte != nil &&
		u.RefInputsCostPerMultiAssetPolicy != nil &&
		*u.RefInputsCostPerMultiAssetByte !=
			*u.RefInputsCostPerMultiAssetPolicy {
		return nil, errRefInputsCostPerMultiAssetNameConflict
	}
	if u.RefInputsCostPerMultiAssetByte != nil {
		return u.RefInputsCostPerMultiAssetByte, nil
	}
	return u.RefInputsCostPerMultiAssetPolicy, nil
}

func (u DijkstraProtocolParameterUpdate) refInputsCostPerMultiAssetByte() *uint64 {
	if u.RefInputsCostPerMultiAssetByte != nil {
		return u.RefInputsCostPerMultiAssetByte
	}
	return u.RefInputsCostPerMultiAssetPolicy
}

func (DijkstraProtocolParameterUpdate) IsProtocolParameterUpdate() {}

func (u *DijkstraProtocolParameterUpdate) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := definiteLengthForm(wireCbor)
	if err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameterUpdate.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	type tDijkstraProtocolParameterUpdate DijkstraProtocolParameterUpdate
	var tmp tDijkstraProtocolParameterUpdate
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameterUpdate.UnmarshalCBOR: decode tDijkstraProtocolParameterUpdate: %w",
			err,
		)
	}
	fields, _, err := cbor.DecodeRawMap[int](cborData)
	if err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameterUpdate.UnmarshalCBOR: cbor decode raw map: %w",
			err,
		)
	}
	if raw, ok := fields[38]; ok {
		tmp.MaxPledgeLeverageSet = true
		if len(raw) == 1 && raw[0] == 0xf7 {
			return errors.New("maxPledgeLeverage cannot be undefined")
		}
	}
	if raw, ok := fields[53]; ok {
		tmp.PerasBootstrapRoundSet = true
		if len(raw) == 1 && raw[0] == 0xf7 {
			return errors.New("perasBootstrapRound cannot be undefined")
		}
	}
	for _, key := range []int{9, 10, 11, 33, 37, 38, 39, 44, 50, 54} {
		if raw, ok := fields[key]; ok {
			if key == 38 && len(raw) == 1 && raw[0] == 0xf6 {
				continue
			}
			if err := common.ValidateNonNegativeBoundedRatCBORForVersion(raw, 12); err != nil {
				return fmt.Errorf(
					"dijkstra protocol parameter tag %d: %w",
					key,
					err,
				)
			}
		}
	}
	for _, key := range []int{19, 25, 26} {
		if raw, ok := fields[key]; ok {
			if err := common.ValidateNonNegativeBoundedRatArrayCBORForVersion(
				raw,
				12,
			); err != nil {
				return fmt.Errorf(
					"dijkstra protocol parameter tag %d: %w",
					key,
					err,
				)
			}
		}
	}
	for key, raw := range fields {
		if key >= 34 && key <= 56 && key != 38 && key != 53 &&
			(len(raw) == 1 && (raw[0] == 0xf6 || raw[0] == 0xf7)) {
			return fmt.Errorf(
				"dijkstra protocol parameter tag %d cannot be null or undefined",
				key,
			)
		}
	}
	for key := range fields {
		if key > 33 {
			delete(fields, key)
		}
	}
	inheritedCbor, err := cbor.Encode(fields)
	if err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameterUpdate.UnmarshalCBOR: encode CBOR map: %w",
			err,
		)
	}
	var inherited conway.ConwayProtocolParameterUpdate
	if err := inherited.UnmarshalCBOR(inheritedCbor); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameterUpdate.UnmarshalCBOR: decode conway.ConwayProtocolParameterUpdate: %w",
			err,
		)
	}
	if err := validateDijkstraProtocolParameterUpdateDomains(
		(*DijkstraProtocolParameterUpdate)(&tmp),
	); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameterUpdate.UnmarshalCBOR: validate dijkstra protocol parameter update domains: %w",
			err,
		)
	}
	*u = DijkstraProtocolParameterUpdate(tmp)
	u.RefInputsCostPerMultiAssetPolicy = u.RefInputsCostPerMultiAssetByte
	u.SetCbor(wireCbor)
	return nil
}

func (u DijkstraProtocolParameterUpdate) Cbor() []byte {
	return u.DecodeStoreCbor.Cbor()
}

func (u DijkstraProtocolParameterUpdate) MarshalCBOR() ([]byte, error) {
	if err := validateLeiosGenesisOnlyParameters(&u); err != nil {
		return nil, fmt.Errorf(
			"DijkstraProtocolParameterUpdate.MarshalCBOR: validate leios genesis only parameters: %w",
			err,
		)
	}
	if raw := u.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	fields := map[uint]any{}
	if u.MinFeeA != nil {
		fields[0] = *u.MinFeeA
	}
	if u.MinFeeB != nil {
		fields[1] = *u.MinFeeB
	}
	if u.MaxBlockBodySize != nil {
		fields[2] = *u.MaxBlockBodySize
	}
	if u.MaxTxSize != nil {
		fields[3] = *u.MaxTxSize
	}
	if u.MaxBlockHeaderSize != nil {
		fields[4] = *u.MaxBlockHeaderSize
	}
	if u.KeyDeposit != nil {
		fields[5] = *u.KeyDeposit
	}
	if u.PoolDeposit != nil {
		fields[6] = *u.PoolDeposit
	}
	if u.MaxEpoch != nil {
		fields[7] = *u.MaxEpoch
	}
	if u.NOpt != nil {
		fields[8] = *u.NOpt
	}
	if u.A0 != nil {
		fields[9] = u.A0
	}
	if u.Rho != nil {
		fields[10] = u.Rho
	}
	if u.Tau != nil {
		fields[11] = u.Tau
	}
	if u.ProtocolVersion != nil {
		fields[14] = *u.ProtocolVersion
	}
	if u.MinPoolCost != nil {
		fields[16] = *u.MinPoolCost
	}
	if u.AdaPerUtxoByte != nil {
		fields[17] = *u.AdaPerUtxoByte
	}
	if u.CostModels != nil {
		costModels, err := common.EncodeCostModels(u.CostModels)
		if err != nil {
			return nil, fmt.Errorf(
				"DijkstraProtocolParameterUpdate.MarshalCBOR: encode CBOR map: %w",
				err,
			)
		}
		fields[18] = cbor.RawMessage(costModels)
	}
	if u.ExecutionCosts != nil {
		fields[19] = *u.ExecutionCosts
	}
	if u.MaxTxExUnits != nil {
		fields[20] = *u.MaxTxExUnits
	}
	if u.MaxBlockExUnits != nil {
		fields[21] = *u.MaxBlockExUnits
	}
	if u.MaxValueSize != nil {
		fields[22] = *u.MaxValueSize
	}
	if u.CollateralPercentage != nil {
		fields[23] = *u.CollateralPercentage
	}
	if u.MaxCollateralInputs != nil {
		fields[24] = *u.MaxCollateralInputs
	}
	if u.PoolVotingThresholds != nil {
		fields[25] = *u.PoolVotingThresholds
	}
	if u.DRepVotingThresholds != nil {
		fields[26] = *u.DRepVotingThresholds
	}
	if u.MinCommitteeSize != nil {
		fields[27] = *u.MinCommitteeSize
	}
	if u.CommitteeTermLimit != nil {
		fields[28] = *u.CommitteeTermLimit
	}
	if u.GovActionValidityPeriod != nil {
		fields[29] = *u.GovActionValidityPeriod
	}
	if u.GovActionDeposit != nil {
		fields[30] = *u.GovActionDeposit
	}
	if u.DRepDeposit != nil {
		fields[31] = *u.DRepDeposit
	}
	if u.DRepInactivityPeriod != nil {
		fields[32] = *u.DRepInactivityPeriod
	}
	if u.MinFeeRefScriptCostPerByte != nil {
		fields[33] = u.MinFeeRefScriptCostPerByte
	}
	if u.MaxRefScriptSizePerBlock != nil {
		fields[34] = *u.MaxRefScriptSizePerBlock
	}
	if u.MaxRefScriptSizePerTx != nil {
		fields[35] = *u.MaxRefScriptSizePerTx
	}
	if u.RefScriptCostStride != nil {
		fields[36] = *u.RefScriptCostStride
	}
	if u.RefScriptCostMultiplier != nil {
		fields[37] = u.RefScriptCostMultiplier
	}
	if u.MaxPledgeLeverageSet || u.MaxPledgeLeverage != nil {
		fields[38] = u.MaxPledgeLeverage
	}
	if u.MinPoolMargin != nil {
		fields[39] = u.MinPoolMargin
	}
	if u.LeiosAnnouncementPeriodLength != nil {
		fields[40] = *u.LeiosAnnouncementPeriodLength
	}
	if u.LeiosVotePeriodLength != nil {
		fields[41] = *u.LeiosVotePeriodLength
	}
	if u.LeiosDiffusionPeriodLength != nil {
		fields[42] = *u.LeiosDiffusionPeriodLength
	}
	if u.LeiosCommitteeSize != nil {
		fields[43] = *u.LeiosCommitteeSize
	}
	if u.LeiosQuorumStakeThreshold != nil {
		fields[44] = u.LeiosQuorumStakeThreshold
	}
	if u.MaxEndorserBlockReferencesSize != nil {
		fields[45] = *u.MaxEndorserBlockReferencesSize
	}
	if u.MaxEndorserBlockTxsSize != nil {
		fields[46] = *u.MaxEndorserBlockTxsSize
	}
	if u.MaxEndorserBlockExUnits != nil {
		fields[47] = *u.MaxEndorserBlockExUnits
	}
	if u.MaxRefScriptSizePerEndorserBlock != nil {
		fields[48] = *u.MaxRefScriptSizePerEndorserBlock
	}
	if u.PerasMinCandidateBlockAge != nil {
		fields[49] = *u.PerasMinCandidateBlockAge
	}
	if u.PerasHealingFactor != nil {
		fields[50] = u.PerasHealingFactor
	}
	if u.PerasCertBoost != nil {
		fields[51] = *u.PerasCertBoost
	}
	if u.PerasTargetCommitteeSize != nil {
		fields[52] = *u.PerasTargetCommitteeSize
	}
	if u.PerasBootstrapRoundSet || u.PerasBootstrapRound != nil {
		fields[53] = u.PerasBootstrapRound
	}
	if u.PerasQuorumThresholdSafetyMargin != nil {
		fields[54] = u.PerasQuorumThresholdSafetyMargin
	}
	refInputsCostPerMultiAssetByte, err := u.refInputsCostPerMultiAssetByteChecked()
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraProtocolParameterUpdate.MarshalCBOR: ref inputs cost per multi asset byte checked: %w",
			err,
		)
	}
	if refInputsCostPerMultiAssetByte != nil {
		fields[55] = *refInputsCostPerMultiAssetByte
	}
	if u.RefInputsCostPerDatumByte != nil {
		fields[56] = *u.RefInputsCostPerDatumByte
	}
	return cbor.Encode(fields)
}

func validateLeiosGenesisOnlyParameters(
	update *DijkstraProtocolParameterUpdate,
) error {
	if update != nil && (update.CommitteeStakeCoverage != nil ||
		update.QuorumStakeThreshold != nil) {
		return errors.New(
			"leios committee stake coverage and legacy quorum stake threshold " +
				"are genesis-only settings, not protocol parameter updates",
		)
	}
	return nil
}

func (u DijkstraProtocolParameterUpdate) hasUpdate() bool {
	return u.MinFeeA != nil ||
		u.MinFeeB != nil ||
		u.MaxBlockBodySize != nil ||
		u.MaxTxSize != nil ||
		u.MaxBlockHeaderSize != nil ||
		u.KeyDeposit != nil ||
		u.PoolDeposit != nil ||
		u.MaxEpoch != nil ||
		u.NOpt != nil ||
		u.A0 != nil ||
		u.Rho != nil ||
		u.Tau != nil ||
		u.ProtocolVersion != nil ||
		u.MinPoolCost != nil ||
		u.AdaPerUtxoByte != nil ||
		len(u.CostModels) > 0 ||
		u.ExecutionCosts != nil ||
		u.MaxTxExUnits != nil ||
		u.MaxBlockExUnits != nil ||
		u.MaxValueSize != nil ||
		u.CollateralPercentage != nil ||
		u.MaxCollateralInputs != nil ||
		u.PoolVotingThresholds != nil ||
		u.DRepVotingThresholds != nil ||
		u.MinCommitteeSize != nil ||
		u.CommitteeTermLimit != nil ||
		u.GovActionValidityPeriod != nil ||
		u.GovActionDeposit != nil ||
		u.DRepDeposit != nil ||
		u.DRepInactivityPeriod != nil ||
		u.MinFeeRefScriptCostPerByte != nil ||
		u.MaxRefScriptSizePerBlock != nil ||
		u.MaxRefScriptSizePerTx != nil ||
		u.RefScriptCostStride != nil ||
		u.RefScriptCostMultiplier != nil ||
		u.MaxPledgeLeverageSet ||
		u.MaxPledgeLeverage != nil ||
		u.MinPoolMargin != nil ||
		u.LeiosAnnouncementPeriodLength != nil ||
		u.LeiosVotePeriodLength != nil ||
		u.LeiosDiffusionPeriodLength != nil ||
		u.LeiosCommitteeSize != nil ||
		u.LeiosQuorumStakeThreshold != nil ||
		u.MaxEndorserBlockReferencesSize != nil ||
		u.MaxEndorserBlockTxsSize != nil ||
		u.MaxEndorserBlockExUnits != nil ||
		u.MaxRefScriptSizePerEndorserBlock != nil ||
		u.PerasMinCandidateBlockAge != nil ||
		u.PerasHealingFactor != nil ||
		u.PerasCertBoost != nil ||
		u.PerasTargetCommitteeSize != nil ||
		u.PerasBootstrapRoundSet ||
		u.PerasBootstrapRound != nil ||
		u.PerasQuorumThresholdSafetyMargin != nil ||
		u.RefInputsCostPerMultiAssetByte != nil ||
		u.RefInputsCostPerMultiAssetPolicy != nil ||
		u.RefInputsCostPerDatumByte != nil ||
		u.CommitteeStakeCoverage != nil ||
		u.QuorumStakeThreshold != nil
}

// ToPlutusData converts the update to PlutusData. It returns an error if the
// cost models contain a language ID outside the Word8 domain, so the result
// never differs from the update.
func (u DijkstraProtocolParameterUpdate) ToPlutusData() (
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
func (u DijkstraProtocolParameterUpdate) plutusData(
	costModels data.PlutusData,
) data.PlutusData {
	tmpPairs := make([][2]data.PlutusData, 0, 45)
	push := func(idx int, pd data.PlutusData) {
		tmpPairs = append(
			tmpPairs,
			[2]data.PlutusData{
				data.NewInteger(new(big.Int).SetInt64(int64(idx))),
				pd,
			},
		)
	}
	pushRat := func(idx int, r *cbor.Rat) {
		push(idx,
			data.NewList(
				data.NewInteger(r.Num()),
				data.NewInteger(r.Denom()),
			),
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
		pushRat(9, u.A0)
	}
	if u.Rho != nil {
		pushRat(10, u.Rho)
	}
	if u.Tau != nil {
		pushRat(11, u.Tau)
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
		pushRat(33, u.MinFeeRefScriptCostPerByte)
	}
	if u.MaxRefScriptSizePerBlock != nil {
		push(
			34,
			data.NewInteger(new(big.Int).SetUint64(
				uint64(*u.MaxRefScriptSizePerBlock),
			)),
		)
	}
	if u.MaxRefScriptSizePerTx != nil {
		push(
			35,
			data.NewInteger(new(big.Int).SetUint64(
				uint64(*u.MaxRefScriptSizePerTx),
			)),
		)
	}
	if u.RefScriptCostStride != nil {
		push(
			36,
			data.NewInteger(new(big.Int).SetUint64(
				uint64(*u.RefScriptCostStride),
			)),
		)
	}
	if u.RefScriptCostMultiplier != nil {
		pushRat(37, u.RefScriptCostMultiplier)
	}
	if u.MaxPledgeLeverageSet || u.MaxPledgeLeverage != nil {
		if u.MaxPledgeLeverage == nil {
			push(38, data.NewConstr(1))
		} else {
			push(38, data.NewConstr(0, data.NewList(
				data.NewInteger(u.MaxPledgeLeverage.Num()),
				data.NewInteger(u.MaxPledgeLeverage.Denom()),
			)))
		}
	}
	if u.MinPoolMargin != nil {
		pushRat(39, u.MinPoolMargin)
	}
	if u.LeiosAnnouncementPeriodLength != nil {
		push(
			40,
			data.NewInteger(
				new(
					big.Int,
				).SetUint64(uint64(*u.LeiosAnnouncementPeriodLength)),
			),
		)
	}
	if u.LeiosVotePeriodLength != nil {
		push(
			41,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.LeiosVotePeriodLength)),
			),
		)
	}
	if u.LeiosDiffusionPeriodLength != nil {
		push(
			42,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.LeiosDiffusionPeriodLength)),
			),
		)
	}
	if u.LeiosCommitteeSize != nil {
		push(
			43,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.LeiosCommitteeSize)),
			),
		)
	}
	if u.LeiosQuorumStakeThreshold != nil {
		pushRat(44, u.LeiosQuorumStakeThreshold)
	}
	if u.MaxEndorserBlockReferencesSize != nil {
		push(
			45,
			data.NewInteger(
				new(
					big.Int,
				).SetUint64(uint64(*u.MaxEndorserBlockReferencesSize)),
			),
		)
	}
	if u.MaxEndorserBlockTxsSize != nil {
		push(
			46,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.MaxEndorserBlockTxsSize)),
			),
		)
	}
	if u.MaxEndorserBlockExUnits != nil {
		push(47, data.NewList(
			data.NewInteger(big.NewInt(u.MaxEndorserBlockExUnits.Memory)),
			data.NewInteger(big.NewInt(u.MaxEndorserBlockExUnits.Steps)),
		))
	}
	if u.MaxRefScriptSizePerEndorserBlock != nil {
		push(
			48,
			data.NewInteger(
				new(
					big.Int,
				).SetUint64(uint64(*u.MaxRefScriptSizePerEndorserBlock)),
			),
		)
	}
	if u.PerasMinCandidateBlockAge != nil {
		push(
			49,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.PerasMinCandidateBlockAge)),
			),
		)
	}
	if u.PerasHealingFactor != nil {
		pushRat(50, u.PerasHealingFactor)
	}
	if u.PerasCertBoost != nil {
		push(
			51,
			data.NewInteger(new(big.Int).SetUint64(uint64(*u.PerasCertBoost))),
		)
	}
	if u.PerasTargetCommitteeSize != nil {
		push(
			52,
			data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.PerasTargetCommitteeSize)),
			),
		)
	}
	if u.PerasBootstrapRoundSet || u.PerasBootstrapRound != nil {
		if u.PerasBootstrapRound == nil {
			push(53, data.NewConstr(1))
		} else {
			push(53, data.NewConstr(0, data.NewInteger(
				new(big.Int).SetUint64(uint64(*u.PerasBootstrapRound)),
			)))
		}
	}
	if u.PerasQuorumThresholdSafetyMargin != nil {
		pushRat(54, u.PerasQuorumThresholdSafetyMargin)
	}
	if value := u.refInputsCostPerMultiAssetByte(); value != nil {
		push(
			55,
			data.NewInteger(
				new(big.Int).SetUint64(*value),
			),
		)
	}
	if u.RefInputsCostPerDatumByte != nil {
		push(
			56,
			data.NewInteger(
				new(big.Int).SetUint64(*u.RefInputsCostPerDatumByte),
			),
		)
	}
	return data.NewMap(tmpPairs)
}

func (u DijkstraProtocolParameterUpdate) conwayUpdate() *conway.ConwayProtocolParameterUpdate {
	return &conway.ConwayProtocolParameterUpdate{
		MinFeeA:                    u.MinFeeA,
		MinFeeB:                    u.MinFeeB,
		MaxBlockBodySize:           u.MaxBlockBodySize,
		MaxTxSize:                  u.MaxTxSize,
		MaxBlockHeaderSize:         u.MaxBlockHeaderSize,
		KeyDeposit:                 u.KeyDeposit,
		PoolDeposit:                u.PoolDeposit,
		MaxEpoch:                   u.MaxEpoch,
		NOpt:                       u.NOpt,
		A0:                         u.A0,
		Rho:                        u.Rho,
		Tau:                        u.Tau,
		ProtocolVersion:            u.ProtocolVersion,
		MinPoolCost:                u.MinPoolCost,
		AdaPerUtxoByte:             u.AdaPerUtxoByte,
		CostModels:                 u.CostModels,
		ExecutionCosts:             u.ExecutionCosts,
		MaxTxExUnits:               u.MaxTxExUnits,
		MaxBlockExUnits:            u.MaxBlockExUnits,
		MaxValueSize:               u.MaxValueSize,
		CollateralPercentage:       u.CollateralPercentage,
		MaxCollateralInputs:        u.MaxCollateralInputs,
		PoolVotingThresholds:       u.PoolVotingThresholds,
		DRepVotingThresholds:       u.DRepVotingThresholds,
		MinCommitteeSize:           u.MinCommitteeSize,
		CommitteeTermLimit:         u.CommitteeTermLimit,
		GovActionValidityPeriod:    u.GovActionValidityPeriod,
		GovActionDeposit:           u.GovActionDeposit,
		DRepDeposit:                u.DRepDeposit,
		DRepInactivityPeriod:       u.DRepInactivityPeriod,
		MinFeeRefScriptCostPerByte: u.MinFeeRefScriptCostPerByte,
	}
}

var (
	_ common.ProtocolParameters      = (*DijkstraProtocolParameters)(nil)
	_ common.ProtocolParameterUpdate = (*DijkstraProtocolParameterUpdate)(nil)
)
