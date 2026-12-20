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

package consensus

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/blinklabs-io/gouroboros/kes"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/blinklabs-io/gouroboros/vrf"
)

// PQKESSigner signs header bodies with a post-quantum Sum6KES key and returns
// the signature as a pqcrypto object. It implements KESSigner.
type PQKESSigner struct {
	sk *kes.SumSecretKey
}

// NewPQKESSigner wraps a post-quantum Sum6KES secret key.
func NewPQKESSigner(sk *kes.SumSecretKey) *PQKESSigner {
	return &PQKESSigner{sk: sk}
}

// Sign signs message at the key's current period.
func (s *PQKESSigner) Sign(message []byte) ([]byte, error) {
	return pqcrypto.KESSignObject(s.sk, s.sk.Period, message)
}

// PublicKey returns the raw 32-byte root verification key an operational
// certificate carries.
func (s *PQKESSigner) PublicKey() []byte { return s.sk.PublicKey() }

// Period returns the key's current evolution.
func (s *PQKESSigner) Period() uint64 { return s.sk.Period }

// PQVRFSigner proves with the LaV VRF under the network's public setup. It
// implements VRFSigner: Prove returns the proof as a pqcrypto object and the
// 128-byte output.
type PQVRFSigner struct {
	params *pqcrypto.VRFParams
	seed   [pqcrypto.VRFSeedSize]byte
	pk     []byte
}

// NewPQVRFSigner derives the key object for seed under cfg's public setup.
func NewPQVRFSigner(
	cfg *pqcrypto.Config,
	seed [pqcrypto.VRFSeedSize]byte,
) (*PQVRFSigner, error) {
	if !cfg.Active() {
		return nil, errors.New("post-quantum cryptography is not enabled")
	}
	params := cfg.VRFParams()
	pk, err := params.PublicKeyObject(seed)
	if err != nil {
		return nil, err
	}
	return &PQVRFSigner{params: params, seed: seed, pk: pk}, nil
}

// Prove evaluates the VRF on input.
func (s *PQVRFSigner) Prove(input []byte) ([]byte, []byte, error) {
	output, proof, err := s.params.Prove(s.seed, input)
	if err != nil {
		return nil, nil, err
	}
	return proof, output, nil
}

// PublicKey returns the verification key object.
func (s *PQVRFSigner) PublicKey() []byte { return s.pk }

// IsSlotLeaderPQ proves the slot with the LaV VRF and applies the CPraos
// leader rule to the 128-byte output. The returned Proof is the proof object.
func IsSlotLeaderPQ(
	slot uint64,
	epochNonce []byte,
	poolStake, totalStake uint64,
	activeSlotCoeff *big.Rat,
	signer *PQVRFSigner,
) (*LeaderElectionResult, error) {
	if signer == nil {
		return nil, errors.New("vrfSigner is nil")
	}
	if slot > math.MaxInt64 {
		return nil, fmt.Errorf(
			"slot %d exceeds maximum int64 value for VRF input", slot,
		)
	}
	nonce, err := epochNonceFromBytes(epochNonce)
	if err != nil {
		return nil, fmt.Errorf("failed to create VRF input: %w", err)
	}
	input, err := vrf.MkInputVrfFromNonce(slot, nonce)
	if err != nil {
		return nil, fmt.Errorf("failed to create VRF input: %w", err)
	}
	evaluator, err := NewLeaderEligibility(
		poolStake, totalStake, activeSlotCoeff, ConsensusModeCPraos,
	)
	if err != nil {
		return nil, err
	}
	proof, output, err := signer.Prove(input)
	if err != nil {
		return nil, err
	}
	eligible, err := evaluator.CheckLaVOutput(output)
	if err != nil {
		return nil, err
	}
	return &LeaderElectionResult{
		Eligible: eligible, Proof: proof, Output: output,
	}, nil
}

// PQBlockBuilder builds CPraos header bodies for a network with
// post-quantum cryptography enabled. The issuer key, the operational
// certificate's cold signature, the VRF key and certificate, and the KES
// signature are pqcrypto objects.
type PQBlockBuilder struct {
	vrfSigner       *PQVRFSigner
	kesSigner       *PQKESSigner
	opCert          *OperationalCert
	issuerVkey      []byte
	activeSlotCoeff *big.Rat
}

// NewPQBlockBuilder creates a builder. issuerVkey is the cold verification
// key object.
func NewPQBlockBuilder(
	vrfSigner *PQVRFSigner,
	kesSigner *PQKESSigner,
	opCert *OperationalCert,
	issuerVkey []byte,
	activeSlotCoeff *big.Rat,
) *PQBlockBuilder {
	return &PQBlockBuilder{
		vrfSigner:       vrfSigner,
		kesSigner:       kesSigner,
		opCert:          opCert,
		issuerVkey:      append([]byte(nil), issuerVkey...),
		activeSlotCoeff: activeSlotCoeff,
	}
}

// BuildHeader performs leader election and, when eligible, returns the
// signed header. It returns ErrNotSlotLeader otherwise.
func (b *PQBlockBuilder) BuildHeader(
	input BuildHeaderInput,
) (*Header, *LeaderElectionResult, error) {
	if b.vrfSigner == nil || b.kesSigner == nil || b.opCert == nil {
		return nil, nil, errors.New("signers and opCert are required")
	}
	if len(input.PrevHash) != 32 || len(input.EpochNonce) != 32 ||
		len(input.BlockBodyHash) != 32 {
		return nil, nil, errors.New(
			"prevHash, epochNonce and blockBodyHash must be 32 bytes",
		)
	}
	if !pqcrypto.IsSignaturePublicKeyObject(b.issuerVkey) ||
		!pqcrypto.IsSignatureObject(b.opCert.Signature) {
		return nil, nil, errors.New(
			"issuerVkey and opCert.Signature must be post-quantum objects",
		)
	}
	if !bytes.Equal(b.kesSigner.PublicKey(), b.opCert.HotVkey) {
		return nil, nil, errors.New(
			"kesSigner public key does not match opCert.HotVkey",
		)
	}
	leader, err := IsSlotLeaderPQ(
		input.Slot,
		input.EpochNonce,
		input.PoolStake,
		input.TotalStake,
		b.activeSlotCoeff,
		b.vrfSigner,
	)
	if err != nil {
		return nil, nil, err
	}
	if !leader.Eligible {
		return nil, leader, ErrNotSlotLeader
	}
	body := HeaderBody{
		BlockNumber:          input.BlockNumber,
		Slot:                 input.Slot,
		PrevHash:             input.PrevHash,
		IssuerVkey:           b.issuerVkey,
		VrfKey:               b.vrfSigner.PublicKey(),
		VrfOutput:            leader.Output,
		VrfProof:             leader.Proof,
		BlockBodySize:        input.BlockBodySize,
		BlockBodyHash:        input.BlockBodyHash,
		OpCertHotVkey:        b.opCert.HotVkey,
		OpCertSequenceNumber: b.opCert.SequenceNumber,
		OpCertKesPeriod:      b.opCert.KesPeriod,
		OpCertSignature:      b.opCert.Signature,
		ProtoMajor:           input.ProtoMajor,
		ProtoMinor:           input.ProtoMinor,
	}
	bodyBytes, err := serializeHeaderBodyCPraos(&body)
	if err != nil {
		return nil, leader, err
	}
	signature, err := b.kesSigner.Sign(bodyBytes)
	if err != nil {
		return nil, leader, err
	}
	return &Header{Body: body, Signature: signature}, leader, nil
}
