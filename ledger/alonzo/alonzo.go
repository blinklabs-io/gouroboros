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

package alonzo

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math/big"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/transactionwire"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

const (
	EraIdAlonzo   = 4
	EraNameAlonzo = "Alonzo"

	// MinProtocolVersionAlonzo is the lowest protocol major version
	// that belongs to the Alonzo era.
	MinProtocolVersionAlonzo = 5
	// MaxProtocolVersionAlonzo is the highest protocol major
	// version that belongs to the Alonzo era.
	MaxProtocolVersionAlonzo = 6

	BlockTypeAlonzo = 5

	BlockHeaderTypeAlonzo = 4

	TxTypeAlonzo = 4
)

var EraAlonzo = common.Era{
	Id:   EraIdAlonzo,
	Name: EraNameAlonzo,
}

func init() {
	common.RegisterEra(EraAlonzo)
}

type AlonzoBlock struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockHeader            *AlonzoBlockHeader
	TransactionBodies      []AlonzoTransactionBody
	TransactionWitnessSets []AlonzoTransactionWitnessSet
	TransactionMetadataSet common.TransactionMetadataSet
	InvalidTransactions    []uint
}

func (b *AlonzoBlock) UnmarshalCBOR(cborData []byte) error {
	parts, err := common.DecodeBlockTransactionParts[AlonzoBlockHeader, AlonzoTransactionBody, AlonzoTransactionWitnessSet](
		cborData,
		[]uint64{0, 1, 2},
	)
	if err != nil {
		return err
	}
	// Decode wire transaction indices into a fixed-width type before converting
	// them to the platform type used by the block model.
	type tmpAlonzoBlock struct {
		cbor.StructAsArray
		BlockHeader            cbor.RawMessage
		TransactionBodies      cbor.RawMessage
		TransactionWitnessSets cbor.RawMessage
		TransactionMetadataSet common.TransactionMetadataSet
		InvalidTransactions    cbor.RawMessage
	}

	var tmp tmpAlonzoBlock
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"AlonzoBlock.UnmarshalCBOR: decode tmpAlonzoBlock: %w",
			err,
		)
	}
	if len(tmp.InvalidTransactions) == 0 ||
		tmp.InvalidTransactions[0]&0xe0 != 0x80 {
		return errors.New("block invalid transactions must be a CBOR array")
	}
	var invalidTransactions []uint64
	if _, err := cbor.Decode(tmp.InvalidTransactions, &invalidTransactions); err != nil {
		return fmt.Errorf(
			"AlonzoBlock.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if err := tmp.TransactionMetadataSet.ValidateAuxiliaryDataForEra(
		common.AuxiliaryDataEraAlonzo,
	); err != nil {
		return fmt.Errorf(
			"AlonzoBlock.UnmarshalCBOR: validate auxiliary data for era: %w",
			err,
		)
	}

	// Convert the wire indices to the platform type without discarding values.
	result := make([]uint, 0, len(invalidTransactions))
	for _, val := range invalidTransactions {
		converted := uint(val)
		if uint64(converted) != val {
			return fmt.Errorf(
				"invalid transaction index %d overflows uint",
				val,
			)
		}
		if val >= uint64(len(parts.Bodies)) {
			return fmt.Errorf(
				"invalid transaction index %d outside transaction list length %d",
				val,
				len(parts.Bodies),
			)
		}
		result = append(result, converted)
	}
	if len(result) == 0 {
		b.InvalidTransactions = nil
	} else {
		b.InvalidTransactions = result
	}
	if err := tmp.TransactionMetadataSet.ValidateIndices(
		len(parts.Bodies),
	); err != nil {
		return fmt.Errorf(
			"AlonzoBlock.UnmarshalCBOR: validate indices: %w",
			err,
		)
	}

	// Assign the other fields.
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
			"AlonzoBlock.UnmarshalCBOR: common extract and set transaction cbor: %w",
			err,
		)
	}
	return nil
}

func (b *AlonzoBlock) MarshalCBOR() ([]byte, error) {
	// Return stored CBOR if available
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}

	// When encoding from scratch, we need to use indefinite-length encoding
	// for InvalidTransactions to match the original on-chain format

	// Create a temporary block for encoding
	type tmpBlock struct {
		cbor.StructAsArray
		cbor.DecodeStoreCbor
		BlockHeader            *AlonzoBlockHeader
		TransactionBodies      []AlonzoTransactionBody
		TransactionWitnessSets []AlonzoTransactionWitnessSet
		TransactionMetadataSet common.TransactionMetadataSet
		InvalidTransactions    cbor.IndefLengthList
	}

	// Ensure nil slices encode as empty arrays, not CBOR null
	txBodies := b.TransactionBodies
	if txBodies == nil {
		txBodies = []AlonzoTransactionBody{}
	}
	txWitnesses := b.TransactionWitnessSets
	if txWitnesses == nil {
		txWitnesses = []AlonzoTransactionWitnessSet{}
	}

	// Convert InvalidTransactions to IndefLengthList
	var invalidTx cbor.IndefLengthList
	if b.InvalidTransactions != nil {
		invalidTx = make(cbor.IndefLengthList, len(b.InvalidTransactions))
		for i, tx := range b.InvalidTransactions {
			invalidTx[i] = tx
		}
	}

	temp := tmpBlock{
		BlockHeader:            b.BlockHeader,
		TransactionBodies:      txBodies,
		TransactionWitnessSets: txWitnesses,
		TransactionMetadataSet: b.TransactionMetadataSet,
		InvalidTransactions:    invalidTx,
	}

	return cbor.Encode(&temp)
}

