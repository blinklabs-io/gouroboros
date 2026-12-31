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
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/blinklabs-io/gouroboros/kes"
)

type cip206Vectors struct {
	Encoding []struct {
		Description string `json:"description"`
		AlgID       uint16 `json:"algId"`
		Kind        byte   `json:"kind"`
		BodyLength  int    `json:"bodyLength"`
		Object      string `json:"object"`
	} `json:"encoding"`
	Verification []struct {
		Description string          `json:"description"`
		Builtin     string          `json:"builtin"`
		PublicKey   string          `json:"publicKey"`
		Message     string          `json:"message"`
		Signature   string          `json:"signature"`
		Expected    json.RawMessage `json:"expected"`
	} `json:"verification"`
	Rejection []struct {
		Description string `json:"description"`
		Object      string `json:"object"`
	} `json:"rejection"`
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func loadCIP206(t *testing.T) cip206Vectors {
	t.Helper()
	data, err := os.ReadFile("testdata/cip0206-test-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v cip206Vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Encoding) == 0 || len(v.Verification) == 0 || len(v.Rejection) == 0 {
		t.Fatal("CIP-0206 vector file has an empty group")
	}
	return v
}

func TestCIP206Encoding(t *testing.T) {
	for _, tc := range loadCIP206(t).Encoding {
		t.Run(tc.Description, func(t *testing.T) {
			raw := unhex(t, tc.Object)
			obj, err := Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			if uint16(obj.Alg) != tc.AlgID || byte(obj.Kind) != tc.Kind || len(obj.Body) != tc.BodyLength {
				t.Fatalf("decoded %s kind %d len %d", obj.Alg, obj.Kind, len(obj.Body))
			}
			again, err := Encode(obj.Alg, obj.Kind, obj.Body)
			if err != nil || !bytes.Equal(again, raw) {
				t.Fatalf("re-encoding differs: %v", err)
			}
		})
	}
}

// builtinFamily applies CIP-0206's split into one builtin per family: an
// object of the other family is a failure, not false.
func builtinFamily(builtin string, alg AlgID) bool {
	switch builtin {
	case "verifyMlDsaSignature":
		return alg == AlgMLDSA44 || alg == AlgMLDSA65 || alg == AlgMLDSA87
	case "verifySlhDsaSignature":
		return alg == AlgSLHDSASHA2128s
	}
	return false
}

func TestCIP206Verification(t *testing.T) {
	for _, tc := range loadCIP206(t).Verification {
		t.Run(tc.Description, func(t *testing.T) {
			pk := unhex(t, tc.PublicKey)
			msg := unhex(t, tc.Message)
			sig := unhex(t, tc.Signature)
			ok, err := VerifyObject(pk, msg, sig)
			if err == nil {
				obj, _ := Decode(pk)
				if !builtinFamily(tc.Builtin, obj.Alg) {
					err = ErrMalformed
				}
			}
			switch string(tc.Expected) {
			case `"failure"`:
				if !errors.Is(err, ErrMalformed) {
					t.Fatalf("want failure, got %v, %v", ok, err)
				}
			case "true", "false":
				if err != nil {
					t.Fatal(err)
				}
				if want := string(tc.Expected) == "true"; ok != want {
					t.Fatalf("got %v, want %v", ok, want)
				}
			default:
				t.Fatalf("unknown expectation %s", tc.Expected)
			}
		})
	}
}

func TestCIP206Rejection(t *testing.T) {
	for _, tc := range loadCIP206(t).Rejection {
		t.Run(tc.Description, func(t *testing.T) {
			if _, err := Decode(unhex(t, tc.Object)); !errors.Is(err, ErrMalformed) {
				t.Fatalf("want ErrMalformed, got %v", err)
			}
		})
	}
}

func TestSignatureSchemesRoundTrip(t *testing.T) {
	msg := []byte("transaction body hash")
	for _, alg := range []AlgID{AlgMLDSA44, AlgSLHDSASHA2128s, AlgFNDSA512} {
		t.Run(alg.String(), func(t *testing.T) {
			s, err := Scheme(alg)
			if err != nil {
				t.Fatal(err)
			}
			seed := bytes.Repeat([]byte{0x5a}, s.SeedSize())
			pk, err := PublicKeyObject(alg, seed)
			if err != nil {
				t.Fatal(err)
			}
			pk2, err := PublicKeyObject(alg, seed)
			if err != nil || !bytes.Equal(pk, pk2) {
				t.Fatal("key derivation is not deterministic")
			}
			sig, err := SignObject(alg, seed, msg)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := VerifyObject(pk, msg, sig); !ok || err != nil {
				t.Fatalf("valid signature: %v, %v", ok, err)
			}
			if ok, err := VerifyObject(pk, []byte("other"), sig); ok || err != nil {
				t.Fatalf("other message: %v, %v", ok, err)
			}
			flipped := bytes.Clone(sig)
			flipped[len(flipped)-1] ^= 0x01
			if ok, _ := VerifyObject(pk, msg, flipped); ok {
				t.Fatal("tampered signature verifies")
			}
			otherSeed := bytes.Repeat([]byte{0xa5}, s.SeedSize())
			otherPk, err := PublicKeyObject(alg, otherSeed)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := VerifyObject(otherPk, msg, sig); ok || err != nil {
				t.Fatalf("other key: %v, %v", ok, err)
			}
			if _, err := VerifyObject(sig, msg, sig); !errors.Is(err, ErrMalformed) {
				t.Fatalf("signature as key: %v", err)
			}
			if _, err := s.Sign(seed[1:], msg); err == nil {
				t.Fatal("short seed accepted")
			}
		})
	}
}

func TestVerifyObjectRejectsMixedSchemes(t *testing.T) {
	pk, err := PublicKeyObject(AlgFNDSA512, bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := SignObject(AlgMLDSA44, bytes.Repeat([]byte{1}, 32), []byte("m"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyObject(pk, []byte("m"), sig); !errors.Is(err, ErrMalformed) {
		t.Fatalf("want ErrMalformed, got %v", err)
	}
}

func TestKESObject(t *testing.T) {
	sk, vk, err := kes.Sum6FNDSA512.KeyGen(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("header body")
	sig, err := KESSignObject(sk, 0, msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sig) != HeaderSize+kes.Sum6FNDSA512.SignatureSize() {
		t.Fatalf("KES object is %d bytes", len(sig))
	}
	if ok, err := KESVerifyObject(vk, 0, msg, sig); !ok || err != nil {
		t.Fatalf("valid KES signature: %v, %v", ok, err)
	}
	if ok, err := KESVerifyObject(vk, 1, msg, sig); ok || err != nil {
		t.Fatalf("wrong period: %v, %v", ok, err)
	}
	fn, err := SignObject(AlgFNDSA512, bytes.Repeat([]byte{3}, 32), msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := KESVerifyObject(vk, 0, msg, fn); !errors.Is(err, ErrMalformed) {
		t.Fatalf("plain FN-DSA signature as KES: %v", err)
	}
}

func TestVRF(t *testing.T) {
	params := NewVRFParams([VRFSeedSize]byte{9})
	var seed, otherSeed [VRFSeedSize]byte
	seed[0], otherSeed[0] = 1, 2
	pk, err := params.PublicKeyObject(seed)
	if err != nil {
		t.Fatal(err)
	}
	otherPk, err := params.PublicKeyObject(otherSeed)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("epoch nonce || slot")
	out, proof, err := params.Prove(seed, msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != VRFOutputSize {
		t.Fatalf("output is %d bytes", len(out))
	}
	t.Logf("LaV key %d B, output %d B, proof object %d B", len(pk), len(out), len(proof))
	out2, proof2, err := params.Prove(seed, msg)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatal("VRF output is not deterministic")
	}
	if bytes.Equal(proof, proof2) {
		t.Fatal("VRF proofs repeat; proof randomness is not fresh")
	}
	if ok, err := params.Verify(pk, msg, out, proof); !ok || err != nil {
		t.Fatalf("valid proof: %v, %v", ok, err)
	}
	if ok, err := params.Verify(pk, msg, out, proof2); !ok || err != nil {
		t.Fatalf("second valid proof: %v, %v", ok, err)
	}
	if ok, err := params.Verify(pk, []byte("other"), out, proof); ok || err != nil {
		t.Fatalf("other message: %v, %v", ok, err)
	}
	if ok, err := params.Verify(otherPk, msg, out, proof); ok || err != nil {
		t.Fatalf("other key: %v, %v", ok, err)
	}
	otherOut, _, err := params.Prove(otherSeed, msg)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := params.Verify(pk, msg, otherOut, proof); ok || err != nil {
		t.Fatalf("other output: %v, %v", ok, err)
	}
	otherParams := NewVRFParams([VRFSeedSize]byte{10})
	if ok, _ := otherParams.Verify(pk, msg, out, proof); ok {
		t.Fatal("proof verifies under another public setup")
	}
	if _, err := params.Verify(proof, msg, out, proof); !errors.Is(err, ErrMalformed) {
		t.Fatalf("proof as key: %v", err)
	}
}

func TestFNDSA512VoteListObject(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte{0x07}, 3*(4+666))
	raw := append([]byte{Version, 0xF3, 0x01, byte(KindSignature)}, body...)
	obj, err := Decode(raw)
	if err != nil {
		t.Fatalf("decode vote list object: %v", err)
	}
	if obj.Alg != AlgID(0xF301) || !bytes.Equal(obj.Body, body) {
		t.Fatalf("decoded %v with %d body bytes", obj.Alg, len(obj.Body))
	}
	if !IsSignatureObject(raw) {
		t.Fatal("a vote list is not recognised as a signature object")
	}
	empty := []byte{Version, 0xF3, 0x01, byte(KindSignature)}
	if _, err := Decode(empty); !errors.Is(err, ErrMalformed) {
		t.Fatalf("empty vote list: %v", err)
	}
	pk := []byte{Version, 0xF3, 0x01, byte(KindPublicKey), 0x01}
	if _, err := Decode(pk); !errors.Is(err, ErrMalformed) {
		t.Fatalf("vote list public key: %v", err)
	}
}

func TestHashedCompactKESObject(t *testing.T) {
	t.Parallel()
	seed := bytes.Repeat([]byte{4}, 32)
	sk, vk, err := kes.HashedCompactSum6FNDSA512.KeyGen(seed)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("header body")
	sig, err := KESSignObject(sk, 0, msg)
	if err != nil {
		t.Fatal(err)
	}
	if want := HeaderSize + 1755; len(sig) != want {
		t.Fatalf("KES object is %d bytes, want %d", len(sig), want)
	}
	obj, err := DecodeAs(sig, KindSignature)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Alg != AlgHashedCompactSum6KESFNDSA512 {
		t.Fatalf("object names %s", obj.Alg)
	}
	if ok, err := KESVerifyObject(vk, 0, msg, sig); !ok || err != nil {
		t.Fatalf("valid signature: %v, %v", ok, err)
	}
	if ok, err := KESVerifyObject(vk, 1, msg, sig); ok || err != nil {
		t.Fatalf("wrong period: %v, %v", ok, err)
	}
	if ok, err := KESVerifyObject(vk, 0, []byte("other"), sig); ok || err != nil {
		t.Fatalf("wrong message: %v, %v", ok, err)
	}
	// The same seed under the plain scheme has another root key.
	_, plainVk, err := kes.Sum6FNDSA512.KeyGen(seed)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := KESVerifyObject(plainVk, 0, msg, sig); ok || err != nil {
		t.Fatalf("plain root key: %v, %v", ok, err)
	}
	if IsSignatureObject(sig) {
		t.Fatal("a KES signature counts as a plain signature object")
	}
}

func TestConfigKESAlgorithm(t *testing.T) {
	t.Parallel()
	var nilCfg *Config
	if got := nilCfg.KESAlgorithm(); got != AlgSum6KESFNDSA512 {
		t.Fatalf("nil config: %s", got)
	}
	if got := (&Config{Enabled: true}).KESAlgorithm(); got != AlgSum6KESFNDSA512 {
		t.Fatalf("default: %s", got)
	}
	cfg := &Config{Enabled: true, KES: AlgHashedCompactSum6KESFNDSA512}
	if got := cfg.KESAlgorithm(); got != AlgHashedCompactSum6KESFNDSA512 {
		t.Fatalf("hashed compact: %s", got)
	}
	if got := cfg.KESScheme(); got != kes.HashedCompactSum6FNDSA512 {
		t.Fatalf("scheme: %+v", got)
	}
	if got := (&Config{Enabled: true}).KESScheme(); got != kes.Sum6FNDSA512 {
		t.Fatalf("default scheme: %+v", got)
	}
}

func TestMLDSA44KESObject(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		alg    AlgID
		id     uint16
		scheme kes.SumScheme
	}{
		{"Sum6KES-ML-DSA-44", AlgSum6KESMLDSA44, 0xF103, kes.Sum6MLDSA44},
		{
			"HashedCompactSum6KES-ML-DSA-44", AlgHashedCompactSum6KESMLDSA44,
			0xF104, kes.HashedCompactSum6MLDSA44,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if uint16(tc.alg) != tc.id || tc.alg.String() != tc.name {
				t.Fatalf("alg %#04x %q", uint16(tc.alg), tc.alg)
			}
			if got, ok := KESSchemeOf(tc.alg); !ok || got != tc.scheme {
				t.Fatalf("KESSchemeOf: %v", ok)
			}
			// The size table holds the kes package's sizes.
			spec := algSpecs[tc.alg]
			if spec.kinds[KindPublicKey] != exact(32) ||
				spec.kinds[KindSignature] != exact(tc.scheme.SignatureSize()) {
				t.Fatalf("size table %+v, signature %d", spec, tc.scheme.SignatureSize())
			}
			sk, vk, err := tc.scheme.KeyGen(bytes.Repeat([]byte{5}, 32))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := KESAlgorithmOf(sk); err != nil || got != tc.alg {
				t.Fatalf("KESAlgorithmOf: %v, %v", got, err)
			}
			msg := []byte("header body")
			sig, err := KESSignObject(sk, 0, msg)
			if err != nil {
				t.Fatal(err)
			}
			if len(sig) != HeaderSize+tc.scheme.SignatureSize() {
				t.Fatalf("KES object is %d bytes", len(sig))
			}
			obj, err := DecodeAs(sig, KindSignature)
			if err != nil || obj.Alg != tc.alg {
				t.Fatalf("decode: %v, %v", obj.Alg, err)
			}
			if !IsKESSignatureObject(sig) || IsSignatureObject(sig) {
				t.Fatal("object classification")
			}
			if ok, err := KESVerifyObject(vk, 0, msg, sig); !ok || err != nil {
				t.Fatalf("valid signature: %v, %v", ok, err)
			}
			if ok, err := KESVerifyObject(vk, 1, msg, sig); ok || err != nil {
				t.Fatalf("wrong period: %v, %v", ok, err)
			}
			if ok, err := KESVerifyObject(vk, 0, []byte("other"), sig); ok || err != nil {
				t.Fatalf("wrong message: %v, %v", ok, err)
			}
			cfg := &Config{Enabled: true, KES: tc.alg}
			if cfg.KESScheme() != tc.scheme {
				t.Fatal("Config.KESScheme")
			}
		})
	}
}

func TestPlutusBuiltinsActive(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		cfg    *Config
		active bool
	}{
		{"nil", nil, false},
		{"switch unset", &Config{Enabled: true}, false},
		{"switch without post-quantum", &Config{PlutusBuiltins: true}, false},
		{"both", &Config{Enabled: true, PlutusBuiltins: true}, true},
	} {
		if got := tc.cfg.PlutusBuiltinsActive(); got != tc.active {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.active)
		}
	}
}
