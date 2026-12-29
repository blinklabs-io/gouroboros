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
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// The reference ledger's decodeBytes accepts only definite-length byte
// strings in every protocol version, so a Dijkstra block or transaction that
// holds a chunked byte string anywhere except Plutus data and metadata is
// refused. Both rejection messages contain this text.
const definiteBytesError = "definite-length byte string"

// byteString encodes b as a definite-length byte string.
func byteString(b []byte) []byte {
	return append(appendCBORHead(nil, 2, uint64(len(b))), b...)
}

// chunkedByteString encodes b as an indefinite-length byte string made of
// two definite chunks (one when b has a single byte).
func chunkedByteString(b []byte) []byte {
	out := []byte{0x5f}
	if len(b) > 1 {
		half := len(b) / 2
		out = append(out, byteString(b[:half])...)
		out = append(out, byteString(b[half:])...)
	} else {
		out = append(out, byteString(b)...)
	}
	return append(out, 0xff)
}

func testKeyHash() []byte {
	return bytes.Repeat([]byte{0xab}, common.Blake2b224Size)
}

// byteItem is a definite-length byte string found in an encoding.
type byteItem struct {
	start, end int
	payload    []byte
	// exempt marks bytes inside Plutus data or metadata, which the reference
	// ledger reads with decoders that accept chunked byte strings.
	exempt bool
}

// collectByteItems appends every definite-length byte string of the item at
// raw[off:] to out and returns the offset just past the item. The children of
// an exempt item are exempt.
func collectByteItems(
	t *testing.T,
	raw []byte,
	off int,
	exempt bool,
	out *[]byteItem,
) int {
	t.Helper()
	major, info, arg, headLen, err := readCBORHead(raw, off)
	require.NoError(t, err)
	pos := off + headLen
	switch major {
	case 2:
		if info == 31 {
			end, err := skipCBORItem(raw, off)
			require.NoError(t, err)
			return end
		}
		end := pos + int(arg)
		*out = append(*out, byteItem{
			start:   off,
			end:     end,
			payload: raw[pos:end],
			exempt:  exempt,
		})
		return end
	case 3:
		return pos + int(arg)
	case 6:
		return collectByteItems(t, raw, pos, exempt, out)
	case 4, 5:
		items := int(arg)
		if major == 5 {
			items *= 2
		}
		for i := 0; info == 31 || i < items; i++ {
			if info == 31 && raw[pos] == 0xff {
				return pos + 1
			}
			pos = collectByteItems(t, raw, pos, exempt, out)
		}
		return pos
	default:
		return pos
	}
}

// containerHead reads the array or map head at raw[off:]. It returns the
// number of entries (pairs for a map), whether the container is
// indefinite-length, and the offset of the first entry.
func containerHead(
	t *testing.T,
	raw []byte,
	off int,
	wantMajor byte,
) (int, bool, int) {
	t.Helper()
	major, info, arg, headLen, err := readCBORHead(raw, off)
	require.NoError(t, err)
	require.Equal(t, wantMajor, major)
	return int(arg), info == 31, off + headLen
}

// more reports whether another entry follows at pos, consuming the break of
// an indefinite container when there is none.
func more(raw []byte, pos *int, index, count int, indefinite bool) bool {
	if indefinite {
		if raw[*pos] == 0xff {
			*pos++
			return false
		}
		return true
	}
	return index < count
}

// collectMapByteItems walks a map whose values for the keys in exemptKeys are
// exempt and whose other values are classified by valueWalker.
func collectMapByteItems(
	t *testing.T,
	raw []byte,
	off int,
	exempt bool,
	exemptKeys []uint64,
	valueWalker func(key uint64, off int, exempt bool) int,
	out *[]byteItem,
) int {
	t.Helper()
	count, indefinite, pos := containerHead(t, raw, off, 5)
	for i := 0; more(raw, &pos, i, count, indefinite); i++ {
		keyMajor, _, keyArg, _, err := readCBORHead(raw, pos)
		require.NoError(t, err)
		pos = collectByteItems(t, raw, pos, exempt, out)
		isExempt := exempt
		if keyMajor == 0 && slices.Contains(exemptKeys, keyArg) {
			isExempt = true
		}
		if valueWalker != nil && !isExempt {
			pos = valueWalker(keyArg, pos, isExempt)
		} else {
			pos = collectByteItems(t, raw, pos, isExempt, out)
		}
	}
	return pos
}

