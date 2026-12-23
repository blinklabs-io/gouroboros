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

package babbage_test

import (
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

// A quantity minted at the all-zero policy and empty asset name is a native
// asset like any other, so it must appear in the produced value.
func TestValueConservationZeroMintPolicyIsNativeAsset(t *testing.T) {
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
	mint := common.NewMultiAsset[common.MultiAssetTypeMint](
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeMint{
			{}: {cbor.NewByteString(nil): big.NewInt(5_000_000)},
		},
	)
	tx := &babbage.BabbageTransaction{
		TxIsValid: true,
		Body: babbage.BabbageTransactionBody{
			TxInputs: shelley.NewShelleyTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxOutputs: []babbage.BabbageTransactionOutput{{
				OutputAmount: mary.MaryTransactionOutputValue{
					Amount: inputAmount,
				},
			}},
			TxMint: &mint,
		},
	}
	require.Error(t, babbage.UtxoValidateValueNotConservedUtxo(
		tx, 0, state, &babbage.BabbageProtocolParameters{},
	))
}
