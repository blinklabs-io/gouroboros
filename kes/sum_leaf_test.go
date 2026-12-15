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
	"encoding/hex"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func leafTestSeed(b byte) []byte {
	return bytes.Repeat([]byte{b}, kesSeedSize)
}

// The generic composition over an Ed25519 leaf must reproduce Cardano's
// Sum6KES byte for byte; this pins the shared layout to the existing,
// conformance-tested implementation.
func TestSumSchemeEd25519MatchesCardano(t *testing.T) {
	seed := leafTestSeed(0x42)
	want, wantVk, err := KeyGen(CardanoKesDepth, seed)
	if err != nil {
		t.Fatal(err)
	}
	got, gotVk, err := CardanoSum6.KeyGen(seed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wantVk, gotVk) || !bytes.Equal(want.Data, got.Data) {
		t.Fatal("generic key differs from Cardano Sum6KES key")
	}
	if CardanoSum6.SignatureSize() != CardanoKesSignatureSize ||
		CardanoSum6.SecretKeySize() != CardanoKesSecretKeySize {
		t.Fatal("generic sizes differ from Cardano Sum6KES sizes")
	}
	msg := []byte("header body")
	for period := range CardanoSum6.MaxPeriod() {
		wantSig, err := Sign(want, period, msg)
		if err != nil {
			t.Fatal(err)
		}
		gotSig, err := CardanoSum6.Sign(got, period, msg)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(wantSig, gotSig) {
			t.Fatalf("period %d: signatures differ", period)
		}
		if !VerifySignedKES(gotVk, period, msg, gotSig) {
			t.Fatalf("period %d: Cardano verifier rejects signature", period)
		}
		if period+1 == CardanoSum6.MaxPeriod() {
			break
		}
		if want, err = Update(want); err != nil {
			t.Fatal(err)
		}
		if got, err = CardanoSum6.Update(got); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSum6FNDSA512Sizes(t *testing.T) {
	// 666 B leaf signature, two 897 B leaf keys, then five 2x32 B levels.
	if got := Sum6FNDSA512.SignatureSize(); got != 2780 {
		t.Fatalf("signature size %d, want 2780", got)
	}
	// The serialised-as-seeds layout CPS-0030 reports for its prototype.
	if got := Sum6FNDSA512.SecretKeySize(); got != 2338 {
		t.Fatalf("secret key size %d, want 2338", got)
	}
}

// fndsaKnownVk pins BLAKE2b-256 of the FN-DSA-512 leaf key derived from a
// 0x07-filled seed. A leaf key that changed across platforms or library
// versions would make a stored KES key disagree with the root hash its opcert
// commits to.
const fndsaKnownVk = "463ff4ccc6a1ed0506297d774dff95a17eb26281065d421810165cbef7b68b4a"

func TestFNDSA512LeafDeterministic(t *testing.T) {
	seed := leafTestSeed(0x07)
	a, err := FNDSA512Leaf.PublicKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	b, err := FNDSA512Leaf.PublicKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("leaf key is not deterministic")
	}
	sum := blake2b.Sum256(a)
	if got := hex.EncodeToString(sum[:]); got != fndsaKnownVk {
		t.Fatalf("leaf key hash %s, want %s", got, fndsaKnownVk)
	}
}

func TestSumSchemeFNDSA512Lifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("FN-DSA key generation over 64 leaves is slow")
	}
	s := Sum6FNDSA512
	sk, vk, err := s.KeyGen(leafTestSeed(0x11))
	if err != nil {
		t.Fatal(err)
	}
	other, otherVk, err := s.KeyGen(leafTestSeed(0x12))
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
			t.Fatalf("period %d: signature verifies under another key", period)
		}
		if s.Verify(vk, (period+1)%s.MaxPeriod(), msg, sig) {
			t.Fatalf("period %d: signature verifies at another period", period)
		}
		if period+1 == s.MaxPeriod() {
			break
		}
		prev := sk
		if sk, err = s.Update(sk); err != nil {
			t.Fatalf("period %d: %v", period, err)
		}
		if _, err := s.Sign(prev, period, msg); err == nil {
			t.Fatalf("period %d: spent key still signs", period)
		}
	}
	if _, err := s.Update(sk); err == nil {
		t.Fatal("exhausted key evolved")
	}
}

func TestSumSchemeRejectsForeignKey(t *testing.T) {
	sk, _, err := CardanoSum6.KeyGen(leafTestSeed(0x01))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Sum6FNDSA512.Sign(sk, 0, []byte("m")); err == nil {
		t.Fatal("FN-DSA scheme signed with an Ed25519-leaf key")
	}
}

func TestSumSchemeSecretKeyFromBytes(t *testing.T) {
	s := Sum6FNDSA512
	sk, vk, err := s.KeyGen(leafTestSeed(0x21))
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
	if _, err := s.SecretKeyFromBytes(s.MaxPeriod(), sk.Data); err == nil {
		t.Fatal("out-of-range period accepted")
	}
	if _, err := s.SecretKeyFromBytes(0, sk.Data[1:]); err == nil {
		t.Fatal("short key accepted")
	}
}
