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

package dijkstra

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math/big"
	"slices"
	"strconv"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/peras"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

const (
	// kesSignatureSize is the size of the KES signature of a header.
	kesSignatureSize = 448

	// vrfOutputSize is the size of the VRF output in a Dijkstra header.
	vrfOutputSize = 64

	EraIdDijkstra   = 7
	EraNameDijkstra = "Dijkstra"

	// MinProtocolVersionDijkstra is the lowest protocol major version that
	// belongs to the Dijkstra era.
	MinProtocolVersionDijkstra = 12
	// MaxProtocolVersionDijkstra is the highest protocol major version that
	// belongs to the Dijkstra era.
	MaxProtocolVersionDijkstra = 13

	BlockTypeDijkstra = 8

	BlockHeaderTypeDijkstra = 7

	TxTypeDijkstra = 7
)

var EraDijkstra = common.Era{
	Id:   EraIdDijkstra,
	Name: EraNameDijkstra,
}

func init() {
	common.RegisterEra(EraDijkstra)
}

type DijkstraBlock struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	BlockHeader *DijkstraBlockHeader
	BlockBody   DijkstraBlockBody
}

func (b *DijkstraBlock) UnmarshalCBOR(cborData []byte) error {
	// A Dijkstra (prototype-2026w27) block is a 2-element array:
	//   block = [header, block_body]
	// This differs from the pre-Dijkstra segwit layout that spread the body's
	// components (tx bodies, witnesses, metadata, invalid txs) as additional
	// top-level array elements.
	var items []cbor.RawMessage
	if _, err := cbor.Decode(cborData, &items); err != nil {
		return fmt.Errorf(
			"DijkstraBlock.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(items) != 2 {
		return fmt.Errorf(
			"invalid Dijkstra block: expected 2 components, got %d",
			len(items),
		)
	}
	var header *DijkstraBlockHeader
	if _, err := cbor.Decode(items[0], &header); err != nil {
		return fmt.Errorf("decode Dijkstra block header: %w", err)
	}
	if header == nil {
		return errors.New("dijkstra block header is nil")
	}
	var body DijkstraBlockBody
	if _, err := cbor.Decode(items[1], &body); err != nil {
		return fmt.Errorf("decode Dijkstra block body: %w", err)
	}
	b.BlockHeader = header
	b.BlockBody = body
	b.SetCbor(cborData)
	return nil
}

func (b *DijkstraBlock) MarshalCBOR() ([]byte, error) {
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	return cbor.Encode([]any{b.BlockHeader, b.BlockBody})
}

func (*DijkstraBlock) Type() int {
	return BlockTypeDijkstra
}

func (b *DijkstraBlock) Hash() common.Blake2b256 {
	return b.BlockHeader.Hash()
}

// LegacyHash returns the full-header-CBOR identity used by earlier Leios
// prototype networks.
func (b *DijkstraBlock) LegacyHash() common.Blake2b256 {
	return b.BlockHeader.LegacyHash()
}

func (b *DijkstraBlock) Header() common.BlockHeader {
	return b.BlockHeader
}

func (b *DijkstraBlock) PrevHash() common.Blake2b256 {
	return b.BlockHeader.PrevHash()
}

func (b *DijkstraBlock) BlockNumber() uint64 {
	return b.BlockHeader.BlockNumber()
}

func (b *DijkstraBlock) SlotNumber() uint64 {
	return b.BlockHeader.SlotNumber()
}

func (b *DijkstraBlock) IssuerVkey() common.IssuerVkey {
	return b.BlockHeader.IssuerVkey()
}

func (b *DijkstraBlock) BlockBodySize() uint64 {
	return b.BlockHeader.BlockBodySize()
}

func (b *DijkstraBlock) Era() common.Era {
	return EraDijkstra
}

func (b *DijkstraBlock) Transactions() []common.Transaction {
	// Each transaction's IsValid() reflects the per-transaction validity flag;
	// legacy invalid-transaction indexes are converted to that flag at decode.
	ret := make([]common.Transaction, len(b.BlockBody.Transactions))
	for idx := range b.BlockBody.Transactions {
		ret[idx] = &b.BlockBody.Transactions[idx]
	}
	return ret
}

func (b *DijkstraBlock) UtxorpcV1Alpha() (*utxorpc.Block, error) {
	tmpTxs := b.Transactions()
	txs := make([]*utxorpc.Tx, 0, len(tmpTxs))
	for _, t := range tmpTxs {
		tx, err := common.ConvertTransactionToUtxorpcV1Alpha(t)
		if err != nil {
			return nil, fmt.Errorf(
				"DijkstraBlock.Utxorpc: transaction: %w",
				err,
			)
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
	return &utxorpc.Block{
		Body:   body,
		Header: header,
	}, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *DijkstraBlock) Utxorpc() (*utxorpc.Block, error) {
	return b.UtxorpcV1Alpha()
}

func (b *DijkstraBlock) BlockBodyHash() common.Blake2b256 {
	return b.Header().BlockBodyHash()
}

func (b *DijkstraBlock) CalculatedBlockBodyHash() common.Blake2b256 {
	return b.BlockBody.Hash()
}

// DijkstraLeiosCertificate is the in-body Leios certificate added in the
// ouroboros-leios prototype-2026w27 release (IntersectMBO/cardano-ledger #5872):
//
//	block_body = [..., leios_certificate : leios_certificate / nil, peras_certificate : peras_certificate / nil]
//	leios_certificate = [ signers : bytes .size (0 .. 8192) ; signer bitfield
//	                    , aggregated_signature : leios_signature ]
//	leios_signature = bytes .size 48
//
// It certifies the endorser block announced by an earlier ranking block; the
// ranking block whose header sets leios_certified carries it in its body. Per
// CIP-0164 a block that carries a Leios certificate carries no Dijkstra-era
// transactions.
type DijkstraLeiosCertificate struct {
	cbor.DecodeStoreCbor
	Signers             []byte
	AggregatedSignature []byte
}

func (c *DijkstraLeiosCertificate) UnmarshalCBOR(cborData []byte) error {
	if err := rejectIndefiniteByteStrings(cborData, nil); err != nil {
		return fmt.Errorf("decode Dijkstra Leios certificate: %w", err)
	}
	var items []cbor.RawMessage
	if _, err := cbor.Decode(cborData, &items); err != nil {
		return fmt.Errorf("decode Dijkstra Leios certificate: %w", err)
	}
	if len(items) != 2 {
		return fmt.Errorf(
			"dijkstra Leios certificate must have 2 fields, got %d",
			len(items),
		)
	}
	var signers []byte
	if _, err := cbor.Decode(items[0], &signers); err != nil {
		return fmt.Errorf(
			"decode Dijkstra Leios certificate signers: %w",
			err,
		)
	}
	if err := common.ValidateLeiosSignerBitfieldSize(signers); err != nil {
		return fmt.Errorf(
			"DijkstraLeiosCertificate.UnmarshalCBOR: common validate leios signer bitfield size: %w",
			err,
		)
	}
	var aggSig []byte
	if _, err := cbor.Decode(items[1], &aggSig); err != nil {
		return fmt.Errorf(
			"decode Dijkstra Leios certificate aggregated signature: %w",
			err,
		)
	}
	if len(aggSig) != common.LeiosBlsSignatureSize {
		return fmt.Errorf(
			"invalid Dijkstra Leios certificate aggregated signature length: expected %d, got %d",
			common.LeiosBlsSignatureSize,
			len(aggSig),
		)
	}
	c.Signers = signers
	c.AggregatedSignature = aggSig
	c.SetCbor(cborData)
	return nil
}

func (c DijkstraLeiosCertificate) MarshalCBOR() ([]byte, error) {
	if raw := c.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	return cbor.Encode([]any{c.Signers, c.AggregatedSignature})
}

// Validate checks the certificate fields whose constraints depend on the
// configured Leios committee size. CBOR decoding separately enforces the
// maximum signer-bitfield size and signature width.
func (c *DijkstraLeiosCertificate) Validate(committeeSize uint64) error {
	if c == nil {
		return errors.New("dijkstra Leios certificate is nil")
	}
	if err := common.ValidateLeiosSignature(
		"DijkstraLeiosCertificate: AggregatedSignature",
		c.AggregatedSignature,
	); err != nil {
		return fmt.Errorf(
			"DijkstraLeiosCertificate.Validate: common validate leios signature: %w",
			err,
		)
	}
	return common.ValidateLeiosSignerBitfield(c.Signers, committeeSize)
}

// DijkstraBlockBody is the Dijkstra block body. Per the pinned
// cardano-ledger Dijkstra CDDL it is a 3-element array:
//
//	block_body =
//	  [ transactions         : [* block_transaction]
//	  , leios_certificate     : leios_certificate / nil
//	  , peras_certificate     : peras_certificate / nil ]
//
// Unlike pre-Dijkstra eras, transactions are stored inline (each a full
// [transaction_body, transaction_witness_set, auxiliary_data/nil] array) rather
// than as parallel tx-body / witness-set / metadata segments. Block
// transactions carry their validity flag as the final array element.
type DijkstraBlockBody struct {
	cbor.DecodeStoreCbor
	// InvalidTransactions is retained for source compatibility with the
	// earlier prototype and is not serialized in Dijkstra.
	InvalidTransactions []uint
	Transactions        []DijkstraTransaction
	LeiosCertificate    *DijkstraLeiosCertificate
	// PerasCertificate is the block_body peras_certificate field, which the
	// Dijkstra CDDL defines as an opaque byte string (peras_certificate =
	// bytes; peras_certificate / nil). It is nil when the field is CBOR null.
	PerasCertificate []byte
}

// DecodePerasCertificate decodes the peras_certificate field as a Peras V1
// certificate. It returns nil without error when the field is null. The
// field itself stays opaque bytes so that the block body round-trips
// unchanged whatever it holds.
func (b DijkstraBlockBody) DecodePerasCertificate() (*peras.Certificate, error) {
	if b.PerasCertificate == nil {
		return nil, nil
	}
	return peras.DecodeCertificate(b.PerasCertificate)
}

// maxDijkstraBlockTransactions is the CDDL bound on block_body transactions
// (`[0*65535 block_transaction]`).
const maxDijkstraBlockTransactions = 65535

// decodeDijkstraBlockTransactions decodes a definite- or indefinite-length
// transaction array one entry at a time. Each entry can be a single byte, so
// the declared count must not size any per-entry allocation before the
// entries decode.
func decodeDijkstraBlockTransactions(
	raw []byte,
) ([]DijkstraTransaction, error) {
	count, headerSize, indefinite := cbor.ArrayInfo(raw)
	if count < 0 {
		return nil, errors.New("decode Dijkstra transactions: not an array")
	}
	if !indefinite && count > maxDijkstraBlockTransactions {
		return nil, dijkstraBlockTransactionCountError(count)
	}
	entries := raw[headerSize:]
	dec, err := cbor.NewImmutableCursor(entries)
	if err != nil {
		return nil, fmt.Errorf("decode Dijkstra transactions: %w", err)
	}
	// Small arrays avoid chunk slack. Indefinite arrays have no declared
	// count to show that chunk storage will pay off.
	chunked := !indefinite && count > 16
	decoded := make([]*DijkstraTransaction, 0)
	var chunks [][]DijkstraTransaction
	decodedCount := 0
	for idx := 0; indefinite || idx < count; idx++ {
		if indefinite {
			pos := dec.Position()
			if pos >= len(entries) {
				return nil, errors.New(
					"decode Dijkstra transactions: missing break",
				)
			}
			if entries[pos] == 0xff {
				break
			}
			if idx >= maxDijkstraBlockTransactions {
				return nil, dijkstraBlockTransactionCountError(idx + 1)
			}
		}
		start, length, err := dec.Skip()
		if err != nil {
			return nil, fmt.Errorf(
				"decode Dijkstra transaction %d: %w",
				idx,
				err,
			)
		}
		if !chunked {
			tx, err := newDijkstraBlockTransactionFromCbor(
				entries[start : start+length],
			)
			if err != nil {
				return nil, fmt.Errorf(
					"decode Dijkstra transaction %d: %w",
					idx,
					err,
				)
			}
			if tx == nil {
				return nil, fmt.Errorf(
					"decode Dijkstra transaction %d: constructor returned nil",
					idx,
				)
			}
			decoded = append(decoded, tx)
			continue
		}
		if len(chunks) == 0 ||
			len(chunks[len(chunks)-1]) == cap(chunks[len(chunks)-1]) {
			chunkSize := 1
			if len(chunks) > 0 {
				chunkSize = min(2*cap(chunks[len(chunks)-1]), 32)
			}
			// Never reserve past the declared count; growth still follows
			// decoded entries, not the declared count.
			chunkSize = min(chunkSize, count-decodedCount)
			chunks = append(chunks, make([]DijkstraTransaction, 0, chunkSize))
		}
		chunk := &chunks[len(chunks)-1]
		*chunk = append(*chunk, DijkstraTransaction{})
		if err := decodeDijkstraBlockTransactionInto(
			entries[start:start+length], &(*chunk)[len(*chunk)-1],
		); err != nil {
			return nil, fmt.Errorf(
				"decode Dijkstra transaction %d: %w",
				idx,
				err,
			)
		}
		decodedCount++
	}
	txs := make([]DijkstraTransaction, len(decoded)+decodedCount)
	idx := 0
	for _, tx := range decoded {
		txs[idx] = *tx
		idx++
	}
	for _, chunk := range chunks {
		idx += copy(txs[idx:], chunk)
	}
	return txs, nil
}

func dijkstraBlockTransactionCountError(count int) error {
	return fmt.Errorf(
		"decode Dijkstra transactions: count %d exceeds %d: %w",
		count,
		maxDijkstraBlockTransactions,
		common.ErrDecodeBoundExceeded,
	)
}

// Expected-size arrays can be decoded from borrowed views. Other forms use
// the regular decoder to retain its error behavior.
func decodeDijkstraBlockArrayViews(
	data []byte,
	expected int,
	exact bool,
) ([4][]byte, int, error) {
	var views [4][]byte
	count, headerSize, indefinite := cbor.ArrayInfo(data)
	if data != nil && (count == expected || indefinite) {
		cursor, err := cbor.NewImmutableArrayItemCursor(data[headerSize:])
		if err == nil {
			i := 0
			for ; i < expected; i++ {
				if indefinite &&
					cursor.Position() < len(data)-int(headerSize) &&
					data[int(headerSize)+cursor.Position()] == 0xff {
					break
				}
				_, views[i], err = cursor.DecodeRawView()
				if err != nil {
					break
				}
			}
			if err == nil && i == expected {
				position := cursor.Position()
				complete := !indefinite && position == len(data)-int(headerSize)
				if indefinite {
					complete = position+1 == len(data)-int(headerSize) &&
						data[int(headerSize)+position] == 0xff
				}
				if complete {
					return views, expected, nil
				}
			}
		}
	}
	var items []cbor.RawMessage
	consumed, err := cbor.Decode(data, &items)
	if err != nil {
		return views, 0, err
	}
	if exact && consumed != len(data) {
		return views, 0, fmt.Errorf(
			"unexpected trailing CBOR data: %d bytes",
			len(data)-consumed,
		)
	}
	if len(items) == expected {
		for i := range items {
			views[i] = items[i]
		}
	}
	return views, len(items), nil
}

func (b *DijkstraBlockBody) UnmarshalCBOR(cborData []byte) error {
	items, itemCount, err := decodeDijkstraBlockArrayViews(cborData, 3, false)
	if err != nil {
		return fmt.Errorf(
			"DijkstraBlockBody.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if itemCount != 3 {
		return fmt.Errorf(
			"invalid Dijkstra block body: expected 3 components, got %d",
			itemCount,
		)
	}
	// items[0]: transactions [* block_transaction]
	txs, err := decodeDijkstraBlockTransactions(items[0])
	if err != nil {
		return fmt.Errorf(
			"DijkstraBlockBody.UnmarshalCBOR: decode dijkstra block transactions: %w",
			err,
		)
	}
	// items[1]: leios_certificate.
	leiosCert, err := decodeDijkstraLeiosCertificate(items[1])
	if err != nil {
		return fmt.Errorf(
			"DijkstraBlockBody.UnmarshalCBOR: decode dijkstra leios certificate: %w",
			err,
		)
	}
	// items[2]: peras_certificate.
	perasCert, err := decodeDijkstraPerasCertificate(items[2])
	if err != nil {
		return fmt.Errorf(
			"DijkstraBlockBody.UnmarshalCBOR: decode dijkstra peras certificate: %w",
			err,
		)
	}
	b.Transactions = txs
	b.InvalidTransactions = nil
	b.LeiosCertificate = leiosCert
	b.PerasCertificate = perasCert
	b.SetCbor(cborData)
	return nil
}

func (b DijkstraBlockBody) MarshalCBOR() ([]byte, error) {
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	txs := b.Transactions
	if txs == nil {
		txs = []DijkstraTransaction{}
	}
	var leiosField any
	if b.LeiosCertificate != nil {
		leiosField = b.LeiosCertificate
	}
	var perasField any
	if b.PerasCertificate != nil {
		perasField = b.PerasCertificate
	}
	if len(txs) > maxDijkstraBlockTransactions {
		return nil, fmt.Errorf(
			"encode Dijkstra transactions: count %d exceeds %d",
			len(txs),
			maxDijkstraBlockTransactions,
		)
	}
	rawTxs := make([]cbor.RawMessage, len(txs))
	invalid := make(map[uint]struct{}, len(b.InvalidTransactions))
	for _, idx := range b.InvalidTransactions {
		invalid[idx] = struct{}{}
	}
	for idx := range txs {
		tx := txs[idx]
		if _, ok := invalid[uint(idx)]; ok {
			tx.TxIsValid = false
			tx.SetCbor(nil)
		}
		data, err := marshalDijkstraBlockTransaction(&tx)
		if err != nil {
			return nil, fmt.Errorf(
				"encode Dijkstra transaction %d: %w",
				idx,
				err,
			)
		}
		rawTxs[idx] = data
	}
	return cbor.Encode([]any{rawTxs, leiosField, perasField})
}

// Hash computes the Dijkstra block body hash. The prototype-2026w27 node stores
// blake2b256 over the block_body CBOR itself (verified against live blocks on
// network magic 164), replacing the pre-Dijkstra segwit hash-of-concatenated-
// segment-hashes.
func (b DijkstraBlockBody) Hash() common.Blake2b256 {
	cborData, err := b.MarshalCBOR()
	if err != nil {
		panic("CBOR encoding that should never fail has failed: " + err.Error())
	}
	return common.Blake2b256Hash(cborData)
}

func marshalDijkstraBlockTransaction(t *DijkstraTransaction) ([]byte, error) {
	if raw := t.DecodeStoreCbor.Cbor(); len(raw) > 0 {
		var fields []cbor.RawMessage
		if _, err := cbor.Decode(raw, &fields); err == nil && len(fields) == 4 {
			if _, err := cbor.DecodeBool(fields[3]); err == nil {
				return raw, nil
			}
			if _, err := cbor.DecodeBool(fields[2]); err == nil {
				return cbor.Encode([]cbor.RawMessage{
					fields[0],
					fields[1],
					fields[3],
					fields[2],
				})
			}
			return raw, nil
		}
	}
	var aux any
	if t.auxData != nil && len(t.auxData.Cbor()) > 0 {
		aux = cbor.RawMessage(t.auxData.Cbor())
	} else if t.TxMetadata != nil {
		aux = cbor.RawMessage(t.TxMetadata.Cbor())
	}
	return cbor.Encode([]any{t.Body, t.WitnessSet, aux, t.TxIsValid})
}

func decodeDijkstraLeiosCertificate(
	raw cbor.RawMessage,
) (*DijkstraLeiosCertificate, error) {
	if isCborNull(raw) {
		return nil, nil
	}
	var cert DijkstraLeiosCertificate
	if _, err := cbor.Decode(raw, &cert); err != nil {
		return nil, fmt.Errorf("decode Dijkstra Leios certificate: %w", err)
	}
	return &cert, nil
}

// decodeDijkstraPerasCertificate decodes the block_body peras_certificate
// field. The Dijkstra CDDL defines it as an opaque byte string
// (peras_certificate = bytes; peras_certificate / nil), so a null field
// returns nil and any present value is returned as its raw bytes.
func decodeDijkstraPerasCertificate(
	raw cbor.RawMessage,
) ([]byte, error) {
	if isCborNull(raw) {
		return nil, nil
	}
	if err := rejectIndefiniteByteStrings(raw, nil); err != nil {
		return nil, fmt.Errorf("decode Dijkstra Peras certificate: %w", err)
	}
	var cert []byte
	if _, err := cbor.Decode(raw, &cert); err != nil {
		return nil, fmt.Errorf("decode Dijkstra Peras certificate: %w", err)
	}
	if cert == nil {
		// Present-but-empty (0x40) stays non-nil so it round-trips as bytes
		// rather than collapsing to the null field.
		cert = []byte{}
	}
	return cert, nil
}

// babbageHeaderBodyFieldCount is the number of fields in a Babbage block
// header body (block_number, slot, prev_hash, issuer_vkey, vrf_vkey,
// vrf_result, block_body_size, block_body_hash, operational_cert,
// protocol_version).
const babbageHeaderBodyFieldCount = 10

// dijkstraHeaderBodyFieldCount is the exact number of fields in a current
// Dijkstra block header body: the ten Babbage fields followed by
// leios_certified and leios_announcement.
const dijkstraHeaderBodyFieldCount = babbageHeaderBodyFieldCount + 2

// maxLeiosAnnouncedEbSize is the largest announced_eb_size (uint .size 4).
const maxLeiosAnnouncedEbSize = 1<<32 - 1

type DijkstraBlockHeader struct {
	babbage.BabbageBlockHeader
	hash common.Blake2b256Cache
	// LeiosHeaderExtension holds the two Dijkstra/Leios block-header fields
	// that follow Babbage's protocol_version field: leios_certified (bool) and
	// leios_announcement ([announced_eb : hash32, announced_eb_size : uint
	// .size 4] / nil). Both are validated at decode time. The elements are
	// retained verbatim so the signed header body round-trips; use
	// LeiosCertified and LeiosAnnouncement for typed access. It is nil for the
	// 10-field header body (DijkstraNet), and
	// MarshalCBOR encodes a nil extension as that 10-field body.
	LeiosHeaderExtension []cbor.RawMessage
}

func (h *DijkstraBlockHeader) SetCbor(cborData []byte) {
	h.BabbageBlockHeader.SetCbor(cborData)
	h.hash.Reset()
}

func (h *DijkstraBlockHeader) SetCborReference(cborData []byte) {
	h.BabbageBlockHeader.SetCborReference(cborData)
	h.hash.Reset()
}

// Hash returns the Leios/Dijkstra header identity: the original signed
// header-body bytes followed by the raw KES signature. The enclosing
// two-element array and signature byte-string framing are not signed and are
// excluded so alternate encodings of that array cannot give one signed header
// two hashes. Ten-field Praos headers retain the earlier full-header identity.
func (h *DijkstraBlockHeader) Hash() common.Blake2b256 {
	if len(h.LeiosHeaderExtension) == 0 {
		return h.BabbageBlockHeader.Hash()
	}
	return h.hash.Get(func() common.Blake2b256 {
		return common.Blake2b256Hash(h.hashInput())
	})
}

// LegacyHash returns the identity used by earlier Leios prototype networks,
// which covered the received outer header array as well as its two fields.
func (h *DijkstraBlockHeader) LegacyHash() common.Blake2b256 {
	return common.Blake2b256Hash(h.Cbor())
}

// HeaderSize returns the number of bytes covered by Hash. Leios/Dijkstra's
// protocol limit uses that size rather than the received outer-array encoding;
// ten-field Praos headers retain their serialized size.
func (h *DijkstraBlockHeader) HeaderSize() uint64 {
	if len(h.LeiosHeaderExtension) == 0 {
		return uint64(len(h.Cbor()))
	}
	return uint64(len(h.hashInput()))
}

func (h *DijkstraBlockHeader) hashInput() []byte {
	bodyCbor := h.Body.Cbor()
	// A retained body belongs to this header only when the outer header was
	// retained with it. Constructed headers can embed a decoded Babbage body and
	// then add the Leios extension; in that case the body must be re-derived.
	if h.Cbor() == nil || bodyCbor == nil {
		headerCbor, err := h.MarshalCBOR()
		if err != nil {
			panic(fmt.Sprintf("encode Dijkstra header for hashing: %v", err))
		}
		var top []cbor.RawMessage
		if _, err := cbor.Decode(headerCbor, &top); err != nil {
			panic(fmt.Sprintf("decode Dijkstra header for hashing: %v", err))
		}
		if len(top) != 2 {
			panic(fmt.Sprintf(
				"decode Dijkstra header for hashing: expected 2 elements, got %d",
				len(top),
			))
		}
		bodyCbor = top[0]
	}
	ret := make([]byte, 0, len(bodyCbor)+len(h.Signature))
	ret = append(ret, bodyCbor...)
	return append(ret, h.Signature...)
}

// UnmarshalCBOR decodes a Dijkstra block header. The header body has either
// the 10 Babbage fields (the shape cardano-node 11.2.0 produces on
// DijkstraNet, where the Praos header is unchanged) or exactly 12 fields (the
// ouroboros-leios prototype's Leios header extension). 11-field bodies and
// bodies with other trailing extensions are rejected.
func (h *DijkstraBlockHeader) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := definiteLengthForm(wireCbor)
	if err != nil {
		return fmt.Errorf(
			"DijkstraBlockHeader.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	var top []cbor.RawMessage
	if _, err := cbor.Decode(cborData, &top); err != nil {
		return fmt.Errorf(
			"DijkstraBlockHeader.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(top) != 2 {
		return fmt.Errorf(
			"unexpected Dijkstra block header: expected 2 elements, got %d",
			len(top),
		)
	}
	// The body's KES signature covers the wire encoding, which differs from
	// the decoded copy when the header used indefinite-length items.
	normalized := len(cborData) > 0 && &cborData[0] != &wireCbor[0]
	wireBody := top[0]
	if normalized {
		var wireTop []cbor.RawMessage
		if _, err := cbor.Decode(wireCbor, &wireTop); err != nil {
			return fmt.Errorf(
				"DijkstraBlockHeader.UnmarshalCBOR: decode CBOR array: %w",
				err,
			)
		}
		if len(wireTop) != 2 {
			return errors.New("unexpected Dijkstra block header")
		}
		wireBody = wireTop[0]
	}
	body, extension, err := decodeDijkstraHeaderBody(wireBody, false)
	if err != nil {
		return fmt.Errorf(
			"DijkstraBlockHeader.UnmarshalCBOR: decode dijkstra header body: %w",
			err,
		)
	}
	var signature []byte
	if len(top[1]) == 0 ||
		top[1][0]&cbor.CborTypeMask != cbor.CborTypeByteString ||
		top[1][0] == 0x5f {
		return errors.New(
			"header body signature must be a definite-length byte string",
		)
	}
	if _, err := cbor.Decode(top[1], &signature); err != nil {
		return fmt.Errorf(
			"DijkstraBlockHeader.UnmarshalCBOR: cbor decode: %w",
			err,
		)
	}
	if len(signature) != kesSignatureSize {
		return fmt.Errorf(
			"header body signature must be %d bytes, got %d",
			kesSignatureSize,
			len(signature),
		)
	}
	h.Body = body
	h.Signature = signature
	h.LeiosHeaderExtension = extension
	h.SetCbor(wireCbor)
	h.ShareWithinCbor()
	return nil
}

// validateLeiosHeaderExtension checks leios_certified is a CBOR bool and
// leios_announcement is null or [hash32, uint .size 4].
func validateLeiosHeaderExtension(ext []cbor.RawMessage) error {
	if len(ext) != 2 {
		return fmt.Errorf(
			"invalid Dijkstra Leios header extension: expected 2 fields, got %d",
			len(ext),
		)
	}
	// Decoding null into a bool yields false without error, so check the
	// simple-value byte directly.
	if len(ext[0]) != 1 || (ext[0][0] != 0xf4 && ext[0][0] != 0xf5) {
		return errors.New(
			"invalid Dijkstra leios_certified header field: not a CBOR bool",
		)
	}
	if isCborNull(ext[1]) {
		return nil
	}
	var announcement DijkstraEbAnnouncement
	if err := announcement.UnmarshalCBOR(ext[1]); err != nil {
		return fmt.Errorf(
			"invalid Dijkstra leios_announcement header field: %w",
			err,
		)
	}
	return nil
}

func (h *DijkstraBlockHeader) MarshalCBOR() ([]byte, error) {
	// Decoded headers retain their original wire bytes (including any Leios
	// extension), which must be reproduced verbatim for wire round-trips.
	if cborData := h.Cbor(); cborData != nil {
		return cborData, nil
	}
	// Headers constructed in-process mirror UnmarshalCBOR: a nil (or empty)
	// LeiosHeaderExtension encodes the 10-field Praos header body that
	// cardano-node 11.2.0 produces on DijkstraNet, and a set extension
	// encodes the 12-field Leios prototype body.
	babbageCbor, err := cbor.Encode(&h.BabbageBlockHeader)
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraBlockHeader.MarshalCBOR: encode babbage.BabbageBlockHeader: %w",
			err,
		)
	}
	var top []cbor.RawMessage
	if _, err := cbor.Decode(babbageCbor, &top); err != nil {
		return nil, fmt.Errorf(
			"DijkstraBlockHeader.MarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(top) != 2 {
		return nil, fmt.Errorf(
			"unexpected Babbage block header: expected 2 elements, got %d",
			len(top),
		)
	}
	var bodyElems []cbor.RawMessage
	if _, err := cbor.Decode(top[0], &bodyElems); err != nil {
		return nil, fmt.Errorf(
			"DijkstraBlockHeader.MarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(bodyElems) != babbageHeaderBodyFieldCount {
		return nil, fmt.Errorf(
			"unexpected Babbage block header body: expected %d fields, got %d",
			babbageHeaderBodyFieldCount,
			len(bodyElems),
		)
	}
	ext := h.LeiosHeaderExtension
	if len(ext) == 0 {
		return babbageCbor, nil
	}
	if err := validateLeiosHeaderExtension(ext); err != nil {
		// Never encode a header that UnmarshalCBOR would reject.
		return nil, fmt.Errorf(
			"DijkstraBlockHeader.MarshalCBOR: validate leios header extension: %w",
			err,
		)
	}
	bodyElems = append(
		bodyElems[:babbageHeaderBodyFieldCount:babbageHeaderBodyFieldCount],
		ext...)
	return cbor.Encode([]any{bodyElems, top[1]})
}

func (h *DijkstraBlockHeader) Era() common.Era {
	return EraDijkstra
}

// LeiosCertified reports whether this ranking block certifies the endorser
// block announced by an earlier ranking block. It is the leios_certified header
// field added in the ouroboros-leios prototype-2026w27 release
// (IntersectMBO/cardano-ledger #5889); when true, the block body carries the
// leios_certificate. present is false for pre-Leios-extension Dijkstra headers,
// which carry no extension.
func (h *DijkstraBlockHeader) LeiosCertified() (certified bool, present bool) {
	if len(h.LeiosHeaderExtension) == 0 {
		return false, false
	}
	if _, err := cbor.Decode(h.LeiosHeaderExtension[0], &certified); err != nil {
		return false, false
	}
	return certified, true
}

// LeiosAnnouncement returns the endorser block this ranking block announces via
// its Leios header extension. It is the leios_announcement header field added in
// the ouroboros-leios prototype-2026w27 release (IntersectMBO/cardano-ledger
// #5889):
//
//	leios_announcement = [announced_eb : hash32, announced_eb_size : uint .size 4]
//
// ok is false when the block announces no endorser block (leios_announcement is
// nil), for pre-Leios-extension Dijkstra headers, or if the field is not the
// expected [hash32, uint] shape.
func (h *DijkstraBlockHeader) LeiosAnnouncement() (
	hash common.Blake2b256,
	size uint64,
	ok bool,
) {
	if len(h.LeiosHeaderExtension) < 2 {
		return common.Blake2b256{}, 0, false
	}
	var pair []cbor.RawMessage
	if _, err := cbor.Decode(h.LeiosHeaderExtension[1], &pair); err != nil ||
		len(pair) != 2 {
		return common.Blake2b256{}, 0, false
	}
	var hashBytes []byte
	if _, err := cbor.Decode(pair[0], &hashBytes); err != nil ||
		len(hashBytes) != common.Blake2b256Size {
		return common.Blake2b256{}, 0, false
	}
	if _, err := cbor.Decode(pair[1], &size); err != nil {
		return common.Blake2b256{}, 0, false
	}
	return common.NewBlake2b256(hashBytes), size, true
}

type DijkstraTransactionOutput struct {
	cbor.DecodeStoreCbor
	Output common.TransactionOutput
}

func (o *DijkstraTransactionOutput) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := wireDefiniteForm(wireCbor)
	if err != nil {
		return fmt.Errorf(
			"DijkstraTransactionOutput.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	if len(cborData) == 0 {
		return errors.New("empty Dijkstra transaction output")
	}
	switch cborData[0] & cbor.CborTypeMask {
	case cbor.CborTypeArray:
		// Match Conway compatibility: historical array-form outputs may still
		// appear, while new outputs use Babbage-style map encoding.
		var tmp alonzo.AlonzoTransactionOutput
		if _, err := cbor.Decode(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"DijkstraTransactionOutput.UnmarshalCBOR: decode alonzo.AlonzoTransactionOutput: %w",
				err,
			)
		}
		// Dijkstra is past decoder version 7, so an output address must be
		// fully consumed even in the historical array form.
		if err := common.CheckAddressFullyConsumed(
			tmp.OutputAddress,
		); err != nil {
			return fmt.Errorf(
				"DijkstraTransactionOutput.UnmarshalCBOR: common check address fully consumed: %w",
				err,
			)
		}
		// Dijkstra is past decoder version 9, where fromCborBothAddr replaces
		// decodePtrLenient with decodePtr, so an out-of-range pointer is
		// rejected rather than normalized.
		if err := common.CheckAddressPointerInRange(
			tmp.OutputAddress,
		); err != nil {
			return fmt.Errorf(
				"DijkstraTransactionOutput.UnmarshalCBOR: common check address pointer in range: %w",
				err,
			)
		}
		// Outputs and CollateralReturn return the inner output, and the
		// minimum-coin rule sizes it, so it keeps the received bytes.
		tmp.SetCborReference(wireCbor)
		o.Output = &tmp
	case cbor.CborTypeMap:
		var tmp babbage.BabbageTransactionOutput
		if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
			return fmt.Errorf(
				"DijkstraTransactionOutput.UnmarshalCBOR: decode babbage.BabbageTransactionOutput: %w",
				err,
			)
		}
		if err := common.CheckAddressPointerInRange(
			tmp.OutputAddress,
		); err != nil {
			return fmt.Errorf(
				"DijkstraTransactionOutput.UnmarshalCBOR: common check address pointer in range: %w",
				err,
			)
		}
		tmp.SetCborReference(wireCbor)
		o.Output = &tmp
	default:
		return fmt.Errorf(
			"unknown Dijkstra transaction output type: 0x%x",
			cborData[0],
		)
	}
	if err := checkMultiAssetEncoding(o.Output.Assets()); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionOutput.UnmarshalCBOR: check multi asset encoding: %w",
			err,
		)
	}
	o.SetCborReference(wireCbor)
	return nil
}

func (o DijkstraTransactionOutput) MarshalCBOR() ([]byte, error) {
	if raw := o.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	if o.Output == nil {
		return cbor.Encode(nil)
	}
	return cbor.Encode(o.Output)
}

func (o DijkstraTransactionOutput) Address() common.Address {
	return o.Output.Address()
}

func (o DijkstraTransactionOutput) Amount() *big.Int {
	return o.Output.Amount()
}

func (o DijkstraTransactionOutput) Assets() *common.MultiAsset[common.MultiAssetTypeOutput] {
	return o.Output.Assets()
}

func (o DijkstraTransactionOutput) Datum() *common.Datum {
	return o.Output.Datum()
}

func (o DijkstraTransactionOutput) DatumHash() *common.Blake2b256 {
	return o.Output.DatumHash()
}

func (o DijkstraTransactionOutput) ScriptRef() common.Script {
	return o.Output.ScriptRef()
}

func (o DijkstraTransactionOutput) UtxorpcV1Alpha() (*utxorpc.TxOutput, error) {
	return common.ConvertTransactionOutputToUtxorpcV1Alpha(o.Output)
}

// Utxorpc is the legacy conversion. It forwards to the wrapped output's
// Utxorpc method, where UtxorpcV1Alpha prefers its UtxorpcV1Alpha method.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (o DijkstraTransactionOutput) Utxorpc() (*utxorpc.TxOutput, error) {
	return o.Output.Utxorpc()
}

func (o DijkstraTransactionOutput) ToPlutusData() data.PlutusData {
	return o.Output.ToPlutusData()
}

func (o DijkstraTransactionOutput) String() string {
	return o.Output.String()
}

type DijkstraGuards struct {
	cbor.DecodeStoreCbor
	KeyHashes   []common.Blake2b224
	Credentials []common.Credential
}

func (g *DijkstraGuards) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := wireDefiniteForm(wireCbor)
	if err != nil {
		return fmt.Errorf(
			"DijkstraGuards.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	g.SetCbor(wireCbor)
	var credentials cbor.SetType[common.Credential]
	if _, err := cbor.Decode(cborData, &credentials); err == nil {
		if err := credentials.CheckForDuplicatesAlways(); err != nil {
			return fmt.Errorf(
				"DijkstraGuards.UnmarshalCBOR: check for duplicates always: %w",
				err,
			)
		}
		if len(credentials.Items()) == 0 {
			return errors.New("dijkstra guards must not be empty")
		}
		g.Credentials = credentials.Items()
		g.KeyHashes = nil
		return nil
	}
	var keyHashes cbor.SetType[common.Blake2b224]
	if _, err := cbor.Decode(cborData, &keyHashes); err != nil {
		return fmt.Errorf(
			"DijkstraGuards.UnmarshalCBOR: decode cbor.SetType[common.Blake2b224]: %w",
			err,
		)
	}
	if err := keyHashes.CheckForDuplicatesAlways(); err != nil {
		return fmt.Errorf(
			"DijkstraGuards.UnmarshalCBOR: check for duplicates always: %w",
			err,
		)
	}
	if len(keyHashes.Items()) == 0 {
		return errors.New("dijkstra guards must not be empty")
	}
	g.KeyHashes = keyHashes.Items()
	g.Credentials = nil
	return nil
}

func (g DijkstraGuards) MarshalCBOR() ([]byte, error) {
	if raw := g.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	if len(g.Credentials) > 0 {
		set := cbor.NewSetType(g.Credentials, true)
		if err := set.CheckForDuplicatesAlways(); err != nil {
			return nil, fmt.Errorf(
				"DijkstraGuards.MarshalCBOR: check for duplicates always: %w",
				err,
			)
		}
		return cbor.Encode(set)
	}
	set := cbor.NewSetType(g.KeyHashes, true)
	if err := set.CheckForDuplicatesAlways(); err != nil {
		return nil, fmt.Errorf(
			"DijkstraGuards.MarshalCBOR: check for duplicates always: %w",
			err,
		)
	}
	return cbor.Encode(set)
}

// DijkstraAccountBalanceInterval is CIP-159's account_balance_interval: an
// exact balance, or an inclusive-lower/exclusive-upper coin bound pair where
// exactly one bound may be omitted.
type DijkstraAccountBalanceInterval struct {
	Exact      *uint64
	LowerBound *uint64
	UpperBound *uint64
}

func (i *DijkstraAccountBalanceInterval) UnmarshalCBOR(cborData []byte) error {
	var exact uint64
	if _, err := cbor.Decode(cborData, &exact); err == nil {
		*i = DijkstraAccountBalanceInterval{Exact: &exact}
		return nil
	}
	var bounds []cbor.RawMessage
	if _, err := cbor.Decode(cborData, &bounds); err != nil ||
		len(bounds) != 2 {
		return errors.New(
			"invalid Dijkstra account balance interval encoding",
		)
	}
	lower, err := decodeDijkstraOptionalCoin(bounds[0])
	if err != nil {
		return fmt.Errorf(
			"decode account balance interval lower bound: %w",
			err,
		)
	}
	upper, err := decodeDijkstraOptionalCoin(bounds[1])
	if err != nil {
		return fmt.Errorf(
			"decode account balance interval upper bound: %w",
			err,
		)
	}
	if lower == nil && upper == nil {
		return errors.New(
			"dijkstra account balance interval requires a lower or upper bound",
		)
	}
	*i = DijkstraAccountBalanceInterval{LowerBound: lower, UpperBound: upper}
	return nil
}

func decodeDijkstraOptionalCoin(raw cbor.RawMessage) (*uint64, error) {
	if isCborNull(raw) {
		return nil, nil
	}
	var value uint64
	if _, err := cbor.Decode(raw, &value); err != nil {
		return nil, fmt.Errorf(
			"decodeDijkstraOptionalCoin: cbor decode: %w",
			err,
		)
	}
	return &value, nil
}

func (i DijkstraAccountBalanceInterval) MarshalCBOR() ([]byte, error) {
	if err := validateDijkstraAccountBalanceInterval(&i); err != nil {
		return nil, fmt.Errorf(
			"DijkstraAccountBalanceInterval.MarshalCBOR: validate dijkstra account balance interval: %w",
			err,
		)
	}
	if i.Exact != nil {
		return cbor.Encode(*i.Exact)
	}
	encodeBound := func(v *uint64) any {
		if v == nil {
			return nil
		}
		return *v
	}
	return cbor.Encode(
		[]any{encodeBound(i.LowerBound), encodeBound(i.UpperBound)},
	)
}

// validateDijkstraAccountBalanceInterval rejects a nil interval, and an
// interval with every bound nil: the one state
// DijkstraAccountBalanceInterval's own UnmarshalCBOR refuses to decode
// (encodeBound(nil), encodeBound(nil) round-trips to [null, null], which
// UnmarshalCBOR then rejects) but that a directly constructed zero-value
// DijkstraAccountBalanceInterval{} can still produce.
func validateDijkstraAccountBalanceInterval(
	interval *DijkstraAccountBalanceInterval,
) error {
	if interval == nil {
		return errors.New("account balance interval must not be nil")
	}
	if interval.Exact == nil && interval.LowerBound == nil &&
		interval.UpperBound == nil {
		return errors.New(
			"dijkstra account balance interval requires a lower or upper bound",
		)
	}
	return nil
}

// DijkstraDirectDeposits is CIP-159's non-empty reward-account keyed map of
// account deposits. A nil map means the field is absent.
type DijkstraDirectDeposits map[cbor.ByteString]uint64

func (m *DijkstraDirectDeposits) UnmarshalCBOR(cborData []byte) error {
	if err := rejectIndefiniteByteStrings(cborData, nil); err != nil {
		return fmt.Errorf(
			"DijkstraDirectDeposits.UnmarshalCBOR: %w",
			err,
		)
	}
	var deposits map[cbor.ByteString]uint64
	if _, err := cbor.Decode(cborData, &deposits); err != nil {
		return fmt.Errorf(
			"DijkstraDirectDeposits.UnmarshalCBOR: decode CBOR map: %w",
			err,
		)
	}
	if err := validateDijkstraAccountAddressMapKeys(
		deposits,
		"direct deposits",
	); err != nil {
		return fmt.Errorf(
			"DijkstraDirectDeposits.UnmarshalCBOR: validate dijkstra account address map keys: %w",
			err,
		)
	}
	*m = deposits
	return nil
}

func validateDijkstraDirectDepositsForEncoding(
	deposits DijkstraDirectDeposits,
) error {
	// The encoder omits an empty map, as the reference's encodeTxBodyRaw
	// does; only the decoder refuses one on the wire.
	if len(deposits) == 0 {
		return nil
	}
	return validateDijkstraAccountAddressMapKeys(
		map[cbor.ByteString]uint64(deposits),
		"direct deposits",
	)
}

// DijkstraAccountBalanceIntervals is CIP-159's non-empty reward-account
// keyed map of account balance intervals. It backs the top-level and
// sub-transaction key-26 fields.
type DijkstraAccountBalanceIntervals map[cbor.ByteString]*DijkstraAccountBalanceInterval

// UnmarshalCBOR decodes each value from raw CBOR rather than directly into
// *DijkstraAccountBalanceInterval. fxamacker treats CBOR null the same as
// CBOR undefined for a pointer-typed map value and sets it to nil without
// calling UnmarshalCBOR, but the CDDL account_balance_interval value is never
// nilable; decoding through cbor.RawMessage lets isCborNull reject only the
// exact wire byte the CDDL forbids instead of silently admitting a nil
// interval that would later panic when converted to Plutus data.
func (m *DijkstraAccountBalanceIntervals) UnmarshalCBOR(cborData []byte) error {
	if err := rejectIndefiniteByteStrings(cborData, nil); err != nil {
		return fmt.Errorf(
			"DijkstraAccountBalanceIntervals.UnmarshalCBOR: %w",
			err,
		)
	}
	var raw map[cbor.ByteString]cbor.RawMessage
	if _, err := cbor.Decode(cborData, &raw); err != nil {
		return fmt.Errorf(
			"DijkstraAccountBalanceIntervals.UnmarshalCBOR: decode CBOR map: %w",
			err,
		)
	}
	if err := validateDijkstraAccountAddressMapKeys(
		raw,
		"account balance intervals",
	); err != nil {
		return fmt.Errorf(
			"DijkstraAccountBalanceIntervals.UnmarshalCBOR: validate dijkstra account address map keys: %w",
			err,
		)
	}
	intervals := make(DijkstraAccountBalanceIntervals, len(raw))
	for address, rawInterval := range raw {
		if isCborNull(rawInterval) {
			return errors.New(
				"account balance intervals must not contain a nil interval",
			)
		}
		var interval DijkstraAccountBalanceInterval
		if _, err := cbor.Decode(rawInterval, &interval); err != nil {
			return fmt.Errorf("decode account balance interval: %w", err)
		}
		intervals[address] = &interval
	}
	*m = intervals
	return nil
}

// DijkstraAccountBalanceIntervals deliberately has no custom MarshalCBOR.
// fxamacker's omitempty treats any type implementing cbor.Marshaler as
// always non-empty (getEncodeFuncInternal special-cases exactly this), so a
// custom Marshal method here would stop a nil (field-absent) map from being
// omitted — every Dijkstra body would gain a spurious empty key 26. Encode
// validation for a directly constructed map instead happens at its two
// consumers: dijkstraAccountBalanceIntervalsV4, which turns it into
// script-visible output, and validateDijkstraAccountBalanceIntervalsForEncoding,
// called from the containing body's MarshalCBOR before wire encoding.
func validateDijkstraAccountBalanceIntervalsForEncoding(
	intervals DijkstraAccountBalanceIntervals,
) error {
	// The encoder omits an empty map, as the reference's encodeTxBodyRaw
	// does; only the decoder refuses one on the wire.
	if len(intervals) == 0 {
		return nil
	}
	if err := validateDijkstraAccountAddressMapKeys(
		map[cbor.ByteString]*DijkstraAccountBalanceInterval(intervals),
		"account balance intervals",
	); err != nil {
		return fmt.Errorf(
			"validateDijkstraAccountBalanceIntervalsForEncoding: validate dijkstra account address map keys: %w",
			err,
		)
	}
	for _, interval := range intervals {
		if err := validateDijkstraAccountBalanceInterval(interval); err != nil {
			return fmt.Errorf(
				"validateDijkstraAccountBalanceIntervalsForEncoding: validate dijkstra account balance interval: %w",
				err,
			)
		}
	}
	return nil
}

func validateDijkstraAccountAddressMapKeys[V any](
	values map[cbor.ByteString]V,
	field string,
) error {
	if len(values) == 0 {
		return fmt.Errorf("%s must not be empty", field)
	}
	seen := make(map[string]struct{}, len(values))
	for address := range values {
		parsed, err := common.NewAddressFromBytes(address.Bytes())
		if err != nil {
			return fmt.Errorf(
				"%s contains an invalid reward account: %w",
				field,
				err,
			)
		}
		if _, err := parsed.RewardAccountCredential(); err != nil {
			return fmt.Errorf(
				"%s contains an invalid reward account: %w",
				field,
				err,
			)
		}
		key := string(address.Bytes())
		if _, ok := seen[key]; ok {
			return fmt.Errorf("%s contains a duplicate reward account", field)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func dijkstraAddressFromKey(key cbor.ByteString) (*common.Address, error) {
	address, err := common.NewAddressFromBytes(key.Bytes())
	if err != nil {
		return nil, fmt.Errorf(
			"dijkstraAddressFromKey: common new address from bytes: %w",
			err,
		)
	}
	if _, err := address.RewardAccountCredential(); err != nil {
		return nil, fmt.Errorf(
			"dijkstraAddressFromKey: reward account credential: %w",
			err,
		)
	}
	return &address, nil
}

// DijkstraRequiredTopLevelGuards is CIP-118's required_top_level_guards: a
// non-empty credential-keyed map of optional Plutus datums that transaction
// bodies require the top-level guard set to satisfy.
type DijkstraRequiredTopLevelGuards map[*common.Credential]*common.Datum

// UnmarshalCBOR decodes each datum from raw CBOR rather than directly into
// *common.Datum. fxamacker treats CBOR undefined the same as CBOR null for a
// pointer-typed map value and sets it to nil without calling UnmarshalCBOR,
// but the CDDL only permits CBOR null for "no datum"; decoding through
// cbor.RawMessage lets isCborNull reject undefined (and anything else that
// is not valid Plutus data) instead of silently treating it as absent.
func (m *DijkstraRequiredTopLevelGuards) UnmarshalCBOR(cborData []byte) error {
	var raw map[*common.Credential]cbor.RawMessage
	if _, err := cbor.Decode(cborData, &raw); err != nil {
		return fmt.Errorf(
			"DijkstraRequiredTopLevelGuards.UnmarshalCBOR: decode CBOR map: %w",
			err,
		)
	}
	if err := validateDijkstraCredentialMapKeys(
		raw,
		"required top-level guards",
	); err != nil {
		return fmt.Errorf(
			"DijkstraRequiredTopLevelGuards.UnmarshalCBOR: validate dijkstra credential map keys: %w",
			err,
		)
	}
	required := make(DijkstraRequiredTopLevelGuards, len(raw))
	for credential, rawDatum := range raw {
		if isCborNull(rawDatum) {
			required[credential] = nil
			continue
		}
		var datum common.Datum
		if _, err := cbor.Decode(rawDatum, &datum); err != nil {
			return fmt.Errorf("decode required guard datum: %w", err)
		}
		required[credential] = &datum
	}
	*m = required
	return nil
}

// DijkstraRequiredTopLevelGuards deliberately has no custom MarshalCBOR, for
// the same reason DijkstraAccountBalanceIntervals has none: fxamacker's
// omitempty would stop treating a nil (field-absent) map as empty. Encode
// validation for a directly constructed map instead happens at its two
// consumers: dijkstraRequiredTopLevelGuardsV4, which turns it into
// script-visible output, and validateDijkstraRequiredTopLevelGuardsForEncoding,
// called from each containing transaction body's MarshalCBOR before wire
// encoding.
func validateDijkstraRequiredTopLevelGuardsForEncoding(
	required DijkstraRequiredTopLevelGuards,
) error {
	// The encoder omits an empty map, as the reference's encodeTxBodyRaw
	// does; only the decoder refuses one on the wire.
	if len(required) == 0 {
		return nil
	}
	if err := validateDijkstraCredentialMapKeys(
		map[*common.Credential]*common.Datum(required),
		"required top-level guards",
	); err != nil {
		return fmt.Errorf(
			"validateDijkstraRequiredTopLevelGuardsForEncoding: validate dijkstra credential map keys: %w",
			err,
		)
	}
	for _, datum := range required {
		if err := validateDijkstraRequiredTopLevelGuardDatum(datum); err != nil {
			return fmt.Errorf(
				"validateDijkstraRequiredTopLevelGuardsForEncoding: validate dijkstra required top level guard datum: %w",
				err,
			)
		}
	}
	return nil
}

// validateDijkstraRequiredTopLevelGuardDatum rejects a non-nil datum whose
// Data is nil. A legitimately decoded or constructed datum always has Data
// set; a nil Data on a non-nil *common.Datum only arises when raw bytes were
// set directly via SetCbor without going through UnmarshalCBOR, and
// common.Datum.MarshalCBOR prefers those preserved raw bytes verbatim, so an
// invalid wire value (such as CBOR undefined) would otherwise round-trip
// straight through.
func validateDijkstraRequiredTopLevelGuardDatum(datum *common.Datum) error {
	if datum != nil && datum.Data == nil {
		return errors.New(
			"required top-level guard datum is missing Plutus data",
		)
	}
	return nil
}

// validateDijkstraCredentialMapKeys enforces the CDDL "+" (non-empty) map
// constraint shared by DijkstraAccountBalanceIntervals and
// DijkstraRequiredTopLevelGuards, and rejects nil, unsupported-type, or
// logically duplicate credential keys that a pointer-keyed Go map cannot
// reject on its own.
func validateDijkstraCredentialMapKeys[V any](
	values map[*common.Credential]V,
	field string,
) error {
	if len(values) == 0 {
		return fmt.Errorf("%s must not be empty", field)
	}
	seen := make(map[dijkstraCredentialKey]struct{}, len(values))
	for credential := range values {
		if credential == nil {
			return fmt.Errorf("%s contains a nil credential", field)
		}
		if credential.CredType > common.CredentialTypeScriptHash {
			return fmt.Errorf(
				"%s contains an unsupported credential type: %d",
				field,
				credential.CredType,
			)
		}
		key := dijkstraCredentialKey{
			Type: credential.CredType,
			Hash: credential.Credential,
		}
		if _, ok := seen[key]; ok {
			return fmt.Errorf("%s contains a duplicate credential", field)
		}
		seen[key] = struct{}{}
	}
	return nil
}

type DijkstraTransactionBody struct {
	common.TransactionBodyBase
	TxInputs                   conway.ConwayTransactionInputSet              `cbor:"0,keyasint,omitempty"`
	TxOutputs                  []DijkstraTransactionOutput                   `cbor:"1,keyasint,omitempty"`
	TxFee                      uint64                                        `cbor:"2,keyasint,omitempty"`
	Ttl                        uint64                                        `cbor:"3,keyasint,omitempty"`
	TxCertificates             []common.CertificateWrapper                   `cbor:"4,keyasint,omitempty"`
	TxWithdrawals              map[*common.Address]uint64                    `cbor:"5,keyasint,omitempty"`
	TxAuxDataHash              *common.Blake2b256                            `cbor:"7,keyasint,omitempty"`
	TxValidityIntervalStart    uint64                                        `cbor:"8,keyasint,omitempty"`
	TxMint                     *common.MultiAsset[common.MultiAssetTypeMint] `cbor:"9,keyasint,omitempty"`
	TxScriptDataHash           *common.Blake2b256                            `cbor:"11,keyasint,omitempty"`
	TxCollateral               cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"13,keyasint,omitempty,omitzero"`
	TxGuards                   *DijkstraGuards                               `cbor:"14,keyasint,omitempty"`
	TxNetworkId                *uint8                                        `cbor:"15,keyasint,omitempty"`
	TxCollateralReturn         *DijkstraTransactionOutput                    `cbor:"16,keyasint,omitempty"`
	TxTotalCollateral          uint64                                        `cbor:"17,keyasint,omitempty"`
	TxReferenceInputs          cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"18,keyasint,omitempty,omitzero"`
	TxVotingProcedures         common.VotingProcedures                       `cbor:"19,keyasint,omitempty"`
	TxProposalProcedures       []DijkstraProposalProcedure                   `cbor:"20,keyasint,omitempty"`
	TxCurrentTreasuryValue     uint64                                        `cbor:"21,keyasint,omitempty"`
	TxDonation                 uint64                                        `cbor:"22,keyasint,omitempty"`
	TxSubTransactions          cbor.SetType[DijkstraSubTransaction]          `cbor:"23,keyasint,omitempty,omitzero"`
	TxRequiredTopLevelGuards   DijkstraRequiredTopLevelGuards                `cbor:"24,keyasint,omitempty"`
	TxDirectDeposits           DijkstraDirectDeposits                        `cbor:"25,keyasint,omitempty"`
	TxBalanceIntervals         DijkstraAccountBalanceIntervals               `cbor:"26,keyasint,omitempty"`
	TxStartingBalanceIntervals DijkstraAccountBalanceIntervals               `cbor:"27,keyasint,omitempty"`
}

func (b *DijkstraTransactionBody) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := wireDefiniteForm(wireCbor, bodyOpaquePaths...)
	if err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	type tDijkstraTransactionBody DijkstraTransactionBody
	var tmp tDijkstraTransactionBody
	if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: decode tDijkstraTransactionBody: %w",
			err,
		)
	}
	for idx := range tmp.TxOutputs {
		if err := common.ValidateNativeScriptOutputConstructor(&tmp.TxOutputs[idx], 6); err != nil {
			return fmt.Errorf("transaction output %d: %w", idx, err)
		}
	}
	if tmp.TxCollateralReturn != nil {
		if err := common.ValidateNativeScriptOutputConstructor(tmp.TxCollateralReturn, 6); err != nil {
			return fmt.Errorf("collateral return: %w", err)
		}
	}
	rawFields, _, err := cbor.DecodeRawMapView[uint64](cborData)
	if err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: cbor decode raw map: %w",
			err,
		)
	}
	if _, ok := rawFields[23]; ok {
		subTransactions := tmp.TxSubTransactions.Items()
		if len(subTransactions) == 0 {
			return errors.New("dijkstra sub-transactions must not be empty")
		}
		seen := make(map[common.Blake2b256]struct{}, len(subTransactions))
		for _, subTransaction := range subTransactions {
			bodyID := subTransaction.Body.Id()
			if _, ok := seen[bodyID]; ok {
				return errors.New("duplicate Dijkstra sub-transaction body")
			}
			seen[bodyID] = struct{}{}
		}
	}
	if err := common.ValidateWithdrawalAddresses(tmp.TxWithdrawals); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := validateDijkstraCertificateTypes(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: validate dijkstra certificate types: %w",
			err,
		)
	}
	if err := common.ValidateCertificateSet(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: common validate certificate set: %w",
			err,
		)
	}
	if err := common.ValidatePoolRegistrationOwners(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: common validate pool registration owners: %w",
			err,
		)
	}
	// Reject duplicate members in every Dijkstra set encoding, including
	// untagged arrays.
	if err := (*DijkstraTransactionBody)(&tmp).checkDuplicateSetMembers(); err != nil {
		return fmt.Errorf("DijkstraTransactionBody.UnmarshalCBOR: %w", err)
	}
	if err := validateDijkstraSubTransactionBodyIDs(
		tmp.TxSubTransactions,
	); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: validate dijkstra sub transaction body ids: %w",
			err,
		)
	}
	if err := checkMultiAssetEncoding(tmp.TxMint); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: check multi asset encoding: %w",
			err,
		)
	}
	if err := tmp.TxMint.ValidateMintQuantities(); err != nil {
		return fmt.Errorf("mint: %w", err)
	}
	if tmp.TxCollateralReturn != nil {
		if err := checkMultiAssetEncoding(
			tmp.TxCollateralReturn.Assets(),
		); err != nil {
			return fmt.Errorf("collateral return: %w", err)
		}
	}
	var fieldErr error
	if strconv.IntSize == 32 {
		// The existing uint-keyed validator rejects keys outside 32-bit
		// range, which the uint64 field map can otherwise represent.
		fieldErr = common.ValidateMapFields(
			cborData,
			[]uint{0, 1, 2},
			[]uint{4, 5, 9, 13, 18, 20, 23, 24, 25, 26, 27},
			nil,
			22,
		)
	} else {
		fieldErr = common.ValidateDecodedMapFields(
			rawFields,
			[]uint64{0, 1, 2},
			[]uint64{4, 5, 9, 13, 18, 20, 23, 24, 25, 26, 27},
			nil,
			22,
		)
	}
	if fieldErr != nil {
		return fmt.Errorf(
			"DijkstraTransactionBody.UnmarshalCBOR: common validate map fields: %w",
			fieldErr,
		)
	}
	*b = DijkstraTransactionBody(tmp)
	b.RecordTransactionBodyFieldPresence(rawFields)
	b.SetCborReference(wireCbor)
	return nil
}

