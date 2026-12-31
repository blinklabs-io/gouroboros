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
	"encoding/base64"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/require"
)

// plutusFailureWire mirrors the CBOR form of cardano-ledger's
// PlutusWithContext.
type plutusFailureWire struct {
	cbor.StructAsArray
	ProtocolMajor uint
	Script        struct {
		cbor.StructAsArray
		Language uint
		Bytes    []byte
	}
	Args    cbor.RawMessage
	ExUnits struct {
		cbor.StructAsArray
		Memory int64
		Steps  int64
	}
	CostModel []int64
}

// decodeReconstruction decodes the reconstruction carried by err.
func decodeReconstruction(t *testing.T, err error) plutusFailureWire {
	t.Helper()
	var reconstructor interface {
		PlutusFailureReconstruction() ([]byte, error)
	}
	require.ErrorAs(t, err, &reconstructor)
	require.NotNil(t, reconstructor)
	encoded, err := reconstructor.PlutusFailureReconstruction()
	require.NoError(t, err)
	wire, err := base64.StdEncoding.DecodeString(string(encoded))
	require.NoError(t, err)
	var ret plutusFailureWire
	n, err := cbor.Decode(wire, &ret)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	return ret
}

// errorTestPlutus builds a script of the given language that raises error.
func errorTestPlutus(t *testing.T, version [3]uint32) common.Script {
	t.Helper()
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: uplcProgramVersion(version),
		Term:    &syn.Error{},
	})
	require.NoError(t, err)
	wrapper, err := cbor.Encode(flat)
	require.NoError(t, err)
	switch version {
	case lang.LanguageVersionV1:
		return common.PlutusV1Script(wrapper)
	case lang.LanguageVersionV2:
		return common.PlutusV2Script(wrapper)
	case lang.LanguageVersionV3:
		return common.PlutusV3Script(wrapper)
	case lang.LanguageVersionV4:
		return common.PlutusV4Script(wrapper)
	default:
		t.Fatalf("unsupported Plutus language version %v", version)
		return nil
	}
}

func decodePlutusData(t *testing.T, raw cbor.RawMessage) data.PlutusData {
	t.Helper()
	ret, err := data.Decode(raw)
	require.NoError(t, err)
	return ret
}

func requireDataEqual(t *testing.T, want, got data.PlutusData) {
	t.Helper()
	require.True(t, want.Equal(got), "want %s, got %s", want, got)
}

// requireScriptContext checks that ctx is a script context of the given
// language for scriptHash, carrying redeemer 0.
func requireScriptContext(
	t *testing.T,
	language uint,
	scriptHash common.ScriptHash,
	ctx data.PlutusData,
) {
	t.Helper()
	redeemer := evaluateTestRedeemerData().Data
	switch language {
	case 0, 1:
		constr, ok := ctx.(*data.Constr)
		require.True(t, ok, "context is %T", ctx)
		require.Len(t, constr.Fields(), 2)
	case 2:
		constr, ok := ctx.(*data.Constr)
		require.True(t, ok, "context is %T", ctx)
		require.Len(t, constr.Fields(), 3)
		requireDataEqual(t, redeemer, constr.Fields()[1])
	case 3:
		list, ok := ctx.(*data.List)
		require.True(t, ok, "context is %T", ctx)
		require.Len(t, list.Items(), 4)
		requireDataEqual(t, redeemer, list.Items()[1])
		requireDataEqual(
			t,
			data.NewByteString(scriptHash.Bytes()),
			list.Items()[3],
		)
	}
}

func setTestExUnits(tx *DijkstraTransaction, units common.ExUnits) {
	levels := []DijkstraRedeemers{tx.WitnessSet.WsRedeemers}
	for _, subTx := range tx.Body.TxSubTransactions.Items() {
		levels = append(levels, subTx.WitnessSet.WsRedeemers)
	}
	for _, level := range levels {
		for key, value := range level.Redeemers {
			value.ExUnits = units
			level.Redeemers[key] = value
		}
	}
}

