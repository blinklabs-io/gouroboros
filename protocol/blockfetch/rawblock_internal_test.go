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

package blockfetch

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger"
	ledgerbyron "github.com/blinklabs-io/gouroboros/ledger/byron"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// TestRawBlockHeaderInfoMatchesTypedDecode is the agreement test between the
// two correlation paths. For any block the typed decoder can handle, reading
// the header directly must produce exactly the point and previous hash the
// decoded block reports, or the raw fallback would correlate ranges by a
// different rule than the normal path.
func TestRawBlockHeaderInfoMatchesTypedDecode(t *testing.T) {
	babbageBlock := ledger.BabbageBlock{
		BlockHeader: &ledger.BabbageBlockHeader{},
	}
	babbageBlock.BlockHeader.Body.BlockNumber = 12345
	babbageBlock.BlockHeader.Body.Slot = 23456
	babbageBlock.BlockHeader.Body.VrfKey = make([]byte, 32)
	babbageBlock.BlockHeader.Body.VrfResult = common.VrfResult{
		Output: make([]byte, 64),
		Proof:  make([]byte, 80),
	}
	babbageBlock.BlockHeader.Body.OpCert.HotVkey = make([]byte, 32)
	babbageBlock.BlockHeader.Body.OpCert.Signature = make([]byte, 64)
	babbageBlock.BlockHeader.Signature = make([]byte, 448)
	babbageCbor, err := cbor.Encode(babbageBlock)
	require.NoError(t, err)
	_, err = cbor.Decode(babbageCbor, &babbageBlock)
	require.NoError(t, err)

	// An encoded zero Blake2b256 is a 32-byte bytestring, not CBOR null, so
	// the case above does not reach the origin branch. Rewrite prev_hash to
	// null to cover it.
	originCbor := withNullPrevHash(t, babbageCbor)
	var originBlock ledger.BabbageBlock
	_, err = cbor.Decode(originCbor, &originBlock)
	require.NoError(t, err)

	type testCase struct {
		name          string
		raw           []byte
		block         ledger.Block
		slotsPerEpoch uint64
	}
	testCases := []testCase{
		// Babbage exercises a 10-field header body with a present prev_hash.
		{name: "babbage", raw: babbageCbor, block: &babbageBlock},
		// The origin case: prev_hash encoded as CBOR null, which the typed
		// header decoder turns into the zero hash.
		{name: "babbage origin", raw: originCbor, block: &originBlock},
	}
	for _, fixture := range testdata.GetTestBlocks() {
		if fixture.Name != "Byron" {
			continue
		}
		block, err := ledger.NewBlockFromCbor(fixture.BlockType, fixture.Cbor)
		require.NoError(t, err)
		testCases = append(testCases, testCase{
			name: "byron main", raw: fixture.Cbor, block: block,
		})
	}
	ebbHex, err := os.ReadFile(filepath.Join(
		"..",
		"chainsync",
		"testdata",
		"byron_ebb_testnet_8f8602837f7c6f8b8867dd1cbc1842cf51a27eaed2c70ef48325d00f8efb320f.hex",
	))
	require.NoError(t, err)
	ebbCbor, err := hex.DecodeString(strings.TrimSpace(string(ebbHex)))
	require.NoError(t, err)
	ebb, err := ledger.NewBlockFromCbor(ledger.BlockTypeByronEbb, ebbCbor)
	require.NoError(t, err)
	testCases = append(testCases, testCase{
		name:          "byron epoch boundary",
		raw:           ebbCbor,
		block:         ebb,
		slotsPerEpoch: 600,
	})
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := rawBlockHeaderInfoFromCbor(
				tc.raw,
				tc.slotsPerEpoch,
			)
			require.NoError(t, err)
			expectedSlot, err := ledgerbyron.SlotNumberFromBlockHeader(
				tc.block.Header(),
				tc.slotsPerEpoch,
			)
			require.NoError(t, err)
			require.Equal(t, expectedSlot, info.point.Slot)
			require.Equal(t, tc.block.Hash().Bytes(), info.point.Hash)
			wantPrev := tc.block.PrevHash()
			require.Equal(t, wantPrev.Bytes(), info.prevHash)
		})
	}
}

