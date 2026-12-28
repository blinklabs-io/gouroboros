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

// Compile-time checks that the ledger types implement the optional
// utxorpc v1 conversion interfaces.
var (
	_ CertificateUtxorpcV1     = (*StakeRegistrationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*StakeDeregistrationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*StakeDelegationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*PoolRegistrationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*PoolRetirementCertificate)(nil)
	_ CertificateUtxorpcV1     = (*GenesisKeyDelegationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*MoveInstantaneousRewardsCertificate)(nil)
	_ CertificateUtxorpcV1     = (*RegistrationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*DeregistrationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*VoteDelegationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*StakeVoteDelegationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*StakeRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*VoteRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*StakeVoteRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1     = (*AuthCommitteeHotCertificate)(nil)
	_ CertificateUtxorpcV1     = (*ResignCommitteeColdCertificate)(nil)
	_ CertificateUtxorpcV1     = (*RegistrationDrepCertificate)(nil)
	_ CertificateUtxorpcV1     = (*DeregistrationDrepCertificate)(nil)
	_ CertificateUtxorpcV1     = (*UpdateDrepCertificate)(nil)
	_ TransactionBodyUtxorpcV1 = (*TransactionBodyBase)(nil)
)
