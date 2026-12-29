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

package mary

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

const (
	EraIdMary   = 3
	EraNameMary = "Mary"

	// MinProtocolVersionMary is the lowest protocol major version
	// that belongs to the Mary era.
	MinProtocolVersionMary = 4
	// MaxProtocolVersionMary is the highest protocol major
	// version that belongs to the Mary era.
	MaxProtocolVersionMary = 4

	BlockTypeMary = 4

	BlockHeaderTypeMary = 3

	TxTypeMary = 3
)

var EraMary = common.Era{
	Id:   EraIdMary,
	Name: EraNameMary,
}

func init() {
	common.RegisterEra(EraMary)
}

type MaryBlock struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockHeader            *MaryBlockHeader
	TransactionBodies      []MaryTransactionBody
	TransactionWitnessSets []shelley.ShelleyTransactionWitnessSet
	TransactionMetadataSet common.TransactionMetadataSet
}

func (b *MaryBlock) UnmarshalCBOR(cborData []byte) error {
	parts, err := common.DecodeBlockTransactionParts[MaryBlockHeader, MaryTransactionBody, shelley.ShelleyTransactionWitnessSet](
		cborData,
		[]uint64{0, 1, 2},
	)
	if err != nil {
		return err
	}
	type tmpMaryBlock struct {
		cbor.StructAsArray
		BlockHeader            cbor.RawMessage
		TransactionBodies      cbor.RawMessage
		TransactionWitnessSets cbor.RawMessage
		TransactionMetadataSet common.TransactionMetadataSet
	}
	var tmp tmpMaryBlock
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf("MaryBlock.UnmarshalCBOR: decode tMaryBlock: %w", err)
	}
	if err := tmp.TransactionMetadataSet.ValidateIndices(
		len(parts.Bodies),
	); err != nil {
		return fmt.Errorf("MaryBlock.UnmarshalCBOR: validate indices: %w", err)
	}
	if err := tmp.TransactionMetadataSet.ValidateAuxiliaryDataForEra(
		common.AuxiliaryDataEraMary,
	); err != nil {
		return fmt.Errorf(
			"MaryBlock.UnmarshalCBOR: validate auxiliary data for era: %w",
			err,
		)
	}
	for _, witnessSet := range parts.Witnesses {
		if err := common.ValidateNativeScriptConstructors(witnessSet.WsNativeScripts, 5); err != nil {
			return fmt.Errorf(
				"MaryBlock.UnmarshalCBOR: common validate native script constructors: %w",
				err,
			)
		}
	}
	b.BlockHeader = parts.Header
	b.TransactionBodies = parts.Bodies
	b.TransactionWitnessSets = parts.Witnesses
	b.TransactionMetadataSet = tmp.TransactionMetadataSet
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
			"MaryBlock.UnmarshalCBOR: common extract and set transaction cbor: %w",
			err,
		)
	}
	return nil
}

func (b *MaryBlock) MarshalCBOR() ([]byte, error) {
	// Return the stored CBOR if available
	// Note: this is a workaround for an issue described here:
	// https://github.com/blinklabs-io/gouroboros/pull/1093#discussion_r2491161964
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	// Ensure nil slices encode as empty arrays, not CBOR null
	txBodies := b.TransactionBodies
	if txBodies == nil {
		txBodies = []MaryTransactionBody{}
	}
	txWitnesses := b.TransactionWitnessSets
	if txWitnesses == nil {
		txWitnesses = []shelley.ShelleyTransactionWitnessSet{}
	}
	return cbor.Encode([]any{
		b.BlockHeader,
		txBodies,
		txWitnesses,
		b.TransactionMetadataSet,
	})
}

func (*MaryBlock) Type() int {
	return BlockTypeMary
}

func (b *MaryBlock) Hash() common.Blake2b256 {
	return b.BlockHeader.Hash()
}

func (b *MaryBlock) Header() common.BlockHeader {
	return b.BlockHeader
}

func (b *MaryBlock) PrevHash() common.Blake2b256 {
	return b.BlockHeader.PrevHash()
}

func (b *MaryBlock) BlockNumber() uint64 {
	return b.BlockHeader.BlockNumber()
}

func (b *MaryBlock) SlotNumber() uint64 {
	return b.BlockHeader.SlotNumber()
}

