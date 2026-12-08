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

package common

import (
	"bytes"
	"math"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

// Metadatum integers span -2^64..2^64-1 on the wire while UTxO-RPC carries
// int64. A value outside int64 is valid chain data, so it must not fail the
// conversion of the transaction (and with it the whole block); as a value or
// as a map key it saturates at the int64 bound on its side the way
// cardano-node reports it.
func TestMetadatumToUtxorpcClampsWideIntegers(t *testing.T) {
	t.Parallel()
	pow := func(n uint) *big.Int {
		return new(big.Int).Lsh(big.NewInt(1), n)
	}
	minusOne := func(v *big.Int) *big.Int {
		return new(big.Int).Sub(v, big.NewInt(1))
	}
	neg := func(v *big.Int) *big.Int { return new(big.Int).Neg(v) }
	cases := []struct {
		name  string
		value *big.Int
		want  int64
	}{
		{"max int64", big.NewInt(math.MaxInt64), math.MaxInt64},
		{"min int64", big.NewInt(math.MinInt64), math.MinInt64},
		{"2^63", pow(63), math.MaxInt64},
		{"2^64-1", minusOne(pow(64)), math.MaxInt64},
		{"-2^63-1", minusOne(neg(pow(63))), math.MinInt64},
		{"-(2^64-1)", neg(minusOne(pow(64))), math.MinInt64},
		{"-2^64", neg(pow(64)), math.MinInt64},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := MetaMap{Pairs: []MetaPair{{
				Key:   MetaInt{Value: tc.value},
				Value: MetaInt{Value: tc.value},
			}}}
			got, err := metadatumToUtxorpc(m)
			require.NoError(t, err)
			pair := got.GetMap().Pairs[0]
			require.Equal(t, tc.want, pair.Key.GetInt(), "key")
			require.Equal(t, tc.want, pair.Value.GetInt(), "value")
		})
	}
}

// A threshold above uint32 cannot be met by any script list a transaction
// can carry, so it is carried as the largest representable threshold.
func TestNativeScriptToUtxorpcWideThreshold(t *testing.T) {
	t.Parallel()
	got, err := nativeScriptToUtxorpc(&NativeScriptNofK{N: 1 << 40})
	require.NoError(t, err)
	require.Equal(t, uint32(math.MaxUint32), got.GetScriptNOfK().K)
}

// cardano-ledger orders credentials script hash before key hash.
func TestUpdateCommitteeToUtxorpcLedgerOrder(t *testing.T) {
	t.Parallel()
	key := Credential{CredType: CredentialTypeAddrKeyHash}
	key.Credential[0] = 0x01
	script := Credential{CredType: CredentialTypeScriptHash}
	script.Credential[0] = 0x02
	got, err := govActionToUtxorpc(&UpdateCommitteeGovAction{
		CredEpochs: map[*Credential]uint64{&key: 1, &script: 1 << 40},
		Quorum:     cbor.Rat{Rat: big.NewRat(1, 2)},
	})
	require.NoError(t, err)
	added := got.GetUpdateCommitteeAction().NewCommitteeCredentials
	require.Len(t, added, 2)
	require.Equal(
		t,
		script.Credential[:],
		added[0].CommitteeColdCredential.GetScriptHash(),
	)
	require.Equal(t, uint32(math.MaxUint32), added[0].ExpiresEpoch)
	require.Equal(
		t,
		key.Credential[:],
		added[1].CommitteeColdCredential.GetAddrKeyHash(),
	)
}

// MIR targets follow the ledger's credential order: script credentials before
// key credentials, with each credential kind ordered by hash.
func TestMoveInstantaneousRewardsToUtxorpcLedgerOrder(t *testing.T) {
	t.Parallel()
	rewards := make(map[*Credential]*big.Int)
	for i := byte(8); i > 0; i-- {
		key := &Credential{CredType: CredentialTypeAddrKeyHash}
		key.Credential[0] = i
		rewards[key] = big.NewInt(int64(i))
		script := &Credential{CredType: CredentialTypeScriptHash}
		script.Credential[0] = i
		rewards[script] = big.NewInt(int64(i))
	}

	got, err := (MoveInstantaneousRewardsCertificate{
		Reward: MoveInstantaneousRewardsCertificateReward{
			Rewards: rewards,
		},
	}).Utxorpc()
	require.NoError(t, err)
	targets := got.GetMirCert().GetTo()
	require.Len(t, targets, 16)
	for i := range 8 {
		wantHash := make([]byte, len(CredentialHash{}))
		wantHash[0] = byte(i + 1)
		require.Equal(
			t,
			wantHash,
			targets[i].GetStakeCredential().GetScriptHash(),
		)
		require.Equal(
			t,
			wantHash,
			targets[i+8].GetStakeCredential().GetAddrKeyHash(),
		)
	}
}

// Treasury withdrawals follow the ledger's reward-account order, which puts
// script credentials before key credentials.
func TestTreasuryWithdrawalToUtxorpcLedgerOrder(t *testing.T) {
	t.Parallel()
	key, err := NewAddressFromBytes(
		append([]byte{0xe1}, bytes.Repeat([]byte{0x01}, 28)...),
	)
	require.NoError(t, err)
	script, err := NewAddressFromBytes(
		append([]byte{0xf1}, bytes.Repeat([]byte{0x02}, 28)...),
	)
	require.NoError(t, err)
	got, err := govActionToUtxorpc(&TreasuryWithdrawalGovAction{
		Withdrawals: map[*Address]uint64{&key: 1, &script: 2},
	})
	require.NoError(t, err)
	withdrawals := got.GetTreasuryWithdrawalsAction().Withdrawals
	require.Len(t, withdrawals, 2)
	require.Equal(t, int64(2), withdrawals[0].Coin.GetInt())
	require.Equal(t, int64(1), withdrawals[1].Coin.GetInt())
}
