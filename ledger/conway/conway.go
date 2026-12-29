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

package conway

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math/big"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/cbortags"
	"github.com/blinklabs-io/gouroboros/internal/transactionwire"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

const (
	EraIdConway   = 6
	EraNameConway = "Conway"

	// MinProtocolVersionConway is the lowest protocol major
	// version that belongs to the Conway era.
	MinProtocolVersionConway = 9
	// MaxProtocolVersionConway is the highest protocol major
	// version that belongs to the Conway era.
	MaxProtocolVersionConway = 11

	BlockTypeConway = 7

	BlockHeaderTypeConway = 6

	TxTypeConway = 6
)

var EraConway = common.Era{
	Id:   EraIdConway,
	Name: EraNameConway,
}

func init() {
	common.RegisterEra(EraConway)
}

type ConwayBlock struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockHeader            *ConwayBlockHeader
	TransactionBodies      []ConwayTransactionBody
	TransactionWitnessSets []ConwayTransactionWitnessSet
	TransactionMetadataSet common.TransactionMetadataSet
	InvalidTransactions    []uint
}

func (b *ConwayBlock) UnmarshalCBOR(cborData []byte) error {
	parts, err := common.DecodeBlockTransactionParts[ConwayBlockHeader, ConwayTransactionBody, ConwayTransactionWitnessSet](
		cborData,
		[]uint64{0, 1, 2},
	)
	if err != nil {
		return err
	}
	if err := cbortags.Check(conwayTagRuleBlock, cborData); err != nil {
		return fmt.Errorf("ConwayBlock.UnmarshalCBOR: %w", err)
	}
	metadataRaw, invalidRaw, err := common.SegwitBlockAuxiliaryViews(cborData)
	if err != nil {
		return fmt.Errorf(
			"ConwayBlock.UnmarshalCBOR: decode block components: %w",
			err,
		)
	}
	var metadataSet common.TransactionMetadataSet
	if _, err := cbor.Decode(metadataRaw, &metadataSet); err != nil {
		return fmt.Errorf(
			"ConwayBlock.UnmarshalCBOR: decode auxiliary data: %w",
			err,
		)
	}
	if len(invalidRaw) == 0 || invalidRaw[0]&0xe0 != 0x80 {
		return errors.New("block invalid transactions must be a CBOR array")
	}
	var invalidTransactions []uint64
	if _, err := cbor.Decode(invalidRaw, &invalidTransactions); err != nil {
		return fmt.Errorf(
			"ConwayBlock.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if err := metadataSet.ValidateAuxiliaryDataForEra(
		common.AuxiliaryDataEraConway,
	); err != nil {
		return fmt.Errorf(
			"ConwayBlock.UnmarshalCBOR: validate auxiliary data for era: %w",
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
			"ConwayBlock.UnmarshalCBOR: validate indices: %w",
			err,
		)
	}

	// Assign the other fields
	b.BlockHeader = parts.Header
	b.TransactionBodies = parts.Bodies
	b.TransactionWitnessSets = parts.Witnesses
	b.TransactionMetadataSet = metadataSet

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
			"ConwayBlock.UnmarshalCBOR: common extract and set transaction cbor: %w",
			err,
		)
	}
	return nil
}

func validateConwayCertificateTypes(
	certificates []common.CertificateWrapper,
) error {
	for idx, certificate := range certificates {
		certType := common.CertificateType(certificate.Type)
		if certType == common.CertificateTypeGenesisKeyDelegation ||
			certType == common.CertificateTypeMoveInstantaneousRewards {
			return fmt.Errorf(
				"certificate type is not valid in Conway: index %d type %d",
				idx,
				certificate.Type,
			)
		}
	}
	return nil
}

func (b *ConwayBlock) MarshalCBOR() ([]byte, error) {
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
		txBodies = []ConwayTransactionBody{}
	}
	txWitnesses := b.TransactionWitnessSets
	if txWitnesses == nil {
		txWitnesses = []ConwayTransactionWitnessSet{}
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

func (*ConwayBlock) Type() int {
	return BlockTypeConway
}

func (b *ConwayBlock) Hash() common.Blake2b256 {
	return b.BlockHeader.Hash()
}

func (b *ConwayBlock) Header() common.BlockHeader {
	return b.BlockHeader
}

func (b *ConwayBlock) PrevHash() common.Blake2b256 {
	return b.BlockHeader.PrevHash()
}

func (b *ConwayBlock) BlockNumber() uint64 {
	return b.BlockHeader.BlockNumber()
}

func (b *ConwayBlock) SlotNumber() uint64 {
	return b.BlockHeader.SlotNumber()
}

func (b *ConwayBlock) IssuerVkey() common.IssuerVkey {
	return b.BlockHeader.IssuerVkey()
}

func (b *ConwayBlock) BlockBodySize() uint64 {
	return b.BlockHeader.BlockBodySize()
}

func (b *ConwayBlock) Era() common.Era {
	return EraConway
}

func (b *ConwayBlock) Transactions() []common.Transaction {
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
		tx := &ConwayTransaction{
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
			if aux, err := common.DecodeAuxiliaryDataForEra(raw, common.AuxiliaryDataEraConway); err == nil &&
				aux != nil {
				tx.auxData = aux
			}
		}
		ret[idx] = tx
	}
	return ret
}