func validateDijkstraSubTransactionBodyIDs(
	subTransactions cbor.SetType[DijkstraSubTransaction],
) error {
	seen := make(map[common.Blake2b256]struct{})
	for _, subTransaction := range subTransactions.Items() {
		id := subTransaction.Body.Id()
		if _, exists := seen[id]; exists {
			return errors.New("duplicate Dijkstra sub-transaction body")
		}
		seen[id] = struct{}{}
	}
	return nil
}

// checkDuplicateSetMembers rejects duplicate members in every body set the
// decoder rejects them in. UnmarshalCBOR and MarshalCBOR both call it so the
// encoder and decoder agree on which bodies are valid.
func (b *DijkstraTransactionBody) checkDuplicateSetMembers() error {
	type duplicateChecker interface {
		CheckForDuplicatesAlways() error
	}
	for _, c := range []duplicateChecker{
		&b.TxInputs,
		&b.TxCollateral,
		&b.TxReferenceInputs,
		&b.TxSubTransactions,
	} {
		if err := c.CheckForDuplicatesAlways(); err != nil {
			return fmt.Errorf("check for duplicates always: %w", err)
		}
	}
	if err := checkDuplicateProposalProcedures(b.TxProposalProcedures); err != nil {
		return fmt.Errorf("check duplicate proposal procedures: %w", err)
	}
	return nil
}

