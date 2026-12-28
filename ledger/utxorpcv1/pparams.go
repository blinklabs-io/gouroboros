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

package utxorpcv1

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

// ProtocolParametersToUtxorpc converts protocol parameters. The Dijkstra
// fields are set only for Dijkstra parameters.
func ProtocolParametersToUtxorpc(
	params common.ProtocolParameters,
) (*v1.PParams, error) {
	old, err := params.Utxorpc()
	if err != nil {
		return nil, fmt.Errorf("protocol parameters: %w", err)
	}
	ret, err := transcode[v1.PParams](old)
	if err != nil {
		return nil, err
	}
	p, ok := params.(*dijkstra.DijkstraProtocolParameters)
	if !ok {
		return ret, nil
	}
	ret.MaxRefScriptSizePerBlock = widen(&p.MaxRefScriptSizePerBlock)
	ret.MaxRefScriptSizePerTx = widen(&p.MaxRefScriptSizePerTx)
	ret.RefScriptCostStride = widen(&p.RefScriptCostStride)
	ret.LeiosAnnouncementPeriodLength = widen(&p.LeiosAnnouncementPeriodLength)
	ret.LeiosVotePeriodLength = widen(&p.LeiosVotePeriodLength)
	ret.LeiosDiffusionPeriodLength = widen(&p.LeiosDiffusionPeriodLength)
	ret.LeiosCommitteeSize = widen32(&p.LeiosCommitteeSize)
	ret.MaxEndorserBlockReferencesSize = widen(
		&p.MaxEndorserBlockReferencesSize,
	)
	ret.MaxEndorserBlockTxsSize = widen(&p.MaxEndorserBlockTxsSize)
	ret.MaxRefScriptSizePerEndorserBlock = widen(
		&p.MaxRefScriptSizePerEndorserBlock,
	)
	ret.PerasMinCandidateBlockAge = widen(&p.PerasMinCandidateBlockAge)
	ret.PerasCertBoost = widen32(&p.PerasCertBoost)
	ret.PerasTargetCommitteeSize = widen32(&p.PerasTargetCommitteeSize)
	ret.PerasBootstrapRound = widen(p.PerasBootstrapRound)
	if ret.MaxEndorserBlockExecutionUnits, err = exUnits(
		&p.MaxEndorserBlockExUnits,
	); err != nil {
		return nil, err
	}
	for _, r := range []struct {
		src *cbor.Rat
		dst **v1.RationalNumber
	}{
		{p.RefScriptCostMultiplier, &ret.RefScriptCostMultiplier},
		{p.MaxPledgeLeverage, &ret.MaxPledgeLeverage},
		{p.MinPoolMargin, &ret.MinPoolMargin},
		{p.LeiosQuorumStakeThreshold, &ret.LeiosQuorumStakeThreshold},
		{p.PerasHealingFactor, &ret.PerasHealingFactor},
		{
			p.PerasQuorumThresholdSafetyMargin,
			&ret.PerasQuorumThresholdSafetyMargin,
		},
	} {
		if *r.dst, err = rational(r.src); err != nil {
			return nil, err
		}
	}
	perAsset := p.RefInputsCostPerMultiAssetByte
	if perAsset == 0 {
		perAsset = p.RefInputsCostPerMultiAssetPolicy //nolint:staticcheck // accepted alias
	}
	if ret.RefInputsCostPerMultiAssetPolicy, err = optionalBigInt(
		&perAsset,
	); err != nil {
		return nil, err
	}
	if ret.RefInputsCostPerDatumByte, err = optionalBigInt(
		&p.RefInputsCostPerDatumByte,
	); err != nil {
		return nil, err
	}
	return ret, nil
}

func widen[T uint | uint16 | uint32 | uint64](v *T) *uint64 {
	if v == nil {
		return nil
	}
	ret := uint64(*v)
	return &ret
}

func widen32[T uint16](v *T) *uint32 {
	if v == nil {
		return nil
	}
	ret := uint32(*v)
	return &ret
}

func optionalBigInt(v *uint64) (*v1.BigInt, error) {
	if v == nil {
		return nil, nil
	}
	return bigInt(new(big.Int).SetUint64(*v))
}

func rational(r *cbor.Rat) (*v1.RationalNumber, error) {
	if r == nil || r.Rat == nil {
		return nil, nil
	}
	old, err := common.ToUtxorpcRationalNumber(r.Rat)
	if err != nil {
		return nil, err
	}
	return transcode[v1.RationalNumber](old)
}