func (b *ConwayBlock) UtxorpcV1Alpha() (*utxorpc.Block, error) {
	tmpTxs := b.Transactions()
	txs := make([]*utxorpc.Tx, 0, len(tmpTxs))
	for _, t := range tmpTxs {
		tx, err := common.ConvertTransactionToUtxorpcV1Alpha(t)
		if err != nil {
			return nil, fmt.Errorf("ConwayBlock.Utxorpc: transaction: %w", err)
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
func (b *ConwayBlock) Utxorpc() (*utxorpc.Block, error) {
	return b.UtxorpcV1Alpha()
}

func (b *ConwayBlock) BlockBodyHash() common.Blake2b256 {
	return b.Header().BlockBodyHash()
}

type ConwayBlockHeader struct {
	babbage.BabbageBlockHeader
}

func (h *ConwayBlockHeader) UnmarshalCBOR(data []byte) error {
	var decoded babbage.BabbageBlockHeader
	if _, err := cbor.Decode(data, &decoded); err != nil {
		return fmt.Errorf(
			"ConwayBlockHeader.UnmarshalCBOR: decode babbage.BabbageBlockHeader: %w",
			err,
		)
	}
	if decoded.Body.ProtoVersion.Major > 12 {
		return fmt.Errorf(
			"conway block header protocol major %d exceeds the maximum of 12",
			decoded.Body.ProtoVersion.Major,
		)
	}
	h.BabbageBlockHeader = decoded
	return nil
}

func (h *ConwayBlockHeader) Era() common.Era {
	return EraConway
}

type ConwayRedeemers struct {
	cbor.DecodeStoreCbor
	Redeemers       map[common.RedeemerKey]common.RedeemerValue
	legacyRedeemers alonzo.AlonzoRedeemers
	legacy          bool
}

func (r ConwayRedeemers) validateTagLimit(maxTag common.RedeemerTag) error {
	if r.legacy {
		return common.ValidateRedeemerTagLimit(r.legacyRedeemers, maxTag)
	}
	for key := range r.Redeemers {
		if key.Tag > maxTag {
			return fmt.Errorf(
				"unsupported redeemer tag %d (maximum %d)",
				key.Tag,
				maxTag,
			)
		}
	}
	return nil
}

func (r *ConwayRedeemers) UnmarshalCBOR(cborData []byte) error {
	if len(cborData) > 0 && cborData[0] == 0xbb {
		return errors.New("conway redeemers map has an unsupported 64-bit length head")
	}
	r.SetCbor(cborData)
	if len(cborData) > 0 && (cborData[0]&0xe0) == 0xa0 {
		// Modern map form — clear any stale legacy state
		r.legacy = false
		r.legacyRedeemers = alonzo.AlonzoRedeemers{}
		if _, err := cbor.Decode(cborData, &r.Redeemers); err != nil {
			if !cbor.IsDuplicateMapKeyError(err) {
				return fmt.Errorf(
					"ConwayRedeemers.UnmarshalCBOR: cbor decode: %w",
					err,
				)
			}
			// A Redeemers map with a duplicate (tag, index) key. cardano-ledger
			// decodes this map last-wins and cardano-node accepts such blocks,
			// so they appear on canonical chains (gouroboros #1860: a preview
			// block carries a duplicate (Spend, 0) redeemer that cardano-node
			// accepts). Reject-on-duplicate poisons every peer serving the block
			// and stalls sync, so decode leniently (last-wins) to match
			// consensus. Hash-safe: redeemer/tx/block hashes are computed over
			// the stored raw CBOR (SetCbor above), so lenient struct decoding
			// never changes them.
			r.Redeemers = nil
			if _, err := cbor.DecodeLenient(cborData, &r.Redeemers); err != nil {
				return fmt.Errorf(
					"ConwayRedeemers.UnmarshalCBOR: decode CBOR map: %w",
					err,
				)
			}
		}
		if len(r.Redeemers) == 0 {
			return errors.New("conway redeemers map must not be empty")
		}
		return nil
	}
	// Legacy array form — clear any stale map state
	r.Redeemers = nil
	_, err := cbor.Decode(cborData, &r.legacyRedeemers)
	if err != nil {
		return fmt.Errorf(
			"ConwayRedeemers.UnmarshalCBOR: decode alonzo.AlonzoRedeemers: %w",
			err,
		)
	}
	if len(r.legacyRedeemers.Redeemers) == 0 {
		return errors.New("conway redeemer list must not be empty")
	}
	r.legacy = true
	return nil
}

// conwayRedeemerJSON is a helper type for JSON serialization of ConwayRedeemers
type conwayRedeemerJSON struct {
	Tag     common.RedeemerTag `json:"tag"`
	Index   uint32             `json:"index"`
	Data    common.Datum       `json:"data"`
	ExUnits common.ExUnits     `json:"exUnits"`
}

func (r ConwayRedeemers) MarshalJSON() ([]byte, error) {
	if r.legacy {
		return json.Marshal(r.legacyRedeemers)
	}
	entries := make([]conwayRedeemerJSON, 0, len(r.Redeemers))
	// Sort keys for deterministic output
	sorted := slices.Collect(maps.Keys(r.Redeemers))
	slices.SortFunc(sorted, common.CompareRedeemerKeys)
	for _, key := range sorted {
		val := r.Redeemers[key]
		entries = append(entries, conwayRedeemerJSON{
			Tag:     key.Tag,
			Index:   key.Index,
			Data:    val.Data,
			ExUnits: val.ExUnits,
		})
	}
	return json.Marshal(entries)
}

func (r *ConwayRedeemers) UnmarshalJSON(data []byte) error {
	r.SetCbor(nil)
	r.legacy = false
	r.legacyRedeemers = alonzo.AlonzoRedeemers{}
	var entries []conwayRedeemerJSON
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf(
			"ConwayRedeemers.UnmarshalJSON: decode CBOR array: %w",
			err,
		)
	}
	r.Redeemers = make(
		map[common.RedeemerKey]common.RedeemerValue,
		len(entries),
	)
	for _, entry := range entries {
		key := common.RedeemerKey{
			Tag:   entry.Tag,
			Index: entry.Index,
		}
		if _, exists := r.Redeemers[key]; exists {
			return fmt.Errorf(
				"duplicate redeemer key: tag=%d index=%d",
				entry.Tag,
				entry.Index,
			)
		}
		r.Redeemers[key] = common.RedeemerValue{
			Data:    entry.Data,
			ExUnits: entry.ExUnits,
		}
	}
	return nil
}

func (r *ConwayRedeemers) MarshalCBOR() ([]byte, error) {
	if r.legacy {
		return cbor.Encode(r.legacyRedeemers)
	}
	return cbor.Encode(r.Redeemers)
}

// Len returns the number of redeemers, correctly handling both legacy (array)
// and new (map) Conway formats.
func (r ConwayRedeemers) Len() int {
	if r.legacy {
		return len(r.legacyRedeemers.Redeemers)
	}
	return len(r.Redeemers)
}

func (r ConwayRedeemers) Iter() iter.Seq2[common.RedeemerKey, common.RedeemerValue] {
	if r.legacy {
		return r.legacyRedeemers.Iter()
	}
	return func(yield func(common.RedeemerKey, common.RedeemerValue) bool) {
		if len(r.Redeemers) == 1 {
			for key, value := range r.Redeemers {
				yield(key, value)
				return
			}
		}
		sorted := slices.Collect(maps.Keys(r.Redeemers))
		slices.SortFunc(sorted, common.CompareRedeemerKeys)
		for _, redeemerKey := range sorted {
			tmpVal := r.Redeemers[redeemerKey]
			if !yield(redeemerKey, tmpVal) {
				return
			}
		}
	}
}

func (r ConwayRedeemers) Indexes(tag common.RedeemerTag) []uint {
	if r.legacy {
		return r.legacyRedeemers.Indexes(tag)
	}
	ret := []uint{}
	for key := range r.Redeemers {
		if key.Tag == tag {
			ret = append(ret, uint(key.Index))
		}
	}
	return ret
}

func (r ConwayRedeemers) Value(
	index uint,
	tag common.RedeemerTag,
) common.RedeemerValue {
	if r.legacy {
		return r.legacyRedeemers.Value(index, tag)
	}
	redeemerVal, ok := r.Redeemers[common.RedeemerKey{
		Tag:   tag,
		Index: uint32(index), // #nosec G115
	}]
	if ok {
		return redeemerVal
	}
	return common.RedeemerValue{}
}

type ConwayTransactionWitnessSet struct {
	cbor.DecodeStoreCbor
	VkeyWitnesses      cbor.SetType[common.VkeyWitness]      `cbor:"0,keyasint,omitempty,omitzero"`
	WsNativeScripts    cbor.SetType[common.NativeScript]     `cbor:"1,keyasint,omitempty,omitzero"`
	BootstrapWitnesses cbor.SetType[common.BootstrapWitness] `cbor:"2,keyasint,omitempty,omitzero"`
	WsPlutusV1Scripts  cbor.SetType[common.PlutusV1Script]   `cbor:"3,keyasint,omitempty,omitzero"`
	WsPlutusData       cbor.SetType[common.Datum]            `cbor:"4,keyasint,omitempty,omitzero"`
	WsRedeemers        ConwayRedeemers                       `cbor:"5,keyasint,omitempty,omitzero"`
	WsPlutusV2Scripts  cbor.SetType[common.PlutusV2Script]   `cbor:"6,keyasint,omitempty,omitzero"`
	WsPlutusV3Scripts  cbor.SetType[common.PlutusV3Script]   `cbor:"7,keyasint,omitempty,omitzero"`
}

func (w *ConwayTransactionWitnessSet) UnmarshalCBOR(cborData []byte) error {
	if err := cbor.ValidateMapFields(
		cborData,
		[]uint64{},
		[]uint64{0, 1, 2, 3, 4, 5, 6, 7},
	); err != nil {
		return fmt.Errorf("invalid Conway witness set: %w", err)
	}
	if err := cbortags.Check(conwayTagRuleWitnessSet, cborData); err != nil {
		return fmt.Errorf("invalid Conway witness set: %w", err)
	}
	previous := *w
	*w = ConwayTransactionWitnessSet{}
	type tConwayTransactionWitnessSet ConwayTransactionWitnessSet
	if _, err := cbor.Decode(
		cborData,
		(*tConwayTransactionWitnessSet)(w),
	); err != nil {
		*w = previous
		return fmt.Errorf(
			"ConwayTransactionWitnessSet.UnmarshalCBOR: decode tConwayTransactionWitnessSet: %w",
			err,
		)
	}
	if err := common.ValidateNativeScriptConstructors(w.WsNativeScripts.Items(), 5); err != nil {
		*w = previous
		return fmt.Errorf(
			"ConwayTransactionWitnessSet.UnmarshalCBOR: common validate native script constructors: %w",
			err,
		)
	}
	if err := w.WsRedeemers.validateTagLimit(common.RedeemerTagProposing); err != nil {
		*w = previous
		return fmt.Errorf("invalid Conway redeemers: %w", err)
	}
	// Conway (protocol versions 9-11) tolerates duplicate members in the
	// witness-set sets that cardano-ledger decodes via Set/Map.fromList: vkey
	// witnesses, bootstrap witnesses, native scripts, and plutus data all
	// silently deduplicate at decode and only begin rejecting duplicates at
	// protocol version 12 (Dijkstra, handled by DijkstraTransactionWitnessSet).
	// Plutus script sets, by contrast, reject duplicates from version 9
	// (cardano-ledger scriptDecoderV9 / decodeMapLikeEnforceNoDuplicates), like
	// the tx-body sets. Only enforce the fields cardano-ledger enforces in
	// Conway; enforcing the tolerated fields rejects valid historical blocks at
	// decode (issue #1853). The checked Plutus script sets reject duplicates in
	// both tagged and untagged encodings.
	type duplicateChecker interface {
		CheckForDuplicatesAlways() error
	}
	for _, c := range []duplicateChecker{
		&w.WsPlutusV1Scripts,
		&w.WsPlutusV2Scripts,
		&w.WsPlutusV3Scripts,
	} {
		if err := c.CheckForDuplicatesAlways(); err != nil {
			*w = previous
			return fmt.Errorf(
				"ConwayTransactionWitnessSet.UnmarshalCBOR: check for duplicates always: %w",
				err,
			)
		}
	}
	w.SetCbor(cborData)
	return nil
}

func (w ConwayTransactionWitnessSet) Vkey() []common.VkeyWitness {
	return w.VkeyWitnesses.Items()
}

func (w ConwayTransactionWitnessSet) Bootstrap() []common.BootstrapWitness {
	return w.BootstrapWitnesses.Items()
}

func (w ConwayTransactionWitnessSet) NativeScripts() []common.NativeScript {
	return w.WsNativeScripts.Items()
}

func (w ConwayTransactionWitnessSet) PlutusV1Scripts() []common.PlutusV1Script {
	return w.WsPlutusV1Scripts.Items()
}

func (w ConwayTransactionWitnessSet) PlutusV2Scripts() []common.PlutusV2Script {
	return w.WsPlutusV2Scripts.Items()
}

func (w ConwayTransactionWitnessSet) PlutusV3Scripts() []common.PlutusV3Script {
	return w.WsPlutusV3Scripts.Items()
}

func (w ConwayTransactionWitnessSet) PlutusData() []common.Datum {
	return w.WsPlutusData.Items()
}

func (w ConwayTransactionWitnessSet) Redeemers() common.TransactionWitnessRedeemers {
	return w.WsRedeemers
}

type ConwayTransactionInputSet struct {
	useSet bool
	items  []shelley.ShelleyTransactionInput
}

func NewConwayTransactionInputSet(
	items []shelley.ShelleyTransactionInput,
) ConwayTransactionInputSet {
	s := ConwayTransactionInputSet{
		items: items,
	}
	return s
}

func (s *ConwayTransactionInputSet) UnmarshalCBOR(data []byte) error {
	// Check if the set is wrapped in a CBOR tag
	// This is mostly needed so we can remember whether it was Set-wrapped for CBOR encoding
	var tmpTag cbor.RawTag
	s.useSet = false
	if len(data) == 0 || data[0]&cbor.CborTypeMask != cbor.CborTypeArray {
		if _, err := cbor.Decode(data, &tmpTag); err == nil {
			if tmpTag.Number != cbor.CborTagSet {
				return errors.New("unexpected tag type")
			}
			data = []byte(tmpTag.Content)
			s.useSet = true
		}
	}
	var tmpData []shelley.ShelleyTransactionInput
	if _, err := cbor.Decode(data, &tmpData); err != nil {
		return fmt.Errorf(
			"ConwayTransactionInputSet.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	s.items = tmpData
	return nil
}

func (s *ConwayTransactionInputSet) CheckForDuplicates() error {
	if !s.useSet {
		return nil
	}
	return s.checkForDuplicates()
}

func (s *ConwayTransactionInputSet) CheckForDuplicatesAlways() error {
	return s.checkForDuplicates()
}

func (s *ConwayTransactionInputSet) checkForDuplicates() error {
	seen := make(map[shelley.ShelleyTransactionInput]struct{}, len(s.items))
	for _, item := range s.items {
		if _, exists := seen[item]; exists {
			return errors.New("duplicate member in set")
		}
		seen[item] = struct{}{}
	}
	return nil
}

func (s *ConwayTransactionInputSet) MarshalCBOR() ([]byte, error) {
	tmpItems := make([]any, len(s.items))
	for i, item := range s.items {
		tmpItems[i] = item
	}
	var tmpData any = tmpItems
	if s.useSet {
		tmpData = cbor.Set(tmpItems)
	}
	return cbor.Encode(tmpData)
}

func (s *ConwayTransactionInputSet) Items() []shelley.ShelleyTransactionInput {
	return s.items
}

func (s *ConwayTransactionInputSet) SetItems(
	items []shelley.ShelleyTransactionInput,
) {
	s.items = make([]shelley.ShelleyTransactionInput, len(items))
	copy(s.items, items)
}

// ConwayTransactionPparamUpdate is retained for source compatibility with
// callers that used the pre-Conway transaction-body update type. Conway moved
// protocol parameter changes into governance proposal procedures, so this
// type is not part of ConwayTransactionBody's wire representation.
type ConwayTransactionPparamUpdate struct {
	cbor.StructAsArray
	ProtocolParamUpdates map[common.Blake2b224]babbage.BabbageProtocolParameterUpdate
	Epoch                uint64
}

// UnmarshalCBOR decodes the update proposals pair by pair so an oversized or
// invalid map is refused before memory is committed for every declared pair.
func (u *ConwayTransactionPparamUpdate) UnmarshalCBOR(data []byte) error {
	updates, epoch, err := common.DecodeProtocolParameterUpdateProposals[babbage.BabbageProtocolParameterUpdate](
		data,
	)
	if err != nil {
		return fmt.Errorf(
			"ConwayTransactionPparamUpdate.UnmarshalCBOR: common decode protocol parameter update proposals: %w",
			err,
		)
	}
	u.ProtocolParamUpdates = updates
	u.Epoch = epoch
	return nil
}

type ConwayTransactionBody struct {
	common.TransactionBodyBase
	TxInputs                ConwayTransactionInputSet                     `cbor:"0,keyasint,omitempty"`
	TxOutputs               []babbage.BabbageTransactionOutput            `cbor:"1,keyasint,omitempty"`
	TxFee                   uint64                                        `cbor:"2,keyasint,omitempty"`
	Ttl                     uint64                                        `cbor:"3,keyasint,omitempty"`
	TxCertificates          []common.CertificateWrapper                   `cbor:"4,keyasint,omitempty"`
	TxWithdrawals           map[*common.Address]uint64                    `cbor:"5,keyasint,omitempty"`
	TxAuxDataHash           *common.Blake2b256                            `cbor:"7,keyasint,omitempty"`
	TxValidityIntervalStart uint64                                        `cbor:"8,keyasint,omitempty"`
	TxMint                  *common.MultiAsset[common.MultiAssetTypeMint] `cbor:"9,keyasint,omitempty"`
	TxScriptDataHash        *common.Blake2b256                            `cbor:"11,keyasint,omitempty"`
	TxCollateral            cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"13,keyasint,omitempty,omitzero"`
	TxRequiredSigners       cbor.SetType[common.Blake2b224]               `cbor:"14,keyasint,omitempty,omitzero"`
	TxNetworkId             *uint8                                        `cbor:"15,keyasint,omitempty"`
	TxCollateralReturn      *babbage.BabbageTransactionOutput             `cbor:"16,keyasint,omitempty"`
	TxTotalCollateral       uint64                                        `cbor:"17,keyasint,omitempty"`
	TxReferenceInputs       cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"18,keyasint,omitempty,omitzero"`
	TxVotingProcedures      common.VotingProcedures                       `cbor:"19,keyasint,omitempty"`
	TxProposalProcedures    []ConwayProposalProcedure                     `cbor:"20,keyasint,omitempty"`
	TxCurrentTreasuryValue  uint64                                        `cbor:"21,keyasint,omitempty"`
	TxDonation              uint64                                        `cbor:"22,keyasint,omitempty"`
}

func (b *ConwayTransactionBody) UnmarshalCBOR(
	cborData []byte,
) (err error) {
	// Conway replaced the Babbage update field (key 6) with governance
	// proposal procedures. Decode the keys first so a pre-Conway body cannot
	// be silently accepted by a struct that happens to retain compatibility
	// fields elsewhere in the package.
	if count, _, _ := cbor.MapInfo(cborData); count < 0 {
		return errors.New("invalid Conway transaction body map")
	}
	fields, _, err := cbor.DecodeRawMapViewChecked[uint64](
		cborData, checkConwayTransactionBodyField,
	)
	if err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: cbor decode raw map view: %w",
			err,
		)
	}
	if err := cbortags.Check(conwayTagRuleBody, cborData); err != nil {
		return fmt.Errorf("ConwayTransactionBody.UnmarshalCBOR: %w", err)
	}
	if err := validateConwayTransactionBodyFields(fields); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: validate conway transaction body fields: %w",
			err,
		)
	}
	// Decode into the receiver rather than a heap-allocated temporary. The
	// saved copy keeps a rejected body from changing the receiver.
	previous := *b
	defer func() {
		if err != nil {
			*b = previous
		}
	}()
	*b = ConwayTransactionBody{}
	type tConwayTransactionBody ConwayTransactionBody
	if _, err := cbor.DecodeLedgerMap(
		cborData,
		(*tConwayTransactionBody)(b),
	); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: decode tConwayTransactionBody: %w",
			err,
		)
	}
	if err := common.ValidateDecodedMapFields(
		fields,
		[]uint64{0, 1, 2},
		[]uint64{4, 5, 9, 13, 14, 18, 20},
		nil,
		22,
	); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: common validate decoded map fields: %w",
			err,
		)
	}
	for idx := range b.TxOutputs {
		if err := common.ValidateNativeScriptOutputConstructor(&b.TxOutputs[idx], 5); err != nil {
			return fmt.Errorf("transaction output %d: %w", idx, err)
		}
	}
	if b.TxCollateralReturn != nil {
		if err := common.ValidateNativeScriptOutputConstructor(b.TxCollateralReturn, 5); err != nil {
			return fmt.Errorf("collateral return: %w", err)
		}
	}
	if err := common.ValidateWithdrawalAddresses(b.TxWithdrawals); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := validateConwayCertificateTypes(b.TxCertificates); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: validate conway certificate types: %w",
			err,
		)
	}
	if err := common.ValidateCertificateSet(b.TxCertificates); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: common validate certificate set: %w",
			err,
		)
	}
	if err := common.ValidatePoolRegistrationOwners(b.TxCertificates); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: common validate pool registration owners: %w",
			err,
		)
	}
	// Reject duplicate members in every Conway set encoding, including
	// untagged arrays.
	if err := b.checkDuplicateSetMembers(); err != nil {
		return fmt.Errorf("ConwayTransactionBody.UnmarshalCBOR: %w", err)
	}
	if err := checkDuplicateProposalProcedures(b.TxProposalProcedures); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: check duplicate proposal procedures: %w",
			err,
		)
	}
	if err := checkMultiAssetEncoding(b.TxMint); err != nil {
		return fmt.Errorf(
			"ConwayTransactionBody.UnmarshalCBOR: check multi asset encoding: %w",
			err,
		)
	}
	if err := b.TxMint.ValidateMintQuantities(); err != nil {
		return fmt.Errorf("mint: %w", err)
	}
	for idx := range b.TxOutputs {
		if err := checkMultiAssetEncoding(b.TxOutputs[idx].Assets()); err != nil {
			return fmt.Errorf("transaction output %d: %w", idx, err)
		}
		// Conway is decoder version 9, where fromCborBothAddr switches from
		// decodePtrLenient to decodePtr. The output type is Babbage's, which
		// still has to normalize, so the stricter rule is applied here.
		if err := common.CheckAddressPointerInRange(
			b.TxOutputs[idx].OutputAddress,
		); err != nil {
			return fmt.Errorf("transaction output %d: %w", idx, err)
		}
		if err := checkConwayScriptRefLanguage(
			b.TxOutputs[idx].TxOutScriptRef,
		); err != nil {
			return fmt.Errorf("transaction output %d: %w", idx, err)
		}
	}
	if b.TxCollateralReturn != nil {
		if err := checkMultiAssetEncoding(
			b.TxCollateralReturn.Assets(),
		); err != nil {
			return fmt.Errorf("collateral return: %w", err)
		}
		if err := common.CheckAddressPointerInRange(
			b.TxCollateralReturn.OutputAddress,
		); err != nil {
			return fmt.Errorf("collateral return: %w", err)
		}
		if err := checkConwayScriptRefLanguage(
			b.TxCollateralReturn.TxOutScriptRef,
		); err != nil {
			return fmt.Errorf("collateral return: %w", err)
		}
	}
	b.RecordTransactionBodyFieldPresence(fields)
	b.SetCborReference(cborData)
	return nil
}

