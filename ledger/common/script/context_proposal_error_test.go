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

package script_test

import (
	"testing"

	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

// A parameter-change proposal whose cost models cannot be converted must fail
// the context build, not reach a script with the entry left out.
func TestTxInfoV3RejectsUnconvertibleProposal(t *testing.T) {
	keyReward, err := lcommon.NewAddressFromParts(
		lcommon.AddressTypeNoneKey,
		lcommon.AddressNetworkTestnet,
		nil,
		v3Bytes(0xbb, 28),
	)
	require.NoError(t, err)
	build := func(costModels map[uint][]int64) *mockledger.MockTransaction {
		proposal := &conway.ConwayProposalProcedure{
			PPDeposit:       100,
			PPRewardAccount: keyReward,
			PPGovAction: conway.ConwayGovAction{
				Type: uint(lcommon.GovActionTypeParameterChange),
				Action: &conway.ConwayParameterChangeGovAction{
					Type: uint(lcommon.GovActionTypeParameterChange),
					ParamUpdate: conway.ConwayProtocolParameterUpdate{
						CostModels: costModels,
					},
				},
			},
		}
		return mockledger.NewTransactionBuilder().
			WithType(6).
			WithProposalProcedures(proposal)
	}

	_, err = script.NewTxInfoV3FromTransaction(
		referenceSlotState{},
		build(map[uint][]int64{256: {1}}),
		nil,
		lcommon.ProtocolVersionConway,
	)
	require.ErrorContains(t, err, "proposal procedure 0")
	require.ErrorContains(t, err, "language ID 256")

	_, err = script.NewTxInfoV3FromTransaction(
		referenceSlotState{},
		build(map[uint][]int64{2: {1}}),
		nil,
		lcommon.ProtocolVersionConway,
	)
	require.NoError(t, err)
}
