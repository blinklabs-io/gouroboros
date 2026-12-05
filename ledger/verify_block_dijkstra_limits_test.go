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

package ledger_test

import (
	"encoding/hex"
	"errors"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/kes"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/require"
)

func dijkstraBlockLimitWitnesses(
	exUnits common.ExUnits,
) dijkstra.DijkstraTransactionWitnessSet {
	return dijkstra.DijkstraTransactionWitnessSet{
		WsRedeemers: dijkstra.DijkstraRedeemers{
			Redeemers: map[common.RedeemerKey]common.RedeemerValue{
				{Tag: common.RedeemerTagGuarding, Index: 0}: {
					Data: common.Datum{
						Data: data.NewInteger(big.NewInt(0)),
					},
					ExUnits: exUnits,
				},
			},
		},
	}
}

func dijkstraBlockLimitExUnitsTx(
	topLevel common.ExUnits,
	subtransaction common.ExUnits,
) dijkstra.DijkstraTransaction {
	return dijkstra.DijkstraTransaction{
		Body: dijkstra.DijkstraTransactionBody{
			TxSubTransactions: cbor.NewSetType(
				[]dijkstra.DijkstraSubTransaction{{
					WitnessSet: dijkstraBlockLimitWitnesses(subtransaction),
				}},
				true,
			),
		},
		WitnessSet: dijkstraBlockLimitWitnesses(topLevel),
		TxIsValid:  true,
	}
}

// signedDijkstraLimitsHeader builds a 12-field Dijkstra header whose VRF proof,
// operational certificate and KES signature are valid for
// blockLimitsTestEta0Hex. The Conway fixture's own signatures cannot be reused:
// the current header body has two more fields, so its KES signature no longer
// covers the body. Only the slot and block number are taken from the fixture.
func signedDijkstraLimitsHeader(t *testing.T) *dijkstra.DijkstraBlockHeader {
	t.Helper()
	return signedDijkstraTestHeader(t, nil)
}

// signedDijkstraTestHeader is signedDijkstraLimitsHeader with customize applied
// to the header before it is signed, so a test can set the previous hash and
// the Leios header fields and still pass the VRF and KES checks.
func signedDijkstraTestHeader(
	t *testing.T,
	customize func(*dijkstra.DijkstraBlockHeader),
) *dijkstra.DijkstraBlockHeader {
	t.Helper()
	fixtureCbor, err := hex.DecodeString(blockLimitsTestHeaderHex)
	require.NoError(t, err)
	fixture, err := ledger.NewBlockHeaderFromCbor(
		ledger.BlockTypeConway,
		fixtureCbor,
	)
	require.NoError(t, err)
	slot := fixture.SlotNumber()
	signing := newBlockLimitsSigningMaterial(t, slot)
	header := &dijkstra.DijkstraBlockHeader{
		BabbageBlockHeader: babbage.BabbageBlockHeader{
			Body: babbage.BabbageBlockHeaderBody{
				BlockNumber: fixture.BlockNumber(),
				Slot:        slot,
				IssuerVkey:  signing.coldVkey,
				VrfKey:      signing.vrfVkey,
				VrfResult: common.VrfResult{
					Output: signing.vrfOutput,
					Proof:  signing.vrfProof,
				},
				OpCert: babbage.BabbageOpCert{
					HotVkey:        signing.kesVkey,
					SequenceNumber: 0,
					KesPeriod:      signing.kesPeriod,
					Signature:      signing.opCertSignature,
				},
				ProtoVersion: babbage.BabbageProtoVersion{
					Major: dijkstra.MinProtocolVersionDijkstra,
				},
			},
			Signature: make([]byte, kes.CardanoKesSignatureSize),
		},
	}
	if customize != nil {
		customize(header)
	}
	unsigned, err := header.MarshalCBOR()
	require.NoError(t, err)
	var top []cbor.RawMessage
	_, err = cbor.Decode(unsigned, &top)
	require.NoError(t, err)
	require.Len(t, top, 2)
	kesSig, err := kes.Sign(signing.kesSkey, 0, top[0])
	require.NoError(t, err)
	header.Signature = kesSig
	signed, err := header.MarshalCBOR()
	require.NoError(t, err)
	decoded := &dijkstra.DijkstraBlockHeader{}
	_, err = cbor.Decode(signed, decoded)
	require.NoError(t, err)
	return decoded
}

