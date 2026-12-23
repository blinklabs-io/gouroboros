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
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
)

type DijkstraGenesis struct {
	conway.ConwayGenesis
	MaxRefScriptSizePerBlock         uint32             `json:"maxRefScriptSizePerBlock"`
	MaxRefScriptSizePerTx            uint32             `json:"maxRefScriptSizePerTx"`
	RefScriptCostStride              uint32             `json:"refScriptCostStride"`
	RefScriptCostMultiplier          *common.GenesisRat `json:"refScriptCostMultiplier"`
	MaxPledgeLeverage                *common.GenesisRat `json:"maxPledgeLeverage"`
	MinPoolMargin                    *common.GenesisRat `json:"minPoolMargin"`
	PlutusV4CostModel                []int64            `json:"plutusV4CostModel"`
	LeiosAnnouncementPeriodLength    uint32             `json:"leiosAnnouncementPeriodLength"`
	LeiosVotePeriodLength            uint32             `json:"leiosVotePeriodLength"`
	LeiosDiffusionPeriodLength       uint32             `json:"leiosDiffusionPeriodLength"`
	LeiosCommitteeSize               uint16             `json:"leiosCommitteeSize"`
	LeiosQuorumStakeThreshold        *common.GenesisRat `json:"leiosQuorumStakeThreshold"`
	MaxEndorserBlockReferencesSize   uint32             `json:"maxEndorserBlockReferencesSize"`
	MaxEndorserBlockTxsSize          uint32             `json:"maxEndorserBlockTxsSize"`
	MaxEndorserBlockExUnits          common.ExUnits     `json:"maxEndorserBlockExecutionUnits"`
	MaxRefScriptSizePerEndorserBlock uint32             `json:"maxRefScriptSizePerEndorserBlock"`
	PerasMinCandidateBlockAge        uint32             `json:"perasMinCandidateBlockAge"`
	PerasHealingFactor               *common.GenesisRat `json:"perasHealingFactor"`
	PerasCertBoost                   uint16             `json:"perasCertBoost"`
	PerasTargetCommitteeSize         uint16             `json:"perasTargetCommitteeSize"`
	PerasBootstrapRound              *uint32            `json:"perasBootstrapRound"`
	PerasQuorumThresholdSafetyMargin *common.GenesisRat `json:"perasQuorumThresholdSafetyMargin"`
	RefInputsCostPerMultiAssetByte   uint64             `json:"refInputsCostPerMultiAssetByte"`
	RefInputsCostPerDatumByte        uint64             `json:"refInputsCostPerDatumByte"`
	CommitteeStakeCoverage           *common.GenesisRat `json:"committeeStakeCoverage"`
	QuorumStakeThreshold             *common.GenesisRat `json:"quorumStakeThreshold"`
	// Deprecated: use RefInputsCostPerMultiAssetByte.
	RefInputsCostPerMultiAssetPolicy uint64 `json:"-"`
}

func (g *DijkstraGenesis) UnmarshalJSON(data []byte) error {
	type dijkstraGenesisJSON DijkstraGenesis
	var value dijkstraGenesisJSON
	decoded := struct {
		*dijkstraGenesisJSON
		RefInputsCostPerMultiAssetByte   *uint64 `json:"refInputsCostPerMultiAssetByte"`
		RefInputsCostPerMultiAssetPolicy *uint64 `json:"refInputsCostPerMultiAssetPolicy"`
	}{
		dijkstraGenesisJSON: &value,
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return fmt.Errorf("DijkstraGenesis.UnmarshalJSON: decode: %w", err)
	}
	if decoded.RefInputsCostPerMultiAssetByte != nil &&
		decoded.RefInputsCostPerMultiAssetPolicy != nil &&
		*decoded.RefInputsCostPerMultiAssetByte !=
			*decoded.RefInputsCostPerMultiAssetPolicy {
		return errRefInputsCostPerMultiAssetNameConflict
	}
	var cost uint64
	switch {
	case decoded.RefInputsCostPerMultiAssetByte != nil:
		cost = *decoded.RefInputsCostPerMultiAssetByte
	case decoded.RefInputsCostPerMultiAssetPolicy != nil:
		cost = *decoded.RefInputsCostPerMultiAssetPolicy
	}
	value.RefInputsCostPerMultiAssetByte = cost
	value.RefInputsCostPerMultiAssetPolicy = cost
	*g = DijkstraGenesis(value)
	return nil
}

func NewDijkstraGenesisFromReader(r io.Reader) (DijkstraGenesis, error) {
	var ret DijkstraGenesis
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ret); err != nil {
		return ret, fmt.Errorf(
			"NewDijkstraGenesisFromReader: decode DijkstraGenesis: %w",
			err,
		)
	}
	return ret, nil
}

func NewDijkstraGenesisFromFile(path string) (DijkstraGenesis, error) {
	f, err := os.Open(path)
	if err != nil {
		return DijkstraGenesis{}, fmt.Errorf(
			"NewDijkstraGenesisFromFile: os open: %w",
			err,
		)
	}
	defer f.Close()
	return NewDijkstraGenesisFromReader(f)
}

