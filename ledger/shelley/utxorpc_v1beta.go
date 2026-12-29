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
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
)

// UtxorpcV1Beta converts the protocol parameters to the utxorpc v1beta Cardano type.
func (p *ShelleyProtocolParameters) UtxorpcV1Beta() (*v1beta.PParams, error) {
	return common.ProtocolParametersToUtxorpcV1Beta(p)
}

// UtxorpcV1Beta converts the block to the utxorpc v1beta Cardano type.
func (b *ShelleyBlock) UtxorpcV1Beta() (*v1beta.Block, error) {
	return common.BlockToUtxorpcV1Beta(b)
}

// UtxorpcV1Beta converts the transaction body to the utxorpc v1beta Cardano type.
func (b *ShelleyTransactionBody) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Beta(b)
}

// UtxorpcV1Beta converts the input to the utxorpc v1beta Cardano type.
func (i ShelleyTransactionInput) UtxorpcV1Beta() (*v1beta.TxInput, error) {
	return utxorpcproto.TranscodeResult[v1beta.TxInput](i.UtxorpcV1Alpha())
}

// UtxorpcV1Beta converts the output to the utxorpc v1beta Cardano type.
func (o ShelleyTransactionOutput) UtxorpcV1Beta() (*v1beta.TxOutput, error) {
	return common.TransactionOutputToUtxorpcV1Beta(&o)
}

// UtxorpcV1Beta converts the transaction to the utxorpc v1beta Cardano type.
func (t ShelleyTransaction) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return common.TransactionToUtxorpcV1Beta(&t)
}