// checkConwayScriptRefLanguage refuses a reference script in a language
// the Conway era does not know. The shared script reference decoder accepts
// Plutus V4 for every era, while Conway's languages end at Plutus V3.
func checkConwayScriptRefLanguage(ref *common.ScriptRef) error {
	if ref != nil && ref.Type > common.ScriptRefTypePlutusV3 {
		return fmt.Errorf(
			"%w: reference script language %d is not supported in Conway",
			common.ErrDecodeNotAccepted,
			ref.Type,
		)
	}
	return nil
}

func checkConwayTransactionBodyField(field uint64, value []byte) error {
	if field == 6 {
		return ConwayTransactionBodyFieldError{FieldKey: 6}
	}
	// The borrowed map view strips self-described tags to match the copying
	// decoder. These fields require their type on the wire.
	if len(value) > 0 && value[0]>>5 == 6 {
		switch field {
		case 3, 8, 15, 17, 21:
			return fmt.Errorf(
				"transaction body field %d must be an unsigned integer",
				field,
			)
		case 7, 11:
			return fmt.Errorf(
				"transaction body field %d must be a byte string", field,
			)
		case 16:
			return fmt.Errorf(
				"transaction body field %d must be an array or map", field,
			)
		}
	}
	return nil
}

func validateConwayTransactionBodyFields(
	fields map[uint64]cbor.RawMessage,
) error {
	// CBOR major type 1 encodes negative integers; coins must be nonnegative.
	if value, ok := fields[21]; ok && len(value) > 0 && value[0]>>5 == 1 {
		return errors.New("current treasury value must not be negative")
	}
	// Optional fields may be absent, but a present value must have its
	// ordinary type. Typed decoding would erase null and undefined into
	// nil pointers or zero-valued integers.
	for _, key := range []uint64{3, 7, 8, 11, 15, 16, 17, 21} {
		value, ok := fields[key]
		if !ok {
			continue
		}
		if len(value) == 0 {
			return fmt.Errorf("transaction body field %d has no value", key)
		}
		majorType := value[0] >> 5
		switch key {
		case 3, 8, 15, 17, 21:
			if majorType != 0 {
				return fmt.Errorf(
					"transaction body field %d must be an unsigned integer",
					key,
				)
			}
		case 7, 11:
			if majorType != 2 {
				return fmt.Errorf(
					"transaction body field %d must be a byte string", key,
				)
			}
		case 16:
			if majorType != 4 && majorType != 5 {
				return fmt.Errorf(
					"transaction body field %d must be an array or map", key,
				)
			}
		}
	}
	votingProceduresCBOR, ok := fields[19]
	if !ok {
		return nil
	}
	var votingProcedures map[*common.Voter]map[*common.GovActionId]ConwayVotingProcedure
	if _, err := cbor.Decode(votingProceduresCBOR, &votingProcedures); err != nil {
		return fmt.Errorf(
			"validateConwayTransactionBodyFields: cbor decode: %w",
			err,
		)
	}
	return nil
}

