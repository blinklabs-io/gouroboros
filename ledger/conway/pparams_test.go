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

package conway_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"os"
	"reflect"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

func TestConwayProtocolParameterUpdateAcceptsShortKnownCostModels(
	t *testing.T,
) {
	decode := func(model []int64) error {
		wire, err := cbor.Encode(map[int]any{
			18: map[uint][]int64{0: model},
		})
		require.NoError(t, err)
		var update conway.ConwayProtocolParameterUpdate
		_, err = cbor.Decode(wire, &update)
		return err
	}
	assert.NoError(t, decode([]int64{1}))
}

func TestConwayProtocolParameterUpdateExecutionCostsArrayShape(t *testing.T) {
	memPrice, err := cbor.Encode(&cbor.Rat{Rat: big.NewRat(1, 2)})
	require.NoError(t, err)
	stepPrice, err := cbor.Encode(&cbor.Rat{Rat: big.NewRat(3, 4)})
	require.NoError(t, err)
	definiteCosts, err := cbor.Encode([]any{
		cbor.RawMessage(memPrice),
		cbor.RawMessage(stepPrice),
	})
	require.NoError(t, err)
	indefiniteCosts := append([]byte{0x9f}, memPrice...)
	indefiniteCosts = append(indefiniteCosts, stepPrice...)
	indefiniteCosts = append(indefiniteCosts, 0xff)

	decode := func(costs []byte) error {
		wire, err := cbor.Encode(map[uint]cbor.RawMessage{
			19: costs,
		})
		require.NoError(t, err)
		var update conway.ConwayProtocolParameterUpdate
		_, err = cbor.Decode(wire, &update)
		return err
	}
	require.NoError(t, decode(definiteCosts))
	require.Error(t, decode(indefiniteCosts))
}

func TestConwayProtocolParameterUpdateRejectsIndefiniteExecutionUnits(
	t *testing.T,
) {
	for _, key := range []uint{20, 21} {
		t.Run(fmt.Sprintf("tag_%d", key), func(t *testing.T) {
			wire, err := cbor.Encode(map[uint]cbor.RawMessage{
				key: {0x9f, 0x00, 0x00, 0xff},
			})
			require.NoError(t, err)

			var update conway.ConwayProtocolParameterUpdate
			_, err = cbor.Decode(wire, &update)
			require.Error(t, err)
		})
	}
}

func testPlutusInteger(v int64) data.PlutusData {
	return data.NewInteger(big.NewInt(v))
}

func TestConwayProtocolParamsUpdate(t *testing.T) {
	testDefs := []struct {
		startParams    conway.ConwayProtocolParameters
		updateCbor     string
		expectedParams conway.ConwayProtocolParameters
	}{
		{
			startParams: conway.ConwayProtocolParameters{
				MaxBlockBodySize: 1,
				MaxTxExUnits: common.ExUnits{
					Memory: 1,
					Steps:  1,
				},
			},
			updateCbor: "a2021a0001200014821a00aba9501b00000002540be400",
			expectedParams: conway.ConwayProtocolParameters{
				MaxBlockBodySize: 73728,
				MaxTxExUnits: common.ExUnits{
					Memory: 11250000,
					Steps:  10000000000,
				},
			},
		},
		{
			startParams: conway.ConwayProtocolParameters{},
			updateCbor:  "a112a20098a61a0003236119032c01011903e819023b00011903e8195e7104011903e818201a0001ca761928eb041959d818641959d818641959d818641959d818641959d818641959d81864186418641959d81864194c5118201a0002acfa182019b551041a000363151901ff00011a00015c3518201a000797751936f404021a0002ff941a0006ea7818dc0001011903e8196ff604021a0003bd081a00034ec5183e011a00102e0f19312a011a00032e801901a5011a0002da781903e819cf06011a00013a34182019a8f118201903e818201a00013aac0119e143041903e80a1a00030219189c011a00030219189c011a0003207c1901d9011a000330001901ff0119ccf3182019fd40182019ffd5182019581e18201940b318201a00012adf18201a0002ff941a0006ea7818dc0001011a00010f92192da7000119eabb18201a0002ff941a0006ea7818dc0001011a0002ff941a0006ea7818dc0001011a000c504e197712041a001d6af61a0001425b041a00040c660004001a00014fab18201a0003236119032c010119a0de18201a00033d7618201979f41820197fb8182019a95d1820197df718201995aa18201a009063b91903fd0a0198af1a0003236119032c01011903e819023b00011903e8195e7104011903e818201a0001ca761928eb041959d818641959d818641959d818641959d818641959d818641959d81864186418641959d81864194c5118201a0002acfa182019b551041a000363151901ff00011a00015c3518201a000797751936f404021a0002ff941a0006ea7818dc0001011903e8196ff604021a0003bd081a00034ec5183e011a00102e0f19312a011a00032e801901a5011a0002da781903e819cf06011a00013a34182019a8f118201903e818201a00013aac0119e143041903e80a1a00030219189c011a00030219189c011a0003207c1901d9011a000330001901ff0119ccf3182019fd40182019ffd5182019581e18201940b318201a00012adf18201a0002ff941a0006ea7818dc0001011a00010f92192da7000119eabb18201a0002ff941a0006ea7818dc0001011a0002ff941a0006ea7818dc0001011a0011b22c1a0005fdde00021a000c504e197712041a001d6af61a0001425b041a00040c660004001a00014fab18201a0003236119032c010119a0de18201a00033d7618201979f41820197fb8182019a95d1820197df718201995aa18201b00000004a817c8001b00000004a817c8001a009063b91903fd0a1b00000004a817c800001b00000004a817c800",
			expectedParams: conway.ConwayProtocolParameters{
				CostModels: map[uint][]int64{
					0: {
						0x32361,
						0x32c,
						0x1,
						0x1,
						0x3e8,
						0x23b,
						0x0,
						0x1,
						0x3e8,
						0x5e71,
						0x4,
						0x1,
						0x3e8,
						0x20,
						0x1ca76,
						0x28eb,
						0x4,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x64,
						0x64,
						0x59d8,
						0x64,
						0x4c51,
						0x20,
						0x2acfa,
						0x20,
						0xb551,
						0x4,
						0x36315,
						0x1ff,
						0x0,
						0x1,
						0x15c35,
						0x20,
						0x79775,
						0x36f4,
						0x4,
						0x2,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0x3e8,
						0x6ff6,
						0x4,
						0x2,
						0x3bd08,
						0x34ec5,
						0x3e,
						0x1,
						0x102e0f,
						0x312a,
						0x1,
						0x32e80,
						0x1a5,
						0x1,
						0x2da78,
						0x3e8,
						0xcf06,
						0x1,
						0x13a34,
						0x20,
						0xa8f1,
						0x20,
						0x3e8,
						0x20,
						0x13aac,
						0x1,
						0xe143,
						0x4,
						0x3e8,
						0xa,
						0x30219,
						0x9c,
						0x1,
						0x30219,
						0x9c,
						0x1,
						0x3207c,
						0x1d9,
						0x1,
						0x33000,
						0x1ff,
						0x1,
						0xccf3,
						0x20,
						0xfd40,
						0x20,
						0xffd5,
						0x20,
						0x581e,
						0x20,
						0x40b3,
						0x20,
						0x12adf,
						0x20,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0x10f92,
						0x2da7,
						0x0,
						0x1,
						0xeabb,
						0x20,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0xc504e,
						0x7712,
						0x4,
						0x1d6af6,
						0x1425b,
						0x4,
						0x40c66,
						0x0,
						0x4,
						0x0,
						0x14fab,
						0x20,
						0x32361,
						0x32c,
						0x1,
						0x1,
						0xa0de,
						0x20,
						0x33d76,
						0x20,
						0x79f4,
						0x20,
						0x7fb8,
						0x20,
						0xa95d,
						0x20,
						0x7df7,
						0x20,
						0x95aa,
						0x20,
						0x9063b9,
						0x3fd,
						0xa,
					},
					1: {
						0x32361,
						0x32c,
						0x1,
						0x1,
						0x3e8,
						0x23b,
						0x0,
						0x1,
						0x3e8,
						0x5e71,
						0x4,
						0x1,
						0x3e8,
						0x20,
						0x1ca76,
						0x28eb,
						0x4,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x59d8,
						0x64,
						0x64,
						0x64,
						0x59d8,
						0x64,
						0x4c51,
						0x20,
						0x2acfa,
						0x20,
						0xb551,
						0x4,
						0x36315,
						0x1ff,
						0x0,
						0x1,
						0x15c35,
						0x20,
						0x79775,
						0x36f4,
						0x4,
						0x2,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0x3e8,
						0x6ff6,
						0x4,
						0x2,
						0x3bd08,
						0x34ec5,
						0x3e,
						0x1,
						0x102e0f,
						0x312a,
						0x1,
						0x32e80,
						0x1a5,
						0x1,
						0x2da78,
						0x3e8,
						0xcf06,
						0x1,
						0x13a34,
						0x20,
						0xa8f1,
						0x20,
						0x3e8,
						0x20,
						0x13aac,
						0x1,
						0xe143,
						0x4,
						0x3e8,
						0xa,
						0x30219,
						0x9c,
						0x1,
						0x30219,
						0x9c,
						0x1,
						0x3207c,
						0x1d9,
						0x1,
						0x33000,
						0x1ff,
						0x1,
						0xccf3,
						0x20,
						0xfd40,
						0x20,
						0xffd5,
						0x20,
						0x581e,
						0x20,
						0x40b3,
						0x20,
						0x12adf,
						0x20,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0x10f92,
						0x2da7,
						0x0,
						0x1,
						0xeabb,
						0x20,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0x2ff94,
						0x6ea78,
						0xdc,
						0x0,
						0x1,
						0x1,
						0x11b22c,
						0x5fdde,
						0x0,
						0x2,
						0xc504e,
						0x7712,
						0x4,
						0x1d6af6,
						0x1425b,
						0x4,
						0x40c66,
						0x0,
						0x4,
						0x0,
						0x14fab,
						0x20,
						0x32361,
						0x32c,
						0x1,
						0x1,
						0xa0de,
						0x20,
						0x33d76,
						0x20,
						0x79f4,
						0x20,
						0x7fb8,
						0x20,
						0xa95d,
						0x20,
						0x7df7,
						0x20,
						0x95aa,
						0x20,
						0x4a817c800,
						0x4a817c800,
						0x9063b9,
						0x3fd,
						0xa,
						0x4a817c800,
						0x0,
						0x4a817c800,
					},
				},
			},
		},
	}
	for _, testDef := range testDefs {
		cborBytes, err := hex.DecodeString(testDef.updateCbor)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		var tmpUpdate conway.ConwayProtocolParameterUpdate
		if _, err := cbor.Decode(cborBytes, &tmpUpdate); err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		tmpParams := testDef.startParams
		tmpParams.Update(&tmpUpdate)
		if !reflect.DeepEqual(tmpParams, testDef.expectedParams) {
			t.Fatalf(
				"did not get expected params:\n     got: %#v\n  wanted: %#v",
				tmpParams,
				testDef.expectedParams,
			)
		}
	}
}

