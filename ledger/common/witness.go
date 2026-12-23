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
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
)

type VkeyWitness struct {
	cbor.StructAsArray
	Vkey      []byte
	Signature []byte
}

func (w *VkeyWitness) UnmarshalCBOR(data []byte) error {
	// Decoding is context-free: each field is either the legacy Ed25519
	// length or a well-formed pqcrypto object. Whether a network accepts
	// the object is decided during validation.
	fields, err := decodeByteStringArray(data, []int{-1, -1}, "vkey witness")
	if err != nil {
		return fmt.Errorf(
			"VkeyWitness.UnmarshalCBOR: decode byte string array: %w",
			err,
		)
	}
	if len(fields[0]) != ed25519.PublicKeySize &&
		!pqcrypto.IsSignaturePublicKeyObject(fields[0]) {
		return fmt.Errorf(
			"vkey witness vkey must be %d bytes or a post-quantum key object, got %d bytes",
			ed25519.PublicKeySize,
			len(fields[0]),
		)
	}
	if len(fields[1]) != ed25519.SignatureSize &&
		!pqcrypto.IsSignatureObject(fields[1]) {
		return fmt.Errorf(
			"vkey witness signature must be %d bytes or a post-quantum signature object, got %d bytes",
			ed25519.SignatureSize,
			len(fields[1]),
		)
	}
	*w = VkeyWitness{Vkey: fields[0], Signature: fields[1]}
	return nil
}

type BootstrapWitness struct {
	cbor.StructAsArray
	PublicKey  []byte
	Signature  []byte
	ChainCode  []byte
	Attributes []byte
}

// KeyHash returns the Byron address root authorized by this bootstrap witness:
// Blake2b-224(SHA3-256(prefix || public key || chain code || attributes)), as
// in bootstrapWitKeyHash (Keys/Bootstrap.hs). Bootstrap witnesses authorize
// Byron addresses; they do not satisfy native-script key signatures.
func (w BootstrapWitness) KeyHash() (Blake2b224, error) {
	return computeByronAddressRoot(w.PublicKey, w.ChainCode, w.Attributes)
}

// witnessKeyHashes returns the key hashes a witness set provides: the hash of
// each vkey witness together with the address root of each bootstrap witness.
// The ledger satisfies every needed key hash from this union, so a key-locked
// input, collateral input or required signer may be covered by a bootstrap
// witness. A bootstrap witness whose address root cannot be computed
// contributes nothing.
func witnessKeyHashes(w TransactionWitnessSet) map[Blake2b224]struct{} {
	hashes := make(map[Blake2b224]struct{})
	if w == nil {
		return hashes
	}
	for _, vw := range w.Vkey() {
		hashes[Blake2b224Hash(vw.Vkey)] = struct{}{}
	}
	for _, bw := range w.Bootstrap() {
		if hash, err := bw.KeyHash(); err == nil {
			hashes[hash] = struct{}{}
		}
	}
	return hashes
}

func (w *BootstrapWitness) UnmarshalCBOR(data []byte) error {
	// The chain-code width is era-version dependent: Dijkstra enforces 32
	// bytes in its witness-set decoder, while earlier eras preserve the
	// reference decoder's permissive behavior.
	fields, err := decodeByteStringArray(
		data,
		[]int{32, 64, -1, -1},
		"bootstrap witness",
	)
	if err != nil {
		return fmt.Errorf(
			"BootstrapWitness.UnmarshalCBOR: decode byte string array: %w",
			err,
		)
	}
	*w = BootstrapWitness{
		PublicKey:  fields[0],
		Signature:  fields[1],
		ChainCode:  fields[2],
		Attributes: fields[3],
	}
	return nil
}

