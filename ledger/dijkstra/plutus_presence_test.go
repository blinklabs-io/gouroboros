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
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/builtin"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/require"
)

// A script context built through an execution wrapper must keep each field the
// body explicitly encodes as zero.
func TestDijkstraExecutionWrappersKeepExplicitZeroFields(t *testing.T) {
	t.Parallel()

	fields := map[string]uint{
		"validity upper bound":   3,
		"validity lower bound":   8,
		"current treasury value": 21,
	}
	for field, key := range fields {
		// A sub-transaction level shares its parent's stored bytes, so it
		// cannot recover a lost field by reading them.
		for _, subLevel := range []bool{false, true} {
			name := "top-level " + field
			if subLevel {
				name = "sub-transaction " + field
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				requireWrappersKeepZeroField(t, key, subLevel)
			})
		}
	}
}

func requireWrappersKeepZeroField(t *testing.T, key uint, subLevel bool) {
	t.Helper()
	bodyFields := map[uint]any{
		0: cbor.NewSetType([]shelley.ShelleyTransactionInput{}, true),
		1: []DijkstraTransactionOutput{},
	}
	if !subLevel {
		bodyFields[2] = uint64(0)
	}
	bodyFields[key] = uint64(0)
	bodyCbor, err := cbor.Encode(bodyFields)
	require.NoError(t, err)

	tx := &DijkstraTransaction{}
	if subLevel {
		var subTx DijkstraSubTransaction
		require.NoError(t, subTx.Body.UnmarshalCBOR(bodyCbor))
		tx.Body.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{subTx},
			true,
		)
	} else {
		require.NoError(t, tx.Body.UnmarshalCBOR(bodyCbor))
	}

	level := dijkstraTransactionLevels(tx)[0]
	slotState := mockledger.NewLedgerStateBuilder().Build()
	want, err := script.NewTxInfoV3FromTransaction(
		slotState, level, nil, common.ProtocolVersionDijkstra,
	)
	require.NoError(t, err)
	// The wrappers are compared against a context built from the same level,
	// so a decode that lost the field's presence would satisfy both sides.
	// Pin that the expected context itself carries the explicit zero.
	requireContextHasPresentField(t, mustToPlutusData(t, want), key)

	for name, wrapped := range map[string]common.Transaction{
		"V3 execution": transactionWithoutRedeemers{
			Transaction: transactionWithAvailablePlutusScripts{
				Transaction: level,
			},
		},
		"V4 context and guards": plutusV4BaseTransaction{
			transactionWithoutGuardingRedeemers{Transaction: level},
		},
	} {
		got, err := script.NewTxInfoV3FromTransaction(
			slotState, wrapped, nil, common.ProtocolVersionDijkstra,
		)
		require.NoError(t, err, name)
		require.Equal(
			t,
			mustToPlutusData(t, want),
			mustToPlutusData(t, got),
			name,
		)
	}
}

// requireContextHasPresentField asserts that a V3 TxInfo encodes the body
// field with the given key as present: a finite validity bound for keys 3 and
// 8, and Just for the current treasury value (key 21).
func requireContextHasPresentField(
	t *testing.T,
	txInfo data.PlutusData,
	key uint,
) {
	t.Helper()
	const (
		validRangeIndex       = 7
		currentTreasuryIndex  = 14
		finiteExtendedTag     = 1
		justTag               = 0
		lowerBoundIntervalIdx = 0
		upperBoundIntervalIdx = 1
	)
	constr, ok := txInfo.(*data.Constr)
	require.True(t, ok)
	fields := constr.Fields()
	switch key {
	case 3, 8:
		interval, ok := fields[validRangeIndex].(*data.Constr)
		require.True(t, ok)
		idx := lowerBoundIntervalIdx
		if key == 3 {
			idx = upperBoundIntervalIdx
		}
		bound, ok := interval.Fields()[idx].(*data.Constr)
		require.True(t, ok)
		extended, ok := bound.Fields()[0].(*data.Constr)
		require.True(t, ok)
		require.Equal(
			t,
			int64(finiteExtendedTag),
			extended.Tag.Int64(),
			"explicit zero validity bound must be a finite bound",
		)
	case 21:
		treasury, ok := fields[currentTreasuryIndex].(*data.Constr)
		require.True(t, ok)
		require.Equal(
			t,
			int64(justTag),
			treasury.Tag.Int64(),
			"explicit zero treasury value must be Just",
		)
	default:
		t.Fatalf("unsupported body key %d", key)
	}
}

