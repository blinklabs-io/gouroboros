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

// Package pqcrypto provides experimental post-quantum keys, signatures and
// VRF proofs carried in the CIP-0206 versioned object encoding:
//
//	object = version || algId || kind || body
//
// version is 0x01, algId is a big-endian uint16 and kind is one byte. The
// verifier always reads the scheme from algId, never from a field's length.
//
// Identifiers 0x0001 to 0x0004 are the ones CIP-0206 assigns. Identifiers
// from 0xF000 are local to this package and carry no meaning outside it.
package pqcrypto

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Version is the only supported object encoding version.
const Version byte = 0x01

// HeaderSize is the size of the version, algId and kind header.
const HeaderSize = 4

// AlgID identifies a scheme and parameter set.
type AlgID uint16

const (
	// AlgMLDSA44 is ML-DSA-44 (FIPS 204), assigned by CIP-0206.
	AlgMLDSA44 AlgID = 0x0001
	// AlgMLDSA65 is ML-DSA-65 (FIPS 204), assigned by CIP-0206.
	AlgMLDSA65 AlgID = 0x0002
	// AlgMLDSA87 is ML-DSA-87 (FIPS 204), assigned by CIP-0206.
	AlgMLDSA87 AlgID = 0x0003
	// AlgSLHDSASHA2128s is SLH-DSA-SHA2-128s (FIPS 205), assigned by
	// CIP-0206.
	AlgSLHDSASHA2128s AlgID = 0x0004
	// AlgFNDSA512 is FN-DSA-512 as implemented by go-fn-dsa, which tracks
	// the unpublished FIPS 206 draft. Local identifier.
	AlgFNDSA512 AlgID = 0xF001
	// AlgSum6KESFNDSA512 is Sum6KES over an FN-DSA-512 leaf. Local
	// identifier.
	AlgSum6KESFNDSA512 AlgID = 0xF101
	// AlgHashedCompactSum6KESFNDSA512 is the hashed compact Sum6KES over an
	// FN-DSA-512 leaf: the signature carries the signing leaf's key and one
	// 32-byte hash per tree level, and the root verification key is 32 bytes
	// as for AlgSum6KESFNDSA512. Local identifier.
	AlgHashedCompactSum6KESFNDSA512 AlgID = 0xF102
	// AlgSum6KESMLDSA44 is Sum6KES over an ML-DSA-44 leaf. Local
	// identifier.
	AlgSum6KESMLDSA44 AlgID = 0xF103
	// AlgHashedCompactSum6KESMLDSA44 is the hashed compact Sum6KES over an
	// ML-DSA-44 leaf, laid out as AlgHashedCompactSum6KESFNDSA512 is. Local
	// identifier.
	AlgHashedCompactSum6KESMLDSA44 AlgID = 0xF104
	// AlgLaV128FS is the LaV lattice VRF at its 128-bit parameter set, with
	// inner challenges derived from the transcript (Lav128FS v1). Local
	// identifier. It replaces the 0xF201 identifier of an earlier prototype,
	// which is no longer accepted.
	AlgLaV128FS AlgID = 0xF202
	// AlgFNDSA512VoteList is a Leios certificate body for networks that
	// vote with FN-DSA-512: the individual vote signatures of the signers,
	// in voter order. It is a signature object that no other protocol
	// accepts, and its body layout belongs to the certificate verifier.
	AlgFNDSA512VoteList AlgID = 0xF301
)

// Kind says what an object's body holds.
type Kind byte

const (
	// KindPublicKey is a verification key.
	KindPublicKey Kind = 0x01
	// KindSignature is a signature.
	KindSignature Kind = 0x02
	// KindVRFProof is a VRF proof. CIP-0206 defines only kinds 0x01 and
	// 0x02; this kind is valid only for local VRF identifiers.
	KindVRFProof Kind = 0x03
)

// ErrMalformed is wrapped by every error that rejects an object's encoding,
// as distinct from a well-formed signature that does not verify.
var ErrMalformed = errors.New("pqcrypto: malformed object")

// Object is a decoded versioned object.
type Object struct {
	Alg  AlgID
	Kind Kind
	Body []byte
}

type bodySize struct{ min, max int }

type algSpec struct {
	name  string
	kinds map[Kind]bodySize
}

func exact(n int) bodySize { return bodySize{n, n} }

