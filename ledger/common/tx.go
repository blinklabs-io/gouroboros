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

// Related files:
//   - state.go: LedgerState interface for UTxO queries
//   - witness.go: TransactionWitnessSet returned by Witnesses()
//   - utxo.go: Utxo type returned by Produced()
//   - ledger/{era}/shelley.go: Era-specific Transaction implementations
//   - rules.go: Validation rules that operate on Transaction

import (
	"fmt"
	"iter"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

type Transaction interface {
	TransactionBody
	Type() int
	Cbor() []byte
	Hash() Blake2b256
	// LeiosHash returns the Blake2b-256 hash of the transaction's CBOR.
	// Implementations recompute it on every call rather than caching it on
	// the transaction: era transaction types are copied by value, so an
	// in-struct cache cannot be populated safely from a shared receiver.
	LeiosHash() Blake2b256
	Metadata() TransactionMetadatum
	AuxiliaryData() AuxiliaryData
	IsValid() bool
	Consumed() []TransactionInput
	Produced() []Utxo
	Witnesses() TransactionWitnessSet
}

type TransactionBody interface {
	Cbor() []byte
	Fee() *big.Int
	Id() Blake2b256
	Inputs() []TransactionInput
	Outputs() []TransactionOutput
	TTL() uint64
	// ProtocolParameterUpdates returns the update's target epoch and
	// proposals, or a nil map when the transaction carries no update. An
	// update with no proposals returns an empty, non-nil map.
	ProtocolParameterUpdates() (uint64, map[Blake2b224]ProtocolParameterUpdate)
	ValidityIntervalStart() uint64
	ReferenceInputs() []TransactionInput
	Collateral() []TransactionInput
	CollateralReturn() TransactionOutput
	TotalCollateral() *big.Int
	Certificates() []Certificate
	Withdrawals() map[*Address]*big.Int
	AuxDataHash() *Blake2b256
	RequiredSigners() []Blake2b224
	AssetMint() *MultiAsset[MultiAssetTypeMint]
	ScriptDataHash() *Blake2b256
	VotingProcedures() VotingProcedures
	ProposalProcedures() []ProposalProcedure
	CurrentTreasuryValue() *big.Int
	Donation() *big.Int
	// Utxorpc is the legacy conversion, an alias for UtxorpcV1Alpha. Use
	// TransactionBodyUtxorpcV1Alpha (or TransactionUtxorpcV1Alpha for a
	// Transaction) for the explicit v1alpha conversion.
	Utxorpc() (*utxorpc.Tx, error)
}

// TransactionOutputsAndCollateralReturn returns the UTXO outputs that are
// subject to all-output predicates in Babbage and later eras.
func TransactionOutputsAndCollateralReturn(
	tx Transaction,
) []TransactionOutput {
	outputs := tx.Outputs()
	if collateralReturn := tx.CollateralReturn(); collateralReturn != nil {
		outputs = append(
			append([]TransactionOutput(nil), outputs...),
			collateralReturn,
		)
	}
	return outputs
}

// TransactionWithValidityIntervalUpperBound is implemented by transactions
// and transaction bodies that can distinguish an absent upper validity bound
// from an explicitly encoded bound of zero.
//
// TTL predates optional validity intervals and cannot represent that
// distinction by itself. Consumers should use
// TransactionValidityIntervalUpperBound when presence affects validation.
type TransactionWithValidityIntervalUpperBound interface {
	ValidityIntervalUpperBound() (uint64, bool)
}

// TransactionWithValidityIntervalLowerBound is implemented by transactions
// and transaction bodies that can distinguish an absent lower validity bound
// from an explicitly encoded bound of zero.
type TransactionWithValidityIntervalLowerBound interface {
	ValidityIntervalLowerBound() (uint64, bool)
}

// TransactionValidityIntervalLowerBound returns the lower validity bound and
// whether transaction-body key 8 is present. A decoded explicit zero remains
// distinguishable from an absent bound.
func TransactionValidityIntervalLowerBound(
	tx TransactionBody,
) (uint64, bool) {
	if txWithLowerBound, ok := tx.(TransactionWithValidityIntervalLowerBound); ok {
		return txWithLowerBound.ValidityIntervalLowerBound()
	}
	lowerBound := tx.ValidityIntervalStart()
	if lowerBound != 0 {
		return lowerBound, true
	}
	if txWithPresence, ok := tx.(interface {
		ValidityIntervalLowerBoundPresent() bool
	}); ok {
		return lowerBound, txWithPresence.ValidityIntervalLowerBoundPresent()
	}
	return lowerBound, transactionBodyFieldPresent(tx.Cbor(), 8)
}

func transactionBodyFieldPresent(cborData []byte, field uint) bool {
	if len(cborData) == 0 {
		return false
	}
	if bodyFields, _, err := cbor.DecodeRawMap[uint](cborData); err == nil {
		_, present := bodyFields[field]
		return present
	}
	var txFields []cbor.RawMessage
	if _, err := cbor.Decode(cborData, &txFields); err != nil ||
		len(txFields) == 0 {
		return false
	}
	bodyFields, _, err := cbor.DecodeRawMap[uint](txFields[0])
	if err != nil {
		return false
	}
	_, present := bodyFields[field]
	return present
}

// TransactionValidityIntervalUpperBound returns the upper validity bound and
// whether it is present. Implementations that do not expose presence retain the
// legacy behavior where a non-zero TTL is treated as present.
func TransactionValidityIntervalUpperBound(
	tx TransactionBody,
) (uint64, bool) {
	if txWithUpperBound, ok := tx.(TransactionWithValidityIntervalUpperBound); ok {
		return txWithUpperBound.ValidityIntervalUpperBound()
	}
	upperBound := tx.TTL()
	return upperBound, upperBound != 0
}

// TransactionWithCurrentTreasuryValuePresence is implemented by transactions
// and transaction bodies that can distinguish an absent current treasury value
// from an explicitly encoded value of zero.
type TransactionWithCurrentTreasuryValuePresence interface {
	CurrentTreasuryValuePresent() bool
}

// TransactionWithTotalCollateralPresence exposes whether body key 17 was
// present, including an explicitly encoded zero value.
type TransactionWithTotalCollateralPresence interface {
	TotalCollateralPresent() bool
}

// TransactionTotalCollateralPresent preserves decoded key-17 presence while
// treating nonzero totals from legacy and programmatic implementations as
// present.
func TransactionTotalCollateralPresent(tx TransactionBody) bool {
	if value := tx.TotalCollateral(); value == nil {
		return false
	} else if value.Sign() != 0 {
		return true
	}
	withPresence, ok := tx.(TransactionWithTotalCollateralPresence)
	return ok && withPresence.TotalCollateralPresent()
}

// TransactionCurrentTreasuryValuePresent reports whether a transaction body's
// current treasury value is present. A nonzero value implies presence for
// legacy implementations. Zero is present only when the optional presence
// capability reports it explicitly, so legacy implementations that return a
// non-nil zero value for an absent field remain compatible.
func TransactionCurrentTreasuryValuePresent(tx TransactionBody) bool {
	value := tx.CurrentTreasuryValue()
	if value == nil {
		return false
	}
	if value.Sign() != 0 {
		return true
	}
	txWithPresence, ok := tx.(TransactionWithCurrentTreasuryValuePresence)
	return ok && txWithPresence.CurrentTreasuryValuePresent()
}

type TransactionInput interface {
	Id() Blake2b256
	Index() uint32
	String() string
	// Utxorpc is the legacy conversion, an alias for UtxorpcV1Alpha. Use
	// TransactionInputUtxorpcV1Alpha for the explicit v1alpha conversion.
	Utxorpc() (*utxorpc.TxInput, error)
	ToPlutusData() data.PlutusData
}

type TransactionOutput interface {
	Address() Address
	Amount() *big.Int
	Assets() *MultiAsset[MultiAssetTypeOutput]
	Datum() *Datum
	DatumHash() *Blake2b256
	Cbor() []byte
	// Utxorpc is the legacy conversion, an alias for UtxorpcV1Alpha. Use
	// TransactionOutputUtxorpcV1Alpha for the explicit v1alpha conversion.
	Utxorpc() (*utxorpc.TxOutput, error)
	ScriptRef() Script
	ToPlutusData() data.PlutusData
	String() string
}

// TransactionOutputCborSize returns the original serialized size when the
// output was decoded from CBOR, falling back to encoding programmatically
// constructed outputs.
func TransactionOutputCborSize(txOut TransactionOutput) (uint64, error) {
	if wireBytes := txOut.Cbor(); len(wireBytes) > 0 {
		return uint64(len(wireBytes)), nil
	}
	encoded, err := cbor.Encode(txOut)
	if err != nil {
		return 0, fmt.Errorf("TransactionOutputCborSize: cbor encode: %w", err)
	}
	return uint64(len(encoded)), nil
}

type TransactionWitnessSet interface {
	Vkey() []VkeyWitness
	NativeScripts() []NativeScript
	Bootstrap() []BootstrapWitness
	PlutusData() []Datum
	PlutusV1Scripts() []PlutusV1Script
	PlutusV2Scripts() []PlutusV2Script
	PlutusV3Scripts() []PlutusV3Script
	Redeemers() TransactionWitnessRedeemers
}

type TransactionWitnessSetWithPlutusV4 interface {
	PlutusV4Scripts() []PlutusV4Script
}

// TransactionWithSubTransactionWitnessSets exposes witness sets whose scripts
// are available to the top-level transaction. Dijkstra sub-transactions can
// provide a script needed by a top-level script purpose.
type TransactionWithSubTransactionWitnessSets interface {
	SubTransactionWitnessSets() []TransactionWitnessSet
}

// TransactionWithSubTransactionBodies exposes sub-transaction bodies in
// ledger-transition order. Dijkstra validates each sub-transaction before the
// top-level transaction.
type TransactionWithSubTransactionBodies interface {
	SubTransactionBodies() []TransactionBody
}

// TransactionWithSubTransactionOutputs exposes outputs created by nested
// transactions. Their reference scripts undergo the same phase-1 admission
// checks as top-level output reference scripts.
type TransactionWithSubTransactionOutputs interface {
	SubTransactionOutputs() []TransactionOutput
}

func PlutusV4ScriptsFromWitnessSet(
	w TransactionWitnessSet,
) []PlutusV4Script {
	if w == nil {
		return nil
	}
	w4, ok := w.(TransactionWitnessSetWithPlutusV4)
	if !ok {
		return nil
	}
	return w4.PlutusV4Scripts()
}

func SubTransactionWitnessSetsFromTransaction(
	t Transaction,
) []TransactionWitnessSet {
	if t == nil {
		return nil
	}
	withSubTxs, ok := t.(TransactionWithSubTransactionWitnessSets)
	if !ok {
		return nil
	}
	return withSubTxs.SubTransactionWitnessSets()
}

func SubTransactionBodiesFromTransaction(
	t Transaction,
) []TransactionBody {
	if t == nil {
		return nil
	}
	withSubTxs, ok := t.(TransactionWithSubTransactionBodies)
	if !ok {
		return nil
	}
	return withSubTxs.SubTransactionBodies()
}

func SubTransactionOutputsFromTransaction(
	t Transaction,
) []TransactionOutput {
	if t == nil {
		return nil
	}
	withSubTxs, ok := t.(TransactionWithSubTransactionOutputs)
	if !ok {
		return nil
	}
	return withSubTxs.SubTransactionOutputs()
}

type TransactionWitnessRedeemers interface {
	Indexes(RedeemerTag) []uint
	Value(uint, RedeemerTag) RedeemerValue
	Iter() iter.Seq2[RedeemerKey, RedeemerValue]
}

type Utxo struct {
	cbor.StructAsArray
	Id     TransactionInput
	Output TransactionOutput
}

// TransactionBodyBase provides a set of functions that return empty values to satisfy the
// TransactionBody interface. It also provides functionality for generating a transaction hash
// and storing/retrieving the original CBOR
type TransactionBodyBase struct {
	cbor.DecodeStoreCbor
	hash                              Blake2b256Cache
	validityIntervalLowerBoundPresent bool
	// Set once a decoder or SetValidityIntervalLowerBoundPresence has
	// recorded key 8, making validityIntervalLowerBoundPresent authoritative.
	validityIntervalLowerBoundRecorded bool
	validityIntervalUpperBoundPresent  bool
	currentTreasuryValuePresent        bool
	networkIdPresent                   bool
	totalCollateralPresent             bool
}

type transactionBodyFieldPresence struct {
	validityIntervalLowerBound bool
	validityIntervalUpperBound bool
	currentTreasuryValue       bool
	networkId                  bool
	totalCollateral            bool
}

// ValidateMapFields checks required, non-empty collection, and positive
// integer fields in a decoded ledger CBOR map. It is used where typed decoding
// would collapse an absent field and an explicitly empty collection to the
// same Go value.
func ValidateMapFields(
	cborData []byte,
	requiredFields []uint,
	nonEmptyFields []uint,
	unsupportedFields []uint,
	positiveFields ...uint,
) error {
	fields, _, err := cbor.DecodeRawMapView[uint](cborData)
	if err != nil {
		return fmt.Errorf(
			"ValidateMapFields: cbor decode raw map view: %w",
			err,
		)
	}
	return ValidateDecodedMapFields(
		fields,
		requiredFields,
		nonEmptyFields,
		unsupportedFields,
		positiveFields...,
	)
}

// ValidateDecodedMapFields applies the ledger field checks to an existing map.
func ValidateDecodedMapFields[K uint | uint64](
	fields map[K]cbor.RawMessage,
	requiredFields []K,
	nonEmptyFields []K,
	unsupportedFields []K,
	positiveFields ...K,
) error {
	for _, field := range requiredFields {
		value, ok := fields[field]
		if !ok {
			return fmt.Errorf("required CBOR map field %d is missing", field)
		}
		if len(value) == 1 && value[0] == 0xf6 {
			return fmt.Errorf(
				"required CBOR map field %d must not be null",
				field,
			)
		}
		if len(value) == 1 && value[0] == 0xf7 {
			return fmt.Errorf(
				"required CBOR map field %d must not be undefined",
				field,
			)
		}
	}
	for _, field := range unsupportedFields {
		if _, ok := fields[field]; ok {
			return fmt.Errorf("unsupported CBOR map field %d", field)
		}
	}
	for _, field := range nonEmptyFields {
		data, ok := fields[field]
		if !ok {
			continue
		}
		empty, err := cbor.IsEmptyCollection(data)
		if err != nil {
			return fmt.Errorf("CBOR map field %d: %w", field, err)
		}
		if empty {
			return fmt.Errorf("CBOR map field %d must not be empty", field)
		}
	}
	for _, field := range positiveFields {
		encoded, ok := fields[field]
		if !ok {
			continue
		}
		var value uint64
		if _, err := cbor.Decode(encoded, &value); err != nil {
			return fmt.Errorf(
				"CBOR map field %d must be a positive integer: %w",
				field,
				err,
			)
		}
		if value == 0 {
			return fmt.Errorf("CBOR map field %d must be positive", field)
		}
	}
	return nil
}

func (b *TransactionBodyBase) SetCbor(cborData []byte) {
	// Replacing CBOR invalidates the hash memo; callers must not mutate the
	// body concurrently with Id or this setter.
	b.DecodeStoreCbor.SetCbor(cborData)
	b.hash.Reset()
}

func (b *TransactionBodyBase) SetCborReference(cborData []byte) {
	// Replacing CBOR invalidates the hash memo; callers must not mutate the
	// body concurrently with Id or this setter.
	b.DecodeStoreCbor.SetCborReference(cborData)
	b.hash.Reset()
}

// decodeTransactionBodyFieldPresence scans a transaction-body map once and
// returns the presence of optional scalar fields whose zero values cannot be
// distinguished by the typed decode.
func decodeTransactionBodyFieldPresence(
	cborData []byte,
) (transactionBodyFieldPresence, error) {
	bodyFields, _, err := cbor.DecodeRawMap[uint](cborData)
	if err != nil {
		return transactionBodyFieldPresence{}, err
	}
	return fieldPresenceFromMap(bodyFields), nil
}

func fieldPresenceFromMap[K uint | uint64](
	bodyFields map[K]cbor.RawMessage,
) transactionBodyFieldPresence {
	_, upperBoundPresent := bodyFields[3]
	_, lowerBoundPresent := bodyFields[8]
	_, currentTreasuryValuePresent := bodyFields[21]
	_, networkIdPresent := bodyFields[15]
	_, totalCollateralPresent := bodyFields[17]
	return transactionBodyFieldPresence{
		validityIntervalLowerBound: lowerBoundPresent,
		validityIntervalUpperBound: upperBoundPresent,
		currentTreasuryValue:       currentTreasuryValuePresent,
		networkId:                  networkIdPresent,
		totalCollateral:            totalCollateralPresent,
	}
}

// SetValidityIntervalLowerBoundPresence records whether transaction-body key
// 8 is present. Calling it for a programmatically constructed body invalidates
// any stored CBOR.
func (b *TransactionBodyBase) SetValidityIntervalLowerBoundPresence(
	present bool,
) {
	b.validityIntervalLowerBoundPresent = present
	b.validityIntervalLowerBoundRecorded = true
	b.SetCbor(nil)
}

// ValidityIntervalLowerBoundPresent reports whether transaction-body key 8 is
// present. A decoder or SetValidityIntervalLowerBoundPresence records the
// answer; otherwise it is read from CBOR stored with SetCbor.
func (b *TransactionBodyBase) ValidityIntervalLowerBoundPresent() bool {
	if b.validityIntervalLowerBoundRecorded {
		return b.validityIntervalLowerBoundPresent
	}
	// Only a body whose CBOR was stored without a typed decode reaches the
	// scan; decoded bodies answer from the recorded bit.
	return transactionBodyFieldPresent(b.Cbor(), 8)
}

// SetValidityIntervalUpperBoundPresence records whether transaction-body key 3
// is present. Era-specific transaction body decoders use this to preserve the
// distinction between an absent upper bound and an explicit zero. Calling it
// for a programmatically constructed body invalidates any stored CBOR.
func (b *TransactionBodyBase) SetValidityIntervalUpperBoundPresence(
	present bool,
) {
	b.validityIntervalUpperBoundPresent = present
	b.SetCbor(nil)
}

// ValidityIntervalUpperBoundPresent reports whether transaction-body key 3 is
// present.
func (b *TransactionBodyBase) ValidityIntervalUpperBoundPresent() bool {
	return b.validityIntervalUpperBoundPresent
}

// SetCurrentTreasuryValuePresence records whether transaction-body key 21 is
// present. Era-specific transaction bodies keep the value in their existing
// scalar fields; this presence bit preserves the distinction between an absent
// value and an explicitly encoded zero. Calling it for a programmatically
// constructed body invalidates any stored CBOR.
func (b *TransactionBodyBase) SetCurrentTreasuryValuePresence(present bool) {
	b.currentTreasuryValuePresent = present
	b.SetCbor(nil)
}

// CurrentTreasuryValuePresent reports whether transaction-body key 21 is
// present.
func (b *TransactionBodyBase) CurrentTreasuryValuePresent() bool {
	return b.currentTreasuryValuePresent
}

// SetNetworkIdPresence records whether transaction-body key 15 is present.
// Calling it for a programmatically constructed body invalidates stored CBOR.
func (b *TransactionBodyBase) SetNetworkIdPresence(present bool) {
	b.networkIdPresent = present
	b.SetCbor(nil)
}

// NetworkIdPresent reports whether transaction-body key 15 is present.
func (b *TransactionBodyBase) NetworkIdPresent() bool {
	return b.networkIdPresent
}

// TotalCollateralPresent reports whether transaction-body key 17 was
// present. Era-specific decoders retain explicit zero values here.
func (b *TransactionBodyBase) TotalCollateralPresent() bool {
	return b.totalCollateralPresent
}

// DecodeValidityIntervalUpperBoundPresence records the presence of
// transaction-body keys 3 and 8 from decoded CBOR. It must be called by
// era-specific body decoders after their typed decode succeeds.
func (b *TransactionBodyBase) DecodeValidityIntervalUpperBoundPresence(
	cborData []byte,
	upperBound uint64,
) error {
	presence, err := decodeTransactionBodyFieldPresence(cborData)
	if err != nil {
		return fmt.Errorf(
			"TransactionBodyBase.DecodeValidityIntervalUpperBoundPresence: decode transaction body field presence: %w",
			err,
		)
	}
	b.validityIntervalUpperBoundPresent =
		upperBound != 0 || presence.validityIntervalUpperBound
	b.validityIntervalLowerBoundPresent = presence.validityIntervalLowerBound
	b.validityIntervalLowerBoundRecorded = true
	return nil
}

// DecodeTransactionBodyFieldPresence records the presence of transaction-body
// keys 3, 8, 15, 17, and 21 after a typed decode. Nonzero typed values imply
// presence for keys 3 and 21. The method scans the raw map to retain explicit
// zero values for optional fields whose typed representation cannot.
func (b *TransactionBodyBase) DecodeTransactionBodyFieldPresence(
	cborData []byte,
	upperBound uint64,
	currentTreasuryValueNonzero bool,
) error {
	b.validityIntervalUpperBoundPresent = upperBound != 0
	b.currentTreasuryValuePresent = currentTreasuryValueNonzero
	presence, err := decodeTransactionBodyFieldPresence(cborData)
	if err != nil {
		return fmt.Errorf(
			"TransactionBodyBase.DecodeTransactionBodyFieldPresence: decode transaction body field presence: %w",
			err,
		)
	}
	presence.validityIntervalUpperBound = upperBound != 0 ||
		presence.validityIntervalUpperBound
	presence.currentTreasuryValue = currentTreasuryValueNonzero ||
		presence.currentTreasuryValue
	b.recordFieldPresence(presence)
	return nil
}

// RecordTransactionBodyFieldPresence sets optional-field presence solely from
// the keys in fields. Callers must pass the complete field map decoded from
// the same CBOR bytes as the typed transaction body.
func (b *TransactionBodyBase) RecordTransactionBodyFieldPresence(
	fields map[uint64]cbor.RawMessage,
) {
	b.recordFieldPresence(fieldPresenceFromMap(fields))
}

func (b *TransactionBodyBase) recordFieldPresence(
	presence transactionBodyFieldPresence,
) {
	b.validityIntervalUpperBoundPresent = presence.validityIntervalUpperBound
	b.validityIntervalLowerBoundPresent = presence.validityIntervalLowerBound
	b.validityIntervalLowerBoundRecorded = true
	b.currentTreasuryValuePresent = presence.currentTreasuryValue
	b.networkIdPresent = presence.networkId
	b.totalCollateralPresent = presence.totalCollateral
}

// EncodeTransactionBodyWithValidityIntervalUpperBound encodes a constructed
// transaction body while retaining explicitly present zero values. Required
// fields are supplied by eras whose wire schema requires them. It builds the
// field map reflectively; a caller that knows the concrete body type can
// encode the map itself and use EncodeTransactionBodyFromFieldMap.
func EncodeTransactionBodyWithValidityIntervalUpperBound(
	body TransactionBody,
	requiredFields ...uint,
) ([]byte, error) {
	cborData, err := cbor.EncodeGeneric(body)
	if err != nil {
		return nil, fmt.Errorf(
			"EncodeTransactionBodyWithValidityIntervalUpperBound: cbor encode generic: %w",
			err,
		)
	}
	return EncodeTransactionBodyFromFieldMap(body, cborData, requiredFields...)
}

// EncodeTransactionBodyFromFieldMap finishes the encoding of a constructed
// transaction body. fieldMap is the CBOR map of body's struct fields, encoded
// through a type without body's MarshalCBOR method. The result retains
// explicitly present zero values and contains the required fields.
func EncodeTransactionBodyFromFieldMap(
	body TransactionBody,
	fieldMap []byte,
	requiredFields ...uint,
) ([]byte, error) {
	upperBound, present := TransactionValidityIntervalUpperBound(body)
	lowerBound, lowerBoundPresent := TransactionValidityIntervalLowerBound(body)
	preserveLowerBoundZero := lowerBoundPresent && lowerBound == 0
	preserveUpperBoundZero := present && upperBound == 0
	treasuryValue := body.CurrentTreasuryValue()
	preserveTreasuryZero := TransactionCurrentTreasuryValuePresent(body) &&
		treasuryValue != nil && treasuryValue.Sign() == 0
	networkIdValue, networkIdPresent := body.(interface {
		NetworkIdPresent() bool
		TransactionNetworkId() *uint8
	})
	preserveNetworkIdZero := false
	if networkIdPresent && networkIdValue.NetworkIdPresent() {
		value := networkIdValue.TransactionNetworkId()
		preserveNetworkIdZero = value != nil && *value == 0
	}
	totalCollateral := body.TotalCollateral()
	preserveTotalCollateralZero := TransactionTotalCollateralPresent(body) &&
		totalCollateral != nil && totalCollateral.Sign() == 0
	bodyFields := make(map[uint]cbor.RawMessage)
	_, err := cbor.DecodeLedgerMap(fieldMap, &bodyFields)
	if err != nil {
		return nil, fmt.Errorf(
			"EncodeTransactionBodyFromFieldMap: decode CBOR map: %w",
			err,
		)
	}
	if len(body.VotingProcedures()) == 0 {
		delete(bodyFields, 19)
	}
	if encodedWithdrawals, ok := bodyFields[5]; ok {
		var withdrawals map[*Address]cbor.RawMessage
		if _, err := cbor.DecodeLedgerMap(encodedWithdrawals, &withdrawals); err != nil {
			return nil, fmt.Errorf("decode transaction withdrawals: %w", err)
		}
		encodedWithdrawals, err = EncodeRewardAccountMap(withdrawals)
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeTransactionBodyFromFieldMap: encode CBOR map: %w",
				err,
			)
		}
		bodyFields[5] = encodedWithdrawals
	}
	for _, key := range requiredFields {
		if _, found := bodyFields[key]; found {
			continue
		}
		var value any
		switch key {
		case 0:
			value = cbor.NewSetType([]any{}, false)
		case 1:
			value = []any{}
		case 2:
			value = uint64(0)
		default:
			return nil, fmt.Errorf(
				"unsupported required transaction body field %d",
				key,
			)
		}
		encoded, err := cbor.Encode(value)
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeTransactionBodyFromFieldMap: cbor encode: %w",
				err,
			)
		}
		bodyFields[key] = encoded
	}
	if preserveUpperBoundZero {
		encodedUpperBound, err := cbor.Encode(upperBound)
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeTransactionBodyFromFieldMap: cbor encode: %w",
				err,
			)
		}
		bodyFields[3] = encodedUpperBound
	}
	if preserveLowerBoundZero {
		encodedLowerBound, err := cbor.Encode(lowerBound)
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeTransactionBodyFromFieldMap: cbor encode: %w",
				err,
			)
		}
		bodyFields[8] = encodedLowerBound
	}
	if preserveTreasuryZero {
		encodedTreasuryValue, err := cbor.Encode(uint64(0))
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeTransactionBodyFromFieldMap: cbor encode: %w",
				err,
			)
		}
		bodyFields[21] = encodedTreasuryValue
	}
	if preserveNetworkIdZero {
		encodedNetworkId, err := cbor.Encode(uint8(0))
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeTransactionBodyFromFieldMap: cbor encode: %w",
				err,
			)
		}
		bodyFields[15] = encodedNetworkId
	}
	if preserveTotalCollateralZero {
		encodedTotalCollateral, err := cbor.Encode(uint64(0))
		if err != nil {
			return nil, fmt.Errorf(
				"EncodeTransactionBodyFromFieldMap: cbor encode: %w",
				err,
			)
		}
		bodyFields[17] = encodedTotalCollateral
	}
	return cbor.Encode(bodyFields)
}

