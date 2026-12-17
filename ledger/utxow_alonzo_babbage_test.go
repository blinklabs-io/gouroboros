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
	"bytes"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Wire shapes (cardano-ledger tags cardano-ledger-alonzo-1.18.0.0 and
// cardano-ledger-babbage-1.15.0.1):
//   - Alonzo/Rules/Utxow.hs:179-188 encodes `Sum Con tag !> To x !> To y`,
//     a flat list [tag, x, y]; Babbage/Rules/Utxow.hs:164-172 does the same.
//   - PPViewHashesDontMatch and ScriptIntegrityHashMismatch carry a
//     Mismatch, the list [supplied, expected] (BaseTypes.hs:861-866).
//   - Alonzo and Babbage sets are untagged; encodeSet adds tag 258 from
//     protocol version 9 (cardano-ledger-binary-1.10.1.0,
//     Encoding/Encoder.hs:471-490).

func bytesOf(b byte, n int) []byte {
	return bytes.Repeat([]byte{b}, n)
}

// utxowFailureWire wraps one UTXOW failure in the ApplyTxError envelope
// the node sends: [[era, [[ApplyTxErrorUtxowFailure, failure]]]].
func utxowFailureWire(t *testing.T, era uint8, failure any) []byte {
	t.Helper()
	data, err := cbor.Encode([]any{[]any{
		era,
		[]any{[]any{uint(ApplyTxErrorUtxowFailure), failure}},
	}})
	require.NoError(t, err)
	return data
}

// decodeUtxowLeaf decodes data through NewTxSubmitErrorFromCbor and returns
// the single UTXOW failure's cause.
func decodeUtxowLeaf(t *testing.T, data []byte) error {
	t.Helper()
	got, err := NewTxSubmitErrorFromCbor(data)
	require.NoError(t, err)
	txErr, ok := got.(*ShelleyTxValidationError)
	require.True(t, ok, "got %T: %v", got, got)
	require.Len(t, txErr.Err.Failures, 1)
	utxow, ok := txErr.Err.Failures[0].(*UtxowFailure)
	require.True(t, ok, "got %T", txErr.Err.Failures[0])
	require.NotNil(t, utxow.Err)
	return utxow.Err
}

func TestAlonzoBabbageUtxowLeafFailures(t *testing.T) {
	t.Parallel()
	hash28 := bytesOf(0xA1, 28)
	datumA := bytesOf(0xD1, 32)
	datumB := bytesOf(0xD2, 32)
	txid := bytesOf(0xC1, 32)
	integrityA := bytesOf(0xE1, 32)
	integrityB := bytesOf(0xE2, 32)
	// StrictMaybe encodes [] for SNothing and [x] for SJust.
	just := func(v any) []any { return []any{v} }
	var nothing []any = []any{}
	spendPurpose := []any{uint(0), []any{txid, uint(2)}}

	// payload builders return the constructor's list for a tag.
	type leaf struct {
		name string
		// alonzoTag and babbageTag are the constructor's tag in each era;
		// zero means the era has no such constructor.
		alonzoTag  int
		babbageTag int
		fields     []any
		check      func(t *testing.T, err error)
	}
	leaves := []leaf{
		{
			name:      "MissingRedeemers",
			alonzoTag: AlonzoUtxowMissingRedeemers,
			fields: []any{
				[]any{[]any{spendPurpose, hash28}},
			},
			check: func(t *testing.T, err error) {
				got, ok := err.(*MissingRedeemers)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(t, uint8(AlonzoUtxowMissingRedeemers), got.Type)
				require.Len(t, got.Missing, 1)
				assert.Equal(t, hash28, got.Missing[0].ScriptHash.Bytes())
				assert.NotNil(t, got.Missing[0].Purpose.Value())
			},
		},
		{
			name:      "MissingRequiredDatums",
			alonzoTag: AlonzoUtxowMissingRequiredDatums,
			fields: []any{
				[]any{datumA},
				[]any{datumA, datumB},
			},
			check: func(t *testing.T, err error) {
				got, ok := err.(*MissingRequiredDatums)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(
					t,
					uint8(AlonzoUtxowMissingRequiredDatums),
					got.Type,
				)
				require.Len(t, got.Missing, 1)
				assert.Equal(t, datumA, got.Missing[0].Bytes())
				require.Len(t, got.Received, 2)
				assert.Equal(t, datumB, got.Received[1].Bytes())
			},
		},
		{
			name:      "NotAllowedSupplementalDatums",
			alonzoTag: AlonzoUtxowNotAllowedSupplementalDatums,
			fields: []any{
				[]any{datumB},
				[]any{datumA},
			},
			check: func(t *testing.T, err error) {
				got, ok := err.(*NotAllowedSupplementalDatums)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(
					t,
					uint8(AlonzoUtxowNotAllowedSupplementalDatums),
					got.Type,
				)
				require.Len(t, got.Unallowed, 1)
				assert.Equal(t, datumB, got.Unallowed[0].Bytes())
				require.Len(t, got.Acceptable, 1)
				assert.Equal(t, datumA, got.Acceptable[0].Bytes())
			},
		},
		{
			name:      "PPViewHashesDontMatch",
			alonzoTag: AlonzoUtxowPPViewHashesDontMatch,
			fields: []any{
				// Mismatch: [supplied, expected]
				[]any{just(integrityA), just(integrityB)},
			},
			check: checkPPViewHashes(integrityA, integrityB),
		},
		{
			name:      "UnspendableUTxONoDatumHash",
			alonzoTag: AlonzoUtxowUnspendableUTxONoDatumHash,
			fields: []any{
				[]any{[]any{txid, uint(7)}},
			},
			check: func(t *testing.T, err error) {
				got, ok := err.(*UnspendableUTxONoDatumHash)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(
					t,
					uint8(AlonzoUtxowUnspendableUTxONoDatumHash),
					got.Type,
				)
				require.Len(t, got.Inputs, 1)
				assert.Equal(t, uint8(7), got.Inputs[0].TxIx)
				assert.Equal(t, txid, got.Inputs[0].Utxo.Bytes())
			},
		},
		{
			name:      "ExtraRedeemers",
			alonzoTag: AlonzoUtxowExtraRedeemers,
			fields: []any{
				[]any{[]any{uint(1), uint(4)}},
			},
			check: func(t *testing.T, err error) {
				got, ok := err.(*ExtraRedeemers)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(t, uint8(AlonzoUtxowExtraRedeemers), got.Type)
				require.Len(t, got.Redeemers, 1)
				assert.Equal(t, uint8(1), got.Redeemers[0].Tag)
				assert.Equal(t, uint64(4), got.Redeemers[0].Index)
			},
		},
		{
			name:       "ScriptIntegrityHashMismatch",
			alonzoTag:  AlonzoUtxowScriptIntegrityHashMismatch,
			babbageTag: BabbageUtxowScriptIntegrityHashMismatch,
			fields: []any{
				[]any{just(integrityA), nothing},
				just([]byte{0x01, 0x02}),
			},
			check: func(t *testing.T, err error) {
				got, ok := err.(*ScriptIntegrityHashMismatch)
				require.True(t, ok, "got %T: %v", err, err)
				require.NotNil(t, got.Declared)
				assert.Equal(t, integrityA, got.Declared.Bytes())
				assert.Nil(t, got.Computed)
				assert.Equal(t, []byte{0x01, 0x02}, got.Preimage)
			},
		},
		{
			name:       "MalformedScriptWitnesses",
			babbageTag: BabbageUtxowMalformedScriptWitnesses,
			fields:     []any{[]any{hash28}},
			check: func(t *testing.T, err error) {
				got, ok := err.(*MalformedScriptWitnesses)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(
					t,
					uint8(BabbageUtxowMalformedScriptWitnesses),
					got.Type,
				)
				require.Len(t, got.ScriptHashes, 1)
				assert.Equal(t, hash28, got.ScriptHashes[0].Bytes())
			},
		},
		{
			name:       "MalformedReferenceScripts",
			babbageTag: BabbageUtxowMalformedReferenceScripts,
			fields:     []any{[]any{hash28}},
			check: func(t *testing.T, err error) {
				got, ok := err.(*MalformedReferenceScripts)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(
					t,
					uint8(BabbageUtxowMalformedReferenceScripts),
					got.Type,
				)
				require.Len(t, got.ScriptHashes, 1)
				assert.Equal(t, hash28, got.ScriptHashes[0].Bytes())
			},
		},
	}
	failure := func(tag int, fields []any) []any {
		return append([]any{uint(tag)}, fields...)
	}
	for _, lf := range leaves {
		if lf.alonzoTag != 0 {
			// Alonzo: the leaf is the UTXOW failure itself.
			t.Run("Alonzo "+lf.name, func(t *testing.T) {
				t.Parallel()
				data := utxowFailureWire(
					t,
					EraIdAlonzo,
					failure(lf.alonzoTag, lf.fields),
				)
				lf.check(t, decodeUtxowLeaf(t, data))
			})
			// Babbage wraps an Alonzo failure as [1, alonzo_failure].
			t.Run("Babbage AlonzoInBabbage "+lf.name, func(t *testing.T) {
				t.Parallel()
				data := utxowFailureWire(
					t,
					EraIdBabbage,
					[]any{
						uint(BabbageUtxowAlonzoInBabbage),
						failure(lf.alonzoTag, lf.fields),
					},
				)
				wrapped, ok := decodeUtxowLeaf(t, data).(*AlonzoUtxowFailure)
				require.True(t, ok)
				lf.check(t, wrapped.Err)
			})
		}
		if lf.babbageTag != 0 {
			t.Run("Babbage "+lf.name, func(t *testing.T) {
				t.Parallel()
				data := utxowFailureWire(
					t,
					EraIdBabbage,
					failure(lf.babbageTag, lf.fields),
				)
				lf.check(t, decodeUtxowLeaf(t, data))
			})
		}
	}
}

func checkPPViewHashes(
	first, second []byte,
) func(t *testing.T, err error) {
	return func(t *testing.T, err error) {
		got, ok := err.(*PPViewHashesDontMatch)
		require.True(t, ok, "got %T: %v", err, err)
		assert.Equal(t, uint8(AlonzoUtxowPPViewHashesDontMatch), got.Type)
		assert.Equal(t, []any{cbor.NewByteString(first)}, got.Expected.Value())
		assert.Equal(t, []any{cbor.NewByteString(second)}, got.Computed.Value())
	}
}

// Alonzo before cardano-ledger-alonzo-1.12.0.0 sent PPViewHashesDontMatch
// as the flat [4, supplied, computed] (Alonzo/Rules/Utxow.hs `Sum
// PPViewHashesDontMatch 4 !> To x !> To y`, 1.10.0.0:193).
func TestAlonzoUtxowPPViewHashesDontMatchLegacyFlat(t *testing.T) {
	t.Parallel()
	a := bytesOf(0xE1, 32)
	b := bytesOf(0xE2, 32)
	data := utxowFailureWire(t, EraIdAlonzo, []any{
		uint(AlonzoUtxowPPViewHashesDontMatch),
		[]any{a},
		[]any{b},
	})
	checkPPViewHashes(a, b)(t, decodeUtxowLeaf(t, data))
}

// Real lists of more than 23 elements are indefinite-length on the wire
// (cardano-ledger-binary Encoding/Encoder.hs encodeList and
// variableListLenEncoding).
func TestAlonzoUtxowExtraRedeemersIndefinite(t *testing.T) {
	t.Parallel()
	// [7, [_ [1, 4], [0, 9]]] in the ApplyTxError envelope.
	data := []byte{
		0x81, 0x82, EraIdAlonzo, 0x81, 0x82, 0x00,
		0x82, 0x07, 0x9f, 0x82, 0x01, 0x04, 0x82, 0x00, 0x09, 0xff,
	}
	got, ok := decodeUtxowLeaf(t, data).(*ExtraRedeemers)
	require.True(t, ok)
	require.Len(t, got.Redeemers, 2)
	assert.Equal(t, uint64(9), got.Redeemers[1].Index)
}

// A constructor has a fixed arity; a list of another length is rejected
// rather than decoded into a partial value.
func TestAlonzoBabbageUtxowLeafArity(t *testing.T) {
	t.Parallel()
	datum := bytesOf(0xD1, 32)
	cases := map[string]struct {
		era     uint8
		failure []any
		want    string
	}{
		"alonzo MissingRequiredDatums without received": {
			EraIdAlonzo,
			[]any{uint(AlonzoUtxowMissingRequiredDatums), []any{datum}},
			"MissingRequiredDatums: expected 3 elements, got 2",
		},
		"alonzo MissingRedeemers with extra field": {
			EraIdAlonzo,
			[]any{uint(AlonzoUtxowMissingRedeemers), []any{}, []any{}},
			"MissingRedeemers: expected 2 elements, got 3",
		},
		"alonzo PPViewHashesDontMatch with a 3-element mismatch": {
			EraIdAlonzo,
			[]any{
				uint(AlonzoUtxowPPViewHashesDontMatch),
				[]any{[]any{}, []any{}, []any{}},
			},
			"PPViewHashesDontMatch: expected 2-element mismatch, got 3",
		},
		"alonzo ScriptIntegrityHashMismatch without bytes": {
			EraIdAlonzo,
			[]any{
				uint(AlonzoUtxowScriptIntegrityHashMismatch),
				[]any{[]any{}, []any{}},
			},
			"ScriptIntegrityHashMismatch: expected 3 elements, got 2",
		},
		"babbage ScriptIntegrityHashMismatch with two declared hashes": {
			EraIdBabbage,
			[]any{
				uint(BabbageUtxowScriptIntegrityHashMismatch),
				[]any{
					[]any{bytesOf(0xE1, 32), bytesOf(0xE2, 32)},
					[]any{},
				},
				[]any{},
			},
			"declared: expected 0 or 1 elements, got 2",
		},
		"babbage ScriptIntegrityHashMismatch with a short hash": {
			EraIdBabbage,
			[]any{
				uint(BabbageUtxowScriptIntegrityHashMismatch),
				[]any{[]any{bytesOf(0xE1, 31)}, []any{}},
				[]any{},
			},
			"ScriptIntegrityHashMismatch declared: ",
		},
		"babbage MalformedScriptWitnesses without hashes": {
			EraIdBabbage,
			[]any{uint(BabbageUtxowMalformedScriptWitnesses)},
			"UtxowFailure (Babbage): expected at least 2 elements",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := cbor.Encode(tc.failure)
			require.NoError(t, err)
			f := &UtxowFailure{era: tc.era}
			require.ErrorContains(t, f.UnmarshalCBOR(data), tc.want)
		})
	}
}

