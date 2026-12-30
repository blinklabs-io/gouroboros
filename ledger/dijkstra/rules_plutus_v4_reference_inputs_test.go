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
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/stretchr/testify/require"
)

// TestUtxoValidatePlutusScriptsV4ReferenceInputOverlap pins the cardano-ledger
// behavior (Dijkstra TxInfo.hs, PlutusV4 toPlutusTxInfo): translating a level
// to a V4 TxInfo fails if that level spends and references the same input. A
// level is translated for its own V4 scripts, and a sub-transaction is also
// translated for a top-level V4 guard (transGuardingTopTxInfo), but not for
// any other top-level V4 script.
func TestUtxoValidatePlutusScriptsV4ReferenceInputOverlap(t *testing.T) {
	v4 := dijkstraGuardTestPlutus(t, lang.LanguageVersionV4, false)
	pp := dijkstraGuardTestPParams()
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra

	topLevel := func(purpose overlapPurpose) func(
		*testing.T,
	) (*DijkstraTransaction, common.LedgerState) {
		return func(t *testing.T) (*DijkstraTransaction, common.LedgerState) {
			return dijkstraOverlappingInputTx(t, purpose, v4)
		}
	}
	// besideSubTx adds an overlapping sub-transaction without scripts or
	// redeemers to tx.
	besideSubTx := func(
		t *testing.T,
		tx *DijkstraTransaction,
	) (*DijkstraTransaction, common.LedgerState) {
		t.Helper()
		subTx, utxo := dijkstraOverlappingSubTransaction(t)
		tx.Body.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{subTx},
			true,
		)
		return tx, mockledger.NewLedgerStateBuilder().
			WithUtxos([]common.Utxo{utxo}).
			Build()
	}

	for _, tc := range []struct {
		name       string
		build      func(*testing.T) (*DijkstraTransaction, common.LedgerState)
		wantReject bool
	}{
		{
			name: "top-level guard beside overlapping sub-transaction",
			build: func(
				t *testing.T,
			) (*DijkstraTransaction, common.LedgerState) {
				return besideSubTx(t, evaluateTestTopLevelGuardTx(t, v4))
			},
			wantReject: true,
		},
		{
			name:       "top-level guard with its own overlap",
			build:      topLevel(overlapPurposeGuarding),
			wantReject: true,
		},
		{
			name:       "top-level spend with its own overlap",
			build:      topLevel(overlapPurposeSpending),
			wantReject: true,
		},
		{
			name:       "top-level withdrawal with its own overlap",
			build:      topLevel(overlapPurposeRewarding),
			wantReject: true,
		},
		{
			name: "sub-transaction mint with its own overlap",
			build: func(
				t *testing.T,
			) (*DijkstraTransaction, common.LedgerState) {
				subTx, utxo := dijkstraOverlappingSubTransaction(t)
				mintTx := evaluateTestMintTx(t, v4)
				subTx.Body.TxMint = mintTx.Body.TxMint
				subTx.WitnessSet = mintTx.WitnessSet
				return dijkstraSingleSubTx(subTx),
					mockledger.NewLedgerStateBuilder().
						WithUtxos([]common.Utxo{utxo}).
						Build()
			},
			wantReject: true,
		},
		{
			name: "top-level mint beside overlapping sub-transaction",
			build: func(
				t *testing.T,
			) (*DijkstraTransaction, common.LedgerState) {
				return besideSubTx(t, evaluateTestMintTx(t, v4))
			},
		},
		{
			name: "top-level guard with overlap only across levels",
			build: func(
				t *testing.T,
			) (*DijkstraTransaction, common.LedgerState) {
				_, subUtxo := dijkstraOverlappingSubTransaction(t)
				subInput, _ := dijkstraReferenceScriptInput(nil, 950)
				topInput, _ := dijkstraReferenceScriptInput(nil, 951)
				tx := evaluateTestTopLevelGuardTx(t, v4)
				tx.Body.TxInputs = conway.NewConwayTransactionInputSet(
					[]shelley.ShelleyTransactionInput{topInput},
				)
				tx.Body.TxReferenceInputs = dijkstraReferenceInputSet(subInput)
				tx.Body.TxSubTransactions = cbor.NewSetType(
					[]DijkstraSubTransaction{{
						Body: DijkstraSubTransactionBody{
							TxInputs: conway.NewConwayTransactionInputSet(
								[]shelley.ShelleyTransactionInput{subInput},
							),
							TxReferenceInputs: dijkstraReferenceInputSet(
								topInput,
							),
						},
					}},
					true,
				)
				return tx, mockledger.NewLedgerStateBuilder().
					WithUtxos([]common.Utxo{
						subUtxo,
						{Id: topInput, Output: subUtxo.Output},
					}).
					Build()
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, state := tc.build(t)
			err := UtxoValidatePlutusScripts(tx, 0, state, pp)
			if !tc.wantReject {
				require.NoError(t, err)
				return
			}
			var construction conway.ScriptContextConstructionError
			require.ErrorAs(t, err, &construction)
			require.ErrorContains(t, err, "is also a regular input")

			// A translation error is a phase-1 failure, so declaring the
			// scripts invalid does not turn it into an accepted failure.
			tx.TxIsValid = false
			err = UtxoValidatePlutusScripts(tx, 0, state, pp)
			require.ErrorAs(t, err, &construction)
			require.ErrorContains(t, err, "is also a regular input")
		})
	}
}
