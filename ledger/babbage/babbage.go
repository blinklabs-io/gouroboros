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

package babbage

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/transactionwire"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

const (
	EraIdBabbage   = 5
	EraNameBabbage = "Babbage"

	// MinProtocolVersionBabbage is the lowest protocol major
	// version that belongs to the Babbage era.
	MinProtocolVersionBabbage = 7
	// MaxProtocolVersionBabbage is the highest protocol major
	// version that belongs to the Babbage era.
	MaxProtocolVersionBabbage = 8

	BlockTypeBabbage = 6

	BlockHeaderTypeBabbage = 5

	TxTypeBabbage = 5
)

var EraBabbage = common.Era{
	Id:   EraIdBabbage,
	Name: EraNameBabbage,
}

func init() {
	common.RegisterEra(EraBabbage)
}

type BabbageBlock struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockHeader            *BabbageBlockHeader
	TransactionBodies      []BabbageTransactionBody
	TransactionWitnessSets []BabbageTransactionWitnessSet
	TransactionMetadataSet common.TransactionMetadataSet
	InvalidTransactions    []uint
}

func (b *BabbageBlock) UnmarshalCBOR(cborData []byte) error {
	parts, err := common.DecodeBlockTransactionParts[BabbageBlockHeader, BabbageTransactionBody, BabbageTransactionWitnessSet](
		cborData,
		[]uint64{0, 1, 2},
	)
	if err != nil {
		return err
	}
	metadataRaw, invalidRaw, err := common.SegwitBlockAuxiliaryViews(cborData)
	if err != nil {
		return fmt.Errorf(
			"BabbageBlock.UnmarshalCBOR: decode block components: %w",
			err,
		)
	}
	var metadataSet common.BabbageTransactionMetadataSet
	if _, err := cbor.Decode(metadataRaw, &metadataSet); err != nil {
		return fmt.Errorf(
			"BabbageBlock.UnmarshalCBOR: decode auxiliary data: %w",
			err,
		)
	}
	if len(invalidRaw) == 0 || invalidRaw[0]&0xe0 != 0x80 {
		return errors.New("block invalid transactions must be a CBOR array")
	}
	var invalidTransactions []uint64
	if _, err := cbor.Decode(invalidRaw, &invalidTransactions); err != nil {
		return fmt.Errorf(
			"BabbageBlock.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}

	// Convert the wire indices to the platform type without discarding values.
	result := make([]uint, 0, len(invalidTransactions))
	for _, val := range invalidTransactions {
		if val >= uint64(len(parts.Bodies)) {
			return fmt.Errorf(
				"invalid transaction index %d outside transaction list length %d",
				val,
				len(parts.Bodies),
			)
		}
		converted := uint(val)
		if uint64(converted) != val {
			return fmt.Errorf(
				"invalid transaction index %d overflows uint",
				val,
			)
		}
		result = append(result, converted)
	}
	if len(result) == 0 {
		b.InvalidTransactions = nil
	} else {
		b.InvalidTransactions = result
	}
	if err := metadataSet.ValidateIndices(
		len(parts.Bodies),
	); err != nil {
		return fmt.Errorf(
			"BabbageBlock.UnmarshalCBOR: validate indices: %w",
			err,
		)
	}

	// Assign the other fields
	b.BlockHeader = parts.Header
	b.TransactionBodies = parts.Bodies
	b.TransactionWitnessSets = parts.Witnesses
	b.TransactionMetadataSet = metadataSet.TransactionMetadataSet

	b.SetCbor(cborData)

	// Extract and store CBOR for each component
	if err := common.ExtractAndSetTransactionCbor(
		b.Cbor(),
		func(i int, data []byte) { b.TransactionBodies[i].SetCborReference(data) },
		func(i int, data []byte) { b.TransactionWitnessSets[i].SetCborReference(data) },
		func(data []byte) { b.TransactionMetadataSet.SetCborReference(data) },
		len(b.TransactionBodies),
		len(b.TransactionWitnessSets),
	); err != nil {
		return fmt.Errorf(
			"BabbageBlock.UnmarshalCBOR: common extract and set transaction cbor: %w",
			err,
		)
	}
	return nil
}

func (b *BabbageBlock) MarshalCBOR() ([]byte, error) {
	// Return stored CBOR if available
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}

	// Ensure nil slices are encoded as empty CBOR arrays (0x80)
	// rather than CBOR null (0xF6). The Cardano CDDL requires
	// arrays for transaction_bodies, transaction_witness_sets,
	// and invalid_transactions.
	txBodies := b.TransactionBodies
	if txBodies == nil {
		txBodies = []BabbageTransactionBody{}
	}
	txWitnesses := b.TransactionWitnessSets
	if txWitnesses == nil {
		txWitnesses = []BabbageTransactionWitnessSet{}
	}
	invalidTxs := b.InvalidTransactions
	if invalidTxs == nil {
		invalidTxs = []uint{}
	}

	return cbor.Encode([]any{
		b.BlockHeader,
		txBodies,
		txWitnesses,
		b.TransactionMetadataSet,
		invalidTxs,
	})
}

func (*BabbageBlock) Type() int {
	return BlockTypeBabbage
}

func (b *BabbageBlock) Hash() common.Blake2b256 {
	return b.BlockHeader.Hash()
}

func (b *BabbageBlock) Header() common.BlockHeader {
	return b.BlockHeader
}

func (b *BabbageBlock) PrevHash() common.Blake2b256 {
	return b.BlockHeader.PrevHash()
}

func (b *BabbageBlock) BlockNumber() uint64 {
	return b.BlockHeader.BlockNumber()
}

func (b *BabbageBlock) SlotNumber() uint64 {
	return b.BlockHeader.SlotNumber()
}

func (b *BabbageBlock) IssuerVkey() common.IssuerVkey {
	return b.BlockHeader.IssuerVkey()
}

func (b *BabbageBlock) BlockBodySize() uint64 {
	return b.BlockHeader.BlockBodySize()
}

func (b *BabbageBlock) Era() common.Era {
	return EraBabbage
}

func (b *BabbageBlock) Transactions() []common.Transaction {
	if len(b.TransactionBodies) != len(b.TransactionWitnessSets) {
		return []common.Transaction{}
	}
	validFlags := common.TransactionValidityFlags(
		len(b.TransactionBodies),
		b.InvalidTransactions,
	)

	ret := make([]common.Transaction, len(b.TransactionBodies))
	// #nosec G115
	for idx := range b.TransactionBodies {
		tx := &BabbageTransaction{
			Body:       b.TransactionBodies[idx],
			WitnessSet: b.TransactionWitnessSets[idx],
			TxIsValid:  validFlags[idx],
		}
		// Populate metadata and preserve original auxiliary CBOR when present
		if metadata, ok := b.TransactionMetadataSet.GetMetadata(uint(idx)); ok {
			tx.TxMetadata = metadata
		}
		if raw, ok := b.TransactionMetadataSet.GetRawMetadata(uint(idx)); ok &&
			len(raw) > 0 {
			if aux, err := common.DecodeAuxiliaryDataForEra(raw, common.AuxiliaryDataEraBabbage); err == nil &&
				aux != nil {
				tx.auxData = aux
			}
		}
		ret[idx] = tx
	}
	return ret
}

func (b *BabbageBlock) UtxorpcV1Alpha() (*utxorpc.Block, error) {
	tmpTxs := b.Transactions()
	txs := make([]*utxorpc.Tx, 0, len(tmpTxs))
	for _, t := range tmpTxs {
		tx, err := common.ConvertTransactionToUtxorpcV1Alpha(t)
		if err != nil {
			return nil, fmt.Errorf("BabbageBlock.Utxorpc: transaction: %w", err)
		}
		txs = append(txs, tx)
	}
	body := &utxorpc.BlockBody{
		Tx: txs,
	}
	header := &utxorpc.BlockHeader{
		Hash:   b.Hash().Bytes(),
		Height: b.BlockNumber(),
		Slot:   b.SlotNumber(),
	}
	block := &utxorpc.Block{
		Body:   body,
		Header: header,
	}
	return block, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *BabbageBlock) Utxorpc() (*utxorpc.Block, error) {
	return b.UtxorpcV1Alpha()
}

func (b *BabbageBlock) BlockBodyHash() common.Blake2b256 {
	return b.Header().BlockBodyHash()
}

type BabbageBlockHeader struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	hash      common.Blake2b256Cache
	Body      BabbageBlockHeaderBody
	Signature []byte
}

func (h *BabbageBlockHeader) SetCbor(cborData []byte) {
	// Callers must externally synchronize this with Hash and other mutations.
	h.DecodeStoreCbor.SetCbor(cborData)
	h.hash.Reset()
}

func (h *BabbageBlockHeader) SetCborReference(cborData []byte) {
	// Callers must externally synchronize this with Hash and other mutations.
	h.DecodeStoreCbor.SetCborReference(cborData)
	h.hash.Reset()
}

type BabbageBlockHeaderBody struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockNumber   uint64
	Slot          uint64
	PrevHash      common.Blake2b256
	IssuerVkey    common.IssuerVkey
	VrfKey        []byte
	VrfResult     common.VrfResult
	BlockBodySize uint64
	BlockBodyHash common.Blake2b256
	OpCert        BabbageOpCert
	ProtoVersion  BabbageProtoVersion
	// IssuerVkeyObject holds the issuer verification key when the wire value
	// is a post-quantum object, which does not fit IssuerVkey. IssuerVkey
	// then holds the Blake2b-256 digest of the object, an identity usable for
	// comparison but not a key and not the input to the pool ID hash. Read
	// the key through IssuerVkeyBytes.
	IssuerVkeyObject []byte
	// IssuerKeyHash holds the pool key hash the wire carries in the issuer
	// position under operational certificate reuse, and is nil otherwise. The
	// issuer verification key then appears only in a certificate's cold_auth,
	// as IssuerVkeyObject, and is absent from a header that reuses a
	// certificate.
	IssuerKeyHash []byte
}

// PoolKeyHash returns the issuing pool's key hash: the issuer field itself
// under operational certificate reuse, otherwise the Blake2b-224 hash of the
// issuer verification key.
func (b *BabbageBlockHeaderBody) PoolKeyHash() common.Blake2b224 {
	if b.IssuerKeyHash != nil {
		return common.NewBlake2b224(b.IssuerKeyHash)
	}
	return common.Blake2b224Hash(b.IssuerVkeyBytes())
}

