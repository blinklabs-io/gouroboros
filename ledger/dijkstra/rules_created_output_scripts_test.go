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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/stretchr/testify/require"
)

// The rules that resolve the scripts a transaction provides.
var createdOutputScriptRuleIds = []common.UtxoValidationRuleId{
	common.UtxoValidationRuleRedeemerAndScriptWitnesses,
	common.UtxoValidationRuleScriptWitnesses,
	common.UtxoValidationRuleCostModelsPresent,
	common.UtxoValidationRuleScriptDataHash,
	common.UtxoValidationRuleRequiredRedeemers,
	common.UtxoValidationRuleExtraneousRedeemers,
	common.UtxoValidationRuleSupplementalDatums,
	common.UtxoValidationRulePlutusScripts,
}

func createdScriptOutput(script common.Script) DijkstraTransactionOutput {
	return DijkstraTransactionOutput{Output: &babbage.BabbageTransactionOutput{
		OutputAmount:   mary.MaryTransactionOutputValue{Amount: 1_000_000},
		TxOutScriptRef: dijkstraScriptRef(script),
	}}
}

// createdScriptPlacements put the script_ref of an output the batch creates
// in each place CIP-0172 reads it from.
var createdScriptPlacements = []struct {
	name  string
	place func(tx *DijkstraTransaction, output DijkstraTransactionOutput)
}{
	{
		name: "own output",
		place: func(tx *DijkstraTransaction, out DijkstraTransactionOutput) {
			tx.Body.TxOutputs = []DijkstraTransactionOutput{out}
		},
	},
	{
		name: "collateral return",
		place: func(tx *DijkstraTransaction, out DijkstraTransactionOutput) {
			tx.Body.TxCollateralReturn = &out
		},
	},
	{
		name: "sub-transaction output",
		place: func(tx *DijkstraTransaction, out DijkstraTransactionOutput) {
			tx.Body.TxSubTransactions = cbor.NewSetType(
				[]DijkstraSubTransaction{{
					Body: DijkstraSubTransactionBody{
						TxOutputs: []DijkstraTransactionOutput{out},
					},
				}},
				true,
			)
		},
	},
}

// createdScriptSpendTx spends an output locked by script and carries the
// matching redeemer and script data hash, but no script.
func createdScriptSpendTx(
	t *testing.T,
	script common.Script,
) (*DijkstraTransaction, common.LedgerState) {
	t.Helper()
	input, utxo := dijkstraScriptLockedInput(t, script, 970)
	redeemers := evaluateTestRedeemers(
		common.RedeemerKey{Tag: common.RedeemerTagSpend},
	)
	redeemersCbor, err := cbor.Encode(redeemers.Redeemers)
	require.NoError(t, err)
	redeemers.SetCbor(redeemersCbor)
	langViews, err := common.EncodeLangViews(
		map[uint]struct{}{2: {}},
		dijkstraGuardTestPParams().CostModels,
	)
	require.NoError(t, err)
	hash := common.Blake2b256Hash(append(redeemersCbor, langViews...))
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxScriptDataHash: &hash,
		},
		WitnessSet: DijkstraTransactionWitnessSet{WsRedeemers: redeemers},
		TxIsValid:  true,
	}
	return tx, mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{utxo}).
		Build()
}

func verifyCreatedScriptRules(
	t *testing.T,
	tx *DijkstraTransaction,
	ls common.LedgerState,
) error {
	t.Helper()
	rules := make(
		[]common.UtxoValidationRuleFunc,
		0,
		len(createdOutputScriptRuleIds),
	)
	for _, id := range createdOutputScriptRuleIds {
		rules = append(rules, dijkstraRule(t, id))
	}
	return common.VerifyTransaction(
		tx,
		0,
		ls,
		dijkstraGuardTestPParams(),
		rules,
	)
}

