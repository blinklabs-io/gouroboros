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

package conway

import (
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
)

// UtxorpcV1Beta converts the block to the utxorpc v1beta Cardano type.
func (b *ConwayBlock) UtxorpcV1Beta() (*v1beta.Block, error) {
	return common.BlockToUtxorpcV1Beta(b)
}

// UtxorpcV1Beta converts the transaction body to the utxorpc v1beta Cardano
// type.
func (b *ConwayTransactionBody) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Beta(b)
}

// UtxorpcV1Beta converts the transaction to the utxorpc v1beta Cardano type.
func (t ConwayTransaction) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return common.TransactionToUtxorpcV1Beta(&t)
}

// UtxorpcV1Beta converts the protocol parameters to the utxorpc v1beta Cardano
// type.
func (p *ConwayProtocolParameters) UtxorpcV1Beta() (*v1beta.PParams, error) {
	return common.ProtocolParametersToUtxorpcV1Beta(p)
}

// UtxorpcV1Beta converts the update to the utxorpc v1beta Cardano type.
func (u ConwayProtocolParameterUpdate) UtxorpcV1Beta() (
	*v1beta.PParams,
	error,
) {
	return utxorpcproto.TranscodeResult[v1beta.PParams](u.UtxorpcV1Alpha())
}
