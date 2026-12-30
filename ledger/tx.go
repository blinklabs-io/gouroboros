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

package ledger

import (
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	dijkstraera "github.com/blinklabs-io/gouroboros/ledger/dijkstra"
)

// Compatibility aliases
type (
	Transaction       = common.Transaction
	TransactionBody   = common.TransactionBody
	TransactionInput  = common.TransactionInput
	TransactionOutput = common.TransactionOutput
	Utxo              = common.Utxo
)

func NewTransactionFromCbor(txType uint, data []byte) (Transaction, error) {
	switch txType {
	case TxTypeByron:
		return NewByronTransactionFromCbor(data)
	case TxTypeShelley:
		return NewShelleyTransactionFromCbor(data)
	case TxTypeAllegra:
		return NewAllegraTransactionFromCbor(data)
	case TxTypeMary:
		return NewMaryTransactionFromCbor(data)
	case TxTypeAlonzo:
		return NewAlonzoTransactionFromCbor(data)
	case TxTypeBabbage:
		return NewBabbageTransactionFromCbor(data)
	case TxTypeConway:
		return NewConwayTransactionFromCbor(data)
	case TxTypeDijkstra:
		return NewDijkstraTransactionFromCbor(data)
	}
	return nil, fmt.Errorf("unknown transaction type: %d", txType)
}

func NewTransactionBodyFromCbor(
	txType uint,
	data []byte,
) (TransactionBody, error) {
	switch txType {
	case TxTypeByron:
		return nil, errors.New("no body for Byron transactions")
	case TxTypeShelley:
		return NewShelleyTransactionBodyFromCbor(data)
	case TxTypeAllegra:
		return NewAllegraTransactionBodyFromCbor(data)
	case TxTypeMary:
		return NewMaryTransactionBodyFromCbor(data)
	case TxTypeAlonzo:
		return NewAlonzoTransactionBodyFromCbor(data)
	case TxTypeBabbage:
		return NewBabbageTransactionBodyFromCbor(data)
	case TxTypeConway:
		return NewConwayTransactionBodyFromCbor(data)
	case TxTypeDijkstra:
		return NewDijkstraTransactionBodyFromCbor(data)
	}
	return nil, fmt.Errorf("unknown transaction type: %d", txType)
}

// NewTransactionOutputFromCbor attempts to parse the provided arbitrary CBOR data as a transaction output from
// each of the eras, returning the first one that we can successfully decode
func NewTransactionOutputFromCbor(data []byte) (TransactionOutput, error) {
	if len(data) == 0 {
		return nil, errors.New("unknown transaction output type")
	}
	// Check CBOR major type: 4 = array (Byron, Shelley, Mary, Alonzo), 5 = map (Babbage+)
	majorType := data[0] >> 5
	switch majorType {
	case 4:
		// Try array-encoded outputs: Byron, Shelley, Mary, Alonzo
		if txOut, err := NewByronTransactionOutputFromCbor(data); err == nil {
			return txOut, nil
		}
		if txOut, err := NewShelleyTransactionOutputFromCbor(data); err == nil {
			return txOut, nil
		}
		if txOut, err := NewMaryTransactionOutputFromCbor(data); err == nil {
			return txOut, nil
		}
		if txOut, err := NewAlonzoTransactionOutputFromCbor(data); err == nil {
			return txOut, nil
		}
	case 5:
		// Try map-encoded outputs: Babbage+
		if txOut, err := NewBabbageTransactionOutputFromCbor(data); err == nil {
			return txOut, nil
		}
	}
	return nil, errors.New("unknown transaction output type")
}