// checkDuplicateSetMembers rejects duplicate members in the input, collateral,
// required-signer and reference-input sets. UnmarshalCBOR and MarshalCBOR both call it so the
// encoder and decoder agree on which bodies are valid.
func (b *ConwayTransactionBody) checkDuplicateSetMembers() error {
	if err := b.TxInputs.CheckForDuplicatesAlways(); err != nil {
		return fmt.Errorf("check for duplicates always: %w", err)
	}
	// Fixed-width input and signer values have injective CBOR encodings, so
	// value equality gives the same duplicate verdict without re-encoding.
	if err := cbor.CheckForDuplicateComparableSetMembers(&b.TxCollateral); err != nil {
		return fmt.Errorf("check duplicate TxCollateral members: %w", err)
	}
	if err := cbor.CheckForDuplicateComparableSetMembers(&b.TxRequiredSigners); err != nil {
		return fmt.Errorf("check duplicate TxRequiredSigners members: %w", err)
	}
	if err := cbor.CheckForDuplicateComparableSetMembers(&b.TxReferenceInputs); err != nil {
		return fmt.Errorf("check duplicate TxReferenceInputs members: %w", err)
	}
	return nil
}

func (b ConwayTransactionBody) MarshalCBOR() ([]byte, error) {
	// Cached CBOR came from decoding, which already ran these checks, so it is
	// returned as is.
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	if err := common.ValidateWithdrawalAddresses(b.TxWithdrawals); err != nil {
		return nil, fmt.Errorf(
			"ConwayTransactionBody.MarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := common.ValidateCertificateSet(b.TxCertificates); err != nil {
		return nil, fmt.Errorf(
			"ConwayTransactionBody.MarshalCBOR: common validate certificate set: %w",
			err,
		)
	}
	if err := common.ValidatePoolRegistrationOwners(b.TxCertificates); err != nil {
		return nil, fmt.Errorf(
			"ConwayTransactionBody.MarshalCBOR: common validate pool registration owners: %w",
			err,
		)
	}
	if err := b.checkDuplicateSetMembers(); err != nil {
		return nil, fmt.Errorf("ConwayTransactionBody.MarshalCBOR: %w", err)
	}
	if err := checkDuplicateProposalProcedures(b.TxProposalProcedures); err != nil {
		return nil, fmt.Errorf(
			"ConwayTransactionBody.MarshalCBOR: check duplicate proposal procedures: %w",
			err,
		)
	}
	type tConwayTransactionBody ConwayTransactionBody
	encoded, err := cbor.Encode((*tConwayTransactionBody)(&b))
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayTransactionBody.MarshalCBOR: cbor encode: %w",
			err,
		)
	}
	encoded, err = common.EncodeTransactionBodyFromFieldMap(
		&b,
		encoded,
		0,
		1,
		2,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayTransactionBody.MarshalCBOR: encode ConwayTransactionBody: %w",
			err,
		)
	}
	bodyFields, _, err := cbor.DecodeRawMap[uint](encoded)
	if err != nil {
		return nil, fmt.Errorf(
			"ConwayTransactionBody.MarshalCBOR: cbor decode raw map: %w",
			err,
		)
	}
	if bodyFields == nil {
		return nil, errors.New("encoded Conway transaction body has no fields")
	}
	if len(b.TxCertificates) > 0 {
		certificates := cbor.NewSetType(b.TxCertificates, true)
		encodedCertificates, err := cbor.Encode(&certificates)
		if err != nil {
			return nil, fmt.Errorf("encode Conway certificate set: %w", err)
		}
		bodyFields[4] = encodedCertificates
	}
	if len(b.TxProposalProcedures) > 0 {
		proposals := cbor.NewSetType(b.TxProposalProcedures, true)
		encodedProposals, err := cbor.Encode(&proposals)
		if err != nil {
			return nil, fmt.Errorf(
				"encode Conway proposal-procedure set: %w",
				err,
			)
		}
		bodyFields[20] = encodedProposals
	}
	return cbor.Encode(bodyFields)
}

