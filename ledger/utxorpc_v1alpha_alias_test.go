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
	"google.golang.org/protobuf/proto"
)

// requireSameUtxorpcResult checks that the deprecated alias and the explicit
// v1alpha method agree on both the value and the error.
func requireSameUtxorpcResult[T proto.Message](
	t *testing.T,
	alias func() (T, error),
	explicit func() (T, error),
) {
	t.Helper()
	got, gotErr := alias()
	want, wantErr := explicit()
	if wantErr != nil {
		require.EqualError(t, gotErr, wantErr.Error())
		return
	}
	require.NoError(t, gotErr)
	require.NotNil(t, want)
	require.True(
		t,
		proto.Equal(want, got),
		"Utxorpc() differs from UtxorpcV1Alpha()",
	)
}

// requireTransactionAliasMatches checks the transaction and every input,
// output, reference input and certificate reachable from it.
func requireTransactionAliasMatches(t *testing.T, tx common.Transaction) {
	t.Helper()
	txConv, ok := tx.(common.TransactionUtxorpcV1Alpha)
	require.True(t, ok, "transaction lacks TransactionUtxorpcV1Alpha")
	requireSameUtxorpcResult(t, tx.Utxorpc, txConv.UtxorpcV1Alpha)
	bodyConv, ok := tx.(common.TransactionBodyUtxorpcV1Alpha)
	require.True(t, ok, "transaction lacks TransactionBodyUtxorpcV1Alpha")
	requireSameUtxorpcResult(t, tx.Utxorpc, bodyConv.UtxorpcV1Alpha)
	require.NotEmpty(t, tx.Inputs())
	for _, in := range tx.Inputs() {
		conv, ok := in.(common.TransactionInputUtxorpcV1Alpha)
		require.True(t, ok, "input lacks TransactionInputUtxorpcV1Alpha")
		requireSameUtxorpcResult(t, in.Utxorpc, conv.UtxorpcV1Alpha)
	}
	require.NotEmpty(t, tx.Outputs())
	for _, out := range tx.Outputs() {
		conv, ok := out.(common.TransactionOutputUtxorpcV1Alpha)
		require.True(t, ok, "output lacks TransactionOutputUtxorpcV1Alpha")
		requireSameUtxorpcResult(t, out.Utxorpc, conv.UtxorpcV1Alpha)
	}
	for _, cert := range tx.Certificates() {
		conv, ok := cert.(common.CertificateUtxorpcV1Alpha)
		require.True(t, ok, "certificate lacks CertificateUtxorpcV1Alpha")
		requireSameUtxorpcResult(t, cert.Utxorpc, conv.UtxorpcV1Alpha)
	}
}

func TestUtxorpcAliasMatchesV1AlphaBlocks(t *testing.T) {
	t.Parallel()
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
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, err := hex.DecodeString(strings.TrimSpace(tc.hexData))
			require.NoError(t, err)
			block, err := ledger.NewBlockFromCbor(
				tc.blockType,
				raw,
				common.VerifyConfig{SkipBodyHashValidation: true},
			)
			require.NoError(t, err)
			conv, ok := block.(common.BlockUtxorpcV1Alpha)
			require.True(t, ok, "block lacks BlockUtxorpcV1Alpha")
			requireSameUtxorpcResult(t, block.Utxorpc, conv.UtxorpcV1Alpha)
			require.NotEmpty(t, block.Transactions())
			for _, tx := range block.Transactions() {
				requireTransactionAliasMatches(t, tx)
			}
		})
	}
}

func TestUtxorpcAliasMatchesV1AlphaTransactions(t *testing.T) {
	t.Parallel()
	addr := append([]byte{0x61}, bytes.Repeat([]byte{0x0a}, 28)...)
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
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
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
			requireTransactionAliasMatches(t, tx)
		})
	}
}

func TestUtxorpcAliasMatchesV1AlphaProtocolParameters(t *testing.T) {
	t.Parallel()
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
	for _, tc := range []struct {
		name   string
		params common.ProtocolParameters
	}{
		{"shelley", &shelleyParams},
		{"allegra", &allegraParams},
		{"mary", &maryParams},
		{"alonzo", &alonzoParams},
		{"babbage", &babbageParams},
		{"conway", &conwayParams},
		{"dijkstra", &dijkstraParams},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conv, ok := tc.params.(common.ProtocolParametersUtxorpcV1Alpha)
			require.True(t, ok, "params lack ProtocolParametersUtxorpcV1Alpha")
			_, err := conv.UtxorpcV1Alpha()
			require.NoError(t, err, "fixture must convert successfully")
			requireSameUtxorpcResult(
				t,
				tc.params.Utxorpc,
				conv.UtxorpcV1Alpha,
			)
		})
	}
}
