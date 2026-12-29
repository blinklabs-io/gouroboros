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
	"sync"

	"github.com/blinklabs-io/gouroboros/internal/cryptoutil"
)

// PreparedProver retains a seed and its public key for repeated proofs.
// Derived secret scalars and nonce material are cleared after every proof.
// Copies of a PreparedProver share one seed and one lifecycle, and its methods
// are safe for concurrent use.
type PreparedProver struct {
	state *preparedProverState
}

type preparedProverState struct {
	// mu guards the contents of secretKey and destroyed: held shared while
	// proving and exclusively while destroying, so a proof never reads a seed
	// that Destroy is wiping. publicKey is immutable after construction.
	mu        sync.RWMutex
	seed      []byte
	publicKey [PublicKeySize]byte
	destroyed bool
}

// NewPreparedProver derives the public key once from seed.
func NewPreparedProver(seed []byte) (*PreparedProver, error) {
	publicKey, seedCopy, err := KeyGen(seed)
	if err != nil {
		return nil, err
	}
	state := &preparedProverState{seed: seedCopy}
	copy(state.publicKey[:], publicKey)
	return &PreparedProver{state: state}, nil
}

// Prove generates a proof using the prepared public key.
func (p *PreparedProver) Prove(alpha []byte) ([]byte, []byte, error) {
	if p == nil || p.state == nil {
		return Prove(nil, alpha)
	}
	p.state.mu.RLock()
	defer p.state.mu.RUnlock()
	if p.state.destroyed {
		// Preserve the existing signer's post-Destroy behavior: its seed is
		// zeroed, so the standalone path derives the zero seed's public key.
		return Prove(p.state.seed, alpha)
	}
	return prove(p.state.seed, alpha, p.state.publicKey[:])
}

// Output evaluates the VRF input without constructing a proof. Use Prove when
// the output needs to be verified by another party.
func (p *PreparedProver) Output(alpha []byte) ([]byte, error) {
	if p == nil || p.state == nil {
		return evaluateOutput(nil, alpha, nil)
	}
	p.state.mu.RLock()
	defer p.state.mu.RUnlock()
	if p.state.destroyed {
		return evaluateOutput(p.state.seed, alpha, nil)
	}
	return evaluateOutput(p.state.seed, alpha, p.state.publicKey[:])
}

// PublicKey returns an independent copy of the verification key. It is never
// nil; a nil or zero-value prover has no key and yields an empty slice.
func (p *PreparedProver) PublicKey() []byte {
	if p == nil || p.state == nil {
		return []byte{}
	}
	return bytes.Clone(p.state.publicKey[:])
}

// Destroy clears the owned seed. It does not clear public key material.
func (p *PreparedProver) Destroy() {
	if p == nil || p.state == nil {
		return
	}
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	cryptoutil.Wipe(p.state.seed)
	p.state.destroyed = true
}