// spendTestTx spends an input locked by plutusScript whose datum is datum.
func spendTestTx(
	t *testing.T,
	plutusScript common.Script,
	datum common.Datum,
) (*DijkstraTransaction, common.LedgerState) {
	t.Helper()
	input, utxo := dijkstraDatumHashScriptInput(t, plutusScript, datum, 0)
	witnesses := testDijkstraWitnessSet(t, plutusScript)
	witnesses.WsRedeemers = evaluateTestRedeemers(
		common.RedeemerKey{Tag: common.RedeemerTagSpend},
	)
	witnesses.WsPlutusData = cbor.NewSetType([]common.Datum{datum}, true)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
		},
		WitnessSet: witnesses,
		TxIsValid:  true,
	}
	ls := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{utxo}).
		Build()
	return tx, ls
}

func TestPlutusScriptFailureReconstruction(t *testing.T) {
	t.Parallel()
	datum := common.Datum{Data: data.NewInteger(big.NewInt(42))}
	// Memory and steps differ so that a swap is visible.
	declared := common.ExUnits{Memory: 9_000_000, Steps: 8_000_000}
	type builder func(
		*testing.T,
		common.Script,
	) (*DijkstraTransaction, common.LedgerState)
	topLevel := func(
		build func(*testing.T, common.Script) *DijkstraTransaction,
	) builder {
		return func(
			t *testing.T,
			s common.Script,
		) (*DijkstraTransaction, common.LedgerState) {
			return build(t, s), mockledger.NewLedgerStateBuilder().Build()
		}
	}
	spend := func(
		t *testing.T,
		s common.Script,
	) (*DijkstraTransaction, common.LedgerState) {
		return spendTestTx(t, s, datum)
	}
	subTxGuard := func(
		t *testing.T,
		s common.Script,
	) (*DijkstraTransaction, common.LedgerState) {
		return dijkstraSubtransactionPlutusGuardTx(t, s, false)
	}
	mint := topLevel(evaluateTestMintTx)
	guard := topLevel(evaluateTestTopLevelGuardTx)
	cases := []struct {
		name     string
		version  [3]uint32
		language uint
		build    builder
		// args is the argument count of a V1 or V2 script; later languages
		// take the script context alone.
		args int
	}{
		{"V1 mint", lang.LanguageVersionV1, 0, mint, 2},
		{"V1 spend", lang.LanguageVersionV1, 0, spend, 3},
		{"V2 mint", lang.LanguageVersionV2, 1, mint, 2},
		{"V2 spend", lang.LanguageVersionV2, 1, spend, 3},
		{"V3 mint", lang.LanguageVersionV3, 2, mint, 0},
		{"V3 spend", lang.LanguageVersionV3, 2, spend, 0},
		{"V4 mint", lang.LanguageVersionV4, 3, mint, 0},
		{"V4 guard", lang.LanguageVersionV4, 3, guard, 0},
		{
			"sub-transaction V4 mint",
			lang.LanguageVersionV4,
			3,
			evaluateTestSubTxMintTx,
			0,
		},
		{"sub-transaction V4 guard", lang.LanguageVersionV4, 3, subTxGuard, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pp := dijkstraGuardTestPParams()
			// Give every language its own cost model.
			for language, model := range pp.CostModels {
				model[len(model)-1] = int64(language) + 1
			}
			plutusScript := errorTestPlutus(t, tc.version)
			tx, ls := tc.build(t, plutusScript)
			setTestExUnits(tx, declared)

			err := UtxoValidatePlutusScripts(tx, 0, ls, pp)
			var scriptErr conway.PlutusScriptFailedError
			require.ErrorAs(t, err, &scriptErr)
			got := decodeReconstruction(t, err)

			require.Equal(t, pp.ProtocolVersion.Major, got.ProtocolMajor)
			require.Equal(t, tc.language, got.Script.Language)
			require.Equal(
				t,
				plutusScript.RawScriptBytes(),
				got.Script.Bytes,
			)
			require.Equal(t, declared.Memory, got.ExUnits.Memory)
			require.Equal(t, declared.Steps, got.ExUnits.Steps)
			require.Equal(t, pp.CostModels[tc.language], got.CostModel)

			if tc.args == 0 {
				requireScriptContext(
					t,
					tc.language,
					plutusScript.Hash(),
					decodePlutusData(t, got.Args),
				)
				return
			}
			var args []cbor.RawMessage
			_, err = cbor.Decode(got.Args, &args)
			require.NoError(t, err)
			require.Len(t, args, tc.args)
			if tc.args == 3 {
				requireDataEqual(t, datum.Data, decodePlutusData(t, args[0]))
			}
			requireDataEqual(
				t,
				evaluateTestRedeemerData().Data,
				decodePlutusData(t, args[tc.args-2]),
			)
			requireScriptContext(
				t,
				tc.language,
				plutusScript.Hash(),
				decodePlutusData(t, args[tc.args-1]),
			)
		})
	}
}

