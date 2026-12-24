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

package chainsync

import (
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/internal/cborwalk"
)

// WrappedBlock represents a block returned via a NtC RollForward message
type WrappedBlock struct {
	cbor.StructAsArray
	BlockType uint
	BlockCbor cbor.RawMessage
}

// NewWrappedBlock returns a new WrappedBlock
func NewWrappedBlock(blockType uint, blockCbor []byte) *WrappedBlock {
	return &WrappedBlock{
		BlockType: blockType,
		BlockCbor: blockCbor,
	}
}

// WrappedHeader represents a block header returned via NtN RollForward message
type WrappedHeader struct {
	cbor.StructAsArray
	Era        uint
	RawMessage cbor.RawMessage
	byronType  uint
	byronSize  uint
	headerCbor []byte
}

// NewWrappedHeader returns a new WrappedHeader
func NewWrappedHeader(
	era uint,
	byronType uint,
	blockCbor []byte,
) (*WrappedHeader, error) {
	if era == ledger.BlockHeaderTypeByron {
		if err := validateByronBlockType(byronType); err != nil {
			return nil, fmt.Errorf(
				"NewWrappedHeader: validate byron block type: %w",
				err,
			)
		}
	}
	w := &WrappedHeader{
		Era:       era,
		byronType: byronType,
	}
	// Record the original block size for Byron blocks
	if era == ledger.BlockHeaderTypeByron {
		// NOTE: we add 2 to the length to account for the extra CBOR bytes that need to be added
		// when calculating the hash
		w.byronSize = uint(len(blockCbor)) + 2
	}
	// Parse block and extract header
	tmp := []cbor.RawMessage{}
	if _, err := cbor.Decode(blockCbor, &tmp); err != nil {
		return nil, fmt.Errorf(
			"CBOR decode failed in NewWrappedHeader: %w",
			err,
		)
	}
	if len(tmp) == 0 {
		return nil, errors.New("decoded CBOR header is empty")
	}
	w.headerCbor = tmp[0]
	return w, nil
}

func (w *WrappedHeader) UnmarshalCBOR(data []byte) error {
	var tmpHeader struct {
		cbor.StructAsArray
		Era       uint
		HeaderRaw cbor.RawMessage
	}
	if _, err := cbor.Decode(data, &tmpHeader); err != nil {
		return fmt.Errorf("WrappedHeader.UnmarshalCBOR: cbor decode: %w", err)
	}
	w.Era = tmpHeader.Era
	switch w.Era {
	case ledger.BlockHeaderTypeByron:
		wrappedTag, err := cborwalk.ArrayElement(tmpHeader.HeaderRaw, 1)
		if err != nil {
			return fmt.Errorf("wrapped byron header: %w", err)
		}
		if err := cborwalk.RequireTaggedByteString(wrappedTag); err != nil {
			return fmt.Errorf(
				"wrapped byron header tag content must be []byte: %w",
				err,
			)
		}
		var wrappedHeaderByron wrappedHeaderByron
		if _, err := cbor.Decode(tmpHeader.HeaderRaw, &wrappedHeaderByron); err != nil {
			return fmt.Errorf(
				"WrappedHeader.UnmarshalCBOR: decode wrappedHeaderByron: %w",
				err,
			)
		}
		byronType := wrappedHeaderByron.Metadata.Type
		if err := validateByronBlockType(byronType); err != nil {
			return fmt.Errorf(
				"WrappedHeader.UnmarshalCBOR: validate byron block type: %w",
				err,
			)
		}
		w.byronType = byronType
		w.byronSize = wrappedHeaderByron.Metadata.Size
		headerCbor, ok := wrappedHeaderByron.RawHeader.Content.([]byte)
		if !ok {
			return fmt.Errorf(
				"wrapped byron header tag content must be []byte, got %T",
				wrappedHeaderByron.RawHeader.Content,
			)
		}
		w.headerCbor = headerCbor
	default:
		if err := cborwalk.RequireTaggedByteString(tmpHeader.HeaderRaw); err != nil {
			return fmt.Errorf("wrapped header tag content must be []byte: %w", err)
		}
		var tag cbor.Tag
		if _, err := cbor.Decode(tmpHeader.HeaderRaw, &tag); err != nil {
			return fmt.Errorf(
				"WrappedHeader.UnmarshalCBOR: decode cbor.Tag: %w",
				err,
			)
		}
		headerCbor, ok := tag.Content.([]byte)
		if !ok {
			return fmt.Errorf(
				"wrapped header tag content must be []byte, got %T",
				tag.Content,
			)
		}
		w.headerCbor = headerCbor
	}
	return nil
}

func (w *WrappedHeader) MarshalCBOR() ([]byte, error) {
	ret := []any{
		w.Era,
	}
	switch w.Era {
	case ledger.BlockHeaderTypeByron:
		tmp := []any{
			[]any{
				w.byronType,
				w.byronSize,
			},
			cbor.Tag{
				Number:  24,
				Content: w.headerCbor,
			},
		}
		ret = append(ret, tmp)
	default:
		tag := cbor.Tag{
			Number:  24,
			Content: w.headerCbor,
		}
		ret = append(ret, tag)
	}
	cborData, err := cbor.Encode(ret)
	if err != nil {
		return nil, fmt.Errorf(
			"WrappedHeader.MarshalCBOR: encode CBOR array: %w",
			err,
		)
	}
	return cborData, nil
}

// HeaderCbor returns the header CBOR
func (w *WrappedHeader) HeaderCbor() []byte {
	return w.headerCbor
}

// ByronType returns the block type for Byron blocks
func (w *WrappedHeader) ByronType() uint {
	return w.byronType
}

// validateByronBlockType bounds the block type a peer supplies in a Byron
// header's metadata. cardano-ledger's decCBORABlockOrBoundaryHdr accepts only
// 0 (boundary) and 1 (regular) and fails with "Unknown tag in encoded
// HeaderOrBoundary" otherwise; ouroboros-consensus' DecodeDiskDepIx instance
// for (NestedCtxt Header) ByronBlock, which produces this [type, size] pair,
// rejects the same values with DecoderErrorUnknownTag. Without this the value
// reaches RollForwardRawFunc as a block type, unchecked whenever no header
// decode is requested.
func validateByronBlockType(byronType uint) error {
	switch byronType {
	case ledger.BlockTypeByronEbb, ledger.BlockTypeByronMain:
		return nil
	default:
		return fmt.Errorf(
			"invalid byron block type %d: must be %d (EBB) or %d (main)",
			byronType,
			ledger.BlockTypeByronEbb,
			ledger.BlockTypeByronMain,
		)
	}
}

type wrappedHeaderByron struct {
	cbor.StructAsArray
	Metadata struct {
		cbor.StructAsArray
		Type uint
		Size uint
	}
	RawHeader cbor.Tag
}