func TestConwayProtocolParameterUpdateRejectsProtocolVersionField(
	t *testing.T,
) {
	encoded, err := hex.DecodeString("a10e820900")
	require.NoError(t, err)
	var update conway.ConwayProtocolParameterUpdate
	require.Error(t, update.UnmarshalCBOR(encoded))
}

// TestConwayProtocolParameterUpdate_CostModelLengthForwardCompat asserts that
// a ConwayProtocolParameterUpdate whose Plutus cost-model arrays are longer
// than today's PV10 baselines round-trips through CBOR without truncation.
// PV11 (vanRossem) and later hard forks may extend cost models with new
// builtins; gouroboros must accept the longer arrays.
func TestConwayProtocolParameterUpdate_CostModelLengthForwardCompat(
	t *testing.T,
) {
	const v1Len, v2Len, v3Len = 200, 220, 350
	v1 := make([]int64, v1Len)
	v2 := make([]int64, v2Len)
	v3 := make([]int64, v3Len)
	for i := range v1 {
		v1[i] = int64(i + 1)
	}
	for i := range v2 {
		v2[i] = int64(1000 + i)
	}
	for i := range v3 {
		v3[i] = int64(1_000_000 - i)
	}

	upd := conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{0: v1, 1: v2, 2: v3},
	}

	cborData, err := cbor.Encode(upd)
	assert.NoError(t, err)
	assert.NotEmpty(t, cborData)

	var decoded conway.ConwayProtocolParameterUpdate
	_, err = cbor.Decode(cborData, &decoded)
	assert.NoError(t, err)

	assert.Len(t, decoded.CostModels[0], v1Len)
	assert.Len(t, decoded.CostModels[1], v2Len)
	assert.Len(t, decoded.CostModels[2], v3Len)
	assert.Equal(t, v1, decoded.CostModels[0])
	assert.Equal(t, v2, decoded.CostModels[1])
	assert.Equal(t, v3, decoded.CostModels[2])
}

func TestConwayProtocolParameterUpdateCostModelLanguageIDDomain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		id      uint
		wantErr bool
	}{
		{name: "unknown Word8 ID remains valid", id: 255},
		{name: "out-of-domain ID rejected", id: 256, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode(map[int]any{
				18: map[uint][]int64{tc.id: {1}},
			})
			require.NoError(t, err)
			var update conway.ConwayProtocolParameterUpdate
			err = update.UnmarshalCBOR(encoded)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Contains(t, update.CostModels, tc.id)
			}
		})
	}
	var params conway.ConwayProtocolParameters
	require.Error(t, params.Update(&conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{256: {1}},
	}))
}

func TestConwayProtocolParameterUpdateRejectsUnknownTags(t *testing.T) {
	encoded, err := cbor.Encode(map[int]any{34: uint64(1)})
	require.NoError(t, err)
	var update conway.ConwayProtocolParameterUpdate
	require.Error(t, update.UnmarshalCBOR(encoded))
}

func TestConwayProtocolParameterUpdateRejectsExtraTupleFields(t *testing.T) {
	encoded, err := cbor.Encode(map[int]any{25: []uint64{1, 2, 3, 4, 5, 6}})
	require.NoError(t, err)
	var update conway.ConwayProtocolParameterUpdate
	require.Error(t, update.UnmarshalCBOR(encoded))
}

func TestConwayProtocolParameterUpdateRejectsNullForNonNullableFields(
	t *testing.T,
) {
	for _, tag := range []int{
		0, 1, 5, 6, 16, 17, 18, 20, 21, 25, 26, 30, 31,
	} {
		t.Run(fmt.Sprintf("tag_%d", tag), func(t *testing.T) {
			encoded, err := cbor.Encode(map[int]any{tag: nil})
			require.NoError(t, err)
			var update conway.ConwayProtocolParameterUpdate
			require.Error(t, update.UnmarshalCBOR(encoded))
		})
	}
}

// TestConwayProtocolParameters_UpdateAcceptsLongerCostModel asserts that
// merging a ConwayProtocolParameterUpdate over existing protocol parameters
// preserves the entire incoming cost-model slice, even when it is longer than
// the existing one. Guards against silent truncation when PV11+ extends the
// PlutusV3 cost model.
func TestConwayProtocolParameters_UpdateAcceptsLongerCostModel(t *testing.T) {
	const newV3Len = 350
	newV3 := make([]int64, newV3Len)
	for i := range newV3 {
		newV3[i] = int64(i)
	}

	base := &conway.ConwayProtocolParameters{
		CostModels: map[uint][]int64{2: {1, 2, 3}},
	}
	upd := &conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{2: newV3},
	}

	base.Update(upd)

	assert.Len(t, base.CostModels[2], newV3Len)
	assert.Equal(t, newV3, base.CostModels[2])
}

// TestConwayUpdateFromGenesis_PlutusV3CostModelLengthForwardCompat asserts
// that loading a ConwayGenesis whose PlutusV3CostModel is longer than today's
// PV10 baseline copies the full slice into protocol parameters. Cardano
// genesis files for PV11+ are expected to ship extended PlutusV3 cost models.
func TestConwayUpdateFromGenesis_PlutusV3CostModelLengthForwardCompat(
	t *testing.T,
) {
	const v3Len = 350
	v3 := make([]int64, v3Len)
	for i := range v3 {
		v3[i] = int64(2_000_000 + i)
	}
	g := &conway.ConwayGenesis{PlutusV3CostModel: v3}

	p := &conway.ConwayProtocolParameters{}
	if err := p.UpdateFromGenesis(g); err != nil {
		t.Fatalf("UpdateFromGenesis: %v", err)
	}

	assert.Len(t, p.CostModels[2], v3Len)
	assert.Equal(t, v3, p.CostModels[2])
}

func TestConwayProtocolParameters_UpdateCopiesFields(t *testing.T) {
	base := &conway.ConwayProtocolParameters{}
	upd := &conway.ConwayProtocolParameterUpdate{}
	a := uint(11)
	mt := uint(2222)
	ada := uint64(7777)
	upd.MinFeeA = &a
	upd.MaxTxSize = &mt
	upd.AdaPerUtxoByte = &ada
	upd.CostModels = map[uint][]int64{0: {9}, 2: {8, 7}}

	base.Update(upd)
	if base.MinFeeA != 11 {
		t.Fatalf("MinFeeA not updated: got %d", base.MinFeeA)
	}
	if base.MaxTxSize != 2222 {
		t.Fatalf("MaxTxSize not updated: got %d", base.MaxTxSize)
	}
	if base.AdaPerUtxoByte != 7777 {
		t.Fatalf("AdaPerUtxoByte not updated: got %d", base.AdaPerUtxoByte)
	}
	if !reflect.DeepEqual(base.CostModels, upd.CostModels) {
		t.Fatalf(
			"CostModels not updated: got %+v want %+v",
			base.CostModels,
			upd.CostModels,
		)
	}
}