// EncodeTransactionBodyWithRequiredFields adds required sparse-map keys that
// generic struct encoding omits when their values are zero-valued.
func EncodeTransactionBodyWithRequiredFields(
	body TransactionBody,
	requiredFields []uint,
) ([]byte, error) {
	return EncodeTransactionBodyWithValidityIntervalUpperBound(
		body,
		requiredFields...,
	)
}

func (b *TransactionBodyBase) Id() Blake2b256 {
	return b.hash.Get(func() Blake2b256 {
		return Blake2b256Hash(b.Cbor())
	})
}

// TransactionBodyId returns a transaction id: the Blake2b-256 hash of the
// body's stored CBOR, or, when base holds none, of the bytes encode returns.
// Era transaction bodies pass their own MarshalCBOR as encode, because base
// alone cannot encode the era-specific body that embeds it. A body with no
// stored CBOR is one built in code or cleared with SetCbor(nil) after a
// mutation; its id is not memoized, since its fields may still change. A body
// that cannot be encoded has no transaction id. Id cannot report an error, so
// such a body gets the zero hash: the hash of empty input would look like a
// real id.
func TransactionBodyId(
	base *TransactionBodyBase,
	encode func() ([]byte, error),
) Blake2b256 {
	if base.Cbor() != nil {
		return base.Id()
	}
	data, err := encode()
	if err != nil {
		return Blake2b256{}
	}
	return Blake2b256Hash(data)
}