// IssuerVkeyBytes returns the issuer verification key as it appears on the
// wire: the post-quantum object when there is one, otherwise the 32-byte
// Ed25519 key. The pool ID is the Blake2b-224 hash of these bytes. A header
// that reuses an operational certificate carries no key and returns nil; use
// PoolKeyHash for the pool.
func (b *BabbageBlockHeaderBody) IssuerVkeyBytes() []byte {
	if b.IssuerKeyHash != nil {
		return b.IssuerVkeyObject
	}
	if b.IssuerVkeyObject != nil {
		return b.IssuerVkeyObject
	}
	return b.IssuerVkey[:]
}

// validateFixedOrObjectByteString validates a definite byte string that is
// either exactly expected bytes or a well-formed post-quantum object accepted
// by isObject. Decoding is context-free; whether a network accepts the object
// form is decided during validation.
func validateFixedOrObjectByteString(
	data []byte,
	expected int,
	name string,
	isObject func([]byte) bool,
) error {
	if err := validateFixedLengthByteString(data, expected, name); err == nil {
		return nil
	}
	if len(data) == 0 || data[0]&cbor.CborTypeMask != cbor.CborTypeByteString ||
		data[0]&0x1f == 0x1f {
		return fmt.Errorf("%s must be a definite-length CBOR byte string", name)
	}
	var decoded []byte
	if _, err := cbor.Decode(data, &decoded); err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if !isObject(decoded) {
		return fmt.Errorf(
			"%s must be %d bytes or a post-quantum object, got %d bytes",
			name,
			expected,
			len(decoded),
		)
	}
	return nil
}

// validateObjectByteString validates a definite byte string holding a
// post-quantum object accepted by isObject.
func validateObjectByteString(
	data []byte,
	name string,
	isObject func([]byte) bool,
) error {
	if len(data) == 0 || data[0]&cbor.CborTypeMask != cbor.CborTypeByteString ||
		data[0]&0x1f == 0x1f {
		return fmt.Errorf("%s must be a definite-length CBOR byte string", name)
	}
	var decoded []byte
	if _, err := cbor.Decode(data, &decoded); err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if !isObject(decoded) {
		return fmt.Errorf("%s must be a post-quantum object", name)
	}
	return nil
}

// validateFixedObjectOrEmptyByteString is validateFixedOrObjectByteString
// that also accepts an empty byte string: the VRF fields of a header on a
// network with a public leader schedule, which carries no VRF certificate.
// Whether a network accepts that form is decided during validation.
func validateFixedObjectOrEmptyByteString(
	data []byte,
	expected int,
	name string,
	isObject func([]byte) bool,
) error {
	if len(data) == 1 && data[0] == cbor.CborTypeByteString {
		return nil
	}
	return validateFixedOrObjectByteString(data, expected, name, isObject)
}

func isLaVKeyObject(b []byte) bool {
	obj, err := pqcrypto.DecodeAs(b, pqcrypto.KindPublicKey)
	return err == nil && obj.Alg == pqcrypto.AlgLaV128FS
}

func isLaVProofObject(b []byte) bool {
	obj, err := pqcrypto.DecodeAs(b, pqcrypto.KindVRFProof)
	return err == nil && obj.Alg == pqcrypto.AlgLaV128FS
}

func isKESSignatureObject(b []byte) bool {
	return pqcrypto.IsKESSignatureObject(b)
}

func validateFixedLengthByteString(
	data []byte,
	expected int,
	name string,
) error {
	if len(data) == 0 || data[0]&cbor.CborTypeMask != cbor.CborTypeByteString {
		return fmt.Errorf("%s must be a CBOR byte string", name)
	}
	if data[0]&0x1f == 0x1f {
		return fmt.Errorf("%s must be a definite-length byte string", name)
	}
	var decoded []byte
	if _, err := cbor.Decode(data, &decoded); err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if len(decoded) != expected {
		return fmt.Errorf(
			"%s must be %d bytes, got %d",
			name,
			expected,
			len(decoded),
		)
	}
	return nil
}

type babbageBlockHeaderBodyEncode struct {
	cbor.StructAsArray
	BlockNumber   uint64
	Slot          uint64
	PrevHash      common.Blake2b256
	IssuerVkey    []byte
	VrfKey        []byte
	VrfResult     common.VrfResult
	BlockBodySize uint64
	BlockBodyHash common.Blake2b256
	OpCert        BabbageOpCert
	ProtoVersion  BabbageProtoVersion
}

type babbageBlockHeaderBodyWire struct {
	cbor.StructAsArray
	BlockNumber   uint64
	Slot          uint64
	PrevHash      cbor.RawMessage
	IssuerVkey    []byte
	VrfKey        []byte
	VrfResult     common.VrfResult
	BlockBodySize uint64
	BlockBodyHash common.Blake2b256
	OpCert        BabbageOpCert
	ProtoVersion  BabbageProtoVersion
}

// issuerWireBytes is the value of the header body's issuer position: the pool
// key hash under operational certificate reuse, otherwise the key.
func (b *BabbageBlockHeaderBody) issuerWireBytes() []byte {
	if b.IssuerKeyHash != nil {
		return b.IssuerKeyHash
	}
	return b.IssuerVkeyBytes()
}

// MarshalCBOR encodes the body's fields, taking the issuer verification key
// from IssuerVkeyBytes so a post-quantum issuer key is written as its object.
func (b BabbageBlockHeaderBody) MarshalCBOR() ([]byte, error) {
	return cbor.Encode(&babbageBlockHeaderBodyEncode{
		BlockNumber:   b.BlockNumber,
		Slot:          b.Slot,
		PrevHash:      b.PrevHash,
		IssuerVkey:    b.issuerWireBytes(),
		VrfKey:        b.VrfKey,
		VrfResult:     b.VrfResult,
		BlockBodySize: b.BlockBodySize,
		BlockBodyHash: b.BlockBodyHash,
		OpCert:        b.OpCert,
		ProtoVersion:  b.ProtoVersion,
	})
}

func (b *BabbageBlockHeaderBody) UnmarshalCBOR(cborData []byte) error {
	if err := common.ValidateDefiniteCBORArrayLength(
		cborData,
		10,
		"header body",
	); err != nil {
		return fmt.Errorf(
			"BabbageBlockHeaderBody.UnmarshalCBOR: common validate definite cbor array length: %w",
			err,
		)
	}
	_, headerSize, _ := cbor.ArrayInfo(cborData)
	cursor, err := cbor.NewImmutableCursor(cborData[headerSize:])
	if err != nil {
		return fmt.Errorf(
			"BabbageBlockHeaderBody.UnmarshalCBOR: cbor cursor: %w",
			err,
		)
	}
	var raw [10][]byte
	for i := range raw {
		_, raw[i], err = cursor.DecodeRawView()
		if err != nil {
			return fmt.Errorf(
				"BabbageBlockHeaderBody.UnmarshalCBOR: cbor decode: %w",
				err,
			)
		}
	}
	if cursor.Position() != len(cborData)-int(headerSize) {
		return errors.New("trailing data after Babbage header body")
	}
	decoded, err := DecodeHeaderBodyFields(raw, cborData)
	if err != nil {
		return err
	}
	*b = decoded
	return nil
}