func TestConwayProtocolParamsUpdateFromGenesis(t *testing.T) {
	// The reader requires every protocol parameter key, so the genesis comes
	// from the mainnet file with one value changed. Parameters outside the
	// genesis (MaxBlockBodySize) must survive, and the genesis value must land.
	data, err := os.ReadFile("testdata/mainnet-conway-genesis.json")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	doc := map[string]any{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	doc["govActionDeposit"] = 123456789
	genesisJson, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tmpGenesis, err := conway.NewConwayGenesisFromReader(
		bytes.NewReader(genesisJson),
	)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tmpParams := conway.ConwayProtocolParameters{MaxBlockBodySize: 1}
	if err := tmpParams.UpdateFromGenesis(&tmpGenesis); err != nil {
		t.Fatalf("unexpected error updating pparams from genesis: %s", err)
	}
	if tmpParams.MaxBlockBodySize != 1 {
		t.Fatalf("MaxBlockBodySize changed: got %d", tmpParams.MaxBlockBodySize)
	}
	if tmpParams.GovActionDeposit != 123456789 {
		t.Fatalf(
			"GovActionDeposit: got %d, wanted 123456789",
			tmpParams.GovActionDeposit,
		)
	}
}

func TestUtxorpc(t *testing.T) {
	// Define test cases
	testDefs := []struct {
		startParams     conway.ConwayProtocolParameters
		expectedUtxorpc *utxorpc.PParams
	}{
		{
			startParams: conway.ConwayProtocolParameters{
				AdaPerUtxoByte:     44,
				MaxTxSize:          16384,
				MinFeeA:            500,
				MinFeeB:            2,
				MaxBlockBodySize:   65536,
				MaxBlockHeaderSize: 1024,
				KeyDeposit:         2000,
				PoolDeposit:        500000,
				MaxEpoch:           2160,
				NOpt:               100,
				A0:                 &cbor.Rat{Rat: big.NewRat(1, 2)},
				Rho:                &cbor.Rat{Rat: big.NewRat(3, 4)},
				Tau:                &cbor.Rat{Rat: big.NewRat(5, 6)},
				MinPoolCost:        340000000,
				ProtocolVersion: common.ProtocolParametersProtocolVersion{
					Major: 8,
					Minor: 0,
				},
				MaxValueSize:         1024,
				CollateralPercentage: 150,
				MaxCollateralInputs:  5,
				ExecutionCosts: common.ExUnitPrice{
					MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
					StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
				},
				MaxTxExUnits: common.ExUnits{
					Memory: 1000000,
					Steps:  200000,
				},
				MaxBlockExUnits: common.ExUnits{
					Memory: 5000000,
					Steps:  1000000,
				},
				// Keys follow the real cardano-ledger wire convention:
				// 0-indexed (0=PlutusV1, 1=PlutusV2, 2=PlutusV3).
				CostModels: map[uint][]int64{
					0: {100, 200, 300},
					1: {400, 500, 600},
					2: {700, 800, 900},
				},
			},
			expectedUtxorpc: &utxorpc.PParams{
				CoinsPerUtxoByte: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 44},
				},
				MaxTxSize: 16384,
				MinFeeCoefficient: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 500},
				},
				MinFeeConstant: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 2},
				},
				MaxBlockBodySize:   65536,
				MaxBlockHeaderSize: 1024,
				StakeKeyDeposit: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 2000},
				},
				PoolDeposit: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 500000},
				},
				PoolRetirementEpochBound: 2160,
				DesiredNumberOfPools:     100,
				PoolInfluence: &utxorpc.RationalNumber{
					Numerator:   int32(1),
					Denominator: uint32(2),
				},
				MonetaryExpansion: &utxorpc.RationalNumber{
					Numerator:   int32(3),
					Denominator: uint32(4),
				},
				TreasuryExpansion: &utxorpc.RationalNumber{
					Numerator:   int32(5),
					Denominator: uint32(6),
				},
				MinPoolCost: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 340000000},
				},
				ProtocolVersion: &utxorpc.ProtocolVersion{
					Major: 8,
					Minor: 0,
				},
				MaxValueSize:         1024,
				CollateralPercentage: 150,
				MaxCollateralInputs:  5,
				CostModels: &utxorpc.CostModels{
					PlutusV1: &utxorpc.CostModel{
						Values: []int64{100, 200, 300},
					},
					PlutusV2: &utxorpc.CostModel{
						Values: []int64{400, 500, 600},
					},
					PlutusV3: &utxorpc.CostModel{
						Values: []int64{700, 800, 900},
					},
				},
				Prices: &utxorpc.ExPrices{
					Memory: &utxorpc.RationalNumber{
						Numerator:   int32(1),
						Denominator: uint32(2),
					},
					Steps: &utxorpc.RationalNumber{
						Numerator:   int32(2),
						Denominator: uint32(3),
					},
				},
				MaxExecutionUnitsPerTransaction: &utxorpc.ExUnits{
					Memory: 1000000,
					Steps:  200000,
				},
				MaxExecutionUnitsPerBlock: &utxorpc.ExUnits{
					Memory: 5000000,
					Steps:  1000000,
				},
				// GovActionDeposit/DRepDeposit are plain uint64 fields (not
				// pointers) on ConwayProtocolParameters, so
				// common.ToUtxorpcBigInt always returns a non-nil BigInt,
				// even for the zero value left unset by this test case.
				GovernanceActionDeposit: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 0},
				},
				DrepDeposit: &utxorpc.BigInt{
					BigInt: &utxorpc.BigInt_Int{Int: 0},
				},
			},
		},
	}

	for _, testDef := range testDefs {
		result, err := testDef.startParams.Utxorpc()
		if err != nil {
			t.Fatalf("Utxorpc() conversion failed")
		}
		// Compare the result with the expected value
		if !reflect.DeepEqual(result, testDef.expectedUtxorpc) {
			t.Fatalf(
				"Utxorpc() test failed:\nExpected: %#v\nGot: %#v",
				testDef.expectedUtxorpc,
				result,
			)
		}
	}
}

// TestConwayUtxorpc_GovernanceFields is the regression test for the
// node-parity audit finding that Utxorpc() silently omitted every Conway
// governance parameter: GovActionDeposit, DRepDeposit, voting thresholds,
// committee settings, governance-action validity period, and the
// reference-script fee rational. Before this fix, changing e.g.
// GovActionDeposit produced an identical, empty node-parity diff because
// none of these fields ever reached the returned *utxorpc.PParams. Each
// field below is given a distinct value (and, for the voting-threshold
// lists, distinct per-position values) so a mapping mistake -- a dropped
// field or a misordered threshold list -- makes this test fail rather than
// passing by coincidence.
func TestConwayUtxorpc_GovernanceFields(t *testing.T) {
	rat := func(num, den int64) cbor.Rat {
		return cbor.Rat{Rat: big.NewRat(num, den)}
	}
	params := conway.ConwayProtocolParameters{
		// Fields required by Utxorpc()'s existing sanity checks.
		A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
		Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
		Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
		},
		// Newly-mapped governance fields under test, each a distinct value.
		MinFeeRefScriptCostPerByte: &cbor.Rat{Rat: big.NewRat(15, 2)},
		PoolVotingThresholds: conway.PoolVotingThresholds{
			MotionNoConfidence:    rat(1, 11),
			CommitteeNormal:       rat(2, 11),
			CommitteeNoConfidence: rat(3, 11),
			HardForkInitiation:    rat(4, 11),
			PpSecurityGroup:       rat(5, 11),
		},
		DRepVotingThresholds: conway.DRepVotingThresholds{
			MotionNoConfidence:    rat(1, 13),
			CommitteeNormal:       rat(2, 13),
			CommitteeNoConfidence: rat(3, 13),
			UpdateToConstitution:  rat(4, 13),
			HardForkInitiation:    rat(5, 13),
			PpNetworkGroup:        rat(6, 13),
			PpEconomicGroup:       rat(7, 13),
			PpTechnicalGroup:      rat(8, 13),
			PpGovGroup:            rat(9, 13),
			TreasuryWithdrawal:    rat(10, 13),
		},
		MinCommitteeSize:        7,
		CommitteeTermLimit:      365,
		GovActionValidityPeriod: 30000,
		// Matches the exact scenario from the node-parity audit: a changed
		// GovActionDeposit must produce a different Utxorpc() value.
		GovActionDeposit:     100000000001,
		DRepDeposit:          500000000,
		DRepInactivityPeriod: 20,
	}

	result, err := params.Utxorpc()
	if err != nil {
		t.Fatalf("Utxorpc() conversion failed: %v", err)
	}

	assert.Equal(t,
		&utxorpc.RationalNumber{Numerator: 15, Denominator: 2},
		result.MinFeeScriptRefCostPerByte,
		"MinFeeScriptRefCostPerByte",
	)
	assert.Equal(t,
		&utxorpc.VotingThresholds{
			Thresholds: []*utxorpc.RationalNumber{
				{Numerator: 1, Denominator: 11},
				{Numerator: 2, Denominator: 11},
				{Numerator: 3, Denominator: 11},
				{Numerator: 4, Denominator: 11},
				{Numerator: 5, Denominator: 11},
			},
		},
		result.PoolVotingThresholds,
		"PoolVotingThresholds",
	)
	assert.Equal(t,
		&utxorpc.VotingThresholds{
			Thresholds: []*utxorpc.RationalNumber{
				{Numerator: 1, Denominator: 13},
				{Numerator: 2, Denominator: 13},
				{Numerator: 3, Denominator: 13},
				{Numerator: 4, Denominator: 13},
				{Numerator: 5, Denominator: 13},
				{Numerator: 6, Denominator: 13},
				{Numerator: 7, Denominator: 13},
				{Numerator: 8, Denominator: 13},
				{Numerator: 9, Denominator: 13},
				{Numerator: 10, Denominator: 13},
			},
		},
		result.DrepVotingThresholds,
		"DrepVotingThresholds",
	)
	assert.Equal(t, uint32(7), result.MinCommitteeSize, "MinCommitteeSize")
	assert.Equal(
		t,
		uint64(365),
		result.CommitteeTermLimit,
		"CommitteeTermLimit",
	)
	assert.Equal(
		t,
		uint64(30000),
		result.GovernanceActionValidityPeriod,
		"GovernanceActionValidityPeriod",
	)
	assert.Equal(t,
		common.ToUtxorpcBigInt(100000000001),
		result.GovernanceActionDeposit,
		"GovernanceActionDeposit",
	)
	assert.Equal(t,
		common.ToUtxorpcBigInt(500000000),
		result.DrepDeposit,
		"DrepDeposit",
	)
	assert.Equal(
		t,
		uint64(20),
		result.DrepInactivityPeriod,
		"DrepInactivityPeriod",
	)

	// Changing GovActionDeposit must change the converted value -- this is
	// the exact audit scenario (100000000000 -> 100000000001 previously
	// produced an identical, empty diff).
	changed := params
	changed.GovActionDeposit = 100000000000
	changedResult, err := changed.Utxorpc()
	if err != nil {
		t.Fatalf("Utxorpc() conversion failed: %v", err)
	}
	assert.NotEqual(
		t,
		result.GovernanceActionDeposit,
		changedResult.GovernanceActionDeposit,
		"GovActionDeposit change must be visible in Utxorpc() output",
	)
}

