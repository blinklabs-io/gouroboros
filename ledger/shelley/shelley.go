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

package shelley

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

const (
	EraIdShelley   = 1
	EraNameShelley = "Shelley"

	// MinProtocolVersionShelley is the lowest protocol major
	// version that belongs to the Shelley era.
	MinProtocolVersionShelley = 2
	// MaxProtocolVersionShelley is the highest protocol major
	// version that belongs to the Shelley era.
	MaxProtocolVersionShelley = 2

	BlockTypeShelley = 2

	BlockHeaderTypeShelley = 1

	TxTypeShelley = 1
)

var EraShelley = common.Era{
	Id:   EraIdShelley,
	Name: EraNameShelley,
}

func init() {
	common.RegisterEra(EraShelley)
}

type ShelleyBlock struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockHeader            *ShelleyBlockHeader
	TransactionBodies      []ShelleyTransactionBody
	TransactionWitnessSets []ShelleyTransactionWitnessSet
	TransactionMetadataSet common.TransactionMetadataSet
}

func (b *ShelleyBlock) UnmarshalCBOR(cborData []byte) error {
	parts, err := common.DecodeBlockTransactionParts[ShelleyBlockHeader, ShelleyTransactionBody, ShelleyTransactionWitnessSet](
		cborData,
		[]uint64{0, 1, 2},
	)
	if err != nil {
		return err
	}
	// First, decode the block structure normally
	type tmpShelleyBlock struct {
		cbor.StructAsArray
		BlockHeader            cbor.RawMessage
		TransactionBodies      cbor.RawMessage
		TransactionWitnessSets cbor.RawMessage
		TransactionMetadataSet common.TransactionMetadataSet
	}
	var tmp tmpShelleyBlock
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ShelleyBlock.UnmarshalCBOR: decode tShelleyBlock: %w",
			err,
		)
	}
	if err := tmp.TransactionMetadataSet.ValidateIndices(
		len(parts.Bodies),
	); err != nil {
		return fmt.Errorf(
			"ShelleyBlock.UnmarshalCBOR: validate indices: %w",
			err,
		)
	}
	if err := tmp.TransactionMetadataSet.ValidateAuxiliaryDataForEra(
		common.AuxiliaryDataEraShelley,
	); err != nil {
		return fmt.Errorf(
			"ShelleyBlock.UnmarshalCBOR: validate auxiliary data for era: %w",
			err,
		)
	}
	for _, witnessSet := range parts.Witnesses {
		if err := common.ValidatePreAllegraNativeScripts(
			witnessSet.WsNativeScripts,
		); err != nil {
			return fmt.Errorf(
				"ShelleyBlock.UnmarshalCBOR: common validate pre allegra native scripts: %w",
				err,
			)
		}
	}
	b.BlockHeader = parts.Header
	b.TransactionBodies = parts.Bodies
	b.TransactionWitnessSets = parts.Witnesses
	b.TransactionMetadataSet = tmp.TransactionMetadataSet
	b.SetCbor(cborData)

	// Extract and store CBOR for each component (bodies, witnesses, metadata)
	// This ensures tx.Body.Cbor(), tx.WitnessSet.Cbor(), etc. return the original bytes
	if err := common.ExtractAndSetTransactionCbor(
		b.Cbor(),
		func(i int, data []byte) { b.TransactionBodies[i].SetCborReference(data) },
		func(i int, data []byte) {
			b.TransactionWitnessSets[i].SetCborReference(data)
		},
		func(data []byte) { b.TransactionMetadataSet.SetCborReference(data) },
		len(b.TransactionBodies),
		len(b.TransactionWitnessSets),
	); err != nil {
		return fmt.Errorf(
			"ShelleyBlock.UnmarshalCBOR: common extract and set transaction cbor: %w",
			err,
		)
	}

	// Note: Metadata is stored in TransactionMetadataSet with raw CBOR already preserved

	return nil
}

func (b *ShelleyBlock) MarshalCBOR() ([]byte, error) {
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	// Ensure nil slices encode as empty arrays, not CBOR null
	txBodies := b.TransactionBodies
	if txBodies == nil {
		txBodies = []ShelleyTransactionBody{}
	}
	txWitnesses := b.TransactionWitnessSets
	if txWitnesses == nil {
		txWitnesses = []ShelleyTransactionWitnessSet{}
	}
	return cbor.Encode([]any{
		b.BlockHeader,
		txBodies,
		txWitnesses,
		b.TransactionMetadataSet,
	})
}

func (*ShelleyBlock) Type() int {
	return BlockTypeShelley
}

func (b *ShelleyBlock) Hash() common.Blake2b256 {
	return b.BlockHeader.Hash()
}

func (b *ShelleyBlock) Header() common.BlockHeader {
	return b.BlockHeader
}

func (b *ShelleyBlock) PrevHash() common.Blake2b256 {
	return b.BlockHeader.PrevHash()
}

func (b *ShelleyBlock) BlockNumber() uint64 {
	return b.BlockHeader.BlockNumber()
}

func (b *ShelleyBlock) SlotNumber() uint64 {
	return b.BlockHeader.SlotNumber()
}

func (b *ShelleyBlock) IssuerVkey() common.IssuerVkey {
	return b.BlockHeader.IssuerVkey()
}

func (b *ShelleyBlock) BlockBodySize() uint64 {
	return b.BlockHeader.BlockBodySize()
}

func (b *ShelleyBlock) Era() common.Era {
	return EraShelley
}

