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
// utxorpc v1alpha conversion interfaces.
var (
	_ CertificateUtxorpcV1Alpha     = (*StakeRegistrationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*StakeDeregistrationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*StakeDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*PoolRegistrationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*PoolRetirementCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*GenesisKeyDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*MoveInstantaneousRewardsCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*RegistrationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*DeregistrationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*VoteDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*StakeVoteDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*StakeRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*VoteRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*StakeVoteRegistrationDelegationCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*AuthCommitteeHotCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*ResignCommitteeColdCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*RegistrationDrepCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*DeregistrationDrepCertificate)(nil)
	_ CertificateUtxorpcV1Alpha     = (*UpdateDrepCertificate)(nil)
	_ TransactionBodyUtxorpcV1Alpha = (*TransactionBodyBase)(nil)
)
