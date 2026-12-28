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
// utxorpc v1beta conversion interfaces.
var (
	_ CertificateUtxorpcV1Beta     = (*StakeRegistrationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*StakeDeregistrationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*StakeDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*PoolRegistrationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*PoolRetirementCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*GenesisKeyDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*MoveInstantaneousRewardsCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*RegistrationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*DeregistrationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*VoteDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*StakeVoteDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*StakeRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*VoteRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*StakeVoteRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*AuthCommitteeHotCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*ResignCommitteeColdCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*RegistrationDrepCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*DeregistrationDrepCertificate)(nil)
	_ CertificateUtxorpcV1Beta     = (*UpdateDrepCertificate)(nil)
	_ TransactionBodyUtxorpcV1Beta = (*TransactionBodyBase)(nil)
)