func (b *ShelleyBlock) Transactions() []common.Transaction {
	if len(b.TransactionBodies) != len(b.TransactionWitnessSets) {
		return []common.Transaction{}
	}
	ret := make([]common.Transaction, len(b.TransactionBodies))
	// #nosec G115
	for idx := range b.TransactionBodies {
		tx := &ShelleyTransaction{
			Body:       b.TransactionBodies[idx],
			WitnessSet: b.TransactionWitnessSets[idx],
		}
		// Populate metadata and preserve original auxiliary CBOR when present
		if metadata, ok := b.TransactionMetadataSet.GetMetadata(uint(idx)); ok {
			tx.TxMetadata = metadata
		}
		if raw, ok := b.TransactionMetadataSet.GetRawMetadata(uint(idx)); ok &&
			len(raw) > 0 {
			// Decode auxiliary data from raw CBOR and set auxData for hashing
			if aux, err := common.DecodeAuxiliaryDataForEra(raw, common.AuxiliaryDataEraShelley); err == nil &&
				aux != nil {
				tx.auxData = aux
			}
		}
		ret[idx] = tx
	}
	return ret
}

func (b *ShelleyBlock) UtxorpcV1Alpha() (*utxorpc.Block, error) {
	tmpTxs := b.Transactions()
	txs := make([]*utxorpc.Tx, 0, len(tmpTxs))
	for _, t := range tmpTxs {
		tx, err := common.ConvertTransactionToUtxorpcV1Alpha(t)
		if err != nil {
			return nil, fmt.Errorf("ShelleyBlock.Utxorpc: transaction: %w", err)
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
func (b *ShelleyBlock) Utxorpc() (*utxorpc.Block, error) {
	return b.UtxorpcV1Alpha()
}

func (b *ShelleyBlock) BlockBodyHash() common.Blake2b256 {
	return b.Header().BlockBodyHash()
}

type ShelleyBlockHeader struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	hash      common.Blake2b256Cache
	Body      ShelleyBlockHeaderBody
	Signature []byte
}

func (h *ShelleyBlockHeader) SetCbor(cborData []byte) {
	// Callers must externally synchronize this with Hash and other mutations.
	h.DecodeStoreCbor.SetCbor(cborData)
	h.hash.Reset()
}

func (h *ShelleyBlockHeader) SetCborReference(cborData []byte) {
	// Callers must externally synchronize this with Hash and other mutations.
	h.DecodeStoreCbor.SetCborReference(cborData)
	h.hash.Reset()
}

type ShelleyBlockHeaderBody struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockNumber          uint64
	Slot                 uint64
	PrevHash             common.Blake2b256
	IssuerVkey           common.IssuerVkey
	VrfKey               []byte
	NonceVrf             common.VrfResult
	LeaderVrf            common.VrfResult
	BlockBodySize        uint64
	BlockBodyHash        common.Blake2b256
	OpCertHotVkey        []byte
	OpCertSequenceNumber uint64
	OpCertKesPeriod      uint64
	OpCertSignature      []byte
	ProtoMajorVersion    uint64
	ProtoMinorVersion    uint64
}

type shelleyBlockHeaderBodyWire struct {
	cbor.StructAsArray
	BlockNumber          uint64
	Slot                 uint64
	PrevHash             cbor.RawMessage
	IssuerVkey           common.IssuerVkey
	VrfKey               []byte
	NonceVrf             common.VrfResult
	LeaderVrf            common.VrfResult
	BlockBodySize        uint64
	BlockBodyHash        common.Blake2b256
	OpCertHotVkey        []byte
	OpCertSequenceNumber uint64
	OpCertKesPeriod      uint64
	OpCertSignature      []byte
	ProtoMajorVersion    uint64
	ProtoMinorVersion    uint64
}

func (b *ShelleyBlockHeaderBody) UnmarshalCBOR(cborData []byte) error {
	var tmp shelleyBlockHeaderBodyWire
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ShelleyBlockHeaderBody.UnmarshalCBOR: decode shelleyBlockHeaderBodyWire: %w",
			err,
		)
	}
	var prevHash common.Blake2b256
	// Origin headers encode prev_hash as null. Keep that compatibility scoped
	// to this field while non-null hashes use the globally strict decoder.
	// Mirrors BabbageBlockHeaderBody; this body serves Shelley through Alonzo.
	if len(tmp.PrevHash) != 1 || tmp.PrevHash[0] != 0xf6 {
		if _, err := cbor.Decode(tmp.PrevHash, &prevHash); err != nil {
			return fmt.Errorf("decode previous hash: %w", err)
		}
	}
	*b = ShelleyBlockHeaderBody{
		BlockNumber:          tmp.BlockNumber,
		Slot:                 tmp.Slot,
		PrevHash:             prevHash,
		IssuerVkey:           tmp.IssuerVkey,
		VrfKey:               tmp.VrfKey,
		NonceVrf:             tmp.NonceVrf,
		LeaderVrf:            tmp.LeaderVrf,
		BlockBodySize:        tmp.BlockBodySize,
		BlockBodyHash:        tmp.BlockBodyHash,
		OpCertHotVkey:        tmp.OpCertHotVkey,
		OpCertSequenceNumber: tmp.OpCertSequenceNumber,
		OpCertKesPeriod:      tmp.OpCertKesPeriod,
		OpCertSignature:      tmp.OpCertSignature,
		ProtoMajorVersion:    tmp.ProtoMajorVersion,
		ProtoMinorVersion:    tmp.ProtoMinorVersion,
	}
	b.SetCbor(cborData)
	return nil
}

func (h *ShelleyBlockHeader) UnmarshalCBOR(cborData []byte) error {
	type tShelleyBlockHeader ShelleyBlockHeader
	var tmp tShelleyBlockHeader
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ShelleyBlockHeader.UnmarshalCBOR: decode tShelleyBlockHeader: %w",
			err,
		)
	}
	*h = ShelleyBlockHeader(tmp)
	h.SetCbor(cborData)
	h.shareWithinCbor()
	return nil
}

