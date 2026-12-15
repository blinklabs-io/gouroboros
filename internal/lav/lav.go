// Package lav is a vendored, modified copy of github.com/iqlusioninc/lav-go,
// a Go implementation of Lav128, the lattice-based VRF in Raymond K. Zhao's C
// reference (Esgin, Steinfeld, Liu, Ruj, CRYPTO 2023).
//
// Keys, public parameters and VRF outputs are byte-identical to upstream.
// Proofs differ: the inner LANES verifier challenges are derived from the
// transcript by Fiat-Shamir instead of being carried in the proof. See
// README.md in this directory.
//
// # Security
//
// This is experimental and unaudited. The binding and zero-knowledge claims of
// the reference profile have not been re-established for this transcript.
package lav

import (
	"bytes"
	"crypto/rand"
	"io"

	"github.com/blinklabs-io/gouroboros/internal/lav/internal/core"
)

const (
	// SeedSize is the length of each independent setup, key, or proof seed.
	SeedSize = core.SeedSize
	// OutputSize is the length of the canonical VRF output in bytes.
	OutputSize = core.OutputSize
)

// ErrInvalidEncoding indicates a wrong length or noncanonical coefficient in a key or output.
var ErrInvalidEncoding = core.ErrEncoding

// PublicParams holds an immutable, shared public setup. Construct it with
// NewPublicParams or GeneratePublicParams. Its seed may be distributed.
type PublicParams core.PublicParams

// NewPublicParams expands the public setup seed recorded by all participants.
func NewPublicParams(seed [SeedSize]byte) *PublicParams {
	return (*PublicParams)(core.NewPublicParams(seed))
}

// ProvingKey holds secret key material. Generate it with GenerateKey or
// derive it under an existing public setup with PublicParams.NewProvingKey.
// A key supports concurrent proofs with independent randomness.
type ProvingKey core.ProvingKey

// String omits the key material.
func (ProvingKey) String() string { return "lav.ProvingKey([REDACTED])" }

// GoString omits the key material from Go-syntax formatting.
func (sk ProvingKey) GoString() string { return sk.String() }

// NewProvingKey derives a key from a secret uniformly random seed.
// It returns nil for an uninitialized setup.
func (pp *PublicParams) NewProvingKey(seed [SeedSize]byte) *ProvingKey {
	return (*ProvingKey)((*core.PublicParams)(pp).NewProvingKey(seed))
}

// VerifyingKey contains a rounded public key and its public setup.
type VerifyingKey core.VerifyingKey

// VerifyingKey returns the public key corresponding to sk.
func (sk *ProvingKey) VerifyingKey() *VerifyingKey {
	return (*VerifyingKey)((*core.ProvingKey)(sk).VerifyingKey())
}

// Bytes returns the canonical little-endian key coefficients. Distribute the
// setup seed separately so recipients can reconstruct the same public matrices.
func (vk *VerifyingKey) Bytes() []byte { return (*core.VerifyingKey)(vk).Bytes() }

// ParseVerifyingKey parses a public key under this setup.
func (pp *PublicParams) ParseVerifyingKey(b []byte) (*VerifyingKey, error) {
	vk, err := (*core.PublicParams)(pp).ParseVerifyingKey(b)
	return (*VerifyingKey)(vk), err
}

// Output is the deterministic rounded value for a key and message. It supports equality with ==.
type Output core.Output

// Bytes returns 32 little-endian unsigned 32-bit coefficients.
func (value Output) Bytes() []byte { return core.Output(value).Bytes() }

// ParseOutput parses a canonical output. Check the claim with VerifyingKey.Verify.
func ParseOutput(b []byte) (Output, error) {
	value, err := core.ParseOutput(b)
	return Output(value), err
}

// Proof is a randomized Lav128FS proof in its canonical encoding. Its zero
// value is invalid.
type Proof struct {
	wire []byte
}

// Prove computes the VRF output and a fresh proof using crypto/rand.Reader.
func (sk *ProvingKey) Prove(msg []byte) (Output, *Proof, error) {
	return sk.ProveWithRand(rand.Reader, msg)
}

// ProveWithRand computes the output and reads 32 bytes of fresh private proof
// randomness from r. Reusing proof coins across messages is unsafe.
func (sk *ProvingKey) ProveWithRand(r io.Reader, msg []byte) (Output, *Proof, error) {
	out, p, err := core.ProveWithRand(r, (*core.ProvingKey)(sk), msg)
	if err != nil {
		return Output{}, nil, err
	}
	return Output(out), &Proof{wire: core.EncodeProof(core.Raw(p))}, nil
}

// ParseProof checks the framing and canonical fields and copies the input.
// Use Verify to check the proof against a message and output.
func ParseProof(data []byte) (*Proof, error) {
	if _, err := core.DecodeProof(data); err != nil {
		return nil, ErrInvalidEncoding
	}
	return &Proof{wire: bytes.Clone(data)}, nil
}

// Bytes returns a fresh copy of the proof encoding.
func (p *Proof) Bytes() []byte {
	if p == nil {
		return nil
	}
	return bytes.Clone(p.wire)
}

// Verify reports whether p proves that value is the VRF value of msg under vk.
func (vk *VerifyingKey) Verify(msg []byte, value Output, p *Proof) bool {
	if vk == nil || p == nil || len(p.wire) == 0 {
		return false
	}
	raw, err := core.DecodeProof(p.wire)
	if err != nil {
		return false
	}
	return core.Verify((*core.VerifyingKey)(vk), msg, core.Output(value), core.Wrap(raw))
}