// Id returns the transaction id, the hash of the body's CBOR. A body without
// stored CBOR is hashed from its current encoding.
func (b *ConwayTransactionBody) Id() common.Blake2b256 {
	if b.Cbor() != nil {
		// Decoded bodies take this path; it builds no MarshalCBOR method
		// value, which would copy the whole body.
		return b.TransactionBodyBase.Id()
	}
	return common.TransactionBodyId(&b.TransactionBodyBase, b.MarshalCBOR)
}

// checkMultiAssetEncoding rejects the multiasset wire forms cardano-ledger
// refuses from protocol version 9: a duplicate map key, a zero asset quantity,
// and a policy with an empty asset map. An empty outer map remains legal until
// Dijkstra, so it is not checked here.
func checkMultiAssetEncoding[T int64 | uint64 | *big.Int](
	assets *common.MultiAsset[T],
) error {
	if assets == nil {
		return nil
	}
	if err := assets.CheckForDuplicateKeys(); err != nil {
		return fmt.Errorf(
			"checkMultiAssetEncoding: check for duplicate keys: %w",
			err,
		)
	}
	return assets.CheckForZeroAssets()
}

func checkDuplicateProposalProcedures(
	proposalProcedures []ConwayProposalProcedure,
) error {
	return cbor.CheckForDuplicateCBORMembers(proposalProcedures)
}

