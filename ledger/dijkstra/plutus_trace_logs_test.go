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
	"fmt"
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

// evaluateTestMultiScriptWitnesses witnesses scripts, with a redeemer of tag
// for each one at its position in scripts.
func evaluateTestMultiScriptWitnesses(
	t *testing.T,
	tag common.RedeemerTag,
	scripts []common.Script,
) DijkstraTransactionWitnessSet {
	t.Helper()
	var witnesses DijkstraTransactionWitnessSet
	var v3 []common.PlutusV3Script
	var v4 []common.PlutusV4Script
	keys := make([]common.RedeemerKey, 0, len(scripts))
	for idx, s := range scripts {
		switch s := s.(type) {
		case common.PlutusV3Script:
			v3 = append(v3, s)
		case common.PlutusV4Script:
			v4 = append(v4, s)
		default:
			t.Fatalf("unsupported script type %T", s)
		}
		keys = append(keys, common.RedeemerKey{
			Tag:   tag,
			Index: uint32(idx), //nolint:gosec // a handful of test scripts
		})
	}
	if len(v3) > 0 {
		witnesses.WsPlutusV3Scripts = cbor.NewSetType(v3, false)
	}
	if len(v4) > 0 {
		witnesses.WsPlutusV4Scripts = cbor.NewSetType(v4, false)
	}
	witnesses.WsRedeemers = evaluateTestRedeemers(keys...)
	return witnesses
}

// evaluateTestMultiMintTx mints one token under each of scripts in the top
// level of a transaction, the mint redeemer index of each script being its
// position in scripts. Callers pass scripts in policy ID order.
func evaluateTestMultiMintTx(
	t *testing.T,
	scripts ...common.Script,
) *DijkstraTransaction {
	t.Helper()
	policies := make(map[common.Blake2b224]map[cbor.ByteString]*big.Int)
	for _, s := range scripts {
		policies[s.Hash()] = map[cbor.ByteString]*big.Int{
			cbor.NewByteString(nil): big.NewInt(1),
		}
	}
	mint := common.NewMultiAsset(policies)
	return &DijkstraTransaction{
		Body: DijkstraTransactionBody{TxMint: &mint},
		WitnessSet: evaluateTestMultiScriptWitnesses(
			t, common.RedeemerTagMint, scripts,
		),
		TxIsValid: true,
	}
}

func TestEvaluatePlutusScriptsKeepsResultsBeforeFailure(t *testing.T) {
	t.Parallel()
	zero := uint32(0)
	mint0 := common.RedeemerKey{Tag: common.RedeemerTagMint}
	// ordered returns a succeeding and a failing script of version whose
	// hashes sort in that order, so the succeeding one has redeemer index 0
	// and runs first.
	ordered := func(t *testing.T, version [3]uint32) []common.Script {
		ok := dijkstraTraceTestPlutus(t, version, "ok", false)
		okHash := ok.Hash()
		for i := range 64 {
			fail := dijkstraTraceTestPlutus(
				t, version, fmt.Sprintf("fail-%d", i), true,
			)
			failHash := fail.Hash()
			if bytes.Compare(okHash[:], failHash[:]) < 0 {
				return []common.Script{ok, fail}
			}
		}
		t.Fatal("no failing script sorts after the succeeding one")
		return nil
	}
	sameLevel := func(
		build func(*testing.T, ...common.Script) *DijkstraTransaction,
		version [3]uint32,
	) func(*testing.T) (*DijkstraTransaction, common.LedgerState) {
		return func(t *testing.T) (*DijkstraTransaction, common.LedgerState) {
			return build(t, ordered(t, version)...),
				mockledger.NewLedgerStateBuilder().Build()
		}
	}
	cases := []struct {
		name      string
		build     func(*testing.T) (*DijkstraTransaction, common.LedgerState)
		subTx     *uint32
		failLog   string
		succeeded []PlutusRedeemerEvaluation
	}{
		{
			name: "top-level failure after a sub-transaction",
			build: func(t *testing.T) (*DijkstraTransaction, common.LedgerState) {
				tx, ls := evaluateTestSubTxMintTx(t, dijkstraTraceTestPlutus(
					t, lang.LanguageVersionV4, "sub-ok", false,
				))
				top := evaluateTestMintTx(t, dijkstraTraceTestPlutus(
					t, lang.LanguageVersionV4, "top-fail", true,
				))
				tx.Body.TxMint = top.Body.TxMint
				tx.WitnessSet = top.WitnessSet
				return tx, ls
			},
			failLog: "top-fail",
			succeeded: []PlutusRedeemerEvaluation{{
				SubTransactionIndex: &zero,
				Key:                 mint0,
				Logs:                []string{"sub-ok"},
			}},
		},
		{
			name: "sub-transaction failure with the same redeemer key",
			build: func(t *testing.T) (*DijkstraTransaction, common.LedgerState) {
				tx, ls := evaluateTestSubTxMintTx(t, dijkstraTraceTestPlutus(
					t, lang.LanguageVersionV4, "sub-fail", true,
				))
				top := evaluateTestMintTx(t, dijkstraTraceTestPlutus(
					t, lang.LanguageVersionV4, "top-ok", false,
				))
				tx.Body.TxMint = top.Body.TxMint
				tx.WitnessSet = top.WitnessSet
				return tx, ls
			},
			subTx:   &zero,
			failLog: "sub-fail",
		},
		{
			name: "V4 failure after a V3 script at the same level",
			build: func(t *testing.T) (*DijkstraTransaction, common.LedgerState) {
				return evaluateTestMultiMintTx(
					t,
					dijkstraTraceTestPlutus(t, lang.LanguageVersionV3, "v3-ok", false),
					dijkstraTraceTestPlutus(t, lang.LanguageVersionV4, "v4-fail", true),
				), mockledger.NewLedgerStateBuilder().Build()
			},
			failLog: "v4-fail",
			succeeded: []PlutusRedeemerEvaluation{{
				Logs: []string{"v3-ok"},
			}},
		},
		{
			name:      "V3 mint failure after a V3 mint at the same level",
			build:     sameLevel(evaluateTestMultiMintTx, lang.LanguageVersionV3),
			failLog:   "fail-",
			succeeded: []PlutusRedeemerEvaluation{{Key: mint0, Logs: []string{"ok"}}},
		},
		{
			name:      "V4 mint failure after a V4 mint at the same level",
			build:     sameLevel(evaluateTestMultiMintTx, lang.LanguageVersionV4),
			failLog:   "fail-",
			succeeded: []PlutusRedeemerEvaluation{{Key: mint0, Logs: []string{"ok"}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tx, ls := tc.build(t)
			results, err := EvaluatePlutusScripts(
				tx, ls, dijkstraGuardTestPParams(), evaluateTestBudget,
			)
			var levelErr PlutusScriptLevelFailedError
			require.ErrorAs(t, err, &levelErr)
			require.Equal(t, tc.subTx, levelErr.SubTransactionIndex)
			var scriptErr conway.PlutusScriptFailedError
			require.ErrorAs(t, err, &scriptErr)
			require.Len(t, scriptErr.Logs, 1)
			require.Contains(t, scriptErr.Logs[0], tc.failLog)
			require.Len(t, results, len(tc.succeeded))
			for idx, want := range tc.succeeded {
				got := results[idx]
				require.Equal(t, want.SubTransactionIndex, got.SubTransactionIndex)
				require.Equal(t, want.Logs, got.Logs)
				require.NotZero(t, got.ExUnits.Steps)
				if want.Key != (common.RedeemerKey{}) {
					require.Equal(t, want.Key, got.Key)
				}
			}
		})
	}
}