// shareWithinCbor makes the body's stored CBOR and the decoded byte-string
// fields views into the header's stored CBOR, so a decoded header retains its
// bytes once. The fields must not be modified in place.
func (h *ShelleyBlockHeader) shareWithinCbor() {
	parent := h.Cbor()
	h.Body.ShareWithinParent(parent)
	b := &h.Body
	b.VrfKey = cbor.ViewWithin(parent, b.VrfKey)
	b.NonceVrf.Output = cbor.ViewWithin(parent, b.NonceVrf.Output)
	b.NonceVrf.Proof = cbor.ViewWithin(parent, b.NonceVrf.Proof)
	b.LeaderVrf.Output = cbor.ViewWithin(parent, b.LeaderVrf.Output)
	b.LeaderVrf.Proof = cbor.ViewWithin(parent, b.LeaderVrf.Proof)
	b.OpCertHotVkey = cbor.ViewWithin(parent, b.OpCertHotVkey)
	b.OpCertSignature = cbor.ViewWithin(parent, b.OpCertSignature)
	h.Signature = cbor.ViewWithin(parent, h.Signature)
}

func (h *ShelleyBlockHeader) Hash() common.Blake2b256 {
	return h.hash.Get(func() common.Blake2b256 {
		return common.Blake2b256Hash(h.Cbor())
	})
}

func (h *ShelleyBlockHeader) PrevHash() common.Blake2b256 {
	return h.Body.PrevHash
}

func (h *ShelleyBlockHeader) BlockNumber() uint64 {
	return h.Body.BlockNumber
}

func (h *ShelleyBlockHeader) SlotNumber() uint64 {
	return h.Body.Slot
}

func (h *ShelleyBlockHeader) IssuerVkey() common.IssuerVkey {
	return h.Body.IssuerVkey
}

func (h *ShelleyBlockHeader) BlockBodySize() uint64 {
	return h.Body.BlockBodySize
}

func (h *ShelleyBlockHeader) Era() common.Era {
	return EraShelley
}

func (h *ShelleyBlockHeader) BlockBodyHash() common.Blake2b256 {
	return h.Body.BlockBodyHash
}

type ShelleyTransactionPparamUpdate struct {
	cbor.StructAsArray
	ProtocolParamUpdates map[common.Blake2b224]ShelleyProtocolParameterUpdate
	Epoch                uint64
}

// UnmarshalCBOR decodes the update proposals pair by pair so an oversized or
// invalid map is refused before memory is committed for every declared pair.
func (u *ShelleyTransactionPparamUpdate) UnmarshalCBOR(data []byte) error {
	updates, epoch, err := common.DecodeProtocolParameterUpdateProposals[ShelleyProtocolParameterUpdate](
		data,
	)
	if err != nil {
		return fmt.Errorf(
			"ShelleyTransactionPparamUpdate.UnmarshalCBOR: common decode protocol parameter update proposals: %w",
			err,
		)
	}
	u.ProtocolParamUpdates = updates
	u.Epoch = epoch
	return nil
}

type ShelleyTransactionBody struct {
	common.TransactionBodyBase
	TxInputs  ShelleyTransactionInputSet `cbor:"0,keyasint,omitempty"`
	TxOutputs []ShelleyTransactionOutput `cbor:"1,keyasint,omitempty"`
	TxFee     uint64                     `cbor:"2,keyasint,omitempty"`
	// Key 3 is mandatory in the Shelley CDDL, so it carries no omitempty:
	// cardano-ledger's txSparse emits Key 3 (To ttl) unconditionally, and a
	// dropped zero would be a body the reference cannot decode.
	Ttl            uint64                          `cbor:"3,keyasint"`
	TxCertificates []common.CertificateWrapper     `cbor:"4,keyasint,omitempty"`
	TxWithdrawals  map[*common.Address]uint64      `cbor:"5,keyasint,omitempty"`
	Update         *ShelleyTransactionPparamUpdate `cbor:"6,keyasint,omitempty"`
	TxAuxDataHash  *common.Blake2b256              `cbor:"7,keyasint,omitempty"`
}

func (b *ShelleyTransactionBody) UnmarshalCBOR(cborData []byte) error {
	type tShelleyTransactionBody ShelleyTransactionBody
	var tmp struct {
		tShelleyTransactionBody
		Withdrawals common.PreConwayWithdrawals `cbor:"5,keyasint,omitempty"`
	}
	if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionBody.UnmarshalCBOR: cbor decode ledger map: %w",
			err,
		)
	}
	tmp.TxWithdrawals = tmp.Withdrawals
	if err := common.ValidateWithdrawalAddresses(tmp.TxWithdrawals); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionBody.UnmarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := common.ValidatePreConwayCertificateTypes(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionBody.UnmarshalCBOR: common validate pre conway certificate types: %w",
			err,
		)
	}
	*b = ShelleyTransactionBody(tmp.tShelleyTransactionBody)
	// cardano-ledger decodes the Shelley body with
	// SparseKeyed "TxBody" basicShelleyTxBodyRaw boxBody
	// [(0,"inputs"),(1,"outputs"),(2,"fee"),(3,"ttl")]; that final list is
	// the required fields, so a body without key 3 is not decodable there.
	// Recording presence separately is what keeps an explicit zero TTL
	// distinguishable from the absent field a zero value would otherwise
	// look like.
	if err := b.DecodeValidityIntervalUpperBoundPresence(cborData, b.Ttl); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionBody.UnmarshalCBOR: decode ShelleyTransactionBody: %w",
			err,
		)
	}
	if !b.ValidityIntervalUpperBoundPresent() {
		return errors.New(
			"shelley transaction body is missing mandatory ttl (key 3)",
		)
	}
	b.SetCbor(cborData)
	return nil
}

// ValidityIntervalUpperBound returns the TTL and whether it is present. Key 3
// is mandatory in Shelley, so every body reports it as present, including a
// Go-constructed zero value that encodes key 3 with value zero.
func (b *ShelleyTransactionBody) ValidityIntervalUpperBound() (uint64, bool) {
	return b.Ttl, true
}

