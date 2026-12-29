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
// Package utxorpcv1 converts ledger types to the UTxO RPC utxorpc.v1 Cardano
// messages, the only UTxO RPC version that carries the Dijkstra fields.
//
// The conversions are the UtxorpcV1 methods of the ledger types and the
// helpers in ledger/common. The functions here predate them and remain for
// compatibility; each delegates to the same implementation.
package utxorpcv1

import (
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

// PlutusDataToUtxorpc converts Plutus data.
//
// Deprecated: use common.PlutusDataToUtxorpcV1.
func PlutusDataToUtxorpc(pd data.PlutusData) (*v1.PlutusData, error) {
	return common.PlutusDataToUtxorpcV1(pd)
}

// ScriptToUtxorpc converts a native or Plutus script.
//
// Deprecated: use common.ScriptToUtxorpcV1.
func ScriptToUtxorpc(script common.Script) (*v1.Script, error) {
	return common.ScriptToUtxorpcV1(script)
}

// BlockToUtxorpc converts a block and the transactions it carries. The
// timestamp is left unset, as it depends on the network's slot configuration.
//
// Deprecated: use the UtxorpcV1 methods, or common.ConvertBlockToUtxorpcV1
// for a Block that may lack one.
func BlockToUtxorpc(block common.Block) (*v1.Block, error) {
	return common.ConvertBlockToUtxorpcV1(block)
}

// TransactionToUtxorpc converts a transaction, including its witnesses,
// auxiliary data and, for Dijkstra, its sub-transactions.
//
// Deprecated: use the UtxorpcV1 methods, or
// common.ConvertTransactionToUtxorpcV1 for a Transaction that may lack one.
func TransactionToUtxorpc(tx common.Transaction) (*v1.Tx, error) {
	return common.ConvertTransactionToUtxorpcV1(tx)
}

// TransactionOutputToUtxorpc converts a transaction output.
//
// Deprecated: use the UtxorpcV1 methods, or
// common.ConvertTransactionOutputToUtxorpcV1 for an output that may lack one.
func TransactionOutputToUtxorpc(
	output common.TransactionOutput,
) (*v1.TxOutput, error) {
	return common.ConvertTransactionOutputToUtxorpcV1(output)
}

// ProtocolParametersToUtxorpc converts protocol parameters. The Dijkstra
// fields are set only for Dijkstra parameters.
//
// Deprecated: use the UtxorpcV1 methods, or
// common.ConvertProtocolParametersToUtxorpcV1 for parameters that may lack
// one.
func ProtocolParametersToUtxorpc(
	params common.ProtocolParameters,
) (*v1.PParams, error) {
	return common.ConvertProtocolParametersToUtxorpcV1(params)
}