// DecodeHeaderBodyFields decodes borrowed fields from a checked ten-field
// header body. Dijkstra uses the same fields after normalizing its wire form.
func DecodeHeaderBodyFields(
	raw [10][]byte,
	cborData []byte,
) (BabbageBlockHeaderBody, error) {
	const (
		issuerVkeyField = 3
		vrfKeyField     = 4
		vrfResultField  = 5
		opCertField     = 8
	)
	compactIssuer := isPoolKeyHashByteString(raw[issuerVkeyField])
	if !compactIssuer {
		if err := validateFixedOrObjectByteString(raw[issuerVkeyField], 32, "issuer verification key", pqcrypto.IsSignaturePublicKeyObject); err != nil {
			return BabbageBlockHeaderBody{}, fmt.Errorf(
				"BabbageBlockHeaderBody.UnmarshalCBOR: validate fixed or object byte string: %w",
				err,
			)
		}
	}
	if err := validateFixedObjectOrEmptyByteString(raw[vrfKeyField], 32, "VRF verification key", isLaVKeyObject); err != nil {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"BabbageBlockHeaderBody.UnmarshalCBOR: validate fixed object or empty byte string: %w",
			err,
		)
	}
	if err := common.ValidateDefiniteCBORArrayLength(
		raw[vrfResultField],
		2,
		"VRF result",
	); err != nil {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"BabbageBlockHeaderBody.UnmarshalCBOR: common validate definite cbor array length: %w",
			err,
		)
	}
	var vrfResult struct {
		cbor.StructAsArray
		Output cbor.RawMessage
		Proof  cbor.RawMessage
	}
	if _, err := cbor.Decode(raw[vrfResultField], &vrfResult); err != nil {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"decode VRF result: %w",
			err,
		)
	}
	// Cardano ledger decoding preserves this length; consensus verifies it.
	if err := validateFixedObjectOrEmptyByteString(vrfResult.Proof, 80, "VRF proof", isLaVProofObject); err != nil {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"BabbageBlockHeaderBody.UnmarshalCBOR: validate fixed object or empty byte string: %w",
			err,
		)
	}
	var opCert struct {
		cbor.StructAsArray
		HotVkey        cbor.RawMessage
		SequenceNumber cbor.RawMessage
		KesPeriod      cbor.RawMessage
		Signature      cbor.RawMessage
	}
	if _, err := cbor.Decode(raw[opCertField], &opCert); err != nil {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"decode operational certificate: %w",
			err,
		)
	}
	if err := validateFixedLengthByteString(opCert.HotVkey, 32, "operational certificate hot key"); err != nil {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"BabbageBlockHeaderBody.UnmarshalCBOR: validate fixed length byte string: %w",
			err,
		)
	}
	compactOpCert := isCompactOpCertAuth(opCert.Signature)
	if compactOpCert != compactIssuer {
		return BabbageBlockHeaderBody{}, errors.New(
			"issuer pool key hash and operational certificate auth must appear together",
		)
	}
	if !compactOpCert {
		if err := validateFixedOrObjectByteString(opCert.Signature, 64, "operational certificate signature", pqcrypto.IsSignatureObject); err != nil {
			return BabbageBlockHeaderBody{}, fmt.Errorf(
				"BabbageBlockHeaderBody.UnmarshalCBOR: validate fixed or object byte string: %w",
				err,
			)
		}
	}
	var tmp babbageBlockHeaderBodyWire
	dest := [10]any{
		&tmp.BlockNumber, &tmp.Slot, &tmp.PrevHash, &tmp.IssuerVkey,
		&tmp.VrfKey, &tmp.VrfResult, &tmp.BlockBodySize,
		&tmp.BlockBodyHash, &tmp.OpCert, &tmp.ProtoVersion,
	}
	for i, field := range raw {
		if _, err := cbor.Decode(field, dest[i]); err != nil {
			return BabbageBlockHeaderBody{}, fmt.Errorf(
				"decode header body field %d: %w", i, err,
			)
		}
	}
	if tmp.ProtoVersion.Major > uint64(1<<32-1) {
		return BabbageBlockHeaderBody{}, errors.New(
			"protocol version major exceeds uint32 maximum",
		)
	}
	if len(tmp.VrfKey) != 0 && len(tmp.VrfKey) != 32 &&
		!isLaVKeyObject(tmp.VrfKey) {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"vrf verification key must be 32 bytes, got %d",
			len(tmp.VrfKey),
		)
	}
	if len(tmp.VrfResult.Proof) != 0 && len(tmp.VrfResult.Proof) != 80 &&
		!isLaVProofObject(tmp.VrfResult.Proof) {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"vrf proof must be 80 bytes, got %d",
			len(tmp.VrfResult.Proof),
		)
	}
	// A header with no VRF certificate has neither key nor proof; one of the
	// two alone is malformed.
	if (len(tmp.VrfKey) == 0) != (len(tmp.VrfResult.Proof) == 0) {
		return BabbageBlockHeaderBody{}, errors.New(
			"VRF key and proof must both be empty or both be present",
		)
	}
	if tmp.BlockBodySize > uint64(1<<32-1) {
		return BabbageBlockHeaderBody{}, errors.New(
			"block body size exceeds uint32 maximum",
		)
	}
	if len(tmp.OpCert.HotVkey) != 32 {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"operational certificate hot key must be 32 bytes, got %d",
			len(tmp.OpCert.HotVkey),
		)
	}
	if !tmp.OpCert.Compact && len(tmp.OpCert.Signature) != 64 &&
		!pqcrypto.IsSignatureObject(tmp.OpCert.Signature) {
		return BabbageBlockHeaderBody{}, fmt.Errorf(
			"operational certificate signature must be 64 bytes, got %d",
			len(tmp.OpCert.Signature),
		)
	}
	if tmp.ProtoVersion.Minor > uint64(1<<32-1) {
		return BabbageBlockHeaderBody{}, errors.New(
			"protocol version minor exceeds uint32 maximum",
		)
	}
	var prevHash common.Blake2b256
	// Origin headers encode prev_hash as null. Keep that compatibility scoped
	// to this field while non-null hashes use the globally strict decoder.
	if len(tmp.PrevHash) != 1 || tmp.PrevHash[0] != 0xf6 {
		if _, err := cbor.Decode(tmp.PrevHash, &prevHash); err != nil {
			return BabbageBlockHeaderBody{}, fmt.Errorf(
				"decode previous hash: %w",
				err,
			)
		}
	}
	var issuerVkey common.IssuerVkey
	var issuerVkeyObject, issuerKeyHash []byte
	switch {
	case tmp.OpCert.Compact:
		// The stand-in identifies the issuer for comparison, as it does for
		// a key object; the pool is the wire hash.
		issuerKeyHash = tmp.IssuerVkey
		issuerVkeyObject = tmp.OpCert.ColdVkey
		issuerVkey = common.IssuerVkey(common.Blake2b256Hash(issuerKeyHash))
	case len(tmp.IssuerVkey) == len(issuerVkey):
		copy(issuerVkey[:], tmp.IssuerVkey)
	default:
		issuerVkeyObject = tmp.IssuerVkey
		issuerVkey = common.IssuerVkey(common.Blake2b256Hash(tmp.IssuerVkey))
	}
	b := BabbageBlockHeaderBody{
		BlockNumber:      tmp.BlockNumber,
		Slot:             tmp.Slot,
		PrevHash:         prevHash,
		IssuerVkey:       issuerVkey,
		IssuerVkeyObject: issuerVkeyObject,
		IssuerKeyHash:    issuerKeyHash,
		VrfKey:           tmp.VrfKey,
		VrfResult:        tmp.VrfResult,
		BlockBodySize:    tmp.BlockBodySize,
		BlockBodyHash:    tmp.BlockBodyHash,
		OpCert:           tmp.OpCert,
		ProtoVersion:     tmp.ProtoVersion,
	}
	b.SetCbor(cborData)
	return b, nil
}

type BabbageOpCert struct {
	cbor.StructAsArray
	HotVkey        []byte
	SequenceNumber uint64
	KesPeriod      uint64
	Signature      []byte
	// Compact marks the operational certificate reuse wire form, whose fourth
	// element is
	//
	//	auth = [ ? cold_auth ]
	//	cold_auth = [issuer_vkey, sigma]
	//
	// instead of the signature. ColdVkey and Signature then hold issuer_vkey
	// and sigma when the header introduces the certificate, and are both nil
	// when it reuses one.
	Compact  bool
	ColdVkey []byte
}

type babbageOpCertLegacy struct {
	cbor.StructAsArray
	HotVkey        []byte
	SequenceNumber uint64
	KesPeriod      uint64
	Signature      []byte
}

func (o BabbageOpCert) MarshalCBOR() ([]byte, error) {
	if !o.Compact {
		return cbor.Encode(&babbageOpCertLegacy{
			HotVkey:        o.HotVkey,
			SequenceNumber: o.SequenceNumber,
			KesPeriod:      o.KesPeriod,
			Signature:      o.Signature,
		})
	}
	auth := []any{}
	switch {
	case o.ColdVkey != nil && o.Signature != nil:
		auth = append(auth, []any{o.ColdVkey, o.Signature})
	case o.ColdVkey != nil || o.Signature != nil:
		return nil, errors.New(
			"operational certificate auth needs both the cold key and the signature",
		)
	}
	return cbor.Encode([]any{
		o.HotVkey, o.SequenceNumber, o.KesPeriod, auth,
	})
}

func (o *BabbageOpCert) UnmarshalCBOR(data []byte) error {
	var elems []cbor.RawMessage
	if _, err := cbor.Decode(data, &elems); err != nil {
		return err
	}
	if len(elems) != 4 {
		return fmt.Errorf(
			"operational certificate must have 4 elements, got %d",
			len(elems),
		)
	}
	var out BabbageOpCert
	if _, err := cbor.Decode(elems[0], &out.HotVkey); err != nil {
		return err
	}
	if _, err := cbor.Decode(elems[1], &out.SequenceNumber); err != nil {
		return err
	}
	if _, err := cbor.Decode(elems[2], &out.KesPeriod); err != nil {
		return err
	}
	if !isCompactOpCertAuth(elems[3]) {
		if _, err := cbor.Decode(elems[3], &out.Signature); err != nil {
			return err
		}
		*o = out
		return nil
	}
	out.Compact = true
	var auth []cbor.RawMessage
	if _, err := cbor.Decode(elems[3], &auth); err != nil {
		return fmt.Errorf("decode operational certificate auth: %w", err)
	}
	switch len(auth) {
	case 0:
	case 1:
		var pair []cbor.RawMessage
		if _, err := cbor.Decode(auth[0], &pair); err != nil || len(pair) != 2 {
			return errors.New("operational certificate cold_auth must be a pair")
		}
		if err := validateObjectByteString(pair[0], "cold_auth issuer key", pqcrypto.IsSignaturePublicKeyObject); err != nil {
			return err
		}
		if err := validateObjectByteString(pair[1], "cold_auth signature", pqcrypto.IsSignatureObject); err != nil {
			return err
		}
		if _, err := cbor.Decode(pair[0], &out.ColdVkey); err != nil {
			return err
		}
		if _, err := cbor.Decode(pair[1], &out.Signature); err != nil {
			return err
		}
	default:
		return fmt.Errorf(
			"operational certificate auth holds %d elements, at most 1 allowed",
			len(auth),
		)
	}
	*o = out
	return nil
}

// isCompactOpCertAuth reports whether the fourth operational certificate
// element is the auth array of operational certificate reuse rather than a
// signature byte string.
func isCompactOpCertAuth(raw []byte) bool {
	return len(raw) > 0 && raw[0]&cbor.CborTypeMask == cbor.CborTypeArray
}

// isPoolKeyHashByteString reports whether raw is a definite byte string of
// exactly a pool key hash's length, the issuer under operational certificate
// reuse.
func isPoolKeyHashByteString(raw []byte) bool {
	return validateFixedLengthByteString(
		raw, common.Blake2b224Size, "issuer",
	) == nil
}

type BabbageProtoVersion struct {
	cbor.StructAsArray
	Major uint64
	Minor uint64
}

func (h *BabbageBlockHeader) UnmarshalCBOR(cborData []byte) error {
	if err := common.ValidateDefiniteCBORArrayLength(
		cborData,
		2,
		"header",
	); err != nil {
		return fmt.Errorf(
			"BabbageBlockHeader.UnmarshalCBOR: common validate definite cbor array length: %w",
			err,
		)
	}
	var raw struct {
		cbor.StructAsArray
		Body      cbor.RawMessage
		Signature cbor.RawMessage
	}
	if _, err := cbor.Decode(cborData, &raw); err != nil {
		return fmt.Errorf(
			"BabbageBlockHeader.UnmarshalCBOR: cbor decode: %w",
			err,
		)
	}
	if err := validateFixedOrObjectByteString(raw.Signature, 448, "header body signature", isKESSignatureObject); err != nil {
		return fmt.Errorf(
			"BabbageBlockHeader.UnmarshalCBOR: validate fixed or object byte string: %w",
			err,
		)
	}
	type tBabbageBlockHeader BabbageBlockHeader
	var tmp tBabbageBlockHeader
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"BabbageBlockHeader.UnmarshalCBOR: decode tBabbageBlockHeader: %w",
			err,
		)
	}
	if len(tmp.Signature) != 448 && !isKESSignatureObject(tmp.Signature) {
		return fmt.Errorf(
			"header body signature must be 448 bytes, got %d",
			len(tmp.Signature),
		)
	}
	*h = BabbageBlockHeader(tmp)
	h.SetCbor(cborData)
	h.ShareWithinCbor()
	return nil
}

