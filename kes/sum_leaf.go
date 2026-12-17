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
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/internal/cryptoutil"
	"golang.org/x/crypto/blake2b"
)

// LeafScheme is the single-period signature scheme at the bottom of a sum
// composition.
//
// PublicKey must be a deterministic function of the seed. Update regenerates
// leaf keys from stored seeds, and the regenerated verification keys must
// equal the ones the root hash already commits to. Signing need not be
// deterministic.
type LeafScheme interface {
	// Name identifies the leaf scheme in errors.
	Name() string
	// VerificationKeySize is the encoded leaf verification key size.
	VerificationKeySize() int
	// SignatureSize is the encoded leaf signature size.
	SignatureSize() int
	// PublicKey derives the leaf verification key from a SeedSize seed.
	PublicKey(seed []byte) ([]byte, error)
	// Sign signs msg with the leaf key derived from a SeedSize seed.
	Sign(seed []byte, msg []byte) ([]byte, error)
	// Verify reports whether sig is a valid leaf signature of msg.
	Verify(vkey []byte, msg []byte, sig []byte) bool
}

// keyExpander is implemented by a leaf scheme whose key derivation from a
// seed costs far more than a signature, as FN-DSA's does. A secret key then
// holds the active leaf's expanded key, derived once when the leaf becomes
// active, and signing uses it instead of deriving the key again.
type keyExpander interface {
	// ExpandKey derives the leaf signing key and verification key from a
	// SeedSize seed. The verification key must equal PublicKey(seed).
	ExpandKey(seed []byte) (sk, vk []byte, err error)
	// SignExpanded signs msg with a signing key from ExpandKey.
	SignExpanded(sk, msg []byte) ([]byte, error)
}

// SumScheme is the Malkin-Micciancio-Miner sum composition over an arbitrary
// leaf scheme, using the same seed expansion, secret key layout and
// signature layout as Cardano's Sum KES. With an Ed25519 leaf it produces the
// same keys and signatures as KeyGen and Sign in this package.
//
// Below the root, a node's verification key is the BLAKE2b-256 hash of its two
// children's keys, so only the lowest level carries full leaf keys: the
// signature holds two leaf verification keys and 64 bytes per level above.
//
// With HashedLeaves set the scheme is the hashed compact variant. Every
// subtree key is a 32-byte hash, leaf keys included:
//
//	leaf node  = BLAKE2b-256(0x00 || leaf verification key)
//	inner node = BLAKE2b-256(0x01 || left node || right node)
//
// The prefixes keep a leaf hash from being read as an inner node. The root is
// the root node, so the key an operational certificate carries stays 32 bytes.
// A signature omits every hash the verifier can recompute and holds only the
// signing leaf's key and the sibling at each level:
//
//	leaf signature || leaf verification key || sibling 1 || ... || sibling Depth
//
// Sibling 1 is the leaf's sibling and sibling Depth the root's other child.
// The verifier hashes the leaf key, then combines it with sibling i on the
// left when bit i-1 of the period is set and on the right otherwise, and
// compares the result with the root. The secret key layout is that of the
// plain scheme, with 32-byte child keys at every level.
type SumScheme struct {
	Depth uint64
	Leaf  LeafScheme
	// HashedLeaves selects the hashed compact construction.
	HashedLeaves bool
}

// SumSecretKey is a secret key for a SumScheme.
//
// Data must not be modified in place: for a leaf scheme with costly key
// derivation the key also holds the active leaf's expanded key, which is
// derived from Data and is not refreshed when Data changes.
type SumSecretKey struct {
	Period    uint64
	Data      []byte
	scheme    SumScheme
	publicKey []byte
	// leafSK and leafVK are the active leaf's expanded signing key and its
	// verification key, set only for a leaf scheme that is a keyExpander.
	leafSK []byte
	leafVK []byte
}

// expandedLeaf receives the expanded key of the leaf that keyGen makes
// active.
type expandedLeaf struct {
	sk, vk []byte
}

// Zeroize erases the secret material held by the key. The non-secret public
// key is retained.
func (sk *SumSecretKey) Zeroize() {
	if sk == nil {
		return
	}
	cryptoutil.Wipe(sk.Data)
	sk.Data = nil
	sk.Period = 0
	cryptoutil.Wipe(sk.leafSK)
	sk.leafSK = nil
	sk.leafVK = nil
}