func (b DijkstraTransactionBody) MarshalCBOR() ([]byte, error) {
	// Cached CBOR came from decoding, which already ran these checks, so it is
	// returned as is.
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	if err := common.ValidateWithdrawalAddresses(b.TxWithdrawals); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := common.ValidateCertificateSet(b.TxCertificates); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: common validate certificate set: %w",
			err,
		)
	}
	if err := common.ValidatePoolRegistrationOwners(b.TxCertificates); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: common validate pool registration owners: %w",
			err,
		)
	}
	if err := b.checkDuplicateSetMembers(); err != nil {
		return nil, fmt.Errorf("DijkstraTransactionBody.MarshalCBOR: %w", err)
	}
	if err := validateDijkstraSubTransactionBodyIDs(
		b.TxSubTransactions,
	); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: validate dijkstra sub transaction body ids: %w",
			err,
		)
	}
	if err := validateDijkstraAccountBalanceIntervalsForEncoding(
		b.TxBalanceIntervals,
	); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: validate dijkstra account balance intervals for encoding: %w",
			err,
		)
	}
	if err := validateDijkstraAccountBalanceIntervalsForEncoding(
		b.TxStartingBalanceIntervals,
	); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: validate dijkstra account balance intervals for encoding: %w",
			err,
		)
	}
	if err := validateDijkstraDirectDepositsForEncoding(b.TxDirectDeposits); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: validate dijkstra direct deposits for encoding: %w",
			err,
		)
	}
	if err := validateDijkstraRequiredTopLevelGuardsForEncoding(
		b.TxRequiredTopLevelGuards,
	); err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: validate dijkstra required top level guards for encoding: %w",
			err,
		)
	}
	type tDijkstraTransactionBody DijkstraTransactionBody
	encoded, err := cbor.Encode((*tDijkstraTransactionBody)(&b))
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransactionBody.MarshalCBOR: cbor encode: %w",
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
func (b *DijkstraTransactionBody) Id() common.Blake2b256 {
	if b.Cbor() != nil {
		// Decoded bodies take this path; it builds no MarshalCBOR method
		// value, which would copy the whole body.
		return b.TransactionBodyBase.Id()
	}
	return common.TransactionBodyId(&b.TransactionBodyBase, b.MarshalCBOR)
}