// TestConwayUtxorpc_GovernanceFields_UnsetVotingThresholdsOmitted verifies
// that a ConwayProtocolParameters value with unset (zero-value)
// PoolVotingThresholds/DRepVotingThresholds/MinFeeRefScriptCostPerByte -- as
// happens when a value is constructed directly rather than decoded from a
// full on-chain protocol-parameters value or genesis -- leaves the
// corresponding utxorpc fields nil instead of emitting a spurious all-zero
// VotingThresholds list, which would misrepresent a real 0/0 rational as a
// present-but-degenerate threshold.
func TestConwayUtxorpc_GovernanceFields_UnsetVotingThresholdsOmitted(
	t *testing.T,
) {
	params := conway.ConwayProtocolParameters{
		A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
		Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
		Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
		},
	}
	result, err := params.Utxorpc()
	if err != nil {
		t.Fatalf("Utxorpc() conversion failed: %v", err)
	}
	assert.Nil(t, result.MinFeeScriptRefCostPerByte)
	assert.Nil(t, result.PoolVotingThresholds)
	assert.Nil(t, result.DrepVotingThresholds)
}

// TestConwayUtxorpc_MinFeeRefScriptCostPerByteNilEmbeddedRatDoesNotPanic
// verifies that MinFeeRefScriptCostPerByte's nested rational may be unset.
// The nil check in Utxorpc()'s validation guard must cover
// that outer pointer -- a non-nil *cbor.Rat whose embedded *big.Rat is
// itself nil (the same "unset" representation
// TestConwayUtxorpc_GovernanceFields_UnsetVotingThresholdsOmitted's
// zero-value fields use, just wrapped in a non-nil pointer instead of a
// nil one) reached a call to Num() on a nil *big.Rat and panicked, before
// the nil-safe ratPtrToUtxorpcRationalNumber conversion ever got a chance
// to correctly return nil for it.
func TestConwayUtxorpc_MinFeeRefScriptCostPerByteNilEmbeddedRatDoesNotPanic(
	t *testing.T,
) {
	params := conway.ConwayProtocolParameters{
		A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
		Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
		Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
		},
		// Non-nil *cbor.Rat, nil embedded *big.Rat -- the panic-inducing
		// shape, distinct from a nil MinFeeRefScriptCostPerByte pointer
		// entirely (already covered by the unset-fields test above).
		MinFeeRefScriptCostPerByte: &cbor.Rat{},
	}

	require.NotPanics(t, func() {
		result, err := params.Utxorpc()
		require.NoError(t, err)
		assert.Nil(t, result.MinFeeScriptRefCostPerByte)
	})
}

// Mandatory rational fields reject both a nil wrapper and a nil embedded
// value. Optional rational fields use an embedded nil to represent "unset."
func TestConwayUtxorpc_MandatoryRatFieldNilEmbeddedRatRejectedNotPanic(
	t *testing.T,
) {
	validBase := func() conway.ConwayProtocolParameters {
		return conway.ConwayProtocolParameters{
			A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
			Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
			ExecutionCosts: common.ExUnitPrice{
				MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
				StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
			},
		}
	}

	tests := []struct {
		name   string
		mutate func(*conway.ConwayProtocolParameters)
	}{
		{"A0", func(p *conway.ConwayProtocolParameters) {
			p.A0 = &cbor.Rat{}
		}},
		{"Rho", func(p *conway.ConwayProtocolParameters) {
			p.Rho = &cbor.Rat{}
		}},
		{"Tau", func(p *conway.ConwayProtocolParameters) {
			p.Tau = &cbor.Rat{}
		}},
		{"memory price", func(p *conway.ConwayProtocolParameters) {
			p.ExecutionCosts.MemPrice = &cbor.Rat{}
		}},
		{"step price", func(p *conway.ConwayProtocolParameters) {
			p.ExecutionCosts.StepPrice = &cbor.Rat{}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := validBase()
			tt.mutate(&params)

			require.NotPanics(t, func() {
				_, err := params.Utxorpc()
				require.Error(t, err)
			})
		})
	}
}

func TestConwayUtxorpc_VotingThresholdProjectsWord64(t *testing.T) {
	base := conway.ConwayProtocolParameters{
		A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
		Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
		Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
		},
	}
	wide := cbor.Rat{
		Rat: big.NewRat(int64(math.MaxInt32)+1, 1),
	}
	normal := cbor.Rat{Rat: big.NewRat(1, 2)}

	t.Run("pool voting threshold", func(t *testing.T) {
		params := base
		params.PoolVotingThresholds = conway.PoolVotingThresholds{
			MotionNoConfidence:    wide,
			CommitteeNormal:       normal,
			CommitteeNoConfidence: normal,
			HardForkInitiation:    normal,
			PpSecurityGroup:       normal,
		}
		got, err := params.Utxorpc()
		require.NoError(t, err)
		require.Equal(
			t,
			int32(math.MaxInt32),
			got.PoolVotingThresholds.Thresholds[0].Numerator,
		)
	})

	t.Run("drep voting threshold", func(t *testing.T) {
		params := base
		params.DRepVotingThresholds = conway.DRepVotingThresholds{
			MotionNoConfidence:    wide,
			CommitteeNormal:       normal,
			CommitteeNoConfidence: normal,
			UpdateToConstitution:  normal,
			HardForkInitiation:    normal,
			PpNetworkGroup:        normal,
			PpEconomicGroup:       normal,
			PpTechnicalGroup:      normal,
			PpGovGroup:            normal,
			TreasuryWithdrawal:    normal,
		}
		got, err := params.Utxorpc()
		require.NoError(t, err)
		require.Equal(
			t,
			int32(math.MaxInt32),
			got.DrepVotingThresholds.Thresholds[0].Numerator,
		)
	})
}

func TestConwayUtxorpc_MinCommitteeSizeOutOfRangeRejected(t *testing.T) {
	base := conway.ConwayProtocolParameters{
		A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
		Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
		Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
		},
	}

	t.Run("in range", func(t *testing.T) {
		params := base
		params.MinCommitteeSize = 7
		_, err := params.Utxorpc()
		require.NoError(t, err)
	})

	t.Run("beyond uint32 range", func(t *testing.T) {
		if bits.UintSize <= 32 {
			t.Skip("uint cannot exceed uint32 range on a 32-bit build")
		}
		params := base
		beyondUint32 := uint64(math.MaxUint32) + 1
		params.MinCommitteeSize = uint(beyondUint32)
		_, err := params.Utxorpc()
		require.Error(t, err)
	})
}

func TestConwayProtocolParameterUpdateUtxorpcRejectsWideCommitteeSize(
	t *testing.T,
) {
	largest := uint(math.MaxUint16)
	update := conway.ConwayProtocolParameterUpdate{MinCommitteeSize: &largest}
	got, err := update.Utxorpc()
	require.NoError(t, err)
	require.Equal(t, uint32(math.MaxUint16), got.MinCommitteeSize)

	beyond := uint(math.MaxUint16 + 1)
	update.MinCommitteeSize = &beyond
	_, err = update.Utxorpc()
	require.ErrorContains(t, err, "committee size")
}

func TestConwayProtocolParameterUpdateUtxorpcRejectsWideVersion(t *testing.T) {
	if bits.UintSize <= 32 {
		t.Skip("uint cannot exceed uint32 range on a 32-bit build")
	}
	beyondUint32Value := uint64(math.MaxUint32) + 1
	beyondUint32 := uint(beyondUint32Value)
	for _, tc := range []struct {
		name    string
		version common.ProtocolParametersProtocolVersion
	}{
		{
			name: "major",
			version: common.ProtocolParametersProtocolVersion{
				Major: beyondUint32,
			},
		},
		{
			name: "minor",
			version: common.ProtocolParametersProtocolVersion{
				Minor: beyondUint32,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := conway.ConwayProtocolParameterUpdate{
				ProtocolVersion: &tc.version,
			}
			_, err := update.Utxorpc()
			require.ErrorContains(t, err, "protocol version")
		})
	}
}

