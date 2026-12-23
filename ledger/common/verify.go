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

package common

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/internal/ed25519strict"
)

// VerifyVKeySignature verifies an ed25519 signature against the provided public key and message.
func VerifyVKeySignature(pubKey, sig, msg []byte) error {
	if len(pubKey) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid public key size: %d", len(pubKey))
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("invalid signature size: %d", len(sig))
	}
	if !ed25519strict.Verify(pubKey, msg, sig) {
		return errors.New("signature verification failed")
	}
	return nil
}

// ValidateVKeyWitnesses verifies that the vkey witnesses in the transaction properly
// sign the transaction body (CBOR). It returns a ValidationError-wrapped failure on the first
// invalid signature encountered.
func ValidateVKeyWitnesses(tx Transaction) error {
	w := tx.Witnesses()
	if verifier, ok := tx.(ByronVKeyWitnessVerifier); ok {
		if err := verifier.ValidateByronVKeyWitnesses(); err != nil {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"invalid Byron vkey witness",
				map[string]any{"err": err.Error()},
				err,
			)
		}
		return nil
	}
	txHash := transactionWitnessHash(tx)
	msg := txHash[:]
	if w != nil {
		for _, vw := range w.Vkey() {
			err := VerifyVKeySignature(vw.Vkey, vw.Signature, msg)
			if err != nil {
				return NewValidationError(
					ValidationErrorTypeTransaction,
					"invalid vkey signature",
					map[string]any{"err": err.Error()},
					err,
				)
			}
		}
	}
	return nil
}

func transactionWitnessHash(tx Transaction) Blake2b256 {
	if wireHashed, ok := tx.(interface{ WireId() Blake2b256 }); ok {
		return wireHashed.WireId()
	}
	return tx.Hash()
}

// ByronVKeyWitnessVerifier marks transactions whose vkey witness signatures
// require Byron's protocol-magic and constructor-specific signing data.
type ByronVKeyWitnessVerifier interface {
	ValidateByronVKeyWitnesses() error
}

// computeByronAddressRoot computes the address root for a Byron address
// using the bootstrap witness public key, chain code, and raw attributes bytes.
// Byron address root = blake2b_224(sha3_256(prefix || pubkey || chainCode || attributes))
// where the prefix is the constant 0x83 0x00 0x82 0x00 0x58 0x40: an array of
// 3, addrType 0, an array of 2, addrType 0, and a byte string header that
// always claims 64 bytes. The chain code is appended as given, so for a chain
// code that is not 32 bytes the hashed bytes are not well-formed CBOR, exactly
// as in the ledger's bootstrap key hash.
// The attributes must be used as-is (already CBOR-encoded) to preserve the original encoding.
// This matches the Amaru implementation.
func computeByronAddressRoot(
	pubkey []byte,
	chainCode []byte,
	attrBytes []byte,
) (Blake2b224, error) {
	if len(pubkey) != 32 {
		return Blake2b224{}, fmt.Errorf(
			"invalid Byron pubkey size: expected 32 bytes, got %d",
			len(pubkey),
		)
	}

	// NOTE: The ledger hashes a constant prefix whose byte-string header always
	// claims 64 bytes, followed by whatever chain code was supplied. The chain
	// code length is deliberately not checked here.
	buf := make([]byte, 0, 6+len(pubkey)+len(chainCode)+len(attrBytes))
	buf = append(buf, 0x83, 0x00, 0x82, 0x00, 0x58, 0x40)
	buf = append(buf, pubkey...)
	buf = append(buf, chainCode...)

	// Third element: raw attributes (already CBOR-encoded)
	buf = append(buf, attrBytes...)

	sha3Sum := sha3.Sum256(buf)
	addrHash := Blake2b224Hash(sha3Sum[:])
	return addrHash, nil
}