func (*AlonzoBlock) Type() int {
	return BlockTypeAlonzo
}

func (b *AlonzoBlock) Hash() common.Blake2b256 {
	return b.BlockHeader.Hash()
}

func (b *AlonzoBlock) Header() common.BlockHeader {
	return b.BlockHeader
}

func (b *AlonzoBlock) PrevHash() common.Blake2b256 {
	return b.BlockHeader.PrevHash()
}

func (b *AlonzoBlock) BlockNumber() uint64 {
	return b.BlockHeader.BlockNumber()
}

func (b *AlonzoBlock) SlotNumber() uint64 {
	return b.BlockHeader.SlotNumber()
}

func (b *AlonzoBlock) IssuerVkey() common.IssuerVkey {
	return b.BlockHeader.IssuerVkey()
}

func (b *AlonzoBlock) BlockBodySize() uint64 {
	return b.BlockHeader.BlockBodySize()
}

func (b *AlonzoBlock) Era() common.Era {
	return EraAlonzo
}

func (b *AlonzoBlock) Transactions() []common.Transaction {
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
		tx := &AlonzoTransaction{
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
			if aux, err := common.DecodeAuxiliaryDataForEra(raw, common.AuxiliaryDataEraAlonzo); err == nil &&
				aux != nil {
				tx.auxData = aux
			}
		}
		ret[idx] = tx
	}
	return ret
}

