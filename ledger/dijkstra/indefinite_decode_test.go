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
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/blake2b"
)

func blake2b256(data []byte) common.Blake2b256 {
	sum := blake2b.Sum256(data)
	return common.NewBlake2b256(sum[:])
}

// A Dijkstra transaction in which every array and map is indefinite-length
// decodes to the same values as its definite form, and keeps the wire bytes
// that its hashes cover.
func TestDijkstraTransactionDecodesIndefiniteEncodings(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"testdata/cardano_ledger_dijkstra_current_tx.hex",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			definiteCbor, err := definiteLengthForm(readHexFixture(t, name))
			require.NoError(t, err)
			wireCbor := indefinitize(t, definiteCbor)

			want, err := NewDijkstraTransactionFromCbor(definiteCbor)
			require.NoError(t, err)
			got, err := NewDijkstraTransactionFromCbor(wireCbor)
			require.NoError(t, err)

			assert.Equal(t, wireCbor, got.Cbor())
			var parts []cbor.RawMessage
			_, err = cbor.Decode(wireCbor, &parts)
			require.NoError(t, err)
			assert.Equal(t, []byte(parts[0]), got.Body.Cbor())
			assert.Equal(t, blake2b256(parts[0]), got.Id())
			assert.Equal(t, []byte(parts[1]), got.WitnessSet.Cbor())

			assert.Equal(t, want.Inputs(), got.Inputs())
			assert.Equal(t, want.Fee(), got.Fee())
			require.Len(t, got.Outputs(), len(want.Outputs()))
			for i, output := range want.Outputs() {
				assert.Equal(t, output.Address(), got.Outputs()[i].Address())
				assert.Equal(t, output.Amount(), got.Outputs()[i].Amount())
				assert.Equal(t, output.Assets(), got.Outputs()[i].Assets())
			}
			assert.Equal(t, want.Body.TxAuxDataHash, got.Body.TxAuxDataHash)
			assert.Equal(
				t,
				want.Body.TxScriptDataHash,
				got.Body.TxScriptDataHash,
			)
			require.NotNil(t, want.Body.TxGuards)
			require.NotNil(t, got.Body.TxGuards)
			assert.Equal(
				t,
				want.Body.TxGuards.Credentials,
				got.Body.TxGuards.Credentials,
			)
			assert.Len(t, got.WitnessSet.Vkey(), len(want.WitnessSet.Vkey()))
			assert.Equal(t, want.WitnessSet.Vkey(), got.WitnessSet.Vkey())
			require.Len(
				t,
				got.WitnessSet.WsRedeemers.Redeemers,
				len(want.WitnessSet.WsRedeemers.Redeemers),
			)
			for key, wantValue := range want.WitnessSet.WsRedeemers.Redeemers {
				gotValue, ok := got.WitnessSet.WsRedeemers.Redeemers[key]
				require.True(t, ok)
				assert.Equal(t, wantValue.ExUnits, gotValue.ExUnits)
			}
		})
	}
}

// The reference reads arrays and maps in either form but byte strings in
// definite form only.
func TestDijkstraTransactionBodyIndefiniteContainersOnly(t *testing.T) {
	t.Parallel()
	hash := "5820" + strings.Repeat("00", 32)
	// {0: (_ [h'00'*32, 0]), 1: [], 2: 0}
	body := mustHex(t, "a300"+"9f"+"82"+hash+"00"+"ff"+"01"+"80"+"02"+"00")
	var dijkstraBody DijkstraTransactionBody
	_, err := cbor.Decode(body, &dijkstraBody)
	require.NoError(t, err)
	assert.Equal(t, body, dijkstraBody.Cbor())
	require.Len(t, dijkstraBody.Inputs(), 1)
	assert.Equal(
		t,
		common.NewBlake2b256(make([]byte, 32)),
		dijkstraBody.Inputs()[0].Id(),
	)

	chunk := "50" + strings.Repeat("00", 16)
	stringBody := mustHex(
		t,
		"a300"+"81"+"82"+"5f"+chunk+chunk+"ff"+"00"+"01"+"80"+"02"+"00",
	)
	var stringDecoded DijkstraTransactionBody
	_, err = cbor.Decode(stringBody, &stringDecoded)
	require.Error(t, err)
	var conwayBody conway.ConwayTransactionBody
	_, err = cbor.Decode(stringBody, &conwayBody)
	require.Error(t, err)
}

