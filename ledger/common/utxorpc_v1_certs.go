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
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

// UtxorpcV1 converts the credential to the utxorpc v1 Cardano type.
func (c *Credential) UtxorpcV1() (*v1.StakeCredential, error) {
	old, err := c.UtxorpcV1Alpha()
	if err != nil {
		return nil, fmt.Errorf("stake credential: %w", err)
	}
	return utxorpcproto.Transcode[v1.StakeCredential](old)
}

// UtxorpcV1 converts the DRep to the utxorpc v1 Cardano type.
func (d *Drep) UtxorpcV1() (*v1.DRep, error) {
	old, err := d.UtxorpcV1Alpha()
	if err != nil {
		return nil, err
	}
	return utxorpcproto.Transcode[v1.DRep](old)
}

// UtxorpcV1 converts the pool metadata to the utxorpc v1 Cardano type.
func (p *PoolMetadata) UtxorpcV1() (*v1.PoolMetadata, error) {
	old, err := p.UtxorpcV1Alpha()
	if err != nil {
		return nil, err
	}
	return utxorpcproto.Transcode[v1.PoolMetadata](old)
}

// UtxorpcV1 converts the pool relay to the utxorpc v1 Cardano type.
func (p PoolRelay) UtxorpcV1() (*v1.Relay, error) {
	old, err := p.UtxorpcV1Alpha()
	if err != nil {
		return nil, err
	}
	return utxorpcproto.Transcode[v1.Relay](old)
}

// certificateToUtxorpcV1 converts a certificate through its v1alpha form,
// which has the same wire format in v1.
func certificateToUtxorpcV1(
	c CertificateUtxorpcV1Alpha,
) (*v1.Certificate, error) {
	old, err := c.UtxorpcV1Alpha()
	if err != nil {
		return nil, err
	}
	return utxorpcproto.Transcode[v1.Certificate](old)
}

// UtxorpcV1 converts the registration to the utxorpc v1 Cardano type, adding
// the pool's Leios BLS key, which v1alpha has no field for.
func (c *PoolRegistrationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	ret, err := certificateToUtxorpcV1(c)
	if err != nil {
		return nil, err
	}
	if c.LeiosKey == nil {
		return ret, nil
	}
	registration := ret.GetPoolRegistration()
	if registration == nil {
		return nil, errors.New("certificate is not a pool registration")
	}
	registration.BlsKey = &v1.PoolBlsKey{
		BlsPubkey:          bytes.Clone(c.LeiosKey.PublicKey),
		BlsPossessionProof: bytes.Clone(c.LeiosKey.PossessionProof),
	}
	return ret, nil
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c StakeRegistrationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c StakeDeregistrationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c StakeDelegationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c PoolRetirementCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c GenesisKeyDelegationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c MoveInstantaneousRewardsCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c RegistrationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c DeregistrationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c VoteDelegationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c StakeVoteDelegationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c StakeRegistrationDelegationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c VoteRegistrationDelegationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c StakeVoteRegistrationDelegationCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c AuthCommitteeHotCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c ResignCommitteeColdCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c RegistrationDrepCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c DeregistrationDrepCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}

// UtxorpcV1 converts the certificate to the utxorpc v1 Cardano type.
func (c UpdateDrepCertificate) UtxorpcV1() (*v1.Certificate, error) {
	return certificateToUtxorpcV1(c)
}
