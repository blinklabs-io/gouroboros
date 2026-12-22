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