// collectTransactionByteItems classifies the byte strings of a Dijkstra
// transaction [body, witness set, auxiliary data] by the field that holds
// them. Plutus data is the datums and redeemers of a witness set and the
// datums of the required guards of a body; metadata is the metadata of the
// auxiliary data.
func collectTransactionByteItems(
	t *testing.T,
	raw []byte,
	off int,
	out *[]byteItem,
) int {
	t.Helper()
	count, indefinite, pos := containerHead(t, raw, off, 4)
	require.True(t, indefinite || count == 3)
	pos = collectBodyByteItems(t, raw, pos, out)
	pos = collectMapByteItems(t, raw, pos, false, []uint64{4, 5}, nil, out)
	pos = collectAuxByteItems(t, raw, pos, out)
	if indefinite {
		require.Equal(t, byte(0xff), raw[pos])
		pos++
	}
	return pos
}

func collectBodyByteItems(
	t *testing.T,
	raw []byte,
	off int,
	out *[]byteItem,
) int {
	t.Helper()
	return collectMapByteItems(
		t,
		raw,
		off,
		false,
		nil,
		func(key uint64, pos int, _ bool) int {
			if key == 24 {
				// Required top-level guards: credential => Plutus data or
				// nil. The credentials are byte strings of the body; the
				// datums are Plutus data.
				count, indefinite, pos := containerHead(t, raw, pos, 5)
				for i := 0; more(raw, &pos, i, count, indefinite); i++ {
					pos = collectByteItems(t, raw, pos, false, out)
					pos = collectByteItems(t, raw, pos, true, out)
				}
				return pos
			}
			if key != 23 {
				return collectByteItems(t, raw, pos, false, out)
			}
			// Sub-transactions: a set of [body, witness set, auxiliary data].
			major, _, _, _, err := readCBORHead(raw, pos)
			require.NoError(t, err)
			if major == 6 {
				_, _, _, tagLen, _ := readCBORHead(raw, pos)
				pos += tagLen
			}
			count, indefinite, pos := containerHead(t, raw, pos, 4)
			for i := 0; more(raw, &pos, i, count, indefinite); i++ {
				pos = collectTransactionByteItems(t, raw, pos, out)
			}
			return pos
		},
		out,
	)
}

func collectAuxByteItems(
	t *testing.T,
	raw []byte,
	off int,
	out *[]byteItem,
) int {
	t.Helper()
	major, _, _, _, err := readCBORHead(raw, off)
	require.NoError(t, err)
	switch major {
	case 5:
		// A bare map is metadata.
		return collectByteItems(t, raw, off, true, out)
	case 6:
		_, _, _, tagLen, _ := readCBORHead(raw, off)
		return collectMapByteItems(t, raw, off+tagLen, false, []uint64{0}, nil, out)
	case 4:
		_, indefinite, pos := containerHead(t, raw, off, 4)
		pos = collectByteItems(t, raw, pos, true, out)
		pos = collectByteItems(t, raw, pos, false, out)
		if indefinite {
			pos++
		}
		return pos
	default:
		return collectByteItems(t, raw, off, false, out)
	}
}

// replaceItem returns raw with raw[item.start:item.end] replaced by repl.
func replaceItem(raw []byte, item byteItem, repl []byte) []byte {
	return slices.Concat(raw[:item.start], repl, raw[item.end:])
}