func (b *MaryBlock) IssuerVkey() common.IssuerVkey {
	return b.BlockHeader.IssuerVkey()
}

func (b *MaryBlock) BlockBodySize() uint64 {
	return b.BlockHeader.BlockBodySize()
}

func (b *MaryBlock) Era() common.Era {
	return EraMary
}

func (b *MaryBlock) Transactions() []common.Transaction {
	if len(b.TransactionBodies) != len(b.TransactionWitnessSets) {
		return []common.Transaction{}
	}
	ret := make([]common.Transaction, len(b.TransactionBodies))
	// #nosec G115
	for idx := range b.TransactionBodies {
		tx := &MaryTransaction{
			Body:       b.TransactionBodies[idx],
			WitnessSet: b.TransactionWitnessSets[idx],
		}
		// Populate metadata and preserve original auxiliary CBOR when present
		if metadata, ok := b.TransactionMetadataSet.GetMetadata(uint(idx)); ok {
			tx.TxMetadata = metadata
		}
		if raw, ok := b.TransactionMetadataSet.GetRawMetadata(uint(idx)); ok &&
			len(raw) > 0 {
			if aux, err := common.DecodeAuxiliaryDataForEra(raw, common.AuxiliaryDataEraMary); err == nil &&
				aux != nil {
				tx.auxData = aux
			}
		}
		ret[idx] = tx
	}
	return ret
}