// Clone returns an independent copy of the key, including the expanded leaf
// key, so evolving or erasing either copy leaves the other intact.
func (sk *SumSecretKey) Clone() *SumSecretKey {
	if sk == nil {
		return nil
	}
	return &SumSecretKey{
		Period:    sk.Period,
		Data:      bytes.Clone(sk.Data),
		scheme:    sk.scheme,
		publicKey: bytes.Clone(sk.publicKey),
		leafSK:    bytes.Clone(sk.leafSK),
		leafVK:    bytes.Clone(sk.leafVK),
	}
}

// PublicKey returns the 32-byte root verification key.
func (sk *SumSecretKey) PublicKey() []byte {
	if sk == nil {
		return nil
	}
	return sk.publicKey
}

// Scheme returns the scheme the key belongs to.
func (sk *SumSecretKey) Scheme() SumScheme {
	return sk.scheme
}

func (s SumScheme) validate() error {
	if s.Leaf == nil {
		return errors.New("kes: sum scheme has no leaf scheme")
	}
	if s.Depth > MaxKeyGenDepth {
		return fmt.Errorf(
			"kes: depth %d exceeds maximum %d",
			s.Depth,
			MaxKeyGenDepth,
		)
	}
	return nil
}

// vkSize is the verification key size of a subtree of the given depth: the
// full leaf key at depth 0, a 32-byte hash above it.
func (s SumScheme) vkSize(depth uint64) int {
	if depth == 0 && !s.HashedLeaves {
		return s.Leaf.VerificationKeySize()
	}
	return blake2b.Size256
}

func (s SumScheme) sigSize(depth uint64) int {
	size := s.Leaf.SignatureSize()
	if s.HashedLeaves {
		// Depth is at most MaxKeyGenDepth, so the conversion cannot overflow.
		return size + s.Leaf.VerificationKeySize() +
			int(depth)*blake2b.Size256 //nolint:gosec
	}
	for d := uint64(1); d <= depth; d++ {
		size += 2 * s.vkSize(d-1)
	}
	return size
}

func (s SumScheme) skSize(depth uint64) int {
	size := kesSeedSize
	for d := uint64(1); d <= depth; d++ {
		size += kesSeedSize + 2*s.vkSize(d-1)
	}
	return size
}

// SignatureSize returns the encoded signature size.
func (s SumScheme) SignatureSize() int {
	return s.sigSize(s.Depth)
}

// SecretKeySize returns the encoded secret key size.
func (s SumScheme) SecretKeySize() int {
	return s.skSize(s.Depth)
}

// MaxPeriod returns the number of periods the scheme supports.
func (s SumScheme) MaxPeriod() uint64 {
	return uint64(1) << s.Depth
}

// KeyGen derives a key pair from a 32-byte seed. It returns the secret key at
// period 0 and the 32-byte root verification key (the leaf key itself when
// Depth is 0).
func (s SumScheme) KeyGen(seed []byte) (*SumSecretKey, []byte, error) {
	if err := s.validate(); err != nil {
		return nil, nil, err
	}
	if len(seed) != kesSeedSize {
		return nil, nil, fmt.Errorf(
			"kes: seed must be %d bytes, got %d",
			kesSeedSize,
			len(seed),
		)
	}
	data := make([]byte, s.SecretKeySize())
	var leaf expandedLeaf
	vk, err := s.keyGen(s.Depth, seed, data, &leaf)
	if err != nil {
		cryptoutil.Wipe(data)
		cryptoutil.Wipe(leaf.sk)
		return nil, nil, err
	}
	return &SumSecretKey{
		Data:      data,
		scheme:    s,
		publicKey: vk,
		leafSK:    leaf.sk,
		leafVK:    leaf.vk,
	}, vk, nil
}

