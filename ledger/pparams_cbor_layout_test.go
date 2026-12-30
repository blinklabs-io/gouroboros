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
	"bytes"
	"encoding/hex"
	"math/big"
	"slices"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

// The vectors below follow the order of eraPParams for each era, which the
// EncCBOR (PParams era) instance writes as a definite-length list:
// eras/{shelley,alonzo,babbage}/impl/src/Cardano/Ledger/*/PParams.hs and
// libs/cardano-ledger-core/src/Cardano/Ledger/Core/PParams.hs in cardano-ledger
// at revision 1445f59dc5d3544fe430a2f0bc2085c0298677b4. Every field has a
// distinct value, so two swapped fields change the bytes.
const (
	// minFeeA to tau, which every era before Conway starts with.
	layoutCommonHex = "182c" + // minFeeA 44
		"1a00025ef5" + // minFeeB 155381
		"1a00010000" + // maxBlockBodySize 65536
		"194000" + // maxTxSize 16384
		"19044c" + // maxBlockHeaderSize 1100
		"1a001e8480" + // keyDeposit 2000000
		"1a1dcd6500" + // poolDeposit 500000000
		"12" + // eMax 18
		"1901f4" + // nOpt 500
		"d81e82030a" + // a0 3/10
		"d81e82031903e8" + // rho 3/1000
		"d81e820105" // tau 1/5
	// d and extraEntropy, which Babbage removed.
	layoutPraosHex = "d81e820102" + // d 1/2
		"82015820" + // extraEntropy
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	layoutMinUtxoHex    = "1a000f4240"     // minUTxOValue 1000000
	layoutMinPoolHex    = "1a1443fd00"     // minPoolCost 340000000
	layoutPlutusTailHex = "a10083010203" + // costModels {0: [1, 2, 3]}
		"82d81e82190241192710d81e821902d11a00989680" + // prices
		"821a00d59f801b00000002540be400" + // maxTxExUnits
		"821a03b20b801b00000009502f9000" + // maxBlockExUnits
		"191388" + // maxValSize 5000
		"1896" + // collateralPercentage 150
		"03" // maxCollateralInputs 3
)

func layoutRat(num, denom int64) *cbor.Rat {
	return &cbor.Rat{Rat: big.NewRat(num, denom)}
}

func layoutNonce() common.Nonce {
	ret := common.Nonce{Type: common.NonceTypeNonce}
	copy(ret.Value[:], bytes.Repeat([]byte{0xaa}, 32))
	return ret
}

func layoutPrices() common.ExUnitPrice {
	return common.ExUnitPrice{
		MemPrice:  layoutRat(577, 10000),
		StepPrice: layoutRat(721, 10000000),
	}
}

type pparamsLayoutCase struct {
	name string
	// current is the reference encoding; legacy is what gOuroboros wrote
	// before it used the reference layout.
	current string
	legacy  string
	// params is what current decodes to, and legacyParams what legacy does.
	params       any
	legacyParams any
	decode       func([]byte) (any, error)
	lengthError  string
}

func decodePParamsAs[T any](data []byte) (any, error) {
	var ret T
	if _, err := cbor.Decode(data, &ret); err != nil {
		return nil, err
	}
	return ret, nil
}

func pparamsLayoutCases() []pparamsLayoutCase {
	shelleyParams := shelley.ShelleyProtocolParameters{
		MinFeeA:            44,
		MinFeeB:            155381,
		MaxBlockBodySize:   65536,
		MaxTxSize:          16384,
		MaxBlockHeaderSize: 1100,
		KeyDeposit:         2000000,
		PoolDeposit:        500000000,
		MaxEpoch:           18,
		NOpt:               500,
		A0:                 layoutRat(3, 10),
		Rho:                layoutRat(3, 1000),
		Tau:                layoutRat(1, 5),
		Decentralization:   layoutRat(1, 2),
		ExtraEntropy:       layoutNonce(),
		ProtocolMajor:      2,
		ProtocolMinor:      1,
		MinUtxoValue:       1000000,
		MinPoolCost:        340000000,
	}
	maryParams := mary.UpgradePParams(shelleyParams)
	maryParams.ProtocolMajor = 4
	alonzoParams := alonzo.UpgradePParams(maryParams)
	alonzoParams.ProtocolMajor = 5
	alonzoParams.ProtocolMinor = 2
	alonzoParams.MinUtxoValue = 0
	alonzoParams.AdaPerUtxoByte = 34482
	alonzoParams.CostModels = map[uint][]int64{0: {1, 2, 3}}
	alonzoParams.ExecutionCosts = layoutPrices()
	alonzoParams.MaxTxExUnits = common.ExUnits{
		Memory: 14000000,
		Steps:  10000000000,
	}
	alonzoParams.MaxBlockExUnits = common.ExUnits{
		Memory: 62000000,
		Steps:  40000000000,
	}
	alonzoParams.MaxValueSize = 5000
	alonzoParams.CollateralPercentage = 150
	alonzoParams.MaxCollateralInputs = 3
	alonzoLegacyParams := alonzoParams
	alonzoLegacyParams.MinUtxoValue = 1000000
	babbageParams := babbage.UpgradePParams(alonzoParams)
	babbageParams.ProtocolMajor = 7
	babbageParams.ProtocolMinor = 1

	return []pparamsLayoutCase{
		{
			// Allegra's type is an alias of Shelley's.
			name: "Shelley",
			current: "91" + layoutCommonHex + layoutPraosHex +
				"820201" + layoutMinUtxoHex + layoutMinPoolHex,
			legacy: "92" + layoutCommonHex + layoutPraosHex +
				"0201" + layoutMinUtxoHex + layoutMinPoolHex,
			params:       shelleyParams,
			legacyParams: shelleyParams,
			decode:       decodePParamsAs[shelley.ShelleyProtocolParameters],
			lengthError:  "expected 17 or 18 items",
		},
		{
			name: "Mary",
			current: "91" + layoutCommonHex + layoutPraosHex +
				"820401" + layoutMinUtxoHex + layoutMinPoolHex,
			legacy: "92" + layoutCommonHex + layoutPraosHex +
				"0401" + layoutMinUtxoHex + layoutMinPoolHex,
			params:       maryParams,
			legacyParams: maryParams,
			decode:       decodePParamsAs[mary.MaryProtocolParameters],
			lengthError:  "expected 17 or 18 items",
		},
		{
			name: "Alonzo",
			current: "9818" + layoutCommonHex + layoutPraosHex +
				"820502" + layoutMinPoolHex + "1986b2" + layoutPlutusTailHex,
			legacy: "981a" + layoutCommonHex + layoutPraosHex +
				"0502" + layoutMinUtxoHex + layoutMinPoolHex + "1986b2" +
				layoutPlutusTailHex,
			params:       alonzoParams,
			legacyParams: alonzoLegacyParams,
			decode:       decodePParamsAs[alonzo.AlonzoProtocolParameters],
			lengthError:  "expected 24 or 26 items",
		},
		{
			name: "Babbage",
			current: "96" + layoutCommonHex +
				"820701" + layoutMinPoolHex + "1910d6" + layoutPlutusTailHex,
			legacy: "97" + layoutCommonHex +
				"0701" + layoutMinPoolHex + "1910d6" + layoutPlutusTailHex,
			params:       babbageParams,
			legacyParams: babbageParams,
			decode:       decodePParamsAs[babbage.BabbageProtocolParameters],
			lengthError:  "expected 22 or 23 items",
		},
	}
}