// TestDijkstraTransactionByteStringsAreDefinite chunks each byte string of a
// real Dijkstra transaction in turn. A byte string that is not Plutus data or
// metadata must make the transaction fail to decode; one that is must not.
func TestDijkstraTransactionByteStringsAreDefinite(t *testing.T) {
	t.Parallel()
	raw := readHexFixture(t, "testdata/cardano_ledger_dijkstra_current_tx.hex")
	_, err := NewDijkstraTransactionFromCbor(raw)
	require.NoError(t, err)

	var items []byteItem
	require.Equal(
		t,
		len(raw),
		collectTransactionByteItems(t, raw, 0, &items),
	)
	var rejected, accepted int
	for _, item := range items {
		chunked := replaceItem(raw, item, chunkedByteString(item.payload))
		_, err := NewDijkstraTransactionFromCbor(chunked)
		if item.exempt {
			require.NoErrorf(
				t,
				err,
				"chunked Plutus data or metadata bytes at offset %d",
				item.start,
			)
			accepted++
			continue
		}
		// Hash and address types reject a chunked string with messages of
		// their own, all of which name the definite-length requirement.
		require.ErrorContainsf(
			t,
			err,
			"definite-length",
			"chunked byte string at offset %d",
			item.start,
		)
		rejected++
	}
	// The fixture holds both kinds, so neither loop arm is vacuous.
	require.Greater(t, rejected, 100)
	require.Greater(t, accepted, 0)
}

func nativeScriptWitnessSet(script []byte) []byte {
	// {1: [script]}
	return slices.Concat([]byte{0xa1, 0x01, 0x81}, script)
}

func TestDijkstraWitnessSetByteStringsAreDefinite(t *testing.T) {
	t.Parallel()
	hash := testKeyHash()
	pubkey := func(h []byte) []byte { return slices.Concat([]byte{0x82, 0x00}, h) }
	guard := func(h []byte) []byte {
		return slices.Concat([]byte{0x82, 0x06, 0x82, 0x01}, h)
	}
	cases := map[string]func(h []byte) []byte{
		"native script public key hash": func(h []byte) []byte {
			return nativeScriptWitnessSet(pubkey(h))
		},
		"native script guard requirement credential hash": func(h []byte) []byte {
			return nativeScriptWitnessSet(guard(h))
		},
		"public key hash nested in all": func(h []byte) []byte {
			return nativeScriptWitnessSet(
				slices.Concat([]byte{0x82, 0x01, 0x81}, pubkey(h)),
			)
		},
		"guard requirement nested in any": func(h []byte) []byte {
			return nativeScriptWitnessSet(
				slices.Concat([]byte{0x82, 0x02, 0x9f}, guard(h), []byte{0xff}),
			)
		},
		"plutus v1 script": func(h []byte) []byte {
			return slices.Concat([]byte{0xa1, 0x03, 0x81}, h)
		},
		"plutus v3 script": func(h []byte) []byte {
			return slices.Concat([]byte{0xa1, 0x07, 0x81}, h)
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var definite DijkstraTransactionWitnessSet
			_, err := cbor.Decode(build(byteString(hash)), &definite)
			require.NoError(t, err)

			var chunked DijkstraTransactionWitnessSet
			_, err = cbor.Decode(build(chunkedByteString(hash)), &chunked)
			require.ErrorContains(t, err, definiteBytesError)
		})
	}
}

// Plutus data keeps the chunked byte strings of the Plutus data encoding in
// every field that holds it.
func TestDijkstraPlutusDataAcceptsChunkedByteStrings(t *testing.T) {
	t.Parallel()
	payload := []byte{1, 2, 3, 4}
	t.Run("witness set datum", func(t *testing.T) {
		t.Parallel()
		wire := slices.Concat(
			[]byte{0xa1, 0x04, 0x81},
			chunkedByteString(payload),
		)
		var ws DijkstraTransactionWitnessSet
		_, err := cbor.Decode(wire, &ws)
		require.NoError(t, err)
		require.Len(t, ws.PlutusData(), 1)
	})
	t.Run("redeemer data", func(t *testing.T) {
		t.Parallel()
		// {5: {[0, 0]: [data, [1, 2]]}}
		wire := slices.Concat(
			[]byte{0xa1, 0x05, 0xa1, 0x82, 0x00, 0x00, 0x82},
			chunkedByteString(payload),
			[]byte{0x82, 0x01, 0x02},
		)
		var ws DijkstraTransactionWitnessSet
		_, err := cbor.Decode(wire, &ws)
		require.NoError(t, err)
		count := 0
		for range ws.Redeemers().Iter() {
			count++
		}
		require.Equal(t, 1, count)
	})
	t.Run("auxiliary data metadata", func(t *testing.T) {
		t.Parallel()
		// Bare metadata map, then the tagged form {0: metadata}.
		bare := slices.Concat([]byte{0xa1, 0x01}, chunkedByteString(payload))
		tagged := slices.Concat([]byte{0xd9, 0x01, 0x03, 0xa1, 0x00}, bare)
		for _, wire := range [][]byte{bare, tagged} {
			var md common.TransactionMetadatum
			var aux common.AuxiliaryData
			require.NoError(
				t,
				decodeAuxiliaryDataInto(wire, &md, &aux),
			)
			require.NotNil(t, md)
		}
	})
}

