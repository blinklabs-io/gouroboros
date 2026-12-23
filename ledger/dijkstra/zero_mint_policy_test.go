// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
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
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

func zeroPolicyMint(quantity int64) *common.MultiAsset[common.MultiAssetTypeMint] {
	mint := common.NewMultiAsset[common.MultiAssetTypeMint](
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeMint{
			{}: {cbor.NewByteString(nil): big.NewInt(quantity)},
		},
	)
	return &mint
}

// A mint entry at the all-zero policy needs a script with that hash at every
// transaction level, like any other minting policy.
func TestDijkstraZeroMintPolicyRequiresScript(t *testing.T) {
	t.Parallel()
	for _, subtransaction := range []bool{false, true} {
		name := "top"
		if subtransaction {
			name = "subtransaction"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tx := &DijkstraTransaction{TxIsValid: true}
			if subtransaction {
				tx = dijkstraSingleSubTx(DijkstraSubTransaction{
					Body: DijkstraSubTransactionBody{TxMint: zeroPolicyMint(1)},
				})
			} else {
				tx.Body.TxMint = zeroPolicyMint(1)
			}
			err := UtxoValidateRedeemerAndScriptWitnesses(
				tx,
				0,
				mockledger.NewLedgerStateBuilder().Build(),
				dijkstraGuardTestPParams(),
			)
			var missing common.MissingScriptWitnessesError
			require.ErrorAs(t, err, &missing)
			require.Equal(t, common.ScriptHash{}, missing.ScriptHash)
		})
	}
}

// The mint field carries no ADA, so a quantity at the all-zero policy and empty
// asset name cannot fund lovelace in an output.
func TestDijkstraZeroMintPolicyIsNotLovelace(t *testing.T) {
	t.Parallel()
	const inputAmount = uint64(100_000_000)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	state := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{{
			Id: input,
			Output: shelley.ShelleyTransactionOutput{
				OutputAmount: inputAmount,
			},
		}}).
		Build()
	tx := &DijkstraTransaction{
		TxIsValid: true,
		Body: DijkstraTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxOutputs: []DijkstraTransactionOutput{{
				Output: babbage.BabbageTransactionOutput{
					OutputAmount: mary.MaryTransactionOutputValue{
						Amount: inputAmount + 5_000_000,
					},
				},
			}},
			TxMint: zeroPolicyMint(5_000_000),
		},
	}
	require.Error(t, UtxoValidateValueNotConservedUtxo(
		tx, 0, state, &DijkstraProtocolParameters{},
	))
}
