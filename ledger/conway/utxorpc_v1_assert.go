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

import "github.com/blinklabs-io/gouroboros/ledger/common"

// Compile-time checks that the ledger types implement the optional
// utxorpc v1 conversion interfaces.
var (
	_ common.BlockUtxorpcV1                    = (*ConwayBlock)(nil)
	_ common.TransactionBodyUtxorpcV1          = (*ConwayTransactionBody)(nil)
	_ common.TransactionUtxorpcV1              = (*ConwayTransaction)(nil)
	_ common.ProtocolParametersUtxorpcV1       = (*ConwayProtocolParameters)(nil)
	_ common.ProtocolParametersUtxorpcV1       = (*ConwayProtocolParameterUpdate)(nil)
	_ common.ParameterChangeGovActionUtxorpcV1 = (*ConwayParameterChangeGovAction)(nil)
)