func (b *ShelleyTransactionBody) MarshalCBOR() ([]byte, error) {
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	body := *b
	body.TxCertificates = common.PreConwayCertificates(b.TxCertificates)
	type tShelleyTransactionBody ShelleyTransactionBody
	encoded, err := cbor.Encode((*tShelleyTransactionBody)(&body))
	if err != nil {
		return nil, fmt.Errorf(
			"ShelleyTransactionBody.MarshalCBOR: cbor encode: %w",
			err,
		)
	}
	return common.EncodeTransactionBodyFromFieldMap(
		&body,
		encoded,
		0,
		1,
		2,
	)
}

// Id returns the transaction id, the hash of the body's CBOR. A body without
// stored CBOR is hashed from its current encoding.
func (b *ShelleyTransactionBody) Id() common.Blake2b256 {
	if b.Cbor() != nil {
		// Decoded bodies take this path; it builds no MarshalCBOR method
		// value, which would copy the whole body.
		return b.TransactionBodyBase.Id()
	}
	return common.TransactionBodyId(&b.TransactionBodyBase, b.MarshalCBOR)
}

func (b *ShelleyTransactionBody) Inputs() []common.TransactionInput {
	items := b.TxInputs.Items()
	ret := make([]common.TransactionInput, len(items))
	for i, input := range items {
		ret[i] = input
	}
	return ret
}

func (b *ShelleyTransactionBody) Outputs() []common.TransactionOutput {
	ret := make([]common.TransactionOutput, len(b.TxOutputs))
	for i := range b.TxOutputs {
		ret[i] = &b.TxOutputs[i]
	}
	return ret
}

func (b *ShelleyTransactionBody) Fee() *big.Int {
	return new(big.Int).SetUint64(b.TxFee)
}

func (b *ShelleyTransactionBody) TTL() uint64 {
	return b.Ttl
}

func (b *ShelleyTransactionBody) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	if b.Update == nil {
		return 0, nil
	}
	updateMap := make(map[common.Blake2b224]common.ProtocolParameterUpdate)
	for k, v := range b.Update.ProtocolParamUpdates {
		updateMap[k] = v
	}
	return b.Update.Epoch, updateMap
}

func (b *ShelleyTransactionBody) Certificates() []common.Certificate {
	ret := make([]common.Certificate, len(b.TxCertificates))
	for i, cert := range b.TxCertificates {
		ret[i] = cert.Certificate
	}
	return ret
}

func (b *ShelleyTransactionBody) Withdrawals() map[*common.Address]*big.Int {
	if b.TxWithdrawals == nil {
		return nil
	}
	ret := make(map[*common.Address]*big.Int)
	for addr, amount := range b.TxWithdrawals {
		ret[addr] = new(big.Int).SetUint64(amount)
	}
	return ret
}

func (b *ShelleyTransactionBody) AuxDataHash() *common.Blake2b256 {
	return b.TxAuxDataHash
}

func (b *ShelleyTransactionBody) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Alpha(b)
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *ShelleyTransactionBody) Utxorpc() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpc(b)
}

type ShelleyTransactionInputSet struct {
	items    []ShelleyTransactionInput
	cborData []byte
}

func NewShelleyTransactionInputSet(
	items []ShelleyTransactionInput,
) ShelleyTransactionInputSet {
	s := ShelleyTransactionInputSet{
		items: items,
	}
	return s
}

func (s *ShelleyTransactionInputSet) UnmarshalCBOR(data []byte) error {
	// Make sure this isn't a tag-wrapped set
	// This is needed to prevent Conway+ TXs from being decoded as an earlier type
	var tmpTag cbor.RawTag
	if len(data) == 0 || data[0]&cbor.CborTypeMask != cbor.CborTypeArray {
		if _, err := cbor.Decode(data, &tmpTag); err == nil {
			return errors.New("did not expect CBOR tag")
		}
	}
	var tmpData []ShelleyTransactionInput
	if _, err := cbor.Decode(data, &tmpData); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionInputSet.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	s.items = uniqueShelleyTransactionInputs(tmpData)
	s.cborData = append(s.cborData[:0], data...)
	return nil
}

func (s *ShelleyTransactionInputSet) MarshalCBOR() ([]byte, error) {
	if s.cborData != nil {
		return s.cborData, nil
	}
	return cbor.Encode(s.items)
}

func (s *ShelleyTransactionInputSet) Items() []ShelleyTransactionInput {
	ret := make([]ShelleyTransactionInput, len(s.items))
	copy(ret, s.items)
	return ret
}

func uniqueShelleyTransactionInputs(
	items []ShelleyTransactionInput,
) []ShelleyTransactionInput {
	ret := make([]ShelleyTransactionInput, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		key := item.String()
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		ret = append(ret, item)
	}
	return ret
}

func (s *ShelleyTransactionInputSet) SetItems(items []ShelleyTransactionInput) {
	s.items = make([]ShelleyTransactionInput, len(items))
	copy(s.items, items)
	s.cborData = nil
}

type ShelleyTransactionInput struct {
	cbor.StructAsArray
	TxId        common.Blake2b256
	OutputIndex uint32
}

