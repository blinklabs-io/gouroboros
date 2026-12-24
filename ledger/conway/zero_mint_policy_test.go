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
package conway_test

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

// The mint field carries no ADA, so a quantity at the all-zero policy and empty
// asset name is a native asset that must be balanced by outputs, not lovelace.
func TestValueConservationZeroMintPolicyIsNotLovelace(t *testing.T) {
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
	tx := &conway.ConwayTransaction{
		TxIsValid: true,
		Body: conway.ConwayTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxOutputs: []babbage.BabbageTransactionOutput{{
				OutputAmount: mary.MaryTransactionOutputValue{
					Amount: inputAmount + 5_000_000,
				},
			}},
			TxMint: &mint,
		},
	}
	require.Error(t, conway.UtxoValidateValueNotConservedUtxo(
		tx, 0, state, &conway.ConwayProtocolParameters{},
	))
}

// With equal input and output coin, an output carrying the minted zero-policy,
// empty-name asset balances. It fails if the mint is also added as lovelace or
// skipped from the multi-asset check.
func TestValueConservationZeroMintPolicyBalancedAsset(t *testing.T) {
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
	outAssets := common.NewMultiAsset[common.MultiAssetTypeOutput](
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeOutput{
			{}: {cbor.NewByteString(nil): big.NewInt(5_000_000)},
		},
	)
	tx := &conway.ConwayTransaction{
		TxIsValid: true,
		Body: conway.ConwayTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxOutputs: []babbage.BabbageTransactionOutput{{
				OutputAmount: mary.MaryTransactionOutputValue{
					Amount: inputAmount,
					Assets: &outAssets,
				},
			}},
			TxMint: &mint,
		},
	}
	require.NoError(t, conway.UtxoValidateValueNotConservedUtxo(
		tx, 0, state, &conway.ConwayProtocolParameters{},
	))
}