func TestDijkstraCreatedOutputScriptIsProvided(t *testing.T) {
	t.Parallel()
	for _, placement := range createdScriptPlacements {
		for _, isValid := range []bool{true, false} {
			name := placement.name
			if !isValid {
				name += " phase-2 invalid"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				// A phase-2-invalid transaction needs a failing script.
				script := dijkstraGuardTestPlutus(
					t, lang.LanguageVersionV3, !isValid,
				)
				tx, ls := createdScriptSpendTx(t, script)
				tx.TxIsValid = isValid
				placement.place(tx, createdScriptOutput(script))
				require.NoError(t, verifyCreatedScriptRules(t, tx, ls))
			})
		}
	}
}

func TestDijkstraCreatedOutputScriptIsEvaluated(t *testing.T) {
	t.Parallel()
	script := dijkstraGuardTestPlutus(t, lang.LanguageVersionV3, true)
	for _, placement := range createdScriptPlacements {
		t.Run(placement.name, func(t *testing.T) {
			t.Parallel()
			tx, ls := createdScriptSpendTx(t, script)
			placement.place(tx, createdScriptOutput(script))
			err := verifyDijkstraRule(
				t, common.UtxoValidationRulePlutusScripts, tx, ls,
			)
			var failed conway.PlutusScriptFailedError
			require.ErrorAs(t, err, &failed)
			require.Equal(t, script.Hash(), failed.ScriptHash)
		})
	}
}

func TestDijkstraCreatedOutputScriptMakesWitnessExtraneous(t *testing.T) {
	t.Parallel()
	script := dijkstraGuardTestPlutus(t, lang.LanguageVersionV3, false)
	for _, placement := range createdScriptPlacements {
		t.Run(placement.name, func(t *testing.T) {
			t.Parallel()
			tx, ls := createdScriptSpendTx(t, script)
			tx.WitnessSet.WsPlutusV3Scripts = cbor.NewSetType(
				[]common.PlutusV3Script{script.(common.PlutusV3Script)},
				true,
			)
			require.NoError(t, verifyCreatedScriptRules(t, tx, ls))

			placement.place(tx, createdScriptOutput(script))
			err := verifyCreatedScriptRules(t, tx, ls)
			var extraneous common.ExtraneousScriptWitnessesError
			require.ErrorAs(t, err, &extraneous)
			require.Equal(t, script.Hash(), extraneous.ScriptHash)
		})
	}
}

func TestDijkstraCreatedOutputNativeScriptIsEvaluated(t *testing.T) {
	t.Parallel()
	script := testRequireGuardNativeScript(t, testGuardCredential())
	input, utxo := dijkstraScriptLockedInput(t, script, 971)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxOutputs: []DijkstraTransactionOutput{createdScriptOutput(script)},
		},
		TxIsValid: true,
	}
	ls := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{utxo}).
		Build()
	err := verifyDijkstraRule(
		t, common.UtxoValidationRuleNativeScripts, tx, ls,
	)
	var failed conway.NativeScriptFailedError
	require.ErrorAs(t, err, &failed)
	require.Equal(t, script.Hash(), failed.ScriptHash)
}

func TestConwayCreatedOutputScriptIsNotProvided(t *testing.T) {
	t.Parallel()
	script := dijkstraGuardTestPlutus(t, lang.LanguageVersionV3, false)
	input, utxo := dijkstraScriptLockedInput(t, script, 972)
	output := babbage.BabbageTransactionOutput{
		OutputAmount:   mary.MaryTransactionOutputValue{Amount: 1_000_000},
		TxOutScriptRef: dijkstraScriptRef(script),
	}
	tx := &conway.ConwayTransaction{
		Body: conway.ConwayTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxOutputs:          []babbage.BabbageTransactionOutput{output},
			TxCollateralReturn: &output,
		},
		TxIsValid: true,
	}
	ls := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{utxo}).
		Build()
	err := conway.UtxoValidateScriptWitnesses(
		tx, 0, ls, &conway.ConwayProtocolParameters{},
	)
	var missing common.MissingScriptWitnessesError
	require.ErrorAs(t, err, &missing)
	require.Equal(t, script.Hash(), missing.ScriptHash)
}