func (i *ShelleyTransactionInput) UnmarshalCBOR(data []byte) error {
	arrayLength, arrayHeaderLength, indefinite := cbor.ArrayInfo(data)
	if arrayLength < 0 {
		return errors.New("transaction input must be a CBOR array")
	}
	var hashCBOR, indexCBOR []byte
	if indefinite {
		var items []cbor.RawMessage
		bytesRead, err := cbor.Decode(data, &items)
		if err != nil {
			return fmt.Errorf("decode transaction input array: %w", err)
		}
		if bytesRead != len(data) {
			return fmt.Errorf(
				"%d trailing bytes after transaction input",
				len(data)-bytesRead,
			)
		}
		if len(items) != 2 {
			return fmt.Errorf(
				"transaction input must contain two array elements, got %d",
				len(items),
			)
		}
		hashCBOR, indexCBOR = items[0], items[1]
	} else {
		if arrayLength != 2 {
			return fmt.Errorf("transaction input must contain two array elements, got %d", arrayLength)
		}
		offset := int(arrayHeaderLength)
		hashLength, hashHeaderLength, err := decodeCBORStringLength(
			data[offset:],
			cbor.CborTypeByteString,
		)
		if err != nil {
			return fmt.Errorf("decode transaction input hash: %w", err)
		}
		if hashLength > len(data)-offset-hashHeaderLength {
			return errors.New("transaction input hash exceeds CBOR data")
		}
		hashEnd := offset + hashHeaderLength + hashLength
		hashCBOR, indexCBOR = data[offset:hashEnd], data[hashEnd:]
	}
	return i.unmarshalCBORFields(hashCBOR, indexCBOR)
}

func (i *ShelleyTransactionInput) unmarshalCBORFields(
	hashCBOR []byte,
	indexCBOR []byte,
) error {
	hashLength, hashHeaderLength, err := decodeCBORStringLength(
		hashCBOR,
		cbor.CborTypeByteString,
	)
	if err != nil {
		return fmt.Errorf("decode transaction input hash: %w", err)
	}
	if hashLength != common.Blake2b256Size {
		return fmt.Errorf(
			"transaction input hash must be %d bytes, got %d",
			common.Blake2b256Size,
			hashLength,
		)
	}
	if hashHeaderLength > len(hashCBOR) ||
		hashLength > len(hashCBOR)-hashHeaderLength {
		return errors.New("transaction input hash exceeds CBOR data")
	}
	if hashHeaderLength+hashLength != len(hashCBOR) {
		return errors.New("trailing CBOR data after transaction input hash")
	}
	var txId common.Blake2b256
	copy(txId[:], hashCBOR[hashHeaderLength:])
	outputIndex, indexLength, err := decodeCBORUnsigned(indexCBOR)
	if err != nil {
		return fmt.Errorf("decode transaction input index: %w", err)
	}
	if indexLength != len(indexCBOR) {
		return errors.New("trailing CBOR data after transaction input index")
	}
	if outputIndex > math.MaxUint16 {
		return fmt.Errorf(
			"transaction input index %d exceeds the maximum of %d",
			outputIndex,
			math.MaxUint16,
		)
	}
	*i = ShelleyTransactionInput{
		TxId:        txId,
		OutputIndex: uint32(outputIndex),
	}
	return nil
}

func decodeCBORStringLength(data []byte, majorType uint8) (int, int, error) {
	if len(data) == 0 || data[0]&cbor.CborTypeMask != majorType {
		return 0, 0, errors.New("unexpected CBOR type")
	}
	value, headerLength, err := decodeCBORArgument(data)
	if err != nil {
		return 0, 0, fmt.Errorf(
			"decodeCBORStringLength: decode cbor argument: %w",
			err,
		)
	}
	if headerLength == 0 {
		return 0, 0, errors.New("indefinite-length CBOR string")
	}
	if value > uint64(math.MaxInt) {
		return 0, 0, errors.New("CBOR string length exceeds int range")
	}
	return int(value), headerLength, nil
}

func decodeCBORUnsigned(data []byte) (uint64, int, error) {
	if len(data) == 0 || data[0]&cbor.CborTypeMask != 0 {
		return 0, 0, errors.New("expected CBOR unsigned integer")
	}
	return decodeCBORArgument(data)
}

func decodeCBORArgument(data []byte) (uint64, int, error) {
	if len(data) == 0 {
		return 0, 0, errors.New("empty CBOR data")
	}
	switch additional := data[0] & 0x1f; {
	case additional < 24:
		return uint64(additional), 1, nil
	case additional == 24 && len(data) >= 2:
		return uint64(data[1]), 2, nil
	case additional == 25 && len(data) >= 3:
		return uint64(binary.BigEndian.Uint16(data[1:3])), 3, nil
	case additional == 26 && len(data) >= 5:
		return uint64(binary.BigEndian.Uint32(data[1:5])), 5, nil
	case additional == 27 && len(data) >= 9:
		return binary.BigEndian.Uint64(data[1:9]), 9, nil
	case additional == 31:
		return 0, 0, errors.New("indefinite-length CBOR value")
	default:
		return 0, 0, errors.New("invalid CBOR argument")
	}
}

// NewShelleyTransactionInput builds a transaction input from a hex-encoded
// 32-byte transaction hash and an output index.
//
// It returns an error rather than panicking, so a caller passing a value it
// did not produce itself -- a hash off the wire, out of an API request, or
// out of a config file -- can reject it. A hash shorter than 32 bytes would
// otherwise panic in the slice-to-array conversion below, before any check
// on it ran, and a longer one would be silently truncated to 32 bytes.
func NewShelleyTransactionInput(
	hash string,
	idx int,
) (ShelleyTransactionInput, error) {
	tmpHash, err := hex.DecodeString(hash)
	if err != nil {
		return ShelleyTransactionInput{}, fmt.Errorf(
			"decode transaction hash: %w", err,
		)
	}
	if len(tmpHash) != common.Blake2b256Size {
		return ShelleyTransactionInput{}, fmt.Errorf(
			"transaction hash is %d bytes, expected %d",
			len(tmpHash), common.Blake2b256Size,
		)
	}
	// Compare the upper bound via int64 so this builds on 32-bit GOARCHs, where
	// int is 32-bit and the untyped math.MaxUint32 constant would overflow the
	// int comparison type. On 32-bit a positive int can never exceed MaxUint32.
	if idx < 0 || int64(idx) > math.MaxUint32 {
		return ShelleyTransactionInput{}, fmt.Errorf(
			"output index %d out of range", idx,
		)
	}
	return ShelleyTransactionInput{
		TxId:        common.Blake2b256(tmpHash),
		OutputIndex: uint32(idx),
	}, nil
}