func (b *TransactionBodyBase) Inputs() []TransactionInput {
	return nil
}

func (b *TransactionBodyBase) Outputs() []TransactionOutput {
	return nil
}

func (b *TransactionBodyBase) Fee() *big.Int {
	return nil
}

func (b *TransactionBodyBase) TTL() uint64 {
	return 0
}

func (b *TransactionBodyBase) ValidityIntervalStart() uint64 {
	return 0
}

func (b *TransactionBodyBase) ReferenceInputs() []TransactionInput {
	return []TransactionInput{}
}

func (b *TransactionBodyBase) Collateral() []TransactionInput {
	return nil
}

func (b *TransactionBodyBase) CollateralReturn() TransactionOutput {
	return nil
}

func (b *TransactionBodyBase) TotalCollateral() *big.Int {
	return nil
}

func (b *TransactionBodyBase) Certificates() []Certificate {
	return nil
}

func (b *TransactionBodyBase) Withdrawals() map[*Address]*big.Int {
	return nil
}

func (b *TransactionBodyBase) AuxDataHash() *Blake2b256 {
	return nil
}

func (b *TransactionBodyBase) RequiredSigners() []Blake2b224 {
	return nil
}

func (b *TransactionBodyBase) AssetMint() *MultiAsset[MultiAssetTypeMint] {
	return nil
}