// keyGen writes the active-path secret key for a subtree into data, laid out
// as child key || right seed || left vk || right vk, and returns the subtree's
// verification key. The subtree's first leaf is the one that becomes active,
// so for a keyExpander leaf its expanded key is stored in leaf.
func (s SumScheme) keyGen(
	depth uint64,
	seed, data []byte,
	leaf *expandedLeaf,
) ([]byte, error) {
	if depth == 0 {
		copy(data[:kesSeedSize], seed)
		ke, ok := s.Leaf.(keyExpander)
		if !ok {
			return s.leafNode(seed)
		}
		sk, vk, err := ke.ExpandKey(seed)
		if err != nil {
			return nil, err
		}
		leaf.sk, leaf.vk = sk, vk
		if s.HashedLeaves {
			return hashLeaf(vk), nil
		}
		return vk, nil
	}
	leftSeed := expandSeed(seed, 0x01)
	defer cryptoutil.Wipe(leftSeed)
	rightSeed := expandSeed(seed, 0x02)
	defer cryptoutil.Wipe(rightSeed)
	childSize := s.skSize(depth - 1)
	leftVk, err := s.keyGen(depth-1, leftSeed, data[:childSize], leaf)
	if err != nil {
		return nil, err
	}
	rightVk, err := s.publicKeyFromSeed(depth-1, rightSeed)
	if err != nil {
		return nil, err
	}
	vkLen := s.vkSize(depth - 1)
	off := childSize
	copy(data[off:off+kesSeedSize], rightSeed)
	off += kesSeedSize
	copy(data[off:off+vkLen], leftVk)
	off += vkLen
	copy(data[off:off+vkLen], rightVk)
	return s.hashPair(leftVk, rightVk), nil
}

func (s SumScheme) publicKeyFromSeed(depth uint64, seed []byte) ([]byte, error) {
	if depth == 0 {
		return s.leafNode(seed)
	}
	leftSeed := expandSeed(seed, 0x01)
	defer cryptoutil.Wipe(leftSeed)
	rightSeed := expandSeed(seed, 0x02)
	defer cryptoutil.Wipe(rightSeed)
	leftVk, err := s.publicKeyFromSeed(depth-1, leftSeed)
	if err != nil {
		return nil, err
	}
	rightVk, err := s.publicKeyFromSeed(depth-1, rightSeed)
	if err != nil {
		return nil, err
	}
	return s.hashPair(leftVk, rightVk), nil
}

// leafNode is a depth-0 subtree's key: the leaf verification key itself, or
// its hash in the hashed compact scheme.
func (s SumScheme) leafNode(seed []byte) ([]byte, error) {
	vk, err := s.Leaf.PublicKey(seed)
	if err != nil || !s.HashedLeaves {
		return vk, err
	}
	return hashLeaf(vk), nil
}

func (s SumScheme) checkKey(sk *SumSecretKey) error {
	if sk == nil {
		return errors.New("kes: secret key is nil")
	}
	if sk.Data == nil {
		return errors.New("kes: secret key has been erased")
	}
	if sk.scheme != s {
		return errors.New("kes: secret key belongs to a different scheme")
	}
	if len(sk.Data) != s.SecretKeySize() {
		return fmt.Errorf(
			"kes: secret key must be %d bytes, got %d",
			s.SecretKeySize(),
			len(sk.Data),
		)
	}
	return nil
}

// Sign signs msg at the key's current period.
func (s SumScheme) Sign(
	sk *SumSecretKey,
	period uint64,
	msg []byte,
) ([]byte, error) {
	if err := s.checkKey(sk); err != nil {
		return nil, err
	}
	if period != sk.Period {
		return nil, fmt.Errorf(
			"kes: key is at period %d, cannot sign at period %d",
			sk.Period,
			period,
		)
	}
	sig := make([]byte, s.SignatureSize())
	if err := s.sign(s.Depth, period, sk, sk.Data, msg, sig); err != nil {
		return nil, err
	}
	return sig, nil
}

func (s SumScheme) sign(
	depth, period uint64,
	sk *SumSecretKey,
	data, msg, sig []byte,
) error {
	if depth == 0 {
		return s.signLeaf(sk, data[:kesSeedSize], msg, sig)
	}
	childSize := s.skSize(depth - 1)
	childSig := s.sigSize(depth - 1)
	vkLen := s.vkSize(depth - 1)
	off := childSize + kesSeedSize
	half := uint64(1) << (depth - 1)
	if s.HashedLeaves {
		// Only the sibling of the path's child travels in the signature.
		sibling := off + vkLen
		if period >= half {
			sibling = off
		}
		copy(sig[childSig:childSig+vkLen], data[sibling:sibling+vkLen])
	} else {
		copy(sig[childSig:childSig+2*vkLen], data[off:off+2*vkLen])
	}
	if period >= half {
		period -= half
	}
	return s.sign(depth-1, period, sk, data[:childSize], msg, sig[:childSig])
}