func (b *ConwayTransactionBody) Inputs() []common.TransactionInput {
	ret := make([]common.TransactionInput, 0, len(b.TxInputs.Items()))
	for _, input := range b.TxInputs.Items() {
		ret = append(ret, input)
	}
	return ret
}

func (b *ConwayTransactionBody) Outputs() []common.TransactionOutput {
	ret := make([]common.TransactionOutput, len(b.TxOutputs))
	for i := range b.TxOutputs {
		ret[i] = &b.TxOutputs[i]
	}
	return ret
}

func (b *ConwayTransactionBody) Fee() *big.Int {
	return new(big.Int).SetUint64(b.TxFee)
}

func (b *ConwayTransactionBody) TTL() uint64 {
	return b.Ttl
}

func (b *ConwayTransactionBody) ValidityIntervalUpperBound() (uint64, bool) {
	return b.Ttl, b.Ttl != 0 || b.ValidityIntervalUpperBoundPresent()
}

func (b *ConwayTransactionBody) ValidityIntervalLowerBound() (uint64, bool) {
	return b.TxValidityIntervalStart,
		b.TxValidityIntervalStart != 0 || b.ValidityIntervalLowerBoundPresent()
}

func (b *ConwayTransactionBody) SetValidityIntervalUpperBound(
	upperBound uint64,
) {
	b.Ttl = upperBound
	b.SetValidityIntervalUpperBoundPresence(true)
}

