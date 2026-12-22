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
	"errors"
	"testing"
	"time"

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

// overlapInput is a transaction input that the tests below also list as a
// reference input, which a Plutus V3 context rejects.
func overlapInput() shelley.ShelleyTransactionInput {
	return shelley.MustNewShelleyTransactionInput(
		"0100000000000000000000000000000000000000000000000000000000000000",
		0,
	)
}

// overlapLedgerState resolves overlapInput to a pay-to-key output.
func overlapLedgerState(t *testing.T) common.LedgerState {
	t.Helper()
	input := overlapInput()
	addr, err := common.NewAddressFromParts(
		common.AddressTypeKeyNone,
		common.AddressNetworkTestnet,
		make([]byte, 28),
		nil,
	)
	require.NoError(t, err)
	utxo := common.Utxo{
		Id: input,
		Output: &babbage.BabbageTransactionOutput{
			OutputAddress: addr,
			OutputAmount:  mary.MaryTransactionOutputValue{Amount: 1_000_000},
		},
	}
	return mockledger.NewLedgerStateBuilder().
		WithUtxoById(func(in common.TransactionInput) (common.Utxo, error) {
			if in.String() == input.String() {
				return utxo, nil
			}
			return common.Utxo{}, nil
		}).
		Build()
}

// evaluateTestTopLevelV3MintTx mints under a succeeding V3 policy at the top
// level. The spent input is also a reference input when overlap is set.
func evaluateTestTopLevelV3MintTx(
	t *testing.T,
	overlap bool,
) *DijkstraTransaction {
	t.Helper()
	tx := evaluateTestMintTx(
		t,
		dijkstraGuardTestPlutus(t, lang.LanguageVersionV3, false),
	)
	input := overlapInput()
	tx.Body.TxInputs = conway.NewConwayTransactionInputSet(
		[]shelley.ShelleyTransactionInput{input},
	)
	if overlap {
		tx.Body.TxReferenceInputs = dijkstraReferenceInputSet(input)
	}
	return tx
}

// withSubTxMint adds a sub-transaction that mints under plutusScript to tx.
func withSubTxMint(
	t *testing.T,
	tx *DijkstraTransaction,
	plutusScript common.Script,
) {
	t.Helper()
	sub, _ := evaluateTestSubTxMintTx(t, plutusScript)
	tx.Body.TxSubTransactions = sub.Body.TxSubTransactions
}

func TestUtxoValidatePlutusScriptsTranslatesAllLevelsBeforeFailure(
	t *testing.T,
) {
	t.Parallel()
	ls := overlapLedgerState(t)
	params := dijkstraGuardTestPParams()
	failingV4 := dijkstraGuardTestPlutus(t, lang.LanguageVersionV4, true)

	t.Run("later level context error wins over earlier failure", func(t *testing.T) {
		t.Parallel()
		tx := evaluateTestTopLevelV3MintTx(t, true)
		withSubTxMint(t, tx, failingV4)
		tx.TxIsValid = false
		err := UtxoValidatePlutusScripts(tx, 0, ls, params)
		var ctxErr conway.ScriptContextConstructionError
		require.ErrorAs(t, err, &ctxErr)
	})
	t.Run("script failure is reported when every level translates", func(t *testing.T) {
		t.Parallel()
		tx := evaluateTestTopLevelV3MintTx(t, false)
		withSubTxMint(t, tx, failingV4)
		tx.TxIsValid = true
		err := UtxoValidatePlutusScripts(tx, 0, ls, params)
		var scriptErr conway.PlutusScriptFailedError
		require.ErrorAs(t, err, &scriptErr)
		require.Equal(t, common.RedeemerTagMint, scriptErr.Tag)
	})
}