// TestRawBlockHeaderInfoRejectsMalformed covers the inputs a hostile or broken
// peer can send. Each must produce an error rather than a panic or a
// zero-valued point that would correlate against an unrelated range.
func TestRawBlockHeaderInfoRejectsMalformed(t *testing.T) {
	headerBody := func(fields ...any) []byte {
		t.Helper()
		encoded, err := cbor.Encode(fields)
		require.NoError(t, err)
		return encoded
	}
	block := func(t *testing.T, header any) []byte {
		t.Helper()
		encoded, err := cbor.Encode([]any{header, []any{}})
		require.NoError(t, err)
		return encoded
	}
	shortBody := headerBody(uint64(1), uint64(2))
	badSlot := headerBody("not-a-slot", "not-a-slot", make([]byte, 32))

	testCases := []struct {
		name string
		raw  []byte
	}{
		{name: "empty", raw: []byte{}},
		{name: "not an array", raw: []byte{0x01}},
		{
			name: "empty block array",
			raw:  func() []byte { b, _ := cbor.Encode([]any{}); return b }(),
		},
		{
			name: "header not an array",
			raw:  block(t, uint64(1)),
		},
		{
			name: "header body not an array",
			raw:  block(t, []any{uint64(1), []byte{}}),
		},
		{
			name: "header body too short",
			raw:  block(t, []any{cbor.RawMessage(shortBody), []byte{}}),
		},
		{
			name: "slot not an integer",
			raw:  block(t, []any{cbor.RawMessage(badSlot), []byte{}}),
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rawBlockHeaderInfoFromCbor(tc.raw, 0)
			require.Error(t, err)
		})
	}
}

func TestRawBlockHeaderInfoDoesNotAllocateUnusedBlockFields(t *testing.T) {
	header := []any{
		[]any{uint64(1), uint64(2), make([]byte, 32)},
		[]byte{},
	}
	minimalRaw, err := cbor.Encode([]any{header})
	require.NoError(t, err)
	blockFields := make([]any, 4096)
	blockFields[0] = header
	for i := 1; i < len(blockFields); i++ {
		blockFields[i] = nil
	}
	largeRaw, err := cbor.Encode(blockFields)
	require.NoError(t, err)

	parseAllocs := func(raw []byte) float64 {
		var parseErr error
		allocs := testing.AllocsPerRun(1, func() {
			_, parseErr = rawBlockHeaderInfoFromCbor(raw, 0)
		})
		require.NoError(t, parseErr)
		return allocs
	}
	minimalAllocs := parseAllocs(minimalRaw)
	largeAllocs := parseAllocs(largeRaw)
	require.LessOrEqual(t, largeAllocs-minimalAllocs, float64(8))
}

// withNullPrevHash rewrites a block's header-body prev_hash to CBOR null,
// producing the encoding an origin header uses.
func withNullPrevHash(t *testing.T, raw []byte) []byte {
	t.Helper()
	var blockElems []cbor.RawMessage
	_, err := cbor.Decode(raw, &blockElems)
	require.NoError(t, err)
	require.NotEmpty(t, blockElems)
	var headerElems []cbor.RawMessage
	_, err = cbor.Decode(blockElems[0], &headerElems)
	require.NoError(t, err)
	require.NotEmpty(t, headerElems)
	var bodyElems []cbor.RawMessage
	_, err = cbor.Decode(headerElems[0], &bodyElems)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(bodyElems), blockHeaderBodyMinFields)
	bodyElems[2] = cbor.RawMessage{0xf6}
	headerBody, err := cbor.Encode(bodyElems)
	require.NoError(t, err)
	headerElems[0] = headerBody
	header, err := cbor.Encode(headerElems)
	require.NoError(t, err)
	blockElems[0] = header
	out, err := cbor.Encode(blockElems)
	require.NoError(t, err)
	return out
}