// An evaluation that overrides the declared units reports the units the script
// ran under.
func TestPlutusScriptFailureReconstructionUsesEvaluationBudget(t *testing.T) {
	t.Parallel()
	budget := common.ExUnits{Memory: 7_000_000, Steps: 6_000_000}
	for _, version := range [][3]uint32{
		lang.LanguageVersionV3,
		lang.LanguageVersionV4,
	} {
		tx := evaluateTestMintTx(t, errorTestPlutus(t, version))
		_, err := EvaluatePlutusScripts(
			tx,
			mockledger.NewLedgerStateBuilder().Build(),
			dijkstraGuardTestPParams(),
			budget,
		)
		got := decodeReconstruction(t, err)
		require.Equal(t, budget.Memory, got.ExUnits.Memory)
		require.Equal(t, budget.Steps, got.ExUnits.Steps)
	}
}

// guardCheckSkipped skips the Plutus V1 to V3 feature check while keeping the
// guards of the transaction visible.
type guardCheckSkipped struct {
	*DijkstraTransaction
}

func (guardCheckSkipped) CheckPlutusV1V3Features() error {
	return nil
}

// The ledger refuses a V1-V3 context for a script-hash guard, so the guard
// rule's execution failure is reachable only with that check skipped.
func TestGuardingPlutusScriptFailureReconstruction(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		version  [3]uint32
		language uint
		args     int
	}{
		{"V1", lang.LanguageVersionV1, 0, 2},
		{"V2", lang.LanguageVersionV2, 1, 2},
		{"V3", lang.LanguageVersionV3, 2, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pp := dijkstraGuardTestPParams()
			plutusScript := errorTestPlutus(t, tc.version)
			tx := evaluateTestTopLevelGuardTx(t, plutusScript)
			_, err := validateGuardingPlutusScripts(
				guardCheckSkipped{tx},
				mockledger.NewLedgerStateBuilder().Build(),
				&pp.ConwayProtocolParameters,
				map[common.ScriptHash]common.Script{
					plutusScript.Hash(): plutusScript,
				},
				nil,
				nil,
			)
			got := decodeReconstruction(t, err)
			require.Equal(t, tc.language, got.Script.Language)
			require.Equal(t, plutusScript.RawScriptBytes(), got.Script.Bytes)
			require.Equal(t, evaluateTestBudget.Memory, got.ExUnits.Memory)
			require.Equal(t, pp.CostModels[tc.language], got.CostModel)
			if tc.args == 0 {
				requireScriptContext(
					t,
					tc.language,
					plutusScript.Hash(),
					decodePlutusData(t, got.Args),
				)
				return
			}
			var args []cbor.RawMessage
			_, err = cbor.Decode(got.Args, &args)
			require.NoError(t, err)
			require.Len(t, args, tc.args)
			requireDataEqual(
				t,
				evaluateTestRedeemerData().Data,
				decodePlutusData(t, args[0]),
			)
		})
	}
}
