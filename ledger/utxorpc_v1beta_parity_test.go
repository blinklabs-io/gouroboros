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
	"fmt"
	"math"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// rewire re-decodes a v1 message as the wire-compatible v1beta message,
// dropping the fields v1beta has no schema for. An unset source is nil.
func rewire[T any, P interface {
	*T
	proto.Message
}](t *testing.T, src proto.Message) P {
	t.Helper()
	if src == nil || !src.ProtoReflect().IsValid() {
		return nil
	}
	raw, err := proto.Marshal(src)
	require.NoError(t, err)
	dst := P(new(T))
	require.NoError(t, proto.UnmarshalOptions{
		DiscardUnknown: true,
		RecursionLimit: math.MaxInt32,
	}.Unmarshal(raw, dst))
	return dst
}

func rewireAll[T any, P interface {
	*T
	proto.Message
}, S proto.Message](t *testing.T, src []S) []P {
	t.Helper()
	var ret []P
	for _, item := range src {
		ret = append(ret, rewire[T, P](t, item))
	}
	return ret
}

func requireBetaEqual(t *testing.T, want, got proto.Message, msg string) {
	t.Helper()
	if proto.Equal(want, got) {
		return
	}
	opts := prototext.MarshalOptions{Multiline: true}
	require.Equal(t, opts.Format(want), opts.Format(got), msg)
	require.Fail(t, "messages differ", msg)
}

func requireNoBetaUnknownFields(t *testing.T, m proto.Message) {
	t.Helper()
	var walk func(protoreflect.Message)
	walk = func(msg protoreflect.Message) {
		require.Empty(t, msg.GetUnknown(), "unknown fields in %s",
			msg.Descriptor().FullName())
		msg.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			switch {
			case fd.IsMap() || fd.Message() == nil:
			case fd.IsList():
				for i := range v.List().Len() {
					walk(v.List().Get(i).Message())
				}
			default:
				walk(v.Message())
			}
			return true
		})
	}
	walk(m.ProtoReflect())
}

// expectedBetaTx derives the v1beta form of a v1 transaction from the schema
// differences alone: every shared message is re-decoded from its wire form,
// and the guard redeemers, which v1beta has no purpose for, are dropped.
func expectedBetaTx(t *testing.T, tx *v1.Tx) *v1beta.Tx {
	t.Helper()
	c := tx.GetCommon()
	ws := proto.Clone(c.GetWitnesses()).(*v1.WitnessSet)
	if c.GetWitnesses() == nil {
		ws = nil
	} else {
		ws.Redeemers = nil
		for _, r := range c.GetWitnesses().GetRedeemers() {
			if r.GetPurpose() != v1.RedeemerPurpose_REDEEMER_PURPOSE_GUARDING {
				ws.Redeemers = append(ws.Redeemers, r)
			}
		}
	}
	return &v1beta.Tx{
		Inputs:          rewireAll[v1beta.TxInput](t, c.GetInputs()),
		Outputs:         rewireAll[v1beta.TxOutput](t, c.GetOutputs()),
		Certificates:    rewireAll[v1beta.Certificate](t, c.GetCertificates()),
		Withdrawals:     rewireAll[v1beta.Withdrawal](t, c.GetWithdrawals()),
		Mint:            rewireAll[v1beta.Multiasset](t, c.GetMint()),
		ReferenceInputs: rewireAll[v1beta.TxInput](t, c.GetReferenceInputs()),
		Witnesses:       rewire[v1beta.WitnessSet](t, ws),
		Collateral:      rewire[v1beta.Collateral](t, tx.GetCollateral()),
		Fee:             rewire[v1beta.BigInt](t, tx.GetFee()),
		Validity:        rewire[v1beta.TxValidity](t, c.GetValidity()),
		Successful:      tx.GetSuccessful(),
		Auxiliary:       rewire[v1beta.AuxData](t, c.GetAuxiliary()),
		Hash:            c.GetHash(),
		Proposals:       rewireAll[v1beta.GovernanceActionProposal](t, c.GetProposals()),
		Votes:           rewireAll[v1beta.VoterVotes](t, c.GetVotes()),
	}
}

func expectedBetaBlock(t *testing.T, block *v1.Block, txs []*v1beta.Tx) *v1beta.Block {
	t.Helper()
	return &v1beta.Block{
		Header: rewire[v1beta.BlockHeader](t, block.GetHeader()),
		Body:   &v1beta.BlockBody{Tx: txs},
	}
}