// ShareWithinCbor makes the body's stored CBOR and the decoded byte-string
// fields views into the header's stored CBOR, so a decoded header retains its
// bytes once. The fields must not be modified in place.
func (h *BabbageBlockHeader) ShareWithinCbor() {
	parent := h.Cbor()
	h.Body.ShareWithinParent(parent)
	b := &h.Body
	b.VrfKey = cbor.ViewWithin(parent, b.VrfKey)
	b.IssuerVkeyObject = cbor.ViewWithin(parent, b.IssuerVkeyObject)
	b.IssuerKeyHash = cbor.ViewWithin(parent, b.IssuerKeyHash)
	b.OpCert.ColdVkey = cbor.ViewWithin(parent, b.OpCert.ColdVkey)
	b.VrfResult.Output = cbor.ViewWithin(parent, b.VrfResult.Output)
	b.VrfResult.Proof = cbor.ViewWithin(parent, b.VrfResult.Proof)
	b.OpCert.HotVkey = cbor.ViewWithin(parent, b.OpCert.HotVkey)
	b.OpCert.Signature = cbor.ViewWithin(parent, b.OpCert.Signature)
	h.Signature = cbor.ViewWithin(parent, h.Signature)
}

func (h *BabbageBlockHeader) Hash() common.Blake2b256 {
	return h.hash.Get(func() common.Blake2b256 {
		return common.Blake2b256Hash(h.Cbor())
	})
}

// IssuerVkeyBytes returns the issuer verification key as it appears on the
// wire. See BabbageBlockHeaderBody.IssuerVkeyBytes.
func (h *BabbageBlockHeader) IssuerVkeyBytes() []byte {
	return h.Body.IssuerVkeyBytes()
}

// PoolKeyHash returns the issuing pool's key hash. See
// BabbageBlockHeaderBody.PoolKeyHash.
func (h *BabbageBlockHeader) PoolKeyHash() common.Blake2b224 {
	return h.Body.PoolKeyHash()
}

// CompactIssuerKeyHash returns the pool key hash the header carries in the
// issuer position under operational certificate reuse, and nil in the
// classic form.
func (h *BabbageBlockHeader) CompactIssuerKeyHash() []byte {
	return h.Body.IssuerKeyHash
}

func (h *BabbageBlockHeader) PrevHash() common.Blake2b256 {
	return h.Body.PrevHash
}

func (h *BabbageBlockHeader) BlockNumber() uint64 {
	return h.Body.BlockNumber
}

func (h *BabbageBlockHeader) SlotNumber() uint64 {
	return h.Body.Slot
}

func (h *BabbageBlockHeader) IssuerVkey() common.IssuerVkey {
	return h.Body.IssuerVkey
}

func (h *BabbageBlockHeader) BlockBodySize() uint64 {
	return h.Body.BlockBodySize
}

func (h *BabbageBlockHeader) Era() common.Era {
	return EraBabbage
}

func (h *BabbageBlockHeader) BlockBodyHash() common.Blake2b256 {
	return h.Body.BlockBodyHash
}

type BabbageTransactionPparamUpdate struct {
	cbor.StructAsArray
	ProtocolParamUpdates map[common.Blake2b224]BabbageProtocolParameterUpdate
	Epoch                uint64
}

// UnmarshalCBOR decodes the update proposals pair by pair so an oversized or
// invalid map is refused before memory is committed for every declared pair.
func (u *BabbageTransactionPparamUpdate) UnmarshalCBOR(data []byte) error {
	updates, epoch, err := common.DecodeProtocolParameterUpdateProposals[BabbageProtocolParameterUpdate](
		data,
	)
	if err != nil {
		return fmt.Errorf(
			"BabbageTransactionPparamUpdate.UnmarshalCBOR: common decode protocol parameter update proposals: %w",
			err,
		)
	}
	u.ProtocolParamUpdates = updates
	u.Epoch = epoch
	return nil
}

type BabbageTransactionBody struct {
	common.TransactionBodyBase
	TxInputs                shelley.ShelleyTransactionInputSet            `cbor:"0,keyasint,omitempty"`
	TxOutputs               []BabbageTransactionOutput                    `cbor:"1,keyasint,omitempty"`
	TxFee                   uint64                                        `cbor:"2,keyasint,omitempty"`
	Ttl                     uint64                                        `cbor:"3,keyasint,omitempty"`
	TxCertificates          []common.CertificateWrapper                   `cbor:"4,keyasint,omitempty"`
	TxWithdrawals           map[*common.Address]uint64                    `cbor:"5,keyasint,omitempty"`
	Update                  *BabbageTransactionPparamUpdate               `cbor:"6,keyasint,omitempty"`
	TxAuxDataHash           *common.Blake2b256                            `cbor:"7,keyasint,omitempty"`
	TxValidityIntervalStart uint64                                        `cbor:"8,keyasint,omitempty"`
	TxMint                  *common.MultiAsset[common.MultiAssetTypeMint] `cbor:"9,keyasint,omitempty"`
	TxScriptDataHash        *common.Blake2b256                            `cbor:"11,keyasint,omitempty"`
	TxCollateral            cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"13,keyasint,omitempty,omitzero"`
	TxRequiredSigners       cbor.SetType[common.Blake2b224]               `cbor:"14,keyasint,omitempty,omitzero"`
	NetworkId               uint8                                         `cbor:"15,keyasint,omitempty"`
	TxCollateralReturn      *BabbageTransactionOutput                     `cbor:"16,keyasint,omitempty"`
	TxTotalCollateral       uint64                                        `cbor:"17,keyasint,omitempty"`
	TxReferenceInputs       cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"18,keyasint,omitempty,omitzero"`
}

func (b *BabbageTransactionBody) UnmarshalCBOR(cborData []byte) error {
	type tBabbageTransactionBody BabbageTransactionBody
	var tmp struct {
		tBabbageTransactionBody
		Withdrawals common.PreConwayWithdrawals `cbor:"5,keyasint,omitempty"`
	}
	if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"BabbageTransactionBody.UnmarshalCBOR: cbor decode ledger map: %w",
			err,
		)
	}
	tmp.TxWithdrawals = tmp.Withdrawals
	for idx := range tmp.TxOutputs {
		if err := common.ValidateNativeScriptOutputConstructor(&tmp.TxOutputs[idx], 5); err != nil {
			return fmt.Errorf("transaction output %d: %w", idx, err)
		}
	}
	if tmp.TxCollateralReturn != nil {
		if err := common.ValidateNativeScriptOutputConstructor(tmp.TxCollateralReturn, 5); err != nil {
			return fmt.Errorf("collateral return: %w", err)
		}
	}
	if err := common.ValidateWithdrawalAddresses(tmp.TxWithdrawals); err != nil {
		return fmt.Errorf(
			"BabbageTransactionBody.UnmarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := common.ValidatePreConwayCertificateTypes(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"BabbageTransactionBody.UnmarshalCBOR: common validate pre conway certificate types: %w",
			err,
		)
	}
	if err := common.ValidatePreConwaySetTags(cborData, 13, 14, 18); err != nil {
		return fmt.Errorf(
			"BabbageTransactionBody.UnmarshalCBOR: common validate pre conway set tags: %w",
			err,
		)
	}
	tmp.TxCollateral = coalesceUntaggedTransactionInputs(tmp.TxCollateral)
	tmp.TxReferenceInputs = coalesceUntaggedTransactionInputs(
		tmp.TxReferenceInputs,
	)
	if err := tmp.TxCollateral.CheckForDuplicates(); err != nil {
		return fmt.Errorf("collateral inputs: %w", err)
	}
	if err := tmp.TxRequiredSigners.CheckForDuplicates(); err != nil {
		return fmt.Errorf("required signers: %w", err)
	}
	if err := tmp.TxReferenceInputs.CheckForDuplicates(); err != nil {
		return fmt.Errorf("reference inputs: %w", err)
	}
	if err := tmp.TxMint.ValidateMintQuantities(); err != nil {
		return fmt.Errorf("mint: %w", err)
	}
	*b = BabbageTransactionBody(tmp.tBabbageTransactionBody)
	if err := b.DecodeTransactionBodyFieldPresence(cborData, b.Ttl, false); err != nil {
		return fmt.Errorf(
			"BabbageTransactionBody.UnmarshalCBOR: decode BabbageTransactionBody: %w",
			err,
		)
	}
	b.SetCborReference(cborData)
	return nil
}

func (b BabbageTransactionBody) MarshalCBOR() ([]byte, error) {
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	b.TxCertificates = common.PreConwayCertificates(b.TxCertificates)
	type tBabbageTransactionBody BabbageTransactionBody
	encoded, err := cbor.Encode((*tBabbageTransactionBody)(&b))
	if err != nil {
		return nil, fmt.Errorf(
			"BabbageTransactionBody.MarshalCBOR: cbor encode: %w",
			err,
		)
	}
	return common.EncodeTransactionBodyFromFieldMap(
		&b,
		encoded,
		0,
		1,
		2,
	)
}

func coalesceUntaggedTransactionInputs(
	set cbor.SetType[shelley.ShelleyTransactionInput],
) cbor.SetType[shelley.ShelleyTransactionInput] {
	wire := set.Cbor()
	if wire == nil {
		return set
	}
	var tag cbor.RawTag
	if _, err := cbor.Decode(wire, &tag); err == nil {
		return set
	}
	items := set.Items()
	seen := make(map[string]struct{}, len(items))
	uniqueItems := make([]shelley.ShelleyTransactionInput, 0, len(items))
	for _, item := range items {
		key := item.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		uniqueItems = append(uniqueItems, item)
	}
	ret := cbor.NewSetType(uniqueItems, false)
	ret.SetCbor(wire)
	return ret
}

// Id returns the transaction id, the hash of the body's CBOR. A body without
// stored CBOR is hashed from its current encoding.
func (b *BabbageTransactionBody) Id() common.Blake2b256 {
	if b.Cbor() != nil {
		// Decoded bodies take this path; it builds no MarshalCBOR method
		// value, which would copy the whole body.
		return b.TransactionBodyBase.Id()
	}
	return common.TransactionBodyId(&b.TransactionBodyBase, b.MarshalCBOR)
}

