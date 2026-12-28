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

package shelley

import (
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

// UtxorpcV1 converts the protocol parameters to the utxorpc v1 Cardano type.
func (p *ShelleyProtocolParameters) UtxorpcV1() (*v1.PParams, error) {
	return common.ProtocolParametersToUtxorpcV1(p)
}

// UtxorpcV1 converts the block to the utxorpc v1 Cardano type.
func (b *ShelleyBlock) UtxorpcV1() (*v1.Block, error) {
	return common.BlockToUtxorpcV1(b)
}

// UtxorpcV1 converts the transaction body to the utxorpc v1 Cardano type.
func (b *ShelleyTransactionBody) UtxorpcV1() (*v1.Tx, error) {
	return common.TransactionBodyToUtxorpcV1(b)
}

// UtxorpcV1 converts the input to the utxorpc v1 Cardano type.
func (i ShelleyTransactionInput) UtxorpcV1() (*v1.TxInput, error) {
	return utxorpcproto.TranscodeResult[v1.TxInput](i.UtxorpcV1Alpha())
}

// UtxorpcV1 converts the output to the utxorpc v1 Cardano type.
func (o ShelleyTransactionOutput) UtxorpcV1() (*v1.TxOutput, error) {
	return common.TransactionOutputToUtxorpcV1(&o)
}

// UtxorpcV1 converts the transaction to the utxorpc v1 Cardano type.
func (t ShelleyTransaction) UtxorpcV1() (*v1.Tx, error) {
	return common.TransactionToUtxorpcV1(&t)
}