func validateDijkstraCertificateTypes(
	certificates []common.CertificateWrapper,
) error {
	for idx, certificate := range certificates {
		certType := common.CertificateType(certificate.Type)
		if certType == common.CertificateTypeStakeRegistration ||
			certType == common.CertificateTypeStakeDeregistration ||
			certType == common.CertificateTypeGenesisKeyDelegation ||
			certType == common.CertificateTypeMoveInstantaneousRewards {
			return fmt.Errorf(
				"certificate type is not valid in Dijkstra: index %d type %d",
				idx,
				certificate.Type,
			)
		}
	}
	return nil
}

// checkMultiAssetEncoding rejects the multiasset wire forms cardano-ledger
// refuses from protocol version 12: a duplicate map key, a zero asset
// quantity, a policy with an empty asset map, and — unlike Conway — an empty
// outer map.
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
	if err := assets.CheckForZeroAssets(); err != nil {
		return fmt.Errorf(
			"checkMultiAssetEncoding: check for zero assets: %w",
			err,
		)
	}
	return assets.CheckForEmptyMultiAsset()
}

func (b *DijkstraTransactionBody) Inputs() []common.TransactionInput {
	return dijkstraTransactionInputs(b.TxInputs.Items())
}

func (b *DijkstraTransactionBody) Outputs() []common.TransactionOutput {
	return dijkstraTransactionOutputs(b.TxOutputs)
}

