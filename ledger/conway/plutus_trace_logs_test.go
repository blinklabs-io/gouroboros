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
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/builtin"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/require"
)

// traceMintPolicy builds the Plutus V3 policy
// (lam ctx [(force (builtin trace)) (con string message) (con unit ())]),
// or, when fail is set, one that traces message and then raises error.
func traceMintPolicy(
	t *testing.T,
	message string,
	fail bool,
) common.PlutusV3Script {
	t.Helper()
	var result syn.Term[syn.DeBruijn] = &syn.Constant{Con: &syn.Unit{}}
	if fail {
		result = &syn.Delay[syn.DeBruijn]{Term: &syn.Error{}}
	}
	var body syn.Term[syn.DeBruijn] = &syn.Apply[syn.DeBruijn]{
		Function: &syn.Apply[syn.DeBruijn]{
			Function: &syn.Force[syn.DeBruijn]{
				Term: &syn.Builtin{DefaultFunction: builtin.Trace},
			},
			Argument: &syn.Constant{Con: &syn.String{Inner: message}},
		},
		Argument: result,
	}
	if fail {
		body = &syn.Force[syn.DeBruijn]{Term: body}
	}
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: lang.LanguageVersion{1, 1, 0},
		Term:    &syn.Lambda[syn.DeBruijn]{Body: body},
	})
	require.NoError(t, err)
	wrapped, err := cbor.Encode(flat)
	require.NoError(t, err)
	return common.PlutusV3Script(wrapped)
}

func traceMintTx(policy common.PlutusV3Script) *conway.ConwayTransaction {
	mint := common.NewMultiAsset[*big.Int](
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			common.Blake2b224(policy.Hash()): {
				cbor.NewByteString([]byte("trace")): big.NewInt(1),
			},
		},
	)
	return &conway.ConwayTransaction{
		TxIsValid: true,
		Body:      conway.ConwayTransactionBody{TxMint: &mint},
		WitnessSet: conway.ConwayTransactionWitnessSet{
			WsPlutusV3Scripts: cbor.NewSetType(
				[]common.PlutusV3Script{policy},
				true,
			),
			WsRedeemers: conway.ConwayRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagMint, Index: 0}: {
						Data: common.Datum{
							Data: data.NewInteger(big.NewInt(0)),
						},
					},
				},
			},
		},
	}
}

func TestEvaluatePlutusScriptsWithLogsReturnsTraces(t *testing.T) {
	t.Parallel()
	pp := &conway.ConwayProtocolParameters{
		ProtocolVersion: common.ProtocolParametersProtocolVersion{Major: 11},
		CostModels: map[uint][]int64{
			2: testdata.Epoch653PlutusV3CostModel,
		},
	}
	state := mockledger.NewLedgerStateBuilder().Build()
	budget := common.ExUnits{
		Memory: cek.DefaultExBudget.Mem,
		Steps:  cek.DefaultExBudget.Cpu,
	}
	key := common.RedeemerKey{Tag: common.RedeemerTagMint, Index: 0}

	results, err := conway.EvaluatePlutusScriptsWithLogs(
		traceMintTx(traceMintPolicy(t, "hello-trace", false)),
		state,
		pp,
		&budget,
	)
	require.NoError(t, err)
	require.Contains(t, results, key)
	require.Equal(t, []string{"hello-trace"}, results[key].Logs)
	require.Positive(t, results[key].ExUnits.Steps)

	_, err = conway.EvaluatePlutusScriptsWithLogs(
		traceMintTx(traceMintPolicy(t, "about-to-fail", true)),
		state,
		pp,
		&budget,
	)
	var scriptErr conway.PlutusScriptFailedError
	require.ErrorAs(t, err, &scriptErr)
	require.Equal(t, []string{"about-to-fail"}, scriptErr.Logs)
}
