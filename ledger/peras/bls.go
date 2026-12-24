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

package peras

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"github.com/consensys/gnark-crypto/ecc"
	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	"golang.org/x/crypto/blake2b"
)

const (
	// LedgerKeyScope is the key scope under which committee public keys,
	// taken from the pool BLS keys in the ledger, sign votes and VRF inputs.
	LedgerKeyScope = "PERAS/LEDGER"

	// signatureDST is the hash-to-curve domain of the minimal-signature-size
	// BLS12-381 proof-of-possession ciphersuite.
	signatureDST = "BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_POP_"

	compressedG2Size   = 96
	uncompressedG2Size = 192
)

var (
	voteContext = []byte("VOTE:" + LedgerKeyScope + ":V0")
	vrfContext  = []byte("VRF:" + LedgerKeyScope + ":V0")

	negG2Generator = func() bls12381.G2Affine {
		_, _, _, g2 := bls12381.Generators()
		var neg bls12381.G2Affine
		neg.Neg(&g2)
		return neg
	}()
)

// ErrCrypto reports a key or signature that cannot be decoded or combined.
var ErrCrypto = errors.New("peras BLS error")

// voteHash is the hash a vote signs: blake2b-256 over the big-endian round
// number followed, for a real block, by the big-endian slot and the hash.
func voteHash(round uint64, block BoostedBlock) [32]byte {
	buf := make([]byte, 8, 8+8+BlockHashSize)
	binary.BigEndian.PutUint64(buf, round)
	if !block.IsOrigin {
		buf = binary.BigEndian.AppendUint64(buf, block.Slot)
		buf = append(buf, block.Hash[:]...)
	}
	return blake2b.Sum256(buf)
}

// vrfInput is the hash the sortition VRF signs: blake2b-256 over the
// big-endian round number followed by the epoch nonce bytes, which are
// absent for the neutral nonce.
func vrfInput(round uint64, nonce []byte) [32]byte {
	buf := make([]byte, 8, 8+len(nonce))
	binary.BigEndian.PutUint64(buf, round)
	buf = append(buf, nonce...)
	return blake2b.Sum256(buf)
}

// roleMessage prefixes a hash with its role context, as the reference
// signing scheme does instead of changing the hash-to-curve domain.
func roleMessage(context []byte, hash [32]byte) []byte {
	msg := make([]byte, 0, len(context)+len(hash))
	msg = append(msg, context...)
	return append(msg, hash[:]...)
}

func decodePublicKey(encoded []byte) (*bls12381.G2Affine, error) {
	if len(encoded) != compressedG2Size &&
		len(encoded) != uncompressedG2Size {
		return nil, fmt.Errorf(
			"%w: public key has %d bytes, want %d or %d",
			ErrCrypto, len(encoded), compressedG2Size, uncompressedG2Size,
		)
	}
	var pk bls12381.G2Affine
	consumed, err := pk.SetBytes(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: public key: %w", ErrCrypto, err)
	}
	if consumed != len(encoded) {
		return nil, fmt.Errorf(
			"%w: public key has %d trailing bytes",
			ErrCrypto, len(encoded)-consumed,
		)
	}
	if pk.IsInfinity() {
		return nil, fmt.Errorf("%w: public key is infinity", ErrCrypto)
	}
	return &pk, nil
}

func decodeSignature(encoded []byte) (*bls12381.G1Affine, error) {
	var sig bls12381.G1Affine
	consumed, err := sig.SetBytes(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: signature: %w", ErrCrypto, err)
	}
	if consumed != len(encoded) {
		return nil, fmt.Errorf(
			"%w: signature has %d trailing bytes",
			ErrCrypto, len(encoded)-consumed,
		)
	}
	return &sig, nil
}