// keyedSigner is implemented by a leaf scheme that can return the
// verification key from the same key derivation that signs, which saves the
// hashed compact scheme a second key generation per signature.
type keyedSigner interface {
	SignWithKey(seed, msg []byte) (vk, sig []byte, err error)
}

// signLeaf writes the leaf signature into sig, followed by the leaf
// verification key in the hashed compact scheme. It signs with the key's
// expanded leaf key when it has one, and derives the leaf key from the seed
// otherwise.
func (s SumScheme) signLeaf(sk *SumSecretKey, seed, msg, sig []byte) error {
	var vk, leafSig []byte
	var err error
	ke, expands := s.Leaf.(keyExpander)
	switch ks, ok := s.Leaf.(keyedSigner); {
	case expands && sk.leafSK != nil:
		leafSig, err = ke.SignExpanded(sk.leafSK, msg)
		if s.HashedLeaves {
			vk = sk.leafVK
		}
	case !s.HashedLeaves:
		leafSig, err = s.Leaf.Sign(seed, msg)
	case ok:
		vk, leafSig, err = ks.SignWithKey(seed, msg)
	default:
		if vk, err = s.Leaf.PublicKey(seed); err == nil {
			leafSig, err = s.Leaf.Sign(seed, msg)
		}
	}
	if err != nil {
		return err
	}
	leafSigSize := s.Leaf.SignatureSize()
	if len(leafSig) != leafSigSize {
		return fmt.Errorf(
			"kes: %s leaf signature is %d bytes, want %d",
			s.Leaf.Name(),
			len(leafSig),
			leafSigSize,
		)
	}
	copy(sig, leafSig)
	copy(sig[leafSigSize:], vk)
	return nil
}

// Update evolves the key to the next period. Like Update, it consumes sk:
// the spent key is erased and only the returned key can sign.
func (s SumScheme) Update(sk *SumSecretKey) (*SumSecretKey, error) {
	if err := s.checkKey(sk); err != nil {
		return nil, err
	}
	if sk.Period+1 >= s.MaxPeriod() {
		return nil, fmt.Errorf(
			"kes: key is exhausted at period %d (max %d)",
			sk.Period,
			s.MaxPeriod()-1,
		)
	}
	data := make([]byte, len(sk.Data))
	copy(data, sk.Data)
	var leaf expandedLeaf
	if err := s.update(s.Depth, sk.Period, data, &leaf); err != nil {
		cryptoutil.Wipe(data)
		cryptoutil.Wipe(leaf.sk)
		return nil, err
	}
	evolved := &SumSecretKey{
		Period:    sk.Period + 1,
		Data:      data,
		scheme:    s,
		publicKey: sk.publicKey,
		leafSK:    leaf.sk,
		leafVK:    leaf.vk,
	}
	sk.Zeroize()
	return evolved, nil
}

func (s SumScheme) update(
	depth, period uint64,
	data []byte,
	leaf *expandedLeaf,
) error {
	if depth == 0 {
		cryptoutil.Wipe(data[:kesSeedSize])
		return nil
	}
	childSize := s.skSize(depth - 1)
	half := uint64(1) << (depth - 1)
	switch {
	case period+1 < half:
		return s.update(depth-1, period, data[:childSize], leaf)
	case period+1 == half:
		seed := data[childSize : childSize+kesSeedSize]
		if _, err := s.keyGen(depth-1, seed, data[:childSize], leaf); err != nil {
			return err
		}
		cryptoutil.Wipe(seed)
		return nil
	default:
		return s.update(depth-1, period-half, data[:childSize], leaf)
	}
}

// Verify reports whether sig is a valid signature of msg at period under the
// root verification key vk.
func (s SumScheme) Verify(vk []byte, period uint64, msg, sig []byte) bool {
	if s.validate() != nil || period >= s.MaxPeriod() ||
		len(sig) != s.SignatureSize() {
		return false
	}
	if s.HashedLeaves {
		return s.verifyHashed(vk, period, msg, sig)
	}
	return s.verify(s.Depth, vk, period, msg, sig)
}