// dijkstraBlockWithBody wraps the Musashi header in a block whose body is
// [transactions, leios_certificate, peras_certificate], so the layout is
// current and only the field under test varies.
func dijkstraBlockWithBody(t *testing.T, txCount int, cert any) []byte {
	t.Helper()
	hexData, err := os.ReadFile(filepath.Join(
		"..", "..", "ledger", "dijkstra", "testdata",
		"musashi_dijkstra_block.hex",
	))
	require.NoError(t, err)
	fixture, err := hex.DecodeString(strings.TrimSpace(string(hexData)))
	require.NoError(t, err)
	var parts []cbor.RawMessage
	_, err = cbor.Decode(fixture, &parts)
	require.NoError(t, err)
	require.NotEmpty(t, parts)

	// [{0: [], 1: [], 2: 0}, {}, null, true]
	tx := []byte{
		0x84, 0xa3, 0x00, 0x80, 0x01, 0x80, 0x02, 0x00, 0xa0, 0xf6, 0xf5,
	}
	txs := []byte{
		0x9a, byte(txCount >> 24), byte(txCount >> 16),
		byte(txCount >> 8), byte(txCount),
	}
	txs = append(txs, bytes.Repeat(tx, txCount)...)
	certCbor, err := cbor.Encode(cert)
	require.NoError(t, err)
	body := append([]byte{0x83}, txs...)
	body = append(body, certCbor...)
	body = append(body, 0xf6)
	header := []byte(parts[0])
	block := []byte{0x82}
	block = append(block, header...)
	return append(block, body...)
}

// dijkstraBlockWithRawFields is dijkstraBlockWithBody with the Leios and
// Peras certificate fields given as encoded CBOR.
func dijkstraBlockWithRawFields(t *testing.T, leios, peras []byte) []byte {
	t.Helper()
	valid := dijkstraBlockWithBody(t, 0, nil)
	// The body ends [<empty tx list>, null, null].
	require.Equal(
		t,
		[]byte{0x83, 0x9a, 0, 0, 0, 0, 0xf6, 0xf6},
		valid[len(valid)-8:],
	)
	return slices.Concat(valid[:len(valid)-2], leios, peras)
}

// chunkedBytes encodes b as an indefinite-length byte string of two chunks.
func chunkedBytes(b []byte) []byte {
	head := len(b) / 2
	chunk := func(p []byte) []byte {
		out, err := cbor.Encode(p)
		if err != nil {
			panic(err)
		}
		return out
	}
	return slices.Concat(
		[]byte{0x5f}, chunk(b[:head]), chunk(b[head:]), []byte{0xff},
	)
}

// A chunked byte string in the Leios signers or the Peras certificate is an
// encoding the ledger does not accept: the decoder read the whole layout, so
// the block must not take the raw fallback, where a tampered body would skip
// the body-hash check.
func TestBlockLayoutRepresentableKeepsChunkedByteRejection(t *testing.T) {
	t.Parallel()
	signers := []byte{0x01, 0x02}
	aggregate := make([]byte, common.LeiosBlsSignatureSize)
	byteString := func(b []byte) []byte {
		out, err := cbor.Encode(b)
		require.NoError(t, err)
		return out
	}
	cases := map[string][]byte{
		"chunked peras certificate": dijkstraBlockWithRawFields(
			t,
			[]byte{0xf6},
			chunkedBytes([]byte{0x01, 0x02, 0x03, 0x04}),
		),
		"chunked leios signers": dijkstraBlockWithRawFields(
			t,
			slices.Concat(
				[]byte{0x82},
				chunkedBytes(signers),
				byteString(aggregate),
			),
			[]byte{0xf6},
		),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := ledger.NewBlockFromCbor(
				ledger.BlockTypeDijkstra,
				raw,
				common.VerifyConfig{
					SkipBodyHashValidation: true,
					SkipHeaderValidation:   true,
				},
			)
			require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
			require.ErrorContains(t, err, "definite-length")
			require.True(t, blockLayoutRepresentable(ledger.BlockTypeDijkstra, raw))
		})
	}
}