func (b *DijkstraTransactionBody) Fee() *big.Int {
	return new(big.Int).SetUint64(b.TxFee)
}

func (b *DijkstraTransactionBody) TTL() uint64 {
	return b.Ttl
}

func (b *DijkstraTransactionBody) ValidityIntervalUpperBound() (uint64, bool) {
	return b.Ttl, b.Ttl != 0 || b.ValidityIntervalUpperBoundPresent()
}

func (b *DijkstraTransactionBody) ValidityIntervalLowerBound() (uint64, bool) {
	return b.TxValidityIntervalStart,
		b.TxValidityIntervalStart != 0 || b.ValidityIntervalLowerBoundPresent()
}

func (b *DijkstraTransactionBody) SetValidityIntervalUpperBound(
	upperBound uint64,
) {
	b.Ttl = upperBound
	b.SetValidityIntervalUpperBoundPresence(true)
}

func (b *DijkstraTransactionBody) ClearValidityIntervalUpperBound() {
	b.Ttl = 0
	b.SetValidityIntervalUpperBoundPresence(false)
}

func (b *DijkstraTransactionBody) ValidityIntervalStart() uint64 {
	return b.TxValidityIntervalStart
}

func (b *DijkstraTransactionBody) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return 0, nil
}

func (b *DijkstraTransactionBody) Certificates() []common.Certificate {
	return dijkstraCertificates(b.TxCertificates)
}

func (b *DijkstraTransactionBody) Withdrawals() map[*common.Address]*big.Int {
	return dijkstraWithdrawals(b.TxWithdrawals)
}

func (b *DijkstraTransactionBody) AuxDataHash() *common.Blake2b256 {
	return b.TxAuxDataHash
}

func (b *DijkstraTransactionBody) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return b.TxMint
}

func (b *DijkstraTransactionBody) Collateral() []common.TransactionInput {
	return dijkstraTransactionInputs(b.TxCollateral.Items())
}

func (b *DijkstraTransactionBody) RequiredSigners() []common.Blake2b224 {
	return dijkstraRequiredSigners(b.TxGuards)
}

// GuardingCredentials exposes this body's guards to the shared script-purpose
// walk. It is defined on the body rather than only on the transaction so a
// sub-transaction body, which is never a standalone Transaction, contributes
// its own guards and only its own.
func (b *DijkstraTransactionBody) GuardingCredentials() []common.Credential {
	return dijkstraGuardingCredentials(b.TxGuards)
}

func (b *DijkstraTransactionBody) ScriptDataHash() *common.Blake2b256 {
	return b.TxScriptDataHash
}

func (b *DijkstraTransactionBody) ReferenceInputs() []common.TransactionInput {
	return dijkstraReferenceInputs(b.TxReferenceInputs)
}

func (b *DijkstraTransactionBody) CollateralReturn() common.TransactionOutput {
	if b.TxCollateralReturn == nil {
		return nil
	}
	return b.TxCollateralReturn.Output
}

func (b *DijkstraTransactionBody) TotalCollateral() *big.Int {
	return new(big.Int).SetUint64(b.TxTotalCollateral)
}

func (b *DijkstraTransactionBody) VotingProcedures() common.VotingProcedures {
	return b.TxVotingProcedures
}

func (b *DijkstraTransactionBody) ProposalProcedures() []common.ProposalProcedure {
	return dijkstraProposalProcedures(b.TxProposalProcedures)
}

func (b *DijkstraTransactionBody) NetworkId() *uint8 {
	return b.TxNetworkId
}

func (b *DijkstraTransactionBody) CurrentTreasuryValue() *big.Int {
	if b.TxCurrentTreasuryValue == 0 &&
		!b.CurrentTreasuryValuePresent() {
		return nil
	}
	return new(big.Int).SetUint64(b.TxCurrentTreasuryValue)
}

func (b *DijkstraTransactionBody) CurrentTreasuryValuePresent() bool {
	return b.TxCurrentTreasuryValue != 0 ||
		b.TransactionBodyBase.CurrentTreasuryValuePresent()
}

func (b *DijkstraTransactionBody) Donation() *big.Int {
	return new(big.Int).SetUint64(b.TxDonation)
}

func (b *DijkstraTransactionBody) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Alpha(b)
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *DijkstraTransactionBody) Utxorpc() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpc(b)
}

func dijkstraTransactionInputs(
	inputs []shelley.ShelleyTransactionInput,
) []common.TransactionInput {
	ret := make([]common.TransactionInput, 0, len(inputs))
	for _, input := range inputs {
		ret = append(ret, input)
	}
	return ret
}

func dijkstraTransactionOutputs(
	outputs []DijkstraTransactionOutput,
) []common.TransactionOutput {
	ret := make([]common.TransactionOutput, 0, len(outputs))
	for i := range outputs {
		if outputs[i].Output != nil {
			ret = append(ret, outputs[i].Output)
		}
	}
	return ret
}

func dijkstraCertificates(
	certificates []common.CertificateWrapper,
) []common.Certificate {
	ret := make([]common.Certificate, len(certificates))
	for i, cert := range certificates {
		ret[i] = cert.Certificate
	}
	return ret
}

func dijkstraWithdrawals(
	withdrawals map[*common.Address]uint64,
) map[*common.Address]*big.Int {
	if withdrawals == nil {
		return nil
	}
	ret := make(map[*common.Address]*big.Int, len(withdrawals))
	for addr, amount := range withdrawals {
		ret[addr] = new(big.Int).SetUint64(amount)
	}
	return ret
}

// dijkstraGuardingCredentials returns the guard credentials that define
// guarding script purposes. cardano-ledger's getDijkstraScriptsNeeded adds one
// guarding purpose per guard whose credential is a script hash
// (eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/UTxO.hs); key-hash guards
// contribute required signers instead, which dijkstraRequiredSigners handles.
// The whole list is returned because the purpose index is a position in it.
func dijkstraGuardingCredentials(guards *DijkstraGuards) []common.Credential {
	if guards == nil {
		return nil
	}
	return guards.Credentials
}

func dijkstraRequiredSigners(guards *DijkstraGuards) []common.Blake2b224 {
	if guards == nil {
		return nil
	}
	ret := make(
		[]common.Blake2b224,
		0,
		len(guards.KeyHashes)+len(guards.Credentials),
	)
	ret = append(ret, guards.KeyHashes...)
	for _, cred := range guards.Credentials {
		if cred.CredType == common.CredentialTypeAddrKeyHash {
			ret = append(ret, cred.Credential)
		}
	}
	return ret
}

func dijkstraReferenceInputs(
	referenceInputs cbor.SetType[shelley.ShelleyTransactionInput],
) []common.TransactionInput {
	items := referenceInputs.Items()
	ret := make([]common.TransactionInput, len(items))
	for i := range items {
		ret[i] = &items[i]
	}
	return ret
}

func dijkstraProposalProcedures(
	proposalProcedures []DijkstraProposalProcedure,
) []common.ProposalProcedure {
	ret := make([]common.ProposalProcedure, len(proposalProcedures))
	for i, item := range proposalProcedures {
		ret[i] = item
	}
	return ret
}