func TestDijkstraAuxiliaryDataByteStringsAreDefinite(t *testing.T) {
	t.Parallel()
	hash := testKeyHash()
	cases := map[string]func(h []byte) []byte{
		"native script public key hash": func(h []byte) []byte {
			// {1: [[0, hash]]}
			return slices.Concat(
				[]byte{0xd9, 0x01, 0x03, 0xa1, 0x01, 0x81, 0x82, 0x00},
				h,
			)
		},
		"plutus v2 script": func(h []byte) []byte {
			return slices.Concat([]byte{0xd9, 0x01, 0x03, 0xa1, 0x03, 0x81}, h)
		},
		"shelley-ma native script": func(h []byte) []byte {
			// [{}, [[0, hash]]]
			return slices.Concat([]byte{0x82, 0xa0, 0x81, 0x82, 0x00}, h)
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var md common.TransactionMetadatum
			var aux common.AuxiliaryData
			require.NoError(
				t,
				decodeAuxiliaryDataInto(build(byteString(hash)), &md, &aux),
			)
			err := decodeAuxiliaryDataInto(
				build(chunkedByteString(hash)),
				&md,
				&aux,
			)
			require.ErrorContains(t, err, definiteBytesError)
		})
	}
}

// blockBody is a Dijkstra block_body [transactions, leios certificate,
// peras certificate].
func blockBody(txs [][]byte, leios, peras []byte) []byte {
	out := appendCBORHead(nil, 4, uint64(len(txs)))
	for _, tx := range txs {
		out = append(out, tx...)
	}
	return slices.Concat([]byte{0x83}, out, leios, peras)
}

func TestDijkstraBlockBodyByteStringsAreDefinite(t *testing.T) {
	t.Parallel()
	signers := []byte{0x01, 0x02}
	aggregate := bytes.Repeat([]byte{0x07}, common.LeiosBlsSignatureSize)
	leios := func(b func([]byte) []byte) []byte {
		return slices.Concat([]byte{0x82}, b(signers), b(aggregate))
	}
	none := []byte{0xf6}
	t.Run("leios certificate signers", func(t *testing.T) {
		t.Parallel()
		_, err := decodeBlockBody(blockBody(nil, leios(byteString), none))
		require.NoError(t, err)
		wire := blockBody(
			nil,
			slices.Concat(
				[]byte{0x82},
				chunkedByteString(signers),
				byteString(aggregate),
			),
			none,
		)
		_, err = decodeBlockBody(wire)
		require.ErrorContains(t, err, definiteBytesError)
	})
	t.Run("leios certificate aggregated signature", func(t *testing.T) {
		t.Parallel()
		wire := blockBody(
			nil,
			slices.Concat(
				[]byte{0x82},
				byteString(signers),
				chunkedByteString(aggregate),
			),
			none,
		)
		_, err := decodeBlockBody(wire)
		require.ErrorContains(t, err, definiteBytesError)
	})
	t.Run("peras certificate", func(t *testing.T) {
		t.Parallel()
		cert := []byte{1, 2, 3}
		_, err := decodeBlockBody(blockBody(nil, none, byteString(cert)))
		require.NoError(t, err)
		_, err = decodeBlockBody(
			blockBody(nil, none, chunkedByteString(cert)),
		)
		require.ErrorContains(t, err, definiteBytesError)
	})
}

func decodeBlockBody(wire []byte) (DijkstraBlockBody, error) {
	var body DijkstraBlockBody
	err := body.UnmarshalCBOR(wire)
	return body, err
}