func TestConwayProtocolParameterUpdateUtxorpcRejectsPartialPrices(
	t *testing.T,
) {
	price := &cbor.Rat{Rat: big.NewRat(1, 2)}
	unset := &cbor.Rat{}
	for _, tc := range []struct {
		name  string
		costs common.ExUnitPrice
	}{
		{name: "missing memory", costs: common.ExUnitPrice{StepPrice: price}},
		{name: "missing steps", costs: common.ExUnitPrice{MemPrice: price}},
		{
			name: "unset memory",
			costs: common.ExUnitPrice{
				MemPrice: unset, StepPrice: price,
			},
		},
		{
			name: "unset steps",
			costs: common.ExUnitPrice{
				MemPrice: price, StepPrice: unset,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := conway.ConwayProtocolParameterUpdate{
				ExecutionCosts: &tc.costs,
			}
			_, err := update.Utxorpc()
			require.ErrorContains(t, err, "execution costs")
		})
	}
}

// TestConwayUtxorpc_ValueBeyondInt64RangeRejected verifies that the range
// checks for voting thresholds, A0, Rho, Tau, and execution-cost prices
// compare the big integers directly. big.Int.Int64() is undefined for a
// value that does not fit in int64, so narrowing before checking could let a
// value such as 2^64+1 pass undetected. This covers both A0 and a voting
// threshold.
func TestConwayUtxorpc_ValueBeyondInt64RangeRejected(t *testing.T) {
	beyondInt64 := new(big.Int).Lsh(big.NewInt(1), 64) // 2^64
	beyondInt64.Add(beyondInt64, big.NewInt(1))        // 2^64 + 1
	badRat := new(big.Rat).SetFrac(beyondInt64, big.NewInt(1))

	validBase := func() conway.ConwayProtocolParameters {
		return conway.ConwayProtocolParameters{
			A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
			Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
			ExecutionCosts: common.ExUnitPrice{
				MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
				StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
			},
		}
	}

	t.Run("A0 guard", func(t *testing.T) {
		params := validBase()
		params.A0 = &cbor.Rat{Rat: badRat}
		_, err := params.Utxorpc()
		require.Error(t, err)
	})

	t.Run("voting threshold", func(t *testing.T) {
		params := validBase()
		params.PoolVotingThresholds = conway.PoolVotingThresholds{
			MotionNoConfidence: cbor.Rat{Rat: badRat},
		}
		_, err := params.Utxorpc()
		require.Error(t, err)
	})
}

// An invalid threshold after an unset field must still be validated even
// though the incomplete threshold set is omitted from the projection.
func TestConwayUtxorpc_VotingThresholdInvalidAfterUnsetField(
	t *testing.T,
) {
	base := conway.ConwayProtocolParameters{
		A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
		Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
		Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
		},
	}
	tooWide := new(big.Int).Lsh(big.NewInt(1), 64)
	tooWide.Add(tooWide, big.NewInt(1))
	invalid := cbor.Rat{Rat: new(big.Rat).SetFrac(tooWide, big.NewInt(1))}

	t.Run("pool voting threshold", func(t *testing.T) {
		params := base
		params.PoolVotingThresholds = conway.PoolVotingThresholds{
			// MotionNoConfidence left unset (zero-value cbor.Rat).
			CommitteeNormal: invalid,
		}
		_, err := params.Utxorpc()
		require.Error(t, err)
	})

	t.Run("drep voting threshold", func(t *testing.T) {
		params := base
		params.DRepVotingThresholds = conway.DRepVotingThresholds{
			// MotionNoConfidence left unset (zero-value cbor.Rat).
			CommitteeNormal: invalid,
		}
		_, err := params.Utxorpc()
		require.Error(t, err)
	})
}

// Unit test for ConwayTransactionBody.Utxorpc()
func TestConwayTransactionBody_Utxorpc(t *testing.T) {
	input := shelley.MustNewShelleyTransactionInput(
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		1,
	)
	var inputSet conway.ConwayTransactionInputSet
	inputSet.SetItems([]shelley.ShelleyTransactionInput{input})

	address := common.Address{}
	output := babbage.BabbageTransactionOutput{
		OutputAddress: address,
		OutputAmount:  mary.MaryTransactionOutputValue{Amount: 5000},
	}
	txCollateral := cbor.NewSetType(
		[]shelley.ShelleyTransactionInput{input},
		false,
	)
	txTotalCollateral := uint64(200)
	txReferenceInputs := cbor.NewSetType(
		[]shelley.ShelleyTransactionInput{input},
		false,
	)
	txAuxDataHash := &common.Blake2b256{0xde, 0xad, 0xbe, 0xef}
	txValidityIntervalStart := uint64(4000)
	var signer common.Blake2b224
	copy(signer[:], []byte{0xab, 0xcd, 0xef})
	txRequiredSigners := cbor.NewSetType(
		[]common.Blake2b224{signer},
		false,
	)
	txScriptDataHash := &common.Blake2b256{0xba, 0xad, 0xf0, 0x0d}
	txMint := &common.MultiAsset[common.MultiAssetTypeMint]{}

	body := conway.ConwayTransactionBody{
		TxInputs:                inputSet,
		TxOutputs:               []babbage.BabbageTransactionOutput{output},
		TxFee:                   1000,
		Ttl:                     5000,
		TxCollateral:            txCollateral,
		TxTotalCollateral:       txTotalCollateral,
		TxReferenceInputs:       txReferenceInputs,
		TxAuxDataHash:           txAuxDataHash,
		TxValidityIntervalStart: txValidityIntervalStart,
		TxRequiredSigners:       txRequiredSigners,
		TxScriptDataHash:        txScriptDataHash,
		TxMint:                  txMint,
	}

	got, err := body.Utxorpc()
	if err != nil {
		t.Fatalf(
			"Could not convert the transaction body to utxorpc format %v",
			err,
		)
	}

	if got.Fee.GetInt() != 1000 {
		t.Errorf("Fee mismatch: got %d, want 1000", got.Fee.GetInt())
	}
	if len(got.Inputs) != 1 {
		t.Errorf("Expected 1 input, got %d", len(got.Inputs))
	}
	if len(got.Outputs) != 1 {
		t.Fatalf("Expected 1 output, got %d", len(got.Outputs))
	}
	coin := got.Outputs[0].Coin
	if bigInt := coin.GetBigUInt(); bigInt != nil {
		coinValue := new(big.Int).SetBytes(bigInt).Uint64()
		if coinValue != uint64(5000) {
			t.Errorf(
				"Output coin mismatch: got %d, want 5000",
				coinValue,
			)
		}
	} else if coin.GetInt() != 5000 {
		t.Errorf("Output coin mismatch: got %d, want 5000", coin.GetInt())
	}
	if len(got.Hash) == 0 {
		t.Error("Expected non-empty transaction hash")
	}
}

// Unit test for ConwayTransaction.Utxorpc()
func TestConwayTransaction_Utxorpc(t *testing.T) {
	input := shelley.MustNewShelleyTransactionInput(
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		0,
	)
	var inputSet conway.ConwayTransactionInputSet
	inputSet.SetItems([]shelley.ShelleyTransactionInput{input})

	address := common.Address{}
	output := babbage.BabbageTransactionOutput{
		OutputAddress: address,
		OutputAmount:  mary.MaryTransactionOutputValue{Amount: 5000},
	}

	txCollateral := cbor.NewSetType(
		[]shelley.ShelleyTransactionInput{input},
		false,
	)
	txTotalCollateral := uint64(200)
	txReferenceInputs := cbor.NewSetType(
		[]shelley.ShelleyTransactionInput{input},
		false,
	)
	txAuxDataHash := &common.Blake2b256{0xde, 0xad, 0xbe, 0xef}
	txValidityIntervalStart := uint64(4000)
	var signer common.Blake2b224
	copy(signer[:], []byte{0xab, 0xcd, 0xef})
	txRequiredSigners := cbor.NewSetType(
		[]common.Blake2b224{signer},
		false,
	)
	txScriptDataHash := &common.Blake2b256{0xba, 0xad, 0xf0, 0x0d}
	txMint := &common.MultiAsset[common.MultiAssetTypeMint]{}

	body := conway.ConwayTransactionBody{
		TxInputs:                inputSet,
		TxOutputs:               []babbage.BabbageTransactionOutput{output},
		TxFee:                   1000,
		Ttl:                     5000,
		TxCollateral:            txCollateral,
		TxTotalCollateral:       txTotalCollateral,
		TxReferenceInputs:       txReferenceInputs,
		TxAuxDataHash:           txAuxDataHash,
		TxValidityIntervalStart: txValidityIntervalStart,
		TxRequiredSigners:       txRequiredSigners,
		TxScriptDataHash:        txScriptDataHash,
		TxMint:                  txMint,
	}

	tx := &conway.ConwayTransaction{
		Body:      body,
		TxIsValid: true,
	}

	got, err := tx.Utxorpc()
	if err != nil {
		t.Fatalf("Could not convert transaction to utxorpc format: %v", err)
	}

	if got.Fee.GetInt() != 1000 {
		t.Errorf(
			"Transaction fee mismatch: got %d, want 1000",
			got.Fee.GetInt(),
		)
	}
	if len(got.Inputs) != 1 {
		t.Errorf("Expected 1 input, got %d", len(got.Inputs))
	}
	if len(got.Outputs) != 1 {
		t.Fatalf("Expected 1 output, got %d", len(got.Outputs))
	}
	coin := got.Outputs[0].Coin
	if bigInt := coin.GetBigUInt(); bigInt != nil {
		coinValue := new(big.Int).SetBytes(bigInt).Uint64()
		if coinValue != uint64(5000) {
			t.Errorf(
				"Output coin mismatch: got %d, want 5000",
				coinValue,
			)
		}
	} else if coin.GetInt() != 5000 {
		t.Errorf("Output coin mismatch: got %d, want 5000", coin.GetInt())
	}
	if len(got.Hash) == 0 {
		t.Error("Expected non-empty transaction hash")
	}
}

