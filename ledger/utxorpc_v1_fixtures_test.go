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
	"os"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

type namedBlock struct {
	name  string
	block ledger.Block
}

// ebbHexPath is a Byron epoch boundary block shared with the chainsync tests.
const ebbHexPath = "../protocol/chainsync/testdata/" +
	"byron_ebb_testnet_8f8602837f7c6f8b8867dd1cbc1842cf51a27eaed2c70ef48325d00f8efb320f.hex"

// utxorpcBlocks decodes one block of every era that has a fixture, including
// a Byron epoch boundary block.
func utxorpcBlocks(t *testing.T) []namedBlock {
	t.Helper()
	var ret []namedBlock
	for _, tc := range []struct {
		name      string
		blockType uint
		hexData   string
	}{
		{"byron", ledger.BlockTypeByronMain, testdata.ByronBlockHex},
		{"shelley", ledger.BlockTypeShelley, testdata.ShelleyBlockHex},
		{"allegra", ledger.BlockTypeAllegra, testdata.AllegraBlockHex},
		{"mary", ledger.BlockTypeMary, testdata.MaryBlockHex},
		{"alonzo", ledger.BlockTypeAlonzo, testdata.AlonzoBlockHex},
		{"babbage", ledger.BlockTypeBabbage, testdata.BabbageBlockHex},
		{"conway", ledger.BlockTypeConway, testdata.ConwayBlockHex},
	} {
		raw, err := hex.DecodeString(strings.TrimSpace(tc.hexData))
		require.NoError(t, err)
		block, err := ledger.NewBlockFromCbor(
			tc.blockType,
			raw,
			common.VerifyConfig{SkipBodyHashValidation: true},
		)
		require.NoError(t, err)
		ret = append(ret, namedBlock{tc.name, block})
	}
	ebbHex, err := os.ReadFile(ebbHexPath)
	require.NoError(t, err)
	raw, err := hex.DecodeString(strings.TrimSpace(string(ebbHex)))
	require.NoError(t, err)
	ebb, err := ledger.NewBlockFromCbor(ledger.BlockTypeByronEbb, raw)
	require.NoError(t, err)
	return append(ret, namedBlock{"byron-ebb", ebb})
}

type namedTx struct {
	name string
	tx   common.Transaction
}

// utxorpcTransactions decodes a small transaction of every Shelley-based era,
// with a verification key witness and a metadata entry.
func utxorpcTransactions(t *testing.T) []namedTx {
	t.Helper()
	addr := append([]byte{0x61}, bytes.Repeat([]byte{0x0a}, 28)...)
	var ret []namedTx
	for _, tc := range []struct {
		name        string
		txType      uint
		hasValidity bool
	}{
		{"shelley", ledger.TxTypeShelley, false},
		{"allegra", ledger.TxTypeAllegra, false},
		{"mary", ledger.TxTypeMary, false},
		{"alonzo", ledger.TxTypeAlonzo, true},
		{"babbage", ledger.TxTypeBabbage, true},
		{"conway", ledger.TxTypeConway, true},
		{"dijkstra", ledger.TxTypeDijkstra, true},
	} {
		body := map[uint]any{
			0: []any{[]any{bytes.Repeat([]byte{0x01}, 32), uint64(0)}},
			1: []any{[]any{addr, uint64(2_000_000)}},
			2: uint64(170_000),
			3: uint64(100),
		}
		witnesses := map[uint]any{
			0: []any{[]any{
				bytes.Repeat([]byte{0x05}, 32),
				bytes.Repeat([]byte{0x06}, 64),
			}},
		}
		parts := []any{body, witnesses}
		if tc.hasValidity {
			parts = append(parts, true)
		}
		parts = append(parts, map[uint]any{1: "x"})
		raw, err := cbor.Encode(parts)
		require.NoError(t, err)
		tx, err := ledger.NewTransactionFromCbor(tc.txType, raw)
		require.NoError(t, err)
		ret = append(ret, namedTx{tc.name, tx})
	}
	return ret
}

type namedParams struct {
	name   string
	params common.ProtocolParameters
}

// utxorpcProtocolParameters returns parameters of every era upgraded from the
// same Shelley parameters.
func utxorpcProtocolParameters() []namedParams {
	shelleyParams := shelley.ShelleyProtocolParameters{
		MinFeeA:            44,
		MinFeeB:            155381,
		MaxBlockBodySize:   65536,
		MaxTxSize:          16384,
		MaxBlockHeaderSize: 1100,
		KeyDeposit:         2_000_000,
		PoolDeposit:        500_000_000,
		MaxEpoch:           18,
		NOpt:               150,
		A0:                 &cbor.Rat{Rat: big.NewRat(3, 10)},
		Rho:                &cbor.Rat{Rat: big.NewRat(3, 1000)},
		Tau:                &cbor.Rat{Rat: big.NewRat(2, 10)},
		MinPoolCost:        340_000_000,
	}
	allegraParams := allegra.UpgradePParams(shelleyParams)
	maryParams := mary.UpgradePParams(shelleyParams)
	alonzoParams := alonzo.UpgradePParams(maryParams)
	alonzoParams.ExecutionCosts = common.ExUnitPrice{
		MemPrice:  &cbor.Rat{Rat: big.NewRat(577, 10000)},
		StepPrice: &cbor.Rat{Rat: big.NewRat(721, 10000000)},
	}
	babbageParams := babbage.UpgradePParams(alonzoParams)
	conwayParams := conway.UpgradePParams(babbageParams)
	dijkstraParams := dijkstra.DijkstraProtocolParameters{
		ConwayProtocolParameters: conwayParams,
	}
	return []namedParams{
		{"shelley", &shelleyParams},
		{"allegra", &allegraParams},
		{"mary", &maryParams},
		{"alonzo", &alonzoParams},
		{"babbage", &babbageParams},
		{"conway", &conwayParams},
		{"dijkstra", &dijkstraParams},
	}
}