func (b *MaryBlock) UtxorpcV1Alpha() (*utxorpc.Block, error) {
	tmpTxs := b.Transactions()
	txs := make([]*utxorpc.Tx, 0, len(tmpTxs))
	for _, t := range tmpTxs {
		tx, err := common.ConvertTransactionToUtxorpcV1Alpha(t)
		if err != nil {
			return nil, fmt.Errorf("MaryBlock.Utxorpc: transaction: %w", err)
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
func (b *MaryBlock) Utxorpc() (*utxorpc.Block, error) {
	return b.UtxorpcV1Alpha()
}

func (b *MaryBlock) BlockBodyHash() common.Blake2b256 {
	return b.Header().BlockBodyHash()
}

type MaryBlockHeader struct {
	shelley.ShelleyBlockHeader
}

func (h *MaryBlockHeader) Era() common.Era {
	return EraMary
}

type MaryTransactionPparamUpdate struct {
	cbor.StructAsArray
	ProtocolParamUpdates map[common.Blake2b224]MaryProtocolParameterUpdate
	Epoch                uint64
}

// UnmarshalCBOR decodes the update proposals pair by pair so an oversized or
// invalid map is refused before memory is committed for every declared pair.
func (u *MaryTransactionPparamUpdate) UnmarshalCBOR(data []byte) error {
	updates, epoch, err := common.DecodeProtocolParameterUpdateProposals[MaryProtocolParameterUpdate](
		data,
	)
	if err != nil {
		return fmt.Errorf(
			"MaryTransactionPparamUpdate.UnmarshalCBOR: common decode protocol parameter update proposals: %w",
			err,
		)
	}
	u.ProtocolParamUpdates = updates
	u.Epoch = epoch
	return nil
}

type MaryTransactionBody struct {
	common.TransactionBodyBase
	TxInputs                shelley.ShelleyTransactionInputSet            `cbor:"0,keyasint,omitempty"`
	TxOutputs               []MaryTransactionOutput                       `cbor:"1,keyasint,omitempty"`
	TxFee                   uint64                                        `cbor:"2,keyasint,omitempty"`
	Ttl                     uint64                                        `cbor:"3,keyasint,omitempty"`
	TxCertificates          []common.CertificateWrapper                   `cbor:"4,keyasint,omitempty"`
	TxWithdrawals           map[*common.Address]uint64                    `cbor:"5,keyasint,omitempty"`
	Update                  *MaryTransactionPparamUpdate                  `cbor:"6,keyasint,omitempty"`
	TxAuxDataHash           *common.Blake2b256                            `cbor:"7,keyasint,omitempty"`
	TxValidityIntervalStart *uint64                                       `cbor:"8,keyasint,omitempty"`
	TxMint                  *common.MultiAsset[common.MultiAssetTypeMint] `cbor:"9,keyasint,omitempty"`
}

func (b *MaryTransactionBody) UnmarshalCBOR(cborData []byte) error {
	type tMaryTransactionBody MaryTransactionBody
	var tmp struct {
		tMaryTransactionBody
		Withdrawals common.PreConwayWithdrawals `cbor:"5,keyasint,omitempty"`
	}
	if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"MaryTransactionBody.UnmarshalCBOR: cbor decode ledger map: %w",
			err,
		)
	}
	tmp.TxWithdrawals = tmp.Withdrawals
	if err := common.ValidateWithdrawalAddresses(tmp.TxWithdrawals); err != nil {
		return fmt.Errorf(
			"MaryTransactionBody.UnmarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := common.ValidatePreConwayCertificateTypes(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"MaryTransactionBody.UnmarshalCBOR: common validate pre conway certificate types: %w",
			err,
		)
	}
	if err := tmp.TxMint.ValidateMintQuantities(); err != nil {
		return fmt.Errorf("mint: %w", err)
	}
	*b = MaryTransactionBody(tmp.tMaryTransactionBody)
	if err := b.DecodeValidityIntervalUpperBoundPresence(cborData, b.Ttl); err != nil {
		return fmt.Errorf(
			"MaryTransactionBody.UnmarshalCBOR: decode MaryTransactionBody: %w",
			err,
		)
	}
	b.SetCborReference(cborData)
	return nil
}

func (b MaryTransactionBody) MarshalCBOR() ([]byte, error) {
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	b.TxCertificates = common.PreConwayCertificates(b.TxCertificates)
	type tMaryTransactionBody MaryTransactionBody
	encoded, err := cbor.Encode((*tMaryTransactionBody)(&b))
	if err != nil {
		return nil, fmt.Errorf(
			"MaryTransactionBody.MarshalCBOR: cbor encode: %w",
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

// Id returns the transaction id, the hash of the body's CBOR. A body without
// stored CBOR is hashed from its current encoding.
func (b *MaryTransactionBody) Id() common.Blake2b256 {
	if b.Cbor() != nil {
		// Decoded bodies take this path; it builds no MarshalCBOR method
		// value, which would copy the whole body.
		return b.TransactionBodyBase.Id()
	}
	return common.TransactionBodyId(&b.TransactionBodyBase, b.MarshalCBOR)
}

func (b *MaryTransactionBody) Inputs() []common.TransactionInput {
	ret := make([]common.TransactionInput, 0, len(b.TxInputs.Items()))
	for _, input := range b.TxInputs.Items() {
		ret = append(ret, input)
	}
	return ret
}

func (b *MaryTransactionBody) Outputs() []common.TransactionOutput {
	ret := make([]common.TransactionOutput, len(b.TxOutputs))
	for i := range b.TxOutputs {
		ret[i] = &b.TxOutputs[i]
	}
	return ret
}

func (b *MaryTransactionBody) Fee() *big.Int {
	return new(big.Int).SetUint64(b.TxFee)
}

func (b *MaryTransactionBody) TTL() uint64 {
	return b.Ttl
}

func (b *MaryTransactionBody) ValidityIntervalUpperBound() (uint64, bool) {
	return b.Ttl, b.Ttl != 0 || b.ValidityIntervalUpperBoundPresent()
}

func (b *MaryTransactionBody) ValidityIntervalLowerBound() (uint64, bool) {
	if b.TxValidityIntervalStart == nil {
		return 0, b.ValidityIntervalLowerBoundPresent()
	}
	return *b.TxValidityIntervalStart, true
}

func (b *MaryTransactionBody) SetValidityIntervalUpperBound(
	upperBound uint64,
) {
	b.Ttl = upperBound
	b.SetValidityIntervalUpperBoundPresence(true)
}

func (b *MaryTransactionBody) ClearValidityIntervalUpperBound() {
	b.Ttl = 0
	b.SetValidityIntervalUpperBoundPresence(false)
}

func (b *MaryTransactionBody) ValidityIntervalStart() uint64 {
	if b.TxValidityIntervalStart == nil {
		return 0
	}
	return *b.TxValidityIntervalStart
}

func (b *MaryTransactionBody) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	if b.Update == nil {
		return 0, nil
	}
	updateMap := make(map[common.Blake2b224]common.ProtocolParameterUpdate)
	for k, v := range b.Update.ProtocolParamUpdates {
		updateMap[k] = v
	}
	return b.Update.Epoch, updateMap
}

func (b *MaryTransactionBody) Certificates() []common.Certificate {
	ret := make([]common.Certificate, len(b.TxCertificates))
	for i, cert := range b.TxCertificates {
		ret[i] = cert.Certificate
	}
	return ret
}

func (b *MaryTransactionBody) Withdrawals() map[*common.Address]*big.Int {
	if b.TxWithdrawals == nil {
		return nil
	}
	ret := make(map[*common.Address]*big.Int)
	for k, v := range b.TxWithdrawals {
		ret[k] = new(big.Int).SetUint64(v)
	}
	return ret
}

func (b *MaryTransactionBody) AuxDataHash() *common.Blake2b256 {
	return b.TxAuxDataHash
}

func (b *MaryTransactionBody) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return b.TxMint
}

func (b *MaryTransactionBody) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Alpha(b)
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *MaryTransactionBody) Utxorpc() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpc(b)
}