// ValidateInputVKeyWitnesses ensures that each key-locked input has a witness
// providing its key hash: either a vkey witness whose key hashes to it, or a
// bootstrap witness whose address root equals it. Signature validity is
// checked separately.
func ValidateInputVKeyWitnesses(tx Transaction, ls LedgerState) error {
	provided := witnessKeyHashes(tx.Witnesses())

	for _, input := range tx.Inputs() {
		utxo, err := ls.UtxoById(input)
		if err != nil {
			// BadInputsUtxo will handle missing UTxOs elsewhere
			continue
		}
		if utxo.Output == nil {
			// Treat nil Output like missing UTxO
			continue
		}
		addr := utxo.Output.Address()
		payload := addr.PayloadPayload()
		switch p := payload.(type) {
		case AddressPayloadKeyHash:
			h := p.Hash
			if _, ok := provided[h]; ok {
				continue
			}
			if addr.Type() == AddressTypeByron {
				return NewValidationError(
					ValidationErrorTypeTransaction,
					"missing bootstrap witness for Byron input",
					map[string]any{
						"input":   input.String(),
						"keyhash": h.String(),
					},
					nil,
				)
			}
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"missing vkey witness for input",
				map[string]any{
					"input":   input.String(),
					"keyhash": h.String(),
				},
				nil,
			)
		default:
			// script-locked inputs are handled elsewhere
		}
	}
	return nil
}

// ValidateBootstrapWitnesses performs a best-effort validation of bootstrap witnesses.
// For current vectors we validate the signature assuming the PublicKey is a raw ed25519 key.
// Note: Bootstrap witnesses sign the transaction hash (tx.Hash()) for Byron-era compatibility.
func ValidateBootstrapWitnesses(tx Transaction) error {
	w := tx.Witnesses()
	if w == nil {
		return nil
	}
	txHash := transactionWitnessHash(tx)
	msg := txHash[:]
	for _, bw := range w.Bootstrap() {
		// Validate sizes first; reject malformed bootstrap witnesses rather
		// than silently ignoring them. This mirrors the strict behavior of
		// `VerifyVKeySignature` for vkey witnesses.
		if len(bw.PublicKey) != ed25519.PublicKeySize {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"invalid bootstrap public key size",
				map[string]any{"size": len(bw.PublicKey)},
				nil,
			)
		}
		if len(bw.Signature) != ed25519.SignatureSize {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"invalid bootstrap signature size",
				map[string]any{"size": len(bw.Signature)},
				nil,
			)
		}
		// Cardano.Ledger.Keys.Bootstrap.verifyBootstrapWit routes through the
		// same verifySignedDSIGN as an ordinary vkey witness, not through the
		// Byron primitive, despite the witness being Byron-shaped.
		if !ed25519strict.Verify(bw.PublicKey, msg, bw.Signature) {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"invalid bootstrap signature",
				nil,
				nil,
			)
		}
	}
	return nil
}

// PreverifiedSignatures is the outcome of verifying one transaction's vkey and
// bootstrap witness signatures ahead of validation. It is bound to the
// transaction body and its signature witnesses. Validation verifies inline if
// either changes after preverification, or if the result was verified under
// the other witness rules: classical (PreverifySignatures) or post-quantum
// (PreverifyPQSignatures).
type PreverifiedSignatures struct {
	binding [32]byte
	err     error
	pq      bool
}

func signatureBinding(tx Transaction) [32]byte {
	h := sha256.New()
	bodyHash := transactionWitnessHash(tx)
	h.Write(bodyHash[:])
	var length [8]byte
	writeBytes := func(data []byte) {
		binary.LittleEndian.PutUint64(length[:], uint64(len(data)))
		h.Write(length[:])
		h.Write(data)
	}
	if witnesses := tx.Witnesses(); witnesses != nil {
		vkeys := witnesses.Vkey()
		binary.LittleEndian.PutUint64(length[:], uint64(len(vkeys)))
		h.Write(length[:])
		for _, witness := range vkeys {
			writeBytes(witness.Vkey)
			writeBytes(witness.Signature)
		}
		bootstraps := witnesses.Bootstrap()
		binary.LittleEndian.PutUint64(length[:], uint64(len(bootstraps)))
		h.Write(length[:])
		for _, witness := range bootstraps {
			writeBytes(witness.PublicKey)
			writeBytes(witness.Signature)
		}
	}
	var binding [32]byte
	copy(binding[:], h.Sum(nil))
	return binding
}