// MustNewShelleyTransactionInput is NewShelleyTransactionInput for values the
// caller controls, such as hard-coded hashes and test fixtures. It panics if
// the hash or index is invalid. Use NewShelleyTransactionInput for anything
// that came from a peer, an API request, or a configuration file.
func MustNewShelleyTransactionInput(
	hash string,
	idx int,
) ShelleyTransactionInput {
	input, err := NewShelleyTransactionInput(hash, idx)
	if err != nil {
		panic(fmt.Sprintf("invalid shelley transaction input: %s", err))
	}
	return input
}

func (i ShelleyTransactionInput) Id() common.Blake2b256 {
	return i.TxId
}

func (i ShelleyTransactionInput) Index() uint32 {
	return i.OutputIndex
}

func (i ShelleyTransactionInput) UtxorpcV1Alpha() (*utxorpc.TxInput, error) {
	return &utxorpc.TxInput{
		TxHash:      i.TxId.Bytes(),
		OutputIndex: i.OutputIndex,
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (i ShelleyTransactionInput) Utxorpc() (*utxorpc.TxInput, error) {
	return i.UtxorpcV1Alpha()
}

func (i ShelleyTransactionInput) ToPlutusData() data.PlutusData {
	return data.NewConstr(
		0,
		data.NewByteString(i.TxId.Bytes()),
		data.NewInteger(big.NewInt(int64(i.OutputIndex))),
	)
}

func (i ShelleyTransactionInput) String() string {
	return fmt.Sprintf("%s#%d", i.TxId, i.OutputIndex)
}

func (i ShelleyTransactionInput) MarshalJSON() ([]byte, error) {
	return []byte("\"" + i.String() + "\""), nil
}

type ShelleyTransactionOutput struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	OutputAddress common.Address `json:"address"`
	OutputAmount  uint64         `json:"amount"`
}

func (o *ShelleyTransactionOutput) UnmarshalCBOR(cborData []byte) error {
	var tmp struct {
		cbor.StructAsArray
		OutputAddress []byte
		OutputAmount  uint64
	}
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionOutput.UnmarshalCBOR: cbor decode: %w",
			err,
		)
	}
	address, err := common.NewAddressFromBytesLenient(tmp.OutputAddress)
	if err != nil {
		return fmt.Errorf(
			"ShelleyTransactionOutput.UnmarshalCBOR: common new address from bytes lenient: %w",
			err,
		)
	}
	if err := common.CheckOutputAddress(address); err != nil {
		return fmt.Errorf("ShelleyTransactionOutput.UnmarshalCBOR: %w", err)
	}
	o.OutputAddress = address
	o.OutputAmount = tmp.OutputAmount
	o.SetCbor(cborData)
	return nil
}

func (o ShelleyTransactionOutput) ToPlutusData() data.PlutusData {
	valueData := make([][2]data.PlutusData, 0, 1)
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
							new(big.Int).SetUint64(o.OutputAmount),
						),
					},
				},
			),
		},
	)
	tmpData := data.NewConstr(
		0,
		o.OutputAddress.ToPlutusData(),
		data.NewMap(valueData),
		// Empty datum option
		data.NewConstr(0),
		// Empty script ref
		data.NewConstr(1),
	)
	return tmpData
}

func (o ShelleyTransactionOutput) Address() common.Address {
	return o.OutputAddress
}

func (o ShelleyTransactionOutput) ScriptRef() common.Script {
	return nil
}

func (o ShelleyTransactionOutput) Amount() *big.Int {
	return new(big.Int).SetUint64(o.OutputAmount)
}

func (o ShelleyTransactionOutput) Assets() *common.MultiAsset[common.MultiAssetTypeOutput] {
	return nil
}

func (o ShelleyTransactionOutput) DatumHash() *common.Blake2b256 {
	return nil
}

func (o ShelleyTransactionOutput) Datum() *common.Datum {
	return nil
}

func (o ShelleyTransactionOutput) UtxorpcV1Alpha() (*utxorpc.TxOutput, error) {
	addressBytes, err := o.OutputAddress.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get address bytes: %w", err)
	}

	return &utxorpc.TxOutput{
		Address: addressBytes,
		Coin:    common.BigIntToUtxorpcBigInt(o.Amount()),
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (o ShelleyTransactionOutput) Utxorpc() (*utxorpc.TxOutput, error) {
	return o.UtxorpcV1Alpha()
}

func (o ShelleyTransactionOutput) String() string {
	return fmt.Sprintf(
		"(ShelleyTransactionOutput address=%s amount=%d)",
		o.OutputAddress.String(),
		o.OutputAmount,
	)
}

type ShelleyTransactionWitnessSet struct {
	cbor.DecodeStoreCbor
	VkeyWitnesses      []common.VkeyWitness      `cbor:"0,keyasint,omitempty"`
	WsNativeScripts    []common.NativeScript     `cbor:"1,keyasint,omitempty"`
	BootstrapWitnesses []common.BootstrapWitness `cbor:"2,keyasint,omitempty"`
}

func (w *ShelleyTransactionWitnessSet) UnmarshalCBOR(cborData []byte) error {
	type tShelleyTransactionWitnessSet ShelleyTransactionWitnessSet
	var tmp tShelleyTransactionWitnessSet
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionWitnessSet.UnmarshalCBOR: decode tShelleyTransactionWitnessSet: %w",
			err,
		)
	}
	if err := common.ValidatePreConwaySetTags(cborData, 0, 1, 2); err != nil {
		return fmt.Errorf(
			"ShelleyTransactionWitnessSet.UnmarshalCBOR: common validate pre conway set tags: %w",
			err,
		)
	}
	*w = ShelleyTransactionWitnessSet(tmp)
	w.SetCbor(cborData)
	return nil
}