// TestUtxoValidatePlutusScriptsTranslatesAllV4ContextsBeforeFailure covers a
// failing top-level V4 mint followed, in the same V4 stage, by a top-level V4
// guard whose context needs every sub-transaction's TxInfo. The
// sub-transaction carries no script of its own, so its TxInfo is first built
// for that guard, and a validity bound the ledger cannot convert to a time
// must be reported as a context error rather than masked by the failure.
func TestUtxoValidatePlutusScriptsTranslatesAllV4ContextsBeforeFailure(
	t *testing.T,
) {
	t.Parallel()
	const badSlot = 999
	ls := mockledger.NewLedgerStateBuilder().
		WithSlotToTime(func(slot uint64) (time.Time, error) {
			if slot == badSlot {
				return time.Time{}, errors.New("slot past the time horizon")
			}
			return time.Unix(0, 0), nil
		}).
		Build()
	params := dijkstraGuardTestPParams()
	build := func(t *testing.T, ttl uint64) *DijkstraTransaction {
		t.Helper()
		failing := dijkstraGuardTestPlutus(t, lang.LanguageVersionV4, true)
		guard := dijkstraGuardTestPlutus(t, lang.LanguageVersionV4, false)
		tx := evaluateTestMultiMintTx(t, failing)
		tx.WitnessSet.WsPlutusV4Scripts = cbor.NewSetType(
			[]common.PlutusV4Script{
				failing.(common.PlutusV4Script),
				guard.(common.PlutusV4Script),
			},
			false,
		)
		tx.WitnessSet.WsRedeemers = evaluateTestRedeemers(
			common.RedeemerKey{Tag: common.RedeemerTagMint},
			common.RedeemerKey{Tag: common.RedeemerTagGuarding},
		)
		tx.Body.TxGuards = &DijkstraGuards{
			Credentials: []common.Credential{
				dijkstraGuardCredentialForScript(guard),
			},
		}
		tx.Body.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{{
				Body: DijkstraSubTransactionBody{Ttl: ttl},
			}},
			true,
		)
		return tx
	}

	t.Run("later V4 context error wins over earlier V4 failure", func(t *testing.T) {
		t.Parallel()
		tx := build(t, badSlot)
		tx.TxIsValid = false
		err := UtxoValidatePlutusScripts(tx, 0, ls, params)
		var ctxErr conway.ScriptContextConstructionError
		require.ErrorAs(t, err, &ctxErr)
	})
	t.Run("V4 failure is reported when every V4 context translates", func(t *testing.T) {
		t.Parallel()
		tx := build(t, badSlot+1)
		err := UtxoValidatePlutusScripts(tx, 0, ls, params)
		var scriptErr conway.PlutusScriptFailedError
		require.ErrorAs(t, err, &scriptErr)
		require.Equal(t, common.RedeemerTagMint, scriptErr.Tag)
	})
}

// TestEvaluatePlutusScriptsOmitsResultsAfterFailure uses a V4 cost model with
// zero machine costs, under which a script given no budget still runs to
// completion, so only discarding its result keeps a level that follows a
// failure out of the results.
func TestEvaluatePlutusScriptsOmitsResultsAfterFailure(t *testing.T) {
	t.Parallel()
	params := dijkstraGuardTestPParams()
	params.CostModels[3] = make([]int64, len(lang.CostModelParamNamesV3))
	tx := evaluateTestMintTx(
		t,
		dijkstraGuardTestPlutus(t, lang.LanguageVersionV4, false),
	)
	withSubTxMint(t, tx, dijkstraGuardTestPlutus(t, lang.LanguageVersionV4, true))
	results, err := EvaluatePlutusScripts(
		tx,
		mockledger.NewLedgerStateBuilder().Build(),
		params,
		evaluateTestBudget,
	)
	var levelErr PlutusScriptLevelFailedError
	require.ErrorAs(t, err, &levelErr)
	require.NotNil(t, levelErr.SubTransactionIndex)
	require.Empty(t, results)

	// Within one level, a V3 failure in the shared stage precedes the V4
	// stage, whose succeeding script must not be reported either.
	scripts := []common.Script{
		dijkstraGuardTestPlutus(t, lang.LanguageVersionV3, true),
		dijkstraGuardTestPlutus(t, lang.LanguageVersionV4, false),
	}
	if bytes.Compare(scripts[0].Hash().Bytes(), scripts[1].Hash().Bytes()) > 0 {
		scripts[0], scripts[1] = scripts[1], scripts[0]
	}
	results, err = EvaluatePlutusScripts(
		evaluateTestMultiMintTx(t, scripts...),
		mockledger.NewLedgerStateBuilder().Build(),
		params,
		evaluateTestBudget,
	)
	var scriptErr conway.PlutusScriptFailedError
	require.ErrorAs(t, err, &scriptErr)
	require.Empty(t, results)
}