type MaryTransaction struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	Body       MaryTransactionBody
	WitnessSet shelley.ShelleyTransactionWitnessSet
	TxMetadata common.TransactionMetadatum
	auxData    common.AuxiliaryData
}

func (t *MaryTransaction) UnmarshalCBOR(cborData []byte) error {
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
			"MaryTransaction.UnmarshalCBOR: cbor new stream decoder: %w",
			err,
		)
	}
	var txArray []cbor.RawMessage
	if _, _, err := dec.Decode(&txArray); err != nil {
		return fmt.Errorf(
			"MaryTransaction.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}

	// Ensure we have 3 components (body, witness_set, metadata)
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
	if err := common.ValidateNativeScriptConstructors(t.WitnessSet.WsNativeScripts, 5); err != nil {
		return fmt.Errorf(
			"MaryTransaction.UnmarshalCBOR: common validate native script constructors: %w",
			err,
		)
	}

	// Handle metadata (component 3, index 2) - always present, but may be CBOR nil
	// Handle metadata (component 3, index 2) - always present, but may be CBOR nil
	metadataRaw := []byte(txArray[2])
	if len(metadataRaw) > 0 && metadataRaw[0] != 0xF6 &&
		(len(metadataRaw) != 1 ||
			(metadataRaw[0] != 0xF4 && metadataRaw[0] != 0xF5)) {
		// 0xF6 is CBOR null

		// Decode auxiliary data using the transaction era's consensus rules.
		auxData, err := common.DecodeAuxiliaryDataForEra(
			metadataRaw,
			common.AuxiliaryDataEraMary,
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

func (t MaryTransaction) Metadata() common.TransactionMetadatum {
	return t.TxMetadata
}

func (t MaryTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (MaryTransaction) Type() int {
	return TxTypeMary
}

func (t MaryTransaction) Hash() common.Blake2b256 {
	return t.Id()
}

func (t MaryTransaction) Id() common.Blake2b256 {
	return t.Body.Id()
}

// LeiosHash returns the Blake2b-256 hash of the transaction's CBOR. The value
// is recomputed on every call: it is not memoized on the transaction, because
// era transaction types are copied by value and an in-struct cache cannot be
// populated safely from a shared receiver.
func (t MaryTransaction) LeiosHash() common.Blake2b256 {
	return common.Blake2b256Hash(t.Cbor())
}

func (t MaryTransaction) Inputs() []common.TransactionInput {
	return t.Body.Inputs()
}

func (t MaryTransaction) Outputs() []common.TransactionOutput {
	return t.Body.Outputs()
}

func (t MaryTransaction) Fee() *big.Int {
	return t.Body.Fee()
}

func (t MaryTransaction) TTL() uint64 {
	return t.Body.TTL()
}

func (t MaryTransaction) ValidityIntervalUpperBound() (uint64, bool) {
	return t.Body.ValidityIntervalUpperBound()
}

func (t MaryTransaction) ValidityIntervalLowerBound() (uint64, bool) {
	return t.Body.ValidityIntervalLowerBound()
}

func (t MaryTransaction) ValidityIntervalStart() uint64 {
	return t.Body.ValidityIntervalStart()
}

func (t MaryTransaction) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return t.Body.ProtocolParameterUpdates()
}

func (t MaryTransaction) ReferenceInputs() []common.TransactionInput {
	return t.Body.ReferenceInputs()
}

func (t MaryTransaction) Collateral() []common.TransactionInput {
	return t.Body.Collateral()
}

func (t MaryTransaction) CollateralReturn() common.TransactionOutput {
	return t.Body.CollateralReturn()
}

func (t MaryTransaction) TotalCollateral() *big.Int {
	return t.Body.TotalCollateral()
}

func (t MaryTransaction) Certificates() []common.Certificate {
	return t.Body.Certificates()
}

func (t MaryTransaction) Withdrawals() map[*common.Address]*big.Int {
	return t.Body.Withdrawals()
}

func (t MaryTransaction) AuxDataHash() *common.Blake2b256 {
	return t.Body.AuxDataHash()
}

func (t MaryTransaction) RequiredSigners() []common.Blake2b224 {
	return t.Body.RequiredSigners()
}

func (t MaryTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return t.Body.AssetMint()
}

func (t MaryTransaction) ScriptDataHash() *common.Blake2b256 {
	return t.Body.ScriptDataHash()
}

func (t MaryTransaction) VotingProcedures() common.VotingProcedures {
	return t.Body.VotingProcedures()
}

func (t MaryTransaction) ProposalProcedures() []common.ProposalProcedure {
	return t.Body.ProposalProcedures()
}

func (t MaryTransaction) CurrentTreasuryValue() *big.Int {
	return t.Body.CurrentTreasuryValue()
}

func (t MaryTransaction) Donation() *big.Int {
	return t.Body.Donation()
}

func (t MaryTransaction) IsValid() bool {
	return true
}

func (t MaryTransaction) Consumed() []common.TransactionInput {
	return t.Inputs()
}

func (t MaryTransaction) Produced() []common.Utxo {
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
}

func (t MaryTransaction) Witnesses() common.TransactionWitnessSet {
	return t.WitnessSet
}

func (t *MaryTransaction) MarshalCBOR() ([]byte, error) {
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
	if t.auxData != nil && len(t.auxData.Cbor()) > 0 {
		tmpObj = append(tmpObj, cbor.RawMessage(t.auxData.Cbor()))
	} else if t.TxMetadata != nil {
		tmpObj = append(tmpObj, cbor.RawMessage(t.TxMetadata.Cbor()))
	} else {
		tmpObj = append(tmpObj, nil)
	}
	return cbor.Encode(tmpObj)
}

func (t MaryTransaction) Cbor() []byte {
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

func (t MaryTransaction) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpcV1Alpha(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Mary transaction: %w", err)
	}
	return tx, nil
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (t MaryTransaction) Utxorpc() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpc(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Mary transaction: %w", err)
	}
	return tx, nil
}

type MaryTransactionOutput struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	OutputAddress common.Address
	OutputAmount  MaryTransactionOutputValue
}

func (o *MaryTransactionOutput) UnmarshalCBOR(cborData []byte) error {
	var tmp struct {
		cbor.StructAsArray
		OutputAddress []byte
		OutputAmount  MaryTransactionOutputValue
	}
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"MaryTransactionOutput.UnmarshalCBOR: cbor decode: %w",
			err,
		)
	}
	address, err := common.NewAddressFromBytesLenient(tmp.OutputAddress)
	if err != nil {
		return fmt.Errorf(
			"MaryTransactionOutput.UnmarshalCBOR: common new address from bytes lenient: %w",
			err,
		)
	}
	if err := common.CheckOutputAddress(address); err != nil {
		return fmt.Errorf("MaryTransactionOutput.UnmarshalCBOR: %w", err)
	}
	o.OutputAddress = address
	o.OutputAmount = tmp.OutputAmount
	o.SetCborReference(cborData)
	return nil
}

func (o MaryTransactionOutput) MarshalJSON() ([]byte, error) {
	tmpObj := struct {
		Address common.Address                                  `json:"address"`
		Amount  uint64                                          `json:"amount"`
		Assets  *common.MultiAsset[common.MultiAssetTypeOutput] `json:"assets,omitempty"`
	}{
		Address: o.OutputAddress,
		Amount:  o.OutputAmount.Amount,
		Assets:  o.OutputAmount.Assets,
	}
	return json.Marshal(&tmpObj)
}

func (o MaryTransactionOutput) ToPlutusData() data.PlutusData {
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

func (o MaryTransactionOutput) Address() common.Address {
	return o.OutputAddress
}

func (txo MaryTransactionOutput) ScriptRef() common.Script {
	return nil
}

func (o MaryTransactionOutput) Amount() *big.Int {
	return new(big.Int).SetUint64(o.OutputAmount.Amount)
}

func (o MaryTransactionOutput) Assets() *common.MultiAsset[common.MultiAssetTypeOutput] {
	return o.OutputAmount.Assets
}

func (o MaryTransactionOutput) DatumHash() *common.Blake2b256 {
	return nil
}

func (o MaryTransactionOutput) Datum() *common.Datum {
	return nil
}

func (o MaryTransactionOutput) UtxorpcV1Alpha() (*utxorpc.TxOutput, error) {
	addressBytes, err := o.OutputAddress.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get address bytes: %w", err)
	}
	var assets []*utxorpc.Multiasset
	if tmpAssets := o.Assets(); tmpAssets != nil {
		for _, policyId := range tmpAssets.Policies() {
			ma := &utxorpc.Multiasset{
				PolicyId: policyId.Bytes(),
			}
			for _, assetName := range tmpAssets.Assets(policyId) {
				ma.Assets = append(ma.Assets, &utxorpc.Asset{
					Name: assetName,
					Quantity: &utxorpc.Asset_OutputCoin{
						OutputCoin: common.BigIntToUtxorpcBigInt(
							tmpAssets.Asset(policyId, assetName),
						),
					},
				})
			}
			assets = append(assets, ma)
		}
	}
	return &utxorpc.TxOutput{
		Address: addressBytes,
		Coin:    common.BigIntToUtxorpcBigInt(o.Amount()),
		Assets:  assets,
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (o MaryTransactionOutput) Utxorpc() (*utxorpc.TxOutput, error) {
	return o.UtxorpcV1Alpha()
}

func (o MaryTransactionOutput) String() string {
	assets := ""
	if o.OutputAmount.Assets != nil {
		if as := o.OutputAmount.Assets.String(); as != "[]" {
			assets = " assets=" + as
		}
	}
	return fmt.Sprintf(
		"(MaryTransactionOutput address=%s amount=%d%s)",
		o.OutputAddress.String(),
		o.OutputAmount.Amount,
		assets,
	)
}

type MaryTransactionOutputValue struct {
	cbor.StructAsArray
	Amount uint64
	// We use a pointer here to allow it to be nil
	Assets *common.MultiAsset[common.MultiAssetTypeOutput]
}

func (v *MaryTransactionOutputValue) UnmarshalCBOR(data []byte) error {
	if len(data) == 0 {
		return errors.New("empty Mary transaction output value")
	}
	if data[0]&cbor.CborTypeMask != cbor.CborTypeArray {
		if data[0]&cbor.CborTypeMask != 0 {
			return errors.New(
				"mary transaction output coin must be an unsigned integer",
			)
		}
		if _, err := cbor.DecodeExact(data, &v.Amount); err != nil {
			return fmt.Errorf(
				"MaryTransactionOutputValue.UnmarshalCBOR: cbor decode exact: %w",
				err,
			)
		}
		v.Assets = nil
		return nil
	}
	if err := common.ValidateDefiniteCBORArrayLength(
		data,
		2,
		"Mary transaction output value",
	); err != nil {
		return fmt.Errorf(
			"MaryTransactionOutputValue.UnmarshalCBOR: common validate definite cbor array length: %w",
			err,
		)
	}
	// The pair's coin is a plain unsigned integer like a bare coin: the
	// library would read a tag 2 bignum that fits a uint64 into Amount.
	var parts []cbor.RawMessage
	if _, err := cbor.Decode(data, &parts); err != nil {
		return fmt.Errorf(
			"MaryTransactionOutputValue.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(parts) != 2 || len(parts[0]) == 0 ||
		parts[0][0]&cbor.CborTypeMask != 0 {
		return errors.New(
			"mary transaction output coin must be an unsigned integer",
		)
	}
	type tMaryTransactionOutputValue MaryTransactionOutputValue
	var tmp tMaryTransactionOutputValue
	if _, err := cbor.Decode(data, &tmp); err != nil {
		return fmt.Errorf(
			"MaryTransactionOutputValue.UnmarshalCBOR: decode tMaryTransactionOutputValue: %w",
			err,
		)
	}
	if err := tmp.Assets.ValidateOutputQuantities(); err != nil {
		return fmt.Errorf("multiasset value: %w", err)
	}
	*v = MaryTransactionOutputValue(tmp)
	return nil
}

func (v *MaryTransactionOutputValue) MarshalCBOR() ([]byte, error) {
	if v.Assets == nil || v.Assets.PolicyCount() == 0 {
		return cbor.Encode(v.Amount)
	} else {
		type tMaryTransactionOutputValue MaryTransactionOutputValue
		return cbor.Encode((*tMaryTransactionOutputValue)(v))
	}
}

// LedgerSerializedSize returns the byte length cardano-ledger measures for the
// value when enforcing the maximum output value size. It differs from the
// length of MarshalCBOR output where a multi-asset map has more than 23
// entries.
func (v *MaryTransactionOutputValue) LedgerSerializedSize() (int, error) {
	amountSize := cborUintSize(v.Amount)
	if v.Assets == nil || v.Assets.PolicyCount() == 0 {
		return amountSize, nil
	}
	assetsSize, err := v.Assets.EncodedSize()
	if err != nil {
		return 0, fmt.Errorf(
			"MaryTransactionOutputValue.LedgerSerializedSize: encoded size: %w",
			err,
		)
	}
	// A two-element array head, the coin, then the multi-asset map.
	return 1 + amountSize + assetsSize +
		v.Assets.LedgerSerializedSizeAdjustment(), nil
}

// cborUintSize is the length of the CBOR encoding of n.
func cborUintSize(n uint64) int {
	switch {
	case n < 24:
		return 1
	case n <= math.MaxUint8:
		return 2
	case n <= math.MaxUint16:
		return 3
	case n <= math.MaxUint32:
		return 5
	default:
		return 9
	}
}

func NewMaryBlockFromCbor(
	data []byte,
	config ...common.VerifyConfig,
) (*MaryBlock, error) {
	var cfg common.VerifyConfig
	if len(config) > 0 {
		cfg = config[0]
	}
	// Default: validation enabled (SkipBodyHashValidation = false)

	var maryBlock MaryBlock
	if _, err := cbor.DecodeExact(data, &maryBlock); err != nil {
		return nil, fmt.Errorf("decode Mary block error: %w", err)
	}

	// Validate body hash during parsing if not skipped
	if !cfg.SkipBodyHashValidation {
		if maryBlock.BlockHeader == nil {
			return nil, errors.New("mary block header is nil")
		}
		if err := common.ValidateBlockBodyHash(
			data,
			maryBlock.BlockHeader.BlockBodyHash(),
			EraNameMary,
			4, // Mary has 4 elements: header, txs, witnesses, aux
		); err != nil {
			return nil, fmt.Errorf(
				"NewMaryBlockFromCbor: common validate block body hash: %w",
				err,
			)
		}
	}

	return &maryBlock, nil
}

func NewMaryBlockHeaderFromCbor(data []byte) (*MaryBlockHeader, error) {
	var maryBlockHeader MaryBlockHeader
	if _, err := cbor.DecodeExact(data, &maryBlockHeader); err != nil {
		return nil, fmt.Errorf("decode Mary block header error: %w", err)
	}
	return &maryBlockHeader, nil
}

func NewMaryTransactionBodyFromCbor(data []byte) (*MaryTransactionBody, error) {
	var maryTx MaryTransactionBody
	if _, err := cbor.DecodeExact(data, &maryTx); err != nil {
		return nil, fmt.Errorf("decode Mary transaction body error: %w", err)
	}
	return &maryTx, nil
}

func NewMaryTransactionFromCbor(data []byte) (*MaryTransaction, error) {
	var maryTx MaryTransaction
	if _, err := cbor.DecodeExact(data, &maryTx); err != nil {
		return nil, fmt.Errorf("decode Mary transaction error: %w", err)
	}
	return &maryTx, nil
}

func NewMaryTransactionOutputFromCbor(
	data []byte,
) (*MaryTransactionOutput, error) {
	var maryTxOutput MaryTransactionOutput
	if _, err := cbor.DecodeExact(data, &maryTxOutput); err != nil {
		return nil, fmt.Errorf("decode Mary transaction output error: %w", err)
	}
	return &maryTxOutput, nil
}
