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

package common_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

func TestCalculateRewardsScriptMemberRecipientKeepsCredentialKind(
	t *testing.T,
) {
	t.Parallel()

	poolID := common.PoolKeyHash{1}
	snapshot := dijkstraRewardSnapshot(
		map[common.PoolKeyHash]dijkstraRewardPool{
			poolID: {
				stake:  400,
				pledge: 100,
				margin: common.NewGenesisRat(0, 1),
			},
		},
	)
	member := common.AddrKeyHash{poolID[0]}
	owner := common.AddrKeyHash{poolID[0] + 0x10}
	snapshot.ScriptStakeCredentials = map[common.AddrKeyHash]bool{
		member: true,
	}
	result, err := common.CalculateRewards(
		common.AdaPots{Rewards: 100_000},
		snapshot,
		common.RewardParameters{
			DesiredPools:  10,
			PoolInfluence: nil,
		},
	)
	require.NoError(t, err)

	rewards := result.PoolRewards[poolID]
	scriptMember := common.RewardCredential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: common.CredentialHash(member),
	}
	keyMember := common.RewardCredential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: common.CredentialHash(member),
	}
	require.Positive(t, rewards.DelegatorRewards[scriptMember])
	require.NotContains(t, rewards.DelegatorRewards, keyMember)
	// The pool owner is a key credential and its reward account keeps
	// the kind the pool registration gave it.
	require.Equal(t, uint(common.CredentialTypeAddrKeyHash),
		rewards.OperatorRewardAccount.CredType)
	require.Equal(t, common.CredentialHash(owner),
		rewards.OperatorRewardAccount.Credential)
}

func TestCalculateRewardsScriptRecipientMergeByProtocolVersion(t *testing.T) {
	t.Parallel()

	poolID := common.PoolKeyHash{1}
	shared := common.AddrKeyHash{poolID[0]}
	scriptRecipient := common.RewardCredential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: common.CredentialHash(shared),
	}

	calculate := func(
		t *testing.T,
		major uint,
	) common.PoolRewards {
		t.Helper()
		snapshot := dijkstraRewardSnapshot(
			map[common.PoolKeyHash]dijkstraRewardPool{
				poolID: {
					stake:  400,
					pledge: 100,
					margin: common.NewGenesisRat(0, 1),
				},
			},
		)
		// The pool's reward account and its member are both the script
		// with the same hash.
		snapshot.ScriptStakeCredentials = map[common.AddrKeyHash]bool{
			shared: true,
		}
		require.NoError(
			t,
			snapshot.PoolParams[poolID].SetRewardAccountCredential(
				common.Credential{
					CredType:   common.CredentialTypeScriptHash,
					Credential: common.CredentialHash(shared),
				},
				0,
			),
		)
		result, err := common.CalculateRewards(
			common.AdaPots{Rewards: 100_000},
			snapshot,
			common.RewardParameters{
				DesiredPools: 10,
				ProtocolVersion: common.ProtocolParametersProtocolVersion{
					Major: major,
				},
			},
		)
		require.NoError(t, err)
		return result.PoolRewards[poolID]
	}

	t.Run("before version 3 only the least reward is paid", func(t *testing.T) {
		t.Parallel()
		rewards := calculate(t, 2)
		require.Equal(t, scriptRecipient, rewards.OperatorRewardAccount)
		require.Positive(t, rewards.OperatorRewards)
		require.NotContains(t, rewards.DelegatorRewards, scriptRecipient)
	})

	t.Run("from version 3 both rewards are paid", func(t *testing.T) {
		t.Parallel()
		rewards := calculate(t, 3)
		require.Equal(t, scriptRecipient, rewards.OperatorRewardAccount)
		require.Positive(t, rewards.OperatorRewards)
		require.Positive(t, rewards.DelegatorRewards[scriptRecipient])
	})
}
