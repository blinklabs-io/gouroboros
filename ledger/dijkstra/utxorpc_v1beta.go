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
	"github.com/blinklabs-io/gouroboros/ledger/common"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
)

// The v1beta schema has no Leios, Peras or Dijkstra guard fields, so the
// Dijkstra types convert like the Conway types: the block's Leios and Peras
// fields, the transaction's guards, direct deposits and account balance
// intervals, its sub-transactions and the Dijkstra protocol parameters are not
// part of the result.

// UtxorpcV1Beta converts the output to the utxorpc v1beta Cardano type.
func (o DijkstraTransactionOutput) UtxorpcV1Beta() (*v1beta.TxOutput, error) {
	return common.TransactionOutputToUtxorpcV1Beta(&o)
}

// UtxorpcV1Beta converts the block to the utxorpc v1beta Cardano type.
func (b *DijkstraBlock) UtxorpcV1Beta() (*v1beta.Block, error) {
	return common.BlockToUtxorpcV1Beta(b)
}

// UtxorpcV1Beta converts the transaction to the utxorpc v1beta Cardano type.
func (t DijkstraTransaction) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return common.TransactionToUtxorpcV1Beta(&t)
}

// UtxorpcV1Beta converts the transaction body to the utxorpc v1beta Cardano
// type.
func (b *DijkstraTransactionBody) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Beta(b)
}

// UtxorpcV1Beta converts the sub-transaction body to the utxorpc v1beta
// Cardano type.
func (b *DijkstraSubTransactionBody) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Beta(b)
}

// UtxorpcV1Beta converts the protocol parameters to the utxorpc v1beta Cardano
// type.
func (p *DijkstraProtocolParameters) UtxorpcV1Beta() (*v1beta.PParams, error) {
	return common.ProtocolParametersToUtxorpcV1Beta(p)
}