var algSpecs = map[AlgID]algSpec{
	AlgMLDSA44: {"ML-DSA-44", map[Kind]bodySize{
		KindPublicKey: exact(1312), KindSignature: exact(2420),
	}},
	AlgMLDSA65: {"ML-DSA-65", map[Kind]bodySize{
		KindPublicKey: exact(1952), KindSignature: exact(3309),
	}},
	AlgMLDSA87: {"ML-DSA-87", map[Kind]bodySize{
		KindPublicKey: exact(2592), KindSignature: exact(4627),
	}},
	AlgSLHDSASHA2128s: {"SLH-DSA-SHA2-128s", map[Kind]bodySize{
		KindPublicKey: exact(32), KindSignature: exact(7856),
	}},
	AlgFNDSA512: {"FN-DSA-512", map[Kind]bodySize{
		KindPublicKey: exact(897), KindSignature: exact(666),
	}},
	AlgSum6KESFNDSA512: {"Sum6KES-FN-DSA-512", map[Kind]bodySize{
		KindPublicKey: exact(32), KindSignature: exact(2780),
	}},
	AlgHashedCompactSum6KESFNDSA512: {"HashedCompactSum6KES-FN-DSA-512", map[Kind]bodySize{
		// Leaf signature 666, leaf key 897 and six 32-byte hashes.
		KindPublicKey: exact(32), KindSignature: exact(1755),
	}},
	AlgSum6KESMLDSA44: {"Sum6KES-ML-DSA-44", map[Kind]bodySize{
		KindPublicKey: exact(32), KindSignature: exact(5364),
	}},
	AlgHashedCompactSum6KESMLDSA44: {"HashedCompactSum6KES-ML-DSA-44", map[Kind]bodySize{
		// Leaf signature 2420, leaf key 1312 and six 32-byte hashes.
		KindPublicKey: exact(32), KindSignature: exact(3924),
	}},
	// A vote list holds one FN-DSA-512 signature per signer. The bound
	// only limits allocation: the verifier enforces the layout.
	AlgFNDSA512VoteList: {"FN-DSA-512-VoteList", map[Kind]bodySize{
		KindSignature: {1, 2 << 20},
	}},
	// Lav128FS proofs vary in length, about 14 KB. The bound only limits
	// allocation: ParseProof enforces the canonical encoding.
	AlgLaV128FS: {"LaV-128-FS", map[Kind]bodySize{
		KindPublicKey: exact(6144), KindVRFProof: {1, 24 * 1024},
	}},
}

// String returns the scheme name, or a hex form for an unknown identifier.
func (a AlgID) String() string {
	if s, ok := algSpecs[a]; ok {
		return s.name
	}
	return fmt.Sprintf("AlgID(0x%04x)", uint16(a))
}

func checkBody(alg AlgID, kind Kind, n int) error {
	spec, ok := algSpecs[alg]
	if !ok {
		return fmt.Errorf("%w: unsupported identifier 0x%04x", ErrMalformed, uint16(alg))
	}
	size, ok := spec.kinds[kind]
	if !ok {
		return fmt.Errorf("%w: kind 0x%02x is not valid for %s", ErrMalformed, byte(kind), spec.name)
	}
	if n < size.min || n > size.max {
		if size.min == size.max {
			return fmt.Errorf("%w: %s body is %d bytes, want %d", ErrMalformed, spec.name, n, size.min)
		}
		return fmt.Errorf("%w: %s body is %d bytes, want %d to %d", ErrMalformed, spec.name, n, size.min, size.max)
	}
	return nil
}

// Encode builds a versioned object. It rejects a body whose length does not
// match the scheme.
func Encode(alg AlgID, kind Kind, body []byte) ([]byte, error) {
	if err := checkBody(alg, kind, len(body)); err != nil {
		return nil, err
	}
	out := make([]byte, HeaderSize+len(body))
	out[0] = Version
	binary.BigEndian.PutUint16(out[1:3], uint16(alg))
	out[3] = byte(kind)
	copy(out[HeaderSize:], body)
	return out, nil
}

// Decode parses and validates a versioned object. The returned body aliases
// b.
func Decode(b []byte) (Object, error) {
	if len(b) < HeaderSize {
		return Object{}, fmt.Errorf("%w: %d bytes is shorter than the header", ErrMalformed, len(b))
	}
	if b[0] != Version {
		return Object{}, fmt.Errorf("%w: unsupported version 0x%02x", ErrMalformed, b[0])
	}
	obj := Object{
		Alg:  AlgID(binary.BigEndian.Uint16(b[1:3])),
		Kind: Kind(b[3]),
		Body: b[HeaderSize:],
	}
	if err := checkBody(obj.Alg, obj.Kind, len(obj.Body)); err != nil {
		return Object{}, err
	}
	return obj, nil
}

// DecodeAs decodes b and requires the given kind.
func DecodeAs(b []byte, kind Kind) (Object, error) {
	obj, err := Decode(b)
	if err != nil {
		return Object{}, err
	}
	if obj.Kind != kind {
		return Object{}, fmt.Errorf("%w: kind 0x%02x, want 0x%02x", ErrMalformed, byte(obj.Kind), byte(kind))
	}
	return obj, nil
}