func (b *BabbageTransactionBody) Inputs() []common.TransactionInput {
	items := b.TxInputs.Items()
	ret := make([]common.TransactionInput, len(items))
	for i, input := range items {
		ret[i] = input
	}
	return ret
}

func (b *BabbageTransactionBody) Outputs() []common.TransactionOutput {
	ret := make([]common.TransactionOutput, len(b.TxOutputs))
	for i := range b.TxOutputs {
		ret[i] = &b.TxOutputs[i]
	}
	return ret
}

func (b *BabbageTransactionBody) Fee() *big.Int {
	return new(big.Int).SetUint64(b.TxFee)
}

func (b *BabbageTransactionBody) TTL() uint64 {
	return b.Ttl
}

func (b *BabbageTransactionBody) ValidityIntervalUpperBound() (uint64, bool) {
	return b.Ttl, b.Ttl != 0 || b.ValidityIntervalUpperBoundPresent()
}

func (b *BabbageTransactionBody) ValidityIntervalLowerBound() (uint64, bool) {
	return b.TxValidityIntervalStart,
		b.TxValidityIntervalStart != 0 || b.ValidityIntervalLowerBoundPresent()
}

// TransactionNetworkId returns the optional transaction network identifier. A non-zero
// value is necessarily present; zero is present only when the decoder saw
// transaction-body key 15 (or the caller marked it present explicitly).
func (b *BabbageTransactionBody) TransactionNetworkId() *uint8 {
	if b.NetworkIdPresent() || b.NetworkId != 0 {
		return &b.NetworkId
	}
	return nil
}

func (b *BabbageTransactionBody) SetNetworkIdPresence(present bool) {
	b.TransactionBodyBase.SetNetworkIdPresence(present)
}

func (t BabbageTransaction) TransactionNetworkId() *uint8 {
	return t.Body.TransactionNetworkId()
}

func (b *BabbageTransactionBody) SetValidityIntervalUpperBound(
	upperBound uint64,
) {
	b.Ttl = upperBound
	b.SetValidityIntervalUpperBoundPresence(true)
}

func (b *BabbageTransactionBody) ClearValidityIntervalUpperBound() {
	b.Ttl = 0
	b.SetValidityIntervalUpperBoundPresence(false)
}

func (b *BabbageTransactionBody) ValidityIntervalStart() uint64 {
	return b.TxValidityIntervalStart
}

func (b *BabbageTransactionBody) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	if b.Update == nil {
		return 0, nil
	}
	updateMap := make(map[common.Blake2b224]common.ProtocolParameterUpdate)
	for k, v := range b.Update.ProtocolParamUpdates {
		updateMap[k] = v
	}
	return b.Update.Epoch, updateMap
}

func (b *BabbageTransactionBody) Certificates() []common.Certificate {
	ret := make([]common.Certificate, len(b.TxCertificates))
	for i, cert := range b.TxCertificates {
		ret[i] = cert.Certificate
	}
	return ret
}

func (b *BabbageTransactionBody) Withdrawals() map[*common.Address]*big.Int {
	if b.TxWithdrawals == nil {
		return nil
	}
	ret := make(map[*common.Address]*big.Int)
	for k, v := range b.TxWithdrawals {
		ret[k] = new(big.Int).SetUint64(v)
	}
	return ret
}

func (b *BabbageTransactionBody) AuxDataHash() *common.Blake2b256 {
	return b.TxAuxDataHash
}

func (b *BabbageTransactionBody) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return b.TxMint
}

func (b *BabbageTransactionBody) Collateral() []common.TransactionInput {
	items := b.TxCollateral.Items()
	ret := make([]common.TransactionInput, len(items))
	for i, collateral := range items {
		ret[i] = collateral
	}
	return ret
}

func (b *BabbageTransactionBody) RequiredSigners() []common.Blake2b224 {
	return b.TxRequiredSigners.Items()
}

func (b *BabbageTransactionBody) ScriptDataHash() *common.Blake2b256 {
	return b.TxScriptDataHash
}

func (b *BabbageTransactionBody) ReferenceInputs() []common.TransactionInput {
	items := b.TxReferenceInputs.Items()
	ret := make([]common.TransactionInput, len(items))
	for i := range items {
		ret[i] = &items[i]
	}
	return ret
}

func (b *BabbageTransactionBody) CollateralReturn() common.TransactionOutput {
	// Return an actual nil if we have no value. If we return our nil pointer,
	// we get a non-nil interface containing a nil value, which is harder to
	// compare against
	if b.TxCollateralReturn == nil {
		return nil
	}
	return b.TxCollateralReturn
}

func (b *BabbageTransactionBody) TotalCollateral() *big.Int {
	return new(big.Int).SetUint64(b.TxTotalCollateral)
}

func (b *BabbageTransactionBody) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Alpha(b)
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *BabbageTransactionBody) Utxorpc() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpc(b)
}

const (
	DatumOptionTypeHash = 0
	DatumOptionTypeData = 1
)

type BabbageTransactionOutputDatumOption struct {
	hash *common.Blake2b256
	data *common.Datum
}

func validateDefiniteByteString(data []byte, name string) error {
	if len(data) == 0 || data[0]&cbor.CborTypeMask != cbor.CborTypeByteString {
		return fmt.Errorf("%s must be a CBOR byte string", name)
	}
	if data[0]&0x1f == 0x1f {
		return fmt.Errorf("%s must be a definite-length byte string", name)
	}
	return nil
}

func (d *BabbageTransactionOutputDatumOption) UnmarshalCBOR(
	cborData []byte,
) error {
	// Check the declared length before decoding into a slice, which
	// allocates in proportion to the declared item count.
	if n, _, indefinite := cbor.ArrayInfo(cborData); !indefinite && n >= 0 &&
		n != 2 {
		return fmt.Errorf(
			"unsupported datum option shape: expected 2 items, got %d",
			n,
		)
	}
	dec, err := cbor.NewImmutableCursor(cborData)
	if err != nil {
		return fmt.Errorf(
			"BabbageTransactionOutputDatumOption.UnmarshalCBOR: cbor new immutable cursor: %w",
			err,
		)
	}
	var items []cbor.RawMessage
	if _, _, err := dec.Decode(&items); err != nil {
		return fmt.Errorf(
			"BabbageTransactionOutputDatumOption.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(items) != 2 {
		return fmt.Errorf(
			"unsupported datum option shape: expected 2 items, got %d",
			len(items),
		)
	}
	datumOptionType, err := cbor.DecodeIdFromList(cborData)
	if err != nil {
		return fmt.Errorf(
			"BabbageTransactionOutputDatumOption.UnmarshalCBOR: cbor decode id from list: %w",
			err,
		)
	}
	d.hash = nil
	d.data = nil
	switch datumOptionType {
	case DatumOptionTypeHash:
		var hash common.Blake2b256
		if _, err := cbor.Decode([]byte(items[1]), &hash); err != nil {
			return fmt.Errorf(
				"BabbageTransactionOutputDatumOption.UnmarshalCBOR: decode common.Blake2b256: %w",
				err,
			)
		}
		d.hash = &hash
	case DatumOptionTypeData:
		var rawTag cbor.RawTag
		if _, err := cbor.Decode([]byte(items[1]), &rawTag); err != nil {
			return fmt.Errorf(
				"BabbageTransactionOutputDatumOption.UnmarshalCBOR: decode cbor.RawTag: %w",
				err,
			)
		}
		if rawTag.Number != cbor.CborTagCbor {
			return fmt.Errorf(
				"inline datum must use CBOR tag %d",
				cbor.CborTagCbor,
			)
		}
		if err := validateDefiniteByteString(rawTag.Content, "inline datum CBOR"); err != nil {
			return fmt.Errorf(
				"BabbageTransactionOutputDatumOption.UnmarshalCBOR: validate definite byte string: %w",
				err,
			)
		}
		var wrapped cbor.WrappedCbor
		if _, err := cbor.Decode([]byte(items[1]), &wrapped); err != nil {
			return fmt.Errorf(
				"BabbageTransactionOutputDatumOption.UnmarshalCBOR: decode cbor.WrappedCbor: %w",
				err,
			)
		}
		var datumValue common.Datum
		datumValue.SetCborReference(wrapped.Bytes())
		tmpData, err := data.Decode(wrapped.Bytes())
		if err != nil {
			return fmt.Errorf(
				"BabbageTransactionOutputDatumOption.UnmarshalCBOR: data decode: %w",
				err,
			)
		}
		datumValue.Data = tmpData
		d.data = &datumValue
	default:
		return fmt.Errorf("unsupported datum option type: %d", datumOptionType)
	}
	return nil
}

// IsDatumHash reports whether the datum option is the datum hash variant,
// [0, hash]. It returns false for a nil receiver.
func (d *BabbageTransactionOutputDatumOption) IsDatumHash() bool {
	return d != nil && d.hash != nil
}

// IsInlineDatum reports whether the datum option is the inline datum variant,
// [1, #6.24(data)]. It returns false for a nil receiver.
func (d *BabbageTransactionOutputDatumOption) IsInlineDatum() bool {
	return d != nil && d.data != nil
}

func (d *BabbageTransactionOutputDatumOption) MarshalCBOR() ([]byte, error) {
	var tmpObj []any
	if d.hash != nil {
		tmpObj = []any{DatumOptionTypeHash, d.hash}
	} else if d.data != nil {
		tmpContent, err := cbor.Encode(d.data)
		if err != nil {
			return nil, fmt.Errorf(
				"BabbageTransactionOutputDatumOption.MarshalCBOR: encode common.Datum: %w",
				err,
			)
		}
		tmpObj = []any{DatumOptionTypeData, cbor.Tag{Number: 24, Content: tmpContent}}
	} else {
		return nil, errors.New("unknown datum option type")
	}
	return cbor.Encode(&tmpObj)
}

type BabbageTransactionOutput struct {
	cbor.DecodeStoreCbor
	OutputAddress  common.Address                       `cbor:"0,keyasint,omitempty"`
	OutputAmount   mary.MaryTransactionOutputValue      `cbor:"1,keyasint,omitempty"`
	DatumOption    *BabbageTransactionOutputDatumOption `cbor:"2,keyasint,omitempty"`
	TxOutScriptRef *common.ScriptRef                    `cbor:"3,keyasint,omitempty"`
	legacyOutput   bool
}

func (o *BabbageTransactionOutput) UnmarshalCBOR(cborData []byte) error {
	return decodeBabbageTransactionOutput(o, cborData, false)
}

func decodeBabbageTransactionOutput(
	o *BabbageTransactionOutput,
	cborData []byte,
	lenientAddress bool,
) error {
	if len(cborData) > 0 && cborData[0] == 0xbb {
		return errors.New("babbage output map has an unsupported 64-bit length head")
	}
	if len(cborData) > 0 && (cborData[0]&0xe0) == 0xa0 {
		type tBabbageTransactionOutput BabbageTransactionOutput
		var tmp tBabbageTransactionOutput
		if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"decodeBabbageTransactionOutput: decode tBabbageTransactionOutput: %w",
				err,
			)
		}
		// NOTE: Cardano.Ledger.Babbage.TxOut requires address (key 0) and
		// value (key 1). The struct tags are omitempty, so a missing key
		// cannot be told from a zero value after typed decoding.
		presentAddress, presentValue, err := babbageOutputRequiredKeys(cborData)
		if err != nil {
			return fmt.Errorf(
				"decodeBabbageTransactionOutput: babbage output required keys: %w",
				err,
			)
		}
		if !presentAddress {
			return errors.New(
				"babbage transaction output map is missing the address (key 0)",
			)
		}
		if !presentValue {
			return errors.New(
				"babbage transaction output map is missing the value (key 1)",
			)
		}
		if err := common.CheckOutputAddress(tmp.OutputAddress); err != nil {
			return fmt.Errorf("decodeBabbageTransactionOutput: %w", err)
		}
		*o = BabbageTransactionOutput(tmp)
		if err := common.CheckAddressFullyConsumed(o.OutputAddress); err != nil {
			return fmt.Errorf(
				"decodeBabbageTransactionOutput: common check address fully consumed: %w",
				err,
			)
		}
	} else {
		// Legacy outputs use the pre-Babbage array form.
		var tmpOutput alonzo.AlonzoTransactionOutput
		if _, err := cbor.Decode(cborData, &tmpOutput); err != nil {
			return fmt.Errorf(
				"decodeBabbageTransactionOutput: decode alonzo.AlonzoTransactionOutput: %w",
				err,
			)
		}
		// Clear Babbage-only fields to avoid leaking state from a prior decode
		o.TxOutScriptRef = nil
		if !lenientAddress {
			if err := common.CheckAddressFullyConsumed(
				tmpOutput.OutputAddress,
			); err != nil {
				return fmt.Errorf(
					"decodeBabbageTransactionOutput: common check address fully consumed: %w",
					err,
				)
			}
		}
		// Copy from temp legacy object to Babbage format
		o.OutputAddress = tmpOutput.OutputAddress
		o.OutputAmount = tmpOutput.OutputAmount
		// Copy datum hash if present in legacy Alonzo output
		if tmpOutput.OutputDatumHash != nil {
			o.DatumOption = &BabbageTransactionOutputDatumOption{
				hash: tmpOutput.OutputDatumHash,
			}
		} else {
			o.DatumOption = nil
		}
		o.legacyOutput = true
	}
	// Save original CBOR
	o.SetCborReference(cborData)
	return nil
}

