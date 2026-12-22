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

package vrf

import (
	"bytes"

	"github.com/blinklabs-io/gouroboros/internal/cryptoutil"
)

// PreparedProver retains a seed and its public key for repeated proofs.
// Derived secret scalars and nonce material are cleared after every proof.
type PreparedProver struct {
	secretKey []byte
	publicKey [PublicKeySize]byte
	destroyed bool
}

// NewPreparedProver derives the public key once from seed.
func NewPreparedProver(seed []byte) (*PreparedProver, error) {
	publicKey, secretKey, err := KeyGen(seed)
	if err != nil {
		return nil, err
	}
	p := &PreparedProver{secretKey: secretKey}
	copy(p.publicKey[:], publicKey)
	return p, nil
}

// Prove generates a proof using the prepared public key.
func (p *PreparedProver) Prove(alpha []byte) ([]byte, []byte, error) {
	if p == nil {
		return Prove(nil, alpha)
	}
	if p.destroyed {
		// Preserve the existing signer's post-Destroy behavior: its seed is
		// zeroed, so the standalone path derives the zero seed's public key.
		return Prove(p.secretKey, alpha)
	}
	return prove(p.secretKey, alpha, p.publicKey[:])
}

// PublicKey returns an independent copy of the verification key.
func (p *PreparedProver) PublicKey() []byte {
	if p == nil {
		return nil
	}
	return bytes.Clone(p.publicKey[:])
}

// Destroy clears the owned seed. It does not clear public key material.
func (p *PreparedProver) Destroy() {
	if p == nil {
		return
	}
	cryptoutil.Wipe(p.secretKey)
	p.destroyed = true
}