func (b *TransactionBodyBase) ScriptDataHash() *Blake2b256 {
	return nil
}

func (b *TransactionBodyBase) VotingProcedures() VotingProcedures {
	return nil
}

func (b *TransactionBodyBase) ProposalProcedures() []ProposalProcedure {
	return nil
}

func (b *TransactionBodyBase) CurrentTreasuryValue() *big.Int {
	return nil
}

func (b *TransactionBodyBase) Donation() *big.Int {
	return nil
}

// Utxorpc returns nil: the base body holds no fields to convert. The
// version-specific conversions are deliberately not defined here, so a type
// embedding this base does not satisfy the optional extension interfaces
// without implementing a conversion.
func (b *TransactionBodyBase) Utxorpc() (*utxorpc.Tx, error) {
	return nil, nil
}

// TransactionBodyToUtxorpc is a common helper for converting TransactionBody to utxorpc.Tx.
// It is the legacy conversion: the inputs, outputs and certificates convert
// through their own Utxorpc methods, even when they also have UtxorpcV1Alpha.
func TransactionBodyToUtxorpc(tx TransactionBody) (*utxorpc.Tx, error) {
	return transactionBodyToUtxorpc(tx, legacyUtxorpcDispatch)
}

// TransactionBodyToUtxorpcV1Alpha converts a TransactionBody like
// TransactionBodyToUtxorpc, except that the inputs, outputs and certificates
// convert through their UtxorpcV1Alpha methods when they have them.
func TransactionBodyToUtxorpcV1Alpha(tx TransactionBody) (*utxorpc.Tx, error) {
	return transactionBodyToUtxorpc(tx, extensionUtxorpcDispatch)
}