// PreverifySignatures verifies the vkey and bootstrap witness signatures of tx
// without consulting ledger state, in the order UtxoValidateSignatures checks
// them. It is safe to call concurrently for different transactions. Pass the
// result to VerifyTransactionWithSignatures for the same transaction value;
// the recorded failure, if any, is returned from validation unchanged.
func PreverifySignatures(tx Transaction) *PreverifiedSignatures {
	return &PreverifiedSignatures{
		binding: signatureBinding(tx),
		err:     validateWitnessSignatures(tx),
	}
}

// PostQuantum reports whether the result was verified under the post-quantum
// witness rules of PreverifyPQSignatures rather than the classical rules of
// PreverifySignatures. A nil result reports false.
func (p *PreverifiedSignatures) PostQuantum() bool {
	return p != nil && p.pq
}

// PreverifyPQSignatures verifies tx's witnesses under the post-quantum rules
// of ValidatePQWitnesses, without consulting ledger state. It is safe to call
// concurrently for different transactions. Validation uses the result only on
// a network that has enabled post-quantum cryptography.
func PreverifyPQSignatures(tx Transaction) *PreverifiedSignatures {
	return &PreverifiedSignatures{
		binding: signatureBinding(tx),
		err:     ValidatePQWitnesses(tx),
		pq:      true,
	}
}

// validateWitnessSignatures verifies tx's vkey and bootstrap witness
// signatures and wraps a failure as UtxoValidateSignatures reports it, so a
// preverified failure and an inline one are indistinguishable.
func validateWitnessSignatures(tx Transaction) error {
	if err := ValidateVKeyWitnesses(tx); err != nil {
		return fmt.Errorf(
			"UtxoValidateSignatures: validate v key witnesses: %w",
			err,
		)
	}
	if err := ValidateBootstrapWitnesses(tx); err != nil {
		return fmt.Errorf(
			"UtxoValidateSignatures: validate bootstrap witnesses: %w",
			err,
		)
	}
	return nil
}

// UtxoValidateSignatures verifies vkey and bootstrap signatures present in the transaction.
// Parameters slot and pp are unused but included for interface compatibility with UtxoValidationRuleFunc.
// When ls carries a matching PreverifiedSignatures result for tx (see
// VerifyTransactionWithSignatures), the signature checks are not repeated.
// Byron witnesses are always verified inline because their signing context
// is not represented by the common witness interface.
// Note: ValidateVKeyWitnesses must be called before ValidateInputVKeyWitnesses since the latter
// only checks witness presence (not cryptographic validity) and relies on the former for validation.
func UtxoValidateSignatures(
	tx Transaction,
	slot uint64,
	ls LedgerState,
	pp ProtocolParameters,
) error {
	if PQConfigOf(ls).Active() {
		if signatures := preverifiedFor(tx, ls, true); signatures != nil {
			if signatures.err != nil {
				return signatures.err
			}
		} else if err := ValidatePQWitnesses(tx); err != nil {
			return err
		}
		return ValidateInputVKeyWitnesses(tx, ls)
	}
	if err := rejectPQWitnesses(tx); err != nil {
		return err
	}
	_, byron := tx.(ByronVKeyWitnessVerifier)
	if cached := preverifiedFor(tx, ls, false); !byron && cached != nil {
		if cached.err != nil {
			return cached.err
		}
	} else if err := validateWitnessSignatures(tx); err != nil {
		return err
	}
	if err := ValidateInputVKeyWitnesses(tx, ls); err != nil {
		return fmt.Errorf(
			"UtxoValidateSignatures: validate input v key witnesses: %w",
			err,
		)
	}
	return nil
}

// preverifiedFor returns the result carried by ls for tx when it was verified
// under the witness rules pq selects and is still bound to tx's body and
// witnesses, and nil otherwise.
func preverifiedFor(
	tx Transaction,
	ls LedgerState,
	pq bool,
) *PreverifiedSignatures {
	cached, ok := ls.(*cachedLedgerState)
	if !ok || cached.signatures == nil || cached.signatures.pq != pq ||
		cached.signatures.binding != signatureBinding(tx) {
		return nil
	}
	return cached.signatures
}
