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

package kes

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"errors"

	"github.com/blinklabs-io/gouroboros/internal/cryptoutil"
	"github.com/pornin/go-fn-dsa/fndsa"
)

// FNDSA512LogN is the FN-DSA degree exponent for FN-DSA-512.
const FNDSA512LogN = 9

var (
	// Ed25519Leaf is the Ed25519 leaf used by Cardano's Sum KES.
	Ed25519Leaf LeafScheme = ed25519Leaf{}
	// FNDSA512Leaf is an FN-DSA-512 leaf. Key generation in go-fn-dsa uses
	// only integer arithmetic, so a seed yields the same key on every
	// platform.
	FNDSA512Leaf LeafScheme = fndsaLeaf{}

	// MLDSA44Leaf is an ML-DSA-44 (FIPS 204) leaf. The 32-byte KES leaf
	// seed is the FIPS 204 key generation seed, so a seed yields the same
	// key on every platform. Signatures are made in pure mode with an empty
	// context and the deterministic variant of FIPS 204.
	MLDSA44Leaf LeafScheme = mldsa44Leaf{}

	// CardanoSum6 is Cardano's Sum6KES over Ed25519.
	CardanoSum6 = SumScheme{Depth: CardanoKesDepth, Leaf: Ed25519Leaf}
	// Sum6FNDSA512 is Sum6KES over an FN-DSA-512 leaf.
	Sum6FNDSA512 = SumScheme{Depth: CardanoKesDepth, Leaf: FNDSA512Leaf}
	// HashedCompactSum6FNDSA512 is the hashed compact Sum6KES over an
	// FN-DSA-512 leaf.
	HashedCompactSum6FNDSA512 = SumScheme{
		Depth: CardanoKesDepth, Leaf: FNDSA512Leaf, HashedLeaves: true,
	}
	// Sum6MLDSA44 is Sum6KES over an ML-DSA-44 leaf.
	Sum6MLDSA44 = SumScheme{Depth: CardanoKesDepth, Leaf: MLDSA44Leaf}
	// HashedCompactSum6MLDSA44 is the hashed compact Sum6KES over an
	// ML-DSA-44 leaf.
	HashedCompactSum6MLDSA44 = SumScheme{
		Depth: CardanoKesDepth, Leaf: MLDSA44Leaf, HashedLeaves: true,
	}
)

type ed25519Leaf struct{}

func (ed25519Leaf) Name() string             { return "Ed25519" }
func (ed25519Leaf) VerificationKeySize() int { return ed25519.PublicKeySize }
func (ed25519Leaf) SignatureSize() int       { return ed25519.SignatureSize }

func (ed25519Leaf) PublicKey(seed []byte) ([]byte, error) {
	sk := ed25519.NewKeyFromSeed(seed)
	defer cryptoutil.Wipe(sk)
	return bytes.Clone(sk[ed25519.SeedSize:]), nil
}

func (ed25519Leaf) Sign(seed, msg []byte) ([]byte, error) {
	sk := ed25519.NewKeyFromSeed(seed)
	defer cryptoutil.Wipe(sk)
	return ed25519.Sign(sk, msg), nil
}

func (ed25519Leaf) Verify(vk, msg, sig []byte) bool {
	return verifyEd25519Strict(vk, msg, sig)
}

type fndsaLeaf struct{}

func (fndsaLeaf) Name() string { return "FN-DSA-512" }

func (fndsaLeaf) VerificationKeySize() int {
	return fndsa.VerifyingKeySize(FNDSA512LogN)
}

func (fndsaLeaf) SignatureSize() int {
	return fndsa.SignatureSize(FNDSA512LogN)
}

// keyGen feeds the seed to go-fn-dsa as its whole random input; KeyGen reads
// exactly 32 bytes and derives the key from them alone.
func (fndsaLeaf) keyGen(seed []byte) ([]byte, []byte, error) {
	if len(seed) != kesSeedSize {
		return nil, nil, errors.New("kes: FN-DSA leaf seed must be 32 bytes")
	}
	return fndsa.KeyGen(FNDSA512LogN, bytes.NewReader(seed))
}

func (l fndsaLeaf) PublicKey(seed []byte) ([]byte, error) {
	sk, vk, err := l.keyGen(seed)
	cryptoutil.Wipe(sk)
	return vk, err
}

func (l fndsaLeaf) Sign(seed, msg []byte) ([]byte, error) {
	sk, _, err := l.keyGen(seed)
	defer cryptoutil.Wipe(sk)
	if err != nil {
		return nil, err
	}
	return fndsa.Sign(nil, sk, fndsa.DOMAIN_NONE, 0, msg)
}

// SignWithKey signs msg and returns the verification key of the same key
// derivation.
func (l fndsaLeaf) SignWithKey(seed, msg []byte) ([]byte, []byte, error) {
	sk, vk, err := l.keyGen(seed)
	defer cryptoutil.Wipe(sk)
	if err != nil {
		return nil, nil, err
	}
	sig, err := fndsa.Sign(nil, sk, fndsa.DOMAIN_NONE, 0, msg)
	return vk, sig, err
}

// ExpandKey derives the FN-DSA signing key and verification key from seed.
func (l fndsaLeaf) ExpandKey(seed []byte) ([]byte, []byte, error) {
	return l.keyGen(seed)
}

// SignExpanded signs msg with a signing key from ExpandKey.
func (fndsaLeaf) SignExpanded(sk, msg []byte) ([]byte, error) {
	return fndsa.Sign(nil, sk, fndsa.DOMAIN_NONE, 0, msg)
}

// Verify reports whether sig is a valid signature of msg under vk.
//
// NOTE: a panic from the underlying library is treated as a rejected
// signature. Verification is a pure function, and callers check untrusted
// signatures on worker goroutines that have no recover of their own, so a
// malformed signature must never take the process down.
func (fndsaLeaf) Verify(vk, msg, sig []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return fndsa.Verify(vk, fndsa.DOMAIN_NONE, 0, msg, sig)
}

type mldsa44Leaf struct{}

func (mldsa44Leaf) Name() string { return "ML-DSA-44" }

func (mldsa44Leaf) VerificationKeySize() int {
	return mldsa.MLDSA44PublicKeySize
}

func (mldsa44Leaf) SignatureSize() int {
	return mldsa.MLDSA44SignatureSize
}

// privateKey derives the key from seed, which crypto/mldsa requires to be
// exactly 32 bytes. The package keeps the expanded key internally and offers
// no way to erase it.
func (mldsa44Leaf) privateKey(seed []byte) (*mldsa.PrivateKey, error) {
	if len(seed) != kesSeedSize {
		return nil, errors.New("kes: ML-DSA-44 leaf seed must be 32 bytes")
	}
	return mldsa.NewPrivateKey(mldsa.MLDSA44(), seed)
}

func (l mldsa44Leaf) PublicKey(seed []byte) ([]byte, error) {
	sk, err := l.privateKey(seed)
	if err != nil {
		return nil, err
	}
	return sk.PublicKey().Bytes(), nil
}

func (l mldsa44Leaf) Sign(seed, msg []byte) ([]byte, error) {
	sk, err := l.privateKey(seed)
	if err != nil {
		return nil, err
	}
	return sk.SignDeterministic(msg, nil)
}

// Verify rejects any key or signature that is not a canonical FIPS 204
// encoding, as crypto/mldsa does.
func (mldsa44Leaf) Verify(vk, msg, sig []byte) bool {
	pk, err := mldsa.NewPublicKey(mldsa.MLDSA44(), vk)
	if err != nil {
		return false
	}
	return mldsa.Verify(pk, msg, sig, nil) == nil
}
