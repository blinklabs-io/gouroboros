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

package utxorpcv1_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/utxorpcv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	"google.golang.org/protobuf/proto"
)

func parityDigest(m proto.Message, err error) string {
	if err != nil {
		return "error: " + err.Error()
	}
	raw, marshalErr := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if marshalErr != nil {
		return "marshal error: " + marshalErr.Error()
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Every UtxorpcV1 method and the compatibility function convert to exactly
// what the compatibility function produced before the conversions moved into
// the ledger types.
func TestUtxorpcV1MatchesLegacyOutput(t *testing.T) {
	t.Parallel()
	for _, c := range utxorpcParityCases(t) {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			want, ok := legacyParityGolden[c.name]
			require.True(t, ok, "no recorded digest")
			var method, compat string
			switch c.kind {
			case "block":
				conv, ok := c.subject.(common.BlockUtxorpcV1)
				require.True(t, ok)
				method = parityDigest(conv.UtxorpcV1())
				compat = parityDigest(utxorpcv1.BlockToUtxorpc(
					c.subject.(common.Block),
				))
			case "tx":
				conv, ok := c.subject.(common.TransactionUtxorpcV1)
				require.True(t, ok)
				method = parityDigest(conv.UtxorpcV1())
				compat = parityDigest(utxorpcv1.TransactionToUtxorpc(
					c.subject.(common.Transaction),
				))
			case "output":
				conv, ok := c.subject.(common.TransactionOutputUtxorpcV1)
				require.True(t, ok)
				method = parityDigest(conv.UtxorpcV1())
				compat = parityDigest(utxorpcv1.TransactionOutputToUtxorpc(
					c.subject.(common.TransactionOutput),
				))
			case "pparams":
				conv, ok := c.subject.(common.ProtocolParametersUtxorpcV1)
				require.True(t, ok)
				method = parityDigest(conv.UtxorpcV1())
				compat = parityDigest(utxorpcv1.ProtocolParametersToUtxorpc(
					c.subject.(common.ProtocolParameters),
				))
			default:
				require.FailNow(t, "unknown kind", c.kind)
			}
			assert.Equal(t, want, method, "UtxorpcV1")
			assert.Equal(t, want, compat, "compatibility function")
		})
	}
}

// The Dijkstra body conversion carries the body-level Dijkstra fields and the
// sub-transaction bodies, without witnesses.
func TestUtxorpcV1DijkstraBody(t *testing.T) {
	t.Parallel()
	tx := dijkstraTx(t)
	full, err := tx.UtxorpcV1()
	require.NoError(t, err)
	body, err := tx.Body.UtxorpcV1()
	require.NoError(t, err)
	assert.Equal(
		t,
		full.GetCommon().GetRequiredTopLevelGuards(),
		body.GetCommon().GetRequiredTopLevelGuards(),
	)
	assert.Equal(
		t,
		full.GetCommon().GetGuards(),
		body.GetCommon().GetGuards(),
	)
	assert.Equal(
		t,
		full.GetCommon().GetDirectDeposits(),
		body.GetCommon().GetDirectDeposits(),
	)
	require.Len(t, body.GetSubTransactions(), 1)
	require.Len(t, full.GetSubTransactions(), 1)
	assert.Nil(t, body.GetSubTransactions()[0].GetWitnesses())
	assert.Nil(t, body.GetSubTransactions()[0].GetAuxiliary())
	assert.NotNil(t, full.GetSubTransactions()[0].GetAuxiliary())
	assert.Nil(t, body.GetCommon().GetWitnesses())
	assert.NotNil(t, full.GetCommon().GetWitnesses())

	sub := tx.Body.TxSubTransactions.Items()[0]
	subBody, err := sub.Body.UtxorpcV1()
	require.NoError(t, err)
	assert.Equal(
		t,
		body.GetSubTransactions()[0].GetRequiredTopLevelGuards(),
		subBody.GetCommon().GetRequiredTopLevelGuards(),
	)
	assert.Equal(
		t,
		body.GetSubTransactions()[0].GetDirectDeposits(),
		subBody.GetCommon().GetDirectDeposits(),
	)
	assert.Equal(
		t,
		body.GetSubTransactions()[0].GetGuards(),
		subBody.GetCommon().GetGuards(),
	)

	fields := fieldsTx(t)
	fullFields, err := fields.UtxorpcV1()
	require.NoError(t, err)
	bodyFields, err := fields.Body.UtxorpcV1()
	require.NoError(t, err)
	assert.Equal(
		t,
		fullFields.GetStartingAccountBalanceIntervals(),
		bodyFields.GetStartingAccountBalanceIntervals(),
	)
	assert.Equal(
		t,
		fullFields.GetCommon().GetAccountBalanceIntervals(),
		bodyFields.GetCommon().GetAccountBalanceIntervals(),
	)
}

// A parameter change action converts through the extension interface, so a
// Conway update converts to the same message directly and inside a proposal.
func TestUtxorpcV1ParameterChangeActions(t *testing.T) {
	t.Parallel()
	conwayAction := &conway.ConwayParameterChangeGovAction{
		ParamUpdate: conway.ConwayProtocolParameterUpdate{
			NOpt: new(uint(500)),
		},
	}
	var asAction common.GovAction = conwayAction
	conv, ok := asAction.(common.ParameterChangeGovActionUtxorpcV1)
	require.True(t, ok)
	update, err := conv.ProtocolParamUpdateUtxorpcV1()
	require.NoError(t, err)
	require.NotNil(t, update)
	assert.Equal(t, uint64(500), update.GetDesiredNumberOfPools())
	assert.Nil(t, update.MaxTxSize)

	tx := proposalTx(t, conwayAction, common.GovActionTypeParameterChange)
	got, err := tx.UtxorpcV1()
	require.NoError(t, err)
	assert.True(t, proto.Equal(
		update,
		got.GetCommon().GetProposals()[0].GetGovAction().
			GetParameterChangeAction().GetProtocolParamUpdate(),
	))

	dijkstraAction := dijkstraParityParamChange()
	dUpdate, err := dijkstraAction.ProtocolParamUpdateUtxorpcV1()
	require.NoError(t, err)
	assert.Equal(t, uint64(1), dUpdate.GetMaxRefScriptSizePerBlock())
	assert.True(t, dUpdate.GetMaxPledgeLeverage().GetNoLimit())
	assert.Equal(t, uint64(0), dUpdate.GetMaxTxSize())

	var nilConway *conway.ConwayParameterChangeGovAction
	nilUpdate, err := nilConway.ProtocolParamUpdateUtxorpcV1()
	require.NoError(t, err)
	assert.Nil(t, nilUpdate)
	var nilDijkstra *dijkstra.DijkstraParameterChangeGovAction
	nilUpdate, err = nilDijkstra.ProtocolParamUpdateUtxorpcV1()
	require.NoError(t, err)
	assert.Nil(t, nilUpdate)
}

func TestUtxorpcV1ConwayParameterUpdate(t *testing.T) {
	t.Parallel()
	update := conway.ConwayProtocolParameterUpdate{
		MaxTxSize: new(uint(16384)),
	}
	got, err := update.UtxorpcV1()
	require.NoError(t, err)
	old, err := update.UtxorpcV1Alpha()
	require.NoError(t, err)
	raw, err := proto.Marshal(old)
	require.NoError(t, err)
	want := &v1.PParams{}
	require.NoError(t, proto.Unmarshal(raw, want))
	assert.True(t, proto.Equal(want, got))
	assert.Equal(t, uint64(16384), got.GetMaxTxSize())
}