func TestConwayProtocolParameters_CborRoundTrip(t *testing.T) {
	// Test CBOR round-trip for Conway protocol parameters (CIP-0009)
	params := &conway.ConwayProtocolParameters{
		MinFeeA:            44,
		MinFeeB:            155381,
		MaxBlockBodySize:   90112,
		MaxTxSize:          16384,
		MaxBlockHeaderSize: 1100,
		KeyDeposit:         2000000,
		PoolDeposit:        500000000,
		MaxEpoch:           18,
		NOpt:               150,
		A0:                 &cbor.Rat{Rat: big.NewRat(1, 2)},
		Rho:                &cbor.Rat{Rat: big.NewRat(3, 100000)},
		Tau:                &cbor.Rat{Rat: big.NewRat(1, 20)},
		ProtocolVersion: common.ProtocolParametersProtocolVersion{
			Major: 9,
			Minor: 0,
		},
		MinPoolCost:    340000000,
		AdaPerUtxoByte: 4310,
		CostModels:     map[uint][]int64{0: {1, 2, 3}},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(577, 10000)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(721, 10000000)},
		},
		MaxTxExUnits: common.ExUnits{
			Memory: 14000000,
			Steps:  10000000000,
		},
		MaxBlockExUnits: common.ExUnits{
			Memory: 62000000,
			Steps:  40000000000,
		},
		MaxValueSize:         5000,
		CollateralPercentage: 150,
		MaxCollateralInputs:  3,
		PoolVotingThresholds: conway.PoolVotingThresholds{
			MotionNoConfidence:    cbor.Rat{Rat: big.NewRat(51, 100)},
			CommitteeNormal:       cbor.Rat{Rat: big.NewRat(51, 100)},
			CommitteeNoConfidence: cbor.Rat{Rat: big.NewRat(51, 100)},
			HardForkInitiation:    cbor.Rat{Rat: big.NewRat(51, 100)},
			PpSecurityGroup:       cbor.Rat{Rat: big.NewRat(51, 100)},
		},
		DRepVotingThresholds: conway.DRepVotingThresholds{
			MotionNoConfidence:    cbor.Rat{Rat: big.NewRat(51, 100)},
			CommitteeNormal:       cbor.Rat{Rat: big.NewRat(51, 100)},
			CommitteeNoConfidence: cbor.Rat{Rat: big.NewRat(51, 100)},
			UpdateToConstitution:  cbor.Rat{Rat: big.NewRat(51, 100)},
			HardForkInitiation:    cbor.Rat{Rat: big.NewRat(51, 100)},
			PpNetworkGroup:        cbor.Rat{Rat: big.NewRat(51, 100)},
			PpEconomicGroup:       cbor.Rat{Rat: big.NewRat(51, 100)},
			PpTechnicalGroup:      cbor.Rat{Rat: big.NewRat(51, 100)},
			PpGovGroup:            cbor.Rat{Rat: big.NewRat(51, 100)},
			TreasuryWithdrawal:    cbor.Rat{Rat: big.NewRat(51, 100)},
		},
		MinCommitteeSize:           7,
		CommitteeTermLimit:         200,
		GovActionValidityPeriod:    1209600,
		GovActionDeposit:           1000000000,
		DRepDeposit:                500000000,
		DRepInactivityPeriod:       60,
		MinFeeRefScriptCostPerByte: &cbor.Rat{Rat: big.NewRat(15, 1)},
	}

	// Encode to CBOR
	cborData, err := cbor.Encode(params)
	assert.NoError(t, err)
	assert.NotEmpty(t, cborData)

	// Decode back from CBOR
	var decoded conway.ConwayProtocolParameters
	_, err = cbor.Decode(cborData, &decoded)
	assert.NoError(t, err)

	// Verify all fields are preserved - compare dereferenced params with decoded value
	// Note: We compare individual fields because reflect.DeepEqual can have issues
	// with big.Rat internal representations after CBOR round-trip
	assert.Equal(t, params.MinFeeA, decoded.MinFeeA)
	assert.Equal(t, params.MinFeeB, decoded.MinFeeB)
	assert.Equal(t, params.MaxBlockBodySize, decoded.MaxBlockBodySize)
	assert.Equal(t, params.MaxTxSize, decoded.MaxTxSize)
	assert.Equal(t, params.MaxBlockHeaderSize, decoded.MaxBlockHeaderSize)
	assert.Equal(t, params.KeyDeposit, decoded.KeyDeposit)
	assert.Equal(t, params.PoolDeposit, decoded.PoolDeposit)
	assert.Equal(t, params.MaxEpoch, decoded.MaxEpoch)
	assert.Equal(t, params.NOpt, decoded.NOpt)
	assert.Equal(t, params.A0.Rat.RatString(), decoded.A0.Rat.RatString())
	assert.Equal(t, params.Rho.Rat.RatString(), decoded.Rho.Rat.RatString())
	assert.Equal(t, params.Tau.Rat.RatString(), decoded.Tau.Rat.RatString())
	assert.Equal(t, params.ProtocolVersion.Major, decoded.ProtocolVersion.Major)
	assert.Equal(t, params.ProtocolVersion.Minor, decoded.ProtocolVersion.Minor)
	assert.Equal(t, params.MinPoolCost, decoded.MinPoolCost)
	assert.Equal(t, params.AdaPerUtxoByte, decoded.AdaPerUtxoByte)
	assert.Equal(t, params.CostModels, decoded.CostModels)
	assert.Equal(
		t,
		params.ExecutionCosts.MemPrice.Rat.RatString(),
		decoded.ExecutionCosts.MemPrice.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.ExecutionCosts.StepPrice.Rat.RatString(),
		decoded.ExecutionCosts.StepPrice.Rat.RatString(),
	)
	assert.Equal(t, params.MaxTxExUnits, decoded.MaxTxExUnits)
	assert.Equal(t, params.MaxBlockExUnits, decoded.MaxBlockExUnits)
	assert.Equal(t, params.MaxValueSize, decoded.MaxValueSize)
	assert.Equal(t, params.CollateralPercentage, decoded.CollateralPercentage)
	assert.Equal(t, params.MaxCollateralInputs, decoded.MaxCollateralInputs)
	// Pool voting thresholds
	assert.Equal(
		t,
		params.PoolVotingThresholds.MotionNoConfidence.Rat.RatString(),
		decoded.PoolVotingThresholds.MotionNoConfidence.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.PoolVotingThresholds.CommitteeNormal.Rat.RatString(),
		decoded.PoolVotingThresholds.CommitteeNormal.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.PoolVotingThresholds.CommitteeNoConfidence.Rat.RatString(),
		decoded.PoolVotingThresholds.CommitteeNoConfidence.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.PoolVotingThresholds.HardForkInitiation.Rat.RatString(),
		decoded.PoolVotingThresholds.HardForkInitiation.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.PoolVotingThresholds.PpSecurityGroup.Rat.RatString(),
		decoded.PoolVotingThresholds.PpSecurityGroup.Rat.RatString(),
	)
	// DRep voting thresholds
	assert.Equal(
		t,
		params.DRepVotingThresholds.MotionNoConfidence.Rat.RatString(),
		decoded.DRepVotingThresholds.MotionNoConfidence.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.CommitteeNormal.Rat.RatString(),
		decoded.DRepVotingThresholds.CommitteeNormal.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.CommitteeNoConfidence.Rat.RatString(),
		decoded.DRepVotingThresholds.CommitteeNoConfidence.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.UpdateToConstitution.Rat.RatString(),
		decoded.DRepVotingThresholds.UpdateToConstitution.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.HardForkInitiation.Rat.RatString(),
		decoded.DRepVotingThresholds.HardForkInitiation.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.PpNetworkGroup.Rat.RatString(),
		decoded.DRepVotingThresholds.PpNetworkGroup.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.PpEconomicGroup.Rat.RatString(),
		decoded.DRepVotingThresholds.PpEconomicGroup.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.PpTechnicalGroup.Rat.RatString(),
		decoded.DRepVotingThresholds.PpTechnicalGroup.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.PpGovGroup.Rat.RatString(),
		decoded.DRepVotingThresholds.PpGovGroup.Rat.RatString(),
	)
	assert.Equal(
		t,
		params.DRepVotingThresholds.TreasuryWithdrawal.Rat.RatString(),
		decoded.DRepVotingThresholds.TreasuryWithdrawal.Rat.RatString(),
	)
	// Governance parameters
	assert.Equal(t, params.MinCommitteeSize, decoded.MinCommitteeSize)
	assert.Equal(t, params.CommitteeTermLimit, decoded.CommitteeTermLimit)
	assert.Equal(
		t,
		params.GovActionValidityPeriod,
		decoded.GovActionValidityPeriod,
	)
	assert.Equal(t, params.GovActionDeposit, decoded.GovActionDeposit)
	assert.Equal(t, params.DRepDeposit, decoded.DRepDeposit)
	assert.Equal(t, params.DRepInactivityPeriod, decoded.DRepInactivityPeriod)
	assert.Equal(
		t,
		params.MinFeeRefScriptCostPerByte.Rat.RatString(),
		decoded.MinFeeRefScriptCostPerByte.Rat.RatString(),
	)
}