type DijkstraSubTransactionBody struct {
	common.TransactionBodyBase
	TxInputs                  conway.ConwayTransactionInputSet              `cbor:"0,keyasint,omitempty"`
	TxOutputs                 []DijkstraTransactionOutput                   `cbor:"1,keyasint,omitempty"`
	Ttl                       uint64                                        `cbor:"3,keyasint,omitempty"`
	TxCertificates            []common.CertificateWrapper                   `cbor:"4,keyasint,omitempty"`
	TxWithdrawals             map[*common.Address]uint64                    `cbor:"5,keyasint,omitempty"`
	TxAuxDataHash             *common.Blake2b256                            `cbor:"7,keyasint,omitempty"`
	TxValidityIntervalStart   uint64                                        `cbor:"8,keyasint,omitempty"`
	TxMint                    *common.MultiAsset[common.MultiAssetTypeMint] `cbor:"9,keyasint,omitempty"`
	TxScriptDataHash          *common.Blake2b256                            `cbor:"11,keyasint,omitempty"`
	TxGuards                  *DijkstraGuards                               `cbor:"14,keyasint,omitempty"`
	TxNetworkId               *uint8                                        `cbor:"15,keyasint,omitempty"`
	TxReferenceInputs         cbor.SetType[shelley.ShelleyTransactionInput] `cbor:"18,keyasint,omitempty,omitzero"`
	TxVotingProcedures        common.VotingProcedures                       `cbor:"19,keyasint,omitempty"`
	TxProposalProcedures      []DijkstraProposalProcedure                   `cbor:"20,keyasint,omitempty"`
	TxCurrentTreasuryValue    uint64                                        `cbor:"21,keyasint,omitempty"`
	TxDonation                uint64                                        `cbor:"22,keyasint,omitempty"`
	TxRequiredTopLevelGuards  DijkstraRequiredTopLevelGuards                `cbor:"24,keyasint,omitempty"`
	TxDirectDeposits          DijkstraDirectDeposits                        `cbor:"25,keyasint,omitempty"`
	TxAccountBalanceIntervals DijkstraAccountBalanceIntervals               `cbor:"26,keyasint,omitempty"`
}

func (b *DijkstraSubTransactionBody) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := wireDefiniteForm(wireCbor, bodyOpaquePaths...)
	if err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	type tDijkstraSubTransactionBody DijkstraSubTransactionBody
	var tmp tDijkstraSubTransactionBody
	if _, err := cbor.DecodeLedgerMap(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: decode tDijkstraSubTransactionBody: %w",
			err,
		)
	}
	for idx := range tmp.TxOutputs {
		if err := common.ValidateNativeScriptOutputConstructor(&tmp.TxOutputs[idx], 6); err != nil {
			return fmt.Errorf("transaction output %d: %w", idx, err)
		}
	}
	if err := common.ValidateWithdrawalAddresses(tmp.TxWithdrawals); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := validateDijkstraCertificateTypes(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: validate dijkstra certificate types: %w",
			err,
		)
	}
	if err := common.ValidateCertificateSet(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: common validate certificate set: %w",
			err,
		)
	}
	if err := common.ValidatePoolRegistrationOwners(tmp.TxCertificates); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: common validate pool registration owners: %w",
			err,
		)
	}
	if err := tmp.TxInputs.CheckForDuplicatesAlways(); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: check for duplicates always: %w",
			err,
		)
	}
	if err := tmp.TxReferenceInputs.CheckForDuplicatesAlways(); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: check for duplicates always: %w",
			err,
		)
	}
	if err := checkDuplicateProposalProcedures(tmp.TxProposalProcedures); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: check duplicate proposal procedures: %w",
			err,
		)
	}
	if err := checkMultiAssetEncoding(tmp.TxMint); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: check multi asset encoding: %w",
			err,
		)
	}
	if err := tmp.TxMint.ValidateMintQuantities(); err != nil {
		return fmt.Errorf("mint: %w", err)
	}
	if err := common.ValidateMapFields(
		cborData,
		[]uint{0, 1},
		[]uint{4, 5, 9, 18, 20, 25, 26},
		nil,
		22,
	); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: common validate map fields: %w",
			err,
		)
	}
	*b = DijkstraSubTransactionBody(tmp)
	if err := b.DecodeTransactionBodyFieldPresence(
		cborData,
		b.Ttl,
		b.TxCurrentTreasuryValue != 0,
	); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransactionBody.UnmarshalCBOR: decode DijkstraSubTransactionBody: %w",
			err,
		)
	}
	b.SetCborReference(wireCbor)
	return nil
}

func checkDuplicateProposalProcedures(
	proposalProcedures []DijkstraProposalProcedure,
) error {
	seen := make(map[string]struct{}, len(proposalProcedures))
	for _, procedure := range proposalProcedures {
		encoded, err := cbor.Encode(procedure)
		if err != nil {
			return fmt.Errorf(
				"checkDuplicateProposalProcedures: encode DijkstraProposalProcedure: %w",
				err,
			)
		}
		key := string(encoded)
		if _, exists := seen[key]; exists {
			return errors.New("duplicate member in set")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func (b DijkstraSubTransactionBody) MarshalCBOR() ([]byte, error) {
	// Cached CBOR came from decoding, which already ran these checks, so it is
	// returned as is.
	if b.Cbor() != nil {
		return b.Cbor(), nil
	}
	if err := common.ValidateWithdrawalAddresses(b.TxWithdrawals); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: common validate withdrawal addresses: %w",
			err,
		)
	}
	if err := common.ValidateCertificateSet(b.TxCertificates); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: common validate certificate set: %w",
			err,
		)
	}
	if err := common.ValidatePoolRegistrationOwners(b.TxCertificates); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: common validate pool registration owners: %w",
			err,
		)
	}
	if err := b.TxInputs.CheckForDuplicatesAlways(); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: check for duplicates always: %w",
			err,
		)
	}
	if err := b.TxReferenceInputs.CheckForDuplicatesAlways(); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: check for duplicates always: %w",
			err,
		)
	}
	if err := checkDuplicateProposalProcedures(b.TxProposalProcedures); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: check duplicate proposal procedures: %w",
			err,
		)
	}
	if err := validateDijkstraRequiredTopLevelGuardsForEncoding(
		b.TxRequiredTopLevelGuards,
	); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: validate dijkstra required top level guards for encoding: %w",
			err,
		)
	}
	if err := validateDijkstraAccountBalanceIntervalsForEncoding(
		b.TxAccountBalanceIntervals,
	); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: validate dijkstra account balance intervals for encoding: %w",
			err,
		)
	}
	if err := validateDijkstraDirectDepositsForEncoding(b.TxDirectDeposits); err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: validate dijkstra direct deposits for encoding: %w",
			err,
		)
	}
	type tDijkstraSubTransactionBody DijkstraSubTransactionBody
	encoded, err := cbor.Encode((*tDijkstraSubTransactionBody)(&b))
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraSubTransactionBody.MarshalCBOR: cbor encode: %w",
			err,
		)
	}
	return common.EncodeTransactionBodyFromFieldMap(
		&b,
		encoded,
		0,
		1,
	)
}

// Id returns the transaction id, the hash of the body's CBOR. A body without
// stored CBOR is hashed from its current encoding.
func (b *DijkstraSubTransactionBody) Id() common.Blake2b256 {
	if b.Cbor() != nil {
		// Decoded bodies take this path; it builds no MarshalCBOR method
		// value, which would copy the whole body.
		return b.TransactionBodyBase.Id()
	}
	return common.TransactionBodyId(&b.TransactionBodyBase, b.MarshalCBOR)
}

func (b *DijkstraSubTransactionBody) Inputs() []common.TransactionInput {
	return dijkstraTransactionInputs(b.TxInputs.Items())
}

func (b *DijkstraSubTransactionBody) Outputs() []common.TransactionOutput {
	return dijkstraTransactionOutputs(b.TxOutputs)
}

func (b *DijkstraSubTransactionBody) TTL() uint64 {
	return b.Ttl
}

func (b *DijkstraSubTransactionBody) ValidityIntervalUpperBound() (uint64, bool) {
	return b.Ttl, b.Ttl != 0 || b.ValidityIntervalUpperBoundPresent()
}

func (b *DijkstraSubTransactionBody) ValidityIntervalLowerBound() (uint64, bool) {
	return b.TxValidityIntervalStart,
		b.TxValidityIntervalStart != 0 || b.ValidityIntervalLowerBoundPresent()
}

func (b *DijkstraSubTransactionBody) SetValidityIntervalUpperBound(
	upperBound uint64,
) {
	b.Ttl = upperBound
	b.SetValidityIntervalUpperBoundPresence(true)
}

func (b *DijkstraSubTransactionBody) ClearValidityIntervalUpperBound() {
	b.Ttl = 0
	b.SetValidityIntervalUpperBoundPresence(false)
}

func (b *DijkstraSubTransactionBody) ValidityIntervalStart() uint64 {
	return b.TxValidityIntervalStart
}

func (b *DijkstraSubTransactionBody) NetworkId() *uint8 {
	return b.TxNetworkId
}

func (b *DijkstraSubTransactionBody) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return 0, nil
}

func (b *DijkstraSubTransactionBody) Certificates() []common.Certificate {
	return dijkstraCertificates(b.TxCertificates)
}

func (b *DijkstraSubTransactionBody) Withdrawals() map[*common.Address]*big.Int {
	return dijkstraWithdrawals(b.TxWithdrawals)
}

func (b *DijkstraSubTransactionBody) AuxDataHash() *common.Blake2b256 {
	return b.TxAuxDataHash
}

func (b *DijkstraSubTransactionBody) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return b.TxMint
}

func (b *DijkstraSubTransactionBody) RequiredSigners() []common.Blake2b224 {
	return dijkstraRequiredSigners(b.TxGuards)
}

// GuardingCredentials exposes this sub-transaction's own guards. See the
// comment on DijkstraTransactionBody.GuardingCredentials.
func (b *DijkstraSubTransactionBody) GuardingCredentials() []common.Credential {
	return dijkstraGuardingCredentials(b.TxGuards)
}

func (b *DijkstraSubTransactionBody) ScriptDataHash() *common.Blake2b256 {
	return b.TxScriptDataHash
}

func (b *DijkstraSubTransactionBody) ReferenceInputs() []common.TransactionInput {
	return dijkstraReferenceInputs(b.TxReferenceInputs)
}

func (b *DijkstraSubTransactionBody) VotingProcedures() common.VotingProcedures {
	return b.TxVotingProcedures
}

func (b *DijkstraSubTransactionBody) ProposalProcedures() []common.ProposalProcedure {
	return dijkstraProposalProcedures(b.TxProposalProcedures)
}

func (b *DijkstraSubTransactionBody) CurrentTreasuryValue() *big.Int {
	if b.TxCurrentTreasuryValue == 0 &&
		!b.CurrentTreasuryValuePresent() {
		return nil
	}
	return new(big.Int).SetUint64(b.TxCurrentTreasuryValue)
}

func (b *DijkstraSubTransactionBody) CurrentTreasuryValuePresent() bool {
	return b.TxCurrentTreasuryValue != 0 ||
		b.TransactionBodyBase.CurrentTreasuryValuePresent()
}

func (b *DijkstraSubTransactionBody) Donation() *big.Int {
	return new(big.Int).SetUint64(b.TxDonation)
}

func (b *DijkstraSubTransactionBody) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpcV1Alpha(b)
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (b *DijkstraSubTransactionBody) Utxorpc() (*utxorpc.Tx, error) {
	return common.TransactionBodyToUtxorpc(b)
}

type DijkstraRedeemers struct {
	cbor.DecodeStoreCbor
	Redeemers map[common.RedeemerKey]common.RedeemerValue
}