func exUnits(v *common.ExUnits) (*v1.ExUnits, error) {
	if v == nil {
		return nil, nil
	}
	if v.Memory < 0 || v.Steps < 0 {
		return nil, errors.New("invalid execution unit values")
	}
	return &v1.ExUnits{
		Memory: uint64(v.Memory),
		Steps:  uint64(v.Steps),
	}, nil
}

// paramUpdate converts the parameters a Conway update can also carry. old is
// the validated v1alpha form, which cannot tell an unset scalar from zero, so
// presence comes from the ledger update.
func paramUpdate(
	old *v1alpha.PParams,
	u *conway.ConwayProtocolParameterUpdate,
) (*v1.PParamsUpdate, error) {
	full, err := transcode[v1.PParams](old)
	if err != nil {
		return nil, err
	}
	ret := &v1.PParamsUpdate{
		CoinsPerUtxoByte:                full.GetCoinsPerUtxoByte(),
		MaxTxSize:                       widen(u.MaxTxSize),
		MinFeeCoefficient:               full.GetMinFeeCoefficient(),
		MinFeeConstant:                  full.GetMinFeeConstant(),
		MaxBlockBodySize:                widen(u.MaxBlockBodySize),
		MaxBlockHeaderSize:              widen(u.MaxBlockHeaderSize),
		StakeKeyDeposit:                 full.GetStakeKeyDeposit(),
		PoolDeposit:                     full.GetPoolDeposit(),
		PoolRetirementEpochBound:        widen(u.MaxEpoch),
		DesiredNumberOfPools:            widen(u.NOpt),
		PoolInfluence:                   full.GetPoolInfluence(),
		MonetaryExpansion:               full.GetMonetaryExpansion(),
		TreasuryExpansion:               full.GetTreasuryExpansion(),
		MinPoolCost:                     full.GetMinPoolCost(),
		MaxValueSize:                    widen(u.MaxValueSize),
		CollateralPercentage:            widen(u.CollateralPercentage),
		MaxCollateralInputs:             widen(u.MaxCollateralInputs),
		CostModels:                      full.GetCostModels(),
		Prices:                          full.GetPrices(),
		MaxExecutionUnitsPerTransaction: full.GetMaxExecutionUnitsPerTransaction(),
		MaxExecutionUnitsPerBlock:       full.GetMaxExecutionUnitsPerBlock(),
		MinFeeScriptRefCostPerByte:      full.GetMinFeeScriptRefCostPerByte(),
		PoolVotingThresholds:            full.GetPoolVotingThresholds(),
		DrepVotingThresholds:            full.GetDrepVotingThresholds(),
		CommitteeTermLimit:              widen(u.CommitteeTermLimit),
		GovernanceActionValidityPeriod:  widen(u.GovActionValidityPeriod),
		GovernanceActionDeposit:         full.GetGovernanceActionDeposit(),
		DrepDeposit:                     full.GetDrepDeposit(),
		DrepInactivityPeriod:            widen(u.DRepInactivityPeriod),
	}
	if u.MinCommitteeSize != nil {
		ret.MinCommitteeSize = new(full.GetMinCommitteeSize())
	}
	return ret, nil
}

func conwayParamUpdate(
	action *conway.ConwayParameterChangeGovAction,
) (*v1.PParamsUpdate, error) {
	old, err := action.ProtocolParamUpdateUtxorpc()
	if err != nil {
		return nil, fmt.Errorf("parameter change update: %w", err)
	}
	return paramUpdate(old, &action.ParamUpdate)
}