func layoutBytes(t *testing.T, s string) []byte {
	t.Helper()
	ret, err := hex.DecodeString(s)
	require.NoError(t, err)
	return ret
}

func layoutItems(t *testing.T, s string) []cbor.RawMessage {
	t.Helper()
	var ret []cbor.RawMessage
	_, err := cbor.Decode(layoutBytes(t, s), &ret)
	require.NoError(t, err)
	return ret
}

// TestPreConwayPParamsReferenceLayout pins the encoding of the parameters to
// the one the reference ledger writes and reads.
func TestPreConwayPParamsReferenceLayout(t *testing.T) {
	for _, tc := range pparamsLayoutCases() {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode(tc.params)
			require.NoError(t, err)
			require.Equal(t, tc.current, hex.EncodeToString(encoded))

			decoded, err := tc.decode(layoutBytes(t, tc.current))
			require.NoError(t, err)
			require.Equal(t, tc.params, decoded)

			// The reference decoder also reads an indefinite-length list.
			indefinite := []byte{0x9f}
			for _, item := range layoutItems(t, tc.current) {
				indefinite = append(indefinite, item...)
			}
			indefinite = append(indefinite, 0xff)
			decoded, err = tc.decode(indefinite)
			require.NoError(t, err)
			require.Equal(t, tc.params, decoded)
		})
	}
}

// TestPreConwayPParamsLegacyLayout checks that parameters stored by earlier
// releases still decode, and are written back in the reference layout.
func TestPreConwayPParamsLegacyLayout(t *testing.T) {
	for _, tc := range pparamsLayoutCases() {
		t.Run(tc.name, func(t *testing.T) {
			decoded, err := tc.decode(layoutBytes(t, tc.legacy))
			require.NoError(t, err)
			require.Equal(t, tc.legacyParams, decoded)

			encoded, err := cbor.Encode(decoded)
			require.NoError(t, err)
			require.Equal(t, tc.current, hex.EncodeToString(encoded))
		})
	}
}

func TestPreConwayPParamsRejectOtherLayouts(t *testing.T) {
	for _, tc := range pparamsLayoutCases() {
		t.Run(tc.name, func(t *testing.T) {
			current := layoutItems(t, tc.current)
			legacy := layoutItems(t, tc.legacy)
			require.NotEmpty(t, current)
			for name, items := range map[string][]cbor.RawMessage{
				"one item short": current[:len(current)-1],
				"one item long":  append(slices.Clone(legacy), []byte{0x00}),
				"empty":          {},
			} {
				data, err := cbor.Encode(items)
				require.NoError(t, err)
				_, err = tc.decode(data)
				require.ErrorContains(t, err, tc.lengthError, name)
			}
			_, err := tc.decode([]byte{0xa0})
			require.Error(t, err, "map")

			// A list of the reference length with a flat version is not the
			// reference layout. Releases before minPoolCost was added wrote
			// Shelley parameters that way.
			data, err := cbor.Encode(legacy[:len(current)])
			require.NoError(t, err)
			_, err = tc.decode(data)
			require.Error(t, err, "flat version")
		})
	}
}

// TestAlonzoPParamsDecodeClearsMinUtxoValue checks that a value from an earlier
// decode does not survive a decode of the layout that has no such field.
func TestAlonzoPParamsDecodeClearsMinUtxoValue(t *testing.T) {
	cases := pparamsLayoutCases()
	i := slices.IndexFunc(cases, func(tc pparamsLayoutCase) bool {
		return tc.name == "Alonzo"
	})
	require.GreaterOrEqual(t, i, 0)
	tc := cases[i]
	var params alonzo.AlonzoProtocolParameters
	_, err := cbor.Decode(layoutBytes(t, tc.legacy), &params)
	require.NoError(t, err)
	require.Equal(t, uint(1000000), params.MinUtxoValue)
	_, err = cbor.Decode(layoutBytes(t, tc.current), &params)
	require.NoError(t, err)
	require.Zero(t, params.MinUtxoValue)
}
