// Copyright 2026 Blink Labs Software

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

// Related files:
//   - state.go: LedgerState interface used by validation rules
//   - tx.go: Transaction interface that rules validate
//   - errors.go: Common error types returned by rules
//   - ledger/shelley/rules.go: Base validation rules (other eras delegate here)
//   - ledger/{era}/rules.go: Era-specific validation rules

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"reflect"
	"slices"
	"sort"
	"sync"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/transactionwire"
)

const (
	OutsideForecastTypeAlonzoBabbage uint8 = 18
	OutsideForecastTypeConway        uint8 = 17
	OutsideForecastTypeDijkstra      uint8 = 16
)

// ValidateOutsideForecast checks the top-level transaction and, when present,
// each Dijkstra sub-transaction against the validation SlotState's forecast.
func ValidateOutsideForecast(
	tx Transaction,
	_ uint64,
	ls LedgerState,
	failureType uint8,
) error {
	if tx == nil || ls == nil {
		return nil
	}
	if err := validateOutsideForecastLevel(tx, tx.Witnesses(), ls, failureType); err != nil {
		return err
	}
	bodies := SubTransactionBodiesFromTransaction(tx)
	witnessSets := SubTransactionWitnessSetsFromTransaction(tx)
	for i, body := range bodies {
		if i >= len(witnessSets) {
			return fmt.Errorf("sub-transaction %d has no witness set", i)
		}
		if err := validateOutsideForecastLevel(
			body,
			witnessSets[i],
			ls,
			failureType,
		); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateCollateralKeyLocked applies the phase-2-gated collateral
// key-lock predicate.
func UtxoValidateCollateralKeyLocked(
	tx Transaction,
	_ uint64,
	ls LedgerState,
	_ ProtocolParameters,
) error {
	return ValidateCollateralKeyLocked(tx, ls)
}

func validateOutsideForecastLevel(
	body TransactionBody,
	witnesses TransactionWitnessSet,
	ls LedgerState,
	failureType uint8,
) error {
	upperBound, present := TransactionValidityIntervalUpperBound(body)
	if !present || !witnessSetHasRedeemers(witnesses) {
		return nil
	}
	if _, err := ls.SlotToTime(upperBound); err != nil {
		return &OutsideForecastError{Type: failureType, Slot: upperBound}
	}
	return nil
}

// UtxoValidationRuleFunc represents a function that validates a transaction
// against a specific UTXO validation rule. Rules invoked by VerifyTransaction
// receive a transaction-scoped cached ledger state; use UnwrapLedgerState
// before asserting optional ledger-state capabilities, or the *For helpers
// (StakeCredentialDepositStateFor and the rest) for a capability an earlier
// transaction in the block can change.
type UtxoValidationRuleFunc func(
	tx Transaction,
	slot uint64,
	ledgerState LedgerState,
	protocolParams ProtocolParameters,
) error

type cachedUtxoLookup struct {
	utxo Utxo
	err  error
}

// utxoCacheKey is the ledger's own identity for a transaction input: the hash
// of the transaction that produced the output and the output index. Keying on
// those components avoids formatting the 32-byte hash on every cache probe.
type utxoCacheKey struct {
	id    Blake2b256
	index uint32
}

// cachedLedgerState keeps read-only UTxO lookups transaction-scoped. Several
// validation rules need the same transaction view; sharing these results
// avoids resolving each input again as the rule list advances.
//
// VerifyTransaction substitutes this wrapper for the state the caller passed
// in, so it must not weaken that state's concurrency guarantees: mu guards the
// UTxO lookup cache for rules that resolve inputs from more than one
// goroutine. The wrapped lookup runs with mu released, so concurrent misses on
// the same input can reach the wrapped state twice. The UTxO view is fixed for
// the duration of validation, so both calls observe the same result.
type cachedLedgerState struct {
	LedgerState
	// mu guards lookups.
	mu      sync.Mutex
	lookups map[utxoCacheKey]cachedUtxoLookup
	// signatures is the caller's pre-verified witness signature result, read
	// by UtxoValidateSignatures. It is nil for plain VerifyTransaction calls.
	signatures *PreverifiedSignatures
	// memo holds values derived from one transaction and this state, which
	// several rules would otherwise each derive again. See
	// TransactionScopedMemo.
	//
	// memoMu guards memo and writes to an entry's abandoned. An entry's
	// value, err and abandoned are read after done is closed, without it.
	memoMu sync.Mutex
	memo   []*transactionScopedMemoEntry
}

// transactionScopedMemoEntry holds tx itself, not its address, so the
// transaction stays reachable for as long as the memo does and a later
// allocation can never be mistaken for it. done is closed once value and err
// are set, so concurrent callers for the same entry wait for one build. A
// build that panics sets abandoned instead, and removes the entry, before
// done is closed: its waiters then build again rather than read the nil
// value and nil error the panic left.
type transactionScopedMemoEntry struct {
	key       any
	tx        Transaction
	value     any
	err       error
	abandoned bool
	done      chan struct{}
}

// TransactionScopedMemoizer is implemented by the ledger state that
// validation rules receive while one transaction is validated. Values derived
// from the transaction and the ledger state can be computed once there and
// shared by the rules, because neither changes for the duration of that
// validation.
type TransactionScopedMemoizer interface {
	// TransactionScopedMemo returns the value and error build produced for
	// key and tx, calling build the first time. A transaction is identified
	// by object, so a distinct transaction value, such as a Dijkstra
	// sub-transaction, never shares an entry. A transaction that is not a
	// pointer is never memoized. If build panics, nothing is recorded: the
	// panic reaches the caller that ran build, and the next caller for the
	// same key, including one already waiting, runs build again.
	TransactionScopedMemo(
		tx Transaction,
		key any,
		build func() (any, error),
	) (any, error)
}

// NewTransactionScopedLedgerState returns ledgerState wrapped as the
// transaction-scoped state VerifyTransaction gives its rules: UTxO lookups and
// TransactionScopedMemo values are shared for as long as it is used. Use one
// for exactly one transaction validation, during which the ledger state it
// wraps must not change. A nil state is returned as nil, including an interface
// holding a nil pointer, so a rule only has to compare the state with nil. A
// state that is already scoped is returned unchanged.
func NewTransactionScopedLedgerState(ledgerState LedgerState) LedgerState {
	return newTransactionScopedLedgerState(ledgerState, nil)
}

func newTransactionScopedLedgerState(
	ledgerState LedgerState,
	signatures *PreverifiedSignatures,
) LedgerState {
	if ledgerState == nil ||
		(reflect.ValueOf(ledgerState).Kind() == reflect.Pointer &&
			reflect.ValueOf(ledgerState).IsNil()) {
		return nil
	}
	if cached, ok := ledgerState.(*cachedLedgerState); ok &&
		cached.signatures == signatures {
		return cached
	}
	return &cachedLedgerState{
		LedgerState: ledgerState,
		lookups:     make(map[utxoCacheKey]cachedUtxoLookup),
		signatures:  signatures,
	}
}

// IsTransactionScopedLedgerState reports whether ledgerState is the state
// NewTransactionScopedLedgerState returns. An adapter that merely forwards
// TransactionScopedMemoizer is not, because it may resolve UTxOs differently
// from the state it forwards to.
func IsTransactionScopedLedgerState(ledgerState LedgerState) bool {
	_, ok := ledgerState.(*cachedLedgerState)
	return ok
}

// TransactionScopedMemo implements TransactionScopedMemoizer. build runs
// with the memo unlocked, so it may itself use the memo under another key.
// Concurrent callers for one transaction and key share a single build. A key
// that is not comparable is never memoized.
func (c *cachedLedgerState) TransactionScopedMemo(
	tx Transaction,
	key any,
	build func() (any, error),
) (any, error) {
	txValue := reflect.ValueOf(tx)
	if tx == nil || txValue.Kind() != reflect.Pointer || txValue.IsNil() ||
		(key != nil && !reflect.ValueOf(key).Comparable()) {
		return build()
	}
	for {
		entry, owner := c.transactionScopedMemoEntry(tx, key)
		if owner {
			return c.buildTransactionScopedMemo(entry, build)
		}
		<-entry.done
		if !entry.abandoned {
			return entry.value, entry.err
		}
	}
}

// transactionScopedMemoEntry returns the entry for tx and key, adding one if
// there is none; owner reports whether the caller added it and must build it.
func (c *cachedLedgerState) transactionScopedMemoEntry(
	tx Transaction,
	key any,
) (*transactionScopedMemoEntry, bool) {
	c.memoMu.Lock()
	defer c.memoMu.Unlock()
	for _, entry := range c.memo {
		if entry != nil && entry.tx == tx && entry.key == key {
			return entry, false
		}
	}
	entry := &transactionScopedMemoEntry{
		key: key, tx: tx, done: make(chan struct{}),
	}
	c.memo = append(c.memo, entry)
	return entry, true
}

func (c *cachedLedgerState) buildTransactionScopedMemo(
	entry *transactionScopedMemoEntry,
	build func() (any, error),
) (any, error) {
	built := false
	defer func() {
		if !built {
			c.abandonTransactionScopedMemo(entry)
		}
		close(entry.done)
	}()
	entry.value, entry.err = build()
	built = true
	return entry.value, entry.err
}

func (c *cachedLedgerState) abandonTransactionScopedMemo(
	entry *transactionScopedMemoEntry,
) {
	c.memoMu.Lock()
	defer c.memoMu.Unlock()
	entry.abandoned = true
	for i, candidate := range c.memo {
		if candidate == entry {
			c.memo = append(c.memo[:i], c.memo[i+1:]...)
			return
		}
	}
}

// UnwrapLedgerState implements LedgerStateUnwrapper, so a package that walks
// its own adapters one layer at a time can reach the state beneath this one
// without skipping an adapter that sits between them.
func (c *cachedLedgerState) UnwrapLedgerState() LedgerState {
	return c.LedgerState
}

// LedgerStateUnwrapper exposes the provider beneath a validation-time
// LedgerState adapter. Optional capabilities must be checked against the
// provider because adapters may add only one narrow behavior.
type LedgerStateUnwrapper interface {
	UnwrapLedgerState() LedgerState
}

// UnwrapLedgerState returns the caller's ledger state when validation is
// running with the transaction-scoped UTxO lookup cache. Rules that inspect
// optional LedgerState capabilities must use this before type assertions; the
// cache wrapper preserves UTxO lookup behavior but cannot preserve assertions
// against arbitrary provider types. A state this package did not wrap is
// returned unchanged.
func UnwrapLedgerState(ledgerState LedgerState) LedgerState {
	for ledgerState != nil {
		if cached, ok := ledgerState.(*cachedLedgerState); ok {
			ledgerState = cached.LedgerState
			continue
		}
		unwrapper, ok := ledgerState.(LedgerStateUnwrapper)
		if !ok {
			return ledgerState
		}
		ledgerState = unwrapper.UnwrapLedgerState()
	}
	return nil
}

// LedgerStateCapabilityParent is implemented by a validation-time view that
// answers a capability resolved through UnwrapLedgerState itself, such as
// committee membership after earlier certificates, and so must not implement
// LedgerStateUnwrapper: unwrapping it would bypass those answers. Every other
// optional capability belongs to the state it wraps, which
// CapabilityParentLedgerState returns. First-provider lookups such as
// EpochStateFor continue through it; UnwrapLedgerState stops at the view.
type LedgerStateCapabilityParent interface {
	CapabilityParentLedgerState() LedgerState
}

// ledgerStateCapabilityFor finds the first provider of a narrow state
// capability without discarding a validation adapter that implements it.
func ledgerStateCapabilityFor[T any](ledgerState LedgerState) (T, bool) {
	for ledgerState != nil {
		if capability, ok := any(ledgerState).(T); ok {
			return capability, true
		}
		if cached, ok := ledgerState.(*cachedLedgerState); ok {
			ledgerState = cached.LedgerState
			continue
		}
		if unwrapper, ok := ledgerState.(LedgerStateUnwrapper); ok {
			ledgerState = unwrapper.UnwrapLedgerState()
			continue
		}
		parent, ok := ledgerState.(LedgerStateCapabilityParent)
		if !ok {
			break
		}
		ledgerState = parent.CapabilityParentLedgerState()
	}
	var zero T
	return zero, false
}

// GovPurposeRootsStateFor returns the first governance-purpose root provider
// in ls's validation adapter chain.
func GovPurposeRootsStateFor(ls LedgerState) (GovPurposeRootsState, bool) {
	return ledgerStateCapabilityFor[GovPurposeRootsState](ls)
}

// EpochStateFor returns the first epoch provider in ls's validation adapter
// chain.
func EpochStateFor(ls LedgerState) (EpochState, bool) {
	return ledgerStateCapabilityFor[EpochState](ls)
}

// StabilityWindowStateFor returns the first stability window provider in ls's
// validation adapter chain.
func StabilityWindowStateFor(ls LedgerState) (StabilityWindowState, bool) {
	return ledgerStateCapabilityFor[StabilityWindowState](ls)
}

// UtxoValidateOutsideForecast requires a transaction's upper validity bound
// to be convertible when the transaction has redeemers. SlotToTime is
// supplied by the caller's validation state and carries its forecast
// anchoring semantics.
func UtxoValidateOutsideForecast(
	tx Transaction,
	_ uint64,
	ledgerState LedgerState,
	_ ProtocolParameters,
) error {
	if tx == nil || (reflect.ValueOf(tx).Kind() == reflect.Pointer &&
		reflect.ValueOf(tx).IsNil()) {
		return nil
	}
	upperBound, present := TransactionValidityIntervalUpperBound(tx)
	if !present {
		return nil
	}
	witnesses := tx.Witnesses()
	if witnesses == nil {
		return nil
	}
	redeemers := witnesses.Redeemers()
	if redeemers == nil {
		return nil
	}
	hasRedeemers := false
	for range redeemers.Iter() {
		hasRedeemers = true
		break
	}
	if !hasRedeemers {
		return nil
	}
	if ledgerState != nil &&
		(reflect.ValueOf(ledgerState).Kind() != reflect.Pointer ||
			!reflect.ValueOf(ledgerState).IsNil()) {
		if _, err := ledgerState.SlotToTime(upperBound); err == nil {
			return nil
		}
	}
	return &OutsideForecastError{Type: 18, Slot: upperBound}
}

func (s *cachedLedgerState) UtxoById(input TransactionInput) (Utxo, error) {
	key := utxoCacheKey{id: input.Id(), index: input.Index()}
	s.mu.Lock()
	result, ok := s.lookups[key]
	s.mu.Unlock()
	if ok {
		return result.utxo, result.err
	}
	utxo, err := s.LedgerState.UtxoById(input)
	s.mu.Lock()
	s.lookups[key] = cachedUtxoLookup{utxo: utxo, err: err}
	s.mu.Unlock()
	return utxo, err
}

// UtxoValidateCurrentTreasuryValue checks a transaction's optional current
// treasury value against the ledger state.
func UtxoValidateCurrentTreasuryValue(
	tx Transaction,
	slot uint64,
	ledgerState LedgerState,
	protocolParams ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}
	return UtxoValidateCurrentTreasuryValueAnyPhase(
		tx,
		slot,
		ledgerState,
		protocolParams,
	)
}

// UtxoValidateCurrentTreasuryValueAnyPhase performs the same check as
// UtxoValidateCurrentTreasuryValue without skipping phase-2-invalid
// transactions. Dijkstra LEDGER and SUBLEDGER validate the treasury value
// before branching on Phase2Valid, whereas Conway LEDGER validates it only
// inside that branch.
func UtxoValidateCurrentTreasuryValueAnyPhase(
	tx Transaction,
	_ uint64,
	ledgerState LedgerState,
	_ ProtocolParameters,
) error {
	bodies := SubTransactionBodiesFromTransaction(tx)
	values := make([]*big.Int, 0, len(bodies)+1)
	for _, body := range bodies {
		if body != nil && TransactionCurrentTreasuryValuePresent(body) {
			values = append(values, body.CurrentTreasuryValue())
		}
	}
	if TransactionCurrentTreasuryValuePresent(tx) {
		values = append(values, tx.CurrentTreasuryValue())
	}
	if len(values) == 0 {
		return nil
	}
	if ledgerState == nil ||
		(reflect.ValueOf(ledgerState).Kind() == reflect.Pointer && reflect.ValueOf(ledgerState).IsNil()) {
		return TreasuryValueQueryError{
			Err: TreasuryValueProviderUnavailableError{},
		}
	}
	expected, err := ledgerState.TreasuryValue()
	if err != nil {
		return TreasuryValueQueryError{Err: err}
	}
	for _, supplied := range values {
		if supplied.Cmp(new(big.Int).SetUint64(expected)) != 0 {
			return CurrentTreasuryValueMismatchError{
				Supplied: new(big.Int).Set(supplied),
				Expected: expected,
			}
		}
	}
	return nil
}

// UtxoValidateProposalReturnAddressShape enforces the wire-level account
// address shape for proposal return accounts, regardless of phase-2 validity.
func UtxoValidateProposalReturnAddressShape(
	tx Transaction,
	_ uint64,
	_ LedgerState,
	_ ProtocolParameters,
) error {
	if tx == nil {
		return nil
	}
	for _, proposal := range tx.ProposalProcedures() {
		if err := CheckAccountAddress(proposal.RewardAccount()); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidationRuleGroup describes a consecutive group of transaction
// validation rules with the same phase-2 validity scope. Construct groups with
// AlwaysUtxoValidationRules or Phase2ValidUtxoValidationRules and flatten them
// with ComposeUtxoValidationRules.
type UtxoValidationRuleGroup struct {
	rules           []UtxoValidationRuleFunc
	phase2ValidOnly bool
}

// AlwaysUtxoValidationRules groups UTXOW and other rules that must run for both
// phase-2-valid and phase-2-invalid transactions.
func AlwaysUtxoValidationRules(
	rules ...UtxoValidationRuleFunc,
) UtxoValidationRuleGroup {
	return UtxoValidationRuleGroup{rules: rules}
}

// Phase2ValidUtxoValidationRules groups certificate, governance, and other
// ledger rules whose transitions run only for phase-2-valid transactions.
func Phase2ValidUtxoValidationRules(
	rules ...UtxoValidationRuleFunc,
) UtxoValidationRuleGroup {
	return UtxoValidationRuleGroup{
		rules:           rules,
		phase2ValidOnly: true,
	}
}

// ComposeUtxoValidationRules flattens rule groups without changing their
// positions. Rules in a Phase2ValidUtxoValidationRules group become no-ops for
// phase-2-invalid transactions; always-run rules retain their original
// function values.
func ComposeUtxoValidationRules(
	groups ...UtxoValidationRuleGroup,
) []UtxoValidationRuleFunc {
	ruleCount := 0
	for _, group := range groups {
		ruleCount += len(group.rules)
	}
	ret := make([]UtxoValidationRuleFunc, 0, ruleCount)
	for _, group := range groups {
		if !group.phase2ValidOnly {
			ret = append(ret, group.rules...)
			continue
		}
		for _, rule := range group.rules {
			ret = append(ret, func(
				tx Transaction,
				slot uint64,
				ledgerState LedgerState,
				protocolParams ProtocolParameters,
			) error {
				if !tx.IsValid() {
					return nil
				}
				return rule(tx, slot, ledgerState, protocolParams)
			})
		}
	}
	return ret
}

// VerifyTransaction runs the provided validation rules in order and wraps
// the first error encountered into a ValidationError. Each rule receives a
// transaction-scoped UTxO cache; rules asserting optional ledger-state
// capabilities must call UnwrapLedgerState first.
func VerifyTransaction(
	tx Transaction,
	slot uint64,
	ledgerState LedgerState,
	protocolParams ProtocolParameters,
	validationRules []UtxoValidationRuleFunc,
) error {
	return VerifyTransactionWithSignatures(
		tx,
		slot,
		ledgerState,
		protocolParams,
		validationRules,
		nil,
	)
}

// VerifyTransactionWithSignatures behaves like VerifyTransaction but lets
// UtxoValidateSignatures reuse a PreverifySignatures result for tx instead of
// verifying the vkey and bootstrap signatures again. Witness presence and
// every other rule still run against ledgerState. A nil result, a result for a
// different transaction body, or a nil ledgerState leaves signatures to be
// verified inline.
func VerifyTransactionWithSignatures(
	tx Transaction,
	slot uint64,
	ledgerState LedgerState,
	protocolParams ProtocolParameters,
	validationRules []UtxoValidationRuleFunc,
	signatures *PreverifiedSignatures,
) error {
	ledgerState = newTransactionScopedLedgerState(ledgerState, signatures)
	for i, rule := range validationRules {
		if err := rule(tx, slot, ledgerState, protocolParams); err != nil {
			details := map[string]any{"rule_index": i, "slot": slot}
			if tx != nil {
				details["tx_hash"] = tx.Hash().String()
			}
			return NewValidationError(
				ValidationErrorTypeTransaction,
				"transaction validation failed",
				details,
				err,
			)
		}
	}
	return nil
}

const (
	// txTypeShelley is the first era measured from the parts of its
	// three-component transaction.
	txTypeShelley = 1
	// txTypeMary is the last era that uses the Shelley transaction size
	// encoding.
	txTypeMary = 3
	// txTypeAlonzo is the first era whose mempool transaction envelope may
	// carry the IsValid boolean.
	txTypeAlonzo = 4
	// txTypeConway is the last era that uses the Alonzo transaction size
	// encoding. Dijkstra adds a block envelope that carries IsValid last.
	txTypeConway = 6
)

// TxSize returns the size of a transaction as the Cardano ledger spec defines
// it — the measure used both for fees and for maxTxSize.
//
// For Shelley, Allegra and Mary the Haskell sizeShelleyTxF
// (Shelley/Tx.hs) is the length of a one-byte array header followed by the
// body, the witness set and the auxiliary data, a missing one as the single
// null byte. The received outer array may use another valid framing, which
// does not change the size.
//
// For Alonzo through Conway the Haskell toCBORForSizeComputation encodes a
// canonical 3-element array [body, witnesses, metadata]. Mempool transaction
// CBOR may additionally carry IsValid as a fourth component, and the received
// outer array may use another valid framing. Neither changes the size used by
// the ledger: the three retained components keep their received bytes and get
// a canonical one-byte array header. Dijkstra is measured the same way from
// its mempool envelope, with or without IsValid before the auxiliary data, or
// from its block envelope, which carries IsValid last.
//
// Every rule expressed against a transaction's size must use this, not
// len(tx.Cbor()). The two can differ when the received envelope carries
// IsValid or uses non-canonical outer-array framing. That difference matters
// most for a transaction sitting exactly on a limit.
//
// When the transaction has no stored CBOR (e.g. programmatically constructed),
// the function falls back to encoding the transaction to compute its size.
func TxSize(tx Transaction) (int, error) {
	cborData := tx.Cbor()
	if len(cborData) == 0 {
		// Fallback: encode the transaction to compute its size.
		// This handles programmatically constructed transactions
		// whose Cbor() returns nil because no stored CBOR exists.
		var err error
		cborData, err = cbor.Encode(tx)
		if err != nil {
			return 0, fmt.Errorf(
				"failed to encode transaction for size: %w",
				err,
			)
		}
	}
	return TxSizeFromCbor(tx.Type(), cborData), nil
}

// TxSizeFromCbor returns the size TxSize reports for a transaction of the
// given type (era ID) with the given CBOR, without decoding the transaction.
// For Byron, and for CBOR that does not have its era's transaction envelope,
// it is the length of cborData.
func TxSizeFromCbor(txType int, cborData []byte) int {
	fullSize := len(cborData)
	if txType >= txTypeShelley && txType <= txTypeMary {
		if size, ok := shelleyFamilyTransactionSize(cborData); ok {
			return size
		}
	}
	if txType >= txTypeAlonzo && txType <= txTypeConway {
		if size, ok := alonzoFamilyTransactionSize(cborData); ok {
			return size
		}
	}
	if txType > txTypeConway {
		if size, ok := dijkstraTransactionSize(cborData); ok {
			return size
		}
	}
	return fullSize
}

// shelleyFamilyTransactionSize reports false when cborData is not exactly one
// three-component array, leaving the caller to use the received length.
func shelleyFamilyTransactionSize(cborData []byte) (int, bool) {
	envelope, err := transactionwire.DecodeShelleyFamilyEnvelope(cborData)
	if err != nil || envelope.WireSize != len(cborData) {
		return 0, false
	}
	return 1 + len(envelope.Body) + len(envelope.WitnessSet) +
		len(envelope.AuxiliaryData), true
}

func alonzoFamilyTransactionSize(cborData []byte) (int, bool) {
	envelope, err := transactionwire.DecodeAlonzoFamilyEnvelope(cborData)
	if err != nil || envelope.WireSize != len(cborData) {
		return 0, false
	}
	_, auxiliaryData, err := envelope.DecodeValidityAndAuxiliaryData()
	if err != nil {
		return 0, false
	}
	return 1 + len(envelope.Body) + len(envelope.WitnessSet) +
		len(auxiliaryData), true
}

func dijkstraTransactionSize(cborData []byte) (int, bool) {
	envelope, err := transactionwire.DecodeAlonzoFamilyEnvelope(cborData)
	if err != nil || envelope.WireSize != len(cborData) {
		return 0, false
	}
	auxiliaryData, err := envelope.DijkstraAuxiliaryData()
	if err != nil {
		return 0, false
	}
	return 1 + len(envelope.Body) + len(envelope.WitnessSet) +
		len(auxiliaryData), true
}

// TxSizeForFee returns the fee-relevant size of a transaction. It is the same
// measure as TxSize; the name is kept for the fee rules that already call it.
func TxSizeForFee(tx Transaction) (int, error) {
	return TxSize(tx)
}

// CalculateMinFee computes the minimum fee for a transaction given its
// fee-relevant size (as returned by TxSizeForFee) and the protocol parameters
// MinFeeA and MinFeeB. It returns an error if the computation would
// overflow a uint64.
func CalculateMinFee(
	bodySize int,
	minFeeA uint,
	minFeeB uint,
) (uint64, error) {
	if bodySize < 0 {
		return 0, fmt.Errorf(
			"min fee: negative body size %d",
			bodySize,
		)
	}
	// Two-step conversion (int → uint → uint64) so that gosec G115 does
	// not flag the signed-to-unsigned cast: the negative guard above makes
	// int → uint safe, and uint → uint64 is a widening conversion.
	uBodySize := uint64(uint(bodySize))
	hi, lo := bits.Mul64(uint64(minFeeA), uBodySize)
	if hi != 0 {
		return 0, fmt.Errorf(
			"min fee overflow: %d * %d exceeds uint64",
			minFeeA,
			bodySize,
		)
	}
	sum, carry := bits.Add64(lo, uint64(minFeeB), 0)
	if carry != 0 {
		return 0, fmt.Errorf(
			"min fee overflow: %d + %d exceeds uint64",
			lo,
			minFeeB,
		)
	}
	return sum, nil
}

// Common witness-related error types for lightweight UTXOW checks.
type MissingVKeyWitnessesError struct{}

func (MissingVKeyWitnessesError) Error() string { return "missing required vkey witnesses" }

type MissingRequiredVKeyWitnessForSignerError struct{ Signer Blake2b224 }

func (e MissingRequiredVKeyWitnessForSignerError) Error() string {
	return fmt.Sprintf(
		"missing required vkey witness for required signer %s",
		e.Signer,
	)
}

// MalformedAuthorizationError reports a certificate or voter whose
// authorization requirement cannot be determined safely.
type MalformedAuthorizationError struct {
	Subject string
}

func (e MalformedAuthorizationError) Error() string {
	return "malformed authorization subject: " + e.Subject
}

// forEachCertificateCredential visits every credential whose authorization is
// carried by a transaction certificate. Only implicit-deposit registration does
// not require authorization; explicit-deposit registration requires the stake
// credential witness. Keeping this traversal shared prevents key and script
// credential requirements from diverging. Malformed certificates fail closed
// rather than silently omitting an authorization requirement.
//
// Every entry below is taken from getVKeyWitnessTxCert and
// getScriptWitnessTxCert in
// eras/shelley/impl/src/Cardano/Ledger/Shelley/TxCert.hs and
// eras/conway/impl/src/Cardano/Ledger/Conway/TxCert.hs. Conway shadows the
// Shelley definitions for every form it carries, so the Conway file is
// authoritative for tags 0-4 and 7-18 and the Shelley file for tags 5 and 6,
// which Conway expunges.
//
// Certificate authorization completeness (CBOR tags):
//
//   - 0: registration without an explicit deposit has no credential witness.
//     Conway decodes it to ConwayRegCert _ SNothing, which both accessors
//     match with Nothing, so its credential creates no script purpose either.
//   - 1, 2, 7-18: the certificate credential named below authorizes it. Tag 7
//     decodes to ConwayRegCert cred (SJust _), which the same two accessors
//     match with credKeyHashWitness cred and credScriptHash cred. The deposit
//     field, not the constructor, is what separates tag 7 from tag 0.
//   - 3: the pool operator is collected separately, and every pool owner is
//     collected by the independent owners term.
//   - 4: the retiring pool key is collected separately.
//   - 5: the genesis root key authorizes delegation; the new delegate and VRF
//     key are targets, not authors.
//   - 6: MIR has no field-level author; Shelley's accessor returns Nothing for
//     it. Its stateful genesis-delegate quorum is enforced by
//     ValidateMIRGenesisQuorum; Conway expunges MIR.
//
// This switch deliberately names all 19 certificate forms so typed nils and a
// future unhandled implementation cannot silently bypass authorization.
func forEachCertificateCredential(
	cert Certificate,
	visit func(credential Credential, requiresWitness bool),
) error {
	visitCredential := func(credential Credential, requiresWitness bool) error {
		switch credential.CredType {
		case CredentialTypeAddrKeyHash, CredentialTypeScriptHash:
			visit(credential, requiresWitness)
			return nil
		default:
			return MalformedAuthorizationError{
				Subject: fmt.Sprintf(
					"certificate credential type %d",
					credential.CredType,
				),
			}
		}
	}
	typedNil := func(name string) error {
		return MalformedAuthorizationError{Subject: "nil " + name}
	}
	if cert == nil {
		return typedNil("certificate")
	}
	switch c := cert.(type) {
	case *StakeRegistrationCertificate:
		if c == nil {
			return typedNil("stake registration certificate")
		}
		return visitCredential(c.StakeCredential, false)
	case *StakeDeregistrationCertificate:
		if c == nil {
			return typedNil("stake deregistration certificate")
		}
		return visitCredential(c.StakeCredential, true)
	case *StakeDelegationCertificate:
		if c == nil {
			return typedNil("stake delegation certificate")
		}
		if c.StakeCredential == nil {
			return typedNil("stake delegation credential")
		}
		return visitCredential(*c.StakeCredential, true)
	case *RegistrationCertificate:
		if c == nil {
			return typedNil("registration certificate")
		}
		// Tag 7 carries an explicit deposit, so Conway decodes it to
		// ConwayRegCert cred (SJust _). getVKeyWitnessConwayTxCert and
		// getScriptWitnessConwayTxCert both match that pattern ahead of the
		// SNothing case and return the credential's witness, so unlike tag 0
		// this form is authenticated.
		return visitCredential(c.StakeCredential, true)
	case *DeregistrationCertificate:
		if c == nil {
			return typedNil("deregistration certificate")
		}
		return visitCredential(c.StakeCredential, true)
	case *VoteDelegationCertificate:
		if c == nil {
			return typedNil("vote delegation certificate")
		}
		return visitCredential(c.StakeCredential, true)
	case *StakeVoteDelegationCertificate:
		if c == nil {
			return typedNil("stake vote delegation certificate")
		}
		return visitCredential(c.StakeCredential, true)
	case *StakeRegistrationDelegationCertificate:
		if c == nil {
			return typedNil("stake registration delegation certificate")
		}
		return visitCredential(c.StakeCredential, true)
	case *VoteRegistrationDelegationCertificate:
		if c == nil {
			return typedNil("vote registration delegation certificate")
		}
		return visitCredential(c.StakeCredential, true)
	case *StakeVoteRegistrationDelegationCertificate:
		if c == nil {
			return typedNil("stake vote registration delegation certificate")
		}
		return visitCredential(c.StakeCredential, true)
	case *AuthCommitteeHotCertificate:
		if c == nil {
			return typedNil("committee hot authorization certificate")
		}
		return visitCredential(c.ColdCredential, true)
	case *ResignCommitteeColdCertificate:
		if c == nil {
			return typedNil("committee cold resignation certificate")
		}
		return visitCredential(c.ColdCredential, true)
	case *RegistrationDrepCertificate:
		if c == nil {
			return typedNil("DRep registration certificate")
		}
		return visitCredential(c.DrepCredential, true)
	case *DeregistrationDrepCertificate:
		if c == nil {
			return typedNil("DRep deregistration certificate")
		}
		return visitCredential(c.DrepCredential, true)
	case *UpdateDrepCertificate:
		if c == nil {
			return typedNil("DRep update certificate")
		}
		return visitCredential(c.DrepCredential, true)
	case *PoolRegistrationCertificate:
		if c == nil {
			return typedNil("pool registration certificate")
		}
		return nil
	case *PoolRetirementCertificate:
		if c == nil {
			return typedNil("pool retirement certificate")
		}
		return nil
	case *GenesisKeyDelegationCertificate:
		if c == nil {
			return typedNil("genesis key delegation certificate")
		}
		return nil
	case *MoveInstantaneousRewardsCertificate:
		if c == nil {
			return typedNil("instantaneous rewards certificate")
		}
		return nil
	default:
		return MalformedAuthorizationError{
			Subject: fmt.Sprintf("unsupported certificate type %T", cert),
		}
	}
}

type MissingRedeemersForScriptDataHashError struct{}

func (MissingRedeemersForScriptDataHashError) Error() string {
	return "missing redeemers for script data hash"
}

type MissingPlutusScriptWitnessesError struct{}

func (MissingPlutusScriptWitnessesError) Error() string {
	return "missing Plutus script witnesses for redeemers"
}

type ExtraneousPlutusScriptWitnessesError struct{}

func (ExtraneousPlutusScriptWitnessesError) Error() string {
	return "extraneous Plutus script witnesses"
}

type MissingScriptWitnessesError struct {
	ScriptHash ScriptHash
}

func (e MissingScriptWitnessesError) Error() string {
	return fmt.Sprintf(
		"missing script witness for script hash %x",
		e.ScriptHash[:],
	)
}

type ExtraneousScriptWitnessesError struct {
	ScriptHash ScriptHash
}

func (e ExtraneousScriptWitnessesError) Error() string {
	return fmt.Sprintf(
		"extraneous script witness for script hash %x",
		e.ScriptHash[:],
	)
}

// ValidateRequiredVKeyWitnesses checks that all required key credentials are
// provided by a witness, either a vkey witness or a bootstrap witness whose
// address root equals the credential. This includes explicitly required
// signers and key-based reward withdrawal credentials.
func ValidateRequiredVKeyWitnesses(tx Transaction) error {
	return ValidateRequiredVKeyWitnessesWithPoolOwners(tx, nil)
}

// ValidateRequiredVKeyWitnessesWithPoolOwners is
// ValidateRequiredVKeyWitnesses with a policy deciding, per pool
// registration, whether the pool owners must also witness. A nil policy
// requires them, as every era before Dijkstra does.
func ValidateRequiredVKeyWitnessesWithPoolOwners(
	tx Transaction,
	ownersRequired PoolOwnerWitnessPolicy,
) error {
	if err := ValidateWithdrawalAddresses(tx.Withdrawals()); err != nil {
		return err
	}
	required := make(
		map[Blake2b224]struct{},
		len(tx.RequiredSigners())+len(tx.Withdrawals()),
	)
	for _, signer := range tx.RequiredSigners() {
		required[signer] = struct{}{}
	}
	for addr := range tx.Withdrawals() {
		credential, err := addr.RewardAccountCredential()
		if err != nil {
			return err
		}
		if credential.CredType == CredentialTypeAddrKeyHash {
			required[credential.Credential] = struct{}{}
		}
	}
	for _, cert := range tx.Certificates() {
		if err := forEachCertificateCredential(cert, func(
			credential Credential,
			requiresWitness bool,
		) {
			if requiresWitness && credential.CredType == CredentialTypeAddrKeyHash {
				required[credential.Credential] = struct{}{}
			}
		}); err != nil {
			return err
		}
		switch c := cert.(type) {
		case *PoolRegistrationCertificate:
			if c == nil {
				continue
			}
			required[Blake2b224(c.Operator)] = struct{}{}
			if ownersRequired != nil && !ownersRequired(c) {
				continue
			}
			for _, owner := range c.PoolOwners {
				required[Blake2b224(owner)] = struct{}{}
			}
		case *PoolRetirementCertificate:
			if c != nil {
				required[Blake2b224(c.PoolKeyHash)] = struct{}{}
			}
		case *GenesisKeyDelegationCertificate:
			if c != nil {
				if len(c.GenesisHash) != Blake2b224Size {
					return MalformedAuthorizationError{Subject: fmt.Sprintf(
						"genesis key hash length %d",
						len(c.GenesisHash),
					)}
				}
				required[NewBlake2b224(c.GenesisHash)] = struct{}{}
			}
		}
	}
	for voter := range tx.VotingProcedures() {
		credential, err := voterCredential(voter)
		if err != nil {
			return err
		}
		if credential.CredType == CredentialTypeAddrKeyHash {
			required[credential.Credential] = struct{}{}
		}
	}
	if len(required) == 0 {
		return nil
	}
	provided := witnessKeyHashes(tx.Witnesses())
	if len(provided) == 0 {
		return MissingVKeyWitnessesError{}
	}
	for req := range required {
		if _, ok := provided[req]; !ok {
			return MissingRequiredVKeyWitnessForSignerError{Signer: req}
		}
	}
	return nil
}

// ValidateMIRGenesisQuorum enforces the genesis-delegate quorum that authorizes
// a move instantaneous rewards certificate. MIR names no author in its own
// fields, so Shelley through Babbage require signatures from a quorum of the
// currently delegated genesis keys. A ledger state that cannot answer the
// query fails closed rather than admitting an unauthorized certificate.
func ValidateMIRGenesisQuorum(
	tx Transaction,
	slot uint64,
	ls LedgerState,
) error {
	hasMIR := false
	for _, cert := range tx.Certificates() {
		if _, ok := cert.(*MoveInstantaneousRewardsCertificate); ok {
			hasMIR = true
			break
		}
	}
	if !hasMIR {
		return nil
	}
	genesisState, ok := UnwrapLedgerState(ls).(GenesisDelegationState)
	if !ok {
		return GenesisDelegationStateUnavailableError{}
	}
	delegates, err := genesisState.GenesisDelegateKeyHashes(slot)
	if err != nil {
		return err
	}
	quorum, err := genesisState.GenesisUpdateQuorum()
	if err != nil {
		return err
	}
	delegateSet := make(map[Blake2b224]struct{}, len(delegates))
	for _, delegate := range delegates {
		delegateSet[delegate] = struct{}{}
	}
	// Only a witness for a currently delegated genesis key counts, and each
	// delegate counts once no matter how often it appears in the witness set.
	// A delegate hash may be a bootstrap address root, which the reference
	// counts like a vkey hash (genSig is taken over keyHashWitnessesTxWits).
	signed := make(map[Blake2b224]struct{}, len(delegateSet))
	for hash := range witnessKeyHashes(tx.Witnesses()) {
		if _, ok := delegateSet[hash]; ok {
			signed[hash] = struct{}{}
		}
	}
	if uint(len(signed)) < quorum {
		return MIRInsufficientGenesisSigsError{
			Provided: uint(len(signed)),
			Required: quorum,
		}
	}
	return nil
}

// ValidateClassicProtocolParameterUpdates enforces Shelley-family PPUP
// authorization, voting-window, and protocol-version-dependent update rules.
func ValidateClassicProtocolParameterUpdates(
	tx Transaction,
	slot uint64,
	ls LedgerState,
	pp ProtocolParameters,
) error {
	targetEpoch, updates := tx.ProtocolParameterUpdates()
	// Only an absent update (a nil map) skips the rule. An update whose
	// proposal map is empty still has its target epoch checked.
	if updates == nil {
		return nil
	}
	genesisState, ok := UnwrapLedgerState(ls).(GenesisDelegationState)
	if !ok {
		return GenesisDelegationStateUnavailableError{}
	}
	windowState, ok := UnwrapLedgerState(ls).(ClassicProtocolParameterUpdateWindowState)
	if !ok {
		return ClassicProtocolParameterUpdateWindowStateUnavailableError{}
	}
	delegateSet := make(map[Blake2b224]Blake2b224, len(updates))
	for genesisKey := range updates {
		delegateKey, ok, err := genesisState.GenesisDelegateForGenesisKey(
			genesisKey,
			slot,
		)
		if err != nil {
			return err
		}
		if !ok {
			return ProtocolParameterUpdateDelegateError{Delegate: genesisKey}
		}
		delegateSet[genesisKey] = delegateKey
	}
	signedDelegates := witnessKeyHashes(tx.Witnesses())
	for genesisKey := range updates {
		delegateKey := delegateSet[genesisKey]
		if _, ok := signedDelegates[delegateKey]; !ok {
			return ProtocolParameterUpdateWitnessError{Delegate: genesisKey}
		}
	}
	currentEpoch, slotOfNoReturn, err := windowState.ProtocolParameterUpdateWindow(
		slot,
	)
	if err != nil {
		return err
	}
	expectedEpoch := currentEpoch
	forNextEpoch := slot >= slotOfNoReturn
	if forNextEpoch {
		if currentEpoch == ^uint64(0) {
			return errors.New("current epoch overflows next-epoch calculation")
		}
		expectedEpoch++
	}
	if targetEpoch != expectedEpoch {
		return ProtocolParameterUpdateEpochError{
			Current:      currentEpoch,
			Expected:     expectedEpoch,
			Proposed:     targetEpoch,
			ForNextEpoch: forNextEpoch,
		}
	}
	currentVersion, hasCurrentVersion := ProtocolParametersProtocolVersion{}, false
	if provider, ok := pp.(ProtocolParametersProtocolVersionProvider); ok {
		currentVersion = provider.ProtocolParametersProtocolVersion()
		hasCurrentVersion = true
	}
	for _, update := range updates {
		if versionUpdate, ok := update.(ProtocolParameterVersionUpdateProvider); ok {
			proposed := versionUpdate.ProtocolParameterVersionUpdate()
			if proposed != nil {
				if !hasCurrentVersion {
					return ProtocolParameterUpdateProtocolVersionUnavailableError{}
				}
				if !protocolVersionCanFollow(currentVersion, *proposed) {
					return ProtocolParameterUpdateVersionError{
						CurrentMajor:  currentVersion.Major,
						CurrentMinor:  currentVersion.Minor,
						ProposedMajor: proposed.Major,
						ProposedMinor: proposed.Minor,
					}
				}
			}
		}
		versioned, ok := update.(ProtocolParameterUpdateVersionValidator)
		if !ok {
			continue
		}
		if costModels, ok := update.(ProtocolParameterUpdateCostModelProvider); ok &&
			len(costModels.ProtocolParameterUpdateCostModels()) == 0 {
			continue
		}
		if !hasCurrentVersion {
			return ProtocolParameterUpdateProtocolVersionUnavailableError{}
		}
		if err := versioned.ValidateProtocolParameterUpdateVersion(currentVersion); err != nil {
			return err
		}
	}
	return nil
}

// ValidateClassicProtocolParameterUpdateWitnesses requires a witness, vkey
// or bootstrap root, from the current delegate of every proposing genesis key
// that is in the genesis delegation map. It is the UTXOW part of PPUP
// authorization (witsVKeyNeededGenDelegs), which applies to every
// transaction; a proposing key outside the map needs no witness here,
// because rejecting it is the PPUP rule's job.
func ValidateClassicProtocolParameterUpdateWitnesses(
	tx Transaction,
	slot uint64,
	ls LedgerState,
) error {
	_, updates := tx.ProtocolParameterUpdates()
	if len(updates) == 0 {
		return nil
	}
	genesisState, ok := UnwrapLedgerState(ls).(GenesisDelegationState)
	if !ok {
		return GenesisDelegationStateUnavailableError{}
	}
	signed := witnessKeyHashes(tx.Witnesses())
	for genesisKey := range updates {
		delegateKey, ok, err := genesisState.GenesisDelegateForGenesisKey(
			genesisKey,
			slot,
		)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, ok := signed[delegateKey]; !ok {
			return ProtocolParameterUpdateWitnessError{Delegate: genesisKey}
		}
	}
	return nil
}

func protocolVersionCanFollow(
	current ProtocolParametersProtocolVersion,
	proposed ProtocolParametersProtocolVersion,
) bool {
	majorIncrement := current.Major < ^uint(0) &&
		proposed.Major == current.Major+1 && proposed.Minor == 0
	// The minor version is 32 bits wide and its successor is computed in
	// 32 bits, so it wraps from the maximum to zero.
	minorIncrement := proposed.Major == current.Major &&
		current.Minor <= math.MaxUint32 &&
		proposed.Minor == uint(uint32(current.Minor)+1)
	return majorIncrement || minorIncrement
}

// ValidateUnsupportedPlutusExecution fails closed when a transaction requires
// phase-2 Plutus execution in an era that does not implement it.
func ValidateUnsupportedPlutusExecution(tx Transaction, era string) error {
	if !tx.IsValid() {
		return nil
	}
	wits := tx.Witnesses()
	if wits == nil || wits.Redeemers() == nil {
		return nil
	}
	for range wits.Redeemers().Iter() {
		return PlutusScriptValidationUnsupportedError{Era: era}
	}
	return nil
}

// ValidatePlutusScriptResult checks execution against the transaction's
// phase-2 validity declaration.
func ValidatePlutusScriptResult(tx Transaction, err error) error {
	if tx == nil {
		return err
	}
	if tx.IsValid() {
		return err
	}
	var scriptFailure PlutusScriptFailedError
	if errors.As(err, &scriptFailure) {
		return nil
	}
	if err != nil {
		return err
	}
	return UnexpectedPlutusScriptSuccessError{}
}

type scriptRequirement struct {
	hash     ScriptHash
	redeemer RedeemerKey
}

type transactionScriptRequirements struct {
	required  map[ScriptHash]struct{}
	purposes  []scriptRequirement
	explicit  map[ScriptHash]Script
	available map[ScriptHash]Script
	// reference holds the hashes of scripts supplied by a reference script on
	// a spent or reference input.
	reference   map[ScriptHash]struct{}
	nativeOrder []ScriptHash
}

func normalizeAvailableScript(script Script) (Script, error) {
	switch s := script.(type) {
	case NativeScript:
		return s, nil
	case *NativeScript:
		if s == nil {
			return nil, MalformedAuthorizationError{Subject: "nil native script"}
		}
		return *s, nil
	case PlutusV1Script:
		return s, nil
	case *PlutusV1Script:
		if s == nil {
			return nil, MalformedAuthorizationError{Subject: "nil Plutus V1 script"}
		}
		return *s, nil
	case PlutusV2Script:
		return s, nil
	case *PlutusV2Script:
		if s == nil {
			return nil, MalformedAuthorizationError{Subject: "nil Plutus V2 script"}
		}
		return *s, nil
	case PlutusV3Script:
		return s, nil
	case *PlutusV3Script:
		if s == nil {
			return nil, MalformedAuthorizationError{Subject: "nil Plutus V3 script"}
		}
		return *s, nil
	case PlutusV4Script:
		return s, nil
	case *PlutusV4Script:
		if s == nil {
			return nil, MalformedAuthorizationError{Subject: "nil Plutus V4 script"}
		}
		return *s, nil
	default:
		return nil, MalformedAuthorizationError{
			Subject: fmt.Sprintf("unsupported script type %T", script),
		}
	}
}

func addAvailableScript(
	dst map[ScriptHash]Script,
	script Script,
) (ScriptHash, error) {
	normalized, err := normalizeAvailableScript(script)
	if err != nil {
		return ScriptHash{}, err
	}
	hash := normalized.Hash()
	dst[hash] = normalized
	return hash, nil
}

func voterCredential(voter *Voter) (Credential, error) {
	if voter == nil {
		return Credential{}, MalformedAuthorizationError{Subject: "nil voter"}
	}
	credential := Credential{Credential: NewBlake2b224(voter.Hash[:])}
	switch voter.Type {
	case VoterTypeConstitutionalCommitteeHotKeyHash,
		VoterTypeDRepKeyHash,
		VoterTypeStakingPoolKeyHash:
		credential.CredType = CredentialTypeAddrKeyHash
	case VoterTypeConstitutionalCommitteeHotScriptHash,
		VoterTypeDRepScriptHash:
		credential.CredType = CredentialTypeScriptHash
	default:
		return Credential{}, MalformedAuthorizationError{
			Subject: fmt.Sprintf("voter type %d", voter.Type),
		}
	}
	return credential, nil
}

func voterPurposeOrder(voter *Voter) int {
	switch voter.Type {
	case VoterTypeConstitutionalCommitteeHotScriptHash:
		return 0
	case VoterTypeConstitutionalCommitteeHotKeyHash:
		return 1
	case VoterTypeDRepScriptHash:
		return 2
	case VoterTypeDRepKeyHash:
		return 3
	case VoterTypeStakingPoolKeyHash:
		return 4
	default:
		return -1
	}
}

func collectTransactionScriptRequirements(
	tx Transaction,
	ls LedgerState,
) (transactionScriptRequirements, error) {
	ret := transactionScriptRequirements{
		required:  make(map[ScriptHash]struct{}),
		explicit:  make(map[ScriptHash]Script),
		available: make(map[ScriptHash]Script),
		reference: make(map[ScriptHash]struct{}),
	}
	addRequirement := func(hash ScriptHash, tag RedeemerTag, index int) {
		ret.required[hash] = struct{}{}
		//nolint:gosec // transaction collections are bounded
		ret.purposes = append(ret.purposes, scriptRequirement{
			hash:     hash,
			redeemer: RedeemerKey{Tag: tag, Index: uint32(index)},
		})
	}
	addWitnessSet := func(wits TransactionWitnessSet) error {
		if wits == nil {
			return nil
		}
		for _, native := range wits.NativeScripts() {
			hash, err := addAvailableScript(ret.available, native)
			if err != nil {
				return err
			}
			ret.explicit[hash] = ret.available[hash]
			ret.nativeOrder = append(ret.nativeOrder, hash)
		}
		for _, plutus := range wits.PlutusV1Scripts() {
			hash, err := addAvailableScript(ret.available, plutus)
			if err != nil {
				return err
			}
			ret.explicit[hash] = ret.available[hash]
		}
		for _, plutus := range wits.PlutusV2Scripts() {
			hash, err := addAvailableScript(ret.available, plutus)
			if err != nil {
				return err
			}
			ret.explicit[hash] = ret.available[hash]
		}
		for _, plutus := range wits.PlutusV3Scripts() {
			hash, err := addAvailableScript(ret.available, plutus)
			if err != nil {
				return err
			}
			ret.explicit[hash] = ret.available[hash]
		}
		for _, plutus := range PlutusV4ScriptsFromWitnessSet(wits) {
			hash, err := addAvailableScript(ret.available, plutus)
			if err != nil {
				return err
			}
			ret.explicit[hash] = ret.available[hash]
		}
		return nil
	}
	if err := addWitnessSet(tx.Witnesses()); err != nil {
		return ret, err
	}

	resolvedInputs := make(map[transactionInputKey]Utxo, len(tx.Inputs()))
	if ls != nil {
		for _, input := range tx.Inputs() {
			utxo, err := ls.UtxoById(input)
			if err != nil {
				// BadInputsUtxo reports unresolved consumed inputs before script
				// evaluation. Preserve that error precedence here.
				continue
			}
			resolvedInputs[newTransactionInputKey(input)] = utxo
			if utxo.Output != nil && utxo.Output.ScriptRef() != nil {
				hash, err := addAvailableScript(
					ret.available,
					utxo.Output.ScriptRef(),
				)
				if err != nil {
					return ret, err
				}
				ret.reference[hash] = struct{}{}
			}
		}
		for _, input := range tx.ReferenceInputs() {
			utxo, err := ls.UtxoById(input)
			if err != nil {
				return ret, ReferenceInputResolutionError{
					Input: input,
					Err:   err,
				}
			}
			if utxo.Output != nil && utxo.Output.ScriptRef() != nil {
				hash, err := addAvailableScript(
					ret.available,
					utxo.Output.ScriptRef(),
				)
				if err != nil {
					return ret, err
				}
				ret.reference[hash] = struct{}{}
			}
		}
	}

	inputs := append([]TransactionInput(nil), tx.Inputs()...)
	sort.Slice(inputs, func(i, j int) bool {
		if cmp := bytes.Compare(inputs[i].Id().Bytes(), inputs[j].Id().Bytes()); cmp != 0 {
			return cmp < 0
		}
		return inputs[i].Index() < inputs[j].Index()
	})
	for index, input := range inputs {
		utxo, ok := resolvedInputs[newTransactionInputKey(input)]
		if !ok || utxo.Output == nil {
			continue
		}
		addr := utxo.Output.Address()
		if addr.Type()&AddressTypeScriptBit != 0 {
			addRequirement(
				ScriptHash(addr.PaymentKeyHash()),
				RedeemerTagSpend,
				index,
			)
		}
	}

	if mint := tx.AssetMint(); mint != nil {
		policies := mint.Policies()
		sort.Slice(policies, func(i, j int) bool {
			return bytes.Compare(policies[i].Bytes(), policies[j].Bytes()) < 0
		})
		for index, policy := range policies {
			addRequirement(ScriptHash(policy), RedeemerTagMint, index)
		}
	}

	// Alonzo and Babbage admit duplicate certificates, and cardano-ledger
	// gives a duplicate the first occurrence's redeemer index
	// (addUniqueTxCertPurpose in Cardano/Ledger/Alonzo/UTxO.hs). Conway onward
	// rejects duplicates at decode, so this is positional there.
	firstIndexes := make(map[string]int)
	for index, cert := range tx.Certificates() {
		if err := forEachCertificateCredential(cert, func(
			credential Credential,
			requiresWitness bool,
		) {
			if !requiresWitness ||
				credential.CredType != CredentialTypeScriptHash {
				return
			}
			purposeIndex := index
			// A certificate with no logical identity cannot be shown to be a
			// duplicate, so it keeps its own position.
			if key, err := CertificateLogicalKey(cert); err == nil {
				if first, ok := firstIndexes[key]; ok {
					purposeIndex = first
				} else {
					firstIndexes[key] = index
				}
			}
			addRequirement(
				ScriptHash(credential.Credential),
				RedeemerTagCert,
				purposeIndex,
			)
		}); err != nil {
			return ret, err
		}
	}

	// Reward redeemer indices follow cardano-ledger's Withdrawals key order,
	// which is the derived Ord on AccountAddress: (Network, Credential). See
	// AccountAddress and the RewardAccount pattern in
	// libs/cardano-ledger-core/src/Cardano/Ledger/Address.hs, Network in
	// libs/cardano-ledger-core/src/Cardano/Ledger/BaseTypes.hs (Testnet before
	// Mainnet), and Credential in
	// libs/cardano-ledger-core/src/Cardano/Ledger/Credential.hs, whose derived
	// Ord puts ScriptHashObj before KeyHashObj. A script credential therefore
	// sorts ahead of a key credential with the same hash. Address bytes invert
	// that, because the reward header is 0xE_ for a key hash and 0xF_ for a
	// script hash, so sorting on them would give a script withdrawal a
	// different index than the node assigns. voterPurposeOrder below encodes
	// the same script-before-key rule.
	type withdrawalKey struct {
		credential Credential
		network    uint
	}
	withdrawals := make([]withdrawalKey, 0, len(tx.Withdrawals()))
	for addr := range tx.Withdrawals() {
		credential, err := addr.RewardAccountCredential()
		if err != nil {
			return ret, err
		}
		withdrawals = append(withdrawals, withdrawalKey{
			credential: credential,
			network:    addr.NetworkId(),
		})
	}
	credentialOrder := func(credential Credential) int {
		if credential.CredType == CredentialTypeScriptHash {
			return 0
		}
		return 1
	}
	sort.Slice(withdrawals, func(i, j int) bool {
		if withdrawals[i].network != withdrawals[j].network {
			return withdrawals[i].network < withdrawals[j].network
		}
		iOrder := credentialOrder(withdrawals[i].credential)
		jOrder := credentialOrder(withdrawals[j].credential)
		if iOrder != jOrder {
			return iOrder < jOrder
		}
		return bytes.Compare(
			withdrawals[i].credential.Credential[:],
			withdrawals[j].credential.Credential[:],
		) < 0
	})
	for index, entry := range withdrawals {
		credential := entry.credential
		if credential.CredType == CredentialTypeScriptHash {
			addRequirement(
				ScriptHash(credential.Credential),
				RedeemerTagReward,
				index,
			)
		}
	}

	voters := make([]*Voter, 0, len(tx.VotingProcedures()))
	for voter := range tx.VotingProcedures() {
		if _, err := voterCredential(voter); err != nil {
			return ret, err
		}
		voters = append(voters, voter)
	}
	sort.Slice(voters, func(i, j int) bool {
		iOrder := voterPurposeOrder(voters[i])
		jOrder := voterPurposeOrder(voters[j])
		if iOrder != jOrder {
			return iOrder < jOrder
		}
		return bytes.Compare(voters[i].Hash[:], voters[j].Hash[:]) < 0
	})
	for index, voter := range voters {
		credential, err := voterCredential(voter)
		if err != nil {
			return ret, err
		}
		if credential.CredType == CredentialTypeScriptHash {
			addRequirement(
				ScriptHash(credential.Credential),
				RedeemerTagVoting,
				index,
			)
		}
	}

	for index, proposal := range tx.ProposalProcedures() {
		if proposal == nil {
			return ret, MalformedAuthorizationError{
				Subject: "nil proposal procedure",
			}
		}
		govAction := proposal.GovAction()
		if govAction == nil {
			return ret, MalformedAuthorizationError{
				Subject: "nil governance action",
			}
		}
		if actionWithPolicy, ok := govAction.(GovActionWithPolicy); ok {
			policyHash := actionWithPolicy.GetPolicyHash()
			if len(policyHash) == Blake2b224Size {
				var hash ScriptHash
				copy(hash[:], policyHash)
				addRequirement(hash, RedeemerTagProposing, index)
			} else if policyHash != nil {
				// Present but invalid length - fail fast to surface upstream bugs
				return ret, fmt.Errorf(
					"malformed governance policy hash: got %d bytes, want %d",
					len(policyHash),
					Blake2b224Size,
				)
			}
		}
	}
	return ret, nil
}

// NativeScriptsForValidation returns all explicit native scripts plus every
// native reference script required by a concrete transaction purpose. The
// latter must be evaluated even though it is not carried in the witness set.
func NativeScriptsForValidation(
	tx Transaction,
	ls LedgerState,
) ([]NativeScript, error) {
	requirements, err := collectTransactionScriptRequirements(tx, ls)
	if err != nil {
		return nil, err
	}
	needed := make(map[ScriptHash]NativeScript)
	for _, hash := range requirements.nativeOrder {
		if script, ok := requirements.explicit[hash].(NativeScript); ok {
			needed[hash] = script
		}
	}
	for hash := range requirements.required {
		if script, ok := requirements.available[hash].(NativeScript); ok {
			needed[hash] = script
		}
	}
	hashes := make([]ScriptHash, 0, len(needed))
	for hash := range needed {
		hashes = append(hashes, hash)
	}
	sort.Slice(hashes, func(i, j int) bool {
		return bytes.Compare(hashes[i][:], hashes[j][:]) < 0
	})
	ret := make([]NativeScript, 0, len(hashes))
	for _, hash := range hashes {
		ret = append(ret, needed[hash])
	}
	return ret, nil
}

// ValidateScriptWitnesses checks script availability and requires the exact
// redeemer pointer for every Plutus purpose. Native purposes reject a redeemer
// at that pointer and are evaluated separately, including reference scripts.
func ValidateScriptWitnesses(tx Transaction, ls LedgerState) error {
	if err := ValidateWithdrawalAddresses(tx.Withdrawals()); err != nil {
		return err
	}
	if ls == nil {
		// Without ledger state a reference script cannot be resolved, so every
		// requirement it would have satisfied would be reported missing. Main
		// returned early here and this keeps that contract rather than
		// tightening it as a side effect.
		return nil
	}
	requirements, err := collectTransactionScriptRequirements(tx, ls)
	if err != nil {
		return err
	}
	for required := range requirements.required {
		if _, ok := requirements.available[required]; !ok {
			return MissingScriptWitnessesError{ScriptHash: required}
		}
	}
	for provided := range requirements.explicit {
		_, needed := requirements.required[provided]
		_, byReference := requirements.reference[provided]
		if !needed || byReference {
			// A witness-set script with no script purpose is extraneous, as
			// is one a reference script already supplies: the reference
			// removes those from the needed set before comparing (extra =
			// sReceived minus (sNeeded minus sRefs)). See
			// validateMissingScripts in
			// eras/shelley/impl/src/Cardano/Ledger/Shelley/Rules/Utxow.hs and
			// babbageMissingScripts in
			// eras/babbage/impl/src/Cardano/Ledger/Babbage/Rules/Utxow.hs,
			// which both fail on sProvided minus the needed set. Tag-0
			// registration creates no purpose, so a script matching its
			// credential lands here.
			return ExtraneousScriptWitnessesError{ScriptHash: provided}
		}
	}

	redeemers := map[RedeemerKey]struct{}{}
	if wits := tx.Witnesses(); wits != nil && wits.Redeemers() != nil {
		for key := range wits.Redeemers().Iter() {
			redeemers[key] = struct{}{}
		}
	}
	for _, purpose := range requirements.purposes {
		available := requirements.available[purpose.hash]
		_, hasRedeemer := redeemers[purpose.redeemer]
		if _, isPlutus := PlutusScriptVersion(available); isPlutus {
			if !hasRedeemer {
				return MissingRedeemerForScriptError{
					ScriptHash:  purpose.hash,
					Tag:         purpose.redeemer.Tag,
					Index:       purpose.redeemer.Index,
					RedeemerKey: purpose.redeemer,
				}
			}
			continue
		}
		if _, isNative := available.(NativeScript); isNative && hasRedeemer {
			return ExtraneousRedeemerError{RedeemerKey: purpose.redeemer}
		}
	}
	return nil
}

// UsedPlutusVersions returns the languages of Plutus scripts needed by a
// transaction's script purposes. Unused witness and reference scripts do not
// require cost models.
func UsedPlutusVersions(
	tx Transaction,
	ls LedgerState,
) (map[uint]struct{}, error) {
	requirements, err := collectTransactionScriptRequirements(tx, ls)
	if err != nil {
		return nil, err
	}
	used := make(map[uint]struct{})
	for _, purpose := range requirements.purposes {
		if script, ok := requirements.available[purpose.hash]; ok {
			if version, isPlutus := PlutusScriptVersion(script); isPlutus {
				used[version] = struct{}{}
			}
		}
	}
	return used, nil
}

// ValidateExactExtraneousRedeemers rejects every supplied redeemer that does
// not point to a needed Plutus script purpose. Missing redeemers are reported
// by ValidateScriptWitnesses earlier in UTXOW rule order.
func ValidateExactExtraneousRedeemers(
	tx Transaction,
	ls LedgerState,
) error {
	witnesses := tx.Witnesses()
	if witnesses == nil || witnesses.Redeemers() == nil {
		return nil
	}
	requirements, err := collectTransactionScriptRequirements(tx, ls)
	if err != nil {
		// Other UTXOW rules own malformed withdrawals and unresolved regular
		// inputs. Preserve the bounds-only result when this helper cannot
		// derive purposes because of such an earlier error.
		return ValidateExtraneousRedeemers(tx)
	}
	needed := make(map[RedeemerKey]struct{}, len(requirements.purposes))
	for _, purpose := range requirements.purposes {
		if script, ok := requirements.available[purpose.hash]; ok {
			if _, isPlutus := PlutusScriptVersion(script); isPlutus {
				needed[purpose.redeemer] = struct{}{}
			}
		}
	}
	for provided := range witnesses.Redeemers().Iter() {
		if _, ok := needed[provided]; !ok {
			return ExtraneousRedeemerError{RedeemerKey: provided}
		}
	}
	return nil
}

// ValidateSpendingDatums applies the UTXOW datum checks of Alonzo through
// Conway: the datums Plutus spending inputs require, and the datums the
// witness set may carry. Alonzo Rules/Utxow.hs reports a missing datum and an
// unjustified one independently, so when both fail the result joins both
// errors.
func ValidateSpendingDatums(tx Transaction, ls LedgerState) error {
	requiredErr := ValidateRequiredSpendingDatums(tx, ls)
	var missing MissingDatumForSpendingScriptError
	if requiredErr != nil && !errors.As(requiredErr, &missing) {
		// The script requirements could not be derived, and the
		// supplemental check would fail on the same derivation.
		return requiredErr
	}
	return joinFailures(requiredErr, ValidateSupplementalDatums(tx, ls))
}

// joinFailures returns nil, the one non-nil error, or all of them joined. A
// rule that reports independent failures keeps the concrete type of a single
// failure, which callers may switch on.
func joinFailures(errs ...error) error {
	var failures []error
	for _, err := range errs {
		if err != nil {
			failures = append(failures, err)
		}
	}
	switch len(failures) {
	case 0:
		return nil
	case 1:
		return failures[0]
	default:
		return errors.Join(failures...)
	}
}

// ValidateRequiredSpendingDatums checks datum-hash spending inputs locked by
// Plutus scripts. These datums are required by UTXOW regardless of the
// transaction's phase-2 validity flag.
func ValidateRequiredSpendingDatums(tx Transaction, ls LedgerState) error {
	if ls == nil {
		return nil
	}
	requirements, err := collectTransactionScriptRequirements(tx, ls)
	if err != nil {
		return err
	}
	return ValidateRequiredSpendingDatumsWithAvailableScripts(
		tx,
		ls,
		requirements.available,
	)
}

// ValidateRequiredSpendingDatumsWithAvailableScripts checks datum-hash
// spending inputs against a caller-provided script set. It is used when an era
// makes scripts available across transaction levels while datum witnesses stay
// local to one level.
func ValidateRequiredSpendingDatumsWithAvailableScripts(
	tx Transaction,
	ls LedgerState,
	available map[ScriptHash]Script,
) error {
	if ls == nil {
		return nil
	}
	witnessDatums := make(map[Blake2b256]struct{})
	if witnesses := tx.Witnesses(); witnesses != nil {
		for _, datum := range witnesses.PlutusData() {
			witnessDatums[datum.Hash()] = struct{}{}
		}
	}
	// Alonzo Rules/Utxow.hs missingRequiredDatums reports an input with no
	// datum hash (UnspendableUTxONoDatumHash) and a datum hash with no
	// witness datum (MissingRequiredDatums) as separate failures, so the
	// first input of each kind is reported.
	var noDatumHash, missingWitness error
	for _, input := range tx.Inputs() {
		utxo, err := ResolveInputUtxo(ls, input)
		if err != nil || utxo.Output == nil {
			continue
		}
		address := utxo.Output.Address()
		if address.Type()&AddressTypeScriptBit == 0 {
			continue
		}
		scriptHash := ScriptHash(address.PaymentKeyHash())
		plutusScript, found := available[scriptHash]
		if !found {
			continue
		}
		version, isPlutus := PlutusScriptVersion(plutusScript)
		if !isPlutus {
			continue
		}
		if utxo.Output.Datum() != nil {
			continue
		}
		datumHash := utxo.Output.DatumHash()
		if datumHash == nil {
			if version > 1 || noDatumHash != nil {
				continue
			}
			noDatumHash = MissingDatumForSpendingScriptError{
				ScriptHash: scriptHash,
				Input:      input,
			}
			continue
		}
		if _, found := witnessDatums[*datumHash]; !found &&
			missingWitness == nil {
			missingWitness = MissingDatumForSpendingScriptError{
				ScriptHash: scriptHash,
				Input:      input,
			}
		}
	}
	return joinFailures(noDatumHash, missingWitness)
}

// ValidateSupplementalDatums checks that witness datums are justified by a
// Plutus spending input, datum-hash output, reference input, or collateral
// return.
func ValidateSupplementalDatums(tx Transaction, ls LedgerState) error {
	witnesses := tx.Witnesses()
	if witnesses == nil || len(witnesses.PlutusData()) == 0 {
		return nil
	}
	requirements, err := collectTransactionScriptRequirements(tx, ls)
	if err != nil {
		return err
	}
	return ValidateSupplementalDatumsWithAvailableScripts(
		tx,
		ls,
		requirements.available,
	)
}

// ValidateSupplementalDatumsWithAvailableScripts checks witness datums
// against a caller-provided script set. Datum hashes and witnesses remain
// scoped to tx.
func ValidateSupplementalDatumsWithAvailableScripts(
	tx Transaction,
	ls LedgerState,
	available map[ScriptHash]Script,
) error {
	return ValidateSupplementalDatumsWithExtraBodies(tx, ls, available, nil)
}

// ValidateSupplementalDatumsWithExtraBodies checks tx's witness datums like
// ValidateSupplementalDatumsWithAvailableScripts, and also accepts the datum
// hashes of every extra body's outputs, collateral return and resolved
// reference inputs. This is the Babbage supplemental set of each extra body,
// which cardano-ledger's getDijkstraSupplementalDataHashes adds for the
// sub-transactions of a top-level transaction. Spending inputs of extra
// bodies do not justify a datum.
func ValidateSupplementalDatumsWithExtraBodies(
	tx Transaction,
	ls LedgerState,
	available map[ScriptHash]Script,
	extra []Transaction,
) error {
	witnesses := tx.Witnesses()
	if witnesses == nil || len(witnesses.PlutusData()) == 0 {
		return nil
	}
	justified := make(map[Blake2b256]struct{})
	addDatumHash := func(output TransactionOutput) {
		if output == nil || output.Datum() != nil {
			return
		}
		if hash := output.DatumHash(); hash != nil {
			justified[*hash] = struct{}{}
		}
	}
	for _, input := range tx.Inputs() {
		if ls == nil {
			break
		}
		utxo, err := ResolveInputUtxo(ls, input)
		if err != nil || utxo.Output == nil {
			continue
		}
		address := utxo.Output.Address()
		if address.Type()&AddressTypeScriptBit == 0 {
			continue
		}
		scriptHash := ScriptHash(address.PaymentKeyHash())
		if plutusScript, found := available[scriptHash]; found {
			if _, isPlutus := PlutusScriptVersion(plutusScript); isPlutus {
				addDatumHash(utxo.Output)
			}
		}
	}
	addBabbageSupplementalHashes := func(body Transaction) {
		for _, output := range body.Outputs() {
			addDatumHash(output)
		}
		for _, input := range body.ReferenceInputs() {
			if ls == nil {
				break
			}
			utxo, err := ResolveInputUtxo(ls, input)
			if err != nil || utxo.Output == nil {
				continue
			}
			addDatumHash(utxo.Output)
		}
		addDatumHash(body.CollateralReturn())
	}
	addBabbageSupplementalHashes(tx)
	for _, body := range extra {
		if body != nil {
			addBabbageSupplementalHashes(body)
		}
	}

	var supplemental []Blake2b256
	for _, datum := range witnesses.PlutusData() {
		hash := datum.Hash()
		if _, found := justified[hash]; !found {
			supplemental = append(supplemental, hash)
		}
	}
	if len(supplemental) != 0 {
		sort.Slice(supplemental, func(i, j int) bool {
			return bytes.Compare(supplemental[i][:], supplemental[j][:]) < 0
		})
		return NotAllowedSupplementalDatumsError{DatumHashes: supplemental}
	}
	return nil
}

// ValidateExtraneousRedeemers checks that every redeemer in the
// transaction's witness set has a tag/index that maps to a real script
// purpose: a spending redeemer must index an existing input, a minting
// redeemer an existing (distinct, sorted) mint policy, a certifying
// redeemer an existing certificate, a reward redeemer an existing
// withdrawal, a voting redeemer an existing voter, and a proposing redeemer
// an existing proposal procedure. Any redeemer whose index is out of range
// for its tag's category, or whose tag is not one of the above (e.g.
// RedeemerTagGuarding, which this shared check always treats as
// extraneous), causes ExtraneousRedeemerError to be returned for that
// redeemer. Eras that define additional redeemer purposes (e.g. Dijkstra's
// guarding redeemers) must check for and accept those before delegating the
// remaining redeemers to this function, since it fails closed on anything
// it doesn't recognize.
func ValidateExtraneousRedeemers(tx Transaction) error {
	wits := tx.Witnesses()
	if wits == nil {
		return nil
	}
	redeemers := wits.Redeemers()
	if redeemers == nil {
		return nil
	}

	// Get counts for each purpose type
	inputCount := len(tx.Inputs())
	certCount := len(tx.Certificates())
	withdrawalCount := len(tx.Withdrawals())
	proposalCount := len(tx.ProposalProcedures())

	// Count distinct mint policies
	mintPolicyCount := 0
	if mint := tx.AssetMint(); mint != nil {
		mintPolicyCount = mint.PolicyCount()
	}

	// Count voters (each voter is a separate purpose index)
	voterCount := 0
	if votingProcs := tx.VotingProcedures(); votingProcs != nil {
		voterCount = len(votingProcs)
	}

	// Check each redeemer
	for redeemerKey := range redeemers.Iter() {
		var maxIndex uint64
		switch redeemerKey.Tag {
		case RedeemerTagSpend:
			maxIndex = countToUint64(inputCount)
		case RedeemerTagMint:
			maxIndex = countToUint64(mintPolicyCount)
		case RedeemerTagCert:
			maxIndex = countToUint64(certCount)
		case RedeemerTagReward:
			maxIndex = countToUint64(withdrawalCount)
		case RedeemerTagVoting:
			maxIndex = countToUint64(voterCount)
		case RedeemerTagProposing:
			maxIndex = countToUint64(proposalCount)
		case RedeemerTagGuarding:
			return ExtraneousRedeemerError{RedeemerKey: redeemerKey}
		default:
			// Any unrecognized tag doesn't map to a purpose this shared
			// check understands.
			return ExtraneousRedeemerError{RedeemerKey: redeemerKey}
		}

		if uint64(redeemerKey.Index) >= maxIndex {
			return ExtraneousRedeemerError{RedeemerKey: redeemerKey}
		}
	}

	return nil
}

// countToUint64 converts a collection length for comparison with a wire-width
// index. Collection lengths are non-negative and cannot exceed uint64.
func countToUint64(count int) uint64 {
	if count <= 0 {
		return 0
	}
	return uint64(count) //nolint:gosec // count is derived from len
}

// ValidateRedeemerAndScriptWitnesses performs lightweight checks between redeemers and Plutus scripts.
func ValidateRedeemerAndScriptWitnesses(tx Transaction, ls LedgerState) error {
	wits := tx.Witnesses()
	redeemerCount := 0
	if wits != nil {
		if r := wits.Redeemers(); r != nil {
			for range r.Iter() {
				redeemerCount++
			}
		}
	}
	hasPlutus := false
	if wits != nil {
		if len(wits.PlutusV1Scripts()) > 0 || len(wits.PlutusV2Scripts()) > 0 ||
			len(wits.PlutusV3Scripts()) > 0 ||
			len(PlutusV4ScriptsFromWitnessSet(wits)) > 0 {
			hasPlutus = true
		}
	}

	// If there are inputs (reference or regular) and a LedgerState is provided,
	// resolve them to detect Plutus reference scripts. Per CIP-33, ScriptRef can
	// be provided via both reference inputs AND regular (spent) inputs.
	hasPlutusReference := false
	if ls != nil {
		// Check reference inputs
		for _, refInput := range tx.ReferenceInputs() {
			utxo, err := ls.UtxoById(refInput)
			if err != nil {
				return ReferenceInputResolutionError{Input: refInput, Err: err}
			}
			if utxo.Output == nil {
				continue
			}
			script := utxo.Output.ScriptRef()
			if script == nil {
				continue
			}
			if _, ok := PlutusScriptVersion(script); ok {
				hasPlutusReference = true
			}
			if hasPlutusReference {
				break
			}
		}
		// Check regular inputs if not found in reference inputs
		if !hasPlutusReference {
			for _, input := range tx.Inputs() {
				utxo, err := ls.UtxoById(input)
				if err != nil {
					// Skip errors - BadInputsUtxo will catch this
					continue
				}
				if utxo.Output == nil {
					continue
				}
				script := utxo.Output.ScriptRef()
				if script == nil {
					continue
				}
				if _, ok := PlutusScriptVersion(script); ok {
					hasPlutusReference = true
				}
				if hasPlutusReference {
					break
				}
			}
		}
	}

	// Check witness PlutusData (datums)
	hasWitnessPlutusData := false
	if wits != nil {
		if len(wits.PlutusData()) > 0 {
			hasWitnessPlutusData = true
		}
	}

	// ScriptDataHash covers redeemers, datums, and language views.
	// It's valid to have ScriptDataHash with no redeemers if there are witness datums.
	if tx.ScriptDataHash() != nil && redeemerCount == 0 &&
		!hasWitnessPlutusData {
		return MissingRedeemersForScriptDataHashError{}
	}
	if redeemerCount > 0 && !hasPlutus && !hasPlutusReference {
		return MissingPlutusScriptWitnessesError{}
	}
	if redeemerCount == 0 && hasPlutus {
		return ExtraneousPlutusScriptWitnessesError{}
	}
	return nil
}

// EncodeLangViews encodes language views per the Cardano ledger specification.
// For PlutusV1, the tag is double-serialized and the cost model uses indefinite-length list.
// For PlutusV2+, the tag is single-serialized and the cost model uses definite-length list.
// The map is sorted by "shortLex" order (length first, then lexicographic).
func EncodeLangViews(
	usedVersions map[uint]struct{},
	costModels map[uint][]int64,
) ([]byte, error) {
	type langView struct {
		tag    []byte
		params []byte
	}

	views := make([]langView, 0, len(usedVersions))

	for version := range usedVersions {
		switch version {
		case 0, 1, 2, 3:
		default:
			return nil, fmt.Errorf(
				"unsupported Plutus version for lang views: %d",
				version,
			)
		}

		costModel, ok := costModels[version]
		if !ok {
			return nil, fmt.Errorf(
				"missing cost model for Plutus version: %d",
				version,
			)
		}

		var tag []byte
		var params []byte
		var err error

		switch version {
		case 0: // PlutusV1
			// Tag is double-serialized: serialize(serialize(0)) => 0x4100.
			tag = []byte{0x41, 0x00}
		case 1, 2, 3: // PlutusV2, PlutusV3, PlutusV4
			// Tags are single-byte CBOR encodings for small unsigned ints.
			tag = []byte{byte(version)}
		default:
			return nil, fmt.Errorf(
				"unsupported Plutus version for lang views: %d",
				version,
			)
		}
		params, err = langViewParams(version, costModel)
		if err != nil {
			return nil, err
		}

		views = append(views, langView{tag: tag, params: params})
	}

	// Sort by "shortLex" order (length first, then lexicographic)
	sort.Slice(views, func(i, j int) bool {
		return ShortLex(views[i].tag, views[j].tag) < 0
	})

	totalSize := 1
	for _, v := range views {
		totalSize += len(v.tag) + len(v.params)
	}

	// Encode as a map with map length prefix
	result := make([]byte, 0, totalSize)
	// Encode map length (definite-length map)
	if len(views) < 24 {
		//nolint:gosec // len < 24
		result = append(result, 0xa0+byte(len(views)))
	} else {
		result = append(result, 0xb8, byte(len(views))) //nolint:gosec // len < 256
	}

	// Append key-value pairs in sorted order
	for _, v := range views {
		result = append(result, v.tag...)
		result = append(result, v.params...)
	}

	return result, nil
}

// langViewParamsMemoMax bounds langViewParamsMemo. A chain has a handful of
// distinct cost models in force at once, so this is never reached in practice;
// a full memo is emptied rather than evicted from.
const langViewParamsMemoMax = 16

type langViewParamsEntry struct {
	version   uint
	costModel []int64
	params    []byte
}

// langViewParamsMemo holds encoded language-view parameters by content. Every
// script data hash check encodes the cost models of the languages its
// transaction uses, and the cost models change only with the protocol
// parameters, so the encoding is almost always one already made.
var langViewParamsMemo struct {
	// Mutex guards entries.
	sync.Mutex
	entries []langViewParamsEntry
}

// langViewParams returns the encoded language-view parameters of costModel for
// version: for PlutusV1 an indefinite-length list wrapped in a byte string
// ("double bagging"), for later versions a definite-length list. The result is
// shared and must not be modified.
func langViewParams(version uint, costModel []int64) ([]byte, error) {
	langViewParamsMemo.Lock()
	for _, entry := range langViewParamsMemo.entries {
		// CBOR encodes a nil slice as null and an empty one as an empty
		// array, so nil-ness is part of the key.
		if entry.version == version &&
			(entry.costModel == nil) == (costModel == nil) &&
			slices.Equal(entry.costModel, costModel) {
			langViewParamsMemo.Unlock()
			return entry.params, nil
		}
	}
	langViewParamsMemo.Unlock()

	var params []byte
	if version == 0 {
		indefList := make(cbor.IndefLengthList, len(costModel))
		for i, v := range costModel {
			indefList[i] = any(v)
		}
		indefBytes, err := cbor.Encode(indefList)
		if err != nil {
			return nil, err
		}
		params, err = cbor.Encode(indefBytes)
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		params, err = cbor.Encode(costModel)
		if err != nil {
			return nil, err
		}
	}

	langViewParamsMemo.Lock()
	if len(langViewParamsMemo.entries) >= langViewParamsMemoMax {
		langViewParamsMemo.entries = nil
	}
	langViewParamsMemo.entries = append(langViewParamsMemo.entries,
		langViewParamsEntry{
			version:   version,
			costModel: slices.Clone(costModel),
			params:    params,
		})
	langViewParamsMemo.Unlock()
	return params, nil
}

// ShortLex compares byte slices by length first, then lexicographically
func ShortLex(a, b []byte) int {
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	for i := range a {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}
