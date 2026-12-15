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

package pqcrypto

import (
	"fmt"

	"github.com/blinklabs-io/gouroboros/internal/lav"
)

// VRFSeedSize is the LaV proving key seed size, and also the size of the
// public parameter seed.
const VRFSeedSize = lav.SeedSize

// VRFOutputSize is the LaV output size.
const VRFOutputSize = lav.OutputSize

// VRFParams is the LaV public setup shared by every VRF key on a network.
// A verifier needs it to decode keys and proofs, so a network fixes the seed
// in genesis.
//
// Proofs use the vendored Lav128FS profile, whose inner challenges come from
// the transcript. The security of Lav128FS has not been analysed. The output is a deterministic
// function of the key and message; the proof is randomised.
type VRFParams struct {
	pp *lav.PublicParams
}

// NewVRFParams expands the public setup from its seed.
func NewVRFParams(seed [VRFSeedSize]byte) *VRFParams {
	return &VRFParams{pp: lav.NewPublicParams(seed)}
}

// PublicKeyObject derives the verification key for a proving key seed and
// returns it as a versioned object.
func (p *VRFParams) PublicKeyObject(seed [VRFSeedSize]byte) ([]byte, error) {
	sk := p.pp.NewProvingKey(seed)
	return Encode(AlgLaV128FS, KindPublicKey, sk.VerifyingKey().Bytes())
}

// Prove evaluates the VRF on msg. It returns the output and the proof as a
// versioned object, using fresh randomness from crypto/rand for the proof.
func (p *VRFParams) Prove(seed [VRFSeedSize]byte, msg []byte) ([]byte, []byte, error) {
	sk := p.pp.NewProvingKey(seed)
	out, proof, err := sk.Prove(msg)
	if err != nil {
		return nil, nil, err
	}
	proofObj, err := Encode(AlgLaV128FS, KindVRFProof, proof.Bytes())
	if err != nil {
		return nil, nil, err
	}
	return out.Bytes(), proofObj, nil
}

// Verify checks that output is the VRF value of msg under the key object and
// that the proof object proves it. Malformed inputs return an error wrapping
// ErrMalformed; a well-formed claim that fails returns false.
func (p *VRFParams) Verify(pkObj, msg, output, proofObj []byte) (bool, error) {
	pk, err := DecodeAs(pkObj, KindPublicKey)
	if err != nil {
		return false, err
	}
	pr, err := DecodeAs(proofObj, KindVRFProof)
	if err != nil {
		return false, err
	}
	if pk.Alg != AlgLaV128FS || pr.Alg != AlgLaV128FS {
		return false, fmt.Errorf("%w: key is %s, proof is %s, want %s", ErrMalformed, pk.Alg, pr.Alg, AlgLaV128FS)
	}
	vk, err := p.pp.ParseVerifyingKey(pk.Body)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	value, err := lav.ParseOutput(output)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	proof, err := lav.ParseProof(pr.Body)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	return vk.Verify(msg, value, proof), nil
}
