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
	"bytes"
	"crypto/ed25519"
	"testing"

	"github.com/blinklabs-io/gouroboros/kes"
	"github.com/cloudflare/circl/sign/ed448"
)

var benchMsg = bytes.Repeat([]byte{0x33}, 32)

func BenchmarkSignatureSchemes(b *testing.B) {
	for _, alg := range []AlgID{AlgMLDSA44, AlgSLHDSASHA2128s, AlgFNDSA512} {
		s, _ := Scheme(alg)
		seed := bytes.Repeat([]byte{1}, s.SeedSize())
		pk, _ := s.PublicKey(seed)
		sig, _ := s.Sign(seed, benchMsg)
		b.Run(alg.String()+"/KeyGen", func(b *testing.B) {
			for b.Loop() {
				if _, err := s.PublicKey(seed); err != nil {
					b.Fatal(err)
				}
			}
			reportSizes(b, len(pk), len(sig))
		})
		b.Run(alg.String()+"/Sign", func(b *testing.B) {
			for b.Loop() {
				if _, err := s.Sign(seed, benchMsg); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(alg.String()+"/Verify", func(b *testing.B) {
			for b.Loop() {
				if !s.Verify(pk, benchMsg, sig) {
					b.Fatal("verify failed")
				}
			}
		})
	}
}

// reportSizes records raw key and signature sizes, so one benchmark run
// yields the whole cost table.
func reportSizes(b *testing.B, pk, sig int) {
	b.ReportMetric(float64(pk), "pk-bytes")
	b.ReportMetric(float64(sig), "sig-bytes")
}

// BenchmarkClassicalSignatures measures Ed25519, today's Cardano signature,
// and Ed448, the stronger classical curve, for comparison with the
// post-quantum schemes. Neither resists a quantum adversary.
func BenchmarkClassicalSignatures(b *testing.B) {
	b.Run("Ed25519", func(b *testing.B) {
		seed := bytes.Repeat([]byte{1}, ed25519.SeedSize)
		sk := ed25519.NewKeyFromSeed(seed)
		pk := sk.Public().(ed25519.PublicKey)
		sig := ed25519.Sign(sk, benchMsg)
		b.Run("KeyGen", func(b *testing.B) {
			for b.Loop() {
				ed25519.NewKeyFromSeed(seed)
			}
			reportSizes(b, len(pk), len(sig))
		})
		b.Run("Sign", func(b *testing.B) {
			for b.Loop() {
				ed25519.Sign(sk, benchMsg)
			}
		})
		b.Run("Verify", func(b *testing.B) {
			for b.Loop() {
				if !ed25519.Verify(pk, benchMsg, sig) {
					b.Fatal("verify failed")
				}
			}
		})
	})
	b.Run("Ed448", func(b *testing.B) {
		seed := bytes.Repeat([]byte{1}, ed448.SeedSize)
		sk := ed448.NewKeyFromSeed(seed)
		pk := sk.Public().(ed448.PublicKey)
		sig := ed448.Sign(sk, benchMsg, "")
		b.Run("KeyGen", func(b *testing.B) {
			for b.Loop() {
				ed448.NewKeyFromSeed(seed)
			}
			reportSizes(b, len(pk), len(sig))
		})
		b.Run("Sign", func(b *testing.B) {
			for b.Loop() {
				ed448.Sign(sk, benchMsg, "")
			}
		})
		b.Run("Verify", func(b *testing.B) {
			for b.Loop() {
				if !ed448.Verify(pk, benchMsg, sig, "") {
					b.Fatal("verify failed")
				}
			}
		})
	})
}

// classicalSigner is the classical half of a hybrid signature.
type classicalSigner struct {
	name   string
	pk     []byte
	sign   func(msg []byte) []byte
	verify func(msg, sig []byte) bool
}

func classicalSigners() []classicalSigner {
	edSk := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize))
	edPk := edSk.Public().(ed25519.PublicKey)
	ed448Sk := ed448.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed448.SeedSize))
	ed448Pk := ed448Sk.Public().(ed448.PublicKey)
	return []classicalSigner{
		{
			name:   "Ed25519",
			pk:     edPk,
			sign:   func(msg []byte) []byte { return ed25519.Sign(edSk, msg) },
			verify: func(msg, sig []byte) bool { return ed25519.Verify(edPk, msg, sig) },
		},
		{
			name:   "Ed448",
			pk:     ed448Pk,
			sign:   func(msg []byte) []byte { return ed448.Sign(ed448Sk, msg, "") },
			verify: func(msg, sig []byte) bool { return ed448.Verify(ed448Pk, msg, sig, "") },
		},
	}
}