func buildDijkstraLimitsTestBlock(
	t *testing.T,
	txs []dijkstra.DijkstraTransaction,
) ledger.Block {
	return buildDijkstraLimitsTestBlockWithDeclaredSize(
		t,
		txs,
		func(actual uint64) uint64 { return actual },
	)
}

func buildDijkstraLimitsTestBlockWithDeclaredSize(
	t *testing.T,
	txs []dijkstra.DijkstraTransaction,
	declaredSize func(uint64) uint64,
) ledger.Block {
	return buildDijkstraLimitsTestBlockWithOptions(
		t,
		txs,
		declaredSize,
		nil,
	)
}

func buildDijkstraLimitsTestBlockWithOptions(
	t *testing.T,
	txs []dijkstra.DijkstraTransaction,
	declaredSize func(uint64) uint64,
	customizeHeader func(*dijkstra.DijkstraBlockHeader),
) ledger.Block {
	t.Helper()
	body := dijkstra.DijkstraBlockBody{Transactions: txs}
	bodyCbor, err := cbor.Encode(body)
	require.NoError(t, err)
	dijkstraHeader := signedDijkstraTestHeader(t, func(
		header *dijkstra.DijkstraBlockHeader,
	) {
		header.Body.BlockBodySize = declaredSize(uint64(len(bodyCbor)))
		header.Body.BlockBodyHash = common.Blake2b256Hash(bodyCbor)
		if customizeHeader != nil {
			customizeHeader(header)
		}
	})

	crafted := &dijkstra.DijkstraBlock{
		BlockHeader: dijkstraHeader,
		BlockBody:   body,
	}
	blockCbor, err := cbor.Encode(crafted)
	require.NoError(t, err)
	decoded, err := ledger.NewBlockFromCbor(
		ledger.BlockTypeDijkstra,
		blockCbor,
		common.VerifyConfig{SkipBodyHashValidation: true},
	)
	require.NoError(t, err)
	return decoded
}

func TestVerifyBlockDijkstraBodySizeMatchesSignedHeader(t *testing.T) {
	block := buildDijkstraLimitsTestBlockWithDeclaredSize(
		t,
		nil,
		func(actual uint64) uint64 { return actual + 1 },
	)
	valid, _, _, _, err := ledger.VerifyBlock(
		block,
		blockLimitsTestEta0Hex,
		blockLimitsTestSlotsPerKesPeriod,
		common.VerifyConfig{
			MaxKesEvolutions:          62,
			SkipTransactionValidation: true,
			SkipStakePoolValidation:   true,
			SkipBlockLimitsValidation: true,
		},
	)
	require.False(t, valid)
	require.ErrorIs(t, err, common.ErrBlockBodySizeMismatch)
}

func TestVerifyBlockDijkstraExUnitsIncludesEveryTransactionLevel(
	t *testing.T,
) {
	block := buildDijkstraLimitsTestBlock(
		t,
		[]dijkstra.DijkstraTransaction{
			dijkstraBlockLimitExUnitsTx(
				common.ExUnits{Memory: 5, Steps: 7},
				common.ExUnits{Memory: 11, Steps: 13},
			),
			dijkstraBlockLimitExUnitsTx(
				common.ExUnits{Memory: 17, Steps: 19},
				common.ExUnits{Memory: 23, Steps: 29},
			),
		},
	)
	wantTotal := common.ExUnits{Memory: 56, Steps: 68}
	tests := []struct {
		name      string
		max       common.ExUnits
		wantError bool
	}{
		{name: "below limit", max: common.ExUnits{Memory: 57, Steps: 69}},
		{name: "at limit", max: wantTotal},
		{
			name:      "over limit",
			max:       common.ExUnits{Memory: 55, Steps: 67},
			wantError: true,
		},
		{
			name:      "zero memory limit",
			max:       common.ExUnits{Steps: wantTotal.Steps},
			wantError: true,
		},
		{
			name:      "zero steps limit",
			max:       common.ExUnits{Memory: wantTotal.Memory},
			wantError: true,
		},
		{name: "zero limit", max: common.ExUnits{}, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pp := &dijkstra.DijkstraProtocolParameters{
				ConwayProtocolParameters: conway.ConwayProtocolParameters{
					MaxBlockExUnits: test.max,
				},
			}
			valid, _, _, _, err := ledger.VerifyBlock(
				block,
				blockLimitsTestEta0Hex,
				blockLimitsTestSlotsPerKesPeriod,
				common.VerifyConfig{
					MaxKesEvolutions:          62,
					SkipBodyHashValidation:    true,
					SkipTransactionValidation: true,
					SkipStakePoolValidation:   true,
					ProtocolParameters:        pp,
				},
			)
			if !test.wantError {
				require.NoError(t, err)
				require.True(t, valid)
				return
			}
			require.False(t, valid)
			var target common.BlockExUnitsTooBigError
			require.ErrorAs(t, err, &target)
			require.Equal(t, wantTotal, target.TotalExUnits)
		})
	}
}