func (r *DijkstraRedeemers) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := definiteLengthForm(wireCbor, redeemersOpaquePaths...)
	if err != nil {
		return fmt.Errorf(
			"DijkstraRedeemers.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	if len(cborData) == 0 ||
		(cborData[0]&cbor.CborTypeMask) != cbor.CborTypeMap {
		return errors.New("dijkstra redeemers must use map encoding")
	}
	if cborData[0] == 0xbb {
		return errors.New("dijkstra redeemers map has a 64-bit length head")
	}
	var redeemers map[common.RedeemerKey]common.RedeemerValue
	if _, err := cbor.Decode(cborData, &redeemers); err != nil {
		return fmt.Errorf(
			"DijkstraRedeemers.UnmarshalCBOR: decode CBOR map: %w",
			err,
		)
	}
	if len(redeemers) == 0 {
		return errors.New("dijkstra redeemers must not be empty")
	}
	if err := common.ValidateRedeemerTagLimit(
		DijkstraRedeemers{Redeemers: redeemers},
		common.RedeemerTagObserve,
	); err != nil {
		return fmt.Errorf("invalid Dijkstra redeemers: %w", err)
	}
	r.Redeemers = redeemers
	r.SetCbor(wireCbor)
	return nil
}

func (r DijkstraRedeemers) MarshalCBOR() ([]byte, error) {
	if raw := r.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	return cbor.Encode(r.Redeemers)
}

func (r DijkstraRedeemers) Len() int {
	return len(r.Redeemers)
}

func (r DijkstraRedeemers) Iter() iter.Seq2[common.RedeemerKey, common.RedeemerValue] {
	return func(yield func(common.RedeemerKey, common.RedeemerValue) bool) {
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

func (r DijkstraRedeemers) Indexes(tag common.RedeemerTag) []uint {
	ret := []uint{}
	for key := range r.Redeemers {
		if key.Tag == tag {
			ret = append(ret, uint(key.Index))
		}
	}
	return ret
}

func (r DijkstraRedeemers) Value(
	index uint,
	tag common.RedeemerTag,
) common.RedeemerValue {
	redeemerVal, ok := r.Redeemers[common.RedeemerKey{
		Tag:   tag,
		Index: uint32(index), // #nosec G115
	}]
	if ok {
		return redeemerVal
	}
	return common.RedeemerValue{}
}

type DijkstraTransactionWitnessSet struct {
	cbor.DecodeStoreCbor
	VkeyWitnesses      cbor.SetType[common.VkeyWitness]      `cbor:"0,keyasint,omitempty,omitzero"`
	WsNativeScripts    cbor.SetType[common.NativeScript]     `cbor:"1,keyasint,omitempty,omitzero"`
	BootstrapWitnesses cbor.SetType[common.BootstrapWitness] `cbor:"2,keyasint,omitempty,omitzero"`
	WsPlutusV1Scripts  cbor.SetType[common.PlutusV1Script]   `cbor:"3,keyasint,omitempty,omitzero"`
	WsPlutusData       cbor.SetType[common.Datum]            `cbor:"4,keyasint,omitempty,omitzero"`
	WsRedeemers        DijkstraRedeemers                     `cbor:"5,keyasint,omitempty,omitzero"`
	WsPlutusV2Scripts  cbor.SetType[common.PlutusV2Script]   `cbor:"6,keyasint,omitempty,omitzero"`
	WsPlutusV3Scripts  cbor.SetType[common.PlutusV3Script]   `cbor:"7,keyasint,omitempty,omitzero"`
	WsPlutusV4Scripts  cbor.SetType[common.PlutusV4Script]   `cbor:"8,keyasint,omitempty,omitzero"`
}

func (w DijkstraTransactionWitnessSet) MarshalCBOR() ([]byte, error) {
	if raw := w.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	type tDijkstraTransactionWitnessSet DijkstraTransactionWitnessSet
	return cbor.Encode(tDijkstraTransactionWitnessSet(w))
}

func (w *DijkstraTransactionWitnessSet) UnmarshalCBOR(wireCbor []byte) error {
	cborData, err := wireDefiniteForm(wireCbor, witnessSetOpaquePaths...)
	if err != nil {
		return fmt.Errorf(
			"DijkstraTransactionWitnessSet.UnmarshalCBOR: definite length form: %w",
			err,
		)
	}
	if err := cbor.ValidateMapFields(
		cborData,
		[]uint64{},
		[]uint64{0, 1, 2, 3, 4, 5, 6, 7, 8},
	); err != nil {
		return fmt.Errorf("invalid Dijkstra witness set: %w", err)
	}
	type tDijkstraTransactionWitnessSet DijkstraTransactionWitnessSet
	var tmp tDijkstraTransactionWitnessSet
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionWitnessSet.UnmarshalCBOR: decode tDijkstraTransactionWitnessSet: %w",
			err,
		)
	}
	if err := common.ValidateNativeScriptConstructors(tmp.WsNativeScripts.Items(), 6); err != nil {
		return fmt.Errorf(
			"DijkstraTransactionWitnessSet.UnmarshalCBOR: common validate native script constructors: %w",
			err,
		)
	}
	for _, witness := range tmp.BootstrapWitnesses.Items() {
		if len(witness.ChainCode) != 32 {
			return fmt.Errorf(
				"bootstrap witness chain code must be 32 bytes, got %d",
				len(witness.ChainCode),
			)
		}
	}
	// Reject duplicate members in every Dijkstra witness-set encoding, including
	// untagged arrays.
	type duplicateChecker interface {
		CheckForDuplicatesAlways() error
	}
	for _, c := range []duplicateChecker{
		&tmp.VkeyWitnesses,
		&tmp.WsNativeScripts,
		&tmp.BootstrapWitnesses,
		&tmp.WsPlutusV1Scripts,
		&tmp.WsPlutusData,
		&tmp.WsPlutusV2Scripts,
		&tmp.WsPlutusV3Scripts,
		&tmp.WsPlutusV4Scripts,
	} {
		if err := c.CheckForDuplicatesAlways(); err != nil {
			return fmt.Errorf(
				"DijkstraTransactionWitnessSet.UnmarshalCBOR: check for duplicates always: %w",
				err,
			)
		}
	}
	*w = DijkstraTransactionWitnessSet(tmp)
	w.SetCbor(wireCbor)
	return nil
}

func (w DijkstraTransactionWitnessSet) Vkey() []common.VkeyWitness {
	return w.VkeyWitnesses.Items()
}

func (w DijkstraTransactionWitnessSet) Bootstrap() []common.BootstrapWitness {
	return w.BootstrapWitnesses.Items()
}

func (w DijkstraTransactionWitnessSet) NativeScripts() []common.NativeScript {
	return w.WsNativeScripts.Items()
}

func (w DijkstraTransactionWitnessSet) PlutusV1Scripts() []common.PlutusV1Script {
	return w.WsPlutusV1Scripts.Items()
}

func (w DijkstraTransactionWitnessSet) PlutusV2Scripts() []common.PlutusV2Script {
	return w.WsPlutusV2Scripts.Items()
}

func (w DijkstraTransactionWitnessSet) PlutusV3Scripts() []common.PlutusV3Script {
	return w.WsPlutusV3Scripts.Items()
}

func (w DijkstraTransactionWitnessSet) PlutusV4Scripts() []common.PlutusV4Script {
	return w.WsPlutusV4Scripts.Items()
}

func (w DijkstraTransactionWitnessSet) PlutusData() []common.Datum {
	return w.WsPlutusData.Items()
}

func (w DijkstraTransactionWitnessSet) Redeemers() common.TransactionWitnessRedeemers {
	return w.WsRedeemers
}

type DijkstraTransaction struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	Body       DijkstraTransactionBody
	WitnessSet DijkstraTransactionWitnessSet
	TxIsValid  bool
	TxMetadata common.TransactionMetadatum
	auxData    common.AuxiliaryData
}

func (t *DijkstraTransaction) UnmarshalCBOR(cborData []byte) error {
	tmpTx, err := newDijkstraTransactionFromCbor(cborData, true)
	if err != nil {
		return fmt.Errorf(
			"DijkstraTransaction.UnmarshalCBOR: new dijkstra transaction from cbor: %w",
			err,
		)
	}
	*t = *tmpTx
	return nil
}

func (t DijkstraTransaction) Metadata() common.TransactionMetadatum {
	return t.TxMetadata
}

func (t DijkstraTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (DijkstraTransaction) Type() int {
	return TxTypeDijkstra
}

func (t DijkstraTransaction) Hash() common.Blake2b256 {
	return t.Id()
}

func (t DijkstraTransaction) Id() common.Blake2b256 {
	// Atomic cache operations can make their receiver escape. Limit that
	// allocation to the embedded base rather than the whole transaction.
	body := t.Body.TransactionBodyBase
	if body.Cbor() == nil {
		return encodedDijkstraTransactionBodyId(t.Body)
	}
	return body.Id()
}

// encodedDijkstraTransactionBodyId hashes a body with no stored CBOR. It takes
// its own copy so that only this rarely used path lets a body escape.
func encodedDijkstraTransactionBodyId(
	body DijkstraTransactionBody,
) common.Blake2b256 {
	return body.Id()
}

// LeiosHash returns the Blake2b-256 hash of the transaction's CBOR. The value
// is recomputed on every call: it is not memoized on the transaction, because
// era transaction types are copied by value and an in-struct cache cannot be
// populated safely from a shared receiver.
func (t DijkstraTransaction) LeiosHash() common.Blake2b256 {
	return common.Blake2b256Hash(t.Cbor())
}

func (t DijkstraTransaction) Inputs() []common.TransactionInput {
	return t.Body.Inputs()
}

func (t DijkstraTransaction) Outputs() []common.TransactionOutput {
	return t.Body.Outputs()
}

func (t DijkstraTransaction) Fee() *big.Int {
	return t.Body.Fee()
}

func (t DijkstraTransaction) TTL() uint64 {
	return t.Body.TTL()
}

func (t DijkstraTransaction) ValidityIntervalUpperBound() (uint64, bool) {
	return t.Body.ValidityIntervalUpperBound()
}

func (t DijkstraTransaction) ValidityIntervalLowerBound() (uint64, bool) {
	return t.Body.ValidityIntervalLowerBound()
}

func (t DijkstraTransaction) ValidityIntervalStart() uint64 {
	return t.Body.ValidityIntervalStart()
}

func (t DijkstraTransaction) ProtocolParameterUpdates() (uint64, map[common.Blake2b224]common.ProtocolParameterUpdate) {
	return t.Body.ProtocolParameterUpdates()
}

func (t DijkstraTransaction) ReferenceInputs() []common.TransactionInput {
	return t.Body.ReferenceInputs()
}

func (t DijkstraTransaction) Collateral() []common.TransactionInput {
	return t.Body.Collateral()
}

func (t DijkstraTransaction) CollateralReturn() common.TransactionOutput {
	return t.Body.CollateralReturn()
}

func (t DijkstraTransaction) TotalCollateral() *big.Int {
	return t.Body.TotalCollateral()
}

func (t DijkstraTransaction) TotalCollateralPresent() bool {
	return t.Body.TotalCollateralPresent() || t.Body.TxTotalCollateral != 0
}

func (t DijkstraTransaction) Certificates() []common.Certificate {
	return t.Body.Certificates()
}

func (t DijkstraTransaction) Withdrawals() map[*common.Address]*big.Int {
	return t.Body.Withdrawals()
}

func (t DijkstraTransaction) AuxDataHash() *common.Blake2b256 {
	return t.Body.AuxDataHash()
}

func (t DijkstraTransaction) RequiredSigners() []common.Blake2b224 {
	return t.Body.RequiredSigners()
}

func (t DijkstraTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return t.Body.AssetMint()
}

func (t DijkstraTransaction) ScriptDataHash() *common.Blake2b256 {
	return t.Body.ScriptDataHash()
}

func (t DijkstraTransaction) VotingProcedures() common.VotingProcedures {
	return t.Body.VotingProcedures()
}

func (t DijkstraTransaction) ProposalProcedures() []common.ProposalProcedure {
	return t.Body.ProposalProcedures()
}

func (t DijkstraTransaction) CurrentTreasuryValue() *big.Int {
	return t.Body.CurrentTreasuryValue()
}

func (t DijkstraTransaction) CurrentTreasuryValuePresent() bool {
	return t.Body.CurrentTreasuryValuePresent()
}

func (t DijkstraTransaction) Donation() *big.Int {
	return t.Body.Donation()
}

func (t DijkstraTransaction) NetworkId() *uint8 {
	return t.Body.NetworkId()
}

func (t DijkstraTransaction) IsValid() bool {
	return t.TxIsValid
}

func (t DijkstraTransaction) Consumed() []common.TransactionInput {
	if t.IsValid() {
		subTxs := t.Body.TxSubTransactions.Items()
		if len(subTxs) == 0 {
			inputs := t.Inputs()
			if len(inputs) == 0 {
				return nil
			}
			return inputs
		}
		var ret []common.TransactionInput
		for _, subTx := range subTxs {
			ret = append(ret, subTx.Body.Inputs()...)
		}
		return append(ret, t.Inputs()...)
	}
	return t.Collateral()
}

// LedgerEffectLevels returns each sub-transaction body and then the
// top-level body, the order the ledger applies their withdrawals,
// certificates, direct deposits and proposals in, for
// common.BlockLedgerState.
func (t DijkstraTransaction) LedgerEffectLevels() (
	[]common.LedgerEffectLevel,
	error,
) {
	subTxs := t.Body.TxSubTransactions.Items()
	levels := make([]common.LedgerEffectLevel, 0, len(subTxs)+1)
	for idx := range subTxs {
		body := &subTxs[idx].Body
		deposits, err := dijkstraLedgerDirectDeposits(body.TxDirectDeposits)
		if err != nil {
			return nil, fmt.Errorf(
				"DijkstraTransaction.LedgerEffectLevels: dijkstra ledger direct deposits: %w",
				err,
			)
		}
		levels = append(levels, common.LedgerEffectLevel{
			Id:             body.Id(),
			Body:           body,
			DirectDeposits: deposits,
		})
	}
	deposits, err := dijkstraLedgerDirectDeposits(t.Body.TxDirectDeposits)
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraTransaction.LedgerEffectLevels: dijkstra ledger direct deposits: %w",
			err,
		)
	}
	return append(levels, common.LedgerEffectLevel{
		Id:             t.Hash(),
		Body:           &t.Body,
		DirectDeposits: deposits,
	}), nil
}

func dijkstraLedgerDirectDeposits(
	deposits DijkstraDirectDeposits,
) ([]common.DirectDeposit, error) {
	if len(deposits) == 0 {
		return nil, nil
	}
	ret := make([]common.DirectDeposit, 0, len(deposits))
	for _, key := range sortedDijkstraAccountAddresses(deposits) {
		address, err := dijkstraAddressFromKey(key)
		if err != nil {
			return nil, fmt.Errorf(
				"dijkstraLedgerDirectDeposits: dijkstra address from key: %w",
				err,
			)
		}
		credential, err := address.RewardAccountCredential()
		if err != nil {
			return nil, fmt.Errorf(
				"dijkstraLedgerDirectDeposits: reward account credential: %w",
				err,
			)
		}
		ret = append(ret, common.DirectDeposit{
			Credential: credential,
			Amount:     deposits[key],
		})
	}
	return ret, nil
}

func (t DijkstraTransaction) Produced() []common.Utxo {
	if t.IsValid() {
		txId := t.Hash()
		outputCount := 0
		for _, output := range t.Body.TxOutputs {
			if output.Output != nil {
				outputCount++
			}
		}
		ret := make([]common.Utxo, 0, outputCount)
		for _, subTx := range t.Body.TxSubTransactions.Items() {
			subTxId := subTx.Body.Id()
			ret = appendDijkstraProducedOutputs(
				ret, subTxId, subTx.Body.TxOutputs,
			)
		}
		return appendDijkstraProducedOutputs(ret, txId, t.Body.TxOutputs)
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

func appendDijkstraProducedOutputs(
	ret []common.Utxo,
	txId common.Blake2b256,
	outputs []DijkstraTransactionOutput,
) []common.Utxo {
	// Output indices count only outputs retained by Outputs().
	var outputIndex uint32
	for _, output := range outputs {
		if output.Output == nil {
			continue
		}
		ret = append(ret, common.Utxo{
			Id: shelley.ShelleyTransactionInput{
				TxId:        txId,
				OutputIndex: outputIndex,
			},
			Output: output.Output,
		})
		outputIndex++
	}
	return ret
}

func (t DijkstraTransaction) Witnesses() common.TransactionWitnessSet {
	return t.WitnessSet
}

// GuardingCredentials forwards the top-level body's guards, so a script rule
// handed the concrete transaction sees the same guarding purposes as one
// handed a transaction level.
func (t DijkstraTransaction) GuardingCredentials() []common.Credential {
	return t.Body.GuardingCredentials()
}

func (t DijkstraTransaction) SubTransactionWitnessSets() []common.TransactionWitnessSet {
	subTxs := t.Body.TxSubTransactions.Items()
	ret := make([]common.TransactionWitnessSet, 0, len(subTxs))
	for _, subTx := range subTxs {
		ret = append(ret, subTx.WitnessSet)
	}
	return ret
}

func (t DijkstraTransaction) SubTransactionBodies() []common.TransactionBody {
	subTxs := t.Body.TxSubTransactions.Items()
	ret := make([]common.TransactionBody, 0, len(subTxs))
	for idx := range subTxs {
		ret = append(ret, &subTxs[idx].Body)
	}
	return ret
}

func (t DijkstraTransaction) SubTransactionOutputs() []common.TransactionOutput {
	subTxs := t.Body.TxSubTransactions.Items()
	var ret []common.TransactionOutput
	for _, subTx := range subTxs {
		ret = append(ret, subTx.Body.Outputs()...)
	}
	return ret
}

func (t *DijkstraTransaction) MarshalCBOR() ([]byte, error) {
	if cborData := t.DecodeStoreCbor.Cbor(); cborData != nil {
		return cborData, nil
	}
	var aux any
	if t.auxData != nil && len(t.auxData.Cbor()) > 0 {
		aux = cbor.RawMessage(t.auxData.Cbor())
	} else if t.TxMetadata != nil {
		aux = cbor.RawMessage(t.TxMetadata.Cbor())
	}
	return cbor.Encode([]any{t.Body, t.WitnessSet, aux})
}

func (t DijkstraTransaction) Cbor() []byte {
	if cborData := t.DecodeStoreCbor.Cbor(); cborData != nil {
		return cborData[:]
	}
	if t.Body.Cbor() == nil {
		return nil
	}
	cborData, err := t.MarshalCBOR()
	if err != nil {
		panic("CBOR encoding that should never fail has failed: " + err.Error())
	}
	return cborData
}

func (t DijkstraTransaction) UtxorpcV1Alpha() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpcV1Alpha(t)
	if err != nil {
		return nil, fmt.Errorf(
			"failed to convert Dijkstra transaction: %w",
			err,
		)
	}
	return tx, nil
}

// Utxorpc is the legacy conversion. It returns what UtxorpcV1Alpha returns,
// except that nested inputs, outputs and certificates convert through their
// own Utxorpc methods.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (t DijkstraTransaction) Utxorpc() (*utxorpc.Tx, error) {
	tx, err := common.TransactionToUtxorpc(t)
	if err != nil {
		return nil, fmt.Errorf(
			"failed to convert Dijkstra transaction: %w",
			err,
		)
	}
	return tx, nil
}