// BenchmarkHybridSignatures measures a classical signature paired with a
// post-quantum one over the same message, accepted only if both verify:
// signing and verifying cost the sum of the two, and the key and signature
// are the two concatenated.
func BenchmarkHybridSignatures(b *testing.B) {
	for _, c := range classicalSigners() {
		for _, alg := range []AlgID{AlgMLDSA44, AlgFNDSA512, AlgSLHDSASHA2128s} {
			s, _ := Scheme(alg)
			seed := bytes.Repeat([]byte{1}, s.SeedSize())
			pk, _ := s.PublicKey(seed)
			pqSig, _ := s.Sign(seed, benchMsg)
			classicalSig := c.sign(benchMsg)
			name := c.name + "+" + alg.String()
			b.Run(name+"/Sign", func(b *testing.B) {
				for b.Loop() {
					c.sign(benchMsg)
					if _, err := s.Sign(seed, benchMsg); err != nil {
						b.Fatal(err)
					}
				}
				reportSizes(b, len(c.pk)+len(pk), len(classicalSig)+len(pqSig))
			})
			b.Run(name+"/Verify", func(b *testing.B) {
				for b.Loop() {
					if !c.verify(benchMsg, classicalSig) || !s.Verify(pk, benchMsg, pqSig) {
						b.Fatal("verify failed")
					}
				}
			})
		}
	}
}

func BenchmarkSum6KESFNDSA512(b *testing.B) {
	benchmarkKES(b, kes.Sum6FNDSA512)
}

// BenchmarkHashedCompactSum6KESFNDSA512 measures the hashed compact variant,
// whose signature carries one leaf key and six sibling hashes.
func BenchmarkHashedCompactSum6KESFNDSA512(b *testing.B) {
	benchmarkKES(b, kes.HashedCompactSum6FNDSA512)
}

func benchmarkKES(b *testing.B, s kes.SumScheme) {
	seed := bytes.Repeat([]byte{2}, 32)
	sk, vk, _ := s.KeyGen(seed)
	sig, _ := s.Sign(sk, 0, benchMsg)
	b.Run("KeyGen", func(b *testing.B) {
		for b.Loop() {
			if _, _, err := s.KeyGen(seed); err != nil {
				b.Fatal(err)
			}
		}
		reportSizes(b, len(vk), len(sig))
	})
	b.Run("Sign", func(b *testing.B) {
		for b.Loop() {
			if _, err := s.Sign(sk, 0, benchMsg); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Verify", func(b *testing.B) {
		for b.Loop() {
			if !s.Verify(vk, 0, benchMsg, sig) {
				b.Fatal("verify failed")
			}
		}
	})
	// Loading a stored key derives the active leaf's expanded key once.
	b.Run("Load", func(b *testing.B) {
		for b.Loop() {
			if _, err := s.SecretKeyFromBytes(sk.Period, sk.Data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Update0", func(b *testing.B) {
		benchmarkKESUpdateFrom(b, s, seed, 0)
	})
	// The update at period 31 regenerates the whole right half of the tree.
	b.Run("Update31", func(b *testing.B) {
		benchmarkKESUpdateFrom(b, s, seed, 31)
	})
}

// benchmarkKESUpdateFrom measures one key evolution from the given period,
// restoring the key before each iteration so every step starts there.
func benchmarkKESUpdateFrom(
	b *testing.B,
	s kes.SumScheme,
	seed []byte,
	period int,
) {
	base, _, _ := s.KeyGen(seed)
	for range period {
		base, _ = s.Update(base)
	}
	for b.Loop() {
		b.StopTimer()
		k := base.Clone()
		b.StartTimer()
		if _, err := s.Update(k); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLaV(b *testing.B) {
	params := NewVRFParams([VRFSeedSize]byte{9})
	var seed [VRFSeedSize]byte
	pk, _ := params.PublicKeyObject(seed)
	out, proof, _ := params.Prove(seed, benchMsg)
	b.Run("Prove", func(b *testing.B) {
		for b.Loop() {
			if _, _, err := params.Prove(seed, benchMsg); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Verify", func(b *testing.B) {
		for b.Loop() {
			if ok, err := params.Verify(pk, benchMsg, out, proof); !ok || err != nil {
				b.Fatal("verify failed")
			}
		}
	})
}