// ValidateCollateralVKeyWitnesses ensures every key-locked collateral input
// has a matching witness: a vkey witness, or a bootstrap witness whose address
// root equals the input's key hash. This UTXOW requirement applies regardless of
// whether the transaction has redeemers.
func ValidateCollateralVKeyWitnesses(
	tx Transaction,
	ls LedgerState,
) error {
	collateral := tx.Collateral()
	if len(collateral) == 0 {
		return nil
	}
	// Collateral exists to pay for phase-2 script execution that fails, so a
	// transaction that runs no phase-2 scripts has nothing for it to cover and
	// is not held to the key-locked rule below. Declaring collateral it does
	// not need is pointless but harmless, and the chain accepts it: Preview
	// transaction 9ce59ee0dc6abee0 at slot 15148509 carries two vkey
	// witnesses, one native script, no Plutus scripts and no redeemers, and a
	// collateral input at an enterprise-script address. Holding it to the
	// key-locked rule rejected a canonical block (blinklabs-io/dingo#3896).
	//
	// The presence of redeemers is the condition rather than the presence of
	// Plutus scripts in the witness set: a script supplied by a reference input
	// is not in the witness set, and gating on that would skip the check for
	// exactly the transactions that most need it. Every phase-2 execution has a
	// redeemer regardless of where its script came from.
	// Collect the key hashes the witnesses provide. A nil witness set or no
	// witnesses at all is not itself an error here: only a key-locked
	// collateral input needs a matching one, checked per input below.
	hashes := witnessKeyHashes(tx.Witnesses())
	for _, input := range collateral {
		utxo, err := ResolveInputUtxo(ls, input)
		if err != nil {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"UTxO not found for collateral input",
				map[string]any{"input": input.String()},
				err,
			)
		}
		if utxo.Output == nil {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"resolved UTxO has nil output",
				map[string]any{"input": input.String()},
				nil,
			)
		}
		addr := utxo.Output.Address()
		cred := addr.PayloadPayload()
		pk, ok := cred.(AddressPayloadKeyHash)
		if !ok {
			continue
		}
		h := pk.Hash
		if _, ok := hashes[h]; ok {
			continue
		}
		if addr.Type() == AddressTypeByron {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"missing bootstrap witness for Byron collateral input",
				map[string]any{
					"input":   input.String(),
					"keyhash": h.String(),
				},
				nil,
			)
		}
		return NewValidationError(
			ValidationErrorTypeTransaction,
			"missing vkey witness for collateral input",
			map[string]any{
				"input":   input.String(),
				"keyhash": h.String(),
			},
			nil,
		)
	}
	return nil
}

// ValidateCollateralKeyLocked enforces the feesOK key-lock rule, which is
// gated on a transaction level carrying redeemers.
func ValidateCollateralKeyLocked(tx Transaction, ls LedgerState) error {
	if tx == nil || !TransactionRunsPhase2Scripts(tx) {
		return nil
	}
	for _, input := range tx.Collateral() {
		utxo, err := ResolveInputUtxo(ls, input)
		if err != nil {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"UTxO not found for collateral input",
				map[string]any{"input": input.String()},
				err,
			)
		}
		if utxo.Output == nil {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"resolved UTxO has nil output",
				map[string]any{"input": input.String()},
				nil,
			)
		}
		address := utxo.Output.Address()
		if _, ok := address.PayloadPayload().(AddressPayloadKeyHash); !ok {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"collateral input must be key-locked",
				map[string]any{"input": input.String()},
				nil,
			)
		}
	}
	return nil
}

// TransactionRunsPhase2Scripts reports whether the transaction executes any
// Plutus script, by looking for redeemers rather than for scripts in the
// witness set. A reference input can supply the script, in which case the
// witness set holds none but the redeemer is still present.
//
// This is the condition cardano-ledger's feesOK uses to gate the collateral
// rule group:
//
//	unless (null $ tx ^. witsTxL . rdmrsTxWitsL . unRedeemersL) $
//	  validateCollateral pp txBody utxoCollateral
//
// Sub-transaction witness sets count too. A Dijkstra transaction can carry its
// redeemers only in a sub-transaction, and reading just the top level would
// report no phase-2 execution and skip the collateral rules for it — the one
// direction this guard must never fail in.
func TransactionRunsPhase2Scripts(tx Transaction) bool {
	if witnessSetHasRedeemers(tx.Witnesses()) {
		return true
	}
	for _, sub := range SubTransactionWitnessSetsFromTransaction(tx) {
		if witnessSetHasRedeemers(sub) {
			return true
		}
	}
	return false
}

func witnessSetHasRedeemers(w TransactionWitnessSet) bool {
	if w == nil {
		return false
	}
	redeemers := w.Redeemers()
	if redeemers == nil {
		return false
	}
	for range redeemers.Iter() {
		return true
	}
	return false
}