// verifyHashed recomputes the root from the signing leaf's key and the
// sibling hashes, then checks the leaf signature under that key.
func (s SumScheme) verifyHashed(vk []byte, period uint64, msg, sig []byte) bool {
	leafSigSize := s.Leaf.SignatureSize()
	leafVkEnd := leafSigSize + s.Leaf.VerificationKeySize()
	leafVk := sig[leafSigSize:leafVkEnd]
	if !s.Leaf.Verify(leafVk, msg, sig[:leafSigSize]) {
		return false
	}
	node := hashLeaf(leafVk)
	for level := range s.Depth {
		off := leafVkEnd + int(level)*blake2b.Size256
		sibling := sig[off : off+blake2b.Size256]
		if period>>level&1 == 1 {
			node = hashNode(sibling, node)
		} else {
			node = hashNode(node, sibling)
		}
	}
	return subtle.ConstantTimeCompare(node, vk) == 1
}

func (s SumScheme) verify(
	depth uint64,
	vk []byte,
	period uint64,
	msg, sig []byte,
) bool {
	if depth == 0 {
		return s.Leaf.Verify(vk, msg, sig)
	}
	childSig := s.sigSize(depth - 1)
	vkLen := s.vkSize(depth - 1)
	left := sig[childSig : childSig+vkLen]
	right := sig[childSig+vkLen : childSig+2*vkLen]
	if subtle.ConstantTimeCompare(hashVkPair(left, right), vk) != 1 {
		return false
	}
	half := uint64(1) << (depth - 1)
	if period >= half {
		return s.verify(depth-1, right, period-half, msg, sig[:childSig])
	}
	return s.verify(depth-1, left, period, msg, sig[:childSig])
}

func hashVkPair(left, right []byte) []byte {
	h, _ := blake2b.New256(nil)
	h.Write(left)
	h.Write(right)
	return h.Sum(nil)
}

// hashPair combines two child keys into their parent's key.
func (s SumScheme) hashPair(left, right []byte) []byte {
	if s.HashedLeaves {
		return hashNode(left, right)
	}
	return hashVkPair(left, right)
}

// Prefixes that separate a leaf hash from an inner node hash.
const (
	hashedLeafPrefix = 0x00
	hashedNodePrefix = 0x01
)

func hashLeaf(vk []byte) []byte {
	h, _ := blake2b.New256(nil)
	h.Write([]byte{hashedLeafPrefix})
	h.Write(vk)
	return h.Sum(nil)
}

func hashNode(left, right []byte) []byte {
	h, _ := blake2b.New256(nil)
	h.Write([]byte{hashedNodePrefix})
	h.Write(left)
	h.Write(right)
	return h.Sum(nil)
}

// SecretKeyFromBytes rebuilds a secret key from its stored Data and period,
// as written to a key file. The root public key is recomputed from the stored
// subtree keys, so a key file needs to carry only these two values.
func (s SumScheme) SecretKeyFromBytes(period uint64, data []byte) (*SumSecretKey, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	if period >= s.MaxPeriod() {
		return nil, fmt.Errorf(
			"kes: period %d exceeds maximum %d",
			period,
			s.MaxPeriod()-1,
		)
	}
	if len(data) != s.SecretKeySize() {
		return nil, fmt.Errorf(
			"kes: secret key must be %d bytes, got %d",
			s.SecretKeySize(),
			len(data),
		)
	}
	sk := &SumSecretKey{Period: period, Data: bytes.Clone(data), scheme: s}
	vk, err := s.rootKey(s.Depth, sk.Data)
	if err != nil {
		sk.Zeroize()
		return nil, err
	}
	sk.publicKey = vk
	if ke, ok := s.Leaf.(keyExpander); ok {
		// The active leaf's seed leads the stored data.
		if sk.leafSK, sk.leafVK, err = ke.ExpandKey(sk.Data[:kesSeedSize]); err != nil {
			sk.Zeroize()
			return nil, err
		}
	}
	return sk, nil
}

// rootKey recomputes a subtree's verification key from the stored child keys;
// at depth 0 it derives the leaf key from the active seed.
func (s SumScheme) rootKey(depth uint64, data []byte) ([]byte, error) {
	if depth == 0 {
		return s.leafNode(data[:kesSeedSize])
	}
	childSize := s.skSize(depth - 1)
	vkLen := s.vkSize(depth - 1)
	off := childSize + kesSeedSize
	return s.hashPair(data[off:off+vkLen], data[off+vkLen:off+2*vkLen]), nil
}