type DijkstraSubTransaction struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	Body       DijkstraSubTransactionBody
	WitnessSet DijkstraTransactionWitnessSet
	TxMetadata common.TransactionMetadatum
	auxData    common.AuxiliaryData
}

// AuxiliaryData returns the sub-transaction's decoded auxiliary data.
func (t *DijkstraSubTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (t *DijkstraSubTransaction) UnmarshalCBOR(cborData []byte) error {
	var txArray []cbor.RawMessage
	if _, err := cbor.Decode(cborData, &txArray); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransaction.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(txArray) != 3 {
		return fmt.Errorf(
			"invalid Dijkstra sub-transaction: expected 3 components, got %d",
			len(txArray),
		)
	}
	if _, err := cbor.Decode(txArray[0], &t.Body); err != nil {
		return fmt.Errorf("failed to decode sub-transaction body: %w", err)
	}
	if _, err := cbor.Decode(txArray[1], &t.WitnessSet); err != nil {
		return fmt.Errorf(
			"failed to decode sub-transaction witness set: %w",
			err,
		)
	}
	if err := decodeAuxiliaryDataInto(txArray[2], &t.TxMetadata, &t.auxData); err != nil {
		return fmt.Errorf(
			"DijkstraSubTransaction.UnmarshalCBOR: decode auxiliary data into: %w",
			err,
		)
	}
	t.SetCbor(cborData)
	return nil
}

func (t *DijkstraSubTransaction) MarshalCBOR() ([]byte, error) {
	if raw := t.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	var aux any
	if t.auxData != nil && len(t.auxData.Cbor()) > 0 {
		aux = cbor.RawMessage(t.auxData.Cbor())
	} else if t.TxMetadata != nil {
		aux = cbor.RawMessage(t.TxMetadata.Cbor())
	}
	return cbor.Encode([]any{t.Body, t.WitnessSet, aux})
}

func NewDijkstraBlockFromCbor(
	data []byte,
	config ...common.VerifyConfig,
) (*DijkstraBlock, error) {
	var cfg common.VerifyConfig
	if len(config) > 0 {
		cfg = config[0]
	}
	var dijkstraBlock DijkstraBlock
	if _, err := cbor.DecodeExact(data, &dijkstraBlock); err != nil {
		return nil, fmt.Errorf("decode Dijkstra block error: %w", err)
	}
	if !cfg.SkipBodyHashValidation {
		if dijkstraBlock.BlockHeader == nil {
			return nil, errors.New("dijkstra block header is nil")
		}
		expected := dijkstraBlock.BlockHeader.BlockBodyHash()
		var actual common.Blake2b256
		if cfg.AllowCertifiedBlockInlinedTransactions &&
			dijkstraBlock.HasInlinedCertifiedTransactions() {
			onChain, err := dijkstraBlock.OnChainBlockBodyCbor()
			if err != nil {
				return nil, common.NewValidationError(
					common.ValidationErrorTypeBodyHash,
					"failed to rebuild the CertRB's on-chain body during parsing",
					map[string]any{"era": EraNameDijkstra},
					err,
				)
			}
			actual = common.Blake2b256Hash(onChain)
		} else {
			actual = dijkstraBlock.CalculatedBlockBodyHash()
		}
		actualBytes := actual[:]
		expectedBytes := expected[:]
		if len(actualBytes) != len(expectedBytes) ||
			subtle.ConstantTimeCompare(actualBytes, expectedBytes) != 1 {
			return nil, common.NewValidationError(
				common.ValidationErrorTypeBodyHash,
				"Dijkstra block body hash mismatch during parsing",
				map[string]any{
					"era":           EraNameDijkstra,
					"expected_hash": expected.String(),
					"actual_hash":   actual.String(),
				},
				nil,
			)
		}
	}
	return &dijkstraBlock, nil
}

// HasInlinedCertifiedTransactions reports whether the block is a CertRB that
// also has transactions, as sent over node-to-client.
func (b *DijkstraBlock) HasInlinedCertifiedTransactions() bool {
	if b.BlockHeader == nil || b.BlockBody.LeiosCertificate == nil ||
		len(b.BlockBody.Transactions) == 0 {
		return false
	}
	certified, _ := b.BlockHeader.LeiosCertified()
	return certified
}

// OnChainBlockBodyCbor returns the CertRB body without its inlined
// transactions. The header's body hash and size cover these bytes.
//
// NOTE: node-to-client doesn't send these bytes, so they are rebuilt from the
// received body: the transactions field becomes an empty array (0x80) and all
// other bytes stay the same. TestOnChainBlockBodyCborMatchesRealCertRbs checks
// the result against real CertRBs.
func (b *DijkstraBlock) OnChainBlockBodyCbor() ([]byte, error) {
	raw, err := b.BlockBody.MarshalCBOR()
	if err != nil {
		return nil, fmt.Errorf("encode Dijkstra block body: %w", err)
	}
	var fields []cbor.RawMessage
	n, err := cbor.Decode(raw, &fields)
	if err != nil {
		return nil, fmt.Errorf("decode Dijkstra block body fields: %w", err)
	}
	if n != len(raw) {
		return nil, errors.New("dijkstra block body has trailing bytes")
	}
	if len(fields) == 0 {
		return nil, errors.New("dijkstra block body has no fields")
	}
	// The fields sit back to back after the array header, followed by a
	// 0xff break byte when the array is indefinite-length.
	fieldsLen := 0
	for _, field := range fields {
		fieldsLen += len(field)
	}
	trailerLen := 0
	if raw[0] == 0x9f {
		trailerLen = 1
	}
	headerLen := len(raw) - fieldsLen - trailerLen
	if headerLen < 1 {
		return nil, errors.New(
			"dijkstra block body has an invalid array header",
		)
	}
	txsEnd := headerLen + len(fields[0])
	onChain := make([]byte, 0, len(raw)-len(fields[0])+1)
	onChain = append(onChain, raw[:headerLen]...)
	onChain = append(onChain, 0x80)
	onChain = append(onChain, raw[txsEnd:]...)
	return onChain, nil
}

func NewDijkstraBlockHeaderFromCbor(data []byte) (*DijkstraBlockHeader, error) {
	var dijkstraBlockHeader DijkstraBlockHeader
	if _, err := cbor.DecodeExact(data, &dijkstraBlockHeader); err != nil {
		return nil, fmt.Errorf("decode Dijkstra block header error: %w", err)
	}
	return &dijkstraBlockHeader, nil
}

func NewDijkstraTransactionBodyFromCbor(
	data []byte,
) (*DijkstraTransactionBody, error) {
	var dijkstraTx DijkstraTransactionBody
	if _, err := cbor.DecodeExact(data, &dijkstraTx); err != nil {
		return nil, fmt.Errorf(
			"decode Dijkstra transaction body error: %w",
			err,
		)
	}
	return &dijkstraTx, nil
}

func NewDijkstraTransactionFromCbor(data []byte) (*DijkstraTransaction, error) {
	return newDijkstraTransactionFromCbor(data, true)
}

// NewDijkstraTransactionFromCborComponents decodes a Dijkstra transaction
// from an already-decoded top-level transaction array.
func NewDijkstraTransactionFromCborComponents(
	data []byte,
	txArray []cbor.RawMessage,
) (*DijkstraTransaction, error) {
	var decoded []cbor.RawMessage
	if _, err := cbor.DecodeExact(data, &decoded); err != nil {
		return nil, fmt.Errorf(
			"NewDijkstraTransactionFromCborComponents: decode CBOR array: %w",
			err,
		)
	}
	if len(decoded) != len(txArray) {
		return nil, errors.New("transaction components do not match CBOR data")
	}
	for idx := range decoded {
		if !slices.Equal(decoded[idx], txArray[idx]) {
			return nil, errors.New(
				"transaction components do not match CBOR data",
			)
		}
	}
	return newDijkstraTransactionFromCborComponents(data, decoded, true)
}

// newDijkstraTransactionFromCbor applies no transaction size limit. The
// reference decoder does not either (decodeDijkstraTopTx in
// eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/Tx.hs), and no transaction
// decoder in any era does. max_tx_size is a protocol parameter enforced by the
// UTxO rule UtxoValidateMaxTxSizeUtxo, which is registered for Dijkstra in
// rules.go.
func newDijkstraTransactionFromCbor(
	data []byte,
	allowIsValid bool,
) (*DijkstraTransaction, error) {
	var txArray []cbor.RawMessage
	if _, err := cbor.DecodeExact(data, &txArray); err != nil {
		return nil, fmt.Errorf(
			"newDijkstraTransactionFromCbor: decode CBOR array: %w",
			err,
		)
	}
	return newDijkstraTransactionFromCborComponents(data, txArray, allowIsValid)
}

// NewDijkstraBlockTransactionFromCbor decodes a Dijkstra block_transaction.
// Its validity flag is mandatory and follows the auxiliary data. The returned
// transaction owns its CBOR bytes, including views retained by nested fields.
func NewDijkstraBlockTransactionFromCbor(
	data []byte,
) (*DijkstraTransaction, error) {
	return newDijkstraBlockTransactionFromCbor(data)
}

// newDijkstraBlockTransactionFromCbor decodes the Dijkstra block_transaction
// form. Unlike mempool_transaction, its validity flag is mandatory and is the
// final array element.
func newDijkstraBlockTransactionFromCbor(
	data []byte,
) (*DijkstraTransaction, error) {
	var ret DijkstraTransaction
	if err := decodeDijkstraBlockTransactionInto(data, &ret); err != nil {
		return nil, err
	}
	return &ret, nil
}

func decodeDijkstraBlockTransactionInto(
	data []byte,
	ret *DijkstraTransaction,
) error {
	// Nested fields retain CBOR views, so decode them from this transaction's
	// owned encoding rather than from the caller's entire block buffer.
	ret.SetCbor(data)
	txArray, itemCount, err := decodeDijkstraBlockArrayViews(
		ret.Cbor(),
		4,
		true,
	)
	if err != nil {
		return fmt.Errorf(
			"newDijkstraBlockTransactionFromCbor: decode CBOR array: %w",
			err,
		)
	}
	if itemCount != 4 {
		return fmt.Errorf(
			"invalid Dijkstra block transaction: expected 4 components, got %d",
			itemCount,
		)
	}
	txIsValid, err := cbor.DecodeBool(txArray[3])
	if err != nil {
		return fmt.Errorf("failed to decode TxIsValid: %w", err)
	}
	if _, err := cbor.Decode(txArray[0], &ret.Body); err != nil {
		return fmt.Errorf("failed to decode transaction body: %w", err)
	}
	if _, err := cbor.Decode(txArray[1], &ret.WitnessSet); err != nil {
		return fmt.Errorf(
			"failed to decode transaction witness set: %w",
			err,
		)
	}
	if err := decodeAuxiliaryDataInto(
		txArray[2], &ret.TxMetadata, &ret.auxData,
	); err != nil {
		return fmt.Errorf(
			"newDijkstraBlockTransactionFromCbor: decode auxiliary data into: %w",
			err,
		)
	}
	ret.TxIsValid = txIsValid
	return nil
}

func newDijkstraTransactionFromCborComponents(
	data []byte,
	txArray []cbor.RawMessage,
	allowIsValid bool,
) (*DijkstraTransaction, error) {
	var ret DijkstraTransaction
	if len(txArray) != 3 && len(txArray) != 4 {
		return nil, fmt.Errorf(
			"invalid Dijkstra transaction: expected 3 or 4 components, got %d",
			len(txArray),
		)
	}
	if len(txArray) == 4 && !allowIsValid {
		return nil, errors.New(
			"dijkstra transactions in blocks cannot include is_valid",
		)
	}
	if _, err := cbor.Decode(txArray[0], &ret.Body); err != nil {
		return nil, fmt.Errorf("failed to decode transaction body: %w", err)
	}
	if _, err := cbor.Decode(txArray[1], &ret.WitnessSet); err != nil {
		return nil, fmt.Errorf(
			"failed to decode transaction witness set: %w",
			err,
		)
	}
	auxIdx := 2
	if len(txArray) == 4 {
		txIsValid, err := cbor.DecodeBool(txArray[2])
		if err != nil {
			return nil, fmt.Errorf("failed to decode TxIsValid: %w", err)
		}
		if !txIsValid {
			return nil, errors.New(
				"dijkstra transactions cannot encode is_valid=false",
			)
		}
		auxIdx = 3
	}
	ret.TxIsValid = true
	if err := decodeAuxiliaryDataInto(
		txArray[auxIdx],
		&ret.TxMetadata,
		&ret.auxData,
	); err != nil {
		return nil, fmt.Errorf(
			"newDijkstraTransactionFromCborComponents: decode auxiliary data into: %w",
			err,
		)
	}
	ret.SetCbor(data)
	return &ret, nil
}

func decodeAuxiliaryDataInto(
	raw cbor.RawMessage,
	metadata *common.TransactionMetadatum,
	auxData *common.AuxiliaryData,
) error {
	*metadata = nil
	*auxData = nil
	if isCborNull(raw) {
		return nil
	}
	aux, err := common.DecodeAuxiliaryDataForEra(
		raw,
		common.AuxiliaryDataEraDijkstra,
	)
	if err != nil {
		return fmt.Errorf("decode Dijkstra auxiliary data: %w", err)
	}
	*auxData = aux
	md, err := aux.Metadata()
	if err != nil {
		return fmt.Errorf("decode Dijkstra auxiliary metadata: %w", err)
	}
	*metadata = md
	return nil
}

func isCborNull(raw cbor.RawMessage) bool {
	return len(raw) == 1 && raw[0] == 0xf6
}