// DetermineTransactionType infers an era from standalone transaction CBOR.
// This is for mempool and submission paths where block type IDs are absent;
// chain-sync block decoding uses explicit type IDs instead of this heuristic.
func DetermineTransactionType(data []byte) (uint, error) {
	if len(data) == 0 {
		return 0, errors.New("unknown transaction type")
	}
	// Dijkstra detection is intentionally heuristic. Fields 23, 25, and
	// 26 are currently Dijkstra-only transaction body keys. Field 14 identifies
	// Dijkstra only when it carries credential guards. Key-hash guards are
	// indistinguishable from Alonzo-family required_signers without era context,
	// even in a 3-component envelope, so they follow the explicit Conway
	// preference below.
	var dijkstraDecoded bool
	var dijkstraCandidate bool
	var dijkstraTxArray []cbor.RawMessage
	var dijkstraTxBody map[uint]cbor.RawMessage
	var componentsErr error
	// decodeComponents scans the transaction array once; the indefinite-length
	// check and Dijkstra detection share the result.
	decodeComponents := func() {
		if dijkstraDecoded {
			return
		}
		candidate, txArray, txBody, err := looksLikeDijkstraTransaction(data)
		dijkstraCandidate = candidate && err == nil
		dijkstraTxArray = txArray
		dijkstraTxBody = txBody
		componentsErr = err
		dijkstraDecoded = true
	}
	tryDijkstra := func(requireCandidate bool) bool {
		decodeComponents()
		if componentsErr != nil || (requireCandidate && !dijkstraCandidate) {
			return false
		}
		_, err := dijkstraera.NewDijkstraTransactionFromCborComponents(
			data,
			dijkstraTxArray,
		)
		return err == nil
	}
	// Fast path: check first byte to distinguish Byron from post-Shelley eras
	firstByte := data[0]
	if firstByte>>5 == 4 && firstByte != 0x82 && firstByte != 0x83 &&
		firstByte != 0x84 {
		// An indefinite-length outer array, or a definite one with a wider
		// length header, is a valid encoding of the same 3- or 4-element
		// transaction, so classify it by component count.
		decodeComponents()
		if componentsErr == nil {
			// decodeTxComponents only accepts 3 or 4 components.
			if len(dijkstraTxArray) == 3 {
				firstByte = 0x83
			} else {
				firstByte = 0x84
			}
		}
	}
	switch firstByte {
	case 0x82: // Byron signed transactions (TxAux) are 2-element arrays (body, witnesses)
		if _, err := NewByronTransactionFromCbor(data); err == nil {
			return TxTypeByron, nil
		}
	case 0x83:
		// Shelley through Conway may use three elements when IsValid is
		// omitted.
		if tryDijkstra(true) {
			return TxTypeDijkstra, nil
		}
		if _, err := NewShelleyTransactionFromCbor(data); err == nil {
			return TxTypeShelley, nil
		}
		if _, err := NewAllegraTransactionFromCbor(data); err == nil {
			return TxTypeAllegra, nil
		}
		if _, err := NewMaryTransactionFromCbor(data); err == nil {
			return TxTypeMary, nil
		}
		if rawGuards, ok := dijkstraTxBody[14]; ok &&
			classifyDijkstraGuards(rawGuards) == dijkstraGuardsKeyHashes {
			// This encoding is byte-for-byte valid as both required_signers
			// and Dijkstra key-hash guards. Prefer Conway deterministically.
			if _, err := NewConwayTransactionFromCbor(data); err == nil {
				return TxTypeConway, nil
			}
		}
		if _, err := NewAlonzoTransactionFromCbor(data); err == nil {
			return TxTypeAlonzo, nil
		}
		if _, err := NewBabbageTransactionFromCbor(data); err == nil {
			return TxTypeBabbage, nil
		}
		if _, err := NewConwayTransactionFromCbor(data); err == nil {
			return TxTypeConway, nil
		}
	case 0x84: // Alonzo+ transactions are 4-element arrays
		if tryDijkstra(true) {
			return TxTypeDijkstra, nil
		}
		// Try most recent eras first for better performance
		if _, err := NewConwayTransactionFromCbor(data); err == nil {
			return TxTypeConway, nil
		}
		if _, err := NewBabbageTransactionFromCbor(data); err == nil {
			return TxTypeBabbage, nil
		}
		if _, err := NewAlonzoTransactionFromCbor(data); err == nil {
			return TxTypeAlonzo, nil
		}
	}

	// Fallback: a transaction that no earlier decoder accepts is Dijkstra when
	// the Dijkstra decoder accepts it, with or without Dijkstra-only body
	// fields. A PlutusV4 witness, for example, is unknown to Conway. Running
	// this only after every earlier decoder failed keeps the earlier-era
	// precedence above for encodings valid in more than one era.
	if tryDijkstra(false) {
		return TxTypeDijkstra, nil
	}

	return 0, errors.New("unknown transaction type")
}