func (w *ShelleyTransactionWitnessSet) MarshalCBOR() ([]byte, error) {
	if w.Cbor() != nil {
		return w.Cbor(), nil
	}
	type tShelleyTransactionWitnessSet ShelleyTransactionWitnessSet
	return cbor.Encode((*tShelleyTransactionWitnessSet)(w))
}

func (w ShelleyTransactionWitnessSet) Vkey() []common.VkeyWitness {
	return w.VkeyWitnesses
}

func (w ShelleyTransactionWitnessSet) Bootstrap() []common.BootstrapWitness {
	return w.BootstrapWitnesses
}

func (w ShelleyTransactionWitnessSet) NativeScripts() []common.NativeScript {
	return w.WsNativeScripts
}

func (w ShelleyTransactionWitnessSet) PlutusData() []common.Datum {
	// No plutus data in Shelley
	return nil
}

func (w ShelleyTransactionWitnessSet) PlutusV1Scripts() []common.PlutusV1Script {
	// No plutus v1 scripts in Shelley
	return nil
}

func (w ShelleyTransactionWitnessSet) PlutusV2Scripts() []common.PlutusV2Script {
	// No plutus v2 scripts in Shelley
	return nil
}

func (w ShelleyTransactionWitnessSet) PlutusV3Scripts() []common.PlutusV3Script {
	// No plutus v3 scripts in Shelley
	return nil
}

func (w ShelleyTransactionWitnessSet) Redeemers() common.TransactionWitnessRedeemers {
	// No redeemers in Shelley
	return nil
}

type ShelleyTransaction struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	Body       ShelleyTransactionBody
	WitnessSet ShelleyTransactionWitnessSet
	TxMetadata common.TransactionMetadatum
	auxData    common.AuxiliaryData
}