func (b *AlonzoBlock) UtxorpcV1Alpha() (*utxorpc.Block, error) {
	tmpTxs := b.Transactions()
	txs := make([]*utxorpc.Tx, 0, len(tmpTxs))
	for _, t := range tmpTxs {
		tx, err := common.ConvertTransactionToUtxorpcV1Alpha(t)
		if err != nil {
			return nil, fmt.Errorf("AlonzoBlock.Utxorpc: transaction: %w", err)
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
func (b *AlonzoBlock) Utxorpc() (*utxorpc.Block, error) {
	return b.UtxorpcV1Alpha()
}

func (b *AlonzoBlock) BlockBodyHash() common.Blake2b256 {
	return b.Header().BlockBodyHash()
}

type AlonzoBlockHeader struct {
	shelley.ShelleyBlockHeader
}

func (h *AlonzoBlockHeader) Era() common.Era {
	return EraAlonzo
}

type AlonzoTransactionPparamUpdate struct {
	cbor.StructAsArray
	ProtocolParamUpdates map[common.Blake2b224]AlonzoProtocolParameterUpdate
	Epoch                uint64
}

// UnmarshalCBOR decodes the update proposals pair by pair so an oversized or
// invalid map is refused before memory is committed for every declared pair.
func (u *AlonzoTransactionPparamUpdate) UnmarshalCBOR(data []byte) error {
	updates, epoch, err := common.DecodeProtocolParameterUpdateProposals[AlonzoProtocolParameterUpdate](
		data,
	)
	if err != nil {
		return fmt.Errorf(
			"AlonzoTransactionPparamUpdate.UnmarshalCBOR: common decode protocol parameter update proposals: %w",
			err,
		)
	}
	u.ProtocolParamUpdates = updates
	u.Epoch = epoch
	return nil
}

type AlonzoTransactionBody struct {
	common.TransactionBodyBase
	TxInputs                shelley.ShelleyTransactionInputSet            `cbor:"0,keyasint,omitempty"`
	TxOutputs               []AlonzoTransactionOutput                     `cbor:"1,keyasint,omitempty"`
	TxFee                   uint64                                        `cbor:"2,keyasint,omitempty"`
	Ttl                     uint64                                        `cbor:"3,keyasint,omitempty"`
	TxCertificates          []common.CertificateWrapper                   `cbor:"4,keyasint,omitempty"`
	TxWithdrawals           map[*common.Address]uint64                    `cbor:"5,keyasint,omitempty"`
	Update                  *AlonzoTransactionPparamUpdate                `cbor:"6,keyasint,omitempty"`
	TxAuxDataHash           *common.Blake2b256                            `cbor:"7,keyasint,omitempty"`
	TxValidityIntervalStart uint64                                        `cbor:"8,keyasint,omitempty"`
	TxMint                  *common.MultiAsset[common.MultiAssetTypeMint] `cbor:"9,keyasint,omitempty"`
	TxScriptDataHash        *common.Blake2b256                            `cbor:"11,keyasint,omitempty"`
	TxCollateral            cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"13,keyasint,omitempty,omitzero"`
	TxRequiredSigners       cbor.SetType[common.Blake2b224]               `cbor:"14,keyasint,omitempty,omitzero"`
	NetworkId               uint8                                         `cbor:"15,keyasint,omitempty"`
}

func (b *AlonzoTransactionBody) UnmarshalCBOR(cborData []byte) error {
	type tAlonzoTransactionBody AlonzoTransactionBody
	var tmp struct {
		tAlonzoTransactionBody
		Withdrawals common.PreConwayWithdrawals `cbor:"5,keyasint,omitempty"`
	}
	if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionBody.UnmarshalCBOR: cbor decode ledger map: %w",
			err,
		)
	}
	tmp.TxWithdrawals = tmp.Withdrawals
	if err := common.ValidateWithdrawalAddresses(tmp.TxWithdrawals); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionBody.UnmarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := common.ValidatePreConwayCertificateTypes(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionBody.UnmarshalCBOR: common validate pre conway certificate types: %w",
			err,
		)
	}
	if err := common.ValidatePreConwaySetTags(cborData, 13, 14); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionBody.UnmarshalCBOR: common validate pre conway set tags: %w",
			err,
		)
	}
	tmp.TxCollateral = coalesceUntaggedTransactionInputs(tmp.TxCollateral)
	if err := tmp.TxCollateral.CheckForDuplicates(); err != nil {
		return fmt.Errorf("collateral inputs: %w", err)
	}
	if err := tmp.TxRequiredSigners.CheckForDuplicates(); err != nil {
		return fmt.Errorf("required signers: %w", err)
	}
	if err := tmp.TxMint.ValidateMintQuantities(); err != nil {
		return fmt.Errorf("mint: %w", err)
	}
	*b = AlonzoTransactionBody(tmp.tAlonzoTransactionBody)
	if err := b.DecodeTransactionBodyFieldPresence(cborData, b.Ttl, false); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionBody.UnmarshalCBOR: decode AlonzoTransactionBody: %w",
			err,
		)
	}
	b.SetCborReference(cborData)
	return nil
}

func (b AlonzoTransactionBody) MarshalCBOR() ([]byte, error) {
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	b.TxCertificates = common.PreConwayCertificates(b.TxCertificates)
	type tAlonzoTransactionBody AlonzoTransactionBody
	encoded, err := cbor.Encode((*tAlonzoTransactionBody)(&b))
	if err != nil {
		return nil, fmt.Errorf(
			"AlonzoTransactionBody.MarshalCBOR: cbor encode: %w",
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
func (b *AlonzoTransactionBody) Id() common.Blake2b256 {
	if b.Cbor() != nil {
		// Decoded bodies take this path; it builds no MarshalCBOR method
		// value, which would copy the whole body.
		return b.TransactionBodyBase.Id()
	}
	return common.TransactionBodyId(&b.TransactionBodyBase, b.MarshalCBOR)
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

func (b *AlonzoTransactionBody) Inputs() []common.TransactionInput {
	items := b.TxInputs.Items()
	ret := make([]common.TransactionInput, len(items))
	for i, input := range items {
		ret[i] = input
	}
	return ret
}

func (b *AlonzoTransactionBody) Outputs() []common.TransactionOutput {
	ret := make([]common.TransactionOutput, len(b.TxOutputs))
	for i := range b.TxOutputs {
		ret[i] = &b.TxOutputs[i]
	}
	return ret
}

func (b *AlonzoTransactionBody) Fee() *big.Int {
	return new(big.Int).SetUint64(b.TxFee)
}

func (b *AlonzoTransactionBody) TTL() uint64 {
	return b.Ttl
}

func (b *AlonzoTransactionBody) ValidityIntervalUpperBound() (uint64, bool) {
	return b.Ttl, b.Ttl != 0 || b.ValidityIntervalUpperBoundPresent()
}

func (b *AlonzoTransactionBody) ValidityIntervalLowerBound() (uint64, bool) {
	return b.TxValidityIntervalStart,
		b.TxValidityIntervalStart != 0 || b.ValidityIntervalLowerBoundPresent()
}

// TransactionNetworkId returns the optional transaction network identifier. A non-zero
// value is necessarily present; zero is present only when the decoder saw
// transaction-body key 15 (or the caller marked it present explicitly).
func (b *AlonzoTransactionBody) TransactionNetworkId() *uint8 {
	if b.NetworkIdPresent() || b.NetworkId != 0 {
		return &b.NetworkId
	}
	return nil
}

func (t AlonzoTransaction) TransactionNetworkId() *uint8 {
	return t.Body.TransactionNetworkId()
}

func (b *AlonzoTransactionBody) SetValidityIntervalUpperBound(
	upperBound uint64,
) {
	b.Ttl = upperBound
	b.SetValidityIntervalUpperBoundPresence(true)
}

func (b *AlonzoTransactionBody) ClearValidityIntervalUpperBound() {
	b.Ttl = 0
	b.SetValidityIntervalUpperBoundPresence(false)
}

func (b *AlonzoTransactionBody) ValidityIntervalStart() uint64 {
	return b.TxValidityIntervalStart
}

func (b *AlonzoTransactionBody) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	if b.Update == nil {
		return 0, nil
	}
	updateMap := make(map[common.Blake2b224]common.ProtocolParameterUpdate)
	for k, v := range b.Update.ProtocolParamUpdates {
		updateMap[k] = v
	}
	return b.Update.Epoch, updateMap
}

func (b *AlonzoTransactionBody) Certificates() []common.Certificate {
	ret := make([]common.Certificate, len(b.TxCertificates))
	for i, cert := range b.TxCertificates {
		ret[i] = cert.Certificate
	}
	return ret
}

func (b *AlonzoTransactionBody) Withdrawals() map[*common.Address]*big.Int {
	if b.TxWithdrawals == nil {
		return nil
	}
	ret := make(map[*common.Address]*big.Int, len(b.TxWithdrawals))
	for k, v := range b.TxWithdrawals {
		ret[k] = new(big.Int).SetUint64(v)
	}
	return ret
}

func (b *AlonzoTransactionBody) AuxDataHash() *common.Blake2b256 {
	return b.TxAuxDataHash
}

func (b *AlonzoTransactionBody) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return b.TxMint
}

func (b *AlonzoTransactionBody) Collateral() []common.TransactionInput {
	items := b.TxCollateral.Items()
	ret := make([]common.TransactionInput, len(items))
	for i, collateral := range items {
		ret[i] = collateral
	}
	return ret
}

func (b *AlonzoTransactionBody) RequiredSigners() []common.Blake2b224 {
	return b.TxRequiredSigners.Items()
}

func (b *AlonzoTransactionBody) ScriptDataHash() *common.Blake2b256 {
	return b.TxScriptDataHash
}

func (b *AlonzoTransactionBody) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Alpha(b)
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *AlonzoTransactionBody) Utxorpc() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpc(b)
}

type AlonzoTransactionOutput struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	OutputAddress   common.Address
	OutputAmount    mary.MaryTransactionOutputValue
	OutputDatumHash *common.Blake2b256
	legacyOutput    bool
}

func (o *AlonzoTransactionOutput) UnmarshalCBOR(cborData []byte) error {
	arrayLength, _, indefinite := cbor.ArrayInfo(cborData)
	if indefinite {
		var items []cbor.RawMessage
		if _, err := cbor.Decode(cborData, &items); err != nil {
			return fmt.Errorf(
				"AlonzoTransactionOutput.UnmarshalCBOR: decode CBOR array: %w",
				err,
			)
		}
		arrayLength = len(items)
	}
	if arrayLength != 2 && arrayLength != 3 {
		return fmt.Errorf(
			"alonzo transaction output must contain 2 or 3 items, got %d",
			arrayLength,
		)
	}
	var addressBytes []byte
	var amount mary.MaryTransactionOutputValue
	var datumHash *common.Blake2b256
	if arrayLength == 2 {
		var decoded struct {
			cbor.StructAsArray
			OutputAddress []byte
			OutputAmount  mary.MaryTransactionOutputValue
		}
		if _, err := cbor.Decode(cborData, &decoded); err != nil {
			return fmt.Errorf("decode legacy transaction output: %w", err)
		}
		addressBytes = decoded.OutputAddress
		amount = decoded.OutputAmount
	} else {
		var decoded struct {
			cbor.StructAsArray
			OutputAddress   []byte
			OutputAmount    mary.MaryTransactionOutputValue
			OutputDatumHash *common.Blake2b256
		}
		if _, err := cbor.Decode(cborData, &decoded); err != nil {
			return fmt.Errorf("decode transaction output: %w", err)
		}
		addressBytes = decoded.OutputAddress
		amount = decoded.OutputAmount
		datumHash = decoded.OutputDatumHash
	}
	address, err := common.NewAddressFromBytesLenient(addressBytes)
	if err != nil {
		return fmt.Errorf(
			"AlonzoTransactionOutput.UnmarshalCBOR: common new address from bytes lenient: %w",
			err,
		)
	}
	if err := common.CheckOutputAddress(address); err != nil {
		return fmt.Errorf("AlonzoTransactionOutput.UnmarshalCBOR: %w", err)
	}
	o.OutputAddress = address
	o.OutputAmount = amount
	o.OutputDatumHash = datumHash
	o.legacyOutput = arrayLength == 2
	// Save original CBOR
	o.SetCborReference(cborData)
	return nil
}

func (o *AlonzoTransactionOutput) MarshalCBOR() ([]byte, error) {
	if o.legacyOutput {
		tmpOutput := mary.MaryTransactionOutput{
			OutputAddress: o.OutputAddress,
			OutputAmount:  o.OutputAmount,
		}
		return cbor.Encode(&tmpOutput)
	}
	tmpOutput := []any{
		o.OutputAddress,
		o.OutputAmount,
	}
	if o.OutputDatumHash != nil {
		tmpOutput = append(tmpOutput, o.OutputDatumHash)
	}
	return cbor.Encode(tmpOutput)
}

func (o AlonzoTransactionOutput) MarshalJSON() ([]byte, error) {
	tmpObj := struct {
		Address   common.Address                                  `json:"address"`
		Amount    uint64                                          `json:"amount"`
		Assets    *common.MultiAsset[common.MultiAssetTypeOutput] `json:"assets,omitempty"`
		DatumHash string                                          `json:"datumHash,omitempty"`
	}{
		Address: o.OutputAddress,
		Amount:  o.OutputAmount.Amount,
		Assets:  o.OutputAmount.Assets,
	}
	if o.OutputDatumHash != nil {
		tmpObj.DatumHash = o.OutputDatumHash.String()
	}
	return json.Marshal(&tmpObj)
}

func (o AlonzoTransactionOutput) ToPlutusData() data.PlutusData {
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
	if o.OutputDatumHash != nil {
		datumOptionPd = data.NewConstr(
			1,
			data.NewByteString(o.OutputDatumHash.Bytes()),
		)
	} else {
		datumOptionPd = data.NewConstr(0)
	}
	tmpData := data.NewConstr(
		0,
		o.OutputAddress.ToPlutusData(),
		data.NewMap(valueData),
		datumOptionPd,
		// Empty script ref (no era support for script refs pre-Babbage)
		data.NewConstr(1),
	)
	return tmpData
}

func (o AlonzoTransactionOutput) Address() common.Address {
	return o.OutputAddress
}

func (o AlonzoTransactionOutput) ScriptRef() common.Script {
	return nil
}

func (o AlonzoTransactionOutput) Amount() *big.Int {
	return new(big.Int).SetUint64(o.OutputAmount.Amount)
}

func (o AlonzoTransactionOutput) Assets() *common.MultiAsset[common.MultiAssetTypeOutput] {
	return o.OutputAmount.Assets
}

func (o AlonzoTransactionOutput) DatumHash() *common.Blake2b256 {
	return o.OutputDatumHash
}

func (o AlonzoTransactionOutput) Datum() *common.Datum {
	return nil
}

func (o AlonzoTransactionOutput) UtxorpcV1Alpha() (*utxorpc.TxOutput, error) {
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

	addressBytes, err := o.OutputAddress.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get address bytes: %w", err)
	}

	var datum *utxorpc.Datum
	if o.OutputDatumHash != nil {
		datum = &utxorpc.Datum{Hash: o.OutputDatumHash.Bytes()}
	}

	return &utxorpc.TxOutput{
		Address: addressBytes,
		Coin:    common.BigIntToUtxorpcBigInt(o.Amount()),
		Assets:  assets,
		Datum:   datum,
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (o AlonzoTransactionOutput) Utxorpc() (*utxorpc.TxOutput, error) {
	return o.UtxorpcV1Alpha()
}

func (o AlonzoTransactionOutput) String() string {
	assets := ""
	if o.OutputAmount.Assets != nil {
		if as := o.OutputAmount.Assets.String(); as != "[]" {
			assets = " assets=" + as
		}
	}
	return fmt.Sprintf(
		"(AlonzoTransactionOutput address=%s amount=%d%s)",
		o.OutputAddress.String(),
		o.OutputAmount.Amount,
		assets,
	)
}

type AlonzoRedeemer struct {
	cbor.StructAsArray
	Tag     common.RedeemerTag `json:"tag"`
	Index   uint32             `json:"index"`
	Data    common.Datum       `json:"data"`
	ExUnits common.ExUnits     `json:"exUnits"`
}

func (r *AlonzoRedeemer) UnmarshalCBOR(data []byte) error {
	if err := common.ValidateCBORArrayLength(data, 4, "redeemer"); err != nil {
		return fmt.Errorf(
			"AlonzoRedeemer.UnmarshalCBOR: common validate cbor array length: %w",
			err,
		)
	}
	type tAlonzoRedeemer AlonzoRedeemer
	var decoded tAlonzoRedeemer
	if _, err := cbor.Decode(data, &decoded); err != nil {
		return fmt.Errorf(
			"AlonzoRedeemer.UnmarshalCBOR: decode tAlonzoRedeemer: %w",
			err,
		)
	}
	*r = AlonzoRedeemer(decoded)
	return nil
}

// AlonzoRedeemers wraps a slice of redeemers with CBOR preservation
type AlonzoRedeemers struct {
	cbor.DecodeStoreCbor
	Redeemers []AlonzoRedeemer
}

func (r AlonzoRedeemers) MarshalJSON() ([]byte, error) {
	if r.Redeemers == nil {
		return []byte("[]"), nil
	}
	sorted := make([]AlonzoRedeemer, len(r.Redeemers))
	copy(sorted, r.Redeemers)
	slices.SortFunc(sorted, func(a, b AlonzoRedeemer) int {
		return common.CompareRedeemerKeys(
			common.RedeemerKey{Tag: a.Tag, Index: a.Index},
			common.RedeemerKey{Tag: b.Tag, Index: b.Index},
		)
	})
	return json.Marshal(sorted)
}

func (r *AlonzoRedeemers) UnmarshalJSON(raw []byte) error {
	r.SetCbor(nil)
	if err := json.Unmarshal(raw, &r.Redeemers); err != nil {
		return fmt.Errorf(
			"AlonzoRedeemers.UnmarshalJSON: decode CBOR array: %w",
			err,
		)
	}
	seen := make(map[common.RedeemerKey]struct{}, len(r.Redeemers))
	for _, entry := range r.Redeemers {
		key := common.RedeemerKey{Tag: entry.Tag, Index: entry.Index}
		if _, exists := seen[key]; exists {
			return fmt.Errorf(
				"duplicate redeemer key: tag=%d index=%d",
				entry.Tag,
				entry.Index,
			)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func (r *AlonzoRedeemers) UnmarshalCBOR(cborData []byte) error {
	r.SetCbor(cborData)
	_, err := cbor.Decode(cborData, &r.Redeemers)
	if err != nil {
		err = fmt.Errorf("AlonzoRedeemers.UnmarshalCBOR: cbor decode: %w", err)
	}
	return err
}

func (r AlonzoRedeemers) MarshalCBOR() ([]byte, error) {
	return cbor.Encode(r.Redeemers)
}

// Iter projects the list-form encoding into the map held by cardano-ledger.
// Duplicate keys therefore resolve to their last value and are yielded once.
func (r AlonzoRedeemers) Iter() iter.Seq2[common.RedeemerKey, common.RedeemerValue] {
	return func(yield func(common.RedeemerKey, common.RedeemerValue) bool) {
		byKey := make(
			map[common.RedeemerKey]common.RedeemerValue,
			len(r.Redeemers),
		)
		for _, redeemer := range r.Redeemers {
			key := common.RedeemerKey{
				Tag:   redeemer.Tag,
				Index: redeemer.Index,
			}
			byKey[key] = common.RedeemerValue{
				Data:    redeemer.Data,
				ExUnits: redeemer.ExUnits,
			}
		}
		keys := make([]common.RedeemerKey, 0, len(byKey))
		for key := range byKey {
			keys = append(keys, key)
		}
		slices.SortFunc(keys, common.CompareRedeemerKeys)
		for _, key := range keys {
			if !yield(key, byKey[key]) {
				return
			}
		}
	}
}

func (r AlonzoRedeemers) Indexes(tag common.RedeemerTag) []uint {
	ret := []uint{}
	for _, redeemer := range r.Redeemers {
		if redeemer.Tag == tag {
			ret = append(ret, uint(redeemer.Index))
		}
	}
	return ret
}

func (r AlonzoRedeemers) Value(
	index uint,
	tag common.RedeemerTag,
) common.RedeemerValue {
	// Walk backward so duplicate keys resolve like Map.fromList: last wins.
	for i := len(r.Redeemers) - 1; i >= 0; i-- {
		redeemer := r.Redeemers[i]
		if redeemer.Tag == tag && uint(redeemer.Index) == index {
			return common.RedeemerValue{
				Data:    redeemer.Data,
				ExUnits: redeemer.ExUnits,
			}
		}
	}
	return common.RedeemerValue{}
}

// PlutusDataList wraps a slice of datums with CBOR preservation
// This is necessary for accurate script data hash computation
type PlutusDataList struct {
	cbor.DecodeStoreCbor
	Items []common.Datum
}

func (p *PlutusDataList) UnmarshalCBOR(cborData []byte) error {
	p.SetCbor(cborData)
	_, err := cbor.Decode(cborData, &p.Items)
	if err != nil {
		err = fmt.Errorf("PlutusDataList.UnmarshalCBOR: cbor decode: %w", err)
	}
	return err
}

func (p PlutusDataList) MarshalCBOR() ([]byte, error) {
	return cbor.Encode(p.Items)
}

func (p PlutusDataList) MarshalJSON() ([]byte, error) {
	if p.Items == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(p.Items)
}

func (p *PlutusDataList) UnmarshalJSON(raw []byte) error {
	p.SetCbor(nil)
	return json.Unmarshal(raw, &p.Items)
}

type AlonzoTransactionWitnessSet struct {
	cbor.DecodeStoreCbor
	VkeyWitnesses      []common.VkeyWitness      `cbor:"0,keyasint,omitempty"`
	WsNativeScripts    []common.NativeScript     `cbor:"1,keyasint,omitempty"`
	BootstrapWitnesses []common.BootstrapWitness `cbor:"2,keyasint,omitempty"`
	WsPlutusV1Scripts  []common.PlutusV1Script   `cbor:"3,keyasint,omitempty"`
	WsPlutusData       PlutusDataList            `cbor:"4,keyasint,omitempty"`
	WsRedeemers        AlonzoRedeemers           `cbor:"5,keyasint,omitempty"`
}

func (w *AlonzoTransactionWitnessSet) UnmarshalCBOR(cborData []byte) error {
	type tAlonzoTransactionWitnessSet AlonzoTransactionWitnessSet
	var tmp tAlonzoTransactionWitnessSet
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionWitnessSet.UnmarshalCBOR: decode tAlonzoTransactionWitnessSet: %w",
			err,
		)
	}
	if err := common.ValidatePreConwaySetTags(cborData, 0, 1, 2, 3, 4, 5); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionWitnessSet.UnmarshalCBOR: common validate pre conway set tags: %w",
			err,
		)
	}
	if err := common.ValidateNativeScriptConstructors(tmp.WsNativeScripts, 5); err != nil {
		return fmt.Errorf(
			"AlonzoTransactionWitnessSet.UnmarshalCBOR: common validate native script constructors: %w",
			err,
		)
	}
	if err := common.ValidateRedeemerTagLimit(
		tmp.WsRedeemers,
		common.RedeemerTagReward,
	); err != nil {
		return fmt.Errorf("invalid Alonzo redeemers: %w", err)
	}
	*w = AlonzoTransactionWitnessSet(tmp)
	w.SetCbor(cborData)
	return nil
}

func (w AlonzoTransactionWitnessSet) Vkey() []common.VkeyWitness {
	return w.VkeyWitnesses
}

func (w AlonzoTransactionWitnessSet) Bootstrap() []common.BootstrapWitness {
	return w.BootstrapWitnesses
}

func (w AlonzoTransactionWitnessSet) NativeScripts() []common.NativeScript {
	return w.WsNativeScripts
}

func (w AlonzoTransactionWitnessSet) PlutusV1Scripts() []common.PlutusV1Script {
	return w.WsPlutusV1Scripts
}

func (w AlonzoTransactionWitnessSet) PlutusV2Scripts() []common.PlutusV2Script {
	// No plutus v2 scripts in Alonzo
	return nil
}

func (w AlonzoTransactionWitnessSet) PlutusV3Scripts() []common.PlutusV3Script {
	// No plutus v3 scripts in Alonzo
	return nil
}

func (w AlonzoTransactionWitnessSet) PlutusData() []common.Datum {
	return w.WsPlutusData.Items
}

func (w AlonzoTransactionWitnessSet) Redeemers() common.TransactionWitnessRedeemers {
	return w.WsRedeemers
}

type AlonzoTransaction struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	Body       AlonzoTransactionBody
	WitnessSet AlonzoTransactionWitnessSet
	TxIsValid  bool
	TxMetadata common.TransactionMetadatum
	auxData    common.AuxiliaryData
}

func (t *AlonzoTransaction) UnmarshalCBOR(cborData []byte) error {
	// Reset cached/derived fields to avoid stale state on receiver reuse
	t.TxMetadata = nil
	t.auxData = nil

	envelope, err := transactionwire.DecodeAlonzoFamilyEnvelope(cborData)
	if err != nil {
		return fmt.Errorf(
			"AlonzoTransaction.UnmarshalCBOR: transactionwire decode alonzo family envelope: %w",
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
			"AlonzoTransaction.UnmarshalCBOR: decode transactionwire.AlonzoFamilyEnvelope: %w",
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
			common.AuxiliaryDataEraAlonzo,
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

func (t AlonzoTransaction) Metadata() common.TransactionMetadatum {
	return t.TxMetadata
}

func (t AlonzoTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (AlonzoTransaction) Type() int {
	return TxTypeAlonzo
}

func (t AlonzoTransaction) Hash() common.Blake2b256 {
	return t.Id()
}

func (t AlonzoTransaction) Id() common.Blake2b256 {
	return t.Body.Id()
}

// LeiosHash returns the Blake2b-256 hash of the transaction's CBOR. The value
// is recomputed on every call: it is not memoized on the transaction, because
// era transaction types are copied by value and an in-struct cache cannot be
// populated safely from a shared receiver.
func (t AlonzoTransaction) LeiosHash() common.Blake2b256 {
	return common.Blake2b256Hash(t.Cbor())
}

func (t AlonzoTransaction) Inputs() []common.TransactionInput {
	return t.Body.Inputs()
}

func (t AlonzoTransaction) Outputs() []common.TransactionOutput {
	return t.Body.Outputs()
}

func (t AlonzoTransaction) Fee() *big.Int {
	return t.Body.Fee()
}

func (t AlonzoTransaction) TTL() uint64 {
	return t.Body.TTL()
}

func (t AlonzoTransaction) ValidityIntervalUpperBound() (uint64, bool) {
	return t.Body.ValidityIntervalUpperBound()
}

func (t AlonzoTransaction) ValidityIntervalLowerBound() (uint64, bool) {
	return t.Body.ValidityIntervalLowerBound()
}

func (t AlonzoTransaction) ValidityIntervalStart() uint64 {
	return t.Body.ValidityIntervalStart()
}

func (t AlonzoTransaction) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return t.Body.ProtocolParameterUpdates()
}

func (t AlonzoTransaction) ReferenceInputs() []common.TransactionInput {
	return t.Body.ReferenceInputs()
}

func (t AlonzoTransaction) Collateral() []common.TransactionInput {
	return t.Body.Collateral()
}

func (t AlonzoTransaction) CollateralReturn() common.TransactionOutput {
	return t.Body.CollateralReturn()
}

func (t AlonzoTransaction) TotalCollateral() *big.Int {
	return t.Body.TotalCollateral()
}

func (t AlonzoTransaction) Certificates() []common.Certificate {
	return t.Body.Certificates()
}

func (t AlonzoTransaction) Withdrawals() map[*common.Address]*big.Int {
	return t.Body.Withdrawals()
}

func (t AlonzoTransaction) AuxDataHash() *common.Blake2b256 {
	return t.Body.AuxDataHash()
}

func (t AlonzoTransaction) RequiredSigners() []common.Blake2b224 {
	return t.Body.RequiredSigners()
}

func (t AlonzoTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return t.Body.AssetMint()
}

func (t AlonzoTransaction) ScriptDataHash() *common.Blake2b256 {
	return t.Body.ScriptDataHash()
}

func (t AlonzoTransaction) VotingProcedures() common.VotingProcedures {
	return t.Body.VotingProcedures()
}

func (t AlonzoTransaction) ProposalProcedures() []common.ProposalProcedure {
	return t.Body.ProposalProcedures()
}

func (t AlonzoTransaction) CurrentTreasuryValue() *big.Int {
	return t.Body.CurrentTreasuryValue()
}

func (t AlonzoTransaction) Donation() *big.Int {
	return t.Body.Donation()
}

func (t AlonzoTransaction) IsValid() bool {
	return t.TxIsValid
}

func (t AlonzoTransaction) Consumed() []common.TransactionInput {
	if t.IsValid() {
		return t.Inputs()
	} else {
		return t.Collateral()
	}
}

func (t AlonzoTransaction) Produced() []common.Utxo {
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
		// No collateral return in Alonzo
		return []common.Utxo{}
	}
}

func (t AlonzoTransaction) Witnesses() common.TransactionWitnessSet {
	return t.WitnessSet
}

func (t *AlonzoTransaction) MarshalCBOR() ([]byte, error) {
	// If we have stored CBOR (from decode), return it to preserve metadata bytes
	cborData := t.DecodeStoreCbor.Cbor()
	if len(cborData) > 0 {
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

func (t AlonzoTransaction) Cbor() []byte {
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

func (t AlonzoTransaction) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpcV1Alpha(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Alonzo transaction: %w", err)
	}
	return tx, nil
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (t AlonzoTransaction) Utxorpc() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpc(t)
	if err != nil {
		return nil, fmt.Errorf("failed to convert Alonzo transaction: %w", err)
	}
	return tx, nil
}

func NewAlonzoBlockFromCbor(
	data []byte,
	config ...common.VerifyConfig,
) (*AlonzoBlock, error) {
	var cfg common.VerifyConfig
	if len(config) > 0 {
		cfg = config[0]
	}
	// Default: validation enabled (SkipBodyHashValidation = false)

	var alonzoBlock AlonzoBlock
	if _, err := cbor.DecodeExact(data, &alonzoBlock); err != nil {
		return nil, fmt.Errorf("decode Alonzo block error: %w", err)
	}

	// Validate body hash during parsing if not skipped
	if !cfg.SkipBodyHashValidation {
		if alonzoBlock.BlockHeader == nil {
			return nil, errors.New("alonzo block header is nil")
		}
		if err := common.ValidateBlockBodyHash(
			data,
			alonzoBlock.BlockHeader.BlockBodyHash(),
			EraNameAlonzo,
			5, // Alonzo has 5 elements: header, txs, witnesses, aux, invalid
		); err != nil {
			return nil, fmt.Errorf(
				"NewAlonzoBlockFromCbor: common validate block body hash: %w",
				err,
			)
		}
	}

	return &alonzoBlock, nil
}

func NewAlonzoBlockHeaderFromCbor(data []byte) (*AlonzoBlockHeader, error) {
	var alonzoBlockHeader AlonzoBlockHeader
	if _, err := cbor.DecodeExact(data, &alonzoBlockHeader); err != nil {
		return nil, fmt.Errorf("decode Alonzo block header error: %w", err)
	}
	return &alonzoBlockHeader, nil
}

func NewAlonzoTransactionBodyFromCbor(
	data []byte,
) (*AlonzoTransactionBody, error) {
	var alonzoTx AlonzoTransactionBody
	if _, err := cbor.DecodeExact(data, &alonzoTx); err != nil {
		return nil, fmt.Errorf("decode Alonzo transaction body error: %w", err)
	}
	return &alonzoTx, nil
}

func NewAlonzoTransactionFromCbor(data []byte) (*AlonzoTransaction, error) {
	var alonzoTx AlonzoTransaction
	if _, err := cbor.DecodeExact(data, &alonzoTx); err != nil {
		return nil, fmt.Errorf("decode Alonzo transaction error: %w", err)
	}
	return &alonzoTx, nil
}

func NewAlonzoTransactionOutputFromCbor(
	data []byte,
) (*AlonzoTransactionOutput, error) {
	var alonzoTxOutput AlonzoTransactionOutput
	if _, err := cbor.DecodeExact(data, &alonzoTxOutput); err != nil {
		return nil, fmt.Errorf(
			"decode Alonzo transaction output error: %w",
			err,
		)
	}
	return &alonzoTxOutput, nil
}