func transactionBodyToUtxorpc(
	tx TransactionBody,
	dispatch utxorpcDispatch,
) (*utxorpc.Tx, error) {
	inputs := tx.Inputs()
	outputs := tx.Outputs()
	referenceInputs := tx.ReferenceInputs()
	certificates := tx.Certificates()

	txi := make([]*utxorpc.TxInput, 0, len(inputs))
	txo := make([]*utxorpc.TxOutput, 0, len(outputs))
	for _, i := range inputs {
		input, err := dispatch.input(i)
		if err != nil {
			return nil, fmt.Errorf("TransactionBodyToUtxorpc: utxorpc: %w", err)
		}
		txi = append(txi, input)
	}
	for _, o := range outputs {
		output, err := dispatch.output(o)
		if err != nil {
			return nil, fmt.Errorf("TransactionBodyToUtxorpc: utxorpc: %w", err)
		}
		txo = append(txo, output)
	}
	ret := &utxorpc.Tx{
		Inputs:  txi,
		Outputs: txo,
		Fee:     BigIntToUtxorpcBigInt(tx.Fee()),
		Hash:    tx.Id().Bytes(),
		Mint:    mintToUtxorpc(tx.AssetMint()),
	}
	withdrawals, err := withdrawalsToUtxorpc(tx.Withdrawals())
	if err != nil {
		return nil, fmt.Errorf(
			"TransactionBodyToUtxorpc: withdrawals to utxorpc: %w",
			err,
		)
	}
	ret.Withdrawals = withdrawals
	collateral, err := collateralToUtxorpc(tx, dispatch)
	if err != nil {
		return nil, fmt.Errorf(
			"TransactionBodyToUtxorpc: collateral to utxorpc: %w",
			err,
		)
	}
	ret.Collateral = collateral
	start := tx.ValidityIntervalStart()
	ttl, ttlPresent := TransactionValidityIntervalUpperBound(tx)
	if start != 0 || ttlPresent {
		ret.Validity = &utxorpc.TxValidity{Start: start, Ttl: ttl}
	}
	proposals, err := proposalsToUtxorpc(tx.ProposalProcedures())
	if err != nil {
		return nil, fmt.Errorf(
			"TransactionBodyToUtxorpc: proposals to utxorpc: %w",
			err,
		)
	}
	ret.Proposals = proposals
	if len(referenceInputs) > 0 {
		ret.ReferenceInputs = make(
			[]*utxorpc.TxInput,
			0,
			len(referenceInputs),
		)
	}
	for _, ri := range referenceInputs {
		input, err := dispatch.input(ri)
		if err != nil {
			return nil, fmt.Errorf("TransactionBodyToUtxorpc: utxorpc: %w", err)
		}
		ret.ReferenceInputs = append(ret.ReferenceInputs, input)
	}
	if len(certificates) > 0 {
		ret.Certificates = make(
			[]*utxorpc.Certificate,
			0,
			len(certificates),
		)
	}
	for _, c := range certificates {
		cert, err := dispatch.cert(c)
		if err != nil {
			return nil, fmt.Errorf("TransactionBodyToUtxorpc: utxorpc: %w", err)
		}
		ret.Certificates = append(ret.Certificates, cert)
	}

	return ret, nil
}