// requireTransactionUtxorpcV1Beta checks a transaction, its body, outputs and
// inputs against the v1beta form derived from the v1 conversion.
func requireTransactionUtxorpcV1Beta(
	t *testing.T,
	name string,
	tx common.Transaction,
	withFallback bool,
) *v1beta.Tx {
	t.Helper()
	conv, ok := tx.(common.TransactionUtxorpcV1Beta)
	require.True(t, ok, "%s lacks TransactionUtxorpcV1Beta", name)
	v1conv, ok := tx.(common.TransactionUtxorpcV1)
	require.True(t, ok)
	v1tx, err := v1conv.UtxorpcV1()
	require.NoError(t, err)
	want := expectedBetaTx(t, v1tx)
	got, err := conv.UtxorpcV1Beta()
	require.NoError(t, err)
	requireBetaEqual(t, want, got, name)
	requireNoBetaUnknownFields(t, got)
	if withFallback {
		fb, err := common.ConvertTransactionToUtxorpcV1Beta(legacyOnlyTx{tx})
		require.NoError(t, err)
		requireBetaEqual(t, got, fb, name+" fallback")
	}
	for j, out := range tx.Outputs() {
		outName := fmt.Sprintf("%s/out/%d", name, j)
		outConv, ok := out.(common.TransactionOutputUtxorpcV1Beta)
		require.True(t, ok, "%s lacks TransactionOutputUtxorpcV1Beta", outName)
		v1out, err := out.(common.TransactionOutputUtxorpcV1).UtxorpcV1()
		require.NoError(t, err)
		gotOut, err := outConv.UtxorpcV1Beta()
		require.NoError(t, err)
		requireBetaEqual(
			t,
			rewire[v1beta.TxOutput](t, v1out),
			gotOut,
			outName,
		)
		requireNoBetaUnknownFields(t, gotOut)
		fbOut, err := common.ConvertTransactionOutputToUtxorpcV1Beta(
			legacyOnlyOutput{out},
		)
		require.NoError(t, err)
		requireBetaEqual(t, gotOut, fbOut, outName+" fallback")
	}
	for _, in := range tx.Inputs() {
		inConv, ok := in.(common.TransactionInputUtxorpcV1Beta)
		if !ok {
			continue
		}
		old, err := in.Utxorpc()
		require.NoError(t, err)
		gotIn, err := inConv.UtxorpcV1Beta()
		require.NoError(t, err)
		requireBetaEqual(t, rewire[v1beta.TxInput](t, old), gotIn, name+" input")
	}
	return got
}

func TestUtxorpcV1BetaBlocks(t *testing.T) {
	t.Parallel()
	for _, b := range utxorpcBlocks(t) {
		t.Run(b.name, func(t *testing.T) {
			t.Parallel()
			conv, ok := b.block.(common.BlockUtxorpcV1Beta)
			require.True(t, ok, "block lacks BlockUtxorpcV1Beta")
			got, err := conv.UtxorpcV1Beta()
			require.NoError(t, err)
			var txs []*v1beta.Tx
			for i, tx := range b.block.Transactions() {
				txs = append(txs, requireTransactionUtxorpcV1Beta(
					t, fmt.Sprintf("block/%s/tx/%d", b.name, i), tx, false,
				))
			}
			v1b, err := b.block.(common.BlockUtxorpcV1).UtxorpcV1()
			require.NoError(t, err)
			requireBetaEqual(t, expectedBetaBlock(t, v1b, txs), got, b.name)
			requireNoBetaUnknownFields(t, got)
			fb, err := common.ConvertBlockToUtxorpcV1Beta(legacyOnlyBlock{b.block})
			require.NoError(t, err)
			requireBetaEqual(t, got, fb, b.name+" fallback")
			require.Equal(
				t,
				utxorpcV1BetaGolden["block/"+b.name],
				utxorpcDigest(got, nil),
			)
		})
	}
}

func TestUtxorpcV1BetaTransactions(t *testing.T) {
	t.Parallel()
	cases := utxorpcTransactions(t)
	cases = append(cases,
		namedTx{"rich-conway", betaConwayTx(t)},
		namedTx{"rich-conway-value", *betaConwayTx(t)},
		namedTx{"rich-dijkstra", betaDijkstraTx(t)},
	)
	for _, x := range cases {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			got := requireTransactionUtxorpcV1Beta(t, "tx/"+x.name, x.tx, true)
			require.Equal(
				t,
				utxorpcV1BetaGolden["tx/"+x.name],
				utxorpcDigest(got, nil),
			)
		})
	}
}

func TestUtxorpcV1BetaTransactionBody(t *testing.T) {
	t.Parallel()
	for _, x := range utxorpcTransactions(t) {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			body := transactionBody(t, x.tx)
			conv, ok := body.(common.TransactionBodyUtxorpcV1Beta)
			require.True(t, ok, "body lacks TransactionBodyUtxorpcV1Beta")
			full, err := x.tx.(common.TransactionUtxorpcV1Beta).UtxorpcV1Beta()
			require.NoError(t, err)
			require.NotNil(t, full.GetWitnesses())
			require.NotNil(t, full.GetAuxiliary())
			got, err := conv.UtxorpcV1Beta()
			require.NoError(t, err)
			want := proto.Clone(full).(*v1beta.Tx)
			want.Witnesses = nil
			want.Auxiliary = nil
			want.Successful = false
			requireBetaEqual(t, want, got, x.name)
		})
	}
}

func TestUtxorpcV1BetaProtocolParameters(t *testing.T) {
	t.Parallel()
	for _, p := range utxorpcProtocolParameters() {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			conv, ok := p.params.(common.ProtocolParametersUtxorpcV1Beta)
			require.True(t, ok, "params lack ProtocolParametersUtxorpcV1Beta")
			v1p, err := p.params.(common.ProtocolParametersUtxorpcV1).UtxorpcV1()
			require.NoError(t, err)
			got, err := conv.UtxorpcV1Beta()
			require.NoError(t, err)
			requireBetaEqual(t, rewire[v1beta.PParams](t, v1p), got, p.name)
			requireNoBetaUnknownFields(t, got)
			fb, err := common.ConvertProtocolParametersToUtxorpcV1Beta(
				legacyOnlyParams{p.params},
			)
			require.NoError(t, err)
			requireBetaEqual(t, got, fb, p.name+" fallback")
			require.Equal(
				t,
				utxorpcV1BetaGolden["pparams/"+p.name],
				utxorpcDigest(got, nil),
			)
		})
	}
}
