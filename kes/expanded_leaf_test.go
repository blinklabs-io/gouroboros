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
	"testing"
)

// countingLeaf is an Ed25519 leaf that expands its keys and counts every
// derivation from a seed, so a test can see whether signing re-derives.
type countingLeaf struct {
	derivations *int
}

func (countingLeaf) Name() string             { return "counting-Ed25519" }
func (countingLeaf) VerificationKeySize() int { return ed25519.PublicKeySize }
func (countingLeaf) SignatureSize() int       { return ed25519.SignatureSize }

func (l countingLeaf) PublicKey(seed []byte) ([]byte, error) {
	return Ed25519Leaf.PublicKey(seed)
}

func (l countingLeaf) Sign(seed, msg []byte) ([]byte, error) {
	*l.derivations++
	return Ed25519Leaf.Sign(seed, msg)
}

func (l countingLeaf) Verify(vk, msg, sig []byte) bool {
	return Ed25519Leaf.Verify(vk, msg, sig)
}

func (l countingLeaf) ExpandKey(seed []byte) ([]byte, []byte, error) {
	*l.derivations++
	sk := ed25519.NewKeyFromSeed(seed)
	return sk, bytes.Clone(sk[ed25519.SeedSize:]), nil
}

func (countingLeaf) SignExpanded(sk, msg []byte) ([]byte, error) {
	return ed25519.Sign(ed25519.PrivateKey(sk), msg), nil
}

func countingSchemes(derivations *int) map[string]SumScheme {
	leaf := countingLeaf{derivations: derivations}
	return map[string]SumScheme{
		"plain":  {Depth: 3, Leaf: leaf},
		"hashed": {Depth: 3, Leaf: leaf, HashedLeaves: true},
	}
}

func TestSumSchemeSignUsesExpandedLeafKey(t *testing.T) {
	var derivations int
	for name, s := range countingSchemes(&derivations) {
		t.Run(name, func(t *testing.T) {
			seed := bytes.Repeat([]byte{0x42}, kesSeedSize)
			sk, vk, err := s.KeyGen(seed)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := s.SecretKeyFromBytes(0, sk.Data)
			if err != nil {
				t.Fatal(err)
			}
			for period := range s.MaxPeriod() {
				for _, k := range []*SumSecretKey{sk, loaded} {
					before := derivations
					msg := []byte{byte(period), 0x01}
					sig, err := s.Sign(k, period, msg)
					if err != nil {
						t.Fatalf("period %d: %v", period, err)
					}
					if derivations != before {
						t.Fatalf(
							"period %d: signing derived the leaf key %d times",
							period, derivations-before,
						)
					}
					if !s.Verify(vk, period, msg, sig) {
						t.Fatalf("period %d: signature does not verify", period)
					}
				}
				if period+1 == s.MaxPeriod() {
					break
				}
				if sk, err = s.Update(sk); err != nil {
					t.Fatal(err)
				}
				if loaded, err = s.Update(loaded); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestSumSchemeUpdateDerivesLeafKeyOnce(t *testing.T) {
	var derivations int
	for name, s := range countingSchemes(&derivations) {
		t.Run(name, func(t *testing.T) {
			seed := bytes.Repeat([]byte{0x24}, kesSeedSize)
			before := derivations
			sk, _, err := s.KeyGen(seed)
			if err != nil {
				t.Fatal(err)
			}
			if got := derivations - before; got != 1 {
				t.Fatalf("KeyGen expanded %d leaf keys, want 1", got)
			}
			for period := uint64(0); period+1 < s.MaxPeriod(); period++ {
				before = derivations
				if sk, err = s.Update(sk); err != nil {
					t.Fatal(err)
				}
				if got := derivations - before; got != 1 {
					t.Fatalf(
						"update from period %d expanded %d leaf keys, want 1",
						period, got,
					)
				}
			}
		})
	}
}

func TestSumSecretKeyZeroizeWipesExpandedLeafKey(t *testing.T) {
	s := HashedCompactSum6FNDSA512
	s.Depth = 1
	sk, _, err := s.KeyGen(bytes.Repeat([]byte{0x07}, kesSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	leafSK := sk.leafSK
	if len(leafSK) == 0 || len(sk.leafVK) == 0 {
		t.Fatal("KeyGen left no expanded FN-DSA leaf key")
	}
	evolved, err := s.Update(sk)
	if err != nil {
		t.Fatal(err)
	}
	if sk.leafSK != nil || sk.leafVK != nil {
		t.Fatal("the spent key still holds its expanded leaf key")
	}
	if !bytes.Equal(leafSK, make([]byte, len(leafSK))) {
		t.Fatal("the spent expanded leaf key was not wiped")
	}
	if bytes.Equal(evolved.leafVK, make([]byte, len(evolved.leafVK))) {
		t.Fatal("the evolved key has no expanded leaf key")
	}
	evolved.Zeroize()
	if evolved.leafSK != nil || evolved.leafVK != nil {
		t.Fatal("Zeroize kept the expanded leaf key")
	}
}

func TestSumSecretKeyCloneIsIndependent(t *testing.T) {
	var derivations int
	for name, s := range countingSchemes(&derivations) {
		t.Run(name, func(t *testing.T) {
			sk, vk, err := s.KeyGen(bytes.Repeat([]byte{0x31}, kesSeedSize))
			if err != nil {
				t.Fatal(err)
			}
			clone := sk.Clone()
			if _, err := s.Update(sk); err != nil {
				t.Fatal(err)
			}
			before := derivations
			msg := []byte("clone")
			sig, err := s.Sign(clone, 0, msg)
			if err != nil {
				t.Fatal(err)
			}
			if derivations != before {
				t.Fatal("the clone re-derived its leaf key to sign")
			}
			if !s.Verify(vk, 0, msg, sig) {
				t.Fatal("the clone's signature does not verify")
			}
		})
	}
}

func TestFNDSASumSchemesSignAcrossEvolutions(t *testing.T) {
	for _, s := range []SumScheme{Sum6FNDSA512, HashedCompactSum6FNDSA512} {
		s.Depth = 2
		sk, vk, err := s.KeyGen(bytes.Repeat([]byte{0x5c}, kesSeedSize))
		if err != nil {
			t.Fatal(err)
		}
		for period := range s.MaxPeriod() {
			msg := []byte{byte(period)}
			sig, err := s.Sign(sk, period, msg)
			if err != nil {
				t.Fatal(err)
			}
			if !s.Verify(vk, period, msg, sig) {
				t.Fatalf("hashed=%v period %d: signature does not verify",
					s.HashedLeaves, period)
			}
			if period+1 < s.MaxPeriod() {
				if sk, err = s.Update(sk); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