func TestConwayProtocolParameterUpdateToPlutusDataCostModels(t *testing.T) {
	update := conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{
			2: {8, 7},
			0: {1, 2, 3},
		},
	}
	expected := data.NewMap([][2]data.PlutusData{
		{
			testPlutusInteger(18),
			data.NewMap([][2]data.PlutusData{
				{
					testPlutusInteger(0),
					data.NewList(
						testPlutusInteger(1),
						testPlutusInteger(2),
						testPlutusInteger(3),
					),
				},
				{
					testPlutusInteger(2),
					data.NewList(
						testPlutusInteger(8),
						testPlutusInteger(7),
					),
				},
			}),
		},
	})

	result := update.ToPlutusData()
	assert.True(t, expected.Equal(result), "got %#v", result)
}

// TestConwayProtocolParameterUpdate_SecurityGroupFields pins the Conway
// security group: the set of protocol parameters annotated 'SecurityGroup in
// the ConwayPParams record of cardano-ledger
// eras/conway/impl/src/Cardano/Ledger/Conway/PParams.hs (lines 644-711 at
// commit 08773e9a8f911f67209560a4e401369cbb21a0cb). Every other parameter is
// 'NoStakePoolGroup, and cppProtocolVersion is HKDNoUpdate (it is not
// changeable by a ParameterChange action at all).
func TestConwayProtocolParameterUpdate_SecurityGroupFields(t *testing.T) {
	t.Run("empty update touches no security parameter", func(t *testing.T) {
		u := &conway.ConwayProtocolParameterUpdate{}
		if fields := u.SecurityGroupFields(); len(fields) != 0 {
			t.Fatalf("want empty, got %v", fields)
		}
	})

	t.Run("every security group parameter is reported", func(t *testing.T) {
		val := uint(1)
		val64 := uint64(1)
		rat := &cbor.Rat{Rat: big.NewRat(1, 2)}
		u := &conway.ConwayProtocolParameterUpdate{
			MinFeeA:                    &val,
			MinFeeB:                    &val,
			MaxBlockBodySize:           &val,
			MaxTxSize:                  &val,
			MaxBlockHeaderSize:         &val,
			AdaPerUtxoByte:             &val64,
			MaxBlockExUnits:            &common.ExUnits{Memory: 1, Steps: 1},
			MaxValueSize:               &val,
			GovActionDeposit:           &val64,
			MinFeeRefScriptCostPerByte: rat,
		}
		want := []string{
			"MinFeeA",
			"MinFeeB",
			"MaxBlockBodySize",
			"MaxTxSize",
			"MaxBlockHeaderSize",
			"AdaPerUtxoByte",
			"MaxBlockExUnits",
			"MaxValueSize",
			"GovActionDeposit",
			"MinFeeRefScriptCostPerByte",
		}
		if fields := u.SecurityGroupFields(); !reflect.DeepEqual(fields, want) {
			t.Fatalf("want %v, got %v", want, fields)
		}
	})

	t.Run("non-security parameters are ignored", func(t *testing.T) {
		val := uint(1)
		val64 := uint64(1)
		rat := &cbor.Rat{Rat: big.NewRat(1, 2)}
		u := &conway.ConwayProtocolParameterUpdate{
			KeyDeposit:  &val,
			PoolDeposit: &val,
			MaxEpoch:    &val,
			NOpt:        &val,
			A0:          rat,
			Rho:         rat,
			Tau:         rat,
			ProtocolVersion: &common.ProtocolParametersProtocolVersion{
				Major: 10,
			},
			MinPoolCost:             &val64,
			CostModels:              map[uint][]int64{0: {1}},
			ExecutionCosts:          &common.ExUnitPrice{},
			MaxTxExUnits:            &common.ExUnits{Memory: 1, Steps: 1},
			CollateralPercentage:    &val,
			MaxCollateralInputs:     &val,
			PoolVotingThresholds:    &conway.PoolVotingThresholds{},
			DRepVotingThresholds:    &conway.DRepVotingThresholds{},
			MinCommitteeSize:        &val,
			CommitteeTermLimit:      &val64,
			GovActionValidityPeriod: &val64,
			DRepDeposit:             &val64,
			DRepInactivityPeriod:    &val64,
		}
		if fields := u.SecurityGroupFields(); len(fields) != 0 {
			t.Fatalf("want empty, got %v", fields)
		}
	})
}

func TestConwayUtxorpc_FullWidthRationalBounds(t *testing.T) {
	rat := func(numerator, denominator *big.Int) *cbor.Rat {
		return &cbor.Rat{Rat: new(big.Rat).SetFrac(
			new(big.Int).Set(numerator),
			new(big.Int).Set(denominator),
		)}
	}
	validBase := func() conway.ConwayProtocolParameters {
		return conway.ConwayProtocolParameters{
			A0:  &cbor.Rat{Rat: big.NewRat(1, 2)},
			Rho: &cbor.Rat{Rat: big.NewRat(3, 4)},
			Tau: &cbor.Rat{Rat: big.NewRat(5, 6)},
			ExecutionCosts: common.ExUnitPrice{
				MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
				StepPrice: &cbor.Rat{Rat: big.NewRat(2, 3)},
			},
		}
	}
	fields := []struct {
		name string
		set  func(*conway.ConwayProtocolParameters, *cbor.Rat)
		get  func(*utxorpc.PParams) *utxorpc.RationalNumber
	}{
		{
			name: "A0",
			set: func(p *conway.ConwayProtocolParameters, r *cbor.Rat) {
				p.A0 = r
			},
			get: func(p *utxorpc.PParams) *utxorpc.RationalNumber {
				return p.PoolInfluence
			},
		},
		{
			name: "Rho",
			set: func(p *conway.ConwayProtocolParameters, r *cbor.Rat) {
				p.Rho = r
			},
			get: func(p *utxorpc.PParams) *utxorpc.RationalNumber {
				return p.MonetaryExpansion
			},
		},
		{
			name: "Tau",
			set: func(p *conway.ConwayProtocolParameters, r *cbor.Rat) {
				p.Tau = r
			},
			get: func(p *utxorpc.PParams) *utxorpc.RationalNumber {
				return p.TreasuryExpansion
			},
		},
		{
			name: "memory price",
			set: func(p *conway.ConwayProtocolParameters, r *cbor.Rat) {
				p.ExecutionCosts.MemPrice = r
			},
			get: func(p *utxorpc.PParams) *utxorpc.RationalNumber {
				return p.Prices.Memory
			},
		},
		{
			name: "step price",
			set: func(p *conway.ConwayProtocolParameters, r *cbor.Rat) {
				p.ExecutionCosts.StepPrice = r
			},
			get: func(p *utxorpc.PParams) *utxorpc.RationalNumber {
				return p.Prices.Steps
			},
		},
		{
			name: "reference script fee",
			set: func(p *conway.ConwayProtocolParameters, r *cbor.Rat) {
				p.MinFeeRefScriptCostPerByte = r
			},
			get: func(p *utxorpc.PParams) *utxorpc.RationalNumber {
				return p.MinFeeScriptRefCostPerByte
			},
		},
	}
	boundaryCases := []struct {
		name        string
		rational    *cbor.Rat
		numerator   int32
		denominator uint32
	}{
		{
			name:        "minimum numerator",
			rational:    rat(big.NewInt(math.MinInt32), big.NewInt(1)),
			numerator:   math.MinInt32,
			denominator: 1,
		},
		{
			name:        "maximum numerator",
			rational:    rat(big.NewInt(math.MaxInt32), big.NewInt(1)),
			numerator:   math.MaxInt32,
			denominator: 1,
		},
		{
			name: "maximum denominator",
			rational: rat(
				big.NewInt(1),
				new(big.Int).SetUint64(math.MaxUint32),
			),
			numerator:   1,
			denominator: math.MaxUint32,
		},
	}
	for _, field := range fields {
		field := field
		t.Run(field.name+" boundaries", func(t *testing.T) {
			for _, boundary := range boundaryCases {
				boundary := boundary
				t.Run(boundary.name, func(t *testing.T) {
					params := validBase()
					field.set(&params, boundary.rational)
					result, err := params.Utxorpc()
					require.NoError(t, err)
					got := field.get(result)
					require.NotNil(t, got)
					require.Equal(t, boundary.numerator, got.Numerator)
					require.Equal(t, boundary.denominator, got.Denominator)
				})
			}
		})
	}

	tooLargeDenominator := new(big.Int).Lsh(big.NewInt(1), 64)
	tooLargeDenominator.Add(tooLargeDenominator, big.NewInt(1))
	tooLargeNumerator := new(big.Int).Set(tooLargeDenominator)
	negativeTooLargeNumerator := new(big.Int).Neg(
		new(big.Int).Set(tooLargeNumerator),
	)
	wideCases := []struct {
		name        string
		rational    *cbor.Rat
		numerator   int32
		denominator uint32
	}{
		{
			name: "below int32 minimum",
			rational: rat(
				big.NewInt(int64(math.MinInt32)-1),
				big.NewInt(1),
			),
			numerator:   math.MinInt32,
			denominator: 1,
		},
		{
			name: "above int32 maximum",
			rational: rat(
				big.NewInt(int64(math.MaxInt32)+1),
				big.NewInt(1),
			),
			numerator:   math.MaxInt32,
			denominator: 1,
		},
		{
			name: "2^63 numerator",
			rational: rat(
				new(big.Int).Lsh(big.NewInt(1), 63),
				big.NewInt(1),
			),
			numerator:   math.MaxInt32,
			denominator: 1,
		},
	}
	for _, field := range fields {
		field := field
		t.Run(field.name+" Word64 projection", func(t *testing.T) {
			for _, wide := range wideCases {
				wide := wide
				t.Run(wide.name, func(t *testing.T) {
					params := validBase()
					field.set(&params, wide.rational)
					result, err := params.Utxorpc()
					require.NoError(t, err)
					got := field.get(result)
					require.Equal(t, wide.numerator, got.Numerator)
					require.Equal(t, wide.denominator, got.Denominator)
				})
			}
		})
	}

	invalidCases := []struct {
		name     string
		rational *cbor.Rat
	}{
		{
			name:     "negative 2^64 plus one numerator",
			rational: rat(negativeTooLargeNumerator, big.NewInt(1)),
		},
		{
			name:     "2^64 numerator",
			rational: rat(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1)),
		},
		{
			name:     "2^64 plus one denominator",
			rational: rat(big.NewInt(1), tooLargeDenominator),
		},
	}
	for _, field := range fields {
		field := field
		t.Run(field.name+" out of range", func(t *testing.T) {
			for _, invalid := range invalidCases {
				invalid := invalid
				t.Run(invalid.name, func(t *testing.T) {
					params := validBase()
					field.set(&params, invalid.rational)
					_, err := params.Utxorpc()
					require.Error(t, err)
				})
			}
		})
	}

	thresholds := []struct {
		name string
		set  func(*conway.ConwayProtocolParameters, cbor.Rat)
	}{
		{
			name: "pool voting threshold",
			set: func(p *conway.ConwayProtocolParameters, r cbor.Rat) {
				p.PoolVotingThresholds.MotionNoConfidence = r
			},
		},
		{
			name: "DRep voting threshold",
			set: func(p *conway.ConwayProtocolParameters, r cbor.Rat) {
				p.DRepVotingThresholds.MotionNoConfidence = r
			},
		},
	}
	for _, field := range thresholds {
		field := field
		t.Run(field.name, func(t *testing.T) {
			for _, invalid := range invalidCases {
				invalid := invalid
				t.Run(invalid.name, func(t *testing.T) {
					params := validBase()
					field.set(&params, *invalid.rational)
					_, err := params.Utxorpc()
					require.Error(t, err)
				})
			}
		})
	}
}

