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
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/builtin"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/require"
)

// dijkstraTraceTestPlutus builds a script for version that traces message
// and then returns unit, or raises error when fail is set.
func dijkstraTraceTestPlutus(
	t *testing.T,
	version [3]uint32,
	message string,
	fail bool,
) common.Script {
	t.Helper()
	var result syn.Term[syn.DeBruijn] = &syn.Constant{Con: &syn.Unit{}}
	if fail {
		// Delayed so that trace runs before the error is raised.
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
	body = &syn.Lambda[syn.DeBruijn]{Body: body}
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: uplcProgramVersion(version),
		Term:    body,
	})
	require.NoError(t, err)
	wrapper, err := cbor.Encode(flat)
	require.NoError(t, err)
	switch version {
	case lang.LanguageVersionV3:
		return common.PlutusV3Script(wrapper)
	case lang.LanguageVersionV4:
		return common.PlutusV4Script(wrapper)
	default:
		t.Fatalf("unsupported Plutus language version %v", version)
		return nil
	}
}

// evaluateTestSubTxMintTx mints under plutusScript in the only
// sub-transaction of a transaction whose top level runs no script.
func evaluateTestSubTxMintTx(
	t *testing.T,
	plutusScript common.Script,
) (*DijkstraTransaction, common.LedgerState) {
	t.Helper()
	mint := common.NewMultiAsset(
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			plutusScript.Hash(): {cbor.NewByteString(nil): big.NewInt(1)},
		},
	)
	witnesses := testDijkstraWitnessSet(t, plutusScript)
	witnesses.WsRedeemers = evaluateTestRedeemers(
		common.RedeemerKey{Tag: common.RedeemerTagMint},
	)
	return &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxSubTransactions: cbor.NewSetType(
				[]DijkstraSubTransaction{{
					Body:       DijkstraSubTransactionBody{TxMint: &mint},
					WitnessSet: witnesses,
				}},
				true,
			),
		},
		TxIsValid: true,
	}, mockledger.NewLedgerStateBuilder().Build()
}

func TestEvaluatePlutusScriptsReturnsTraceLogs(t *testing.T) {
	t.Parallel()
	topLevel := func(
		build func(*testing.T, common.Script) *DijkstraTransaction,
	) func(*testing.T, common.Script) (*DijkstraTransaction, common.LedgerState) {
		return func(
			t *testing.T,
			s common.Script,
		) (*DijkstraTransaction, common.LedgerState) {
			return build(t, s), mockledger.NewLedgerStateBuilder().Build()
		}
	}
	subTxGuard := func(
		t *testing.T,
		s common.Script,
	) (*DijkstraTransaction, common.LedgerState) {
		return dijkstraSubtransactionPlutusGuardTx(t, s, false)
	}
	cases := []struct {
		name    string
		version [3]uint32
		build   func(
			*testing.T,
			common.Script,
		) (*DijkstraTransaction, common.LedgerState)
		subTx bool
	}{
		{"Plutus V3 mint", lang.LanguageVersionV3, topLevel(evaluateTestMintTx), false},
		{"Plutus V4 mint", lang.LanguageVersionV4, topLevel(evaluateTestMintTx), false},
		{"Plutus V4 guard", lang.LanguageVersionV4, topLevel(evaluateTestTopLevelGuardTx), false},
		{"sub-transaction Plutus V4 mint", lang.LanguageVersionV4, evaluateTestSubTxMintTx, true},
		{"sub-transaction Plutus V4 guard", lang.LanguageVersionV4, subTxGuard, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pp := dijkstraGuardTestPParams()

			tx, ls := tc.build(t, dijkstraTraceTestPlutus(
				t, tc.version, "hello-trace", false,
			))
			results, err := EvaluatePlutusScripts(tx, ls, pp, evaluateTestBudget)
			require.NoError(t, err)
			require.Len(t, results, 1)
			require.Equal(t, tc.subTx, results[0].SubTransactionIndex != nil)
			require.Equal(t, []string{"hello-trace"}, results[0].Logs)

			tx, ls = tc.build(t, dijkstraTraceTestPlutus(
				t, tc.version, "about-to-fail", true,
			))
			_, err = EvaluatePlutusScripts(tx, ls, pp, evaluateTestBudget)
			var scriptErr conway.PlutusScriptFailedError
			require.ErrorAs(t, err, &scriptErr)
			require.Equal(t, []string{"about-to-fail"}, scriptErr.Logs)
		})
	}
}