func babbageOutputRequiredKeys(data []byte) (bool, bool, error) {
	count, headerSize, indefinite := cbor.MapInfo(data)
	if count < 0 {
		return false, false, errors.New("invalid babbage output map")
	}
	cursor, err := cbor.NewImmutableCursor(data)
	if err != nil {
		return false, false, err
	}
	if err := cursor.Advance(int(headerSize)); err != nil {
		return false, false, err
	}
	var address, value bool
	for i := 0; indefinite || i < count; i++ {
		if indefinite && cursor.Position() < len(data) &&
			data[cursor.Position()] == 0xff {
			break
		}
		start, size, err := cursor.Skip()
		if err != nil {
			return false, false, err
		}
		keyBytes := data[start : start+size]
		if len(keyBytes) == 1 {
			address = address || keyBytes[0] == 0
			value = value || keyBytes[0] == 1
		} else if keyBytes[0]&0xe0 == 0 ||
			keyBytes[0]&0xe0 == cbor.CborTypeTag {
			var key uint64
			if _, err := cbor.Decode(keyBytes, &key); err == nil {
				address = address || key == 0
				value = value || key == 1
			}
		}
		if address && value {
			break
		}
		if _, _, err := cursor.Skip(); err != nil {
			return false, false, err
		}
	}
	return address, value, nil
}

func (o *BabbageTransactionOutput) MarshalCBOR() ([]byte, error) {
	if o.legacyOutput {
		tmpOutput := alonzo.AlonzoTransactionOutput{
			OutputAddress: o.OutputAddress,
			OutputAmount:  o.OutputAmount,
		}
		// Copy datum hash if present
		if o.DatumOption != nil && o.DatumOption.hash != nil {
			tmpOutput.OutputDatumHash = o.DatumOption.hash
		}
		return cbor.Encode(&tmpOutput)
	}
	type tBabbageTransactionOutput BabbageTransactionOutput
	return cbor.Encode((*tBabbageTransactionOutput)(o))
}

func (o BabbageTransactionOutput) MarshalJSON() ([]byte, error) {
	tmpObj := struct {
		Address   common.Address                                  `json:"address"`
		Amount    uint64                                          `json:"amount"`
		Assets    *common.MultiAsset[common.MultiAssetTypeOutput] `json:"assets,omitempty"`
		Datum     *common.Datum                                   `json:"datum,omitempty"`
		DatumHash string                                          `json:"datumHash,omitempty"`
	}{
		Address: o.OutputAddress,
		Amount:  o.OutputAmount.Amount,
		Assets:  o.OutputAmount.Assets,
	}
	if o.DatumOption != nil {
		if o.DatumOption.hash != nil {
			tmpObj.DatumHash = o.DatumOption.hash.String()
		}
		if o.DatumOption.data != nil {
			tmpObj.Datum = o.DatumOption.data
		}
	}
	return json.Marshal(&tmpObj)
}

func (o BabbageTransactionOutput) ToPlutusData() data.PlutusData {
	var valueData [][2]data.PlutusData
	// The ada entry is present even at zero: cardano-ledger's
	// transCoinToValue builds PV1.singleton adaSymbol adaToken c for any c.
	valueData = append(
		valueData,
		[2]data.PlutusData{
			data.NewByteString(nil),
			data.NewMap(
				[][2]data.PlutusData{
					{
						data.NewByteString(nil),
						data.NewInteger(
							new(big.Int).SetUint64(o.OutputAmount.Amount),
						),
					},
				},
			),
		},
	)
	if o.OutputAmount.Assets != nil {
		assetData := o.OutputAmount.Assets.ToPlutusData()
		assetDataMap, ok := assetData.(*data.Map)
		if !ok {
			return nil
		}
		valueData = append(
			valueData,
			assetDataMap.Pairs()...,
		)
	}
	var datumOptionPd data.PlutusData
	switch {
	case o.DatumOption == nil:
		datumOptionPd = data.NewConstr(0)
	case o.DatumOption.hash != nil:
		datumOptionPd = data.NewConstr(
			1,
			data.NewByteString(o.DatumOption.hash.Bytes()),
		)
	case o.DatumOption.data != nil:
		// Normalize: cardano-ledger rebuilds every script-visible value, so a
		// script always observes the encoding the Plutus encoder writes, never
		// the definite/indefinite-length choice this transaction was built
		// with. serialiseData exposes the difference.
		datumOptionPd = data.NewConstr(
			2,
			data.NormalizeShared(o.DatumOption.data.Data),
		)
	}
	var scriptRefPd data.PlutusData
	if o.TxOutScriptRef == nil {
		scriptRefPd = data.NewConstr(1)
	} else {
		scriptRefPd = data.NewConstr(
			0,
			data.NewByteString(
				o.TxOutScriptRef.Script.Hash().Bytes(),
			),
		)
	}
	tmpData := data.NewConstr(
		0,
		o.OutputAddress.ToPlutusData(),
		data.NewMap(valueData),
		datumOptionPd,
		scriptRefPd,
	)
	return tmpData
}

func (o BabbageTransactionOutput) Address() common.Address {
	return o.OutputAddress
}

func (o BabbageTransactionOutput) ScriptRef() common.Script {
	if o.TxOutScriptRef == nil {
		return nil
	}
	return o.TxOutScriptRef.Script
}

func (o BabbageTransactionOutput) Amount() *big.Int {
	return new(big.Int).SetUint64(o.OutputAmount.Amount)
}

func (o BabbageTransactionOutput) Assets() *common.MultiAsset[common.MultiAssetTypeOutput] {
	return o.OutputAmount.Assets
}

func (o BabbageTransactionOutput) DatumHash() *common.Blake2b256 {
	if o.DatumOption != nil {
		if o.DatumOption.hash != nil {
			return o.DatumOption.hash
		}
		if o.DatumOption.data != nil {
			hash := o.DatumOption.data.Hash()
			return &hash
		}
	}
	return nil
}

func (o BabbageTransactionOutput) Datum() *common.Datum {
	if o.DatumOption != nil {
		return o.DatumOption.data
	}
	return nil
}

