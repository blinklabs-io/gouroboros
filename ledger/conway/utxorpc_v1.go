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
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

// UtxorpcV1 converts the block to the utxorpc v1 Cardano type.
func (b *ConwayBlock) UtxorpcV1() (*v1.Block, error) {
	return common.BlockToUtxorpcV1(b)
}

// UtxorpcV1 converts the transaction body to the utxorpc v1 Cardano type.
func (b *ConwayTransactionBody) UtxorpcV1() (*v1.Tx, error) {
	return common.TransactionBodyToUtxorpcV1(b)
}

// UtxorpcV1 converts the transaction to the utxorpc v1 Cardano type.
func (t ConwayTransaction) UtxorpcV1() (*v1.Tx, error) {
	return common.TransactionToUtxorpcV1(&t)
}

// UtxorpcV1 converts the protocol parameters to the utxorpc v1 Cardano type.
func (p *ConwayProtocolParameters) UtxorpcV1() (*v1.PParams, error) {
	return common.ProtocolParametersToUtxorpcV1(p)
}

// UtxorpcV1 converts the update to the utxorpc v1 Cardano type.
func (u ConwayProtocolParameterUpdate) UtxorpcV1() (*v1.PParams, error) {
	return utxorpcproto.TranscodeResult[v1.PParams](u.UtxorpcV1Alpha())
}

// UtxorpcV1PParamsUpdate converts the update to the utxorpc v1 parameter
// update message, which marks absent parameters unset. Presence comes from the
// ledger update: the validated v1alpha form cannot tell an unset scalar from
// zero.
func (u ConwayProtocolParameterUpdate) UtxorpcV1PParamsUpdate() (
	*v1.PParamsUpdate,
	error,
) {
	old, err := u.UtxorpcV1Alpha()
	if err != nil {
		return nil, fmt.Errorf("parameter change update: %w", err)
	}
	full, err := utxorpcproto.Transcode[v1.PParams](old)
	if err != nil {
		return nil, err
	}
	ret := &v1.PParamsUpdate{
		CoinsPerUtxoByte:                full.GetCoinsPerUtxoByte(),
		MaxTxSize:                       utxorpcproto.Widen(u.MaxTxSize),
		MinFeeCoefficient:               full.GetMinFeeCoefficient(),
		MinFeeConstant:                  full.GetMinFeeConstant(),
		MaxBlockBodySize:                utxorpcproto.Widen(u.MaxBlockBodySize),
		MaxBlockHeaderSize:              utxorpcproto.Widen(u.MaxBlockHeaderSize),
		StakeKeyDeposit:                 full.GetStakeKeyDeposit(),
		PoolDeposit:                     full.GetPoolDeposit(),
		PoolRetirementEpochBound:        utxorpcproto.Widen(u.MaxEpoch),
		DesiredNumberOfPools:            utxorpcproto.Widen(u.NOpt),
		PoolInfluence:                   full.GetPoolInfluence(),
		MonetaryExpansion:               full.GetMonetaryExpansion(),
		TreasuryExpansion:               full.GetTreasuryExpansion(),
		MinPoolCost:                     full.GetMinPoolCost(),
		MaxValueSize:                    utxorpcproto.Widen(u.MaxValueSize),
		CollateralPercentage:            utxorpcproto.Widen(u.CollateralPercentage),
		MaxCollateralInputs:             utxorpcproto.Widen(u.MaxCollateralInputs),
		CostModels:                      full.GetCostModels(),
		Prices:                          full.GetPrices(),
		MaxExecutionUnitsPerTransaction: full.GetMaxExecutionUnitsPerTransaction(),
		MaxExecutionUnitsPerBlock:       full.GetMaxExecutionUnitsPerBlock(),
		MinFeeScriptRefCostPerByte:      full.GetMinFeeScriptRefCostPerByte(),
		PoolVotingThresholds:            full.GetPoolVotingThresholds(),
		DrepVotingThresholds:            full.GetDrepVotingThresholds(),
		CommitteeTermLimit:              utxorpcproto.Widen(u.CommitteeTermLimit),
		GovernanceActionValidityPeriod:  utxorpcproto.Widen(u.GovActionValidityPeriod),
		GovernanceActionDeposit:         full.GetGovernanceActionDeposit(),
		DrepDeposit:                     full.GetDrepDeposit(),
		DrepInactivityPeriod:            utxorpcproto.Widen(u.DRepInactivityPeriod),
	}
	if u.MinCommitteeSize != nil {
		ret.MinCommitteeSize = new(full.GetMinCommitteeSize())
	}
	return ret, nil
}

// ProtocolParamUpdateUtxorpcV1 converts the proposed parameter update to the
// utxorpc v1 Cardano type.
func (a *ConwayParameterChangeGovAction) ProtocolParamUpdateUtxorpcV1() (
	*v1.PParamsUpdate,
	error,
) {
	if a == nil {
		return nil, nil
	}
	return a.ParamUpdate.UtxorpcV1PParamsUpdate()
}