// dijkstraBlockWithTx is a Dijkstra block whose body holds the one encoded
// transaction tx.
func dijkstraBlockWithTx(t *testing.T, tx []byte) []byte {
	t.Helper()
	valid := dijkstraBlockWithBody(t, 0, nil)
	// The body ends [<empty tx list>, null, null].
	require.Equal(
		t,
		[]byte{0x83, 0x9a, 0, 0, 0, 0, 0xf6, 0xf6},
		valid[len(valid)-8:],
	)
	return slices.Concat(
		valid[:len(valid)-8],
		[]byte{0x83, 0x81},
		tx,
		[]byte{0xf6, 0xf6},
	)
}

// A chunked key hash, require-guard credential hash or reference script byte
// string inside a transaction is an encoding the ledger does not accept. The
// decoder read the whole layout, so the block must not take the raw fallback.
func TestBlockLayoutRepresentableKeepsChunkedTransactionByteRejection(
	t *testing.T,
) {
	t.Parallel()
	byteString := func(b []byte) []byte {
		out, err := cbor.Encode(b)
		require.NoError(t, err)
		return out
	}
	hash := bytes.Repeat([]byte{0xab}, common.Blake2b224Size)
	// tx is [{0: [], 1: [], 2: 0}, witnessSet, null, true].
	withWitnessSet := func(witnessSet []byte) []byte {
		return slices.Concat(
			[]byte{0x84, 0xa3, 0x00, 0x80, 0x01, 0x80, 0x02, 0x00},
			witnessSet,
			[]byte{0xf6, 0xf5},
		)
	}
	// {1: [script]}
	nativeScript := func(script []byte) []byte {
		return withWitnessSet(slices.Concat([]byte{0xa1, 0x01, 0x81}, script))
	}
	// A transaction with one output carrying the reference script field.
	withScriptRef := func(scriptRef []byte) []byte {
		address := slices.Concat(
			[]byte{0x58, 0x1d, 0x61},
			bytes.Repeat([]byte{0x11}, 28),
		)
		output := slices.Concat(
			[]byte{0xa3, 0x00}, address, []byte{0x01, 0x00, 0x03},
			[]byte{0xd8, 0x18}, byteString(scriptRef),
		)
		input := slices.Concat(
			[]byte{0x82}, byteString(bytes.Repeat([]byte{0x22}, 32)), []byte{0x00},
		)
		return slices.Concat(
			[]byte{0x84, 0xa3, 0x00, 0x81}, input,
			[]byte{0x01, 0x81}, output, []byte{0x02, 0x00},
			[]byte{0xa0, 0xf6, 0xf5},
		)
	}
	cases := map[string]func(encode func([]byte) []byte) []byte{
		"native script key hash": func(e func([]byte) []byte) []byte {
			return nativeScript(slices.Concat([]byte{0x82, 0x00}, e(hash)))
		},
		"require-guard credential hash": func(e func([]byte) []byte) []byte {
			return nativeScript(
				slices.Concat([]byte{0x82, 0x06, 0x82, 0x01}, e(hash)),
			)
		},
		"reference script bytes": func(e func([]byte) []byte) []byte {
			return withScriptRef(
				slices.Concat([]byte{0x82, 0x03}, e([]byte{1, 2, 3, 4})),
			)
		},
	}
	verify := common.VerifyConfig{
		SkipBodyHashValidation: true,
		SkipHeaderValidation:   true,
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			valid := dijkstraBlockWithTx(t, build(byteString))
			_, err := ledger.NewBlockFromCbor(
				ledger.BlockTypeDijkstra, valid, verify,
			)
			require.NoError(t, err)
			require.True(t, blockLayoutRepresentable(ledger.BlockTypeDijkstra, valid))

			raw := dijkstraBlockWithTx(t, build(chunkedBytes))
			_, err = ledger.NewBlockFromCbor(ledger.BlockTypeDijkstra, raw, verify)
			require.ErrorContains(t, err, "definite-length")
			require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
			require.True(t, blockLayoutRepresentable(ledger.BlockTypeDijkstra, raw))
		})
	}
}

