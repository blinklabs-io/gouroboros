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
	"crypto/mldsa"
	"fmt"

	"github.com/blinklabs-io/gouroboros/kes"
	"github.com/cloudflare/circl/sign/slhdsa"
)

// SignatureScheme is a stateless post-quantum signature scheme whose keys
// derive deterministically from a seed. Signing and verification use the pure
// variant with an empty context string, as CIP-0206 specifies.
type SignatureScheme interface {
	// Alg returns the scheme identifier.
	Alg() AlgID
	// SeedSize is the seed length PublicKey and Sign accept.
	SeedSize() int
	// PublicKey derives the raw verification key from a seed.
	PublicKey(seed []byte) ([]byte, error)
	// Sign signs msg with the key derived from seed and returns the raw
	// signature.
	Sign(seed, msg []byte) ([]byte, error)
	// Verify reports whether sig is a valid raw signature of msg under the
	// raw verification key pk.
	Verify(pk, msg, sig []byte) bool
}

var signatureSchemes = map[AlgID]SignatureScheme{
	AlgMLDSA44:        mldsaScheme{AlgMLDSA44, mldsa.MLDSA44()},
	AlgMLDSA65:        mldsaScheme{AlgMLDSA65, mldsa.MLDSA65()},
	AlgMLDSA87:        mldsaScheme{AlgMLDSA87, mldsa.MLDSA87()},
	AlgSLHDSASHA2128s: slhdsaScheme{AlgSLHDSASHA2128s, slhdsa.SHA2_128s},
	AlgFNDSA512:       fndsaScheme{},
}

// Scheme returns the signature scheme for an identifier.
func Scheme(alg AlgID) (SignatureScheme, error) {
	s, ok := signatureSchemes[alg]
	if !ok {
		return nil, fmt.Errorf("%w: %s is not a signature scheme", ErrMalformed, alg)
	}
	return s, nil
}

// PublicKeyObject derives the verification key for seed and returns it as a
// versioned object.
func PublicKeyObject(alg AlgID, seed []byte) ([]byte, error) {
	s, err := Scheme(alg)
	if err != nil {
		return nil, err
	}
	pk, err := s.PublicKey(seed)
	if err != nil {
		return nil, err
	}
	return Encode(alg, KindPublicKey, pk)
}

// SignObject signs msg and returns the signature as a versioned object.
func SignObject(alg AlgID, seed, msg []byte) ([]byte, error) {
	s, err := Scheme(alg)
	if err != nil {
		return nil, err
	}
	sig, err := s.Sign(seed, msg)
	if err != nil {
		return nil, err
	}
	return Encode(alg, KindSignature, sig)
}

// VerifyObject verifies a signature object against a public key object. It
// returns an error wrapping ErrMalformed when either object is malformed, the
// kinds are wrong, or the identifiers differ, and false with a nil error for a
// well-formed signature that does not verify.
func VerifyObject(pkObj, msg, sigObj []byte) (bool, error) {
	pk, err := DecodeAs(pkObj, KindPublicKey)
	if err != nil {
		return false, err
	}
	sig, err := DecodeAs(sigObj, KindSignature)
	if err != nil {
		return false, err
	}
	if pk.Alg != sig.Alg {
		return false, fmt.Errorf("%w: key is %s, signature is %s", ErrMalformed, pk.Alg, sig.Alg)
	}
	s, err := Scheme(pk.Alg)
	if err != nil {
		return false, err
	}
	return s.Verify(pk.Body, msg, sig.Body), nil
}

func checkSeed(s SignatureScheme, seed []byte) error {
	if len(seed) != s.SeedSize() {
		return fmt.Errorf("pqcrypto: %s seed must be %d bytes, got %d", s.Alg(), s.SeedSize(), len(seed))
	}
	return nil
}

type mldsaScheme struct {
	alg    AlgID
	params mldsa.Parameters
}

func (s mldsaScheme) Alg() AlgID    { return s.alg }
func (s mldsaScheme) SeedSize() int { return mldsa.PrivateKeySize }

func (s mldsaScheme) key(seed []byte) (*mldsa.PrivateKey, error) {
	if err := checkSeed(s, seed); err != nil {
		return nil, err
	}
	return mldsa.NewPrivateKey(s.params, seed)
}

func (s mldsaScheme) PublicKey(seed []byte) ([]byte, error) {
	sk, err := s.key(seed)
	if err != nil {
		return nil, err
	}
	return sk.PublicKey().Bytes(), nil
}

func (s mldsaScheme) Sign(seed, msg []byte) ([]byte, error) {
	sk, err := s.key(seed)
	if err != nil {
		return nil, err
	}
	return sk.Sign(nil, msg, nil)
}

func (s mldsaScheme) Verify(pk, msg, sig []byte) bool {
	key, err := mldsa.NewPublicKey(s.params, pk)
	if err != nil {
		return false
	}
	return mldsa.Verify(key, msg, sig, nil) == nil
}

type slhdsaScheme struct {
	alg AlgID
	id  slhdsa.ID
}

func (s slhdsaScheme) Alg() AlgID { return s.alg }

// SeedSize is three n-byte values: SK.seed, SK.prf and PK.seed, read in that
// order by FIPS 205 key generation.
func (s slhdsaScheme) SeedSize() int { return 48 }

func (s slhdsaScheme) key(seed []byte) (slhdsa.PublicKey, slhdsa.PrivateKey, error) {
	if err := checkSeed(s, seed); err != nil {
		return slhdsa.PublicKey{}, slhdsa.PrivateKey{}, err
	}
	return slhdsa.GenerateKey(bytes.NewReader(seed), s.id)
}

func (s slhdsaScheme) PublicKey(seed []byte) ([]byte, error) {
	pk, _, err := s.key(seed)
	if err != nil {
		return nil, err
	}
	return pk.MarshalBinary()
}

func (s slhdsaScheme) Sign(seed, msg []byte) ([]byte, error) {
	_, sk, err := s.key(seed)
	if err != nil {
		return nil, err
	}
	return slhdsa.SignDeterministic(&sk, slhdsa.NewMessage(msg), nil)
}

func (s slhdsaScheme) Verify(pk, msg, sig []byte) bool {
	key := slhdsa.PublicKey{ID: s.id}
	if key.UnmarshalBinary(pk) != nil {
		return false
	}
	return slhdsa.Verify(&key, slhdsa.NewMessage(msg), sig, nil)
}

// fndsaScheme reuses the KES leaf so that a cold key and a KES leaf derive
// keys the same way.
type fndsaScheme struct{}

func (fndsaScheme) Alg() AlgID    { return AlgFNDSA512 }
func (fndsaScheme) SeedSize() int { return 32 }

func (s fndsaScheme) PublicKey(seed []byte) ([]byte, error) {
	if err := checkSeed(s, seed); err != nil {
		return nil, err
	}
	return kes.FNDSA512Leaf.PublicKey(seed)
}

func (s fndsaScheme) Sign(seed, msg []byte) ([]byte, error) {
	if err := checkSeed(s, seed); err != nil {
		return nil, err
	}
	return kes.FNDSA512Leaf.Sign(seed, msg)
}

func (fndsaScheme) Verify(pk, msg, sig []byte) bool {
	return kes.FNDSA512Leaf.Verify(pk, msg, sig)
}
