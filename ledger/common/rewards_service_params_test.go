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
	"errors"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

// epochParamsState supplies the reward parameters of one epoch.
type epochParamsState struct {
	common.LedgerState
	epoch  uint64
	params common.RewardParameters
	err    error
}

func (s *epochParamsState) GetRewardParameters(
	epoch uint64,
) (common.RewardParameters, error) {
	if s.err != nil {
		return common.RewardParameters{}, s.err
	}
	if epoch != s.epoch {
		return common.RewardParameters{}, errors.New("unexpected epoch")
	}
	return s.params, nil
}

func rewardServiceParams(major uint) common.RewardParameters {
	return common.RewardParameters{
		DesiredPools: 10,
		ProtocolVersion: common.ProtocolParametersProtocolVersion{
			Major: major,
		},
	}
}

func rewardServiceState(
	t *testing.T,
	snapshot common.RewardSnapshot,
	params common.RewardParameters,
) (*epochParamsState, *mockledger.MockLedgerState) {
	t.Helper()
	mock := mockledger.NewLedgerStateBuilder().
		WithAdaPots(common.AdaPots{
			Reserves: 1_000_000,
			Treasury: 500,
			Rewards:  100_000,
		}).
		WithRewardSnapshot(snapshot).
		Build()
	return &epochParamsState{
		LedgerState: mock,
		epoch:       7,
		params:      params,
	}, mock
}

func TestRewardServiceUsesEpochProtocolVersionForSharedRecipients(
	t *testing.T,
) {
	t.Parallel()

	poolID := common.PoolKeyHash{1}
	shared := common.AddrKeyHash{poolID[0]}
	scriptRecipient := common.RewardCredential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: common.CredentialHash(shared),
	}
	newSnapshot := func(t *testing.T) common.RewardSnapshot {
		snapshot := dijkstraRewardSnapshot(
			map[common.PoolKeyHash]dijkstraRewardPool{
				poolID: {
					stake:  400,
					pledge: 100,
					margin: common.NewGenesisRat(0, 1),
				},
			},
		)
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
		return snapshot
	}

	t.Run("version 2 pays the least reward", func(t *testing.T) {
		t.Parallel()
		state, _ := rewardServiceState(t, newSnapshot(t), rewardServiceParams(2))
		result, err := common.NewRewardService(state).CalculateEpochRewards(7)
		require.NoError(t, err)
		rewards := result.PoolRewards[poolID]
		require.Positive(t, rewards.OperatorRewards)
		require.NotContains(t, rewards.DelegatorRewards, scriptRecipient)
	})

	t.Run("version 3 pays both rewards", func(t *testing.T) {
		t.Parallel()
		state, _ := rewardServiceState(t, newSnapshot(t), rewardServiceParams(3))
		result, err := common.NewRewardService(state).CalculateEpochRewards(7)
		require.NoError(t, err)
		rewards := result.PoolRewards[poolID]
		require.Positive(t, rewards.OperatorRewards)
		require.Positive(t, rewards.DelegatorRewards[scriptRecipient])
	})
}

func TestRewardServiceUsesEpochProtocolVersionForUnregisteredRewards(
	t *testing.T,
) {
	t.Parallel()

	poolID := common.PoolKeyHash{1}
	newSnapshot := func() common.RewardSnapshot {
		snapshot := dijkstraRewardSnapshot(
			map[common.PoolKeyHash]dijkstraRewardPool{
				poolID: {
					stake:  400,
					pledge: 100,
					margin: common.NewGenesisRat(0, 1),
				},
			},
		)
		// The member is not registered when the rewards are paid.
		delete(snapshot.StakeRegistrations, common.AddrKeyHash{poolID[0]})
		return snapshot
	}

	t.Run("version 6 returns them to the reserves", func(t *testing.T) {
		t.Parallel()
		state, mock := rewardServiceState(t, newSnapshot(), rewardServiceParams(6))
		result, err := common.NewRewardService(state).CalculateEpochRewards(7)
		require.NoError(t, err)
		require.Zero(t, result.Unregistered)
		require.Positive(t, result.Undistributed)
		require.Equal(t, uint64(500), mock.GetAdaPots().Treasury)
	})

	t.Run("version 7 pays them to the treasury", func(t *testing.T) {
		t.Parallel()
		state, mock := rewardServiceState(t, newSnapshot(), rewardServiceParams(7))
		result, err := common.NewRewardService(state).CalculateEpochRewards(7)
		require.NoError(t, err)
		require.Positive(t, result.Unregistered)
		require.Equal(
			t,
			500+result.Unregistered,
			mock.GetAdaPots().Treasury,
		)
	})
}

func TestRewardServiceRequiresEpochRewardParameters(t *testing.T) {
	t.Parallel()

	snapshot := dijkstraRewardSnapshot(
		map[common.PoolKeyHash]dijkstraRewardPool{
			{1}: {stake: 400, pledge: 100, margin: common.NewGenesisRat(0, 1)},
		},
	)
	pots := common.AdaPots{Reserves: 1_000_000, Treasury: 500, Rewards: 100_000}

	t.Run("state without parameters", func(t *testing.T) {
		t.Parallel()
		mock := mockledger.NewLedgerStateBuilder().
			WithAdaPots(pots).
			WithRewardSnapshot(snapshot).
			Build()
		_, err := common.NewRewardService(mock).CalculateEpochRewards(7)
		require.Error(t, err)
		require.Equal(t, pots, mock.GetAdaPots())
	})

	t.Run("parameter lookup failure", func(t *testing.T) {
		t.Parallel()
		state, mock := rewardServiceState(t, snapshot, rewardServiceParams(7))
		state.err = errors.New("no parameters")
		_, err := common.NewRewardService(state).CalculateEpochRewards(7)
		require.ErrorIs(t, err, state.err)
		require.Equal(t, pots, mock.GetAdaPots())
	})
}