func (o BabbageTransactionOutput) UtxorpcV1Alpha() (*utxorpc.TxOutput, error) {
	// Handle address bytes
	addressBytes, err := o.OutputAddress.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get output address bytes: %w", err)
	}
	var address []byte
	if addressBytes == nil {
		address = []byte{}
	} else {
		address = addressBytes
	}

	var assets []*utxorpc.Multiasset
	if o.Assets() != nil {
		tmpAssets := o.Assets()
		for _, policyId := range tmpAssets.Policies() {
			ma := &utxorpc.Multiasset{
				PolicyId: policyId.Bytes(),
			}
			for _, assetName := range tmpAssets.Assets(policyId) {
				amount := tmpAssets.Asset(policyId, assetName)
				asset := &utxorpc.Asset{
					Name: assetName,
					Quantity: &utxorpc.Asset_OutputCoin{
						OutputCoin: common.BigIntToUtxorpcBigInt(amount),
					},
				}
				ma.Assets = append(ma.Assets, asset)
			}
			assets = append(assets, ma)
		}
	}

	var datum *utxorpc.Datum
	if o.DatumOption != nil && o.DatumOption.hash != nil {
		datum = &utxorpc.Datum{Hash: o.DatumOption.hash.Bytes()}
	} else if o.DatumOption != nil && o.DatumOption.data != nil {
		payload, err := common.PlutusDataToUtxorpc(o.DatumOption.data.Data)
		if err != nil {
			return nil, fmt.Errorf("failed to convert inline datum: %w", err)
		}
		datum = &utxorpc.Datum{
			Hash:         o.DatumHash().Bytes(),
			Payload:      payload,
			OriginalCbor: o.DatumOption.data.Cbor(),
		}
	}

	var script *utxorpc.Script
	if o.TxOutScriptRef != nil && o.TxOutScriptRef.Script != nil {
		script, err = common.ScriptToUtxorpc(o.TxOutScriptRef.Script)
		// The schema cannot express every script the ledger accepts; the rest
		// of the output is still accurate, so omit only the script.
		if errors.Is(err, common.ErrScriptNotRepresentable) {
			script, err = nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf(
				"failed to convert reference script: %w",
				err,
			)
		}
	}

	return &utxorpc.TxOutput{
		Address: address,
		Coin:    common.BigIntToUtxorpcBigInt(o.Amount()),
		Assets:  assets,
		Datum:   datum,
		Script:  script,
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (o BabbageTransactionOutput) Utxorpc() (*utxorpc.TxOutput, error) {
	return o.UtxorpcV1Alpha()
}

func (o BabbageTransactionOutput) String() string {
	assets := ""
	if o.OutputAmount.Assets != nil {
		if as := o.OutputAmount.Assets.String(); as != "[]" {
			assets = " assets=" + as
		}
	}
	return fmt.Sprintf(
		"(BabbageTransactionOutput address=%s amount=%d%s)",
		o.OutputAddress.String(),
		o.OutputAmount.Amount,
		assets,
	)
}

type BabbageTransactionWitnessSet struct {
	cbor.DecodeStoreCbor
	VkeyWitnesses      []common.VkeyWitness      `cbor:"0,keyasint,omitempty"`
	WsNativeScripts    []common.NativeScript     `cbor:"1,keyasint,omitempty"`
	BootstrapWitnesses []common.BootstrapWitness `cbor:"2,keyasint,omitempty"`
	WsPlutusV1Scripts  []common.PlutusV1Script   `cbor:"3,keyasint,omitempty"`
	WsPlutusData       alonzo.PlutusDataList     `cbor:"4,keyasint,omitempty"`
	WsRedeemers        alonzo.AlonzoRedeemers    `cbor:"5,keyasint,omitempty"`
	WsPlutusV2Scripts  []common.PlutusV2Script   `cbor:"6,keyasint,omitempty"`
}

func (w *BabbageTransactionWitnessSet) UnmarshalCBOR(cborData []byte) error {
	type tBabbageTransactionWitnessSet BabbageTransactionWitnessSet
	var tmp tBabbageTransactionWitnessSet
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"BabbageTransactionWitnessSet.UnmarshalCBOR: decode tBabbageTransactionWitnessSet: %w",
			err,
		)
	}
	if err := common.ValidatePreConwaySetTags(cborData, 0, 1, 2, 3, 4, 5, 6); err != nil {
		return fmt.Errorf(
			"BabbageTransactionWitnessSet.UnmarshalCBOR: common validate pre conway set tags: %w",
			err,
		)
	}
	if err := common.ValidateNativeScriptConstructors(tmp.WsNativeScripts, 5); err != nil {
		return fmt.Errorf(
			"BabbageTransactionWitnessSet.UnmarshalCBOR: common validate native script constructors: %w",
			err,
		)
	}
	if err := common.ValidateRedeemerTagLimit(
		tmp.WsRedeemers,
		common.RedeemerTagReward,
	); err != nil {
		return fmt.Errorf("invalid Babbage redeemers: %w", err)
	}
	*w = BabbageTransactionWitnessSet(tmp)
	w.SetCbor(cborData)
	return nil
}

func (w *BabbageTransactionWitnessSet) MarshalCBOR() ([]byte, error) {
	// Return stored CBOR if available
	if w.Cbor() != nil {
		return w.Cbor(), nil
	}

	// When encoding from scratch, we need to use indefinite-length encoding
	// for WsPlutusData to match the original on-chain format

	// Create a temporary witness set for encoding
	type tempWitnessSet struct {
		cbor.DecodeStoreCbor
		VkeyWitnesses      []common.VkeyWitness      `cbor:"0,keyasint,omitempty"`
		WsNativeScripts    []common.NativeScript     `cbor:"1,keyasint,omitempty"`
		BootstrapWitnesses []common.BootstrapWitness `cbor:"2,keyasint,omitempty"`
		WsPlutusV1Scripts  []common.PlutusV1Script   `cbor:"3,keyasint,omitempty"`
		WsPlutusData       cbor.IndefLengthList      `cbor:"4,keyasint,omitempty"` // Use indefinite-length for Plutus data
		WsRedeemers        alonzo.AlonzoRedeemers    `cbor:"5,keyasint,omitempty"`
		WsPlutusV2Scripts  []common.PlutusV2Script   `cbor:"6,keyasint,omitempty"`
	}

	// Convert WsPlutusData to IndefLengthList
	var plutusDataIndefList cbor.IndefLengthList
	if len(w.WsPlutusData.Items) > 0 {
		plutusDataIndefList = make(
			cbor.IndefLengthList,
			len(w.WsPlutusData.Items),
		)
		for i, datum := range w.WsPlutusData.Items {
			plutusDataIndefList[i] = datum
		}
	}

	temp := tempWitnessSet{
		VkeyWitnesses:      w.VkeyWitnesses,
		WsNativeScripts:    w.WsNativeScripts,
		BootstrapWitnesses: w.BootstrapWitnesses,
		WsPlutusV1Scripts:  w.WsPlutusV1Scripts,
		WsPlutusData:       plutusDataIndefList,
		WsRedeemers:        w.WsRedeemers,
		WsPlutusV2Scripts:  w.WsPlutusV2Scripts,
	}

	return cbor.Encode(&temp)
}

func (w BabbageTransactionWitnessSet) Vkey() []common.VkeyWitness {
	return w.VkeyWitnesses
}

func (w BabbageTransactionWitnessSet) Bootstrap() []common.BootstrapWitness {
	return w.BootstrapWitnesses
}

func (w BabbageTransactionWitnessSet) NativeScripts() []common.NativeScript {
	return w.WsNativeScripts
}

func (w BabbageTransactionWitnessSet) PlutusV1Scripts() []common.PlutusV1Script {
	return w.WsPlutusV1Scripts
}

func (w BabbageTransactionWitnessSet) PlutusV2Scripts() []common.PlutusV2Script {
	return w.WsPlutusV2Scripts
}

func (w BabbageTransactionWitnessSet) PlutusV3Scripts() []common.PlutusV3Script {
	// No plutus v3 scripts in Babbage
	return nil
}

func (w BabbageTransactionWitnessSet) PlutusData() []common.Datum {
	return w.WsPlutusData.Items
}

func (w BabbageTransactionWitnessSet) Redeemers() common.TransactionWitnessRedeemers {
	return w.WsRedeemers
}

type BabbageTransaction struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	Body       BabbageTransactionBody
	WitnessSet BabbageTransactionWitnessSet
	TxIsValid  bool
	TxMetadata common.TransactionMetadatum
	auxData    common.AuxiliaryData
}

func (t *BabbageTransaction) UnmarshalCBOR(cborData []byte) error {
	// Reset cached/derived fields to avoid stale state on receiver reuse
	t.TxMetadata = nil
	t.auxData = nil

	envelope, err := transactionwire.DecodeAlonzoFamilyEnvelope(cborData)
	if err != nil {
		return fmt.Errorf(
			"BabbageTransaction.UnmarshalCBOR: transactionwire decode alonzo family envelope: %w",
			err,
		)
	}

	// Decode body
	if _, err := cbor.Decode(envelope.Body, &t.Body); err != nil {
		return fmt.Errorf("failed to decode transaction body: %w", err)
	}

	// Decode witness set
	if _, err := cbor.Decode(envelope.WitnessSet, &t.WitnessSet); err != nil {
		return fmt.Errorf("failed to decode transaction witness set: %w", err)
	}

	isValid, metadataRaw, err := envelope.DecodeValidityAndAuxiliaryData()
	if err != nil {
		return fmt.Errorf(
			"BabbageTransaction.UnmarshalCBOR: decode transactionwire.AlonzoFamilyEnvelope: %w",
			err,
		)
	}
	t.TxIsValid = isValid
	if len(metadataRaw) > 0 && metadataRaw[0] != 0xF6 &&
		(len(metadataRaw) != 1 ||
			(metadataRaw[0] != 0xF4 && metadataRaw[0] != 0xF5)) {
		// 0xF6 is CBOR null

		// Decode auxiliary data using the transaction era's consensus rules.
		auxData, err := common.DecodeAuxiliaryDataForEra(
			metadataRaw,
			common.AuxiliaryDataEraBabbage,
		)
		if err != nil {
			return fmt.Errorf("failed to decode auxiliary data: %w", err)
		}
		t.auxData = auxData
		metadata, err := auxData.Metadata()
		if err != nil {
			return fmt.Errorf("failed to decode auxiliary metadata: %w", err)
		}
		if metadata != nil {
			t.TxMetadata = metadata
		}
	}

	t.SetCbor(cborData)
	return nil
}

func (t BabbageTransaction) Metadata() common.TransactionMetadatum {
	return t.TxMetadata
}

