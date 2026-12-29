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

import "math/big"

// utxorpcTestCertificates returns one certificate of every type.
func utxorpcTestCertificates() map[string]Certificate {
	drep := Drep{Type: DrepTypeAbstain}
	cred := Credential{
		CredType:   CredentialTypeAddrKeyHash,
		Credential: Blake2b224{0x11},
	}
	poolReg := testPoolRegistrationCertificate(
		testGenesisRat(big.NewInt(1), big.NewInt(2)),
	)
	return map[string]Certificate{
		"StakeRegistration":   &StakeRegistrationCertificate{StakeCredential: cred},
		"StakeDeregistration": &StakeDeregistrationCertificate{StakeCredential: cred},
		"StakeDelegation": &StakeDelegationCertificate{
			StakeCredential: &cred,
			PoolKeyHash:     PoolKeyHash{0x22},
		},
		"PoolRegistration":         &poolReg,
		"PoolRetirement":           &PoolRetirementCertificate{Epoch: 7},
		"GenesisKeyDelegation":     &GenesisKeyDelegationCertificate{},
		"MoveInstantaneousRewards": &MoveInstantaneousRewardsCertificate{},
		"Registration": &RegistrationCertificate{
			StakeCredential: cred, Amount: 2_000_000,
		},
		"Deregistration": &DeregistrationCertificate{
			StakeCredential: cred, Amount: 2_000_000,
		},
		"VoteDelegation": &VoteDelegationCertificate{
			StakeCredential: cred, Drep: drep,
		},
		"StakeVoteDelegation": &StakeVoteDelegationCertificate{
			StakeCredential: cred, PoolKeyHash: PoolKeyHash{0x22}, Drep: drep,
		},
		"StakeRegistrationDelegation": &StakeRegistrationDelegationCertificate{
			StakeCredential: cred, PoolKeyHash: PoolKeyHash{0x22}, Amount: 1,
		},
		"VoteRegistrationDelegation": &VoteRegistrationDelegationCertificate{
			StakeCredential: cred, Drep: drep, Amount: 1,
		},
		"StakeVoteRegistrationDelegation": &StakeVoteRegistrationDelegationCertificate{
			StakeCredential: cred, PoolKeyHash: PoolKeyHash{0x22},
			Drep: drep, Amount: 1,
		},
		"AuthCommitteeHot": &AuthCommitteeHotCertificate{
			ColdCredential: cred, HotCredential: cred,
		},
		"ResignCommitteeCold": &ResignCommitteeColdCertificate{
			ColdCredential: cred,
		},
		"RegistrationDrep": &RegistrationDrepCertificate{
			DrepCredential: cred, Amount: 1,
		},
		"DeregistrationDrep": &DeregistrationDrepCertificate{
			DrepCredential: cred, Amount: 1,
		},
		"UpdateDrep": &UpdateDrepCertificate{DrepCredential: cred},
	}
}