// coalesceIndefiniteByteStrings rewrites every indefinite-length byte string
// of the item at raw[off:] as a definite-length one, keeping every container
// head as written, and returns the result, the offset just past the item and
// the number of byte strings rewritten.
func coalesceIndefiniteByteStrings(
	t testing.TB,
	raw []byte,
	off int,
) ([]byte, int, int) {
	t.Helper()
	major, info, arg, headLen, err := readCBORHead(raw, off)
	require.NoError(t, err)
	pos := off + headLen
	switch {
	case major == 2 && info == 31:
		var payload []byte
		for raw[pos] != 0xff {
			_, _, chunkLen, chunkHead, err := readCBORHead(raw, pos)
			require.NoError(t, err)
			payload = append(
				payload,
				raw[pos+chunkHead:pos+chunkHead+int(chunkLen)]...,
			)
			pos += chunkHead + int(chunkLen)
		}
		return byteString(payload), pos + 1, 1
	case major == 2 || major == 3:
		end := pos + int(arg)
		return raw[off:end], end, 0
	case major == 6:
		inner, end, count := coalesceIndefiniteByteStrings(t, raw, pos)
		return slices.Concat(raw[off:pos], inner), end, count
	case major == 4 || major == 5:
		out := slices.Clone(raw[off:pos])
		total := 0
		items := int(arg)
		if major == 5 {
			items *= 2
		}
		for i := 0; info == 31 || i < items; i++ {
			if info == 31 && raw[pos] == 0xff {
				return append(out, 0xff), pos + 1, total
			}
			var item []byte
			var count int
			item, pos, count = coalesceIndefiniteByteStrings(t, raw, pos)
			out = append(out, item...)
			total += count
		}
		return out, pos, total
	default:
		return raw[off:pos], pos, 0
	}
}

// requireChunkedBytesRejected chunks each byte string of raw in turn and
// requires decode to accept raw as written and to refuse every variant.
func requireChunkedBytesRejected(
	t *testing.T,
	raw []byte,
	decode func([]byte) error,
) {
	t.Helper()
	require.NoError(t, decode(raw))
	var items []byteItem
	require.Equal(t, len(raw), collectByteItems(t, raw, 0, false, &items))
	require.NotEmpty(t, items)
	for _, item := range items {
		err := decode(replaceItem(raw, item, chunkedByteString(item.payload)))
		require.ErrorContainsf(
			t,
			err,
			"definite-length",
			"chunked byte string at offset %d",
			item.start,
		)
	}
}

// headerBodyOf returns the header body of an encoded block header.
func headerBodyOf(t *testing.T, header []byte) []byte {
	t.Helper()
	var parts []cbor.RawMessage
	_, err := cbor.Decode(header, &parts)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	return parts[0]
}

