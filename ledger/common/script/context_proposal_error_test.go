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

package script_test

import (
	"testing"

	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

// A parameter-change proposal whose cost models cannot be converted must fail
// the context build, not reach a script with the entry left out.
func TestTxInfoV3RejectsUnconvertibleProposal(t *testing.T) {
	keyReward, err := lcommon.NewAddressFromParts(
		lcommon.AddressTypeNoneKey,
		lcommon.AddressNetworkTestnet,
		nil,
		v3Bytes(0xbb, 28),
	)
	require.NoError(t, err)
	build := func(costModels map[uint][]int64) *mockledger.MockTransaction {
		proposal := &conway.ConwayProposalProcedure{
			PPDeposit:       100,
			PPRewardAccount: keyReward,
			PPGovAction: conway.ConwayGovAction{
				Type: uint(lcommon.GovActionTypeParameterChange),
				Action: &conway.ConwayParameterChangeGovAction{
					Type: uint(lcommon.GovActionTypeParameterChange),
					ParamUpdate: conway.ConwayProtocolParameterUpdate{
						CostModels: costModels,
					},
				},
			},
		}
		return mockledger.NewTransactionBuilder().
			WithType(6).
			WithProposalProcedures(proposal)
	}

	_, err = script.NewTxInfoV3FromTransaction(
		referenceSlotState{},
		build(map[uint][]int64{256: {1}}),
		nil,
		lcommon.ProtocolVersionConway,
	)
	require.ErrorContains(t, err, "proposal procedure 0")
	require.ErrorContains(t, err, "language ID 256")

	_, err = script.NewTxInfoV3FromTransaction(
		referenceSlotState{},
		build(map[uint][]int64{2: {1}}),
		nil,
		lcommon.ProtocolVersionConway,
	)
	require.NoError(t, err)
}

// A value assembled by hand, bypassing the builders, must report an
// unconvertible proposal from every ToPlutusData that reaches it.
func TestHandBuiltUnconvertibleProposalReportsError(t *testing.T) {
	keyReward, err := lcommon.NewAddressFromParts(
		lcommon.AddressTypeNoneKey,
		lcommon.AddressNetworkTestnet,
		nil,
		v3Bytes(0xbb, 28),
	)
	require.NoError(t, err)
	proposal := &conway.ConwayProposalProcedure{
		PPDeposit:       100,
		PPRewardAccount: keyReward,
		PPGovAction: conway.ConwayGovAction{
			Type: uint(lcommon.GovActionTypeParameterChange),
			Action: &conway.ConwayParameterChangeGovAction{
				Type: uint(lcommon.GovActionTypeParameterChange),
				ParamUpdate: conway.ConwayProtocolParameterUpdate{
					CostModels: map[uint][]int64{256: {1}},
				},
			},
		},
	}
	purpose := script.ScriptPurposeProposing{
		Index:             0,
		ProposalProcedure: proposal,
	}
	const want = "language ID 256"

	pd, err := purpose.ToPlutusData()
	require.ErrorContains(t, err, want)
	require.Nil(t, pd)

	pd, err = purpose.ToScriptInfo().ToPlutusData()
	require.ErrorContains(t, err, want)
	require.Nil(t, pd)

	txInfo := script.TxInfoV3{
		ProposalProcedures: []lcommon.ProposalProcedure{proposal},
	}
	_, err = txInfo.ToPlutusData()
	require.ErrorContains(t, err, "proposal procedure 0")
	require.ErrorContains(t, err, want)

	txInfo = script.TxInfoV3{
		Redeemers: script.KeyValuePairs[script.ScriptPurpose, script.Redeemer]{
			{Key: purpose, Value: script.Redeemer{}},
		},
	}
	_, err = txInfo.ToPlutusData()
	require.ErrorContains(t, err, "redeemers")
	require.ErrorContains(t, err, want)

	cached := script.NewCachedTxInfo(txInfo)
	for range 2 {
		_, err = script.NewScriptContextV3(
			cached,
			script.Redeemer{},
			purpose,
		).ToPlutusData()
		require.ErrorContains(t, err, want)
	}

	_, err = script.ScriptContextV3{
		TxInfo:     script.TxInfoV3{},
		ScriptInfo: purpose.ToScriptInfo(),
	}.ToPlutusData()
	require.ErrorContains(t, err, "script info")
	require.ErrorContains(t, err, want)
}

// The exported redeemers map encoder must accept every valid purpose and
// report, not panic on, a purpose it cannot convert.
func TestRedeemerPairsToPlutusData(t *testing.T) {
	keyReward, err := lcommon.NewAddressFromParts(
		lcommon.AddressTypeNoneKey,
		lcommon.AddressNetworkTestnet,
		nil,
		v3Bytes(0xbb, 28),
	)
	require.NoError(t, err)
	proposal := func(costModels map[uint][]int64) lcommon.ProposalProcedure {
		return &conway.ConwayProposalProcedure{
			PPDeposit:       100,
			PPRewardAccount: keyReward,
			PPGovAction: conway.ConwayGovAction{
				Type: uint(lcommon.GovActionTypeParameterChange),
				Action: &conway.ConwayParameterChangeGovAction{
					Type: uint(lcommon.GovActionTypeParameterChange),
					ParamUpdate: conway.ConwayProtocolParameterUpdate{
						CostModels: costModels,
					},
				},
			},
		}
	}
	valid := script.KeyValuePairs[script.ScriptPurpose, script.Redeemer]{
		{Key: script.ScriptPurposeMinting{}, Value: script.Redeemer{}},
		{
			Key: script.ScriptPurposeProposing{
				ProposalProcedure: proposal(map[uint][]int64{2: {1}}),
			},
			Value: script.Redeemer{},
		},
	}
	pd, err := valid.ToPlutusData()
	require.NoError(t, err)
	require.NotNil(t, pd)

	invalid := script.KeyValuePairs[script.ScriptPurpose, script.Redeemer]{
		{
			Key: script.ScriptPurposeProposing{
				ProposalProcedure: proposal(map[uint][]int64{256: {1}}),
			},
			Value: script.Redeemer{},
		},
	}
	pd, err = invalid.ToPlutusData()
	require.ErrorContains(t, err, "language ID 256")
	require.Nil(t, pd)
}

// A redeemer whose proposal cannot be converted is a context construction
// failure, not an extra redeemer; only an index that matches no proposal is
// extra.
func TestEvaluateReportsUnconvertibleProposalAsContextError(t *testing.T) {
	keyReward, err := lcommon.NewAddressFromParts(
		lcommon.AddressTypeNoneKey,
		lcommon.AddressNetworkTestnet,
		nil,
		v3Bytes(0xbb, 28),
	)
	require.NoError(t, err)
	proposal := &conway.ConwayProposalProcedure{
		PPDeposit:       100,
		PPRewardAccount: keyReward,
		PPGovAction: conway.ConwayGovAction{
			Type: uint(lcommon.GovActionTypeParameterChange),
			Action: &conway.ConwayParameterChangeGovAction{
				Type: uint(lcommon.GovActionTypeParameterChange),
				ParamUpdate: conway.ConwayProtocolParameterUpdate{
					CostModels: map[uint][]int64{256: {1}},
				},
			},
		},
	}
	evaluate := func(index uint32) error {
		tx := mockledger.NewTransactionBuilder().
			WithType(6).
			WithProposalProcedures(proposal).
			WithWitnesses(
				mockledger.NewMockTransactionWitnessSet().WithRedeemers(
					conway.ConwayRedeemers{
						Redeemers: map[lcommon.RedeemerKey]lcommon.RedeemerValue{
							{Tag: lcommon.RedeemerTagProposing, Index: index}: {},
						},
					},
				),
			)
		_, err := script.EvaluatePlutusScriptsWithLogs(
			tx,
			mockledger.NewLedgerStateBuilder().Build(),
			lcommon.ProtocolVersionConway,
			nil,
			3,
			"conway",
			&lcommon.ExUnits{Memory: 1_000_000, Steps: 1_000_000},
		)
		return err
	}

	err = evaluate(0)
	var construction lcommon.ScriptContextConstructionError
	require.ErrorAs(t, err, &construction)
	require.ErrorContains(t, err, "language ID 256")

	err = evaluate(5)
	var extra lcommon.ExtraRedeemerError
	require.ErrorAs(t, err, &extra)
}
