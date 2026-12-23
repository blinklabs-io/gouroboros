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

package conway_test

import (
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/require"
)

// failingV2Spend is a Plutus V2 validator that always raises an error.
func failingV2Spend(t *testing.T) common.PlutusV2Script {
	t.Helper()
	var body syn.Term[syn.DeBruijn] = &syn.Error{}
	for range 3 {
		body = &syn.Lambda[syn.DeBruijn]{Body: body}
	}
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: lang.LanguageVersion{1, 0, 0},
		Term:    body,
	})
	require.NoError(t, err)
	wrapped, err := cbor.Encode(flat)
	require.NoError(t, err)
	return common.PlutusV2Script(wrapped)
}

// spendThenMintTx spends a script-locked input with a V2 validator and mints
// with a V3 policy. The spent input is also a reference input when overlap is
// set, which a V3 context rejects from protocol major 11.
func spendThenMintTx(
	t *testing.T,
	spendScript common.PlutusV2Script,
	policy common.PlutusV3Script,
	overlap bool,
) (*conway.ConwayTransaction, common.LedgerState) {
	t.Helper()
	input := shelley.MustNewShelleyTransactionInput(
		"0100000000000000000000000000000000000000000000000000000000000000",
		0,
	)
	scriptHash := spendScript.Hash()
	addr, err := common.NewAddressFromParts(
		common.AddressTypeScriptNone,
		common.AddressNetworkTestnet,
		scriptHash[:],
		nil,
	)
	require.NoError(t, err)
	var datumOption babbage.BabbageTransactionOutputDatumOption
	// [1, #6.24(h'00')]: inline datum holding the integer 0.
	_, err = cbor.Decode([]byte{0x82, 0x01, 0xd8, 0x18, 0x41, 0x00}, &datumOption)
	require.NoError(t, err)
	utxo := common.Utxo{
		Id: input,
		Output: &babbage.BabbageTransactionOutput{
			OutputAddress: addr,
			OutputAmount:  mary.MaryTransactionOutputValue{Amount: 1_000_000},
			DatumOption:   &datumOption,
		},
	}
	state := mockledger.NewLedgerStateBuilder().
		WithUtxoById(func(in common.TransactionInput) (common.Utxo, error) {
			if in.String() == input.String() {
				return utxo, nil
			}
			return common.Utxo{}, nil
		}).
		Build()
	mint := common.NewMultiAsset[*big.Int](
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			common.Blake2b224(policy.Hash()): {
				cbor.NewByteString([]byte("m")): big.NewInt(1),
			},
		},
	)
	refInputs := []shelley.ShelleyTransactionInput{}
	if overlap {
		refInputs = append(refInputs, input)
	}
	redeemerValue := common.RedeemerValue{
		Data: common.Datum{Data: data.NewInteger(big.NewInt(0))},
	}
	return &conway.ConwayTransaction{
		TxIsValid: false,
		Body: conway.ConwayTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxReferenceInputs: cbor.NewSetType(refInputs, false),
			TxMint:            &mint,
		},
		WitnessSet: conway.ConwayTransactionWitnessSet{
			WsPlutusV2Scripts: cbor.NewSetType(
				[]common.PlutusV2Script{spendScript},
				true,
			),
			WsPlutusV3Scripts: cbor.NewSetType(
				[]common.PlutusV3Script{policy},
				true,
			),
			WsRedeemers: conway.ConwayRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagSpend, Index: 0}: redeemerValue,
					{Tag: common.RedeemerTagMint, Index: 0}:  redeemerValue,
				},
			},
		},
	}, state
}

func TestEvaluatePlutusScriptsTranslatesAllContextsBeforeFailure(t *testing.T) {
	t.Parallel()
	pp := &conway.ConwayProtocolParameters{
		ProtocolVersion: common.ProtocolParametersProtocolVersion{Major: 11},
		CostModels: map[uint][]int64{
			1: testdata.Epoch653PlutusV3CostModel,
			2: testdata.Epoch653PlutusV3CostModel,
		},
	}
	budget := common.ExUnits{
		Memory: cek.DefaultExBudget.Mem,
		Steps:  cek.DefaultExBudget.Cpu,
	}
	policy := traceMintPolicy(t, "mint", false)

	t.Run("later context error wins over earlier script failure", func(t *testing.T) {
		t.Parallel()
		tx, state := spendThenMintTx(t, failingV2Spend(t), policy, true)
		_, err := conway.EvaluatePlutusScriptsWithLogs(tx, state, pp, &budget)
		var ctxErr common.ScriptContextConstructionError
		require.ErrorAs(t, err, &ctxErr)
		var scriptErr conway.PlutusScriptFailedError
		require.NotErrorAs(t, err, &scriptErr)
	})

	t.Run("script failure is reported when every context translates", func(t *testing.T) {
		t.Parallel()
		tx, state := spendThenMintTx(t, failingV2Spend(t), policy, false)
		results, err := conway.EvaluatePlutusScriptsWithLogs(tx, state, pp, &budget)
		var scriptErr conway.PlutusScriptFailedError
		require.ErrorAs(t, err, &scriptErr)
		require.Equal(t, common.RedeemerTagSpend, scriptErr.Tag)
		require.Empty(t, results)
	})
}
