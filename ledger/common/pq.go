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
	"errors"

	"github.com/blinklabs-io/gouroboros/pqcrypto"
)

// PQConfigProvider is an optional LedgerState capability. A ledger state
// that implements it tells transaction validation whether the network has
// enabled post-quantum cryptography.
type PQConfigProvider interface {
	PQConfig() *pqcrypto.Config
}

type pqLedgerState struct {
	LedgerState
	cfg *pqcrypto.Config
}

func (s *pqLedgerState) PQConfig() *pqcrypto.Config { return s.cfg }

// UnwrapLedgerState implements LedgerStateUnwrapper.
func (s *pqLedgerState) UnwrapLedgerState() LedgerState { return s.LedgerState }

// WithPQConfig returns a ledger state that reports cfg from PQConfig and
// otherwise behaves as ls. A nil cfg returns ls unchanged.
func WithPQConfig(ls LedgerState, cfg *pqcrypto.Config) LedgerState {
	if cfg == nil {
		return ls
	}
	return &pqLedgerState{LedgerState: ls, cfg: cfg}
}

// PQConfigOf returns the post-quantum configuration the ledger state
// reports, looking beneath validation-time adapters. It returns nil when the
// state reports none.
func PQConfigOf(ls LedgerState) *pqcrypto.Config {
	for ls != nil {
		if p, ok := ls.(PQConfigProvider); ok {
			return p.PQConfig()
		}
		u, ok := ls.(LedgerStateUnwrapper)
		if !ok {
			return nil
		}
		ls = u.UnwrapLedgerState()
	}
	return nil
}

// ValidatePQWitnesses verifies a transaction's witnesses on a network that
// has enabled post-quantum cryptography. Every vkey witness must be a
// pqcrypto signature over the transaction hash. Byron bootstrap witnesses
// and raw Ed25519 witnesses are rejected. Which signature scheme a role uses
// is tooling policy, so any pqcrypto signature scheme is accepted.
func ValidatePQWitnesses(tx Transaction) error {
	if _, byron := tx.(ByronVKeyWitnessVerifier); byron {
		return NewValidationError(
			ValidationErrorTypeTransaction,
			"Byron transaction rejected: post-quantum cryptography is enabled",
			nil,
			pqcrypto.ErrLegacyRejected,
		)
	}
	w := tx.Witnesses()
	if w == nil {
		return nil
	}
	if len(w.Bootstrap()) > 0 {
		return NewValidationError(
			ValidationErrorTypeTransaction,
			"bootstrap witness rejected: post-quantum cryptography is enabled",
			nil,
			pqcrypto.ErrLegacyRejected,
		)
	}
	txHash := transactionWitnessHash(tx)
	for _, vw := range w.Vkey() {
		if !pqcrypto.IsSignaturePublicKeyObject(vw.Vkey) ||
			!pqcrypto.IsSignatureObject(vw.Signature) {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"vkey witness is not a post-quantum object",
				nil,
				pqcrypto.ErrLegacyRejected,
			)
		}
		ok, err := pqcrypto.VerifyObject(vw.Vkey, txHash[:], vw.Signature)
		if err != nil {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"invalid post-quantum vkey witness",
				map[string]any{"err": err.Error()},
				err,
			)
		}
		if !ok {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"invalid vkey signature",
				nil,
				errors.New("post-quantum signature verification failed"),
			)
		}
	}
	return nil
}

// rejectPQWitnesses fails a transaction that carries a post-quantum witness
// object when the network has not enabled post-quantum cryptography.
func rejectPQWitnesses(tx Transaction) error {
	w := tx.Witnesses()
	if w == nil {
		return nil
	}
	for _, vw := range w.Vkey() {
		if pqcrypto.IsObject(vw.Vkey) || pqcrypto.IsObject(vw.Signature) {
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"post-quantum vkey witness rejected: not enabled on this network",
				nil,
				pqcrypto.ErrNotEnabled,
			)
		}
	}
	return nil
}