func dijkstraParamUpdate(
	action *dijkstra.DijkstraParameterChangeGovAction,
) (*v1.PParamsUpdate, error) {
	old, err := action.ProtocolParamUpdateUtxorpc()
	if err != nil {
		return nil, fmt.Errorf("parameter change update: %w", err)
	}
	u := &action.ParamUpdate
	ret, err := paramUpdate(old, &conway.ConwayProtocolParameterUpdate{
		MaxTxSize:               u.MaxTxSize,
		MaxBlockBodySize:        u.MaxBlockBodySize,
		MaxBlockHeaderSize:      u.MaxBlockHeaderSize,
		MaxEpoch:                u.MaxEpoch,
		NOpt:                    u.NOpt,
		MaxValueSize:            u.MaxValueSize,
		CollateralPercentage:    u.CollateralPercentage,
		MaxCollateralInputs:     u.MaxCollateralInputs,
		MinCommitteeSize:        u.MinCommitteeSize,
		CommitteeTermLimit:      u.CommitteeTermLimit,
		GovActionValidityPeriod: u.GovActionValidityPeriod,
		DRepInactivityPeriod:    u.DRepInactivityPeriod,
	})
	if err != nil {
		return nil, err
	}
	ret.MaxRefScriptSizePerBlock = widen(u.MaxRefScriptSizePerBlock)
	ret.MaxRefScriptSizePerTx = widen(u.MaxRefScriptSizePerTx)
	ret.RefScriptCostStride = widen(u.RefScriptCostStride)
	ret.LeiosAnnouncementPeriodLength = widen(u.LeiosAnnouncementPeriodLength)
	ret.LeiosVotePeriodLength = widen(u.LeiosVotePeriodLength)
	ret.LeiosDiffusionPeriodLength = widen(u.LeiosDiffusionPeriodLength)
	ret.LeiosCommitteeSize = widen32(u.LeiosCommitteeSize)
	ret.MaxEndorserBlockReferencesSize = widen(u.MaxEndorserBlockReferencesSize)
	ret.MaxEndorserBlockTxsSize = widen(u.MaxEndorserBlockTxsSize)
	ret.MaxRefScriptSizePerEndorserBlock = widen(
		u.MaxRefScriptSizePerEndorserBlock,
	)
	ret.PerasMinCandidateBlockAge = widen(u.PerasMinCandidateBlockAge)
	ret.PerasCertBoost = widen32(u.PerasCertBoost)
	ret.PerasTargetCommitteeSize = widen32(u.PerasTargetCommitteeSize)
	if ret.MaxEndorserBlockExecutionUnits, err = exUnits(
		u.MaxEndorserBlockExUnits,
	); err != nil {
		return nil, err
	}
	for _, r := range []struct {
		src *cbor.Rat
		dst **v1.RationalNumber
	}{
		{u.RefScriptCostMultiplier, &ret.RefScriptCostMultiplier},
		{u.MinPoolMargin, &ret.MinPoolMargin},
		{u.LeiosQuorumStakeThreshold, &ret.LeiosQuorumStakeThreshold},
		{u.PerasHealingFactor, &ret.PerasHealingFactor},
		{
			u.PerasQuorumThresholdSafetyMargin,
			&ret.PerasQuorumThresholdSafetyMargin,
		},
	} {
		if *r.dst, err = rational(r.src); err != nil {
			return nil, err
		}
	}
	// A present but unset leverage or bootstrap round removes the value.
	leverage, err := rational(u.MaxPledgeLeverage)
	if err != nil {
		return nil, err
	}
	switch {
	case leverage != nil:
		ret.MaxPledgeLeverage = &v1.MaxPledgeLeverageUpdate{
			Update: &v1.MaxPledgeLeverageUpdate_Leverage{Leverage: leverage},
		}
	case u.MaxPledgeLeverageSet:
		ret.MaxPledgeLeverage = &v1.MaxPledgeLeverageUpdate{
			Update: &v1.MaxPledgeLeverageUpdate_NoLimit{NoLimit: true},
		}
	}
	switch {
	case u.PerasBootstrapRound != nil:
		ret.PerasBootstrapRound = &v1.PerasBootstrapRoundUpdate{
			Update: &v1.PerasBootstrapRoundUpdate_Round{
				Round: uint64(*u.PerasBootstrapRound),
			},
		}
	case u.PerasBootstrapRoundSet:
		ret.PerasBootstrapRound = &v1.PerasBootstrapRoundUpdate{
			Update: &v1.PerasBootstrapRoundUpdate_Unset{Unset: true},
		}
	}
	perAsset := u.RefInputsCostPerMultiAssetByte
	if perAsset == nil {
		perAsset = u.RefInputsCostPerMultiAssetPolicy //nolint:staticcheck // accepted alias
	}
	if ret.RefInputsCostPerMultiAssetPolicy, err = optionalBigInt(
		perAsset,
	); err != nil {
		return nil, err
	}
	if ret.RefInputsCostPerDatumByte, err = optionalBigInt(
		u.RefInputsCostPerDatumByte,
	); err != nil {
		return nil, err
	}
	return ret, nil
}