// Each decoder that Dijkstra values reach on their own refuses a chunked byte
// string, not only the transaction and block decoders that contain them.
func TestDijkstraStandaloneDecodersRefuseChunkedByteStrings(t *testing.T) {
	t.Parallel()
	update := "a1" + "00" + "182c"
	anchor := "82" + "6968747470733a2f2f78" + "5820" + strings.Repeat("33", 32)
	decodeAction := func(raw []byte) error {
		var action DijkstraGovAction
		_, err := cbor.Decode(raw, &action)
		return err
	}
	account := "581d" + "e1" + strings.Repeat("44", 28)
	credential := "82" + "00" + "581c" + strings.Repeat("77", 28)
	cases := map[string]struct {
		raw    []byte
		decode func([]byte) error
	}{
		"treasury withdrawal action": {
			raw: mustHex(t,
				"83"+"02"+"a1"+account+"1a000f4240"+"581c"+
					strings.Repeat("11", 28)),
			decode: decodeAction,
		},
		"no confidence action": {
			raw: mustHex(t,
				"82"+"03"+"82"+"5820"+strings.Repeat("66", 32)+"03"),
			decode: decodeAction,
		},
		"update committee action": {
			raw: mustHex(t,
				"85"+"04"+"f6"+"81"+credential+"a1"+credential+"05"+
					"d81e82"+"01"+"02"),
			decode: decodeAction,
		},
		"new constitution action": {
			raw: mustHex(t,
				"83"+"05"+"f6"+"82"+anchor+"581c"+strings.Repeat("55", 28)),
			decode: decodeAction,
		},
		"block header": {
			raw: mustHex(t, dijkstraNetFirstHeaderHex),
			decode: func(raw []byte) error {
				var header DijkstraBlockHeader
				_, err := cbor.Decode(raw, &header)
				return err
			},
		},
		"block header with Leios extension": {
			raw: dijkstraHeaderWithBodyFields(
				t,
				true,
				[]any{make([]byte, 32), uint64(5)},
			),
			decode: func(raw []byte) error {
				var header DijkstraBlockHeader
				_, err := cbor.Decode(raw, &header)
				return err
			},
		},
		"block header body": {
			raw: headerBodyOf(
				t,
				dijkstraHeaderWithBodyFields(
					t,
					true,
					[]any{make([]byte, 32), uint64(5)},
				),
			),
			decode: func(raw []byte) error {
				var body DijkstraBlockHeaderBody
				_, err := cbor.Decode(raw, &body)
				return err
			},
		},
		"proposal procedure": {
			raw: mustHex(t,
				"84"+"1a000f4240"+"581de1"+strings.Repeat("44", 28)+
					"83"+"05"+"f6"+"82"+anchor+"581c"+
					strings.Repeat("55", 28)+anchor),
			decode: func(raw []byte) error {
				var proposal DijkstraProposalProcedure
				_, err := cbor.Decode(raw, &proposal)
				return err
			},
		},
		"parameter change action": {
			raw: mustHex(t,
				"84"+"00"+"82"+"5820"+strings.Repeat("66", 32)+"03"+update+
					"581c"+strings.Repeat("11", 28)),
			decode: func(raw []byte) error {
				var action DijkstraParameterChangeGovAction
				_, err := cbor.Decode(raw, &action)
				return err
			},
		},
		"parameter change as governance action": {
			raw: mustHex(t,
				"84"+"00"+"82"+"5820"+strings.Repeat("66", 32)+"03"+update+
					"581c"+strings.Repeat("11", 28)),
			decode: decodeAction,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			requireChunkedBytesRejected(t, tc.raw, tc.decode)
		})
	}
}

// scriptRefOutputTx is a transaction whose single output carries the given
// output fields after the address and a zero amount.
func scriptRefOutputTx(extra ...[]byte) []byte {
	address := slices.Concat(
		[]byte{0x00, 0x58, 0x1d, 0x61},
		bytes.Repeat([]byte{0x11}, 28),
	)
	output := slices.Concat(
		[]byte{0xa0 + byte(2+len(extra))},
		address,
		[]byte{0x01, 0x00},
	)
	for _, field := range extra {
		output = append(output, field...)
	}
	input := slices.Concat(
		[]byte{0x82},
		byteString(bytes.Repeat([]byte{0x22}, 32)),
		[]byte{0x00},
	)
	body := slices.Concat(
		[]byte{0xa3, 0x00, 0x81},
		input,
		[]byte{0x01, 0x81},
		output,
		[]byte{0x02, 0x00},
	)
	return slices.Concat([]byte{0x84}, body, []byte{0xa0, 0xf5, 0xf6})
}

// scriptRefField is output field 3, a tag 24 byte string wrapping
// [scriptType, script].
func scriptRefField(scriptType byte, script []byte) []byte {
	inner := slices.Concat([]byte{0x82, scriptType}, script)
	return slices.Concat(
		[]byte{0x03, 0xd8, 0x18},
		byteString(inner),
	)
}