func (b *ConwayTransactionBody) ClearValidityIntervalUpperBound() {
	b.Ttl = 0
	b.SetValidityIntervalUpperBoundPresence(false)
}

func (b *ConwayTransactionBody) ValidityIntervalStart() uint64 {
	return b.TxValidityIntervalStart
}

func (b *ConwayTransactionBody) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	// Conway protocol parameter changes are governance proposal procedures,
	// not transaction-body updates.
	return 0, nil
}

func (b *ConwayTransactionBody) Certificates() []common.Certificate {
	ret := make([]common.Certificate, len(b.TxCertificates))
	for i, cert := range b.TxCertificates {
		ret[i] = cert.Certificate
	}
	return ret
}

func (b *ConwayTransactionBody) Withdrawals() map[*common.Address]*big.Int {
	if b.TxWithdrawals == nil {
		return nil
	}
	ret := make(map[*common.Address]*big.Int, len(b.TxWithdrawals))
	for addr, amount := range b.TxWithdrawals {
		ret[addr] = new(big.Int).SetUint64(amount)
	}
	return ret
}

func (b *ConwayTransactionBody) AuxDataHash() *common.Blake2b256 {
	return b.TxAuxDataHash
}

func (b *ConwayTransactionBody) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return b.TxMint
}

func (b *ConwayTransactionBody) Collateral() []common.TransactionInput {
	items := b.TxCollateral.Items()
	ret := make([]common.TransactionInput, 0, len(items))
	for _, collateral := range items {
		ret = append(ret, collateral)
	}
	return ret
}

func (b *ConwayTransactionBody) RequiredSigners() []common.Blake2b224 {
	return b.TxRequiredSigners.Items()
}

func (b *ConwayTransactionBody) ScriptDataHash() *common.Blake2b256 {
	return b.TxScriptDataHash
}

func (b *ConwayTransactionBody) ReferenceInputs() []common.TransactionInput {
	items := b.TxReferenceInputs.Items()
	ret := make([]common.TransactionInput, len(items))
	for i := range items {
		ret[i] = &items[i]
	}
	return ret
}

func (b *ConwayTransactionBody) CollateralReturn() common.TransactionOutput {
	// Return an actual nil if we have no value. If we return our nil pointer,
	// we get a non-nil interface containing a nil value, which is harder to
	// compare against
	if b.TxCollateralReturn == nil {
		return nil
	}
	return b.TxCollateralReturn
}

func (b *ConwayTransactionBody) TotalCollateral() *big.Int {
	return new(big.Int).SetUint64(b.TxTotalCollateral)
}

func (b *ConwayTransactionBody) VotingProcedures() common.VotingProcedures {
	return b.TxVotingProcedures
}

func (b *ConwayTransactionBody) ProposalProcedures() []common.ProposalProcedure {
	ret := make([]common.ProposalProcedure, len(b.TxProposalProcedures))
	for i, item := range b.TxProposalProcedures {
		ret[i] = item
	}
	return ret
}

func (b *ConwayTransactionBody) NetworkId() *uint8 {
	// TxNetworkId field is optional (omitempty in CBOR)
	// Since it's a pointer, nil means not present, non-nil means present
	// This correctly handles testnet (network ID 0) as well as mainnet (ID 1)
	return b.TxNetworkId
}

func (b *ConwayTransactionBody) CurrentTreasuryValue() *big.Int {
	if b.TxCurrentTreasuryValue == 0 &&
		!b.CurrentTreasuryValuePresent() {
		return nil
	}
	return new(big.Int).SetUint64(b.TxCurrentTreasuryValue)
}

func (b *ConwayTransactionBody) CurrentTreasuryValuePresent() bool {
	return b.TxCurrentTreasuryValue != 0 ||
		b.TransactionBodyBase.CurrentTreasuryValuePresent()
}

func (b *ConwayTransactionBody) Donation() *big.Int {
	return new(big.Int).SetUint64(b.TxDonation)
}

func (b *ConwayTransactionBody) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Alpha(b)
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *ConwayTransactionBody) Utxorpc() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpc(b)
}

type ConwayTransaction struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	Body       ConwayTransactionBody
	WitnessSet ConwayTransactionWitnessSet
	TxIsValid  bool
	TxMetadata common.TransactionMetadatum
	auxData    common.AuxiliaryData
}