// A body that breaks a CDDL bound was read in full, so its rejection is a
// validation verdict and the block must not take the raw fallback.
func TestBlockLayoutRepresentableBoundViolation(t *testing.T) {
	t.Parallel()
	cases := map[string][]byte{
		"transaction count over the limit": dijkstraBlockWithBody(
			t, 65536, nil,
		),
		"signer bitfield over the limit": dijkstraBlockWithBody(
			t, 0, []any{
				make([]byte, common.MaxLeiosSignerBitfieldSize+1),
				make([]byte, common.LeiosBlsSignatureSize),
			},
		),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := ledger.NewBlockFromCbor(
				ledger.BlockTypeDijkstra,
				raw,
				common.VerifyConfig{
					SkipBodyHashValidation: true,
					SkipHeaderValidation:   true,
				},
			)
			require.True(t, blockLayoutRepresentable(ledger.BlockTypeDijkstra, raw))
			require.ErrorIs(t, err, common.ErrDecodeBoundExceeded)
		})
	}
}

// Controls: a layout the decoder cannot read stays eligible for the raw
// fallback, and a block at the bound is representable.
func TestBlockLayoutRepresentableControls(t *testing.T) {
	t.Parallel()
	atLimit := dijkstraBlockWithBody(t, 65535, nil)
	require.True(t, blockLayoutRepresentable(ledger.BlockTypeDijkstra, atLimit))

	// The pre-respin fixture has a 2-component body.
	hexData, err := os.ReadFile(filepath.Join(
		"..", "..", "ledger", "dijkstra", "testdata",
		"musashi_dijkstra_block.hex",
	))
	require.NoError(t, err)
	fixture, err := hex.DecodeString(strings.TrimSpace(string(hexData)))
	require.NoError(t, err)
	require.False(t, blockLayoutRepresentable(ledger.BlockTypeDijkstra, fixture))
}

// A Conway block the decoder read in full but refused for an encoding the
// ledger does not accept, here tag 55799 on a transaction body, keeps its
// rejection: it must not reach the raw fallback, where a tampered body would
// skip the body-hash check.
func TestBlockLayoutRepresentableKeepsEncodingRejection(t *testing.T) {
	t.Parallel()
	blockCbor, err := hex.DecodeString(strings.TrimSpace(testdata.ConwayBlockHex))
	require.NoError(t, err)
	var components []cbor.RawMessage
	_, err = cbor.Decode(blockCbor, &components)
	require.NoError(t, err)
	if len(components) < 2 {
		t.Fatalf("block has %d components", len(components))
	}
	var bodies []cbor.RawMessage
	_, err = cbor.Decode(components[1], &bodies)
	require.NoError(t, err)
	if len(bodies) == 0 {
		t.Fatal("block has no transaction bodies")
	}
	bodies[0] = append([]byte{0xd9, 0xd9, 0xf7}, bodies[0]...)
	components[1], err = cbor.Encode(bodies)
	require.NoError(t, err)
	tagged, err := cbor.Encode(components)
	require.NoError(t, err)

	_, err = ledger.NewBlockFromCbor(
		ledger.BlockTypeConway,
		tagged,
		common.VerifyConfig{
			SkipBodyHashValidation: true,
			SkipHeaderValidation:   true,
		},
	)
	require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
	require.True(t, blockLayoutRepresentable(ledger.BlockTypeConway, tagged))
}