// dijkstraZeroTreasuryScript builds a script that fails unless its context
// carries a current treasury value of Just 0.
func dijkstraZeroTreasuryScript(
	t *testing.T,
	version [3]uint32,
) common.Script {
	t.Helper()
	apply := func(
		fn builtin.DefaultFunction,
		forces int,
		args ...syn.Term[syn.DeBruijn],
	) syn.Term[syn.DeBruijn] {
		var term syn.Term[syn.DeBruijn] = &syn.Builtin{DefaultFunction: fn}
		for range forces {
			term = &syn.Force[syn.DeBruijn]{Term: term}
		}
		for _, arg := range args {
			term = &syn.Apply[syn.DeBruijn]{Function: term, Argument: arg}
		}
		return term
	}
	// V4 list-encodes ScriptContext and TxInfo; V3 encodes both as Constr.
	fields := func(value syn.Term[syn.DeBruijn]) syn.Term[syn.DeBruijn] {
		if version == lang.LanguageVersionV4 {
			return apply(builtin.UnListData, 0, value)
		}
		return apply(builtin.SndPair, 2, apply(builtin.UnConstrData, 0, value))
	}
	treasuryIndex := 14
	if version == lang.LanguageVersionV4 {
		treasuryIndex = 17
	}
	context := &syn.Var[syn.DeBruijn]{Name: 1}
	rest := fields(apply(builtin.HeadList, 1, fields(context)))
	for range treasuryIndex {
		rest = apply(builtin.TailList, 1, rest)
	}
	condition := apply(
		builtin.EqualsData,
		0,
		apply(builtin.HeadList, 1, rest),
		&syn.Constant{Con: &syn.Data{
			Inner: data.NewConstr(0, data.NewInteger(big.NewInt(0))),
		}},
	)
	term := &syn.Force[syn.DeBruijn]{Term: apply(
		builtin.IfThenElse,
		1,
		condition,
		&syn.Delay[syn.DeBruijn]{Term: &syn.Constant{Con: &syn.Unit{}}},
		&syn.Delay[syn.DeBruijn]{Term: &syn.Error{}},
	)}
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: uplcProgramVersion(version),
		Term:    &syn.Lambda[syn.DeBruijn]{Body: term},
	})
	require.NoError(t, err)
	wrapper, err := cbor.Encode(flat)
	require.NoError(t, err)
	if version == lang.LanguageVersionV4 {
		return common.PlutusV4Script(wrapper)
	}
	return common.PlutusV3Script(wrapper)
}

// A running script must observe an explicit zero treasury value on every
// execution path, and must not observe one the body omits.
func TestDijkstraScriptsObserveExplicitZeroTreasury(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		version [3]uint32
		build   func(*testing.T, common.Script) *DijkstraTransaction
	}{
		{"V3 mint", lang.LanguageVersionV3, evaluateTestMintTx},
		{"V4 guard", lang.LanguageVersionV4, evaluateTestTopLevelGuardTx},
	} {
		for _, present := range []bool{true, false} {
			name := tc.name + " absent"
			if present {
				name = tc.name + " zero"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				tx := tc.build(t, dijkstraZeroTreasuryScript(t, tc.version))
				tx.Body.SetCurrentTreasuryValuePresence(present)
				_, err := EvaluatePlutusScripts(
					tx,
					mockledger.NewLedgerStateBuilder().Build(),
					dijkstraGuardTestPParams(),
					evaluateTestBudget,
				)
				if present {
					require.NoError(t, err)
					return
				}
				var failed PlutusScriptLevelFailedError
				require.ErrorAs(t, err, &failed)
			})
		}
	}
}