func TestConwayUtxorpc_ProjectsWideLedgerRationals(t *testing.T) {
	wide := &cbor.Rat{Rat: new(big.Rat).SetFrac(
		big.NewInt(1),
		new(big.Int).Add(
			new(big.Int).Lsh(big.NewInt(1), 32),
			big.NewInt(1),
		),
	)}
	params := conway.ConwayProtocolParameters{
		A0:  wide,
		Rho: &cbor.Rat{Rat: big.NewRat(1, 2)},
		Tau: &cbor.Rat{Rat: big.NewRat(1, 3)},
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 4)},
			StepPrice: &cbor.Rat{Rat: big.NewRat(1, 5)},
		},
	}

	got, err := params.Utxorpc()
	require.NoError(t, err)
	require.Equal(t, int32(1), got.PoolInfluence.Numerator)
	require.Equal(t, uint32(math.MaxUint32), got.PoolInfluence.Denominator)
}

func testCostModels() map[uint][]int64 {
	return map[uint][]int64{0: {1, 2}, 1: {3, 4}, 2: {5, 6}, 3: {7, 8}}
}

// TestUpgradePParams_CostModelsIsolated checks that the Babbage to Conway
// upgrade deep-copies CostModels for every model key. Mutating the source or
// the upgraded parameters, by element or by replacing the slice, must not
// affect the other.
func TestUpgradePParams_CostModelsIsolated(t *testing.T) {
	for key := range testCostModels() {
		t.Run(fmt.Sprintf("model %d mutate source", key), func(t *testing.T) {
			prev := babbage.BabbageProtocolParameters{
				CostModels: testCostModels(),
			}
			up := conway.UpgradePParams(prev)
			prev.CostModels[key][0] = -1
			prev.CostModels[key] = []int64{-1}
			assert.Equal(t, testCostModels(), up.CostModels)
		})
		t.Run(fmt.Sprintf("model %d mutate upgraded", key), func(t *testing.T) {
			prev := babbage.BabbageProtocolParameters{
				CostModels: testCostModels(),
			}
			up := conway.UpgradePParams(prev)
			up.CostModels[key][0] = -1
			up.CostModels[key] = []int64{-1}
			assert.Equal(t, testCostModels(), prev.CostModels)
		})
	}
	t.Run("nil stays nil", func(t *testing.T) {
		up := conway.UpgradePParams(babbage.BabbageProtocolParameters{})
		assert.Nil(t, up.CostModels)
	})
}

// TestConwayUpdate_CostModelsNotAliased checks that Update copies the update's
// cost-model slices, so mutating either side afterwards does not change the
// other.
func TestConwayUpdate_CostModelsNotAliased(t *testing.T) {
	src0 := []int64{1, 2}
	src1 := []int64{3, 4}
	upd := &conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{0: src0, 1: src1},
	}
	base := &conway.ConwayProtocolParameters{}
	base.Update(upd)

	src0[0] = -1
	assert.Equal(t, map[uint][]int64{0: {1, 2}, 1: {3, 4}}, base.CostModels)

	live, ok := base.CostModels[1]
	if !ok {
		t.Fatal("expected cost model 1 after Update")
	}
	live[0] = -1
	assert.Equal(t, []int64{3, 4}, src1)
}

// TestConwayUpdateFromGenesis_PlutusV3CostModelNotAliased checks that
// UpdateFromGenesis copies the genesis PlutusV3 cost model, so mutating either
// side afterwards does not change the other.
func TestConwayUpdateFromGenesis_PlutusV3CostModelNotAliased(t *testing.T) {
	v3 := []int64{1, 2, 3}
	genesis := &conway.ConwayGenesis{PlutusV3CostModel: v3}
	p := &conway.ConwayProtocolParameters{}
	require.NoError(t, p.UpdateFromGenesis(genesis))

	live, ok := p.CostModels[2]
	if !ok {
		t.Fatal("expected PlutusV3 cost model after UpdateFromGenesis")
	}
	live[0] = -1
	assert.Equal(t, int64(1), v3[0])

	v3[1] = -1
	assert.Equal(t, int64(2), live[1])
}

func TestConwayUpdateReturnsErrorOnInvalidCostModelLanguageID(t *testing.T) {
	base := &conway.ConwayProtocolParameters{
		CostModels: map[uint][]int64{2: {1, 2, 3}},
	}
	upd := &conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{256: {1}},
	}
	require.NotPanics(t, func() {
		require.Error(t, base.Update(upd))
	})
	assert.Equal(t, map[uint][]int64{2: {1, 2, 3}}, base.CostModels)
}

func TestConwayUpdateToPlutusDataInvalidCostModelLanguageID(t *testing.T) {
	minFeeA := uint(7)
	upd := conway.ConwayProtocolParameterUpdate{
		MinFeeA:    &minFeeA,
		CostModels: map[uint][]int64{256: {1}},
	}
	_, err := upd.ToPlutusDataChecked()
	require.Error(t, err)
	// The unchecked form must not panic and drops only the cost models.
	require.NotPanics(t, func() {
		require.NotNil(t, upd.ToPlutusData())
	})
	assert.NotNil(t, upd.CostModels, "receiver must not be mutated")

	upd.CostModels = map[uint][]int64{2: {1}}
	pd, err := upd.ToPlutusDataChecked()
	require.NoError(t, err)
	assert.Equal(t, upd.ToPlutusData(), pd)
}

func TestConwayGovActionChainReportsUnconvertibleCostModels(t *testing.T) {
	invalid := conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{256: {1}},
	}
	valid := conway.ConwayProtocolParameterUpdate{
		CostModels: map[uint][]int64{2: {1}},
	}
	for name, tc := range map[string]struct {
		update  conway.ConwayProtocolParameterUpdate
		wantErr bool
	}{
		"invalid": {invalid, true},
		"valid":   {valid, false},
	} {
		t.Run(name, func(t *testing.T) {
			action := &conway.ConwayParameterChangeGovAction{
				ParamUpdate: tc.update,
			}
			govAction := conway.ConwayGovAction{Action: action}
			proposal := conway.ConwayProposalProcedure{PPGovAction: govAction}
			conversions := map[string]func() (data.PlutusData, error){
				"action":    action.ToPlutusDataChecked,
				"govaction": govAction.ToPlutusDataChecked,
				"proposal":  proposal.ToPlutusDataChecked,
			}
			for label, convert := range conversions {
				pd, err := convert()
				if tc.wantErr {
					require.Error(t, err, label)
					continue
				}
				require.NoError(t, err, label)
				require.NotNil(t, pd, label)
			}
			if !tc.wantErr {
				pd, err := proposal.ToPlutusDataChecked()
				require.NoError(t, err)
				require.Equal(t, proposal.ToPlutusData(), pd)
			}
		})
	}
}