func TestVerifyBlockDijkstraZeroExUnitsAtZeroLimit(t *testing.T) {
	block := buildDijkstraLimitsTestBlock(
		t,
		[]dijkstra.DijkstraTransaction{{TxIsValid: true}},
	)
	pp := &dijkstra.DijkstraProtocolParameters{}
	valid, _, _, _, err := ledger.VerifyBlock(
		block,
		blockLimitsTestEta0Hex,
		blockLimitsTestSlotsPerKesPeriod,
		common.VerifyConfig{
			MaxKesEvolutions:          62,
			SkipBodyHashValidation:    true,
			SkipTransactionValidation: true,
			SkipStakePoolValidation:   true,
			ProtocolParameters:        pp,
		},
	)
	require.NoError(t, err)
	require.True(t, valid)
}

func TestVerifyBlockDijkstraHeaderLimitExcludesOuterArray(t *testing.T) {
	block := buildDijkstraLimitsTestBlockWithOptions(
		t,
		nil,
		func(actual uint64) uint64 { return actual },
		func(header *dijkstra.DijkstraBlockHeader) {
			header.LeiosHeaderExtension = []cbor.RawMessage{{0xf4}, {0xf6}}
		},
	)
	var blockTop []cbor.RawMessage
	_, err := cbor.Decode(block.Cbor(), &blockTop)
	require.NoError(t, err)
	require.NotEmpty(t, blockTop)
	var headerTop []cbor.RawMessage
	_, err = cbor.Decode(blockTop[0], &headerTop)
	require.NoError(t, err)
	require.Len(t, headerTop, 2)

	indefiniteHeader := []byte{0x9f}
	indefiniteHeader = append(indefiniteHeader, headerTop[0]...)
	indefiniteHeader = append(indefiniteHeader, headerTop[1]...)
	indefiniteHeader = append(indefiniteHeader, 0xff)
	blockTop[0] = indefiniteHeader
	indefiniteBlockCbor, err := cbor.Encode(blockTop)
	require.NoError(t, err)
	indefiniteBlock, err := ledger.NewBlockFromCbor(
		ledger.BlockTypeDijkstra,
		indefiniteBlockCbor,
		common.VerifyConfig{SkipBodyHashValidation: true},
	)
	require.NoError(t, err)
	header := indefiniteBlock.Header().(*dijkstra.DijkstraBlockHeader)
	signatureCbor, err := cbor.Encode(header.Signature)
	require.NoError(t, err)
	framingSize := uint64(len(signatureCbor) - len(header.Signature))
	require.Equal(
		t,
		header.HeaderSize()+2+framingSize,
		uint64(len(header.Cbor())),
	)

	for _, test := range []struct {
		name      string
		limit     uint64
		wantError bool
	}{
		{name: "below", limit: header.HeaderSize() - 1, wantError: true},
		{name: "at", limit: header.HeaderSize()},
		{name: "above", limit: header.HeaderSize() + 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			pp := &dijkstra.DijkstraProtocolParameters{
				ConwayProtocolParameters: conway.ConwayProtocolParameters{
					MaxBlockHeaderSize: uint(test.limit),
				},
			}
			valid, _, _, _, err := ledger.VerifyBlock(
				indefiniteBlock,
				blockLimitsTestEta0Hex,
				blockLimitsTestSlotsPerKesPeriod,
				common.VerifyConfig{
					MaxKesEvolutions:          62,
					SkipBodyHashValidation:    true,
					SkipTransactionValidation: true,
					SkipStakePoolValidation:   true,
					ProtocolParameters:        pp,
				},
			)
			if !test.wantError {
				require.NoError(t, err)
				require.True(t, valid)
				return
			}
			require.False(t, valid)
			var sizeErr common.BlockHeaderSizeTooBigError
			require.True(t, errors.As(err, &sizeErr))
		})
	}
}