// The script bytes inside the tag 24 payload of a reference script are read
// with decodeBytes, so a chunked byte string there is refused even though the
// tag 24 byte string around them is definite-length.
func TestDijkstraReferenceScriptBytesAreDefinite(t *testing.T) {
	t.Parallel()
	script := []byte{0x01, 0x02, 0x03, 0x04}
	pubkey := func(h []byte) []byte {
		return slices.Concat([]byte{0x82, 0x00}, h)
	}
	cases := map[string]func(encode func([]byte) []byte) []byte{
		"plutus v1 script": func(e func([]byte) []byte) []byte {
			return scriptRefField(1, e(script))
		},
		"plutus v2 script": func(e func([]byte) []byte) []byte {
			return scriptRefField(2, e(script))
		},
		"plutus v3 script": func(e func([]byte) []byte) []byte {
			return scriptRefField(3, e(script))
		},
		"plutus v4 script": func(e func([]byte) []byte) []byte {
			return scriptRefField(4, e(script))
		},
		"native script key hash": func(e func([]byte) []byte) []byte {
			return scriptRefField(0, pubkey(e(testKeyHash())))
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := NewDijkstraTransactionFromCbor(
				scriptRefOutputTx(build(byteString)),
			)
			require.NoError(t, err)

			_, err = NewDijkstraTransactionFromCbor(
				scriptRefOutputTx(build(chunkedByteString)),
			)
			require.ErrorContains(t, err, definiteBytesError)
		})
	}
	t.Run("inline datum stays accepted", func(t *testing.T) {
		t.Parallel()
		// Output field 2 is [1, tag 24 (chunked Plutus data)].
		datum := slices.Concat(
			[]byte{0x02, 0x82, 0x01, 0xd8, 0x18},
			byteString(chunkedByteString([]byte{1, 2, 3, 4})),
		)
		_, err := NewDijkstraTransactionFromCbor(scriptRefOutputTx(datum))
		require.NoError(t, err)
	})
}

// Decoding straight into an exported Dijkstra type, rather than through the
// block or transaction decoder that contains it, refuses a chunked byte
// string.
func TestDijkstraExportedTypesRefuseChunkedBytesDirectly(t *testing.T) {
	t.Parallel()
	signers := []byte{0xff, 0x01}
	signature := bytes.Repeat([]byte{0x33}, common.LeiosBlsSignatureSize)
	ebHash := bytes.Repeat([]byte{0x44}, common.Blake2b256Size)
	account := slices.Concat([]byte{0xe1}, bytes.Repeat([]byte{0x55}, 28))
	cases := map[string]struct {
		build  func(encode func([]byte) []byte) []byte
		decode func([]byte) error
	}{
		"leios certificate signers": {
			build: func(e func([]byte) []byte) []byte {
				return slices.Concat(
					[]byte{0x82}, e(signers), byteString(signature),
				)
			},
			decode: func(raw []byte) error {
				var cert DijkstraLeiosCertificate
				_, err := cbor.Decode(raw, &cert)
				return err
			},
		},
		"leios certificate aggregated signature": {
			build: func(e func([]byte) []byte) []byte {
				return slices.Concat(
					[]byte{0x82}, byteString(signers), e(signature),
				)
			},
			decode: func(raw []byte) error {
				var cert DijkstraLeiosCertificate
				_, err := cbor.Decode(raw, &cert)
				return err
			},
		},
		"direct deposits account address": {
			build: func(e func([]byte) []byte) []byte {
				return slices.Concat([]byte{0xa1}, e(account), []byte{0x05})
			},
			decode: func(raw []byte) error {
				var deposits DijkstraDirectDeposits
				_, err := cbor.Decode(raw, &deposits)
				return err
			},
		},
		"account balance intervals account address": {
			build: func(e func([]byte) []byte) []byte {
				return slices.Concat([]byte{0xa1}, e(account), []byte{0x05})
			},
			decode: func(raw []byte) error {
				var intervals DijkstraAccountBalanceIntervals
				_, err := cbor.Decode(raw, &intervals)
				return err
			},
		},
		"eb announcement hash": {
			build: func(e func([]byte) []byte) []byte {
				return slices.Concat([]byte{0x82}, e(ebHash), []byte{0x05})
			},
			decode: func(raw []byte) error {
				var announcement DijkstraEbAnnouncement
				_, err := cbor.Decode(raw, &announcement)
				return err
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, tc.decode(tc.build(byteString)))
			require.ErrorContains(
				t,
				tc.decode(tc.build(chunkedByteString)),
				definiteBytesError,
			)
		})
	}
}
