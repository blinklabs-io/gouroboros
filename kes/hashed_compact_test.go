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
	"testing"

	"golang.org/x/crypto/blake2b"
)

const (
	hcLeafSigSize = 666
	hcLeafVkSize  = 897
	hcHashSize    = 32
	hcSigSize     = hcLeafSigSize + hcLeafVkSize + 6*hcHashSize
)

// refHash is an independent statement of the documented construction: a leaf
// key hashes under prefix 0x00 and an inner node hashes its two children under
// prefix 0x01.
func refHash(prefix byte, parts ...[]byte) []byte {
	h, _ := blake2b.New256(nil)
	h.Write([]byte{prefix})
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// refSubtree derives a subtree's hash straight from its seed.
func refSubtree(t *testing.T, depth uint64, seed []byte) []byte {
	t.Helper()
	if depth == 0 {
		vk, err := FNDSA512Leaf.PublicKey(seed)
		if err != nil {
			t.Fatal(err)
		}
		return refHash(0x00, vk)
	}
	return refHash(
		0x01,
		refSubtree(t, depth-1, expandSeed(seed, 0x01)),
		refSubtree(t, depth-1, expandSeed(seed, 0x02)),
	)
}

// refSibling returns the hash of the subtree that sits beside the period's
// path at the given level (1 is the leaf level, 6 the root's other half).
func refSibling(t *testing.T, seed []byte, period uint64, level uint64) []byte {
	t.Helper()
	node := seed
	for d := uint64(6); d > level; d-- {
		bit := period >> (d - 1) & 1
		node = expandSeed(node, byte(1+bit))
	}
	bit := period >> (level - 1) & 1
	return refSubtree(t, level-1, expandSeed(node, byte(2-bit)))
}

func TestHashedCompactSum6FNDSA512Sizes(t *testing.T) {
	t.Parallel()
	s := HashedCompactSum6FNDSA512
	if got := s.SignatureSize(); got != hcSigSize {
		t.Fatalf("signature size %d, want %d", got, hcSigSize)
	}
	if got := s.SignatureSize(); got != 1755 {
		t.Fatalf("signature size %d, want 1755", got)
	}
	// Seed plus six levels of right seed and two 32-byte child hashes.
	if got := s.SecretKeySize(); got != 608 {
		t.Fatalf("secret key size %d, want 608", got)
	}
}

// The signature is leaf signature || leaf key || six sibling hashes from the
// leaf level up, and the root is the hash tree of the documented construction
// over the seed's subtrees.
func TestHashedCompactSum6FNDSA512Layout(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("FN-DSA key generation over 64 leaves is slow")
	}
	s := HashedCompactSum6FNDSA512
	seed := leafTestSeed(0x31)
	sk, vk, err := s.KeyGen(seed)
	if err != nil {
		t.Fatal(err)
	}
	if want := refSubtree(t, 6, seed); !bytes.Equal(vk, want) {
		t.Fatal("root key is not the documented hash tree over the seed")
	}
	msg := []byte("header body")
	for _, period := range []uint64{0, 1, 2, 31, 32, 63} {
		for sk.Period < period {
			if sk, err = s.Update(sk); err != nil {
				t.Fatal(err)
			}
		}
		sig, err := s.Sign(sk, period, msg)
		if err != nil {
			t.Fatal(err)
		}
		if len(sig) != hcSigSize {
			t.Fatalf("period %d: signature is %d bytes", period, len(sig))
		}
		leafSeed := seed
		for d := uint64(6); d > 0; d-- {
			leafSeed = expandSeed(leafSeed, byte(1+period>>(d-1)&1))
		}
		leafVk, err := FNDSA512Leaf.PublicKey(leafSeed)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(sig[hcLeafSigSize:hcLeafSigSize+hcLeafVkSize], leafVk) {
			t.Fatalf("period %d: signature does not carry the period's leaf key", period)
		}
		if !FNDSA512Leaf.Verify(leafVk, msg, sig[:hcLeafSigSize]) {
			t.Fatalf("period %d: leaf signature invalid", period)
		}
		for level := uint64(1); level <= 6; level++ {
			off := hcLeafSigSize + hcLeafVkSize + int(level-1)*hcHashSize
			got := sig[off : off+hcHashSize]
			if want := refSibling(t, seed, period, level); !bytes.Equal(got, want) {
				t.Fatalf("period %d: level %d sibling hash differs", period, level)
			}
		}
	}
}

