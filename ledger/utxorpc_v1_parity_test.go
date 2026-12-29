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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/gouroboros/ledger/utxorpcv1"
	"github.com/stretchr/testify/require"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	"google.golang.org/protobuf/proto"
)

// utxorpcDigest hashes the deterministic encoding of a conversion result, or
// returns its error text, in the form recorded in legacyUtxorpcV1Golden.
func utxorpcDigest(m proto.Message, err error) string {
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

// The wrappers below model external implementations that predate the UtxorpcV1
// methods: embedding an interface exposes only the methods it declares.
type legacyOnlyBlock struct{ common.Block }

type legacyOnlyTx struct{ common.Transaction }

type legacyOnlyOutput struct{ common.TransactionOutput }

type legacyOnlyParams struct{ common.ProtocolParameters }

// requireUtxorpcV1 checks one value against its recorded legacy digest through
// the UtxorpcV1 method, the compatibility function and, wrapped to hide the
// method, the fallback path.
func requireUtxorpcV1[T proto.Message](
	t *testing.T,
	name string,
	method func() (T, error),
	legacyFunc func() (T, error),
	fallback func() (T, error),
) {
	t.Helper()
	want, ok := legacyUtxorpcV1Golden[name]
	require.True(t, ok, "no recorded digest for %s", name)
	require.Equal(t, want, utxorpcDigest(method()), "%s UtxorpcV1", name)
	require.Equal(t, want, utxorpcDigest(legacyFunc()), "%s compat", name)
	if fallback != nil {
		require.Equal(t, want, utxorpcDigest(fallback()), "%s fallback", name)
	}
}

func requireTransactionUtxorpcV1(
	t *testing.T,
	name string,
	tx common.Transaction,
	withFallback bool,
) {
	t.Helper()
	conv, ok := tx.(common.TransactionUtxorpcV1)
	require.True(t, ok, "%s lacks TransactionUtxorpcV1", name)
	var fallback func() (*v1.Tx, error)
	if withFallback {
		fallback = func() (*v1.Tx, error) {
			return common.ConvertTransactionToUtxorpcV1(legacyOnlyTx{tx})
		}
	}
	requireUtxorpcV1(
		t,
		name,
		conv.UtxorpcV1,
		func() (*v1.Tx, error) { return utxorpcv1.TransactionToUtxorpc(tx) },
		fallback,
	)
	for j, out := range tx.Outputs() {
		outName := fmt.Sprintf("%s/out/%d", name, j)
		outConv, ok := out.(common.TransactionOutputUtxorpcV1)
		require.True(t, ok, "%s lacks TransactionOutputUtxorpcV1", outName)
		requireUtxorpcV1(
			t,
			outName,
			outConv.UtxorpcV1,
			func() (*v1.TxOutput, error) {
				return utxorpcv1.TransactionOutputToUtxorpc(out)
			},
			func() (*v1.TxOutput, error) {
				return common.ConvertTransactionOutputToUtxorpcV1(
					legacyOnlyOutput{out},
				)
			},
		)
	}
	// Inputs convert to the v1alpha message re-decoded as v1.
	for _, in := range tx.Inputs() {
		inConv, ok := in.(common.TransactionInputUtxorpcV1)
		if !ok {
			continue
		}
		old, err := in.Utxorpc()
		require.NoError(t, err)
		raw, err := proto.Marshal(old)
		require.NoError(t, err)
		want := &v1.TxInput{}
		require.NoError(t, proto.Unmarshal(raw, want))
		got, err := inConv.UtxorpcV1()
		require.NoError(t, err)
		require.True(t, proto.Equal(want, got), "%s input", name)
	}
}

func TestUtxorpcV1MatchesLegacyBlocks(t *testing.T) {
	t.Parallel()
	for _, b := range utxorpcBlocks(t) {
		t.Run(b.name, func(t *testing.T) {
			t.Parallel()
			conv, ok := b.block.(common.BlockUtxorpcV1)
			require.True(t, ok, "block lacks BlockUtxorpcV1")
			name := "block/" + b.name
			requireUtxorpcV1(
				t,
				name,
				conv.UtxorpcV1,
				func() (*v1.Block, error) {
					return utxorpcv1.BlockToUtxorpc(b.block)
				},
				func() (*v1.Block, error) {
					return common.ConvertBlockToUtxorpcV1(
						legacyOnlyBlock{b.block},
					)
				},
			)
			for i, tx := range b.block.Transactions() {
				requireTransactionUtxorpcV1(
					t,
					fmt.Sprintf("%s/tx/%d", name, i),
					tx,
					false,
				)
			}
		})
	}
}

func TestUtxorpcV1MatchesLegacyTransactions(t *testing.T) {
	t.Parallel()
	for _, x := range utxorpcTransactions(t) {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			requireTransactionUtxorpcV1(t, "tx/"+x.name, x.tx, true)
		})
	}
}

// transactionBody returns the body value held by a decoded transaction.
func transactionBody(t *testing.T, tx common.Transaction) common.TransactionBody {
	t.Helper()
	switch x := tx.(type) {
	case *shelley.ShelleyTransaction:
		return &x.Body
	case *allegra.AllegraTransaction:
		return &x.Body
	case *mary.MaryTransaction:
		return &x.Body
	case *alonzo.AlonzoTransaction:
		return &x.Body
	case *babbage.BabbageTransaction:
		return &x.Body
	case *conway.ConwayTransaction:
		return &x.Body
	case *dijkstra.DijkstraTransaction:
		return &x.Body
	}
	require.FailNow(t, "unexpected transaction type", "%T", tx)
	return nil
}

// The body conversion matches the transaction conversion without the parts a
// body cannot supply.
func TestUtxorpcV1TransactionBody(t *testing.T) {
	t.Parallel()
	for _, x := range utxorpcTransactions(t) {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			body := transactionBody(t, x.tx)
			conv, ok := body.(common.TransactionBodyUtxorpcV1)
			require.True(t, ok, "body lacks TransactionBodyUtxorpcV1")
			full, err := utxorpcv1.TransactionToUtxorpc(x.tx)
			require.NoError(t, err)
			require.NotNil(t, full.GetCommon().GetWitnesses())
			require.NotNil(t, full.GetCommon().GetAuxiliary())
			got, err := conv.UtxorpcV1()
			require.NoError(t, err)
			want := proto.Clone(full).(*v1.Tx)
			want.Common.Witnesses = nil
			want.Common.Auxiliary = nil
			want.Successful = false
			require.True(t, proto.Equal(want, got))
		})
	}
}

func TestUtxorpcV1MatchesLegacyProtocolParameters(t *testing.T) {
	t.Parallel()
	for _, p := range utxorpcProtocolParameters() {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			conv, ok := p.params.(common.ProtocolParametersUtxorpcV1)
			require.True(t, ok, "params lack ProtocolParametersUtxorpcV1")
			fallback := func() (*v1.PParams, error) {
				return common.ConvertProtocolParametersToUtxorpcV1(
					legacyOnlyParams{p.params},
				)
			}
			if p.name == "dijkstra" {
				// Hiding the method also hides the Dijkstra fields.
				fallback = nil
			}
			requireUtxorpcV1(
				t,
				"pparams/"+p.name,
				conv.UtxorpcV1,
				func() (*v1.PParams, error) {
					return utxorpcv1.ProtocolParametersToUtxorpc(p.params)
				},
				fallback,
			)
		})
	}
}