func (t *ConwayTransaction) UnmarshalCBOR(cborData []byte) error {
	// Reset cached/derived fields to avoid stale state on receiver reuse
	t.TxMetadata = nil
	t.auxData = nil

	envelope, err := transactionwire.DecodeAlonzoFamilyEnvelope(cborData)
	if err != nil {
		return fmt.Errorf(
			"ConwayTransaction.UnmarshalCBOR: transactionwire decode alonzo family envelope: %w",
			err,
		)
	}
	if err := cbortags.Check(conwayTagRuleTransaction, cborData); err != nil {
		return fmt.Errorf("ConwayTransaction.UnmarshalCBOR: %w", err)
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
			"ConwayTransaction.UnmarshalCBOR: decode transactionwire.AlonzoFamilyEnvelope: %w",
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
			common.AuxiliaryDataEraConway,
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

func (t ConwayTransaction) Metadata() common.TransactionMetadatum {
	return t.TxMetadata
}

func (t ConwayTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (ConwayTransaction) Type() int {
	return TxTypeConway
}

func (t ConwayTransaction) Hash() common.Blake2b256 {
	return t.Id()
}

func (t ConwayTransaction) Id() common.Blake2b256 {
	return t.Body.Id()
}

// LeiosHash returns the Blake2b-256 hash of the transaction's CBOR. The value
// is recomputed on every call: it is not memoized on the transaction, because
// era transaction types are copied by value and an in-struct cache cannot be
// populated safely from a shared receiver.
func (t ConwayTransaction) LeiosHash() common.Blake2b256 {
	return common.Blake2b256Hash(t.Cbor())
}

func (t ConwayTransaction) Inputs() []common.TransactionInput {
	return t.Body.Inputs()
}

func (t ConwayTransaction) Outputs() []common.TransactionOutput {
	return t.Body.Outputs()
}

func (t ConwayTransaction) Fee() *big.Int {
	return t.Body.Fee()
}

func (t ConwayTransaction) TTL() uint64 {
	return t.Body.TTL()
}

func (t ConwayTransaction) ValidityIntervalUpperBound() (uint64, bool) {
	return t.Body.ValidityIntervalUpperBound()
}

func (t ConwayTransaction) ValidityIntervalLowerBound() (uint64, bool) {
	return t.Body.ValidityIntervalLowerBound()
}

func (t ConwayTransaction) ValidityIntervalStart() uint64 {
	return t.Body.ValidityIntervalStart()
}

func (t ConwayTransaction) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return t.Body.ProtocolParameterUpdates()
}

func (t ConwayTransaction) ReferenceInputs() []common.TransactionInput {
	return t.Body.ReferenceInputs()
}

func (t ConwayTransaction) Collateral() []common.TransactionInput {
	return t.Body.Collateral()
}

func (t ConwayTransaction) CollateralReturn() common.TransactionOutput {
	return t.Body.CollateralReturn()
}

func (t ConwayTransaction) TotalCollateral() *big.Int {
	return t.Body.TotalCollateral()
}

func (t ConwayTransaction) TotalCollateralPresent() bool {
	return t.Body.TotalCollateralPresent() || t.Body.TxTotalCollateral != 0
}

func (t ConwayTransaction) Certificates() []common.Certificate {
	return t.Body.Certificates()
}

func (t ConwayTransaction) Withdrawals() map[*common.Address]*big.Int {
	return t.Body.Withdrawals()
}

func (t ConwayTransaction) AuxDataHash() *common.Blake2b256 {
	return t.Body.AuxDataHash()
}

func (t ConwayTransaction) RequiredSigners() []common.Blake2b224 {
	return t.Body.RequiredSigners()
}

func (t ConwayTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return t.Body.AssetMint()
}

func (t ConwayTransaction) ScriptDataHash() *common.Blake2b256 {
	return t.Body.ScriptDataHash()
}

func (t ConwayTransaction) VotingProcedures() common.VotingProcedures {
	return t.Body.VotingProcedures()
}

func (t ConwayTransaction) ProposalProcedures() []common.ProposalProcedure {
	return t.Body.ProposalProcedures()
}

func (t ConwayTransaction) CurrentTreasuryValue() *big.Int {
	return t.Body.CurrentTreasuryValue()
}

func (t ConwayTransaction) CurrentTreasuryValuePresent() bool {
	return t.Body.CurrentTreasuryValuePresent()
}

func (t ConwayTransaction) Donation() *big.Int {
	return t.Body.Donation()
}

func (t ConwayTransaction) NetworkId() *uint8 {
	return t.Body.NetworkId()
}

func (t ConwayTransaction) IsValid() bool {
	return t.TxIsValid
}

func (t ConwayTransaction) Consumed() []common.TransactionInput {
	if t.IsValid() {
		return t.Inputs()
	}
	return t.Collateral()
}

func (t ConwayTransaction) Produced() []common.Utxo {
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
	}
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

func (t ConwayTransaction) Witnesses() common.TransactionWitnessSet {
	return t.WitnessSet
}

func (t *ConwayTransaction) MarshalCBOR() ([]byte, error) {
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

func (t ConwayTransaction) Cbor() []byte {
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

func (t ConwayTransaction) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpcV1Alpha(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Conway transaction: %w", err)
	}
	return tx, nil
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (t ConwayTransaction) Utxorpc() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpc(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Conway transaction: %w", err)
	}
	return tx, nil
}

func NewConwayBlockFromCbor(
	data []byte,
	config ...common.VerifyConfig,
) (*ConwayBlock, error) {
	var cfg common.VerifyConfig
	if len(config) > 0 {
		cfg = config[0]
	}
	// Default: validation enabled (SkipBodyHashValidation = false)

	var conwayBlock ConwayBlock
	if _, err := cbor.DecodeExact(data, &conwayBlock); err != nil {
		return nil, fmt.Errorf("decode Conway block error: %w", err)
	}

	// Validate body hash during parsing if not skipped
	if !cfg.SkipBodyHashValidation {
		if conwayBlock.BlockHeader == nil {
			return nil, errors.New("conway block header is nil")
		}
		if err := common.ValidateBlockBodyHash(
			data,
			conwayBlock.BlockHeader.BlockBodyHash(),
			EraNameConway,
			5, // Conway has 5 elements: header, txs, witnesses, aux, invalid
		); err != nil {
			return nil, fmt.Errorf(
				"NewConwayBlockFromCbor: common validate block body hash: %w",
				err,
			)
		}
	}

	return &conwayBlock, nil
}

func NewConwayBlockHeaderFromCbor(data []byte) (*ConwayBlockHeader, error) {
	var conwayBlockHeader ConwayBlockHeader
	if _, err := cbor.DecodeExact(data, &conwayBlockHeader); err != nil {
		return nil, fmt.Errorf("decode Conway block header error: %w", err)
	}
	return &conwayBlockHeader, nil
}

func NewConwayTransactionBodyFromCbor(
	data []byte,
) (*ConwayTransactionBody, error) {
	if err := rejectLeadingTag(data); err != nil {
		return nil, fmt.Errorf("decode Conway transaction body error: %w", err)
	}
	var conwayTx ConwayTransactionBody
	if _, err := cbor.DecodeExact(data, &conwayTx); err != nil {
		return nil, fmt.Errorf("decode Conway transaction body error: %w", err)
	}
	return &conwayTx, nil
}

func NewConwayTransactionFromCbor(data []byte) (*ConwayTransaction, error) {
	if err := rejectLeadingTag(data); err != nil {
		return nil, fmt.Errorf("decode Conway transaction error: %w", err)
	}
	var conwayTx ConwayTransaction
	if _, err := cbor.DecodeExact(data, &conwayTx); err != nil {
		return nil, fmt.Errorf("decode Conway transaction error: %w", err)
	}
	return &conwayTx, nil
}