// A header whose arrays are indefinite-length decodes to the same fields, and
// keeps the wire bytes that the block hash and the KES signature cover.
func TestDijkstraBlockHeaderDecodesIndefiniteEncodings(t *testing.T) {
	t.Parallel()
	definiteCbor := mustHex(t, dijkstraNetFirstHeaderHex)
	wireCbor := indefinitize(t, definiteCbor)
	require.NotEqual(t, definiteCbor, wireCbor)

	var want, got DijkstraBlockHeader
	_, err := cbor.Decode(definiteCbor, &want)
	require.NoError(t, err)
	_, err = cbor.Decode(wireCbor, &got)
	require.NoError(t, err)

	var parts []cbor.RawMessage
	_, err = cbor.Decode(wireCbor, &parts)
	require.NoError(t, err)
	assert.Equal(t, []byte(parts[0]), got.Body.Cbor())
	assert.Equal(t, wireCbor, got.Cbor())
	assert.Equal(t, blake2b256(wireCbor), got.Hash())
	out, err := got.MarshalCBOR()
	require.NoError(t, err)
	assert.Equal(t, wireCbor, out)

	assert.Equal(t, want.SlotNumber(), got.SlotNumber())
	assert.Equal(t, want.BlockNumber(), got.BlockNumber())
	assert.Equal(t, want.PrevHash(), got.PrevHash())
	assert.Equal(t, want.IssuerVkey(), got.IssuerVkey())
	assert.Equal(t, want.BlockBodyHash(), got.BlockBodyHash())
	assert.Equal(t, want.Body.VrfKey, got.Body.VrfKey)
	assert.Equal(t, want.Body.VrfResult, got.Body.VrfResult)
	assert.Equal(t, want.Body.OpCert, got.Body.OpCert)
	assert.Equal(t, want.Signature, got.Signature)
}

func TestDijkstraTransactionOutputDecodesIndefiniteEncodings(t *testing.T) {
	t.Parallel()
	// {0: address, 1: [coin, {policy: {name: 7}}], 2: [1, #6.24(datum)]}
	address := "581d61" + strings.Repeat("11", 28)
	policy := "581c" + strings.Repeat("22", 28)
	definiteCbor := mustHex(t,
		"a3"+"00"+address+
			"01"+"82"+"1a000f4240"+"a1"+policy+"a1"+"4161"+"07"+
			"02"+"82"+"01"+"d818"+"4101")
	wireCbor := indefinitize(t, definiteCbor)

	var want, got DijkstraTransactionOutput
	_, err := cbor.Decode(definiteCbor, &want)
	require.NoError(t, err)
	_, err = cbor.Decode(wireCbor, &got)
	require.NoError(t, err)
	assert.Equal(t, wireCbor, got.Cbor())
	assert.Equal(t, want.Address(), got.Address())
	assert.Equal(t, want.Amount(), got.Amount())
	assert.Equal(t, want.Assets(), got.Assets())
	require.NotNil(t, got.Datum())
	assert.Equal(t, []byte{0x01}, got.Datum().Cbor())
}

func TestDijkstraProposalProcedureDecodesIndefiniteEncodings(t *testing.T) {
	t.Parallel()
	// [deposit, reward account, new constitution, anchor]
	anchor := "82" + "6968747470733a2f2f78" + "5820" + strings.Repeat("33", 32)
	definiteCbor := mustHex(t,
		"84"+"1a000f4240"+"581de1"+strings.Repeat("44", 28)+
			"83"+"05"+"f6"+"82"+anchor+"581c"+strings.Repeat("55", 28)+
			anchor)
	wireCbor := indefinitize(t, definiteCbor)

	var want, got DijkstraProposalProcedure
	_, err := cbor.Decode(definiteCbor, &want)
	require.NoError(t, err)
	_, err = cbor.Decode(wireCbor, &got)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestDijkstraProtocolParameterUpdateDecodesIndefiniteEncodings(
	t *testing.T,
) {
	t.Parallel()
	// {0: 44, 19: [[1, 2], [3, 4]], 20: [5, 6]}
	definiteCbor := mustHex(t,
		"a3"+"00"+"182c"+
			"13"+"82"+"d81e8201"+"02"+"d81e8203"+"04"+
			"14"+"82"+"05"+"06")
	wireCbor := indefinitize(t, definiteCbor)

	var want, got DijkstraProtocolParameterUpdate
	_, err := cbor.Decode(definiteCbor, &want)
	require.NoError(t, err)
	_, err = cbor.Decode(wireCbor, &got)
	require.NoError(t, err)
	assert.Equal(t, wireCbor, got.Cbor())
	assert.Equal(t, want.ExecutionCosts, got.ExecutionCosts)
	assert.Equal(t, want.MaxTxExUnits, got.MaxTxExUnits)
	assert.Equal(t, want.MinFeeA, got.MinFeeA)
}

// Normalizing the containers of a parameter change must not let its policy
// hash through unchecked: it is null or a definite 28-byte byte string.
func TestDijkstraParameterChangePolicyHash(t *testing.T) {
	t.Parallel()
	update := "a1" + "00" + "182c"
	hash := "581c" + strings.Repeat("11", 28)
	chunk := "4e" + strings.Repeat("11", 14)
	for _, tc := range []struct {
		name  string
		hex   string
		valid bool
	}{
		{"null", "84" + "00" + "f6" + update + "f6", true},
		{"28 bytes", "84" + "00" + "f6" + update + hash, true},
		{"indefinite action", "9f" + "00" + "f6" + update + hash + "ff", true},
		{"13 bytes", "9f" + "00" + "f6" + update + "4d" + strings.Repeat("11", 13) + "ff", false},
		{"indefinite string", "9f" + "00" + "f6" + update + "5f" + chunk + chunk + "ff" + "ff", false},
		{"undefined action id", "84" + "00" + "f7" + update + "f6", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var action DijkstraGovAction
			_, err := cbor.Decode(mustHex(t, tc.hex), &action)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}