func (t *ShelleyTransaction) UnmarshalCBOR(cborData []byte) error {
	// Reset cached/derived fields to avoid stale state on receiver reuse
	t.TxMetadata = nil
	t.auxData = nil

	// Check the declared length before decoding into a slice, which
	// allocates in proportion to the declared item count.
	if n, _, indefinite := cbor.ArrayInfo(cborData); !indefinite && n >= 0 &&
		n != 3 {
		return fmt.Errorf(
			"invalid transaction: expected 3 components, got %d",
			n,
		)
	}
	dec, err := cbor.NewStreamDecoder(cborData)
	if err != nil {
		return fmt.Errorf(
			"ShelleyTransaction.UnmarshalCBOR: cbor new stream decoder: %w",
			err,
		)
	}
	var txArray []cbor.RawMessage
	if _, _, err := dec.Decode(&txArray); err != nil {
		return fmt.Errorf(
			"ShelleyTransaction.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}

	// Ensure we have 3 components (body, witness, metadata)
	if len(txArray) != 3 {
		return fmt.Errorf(
			"invalid transaction: expected 3 components, got %d",
			len(txArray),
		)
	}

	// Decode body
	if _, err := cbor.Decode([]byte(txArray[0]), &t.Body); err != nil {
		return fmt.Errorf("failed to decode transaction body: %w", err)
	}

	// Decode witness set
	if _, err := cbor.Decode([]byte(txArray[1]), &t.WitnessSet); err != nil {
		return fmt.Errorf("failed to decode transaction witness set: %w", err)
	}
	if err := common.ValidatePreAllegraNativeScripts(
		t.WitnessSet.WsNativeScripts,
	); err != nil {
		return fmt.Errorf("failed to validate transaction witness set: %w", err)
	}

	// Handle metadata (component 3, index 2) - always present, but may be CBOR nil
	metadataRaw := []byte(txArray[2])
	if len(metadataRaw) > 0 && metadataRaw[0] != 0xF6 &&
		(len(metadataRaw) != 1 ||
			(metadataRaw[0] != 0xF4 && metadataRaw[0] != 0xF5)) {
		// 0xF6 is CBOR null

		// Decode auxiliary data using the transaction era's consensus rules.
		auxData, err := common.DecodeAuxiliaryDataForEra(
			metadataRaw,
			common.AuxiliaryDataEraShelley,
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

func (t ShelleyTransaction) Metadata() common.TransactionMetadatum {
	return t.TxMetadata
}

func (t ShelleyTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (ShelleyTransaction) Type() int {
	return TxTypeShelley
}

func (t ShelleyTransaction) Hash() common.Blake2b256 {
	return t.Id()
}

func (t ShelleyTransaction) Id() common.Blake2b256 {
	return t.Body.Id()
}

// LeiosHash returns the Blake2b-256 hash of the transaction's CBOR. The value
// is recomputed on every call: it is not memoized on the transaction, because
// era transaction types are copied by value and an in-struct cache cannot be
// populated safely from a shared receiver.
func (t ShelleyTransaction) LeiosHash() common.Blake2b256 {
	return common.Blake2b256Hash(t.Cbor())
}

func (t ShelleyTransaction) Inputs() []common.TransactionInput {
	return t.Body.Inputs()
}

func (t ShelleyTransaction) Outputs() []common.TransactionOutput {
	return t.Body.Outputs()
}

func (t ShelleyTransaction) Fee() *big.Int {
	return t.Body.Fee()
}

func (t ShelleyTransaction) ValidityIntervalUpperBound() (uint64, bool) {
	return t.Body.ValidityIntervalUpperBound()
}

func (t ShelleyTransaction) TTL() uint64 {
	return t.Body.TTL()
}

func (t ShelleyTransaction) ValidityIntervalStart() uint64 {
	return t.Body.ValidityIntervalStart()
}

func (t ShelleyTransaction) ReferenceInputs() []common.TransactionInput {
	return t.Body.ReferenceInputs()
}

func (t ShelleyTransaction) Collateral() []common.TransactionInput {
	return t.Body.Collateral()
}

func (t ShelleyTransaction) CollateralReturn() common.TransactionOutput {
	return t.Body.CollateralReturn()
}

func (t ShelleyTransaction) TotalCollateral() *big.Int {
	return t.Body.TotalCollateral()
}

func (t ShelleyTransaction) Certificates() []common.Certificate {
	return t.Body.Certificates()
}

func (t ShelleyTransaction) Withdrawals() map[*common.Address]*big.Int {
	return t.Body.Withdrawals()
}

func (t ShelleyTransaction) AuxDataHash() *common.Blake2b256 {
	return t.Body.AuxDataHash()
}

func (t ShelleyTransaction) RequiredSigners() []common.Blake2b224 {
	return t.Body.RequiredSigners()
}

func (t ShelleyTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return t.Body.AssetMint()
}

func (t ShelleyTransaction) ScriptDataHash() *common.Blake2b256 {
	return t.Body.ScriptDataHash()
}

func (t ShelleyTransaction) VotingProcedures() common.VotingProcedures {
	return t.Body.VotingProcedures()
}

func (t ShelleyTransaction) ProposalProcedures() []common.ProposalProcedure {
	return t.Body.ProposalProcedures()
}

func (t ShelleyTransaction) CurrentTreasuryValue() *big.Int {
	return t.Body.CurrentTreasuryValue()
}

func (t ShelleyTransaction) Donation() *big.Int {
	return t.Body.Donation()
}

func (t ShelleyTransaction) IsValid() bool {
	return true
}

func (t ShelleyTransaction) Consumed() []common.TransactionInput {
	return t.Inputs()
}

func (t ShelleyTransaction) Produced() []common.Utxo {
	outputs := t.Outputs()
	txId := t.Hash()
	ret := make([]common.Utxo, 0, len(outputs))
	for idx, output := range outputs {
		ret = append(
			ret,
			common.Utxo{
				Id: ShelleyTransactionInput{
					TxId:        txId,
					OutputIndex: uint32(idx),
				},
				Output: output,
			},
		)
	}
	return ret
}

func (t ShelleyTransaction) Witnesses() common.TransactionWitnessSet {
	return t.WitnessSet
}

func (t ShelleyTransaction) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpcV1Alpha(&t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Shelley transaction: %w", err)
	}
	return tx, nil
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (t ShelleyTransaction) Utxorpc() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpc(&t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Shelley transaction: %w", err)
	}
	return tx, nil
}

func (t ShelleyTransaction) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return t.Body.ProtocolParameterUpdates()
}

func (t *ShelleyTransaction) MarshalCBOR() ([]byte, error) {
	// If we have stored CBOR (from decode), return it to preserve metadata bytes
	cborData := t.DecodeStoreCbor.Cbor()
	if cborData != nil {
		return cborData, nil
	}
	// Otherwise, construct and encode
	tmpObj := []any{
		t.Body,
		t.WitnessSet,
	}
	if t.TxMetadata != nil {
		tmpObj = append(tmpObj, cbor.RawMessage(t.TxMetadata.Cbor()))
	} else {
		tmpObj = append(tmpObj, nil)
	}
	return cbor.Encode(tmpObj)
}

func (t ShelleyTransaction) Cbor() []byte {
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
	cborData, err := cbor.Encode(t)
	if err != nil {
		panic("CBOR encoding that should never fail has failed: " + err.Error())
	}
	return cborData
}

func NewShelleyBlockFromCbor(
	data []byte,
	config ...common.VerifyConfig,
) (*ShelleyBlock, error) {
	var cfg common.VerifyConfig
	if len(config) > 0 {
		cfg = config[0]
	}
	// Default: validation enabled (SkipBodyHashValidation = false)

	var shelleyBlock ShelleyBlock
	if _, err := cbor.DecodeExact(data, &shelleyBlock); err != nil {
		return nil, fmt.Errorf("decode Shelley block error: %w", err)
	}

	// Validate body hash during parsing if not skipped
	if !cfg.SkipBodyHashValidation {
		if shelleyBlock.BlockHeader == nil {
			return nil, errors.New("shelley block header is nil")
		}
		if err := common.ValidateBlockBodyHash(
			data,
			shelleyBlock.BlockHeader.BlockBodyHash(),
			EraNameShelley,
			4, // Shelley has 4 elements: header, txs, witnesses, aux
		); err != nil {
			return nil, fmt.Errorf(
				"NewShelleyBlockFromCbor: common validate block body hash: %w",
				err,
			)
		}
	}

	return &shelleyBlock, nil
}

func NewShelleyBlockHeaderFromCbor(data []byte) (*ShelleyBlockHeader, error) {
	var shelleyBlockHeader ShelleyBlockHeader
	if _, err := cbor.DecodeExact(data, &shelleyBlockHeader); err != nil {
		return nil, fmt.Errorf("decode Shelley block header error: %w", err)
	}
	return &shelleyBlockHeader, nil
}

func NewShelleyTransactionBodyFromCbor(
	data []byte,
) (*ShelleyTransactionBody, error) {
	var shelleyTx ShelleyTransactionBody
	if _, err := cbor.DecodeExact(data, &shelleyTx); err != nil {
		return nil, fmt.Errorf("decode Shelley transaction body error: %w", err)
	}
	return &shelleyTx, nil
}

func NewShelleyTransactionFromCbor(data []byte) (*ShelleyTransaction, error) {
	var shelleyTx ShelleyTransaction
	if _, err := cbor.DecodeExact(data, &shelleyTx); err != nil {
		return nil, fmt.Errorf("decode Shelley transaction error: %w", err)
	}
	return &shelleyTx, nil
}

func NewShelleyTransactionOutputFromCbor(
	data []byte,
) (*ShelleyTransactionOutput, error) {
	var shelleyTxOutput ShelleyTransactionOutput
	if _, err := cbor.DecodeExact(data, &shelleyTxOutput); err != nil {
		return nil, fmt.Errorf(
			"decode Shelley transaction output error: %w",
			err,
		)
	}
	return &shelleyTxOutput, nil
}