func (p *DijkstraProtocolParameters) UpdateFromGenesis(
	genesis *DijkstraGenesis,
) error {
	if genesis == nil {
		return nil
	}
	refInputsCostPerMultiAssetByte, err := resolveRefInputsCostPerMultiAssetByte(
		genesis.RefInputsCostPerMultiAssetByte,
		genesis.RefInputsCostPerMultiAssetPolicy,
	)
	if err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.UpdateFromGenesis: resolve ref inputs cost per multi asset byte: %w",
			err,
		)
	}
	committeeStakeCoverage := genesisRatToRat(genesis.CommitteeStakeCoverage)
	quorumStakeThreshold := genesisRatToRat(genesis.QuorumStakeThreshold)
	maxPledgeLeverage := genesisRatToRat(genesis.MaxPledgeLeverage)
	minPoolMargin := genesisRatToRat(genesis.MinPoolMargin)
	perasHealingFactor := genesisRatToRat(genesis.PerasHealingFactor)
	perasQuorumThresholdSafetyMargin := genesisRatToRat(
		genesis.PerasQuorumThresholdSafetyMargin,
	)
	perasHealingFactor, perasQuorumThresholdSafetyMargin = defaultDijkstraPerasIntervals(
		perasHealingFactor,
		perasQuorumThresholdSafetyMargin,
	)
	if err := validateDijkstraRewardParameterDomains(
		maxPledgeLeverage,
		minPoolMargin,
	); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.UpdateFromGenesis: validate dijkstra reward parameter domains: %w",
			err,
		)
	}
	if err := validateLeiosCommitteeStakeParameters(
		committeeStakeCoverage,
		quorumStakeThreshold,
	); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.UpdateFromGenesis: validate leios committee stake parameters: %w",
			err,
		)
	}
	if err := validateDijkstraCurrentPerasParameterDomains(
		perasHealingFactor,
		perasQuorumThresholdSafetyMargin,
	); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.UpdateFromGenesis: validate dijkstra current peras parameter domains: %w",
			err,
		)
	}
	if err := p.ConwayProtocolParameters.UpdateFromGenesis(
		&genesis.ConwayGenesis,
	); err != nil {
		return fmt.Errorf(
			"DijkstraProtocolParameters.UpdateFromGenesis: update conway parameters from genesis: %w",
			err,
		)
	}
	if len(genesis.PlutusV4CostModel) > 0 {
		if p.CostModels == nil {
			p.CostModels = make(map[uint][]int64)
		}
		p.CostModels[3] = slices.Clone(genesis.PlutusV4CostModel)
	}
	p.MaxRefScriptSizePerBlock = genesis.MaxRefScriptSizePerBlock
	p.MaxRefScriptSizePerTx = genesis.MaxRefScriptSizePerTx
	p.RefScriptCostStride = genesis.RefScriptCostStride
	p.RefScriptCostMultiplier = genesisRatToRat(genesis.RefScriptCostMultiplier)
	p.MaxPledgeLeverage = maxPledgeLeverage
	p.MinPoolMargin = minPoolMargin
	p.LeiosAnnouncementPeriodLength = genesis.LeiosAnnouncementPeriodLength
	p.LeiosVotePeriodLength = genesis.LeiosVotePeriodLength
	p.LeiosDiffusionPeriodLength = genesis.LeiosDiffusionPeriodLength
	p.LeiosCommitteeSize = genesis.LeiosCommitteeSize
	p.LeiosQuorumStakeThreshold = genesisRatToRat(
		genesis.LeiosQuorumStakeThreshold,
	)
	p.MaxEndorserBlockReferencesSize = genesis.MaxEndorserBlockReferencesSize
	p.MaxEndorserBlockTxsSize = genesis.MaxEndorserBlockTxsSize
	p.MaxEndorserBlockExUnits = genesis.MaxEndorserBlockExUnits
	p.MaxRefScriptSizePerEndorserBlock = genesis.MaxRefScriptSizePerEndorserBlock
	p.PerasMinCandidateBlockAge = genesis.PerasMinCandidateBlockAge
	p.PerasHealingFactor = perasHealingFactor
	p.PerasCertBoost = genesis.PerasCertBoost
	p.PerasTargetCommitteeSize = genesis.PerasTargetCommitteeSize
	p.PerasBootstrapRound = copyUint32(genesis.PerasBootstrapRound)
	p.PerasQuorumThresholdSafetyMargin = perasQuorumThresholdSafetyMargin
	p.RefInputsCostPerMultiAssetByte = refInputsCostPerMultiAssetByte
	p.RefInputsCostPerMultiAssetPolicy = refInputsCostPerMultiAssetByte
	p.RefInputsCostPerDatumByte = genesis.RefInputsCostPerDatumByte
	ApplyConwayRefScriptFeeDefaults(p)
	p.CommitteeStakeCoverage = committeeStakeCoverage
	p.QuorumStakeThreshold = quorumStakeThreshold
	return nil
}

// ApplyConwayRefScriptFeeDefaults sets an unset reference-script cost stride
// or multiplier to the fixed Conway value.
func ApplyConwayRefScriptFeeDefaults(p *DijkstraProtocolParameters) {
	if p.RefScriptCostStride == 0 {
		p.RefScriptCostStride = uint32(conway.RefScriptCostStride)
	}
	if p.RefScriptCostMultiplier == nil {
		p.RefScriptCostMultiplier = &cbor.Rat{Rat: big.NewRat(6, 5)}
	}
}

func genesisRatToRat(r *common.GenesisRat) *cbor.Rat {
	if r == nil || r.Rat == nil {
		return nil
	}
	return &cbor.Rat{Rat: new(big.Rat).Set(r.Rat)}
}

func copyUint32(value *uint32) *uint32 {
	if value == nil {
		return nil
	}
	ret := *value
	return &ret
}