func (t BabbageTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (BabbageTransaction) Type() int {
	return TxTypeBabbage
}

func (t BabbageTransaction) Hash() common.Blake2b256 {
	return t.Id()
}

func (t BabbageTransaction) Id() common.Blake2b256 {
	return t.Body.Id()
}

// LeiosHash returns the Blake2b-256 hash of the transaction's CBOR. The value
// is recomputed on every call: it is not memoized on the transaction, because
// era transaction types are copied by value and an in-struct cache cannot be
// populated safely from a shared receiver.
func (t BabbageTransaction) LeiosHash() common.Blake2b256 {
	return common.Blake2b256Hash(t.Cbor())
}

func (t BabbageTransaction) Inputs() []common.TransactionInput {
	return t.Body.Inputs()
}

func (t BabbageTransaction) Outputs() []common.TransactionOutput {
	return t.Body.Outputs()
}

func (t BabbageTransaction) Fee() *big.Int {
	return t.Body.Fee()
}

func (t BabbageTransaction) TTL() uint64 {
	return t.Body.TTL()
}

func (t BabbageTransaction) ValidityIntervalUpperBound() (uint64, bool) {
	return t.Body.ValidityIntervalUpperBound()
}

func (t BabbageTransaction) ValidityIntervalLowerBound() (uint64, bool) {
	return t.Body.ValidityIntervalLowerBound()
}

func (t BabbageTransaction) ValidityIntervalStart() uint64 {
	return t.Body.ValidityIntervalStart()
}

func (t BabbageTransaction) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return t.Body.ProtocolParameterUpdates()
}

func (t BabbageTransaction) ReferenceInputs() []common.TransactionInput {
	return t.Body.ReferenceInputs()
}

func (t BabbageTransaction) Collateral() []common.TransactionInput {
	return t.Body.Collateral()
}

func (t BabbageTransaction) CollateralReturn() common.TransactionOutput {
	return t.Body.CollateralReturn()
}

func (t BabbageTransaction) TotalCollateral() *big.Int {
	return t.Body.TotalCollateral()
}

func (t BabbageTransaction) TotalCollateralPresent() bool {
	return t.Body.TotalCollateralPresent() || t.Body.TxTotalCollateral != 0
}

func (t BabbageTransaction) Certificates() []common.Certificate {
	return t.Body.Certificates()
}

func (t BabbageTransaction) Withdrawals() map[*common.Address]*big.Int {
	return t.Body.Withdrawals()
}

func (t BabbageTransaction) AuxDataHash() *common.Blake2b256 {
	return t.Body.AuxDataHash()
}

func (t BabbageTransaction) ScriptDataHash() *common.Blake2b256 {
	return t.Body.ScriptDataHash()
}

func (t BabbageTransaction) VotingProcedures() common.VotingProcedures {
	return t.Body.VotingProcedures()
}

func (t BabbageTransaction) RequiredSigners() []common.Blake2b224 {
	return t.Body.RequiredSigners()
}

func (t BabbageTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return t.Body.AssetMint()
}

func (t BabbageTransaction) ProposalProcedures() []common.ProposalProcedure {
	return t.Body.ProposalProcedures()
}

func (t BabbageTransaction) CurrentTreasuryValue() *big.Int {
	return t.Body.CurrentTreasuryValue()
}

func (t BabbageTransaction) Donation() *big.Int {
	return t.Body.Donation()
}

func (t BabbageTransaction) IsValid() bool {
	return t.TxIsValid
}

func (t BabbageTransaction) Consumed() []common.TransactionInput {
	if t.IsValid() {
		return t.Inputs()
	} else {
		return t.Collateral()
	}
}

func (t BabbageTransaction) Produced() []common.Utxo {
	if t.IsValid() {
		outputs := t.Outputs()
		txId := t.Hash()
		ret := make([]common.Utxo, 0, len(outputs))
		for idx, output := range outputs {
			ret = append(
				ret,
				common.Utxo{
					Id: shelley.ShelleyTransactionInput{
						TxId:        txId,
						OutputIndex: uint32(idx),
					},
					Output: output,
				},
			)
		}
		return ret
	} else {
		if t.CollateralReturn() == nil {
			return []common.Utxo{}
		}
		return []common.Utxo{
			{
				Id: shelley.ShelleyTransactionInput{
					TxId: t.Hash(),
					// The output count is bounded by the transaction size
					// limit, orders of magnitude below MaxUint32.
					//nolint:gosec // G115: see above
					OutputIndex: uint32(len(t.Outputs())),
				},
				Output: t.CollateralReturn(),
			},
		}
	}
}

func (t BabbageTransaction) Witnesses() common.TransactionWitnessSet {
	return t.WitnessSet
}

func (t *BabbageTransaction) MarshalCBOR() ([]byte, error) {
	// If we have stored CBOR (from decode), return it to preserve metadata bytes
	cborData := t.DecodeStoreCbor.Cbor()
	if cborData != nil {
		return cborData, nil
	}
	bodyCbor := t.Body.Cbor()
	witnessCbor := t.WitnessSet.Cbor()
	if len(bodyCbor) > 0 && len(witnessCbor) > 0 {
		var auxCbor []byte
		if t.auxData != nil && len(t.auxData.Cbor()) > 0 {
			auxCbor = t.auxData.Cbor()
		} else if t.TxMetadata != nil {
			auxCbor = t.TxMetadata.Cbor()
		}
		return common.ReassembleTransactionCbor(
			bodyCbor,
			witnessCbor,
			t.TxIsValid,
			auxCbor,
		), nil
	}
	// Otherwise, construct and encode
	tmpObj := []any{
		t.Body,
		t.WitnessSet,
		t.TxIsValid,
	}
	if t.auxData != nil && len(t.auxData.Cbor()) > 0 {
		tmpObj = append(tmpObj, cbor.RawMessage(t.auxData.Cbor()))
	} else if t.TxMetadata != nil {
		tmpObj = append(tmpObj, cbor.RawMessage(t.TxMetadata.Cbor()))
	} else {
		tmpObj = append(tmpObj, nil)
	}
	return cbor.Encode(tmpObj)
}

func (t BabbageTransaction) Cbor() []byte {
	// Return stored CBOR if we have any
	cborData := t.DecodeStoreCbor.Cbor()
	if cborData != nil {
		return cborData[:]
	}
	// Return immediately if the body CBOR is also empty, which implies an empty TX object
	if t.Body.Cbor() == nil {
		return nil
	}
	// Delegate to MarshalCBOR which handles encoding
	cborData, err := t.MarshalCBOR()
	if err != nil {
		panic("CBOR encoding that should never fail has failed: " + err.Error())
	}
	return cborData
}

func (t BabbageTransaction) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpcV1Alpha(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Babbage transaction: %w", err)
	}
	return tx, nil
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (t BabbageTransaction) Utxorpc() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpc(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Babbage transaction: %w", err)
	}
	return tx, nil
}

func NewBabbageBlockFromCbor(
	data []byte,
	config ...common.VerifyConfig,
) (*BabbageBlock, error) {
	var cfg common.VerifyConfig
	if len(config) > 0 {
		cfg = config[0]
	}
	// Default: validation enabled (SkipBodyHashValidation = false)

	var babbageBlock BabbageBlock
	if _, err := cbor.DecodeExact(data, &babbageBlock); err != nil {
		return nil, fmt.Errorf("decode Babbage block error: %w", err)
	}

	// Validate body hash during parsing if not skipped
	if !cfg.SkipBodyHashValidation {
		if babbageBlock.BlockHeader == nil {
			return nil, errors.New("babbage block header is nil")
		}
		if err := common.ValidateBlockBodyHash(
			data,
			babbageBlock.BlockHeader.BlockBodyHash(),
			EraNameBabbage,
			5, // Babbage+ has 5 elements: header, txs, witnesses, aux, invalid
		); err != nil {
			return nil, fmt.Errorf(
				"NewBabbageBlockFromCbor: common validate block body hash: %w",
				err,
			)
		}
	}

	return &babbageBlock, nil
}

func NewBabbageBlockHeaderFromCbor(data []byte) (*BabbageBlockHeader, error) {
	var babbageBlockHeader BabbageBlockHeader
	if _, err := cbor.DecodeExact(data, &babbageBlockHeader); err != nil {
		return nil, fmt.Errorf("decode Babbage block header error: %w", err)
	}
	return &babbageBlockHeader, nil
}

func NewBabbageTransactionBodyFromCbor(
	data []byte,
) (*BabbageTransactionBody, error) {
	var babbageTx BabbageTransactionBody
	if _, err := cbor.DecodeExact(data, &babbageTx); err != nil {
		return nil, fmt.Errorf("decode Babbage transaction body error: %w", err)
	}
	return &babbageTx, nil
}

func NewBabbageTransactionFromCbor(data []byte) (*BabbageTransaction, error) {
	var babbageTx BabbageTransaction
	if _, err := cbor.DecodeExact(data, &babbageTx); err != nil {
		return nil, fmt.Errorf("decode Babbage transaction error: %w", err)
	}
	return &babbageTx, nil
}

func NewBabbageTransactionOutputFromCbor(
	data []byte,
) (*BabbageTransactionOutput, error) {
	var babbageTxOutput BabbageTransactionOutput
	if _, err := cbor.DecodeExact(data, &babbageTxOutput); err != nil {
		return nil, fmt.Errorf(
			"decode Babbage transaction output error: %w",
			err,
		)
	}
	return &babbageTxOutput, nil
}

// NewBabbageTransactionOutputFromCborLenient decodes an output held in the
// ledger state rather than one carried by a new transaction. Outputs created
// before Babbage could carry bytes past their address payload, and they stay
// in the UTxO set after the hard fork, so the ledger decodes its own UTxO with
// fromCborBackwardsBothAddr in every era (decShareCBOR for BabbageTxOut in
// cardano-ledger eras/babbage/impl/src/Cardano/Ledger/Babbage/TxOut.hs). The
// address is cropped to its payload as there; TrailingBytes reports what was
// dropped. Only the legacy array form is lenient: the map form exists from
// Babbage on, whose transactions were already decoded rigorously, so no such
// output in the ledger state carries the bytes. Transaction and block
// decoding must keep using NewBabbageTransactionOutputFromCbor, which rejects
// such an address.
func NewBabbageTransactionOutputFromCborLenient(
	data []byte,
) (*BabbageTransactionOutput, error) {
	var babbageTxOutput BabbageTransactionOutput
	if _, err := cbor.DecodeExact(
		data,
		&lenientBabbageTransactionOutput{&babbageTxOutput},
	); err != nil {
		return nil, fmt.Errorf(
			"decode Babbage transaction output error: %w",
			err,
		)
	}
	return &babbageTxOutput, nil
}

type lenientBabbageTransactionOutput struct {
	out *BabbageTransactionOutput
}

func (l *lenientBabbageTransactionOutput) UnmarshalCBOR(data []byte) error {
	return decodeBabbageTransactionOutput(l.out, data, true)
}