// Control: a tag the era does not define stays an unknown failure.
func TestAlonzoUtxowUnknownTag(t *testing.T) {
	t.Parallel()
	data := utxowFailureWire(t, EraIdAlonzo, []any{uint(9), []any{}})
	got, ok := decodeUtxowLeaf(t, data).(*UnknownUtxowFailureError)
	require.True(t, ok)
	assert.Equal(t, 9, got.FailureType)
}

// ScriptIntegrityHashMismatch with the declared hash and preimage absent and
// a computed hash present.
func TestBabbageUtxowScriptIntegrityHashMismatchNothing(t *testing.T) {
	t.Parallel()
	computed := bytesOf(0xE2, 32)
	data := utxowFailureWire(t, EraIdBabbage, []any{
		uint(BabbageUtxowScriptIntegrityHashMismatch),
		[]any{[]any{}, []any{computed}},
		[]any{},
	})
	got, ok := decodeUtxowLeaf(t, data).(*ScriptIntegrityHashMismatch)
	require.True(t, ok)
	assert.Equal(t, uint8(BabbageUtxowScriptIntegrityHashMismatch), got.Type)
	assert.Nil(t, got.Declared)
	require.NotNil(t, got.Computed)
	assert.Equal(t, computed, got.Computed.Bytes())
	assert.Nil(t, got.Preimage)
	assert.Contains(t, got.Error(), "Declared none")
}
