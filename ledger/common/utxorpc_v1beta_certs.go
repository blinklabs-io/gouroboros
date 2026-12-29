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
	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
)

// UtxorpcV1Beta converts the credential to the utxorpc v1beta Cardano type.
func (c *Credential) UtxorpcV1Beta() (*v1beta.StakeCredential, error) {
	return utxorpcproto.TranscodeResult[v1beta.StakeCredential](
		c.UtxorpcV1Alpha(),
	)
}

// UtxorpcV1Beta converts the DRep to the utxorpc v1beta Cardano type.
func (d *Drep) UtxorpcV1Beta() (*v1beta.DRep, error) {
	return utxorpcproto.TranscodeResult[v1beta.DRep](d.UtxorpcV1Alpha())
}

// UtxorpcV1Beta converts the pool metadata to the utxorpc v1beta Cardano
// type.
func (p *PoolMetadata) UtxorpcV1Beta() (*v1beta.PoolMetadata, error) {
	return utxorpcproto.TranscodeResult[v1beta.PoolMetadata](
		p.UtxorpcV1Alpha(),
	)
}

// UtxorpcV1Beta converts the pool relay to the utxorpc v1beta Cardano type.
func (p PoolRelay) UtxorpcV1Beta() (*v1beta.Relay, error) {
	return utxorpcproto.TranscodeResult[v1beta.Relay](p.UtxorpcV1Alpha())
}

// certificateToUtxorpcV1Beta converts a certificate through its v1alpha form,
// which has the same wire format in v1beta.
func certificateToUtxorpcV1Beta(
	c CertificateUtxorpcV1Alpha,
) (*v1beta.Certificate, error) {
	return utxorpcproto.TranscodeResult[v1beta.Certificate](
		c.UtxorpcV1Alpha(),
	)
}

// UtxorpcV1Beta converts the registration to the utxorpc v1beta Cardano type.
// The pool's Leios BLS key has no v1beta field and is left out.
func (c *PoolRegistrationCertificate) UtxorpcV1Beta() (
	*v1beta.Certificate,
	error,
) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c StakeRegistrationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c StakeDeregistrationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c StakeDelegationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c PoolRetirementCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c GenesisKeyDelegationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c MoveInstantaneousRewardsCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c RegistrationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c DeregistrationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c VoteDelegationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c StakeVoteDelegationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c StakeRegistrationDelegationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c VoteRegistrationDelegationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c StakeVoteRegistrationDelegationCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c AuthCommitteeHotCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c ResignCommitteeColdCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c RegistrationDrepCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c DeregistrationDrepCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}

// UtxorpcV1Beta converts the certificate to the utxorpc v1beta Cardano type.
func (c UpdateDrepCertificate) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return certificateToUtxorpcV1Beta(c)
}