func decodeTxComponents(
	data []byte,
) ([]cbor.RawMessage, map[uint]cbor.RawMessage, error) {
	componentCount, headerSize, indefinite := cbor.ArrayInfo(data)
	if componentCount < 0 {
		return nil, nil, errors.New("invalid transaction array header")
	}
	if !indefinite && componentCount != 3 && componentCount != 4 {
		return nil, nil, fmt.Errorf(
			"invalid transaction component count %d",
			componentCount,
		)
	}

	decoder, err := cbor.NewStreamDecoder(data)
	if err != nil {
		return nil, nil, fmt.Errorf(
			"decodeTxComponents: cbor new stream decoder: %w",
			err,
		)
	}
	if err := decoder.Advance(int(headerSize)); err != nil {
		return nil, nil, fmt.Errorf(
			"decodeTxComponents: advance stream decoder: %w",
			err,
		)
	}
	capacity := componentCount
	if indefinite {
		capacity = 4
	}
	txArray := make([]cbor.RawMessage, 0, capacity)
	for indefinite || len(txArray) < componentCount {
		position := decoder.Position()
		if position >= len(data) {
			return nil, nil, errors.New("unterminated transaction array")
		}
		if indefinite && data[position] == 0xff {
			if err := decoder.Advance(1); err != nil {
				return nil, nil, fmt.Errorf(
					"decodeTxComponents: advance stream decoder: %w",
					err,
				)
			}
			break
		}
		if len(txArray) == 4 {
			return nil, nil, errors.New(
				"invalid transaction component count: more than 4",
			)
		}
		offset, length, err := decoder.Skip()
		if err != nil {
			return nil, nil, fmt.Errorf(
				"decodeTxComponents: skip stream decoder: %w",
				err,
			)
		}
		txArray = append(
			txArray,
			cbor.RawMessage(data[offset:offset+length]),
		)
	}
	if len(txArray) != 3 && len(txArray) != 4 {
		return nil, nil, fmt.Errorf(
			"invalid transaction component count %d",
			len(txArray),
		)
	}
	if decoder.Position() != len(data) {
		return nil, nil, errors.New("unexpected trailing CBOR data")
	}
	txBody, _, err := cbor.DecodeRawMap[uint](txArray[0])
	if err != nil {
		return nil, nil, err
	}
	return txArray, txBody, nil
}

// looksLikeDijkstraTransaction applies no transaction size limit. A limit here
// would not report an oversized Dijkstra transaction, it would drop the
// candidate and let DetermineTransactionType classify it as an earlier era or
// as unknown. max_tx_size is a protocol parameter enforced by the UTxO rule
// dijkstra.UtxoValidateMaxTxSizeUtxo.
func looksLikeDijkstraTransaction(
	data []byte,
) (bool, []cbor.RawMessage, map[uint]cbor.RawMessage, error) {
	txArray, txBody, err := decodeTxComponents(data)
	if err != nil {
		return false, nil, nil, fmt.Errorf(
			"looksLikeDijkstraTransaction: decode tx components: %w",
			err,
		)
	}
	if rawGuards, ok := txBody[14]; ok &&
		classifyDijkstraGuards(rawGuards) == dijkstraGuardsCredentials {
		return true, txArray, txBody, nil
	}
	// This is a heuristic, not a proof of era. Fields 23, 25, and 26 are
	// currently used only by Dijkstra transactions and protocol parameters;
	// future eras reusing them can create false positives.
	for _, field := range []uint{23, 25, 26} {
		if _, ok := txBody[field]; ok {
			return true, txArray, txBody, nil
		}
	}
	return false, txArray, txBody, nil
}

type dijkstraGuardsShape uint8

const (
	dijkstraGuardsInvalid dijkstraGuardsShape = iota
	dijkstraGuardsKeyHashes
	dijkstraGuardsCredentials
)

func classifyDijkstraGuards(rawGuards cbor.RawMessage) dijkstraGuardsShape {
	var guards dijkstraera.DijkstraGuards
	if _, err := cbor.Decode(rawGuards, &guards); err != nil {
		return dijkstraGuardsInvalid
	}
	if len(guards.Credentials) > 0 {
		return dijkstraGuardsCredentials
	}
	if len(guards.KeyHashes) > 0 {
		return dijkstraGuardsKeyHashes
	}
	return dijkstraGuardsInvalid
}