func TestHashedCompactSum6FNDSA512Lifecycle(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("FN-DSA key generation over 64 leaves is slow")
	}
	s := HashedCompactSum6FNDSA512
	sk, vk, err := s.KeyGen(leafTestSeed(0x41))
	if err != nil {
		t.Fatal(err)
	}
	other, otherVk, err := s.KeyGen(leafTestSeed(0x42))
	if err != nil {
		t.Fatal(err)
	}
	other.Zeroize()
	msg := []byte("header body")
	for period := range s.MaxPeriod() {
		sig, err := s.Sign(sk, period, msg)
		if err != nil {
			t.Fatalf("period %d: %v", period, err)
		}
		if !s.Verify(vk, period, msg, sig) {
			t.Fatalf("period %d: valid signature rejected", period)
		}
		if s.Verify(vk, period, []byte("other body"), sig) {
			t.Fatalf("period %d: signature verifies another message", period)
		}
		if s.Verify(otherVk, period, msg, sig) {
			t.Fatalf("period %d: signature verifies under another root", period)
		}
		if s.Verify(vk, (period+1)%s.MaxPeriod(), msg, sig) {
			t.Fatalf("period %d: signature verifies at another period", period)
		}
		if s.Verify(vk, period, msg, sig[:len(sig)-1]) ||
			s.Verify(vk, period, msg, append(bytes.Clone(sig), 0)) {
			t.Fatalf("period %d: wrong-length signature accepted", period)
		}
		// Flipping any byte of a sibling hash or of the leaf key breaks the
		// recomputed root.
		for level := range 6 {
			bad := bytes.Clone(sig)
			bad[hcLeafSigSize+hcLeafVkSize+level*hcHashSize] ^= 1
			if s.Verify(vk, period, msg, bad) {
				t.Fatalf("period %d: tampered level %d sibling accepted", period, level+1)
			}
		}
		bad := bytes.Clone(sig)
		bad[hcLeafSigSize+10] ^= 1
		if s.Verify(vk, period, msg, bad) {
			t.Fatalf("period %d: tampered leaf key accepted", period)
		}
		bad = bytes.Clone(sig)
		bad[10] ^= 1
		if s.Verify(vk, period, msg, bad) {
			t.Fatalf("period %d: tampered leaf signature accepted", period)
		}
		if period+1 == s.MaxPeriod() {
			break
		}
		leafSeed := bytes.Clone(sk.Data[:kesSeedSize])
		prev := sk
		if sk, err = s.Update(sk); err != nil {
			t.Fatalf("period %d: %v", period, err)
		}
		if prev.Data != nil {
			t.Fatalf("period %d: spent key was not erased", period)
		}
		if _, err := s.Sign(prev, period, msg); err == nil {
			t.Fatalf("period %d: spent key still signs", period)
		}
		if bytes.Contains(sk.Data, leafSeed) {
			t.Fatalf("period %d: evolved key still holds the spent leaf seed", period)
		}
	}
	if _, err := s.Update(sk); err == nil {
		t.Fatal("exhausted key evolved")
	}
}

// A leaf key signature moved under another leaf's position, with the real
// leaf key kept, fails because the path hashes no longer reach the root.
func TestHashedCompactSum6FNDSA512RejectsSiblingSwap(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("FN-DSA key generation over 64 leaves is slow")
	}
	s := HashedCompactSum6FNDSA512
	sk, vk, err := s.KeyGen(leafTestSeed(0x51))
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("header body")
	sig, err := s.Sign(sk, 0, msg)
	if err != nil {
		t.Fatal(err)
	}
	base := hcLeafSigSize + hcLeafVkSize
	swapped := bytes.Clone(sig)
	copy(swapped[base:base+hcHashSize], sig[base+hcHashSize:base+2*hcHashSize])
	copy(swapped[base+hcHashSize:base+2*hcHashSize], sig[base:base+hcHashSize])
	if s.Verify(vk, 0, msg, swapped) {
		t.Fatal("reordered sibling hashes accepted")
	}
}

func TestHashedCompactSum6FNDSA512SecretKeyFromBytes(t *testing.T) {
	t.Parallel()
	s := HashedCompactSum6FNDSA512
	sk, vk, err := s.KeyGen(leafTestSeed(0x61))
	if err != nil {
		t.Fatal(err)
	}
	for range 33 {
		if sk, err = s.Update(sk); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := s.SecretKeyFromBytes(sk.Period, sk.Data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(loaded.PublicKey(), vk) {
		t.Fatal("loaded key has a different root key")
	}
	msg := []byte("header body")
	sig, err := s.Sign(loaded, 33, msg)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Verify(vk, 33, msg, sig) {
		t.Fatal("loaded key signs an invalid signature")
	}
	if _, err := Sum6FNDSA512.SecretKeyFromBytes(sk.Period, sk.Data); err == nil {
		t.Fatal("hashed compact key data accepted by the plain scheme")
	}
}

func TestHashedCompactSum6FNDSA512RejectsForeignKey(t *testing.T) {
	t.Parallel()
	plain, _, err := Sum6FNDSA512.KeyGen(leafTestSeed(0x71))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := HashedCompactSum6FNDSA512.Sign(plain, 0, []byte("m")); err == nil {
		t.Fatal("hashed compact scheme signed with a plain key")
	}
	hashed, _, err := HashedCompactSum6FNDSA512.KeyGen(leafTestSeed(0x71))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Sum6FNDSA512.Sign(hashed, 0, []byte("m")); err == nil {
		t.Fatal("plain scheme signed with a hashed compact key")
	}
	if _, err := HashedCompactSum6FNDSA512.Update(plain); err == nil {
		t.Fatal("hashed compact scheme evolved a plain key")
	}
}
