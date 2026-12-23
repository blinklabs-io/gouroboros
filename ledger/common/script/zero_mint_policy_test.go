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
package script_test

import (
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/stretchr/testify/require"
)

// An all-zero policy id is an ordinary minting policy: the mint field carries
// no ADA, so the policy needs its script like any other.
func TestScriptPurposesKeepsZeroMintPolicy(t *testing.T) {
	t.Parallel()
	mint := common.NewMultiAsset[common.MultiAssetTypeMint](
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeMint{
			{}: {cbor.NewByteString(nil): big.NewInt(1)},
		},
	)
	body := &conway.ConwayTransactionBody{TxMint: &mint}
	purposes := script.ScriptPurposes(body, nil)
	require.Len(t, purposes, 1)
	require.Equal(
		t,
		common.RedeemerKey{Tag: common.RedeemerTagMint, Index: 0},
		purposes[0].Key,
	)
	require.Equal(
		t,
		script.ScriptPurposeMinting{PolicyId: common.Blake2b224{}},
		purposes[0].Purpose,
	)
}