// verifyBLS checks sig over msg against pk in the minimal-signature-size
// scheme: e(sig, g2) == e(H(msg), pk).
func verifyBLS(
	pk *bls12381.G2Affine,
	msg []byte,
	sig *bls12381.G1Affine,
) error {
	if pk.IsInfinity() || sig.IsInfinity() {
		return errors.New("infinite key or signature")
	}
	hash, err := bls12381.HashToG1(msg, []byte(signatureDST))
	if err != nil {
		return fmt.Errorf("hash to curve: %w", err)
	}
	ok, err := bls12381.PairingCheck(
		[]bls12381.G1Affine{*sig, hash},
		[]bls12381.G2Affine{negG2Generator, *pk},
	)
	if err != nil {
		return fmt.Errorf("pairing check: %w", err)
	}
	if !ok {
		return errors.New("signature does not verify")
	}
	return nil
}

// sumG2 adds public keys. The sum is not checked for membership of each
// key; the aggregate is checked by decoding.
func sumG2(keys []bls12381.G2Affine) bls12381.G2Affine {
	var acc bls12381.G2Jac
	for i := range keys {
		acc.AddMixed(&keys[i])
	}
	var out bls12381.G2Affine
	out.FromJacobian(&acc)
	return out
}

// verifyAggregateVote checks the aggregate vote signature of a certificate
// against the sum of its voters' keys.
func verifyAggregateVote(
	keys []bls12381.G2Affine,
	round uint64,
	block BoostedBlock,
	signature []byte,
) error {
	agg := sumG2(keys)
	if agg.IsInfinity() {
		return fmt.Errorf("%w: aggregate public key is infinity", ErrCrypto)
	}
	sig, err := decodeSignature(signature)
	if err != nil {
		return err
	}
	return verifyBLS(
		&agg,
		roleMessage(voteContext, voteHash(round, block)),
		sig,
	)
}

// vrfScalar is the scalar that binds a VRF output to its position in the
// linearized batch: blake2b-256 of the compressed output, read big-endian
// and reduced modulo the group order.
func vrfScalar(output VRFOutput) fr.Element {
	digest := blake2b.Sum256(output[:])
	var s fr.Element
	s.SetBigInt(new(big.Int).SetBytes(digest[:]))
	return s
}

// verifyVRFBatch checks every VRF output over the same input with one
// pairing. Each key and output is first multiplied by a scalar derived from
// the output itself, so an output cannot be swapped between voters.
func verifyVRFBatch(
	keys []bls12381.G2Affine,
	outputs []VRFOutput,
	round uint64,
	nonce []byte,
) error {
	if len(keys) != len(outputs) || len(keys) == 0 {
		return fmt.Errorf("%w: key and output counts differ", ErrCrypto)
	}
	sigs := make([]bls12381.G1Affine, len(outputs))
	scalars := make([]fr.Element, len(outputs))
	for i := range outputs {
		sig, err := decodeSignature(outputs[i][:])
		if err != nil {
			return err
		}
		sigs[i] = *sig
		scalars[i] = vrfScalar(outputs[i])
	}
	var key bls12381.G2Affine
	if _, err := key.MultiExp(keys, scalars, ecc.MultiExpConfig{}); err != nil {
		return fmt.Errorf("%w: linearize keys: %w", ErrCrypto, err)
	}
	var sig bls12381.G1Affine
	if _, err := sig.MultiExp(sigs, scalars, ecc.MultiExpConfig{}); err != nil {
		return fmt.Errorf("%w: linearize signatures: %w", ErrCrypto, err)
	}
	if key.IsInfinity() || sig.IsInfinity() {
		return fmt.Errorf("%w: linearized point is infinity", ErrCrypto)
	}
	return verifyBLS(
		&key,
		roleMessage(vrfContext, vrfInput(round, nonce)),
		&sig,
	)
}

// vrfNormalized returns a VRF output as a fraction of the largest hash
// value: blake2b-256 of the compressed output over 2^256 - 1.
func vrfNormalized(output VRFOutput) *big.Rat {
	digest := blake2b.Sum256(output[:])
	max := new(big.Int).Lsh(big.NewInt(1), 256)
	max.Sub(max, big.NewInt(1))
	return new(big.Rat).SetFrac(new(big.Int).SetBytes(digest[:]), max)
}
