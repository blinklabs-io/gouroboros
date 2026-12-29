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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/stretchr/testify/require"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
)

func betaConvert(t *testing.T, tx common.Transaction) *v1beta.Tx {
	t.Helper()
	got, err := common.ConvertTransactionToUtxorpcV1Beta(tx)
	require.NoError(t, err)
	requireNoBetaUnknownFields(t, got)
	return got
}

// The v1alpha fields v1beta lacks: minted quantities move to Asset.quantity.
func TestUtxorpcV1BetaMintQuantities(t *testing.T) {
	t.Parallel()
	got := betaConvert(t, betaConwayTx(t))
	require.Len(t, got.GetMint(), 2)
	require.Equal(t, betaHash28(0x90).Bytes(), got.GetMint()[0].GetPolicyId())
	require.Equal(t, int64(1), got.GetMint()[0].GetAssets()[0].GetQuantity().GetInt())
	second := got.GetMint()[1]
	require.Equal(t, betaHash28(0x91).Bytes(), second.GetPolicyId())
	require.Len(t, second.GetAssets(), 2)
	require.Equal(t, []byte("a"), second.GetAssets()[0].GetName())
	require.Equal(t, int64(-5), second.GetAssets()[0].GetQuantity().GetInt())
	require.Equal(t, []byte("b"), second.GetAssets()[1].GetName())
	require.Equal(t, int64(9), second.GetAssets()[1].GetQuantity().GetInt())
	// Output assets keep their quantity in the same field.
	asset := got.GetOutputs()[0].GetAssets()[0].GetAssets()
	require.Len(t, asset, 2)
	for _, a := range asset {
		require.NotNil(t, a.GetQuantity())
	}
}

// Every redeemer is listed in the witness set, including the mint, vote and
// proposal redeemers that no other message carries; spend, reward and
// certificate redeemers are also attached to their items.
func TestUtxorpcV1BetaRedeemers(t *testing.T) {
	t.Parallel()
	got := betaConvert(t, betaConwayTx(t))
	list := got.GetWitnesses().GetRedeemers()
	require.Len(t, list, 7)
	type key struct {
		purpose v1beta.RedeemerPurpose
		index   uint32
	}
	byKey := map[key]*v1beta.Redeemer{}
	for _, r := range list {
		byKey[key{r.GetPurpose(), r.GetIndex()}] = r
	}
	mint := byKey[key{v1beta.RedeemerPurpose_REDEEMER_PURPOSE_MINT, 1}]
	require.NotNil(t, mint)
	require.Equal(t, int64(12), mint.GetPayload().GetBigInt().GetInt())
	require.Equal(t, uint64(5), mint.GetExUnits().GetMemory())
	require.Equal(t, uint64(6), mint.GetExUnits().GetSteps())
	require.NotNil(t, byKey[key{v1beta.RedeemerPurpose_REDEEMER_PURPOSE_VOTE, 1}])
	require.NotNil(t, byKey[key{v1beta.RedeemerPurpose_REDEEMER_PURPOSE_PROPOSE, 2}])
	// Inputs are addressed in sorted order: 0x11, 0x21, 0x31.
	byInput := map[byte]*v1beta.Redeemer{}
	for _, in := range got.GetInputs() {
		if in.GetRedeemer() != nil {
			byInput[in.GetTxHash()[0]] = in.GetRedeemer()
		}
	}
	require.Len(t, byInput, 2)
	require.Equal(t, int64(10), byInput[0x11].GetPayload().GetBigInt().GetInt())
	require.Equal(t, int64(11), byInput[0x31].GetPayload().GetBigInt().GetInt())
	require.Equal(t, int64(14), got.GetWithdrawals()[0].GetRedeemer().GetPayload().GetBigInt().GetInt())
	require.Equal(t, int64(13), got.GetCertificates()[0].GetRedeemer().GetPayload().GetBigInt().GetInt())
}

func TestUtxorpcV1BetaGovernanceVotesAndBootstrap(t *testing.T) {
	t.Parallel()
	got := betaConvert(t, betaConwayTx(t))
	require.Len(t, got.GetProposals(), 3)
	require.NotNil(t, got.GetProposals()[0].GetGovAction().GetInfoAction())
	require.NotNil(t, got.GetProposals()[1].GetGovAction().GetNoConfidenceAction())
	change := got.GetProposals()[2].GetGovAction().GetParameterChangeAction()
	require.NotNil(t, change)
	require.Equal(t, uint64(500), change.GetProtocolParamUpdate().GetDesiredNumberOfPools())
	require.Equal(t, uint64(16384), change.GetProtocolParamUpdate().GetMaxTxSize())

	// Committee, DRep, then pool voters, each voter's votes by action ID.
	votes := got.GetVotes()
	require.Len(t, votes, 3)
	require.NotNil(t, votes[0].GetConstitutionalCommittee())
	require.NotNil(t, votes[1].GetDrep())
	require.Equal(t, betaHash28(0xb3).Bytes(), votes[2].GetSpo())
	require.Len(t, votes[1].GetVotes(), 2)
	require.Equal(t, v1beta.Vote_VOTE_YES, votes[1].GetVotes()[1].GetVote())
	require.Equal(t, "https://example.com/r.json", votes[1].GetVotes()[1].GetAnchor().GetUrl())
	require.Equal(t, v1beta.Vote_VOTE_ABSTAIN, votes[1].GetVotes()[0].GetVote())
	require.Equal(t, v1beta.Vote_VOTE_NO, votes[2].GetVotes()[0].GetVote())

	boot := got.GetWitnesses().GetBootstrapWitnesses()
	require.Len(t, boot, 1)
	require.Equal(t, bytes.Repeat([]byte{0xf1}, 32), boot[0].GetVkey())
	require.Equal(t, bytes.Repeat([]byte{0xf2}, 64), boot[0].GetSignature())
	require.Equal(t, bytes.Repeat([]byte{0xf3}, 32), boot[0].GetChainCode())
	require.Equal(t, []byte{0xa0}, boot[0].GetAttributes())
	require.Len(t, got.GetWitnesses().GetVkeywitness(), 1)
	require.Len(t, got.GetWitnesses().GetPlutusDatums(), 1)

	require.Equal(t, uint64(10), got.GetValidity().GetStart())
	require.Equal(t, uint64(20), got.GetValidity().GetTtl())
	require.NotNil(t, got.GetCollateral().GetCollateralReturn())
	require.Equal(t, int64(300_000), got.GetCollateral().GetTotalCollateral().GetInt())
	require.True(t, got.GetSuccessful())
}

// Decoded outputs carry their original CBOR, in transactions, in the
// collateral return and on their own.
func TestUtxorpcV1BetaOutputOriginalCbor(t *testing.T) {
	t.Parallel()
	var decoded int
	for _, b := range utxorpcBlocks(t) {
		for _, tx := range b.block.Transactions() {
			got := betaConvert(t, tx)
			for i, out := range tx.Outputs() {
				if raw := out.Cbor(); len(raw) > 0 {
					decoded++
					require.Equal(t, raw, got.GetOutputs()[i].GetOriginalCbor(), b.name)
				}
			}
		}
	}
	require.NotZero(t, decoded)

	// A value built in code has no CBOR to carry.
	out := betaOutput(t, 0x01)
	conv, err := out.UtxorpcV1Beta()
	require.NoError(t, err)
	require.Empty(t, conv.GetOriginalCbor())
	raw, err := cbor.Encode(&out)
	require.NoError(t, err)
	var back babbage.BabbageTransactionOutput
	_, err = cbor.Decode(raw, &back)
	require.NoError(t, err)
	conv, err = back.UtxorpcV1Beta()
	require.NoError(t, err)
	require.Equal(t, raw, conv.GetOriginalCbor())
	// The bytes are copied, not aliased.
	conv.OriginalCbor[0] ^= 0xff
	again, err := back.UtxorpcV1Beta()
	require.NoError(t, err)
	require.Equal(t, raw, again.GetOriginalCbor())
}

// Dijkstra fields v1beta has no schema for are left out, and the guard
// redeemer, which has no v1beta purpose, is not listed.
func TestUtxorpcV1BetaDijkstraTransaction(t *testing.T) {
	t.Parallel()
	got := betaConvert(t, betaDijkstraTx(t))
	list := got.GetWitnesses().GetRedeemers()
	require.Len(t, list, 1)
	require.Equal(t, v1beta.RedeemerPurpose_REDEEMER_PURPOSE_SPEND, list[0].GetPurpose())
	require.Equal(t, int64(2), list[0].GetPayload().GetBigInt().GetInt())
	require.Len(t, got.GetVotes(), 3)
	require.Len(t, got.GetInputs(), 1)
	require.Equal(t, int64(2_000_000), got.GetOutputs()[0].GetCoin().GetInt())
}

func TestUtxorpcV1BetaDijkstraBlockOmitsLeios(t *testing.T) {
	t.Parallel()
	block, err := fixtures.NewDijkstraBlockBuilder().
		WithBlockNumber(5).
		WithSlot(6).
		WithTransactions(*betaDijkstraTx(t)).
		WithLeiosCertificate(&dijkstra.DijkstraLeiosCertificate{
			Signers: []byte{0xc0, 0x01},
			AggregatedSignature: bytes.Repeat(
				[]byte{0x5a},
				common.LeiosBlsSignatureSize,
			),
		}).
		WithPerasCertificate([]byte{0x01, 0x02, 0x03}).
		WithEbAnnouncement(betaHash32(0xeb), 4096).
		Build()
	require.NoError(t, err)
	got, err := block.UtxorpcV1Beta()
	require.NoError(t, err)
	requireNoBetaUnknownFields(t, got)
	require.Equal(t, uint64(5), got.GetHeader().GetHeight())
	require.Equal(t, uint64(6), got.GetHeader().GetSlot())
	require.Equal(t, block.Hash().Bytes(), got.GetHeader().GetHash())
	require.Len(t, got.GetBody().GetTx(), 1)
	require.Equal(t, int64(2_000_000), got.GetBody().GetTx()[0].GetOutputs()[0].GetCoin().GetInt())
}

func betaGuardScript(t *testing.T) common.NativeScript {
	t.Helper()
	raw, err := cbor.Encode([]any{6, betaKeyCred(0x31)})
	require.NoError(t, err)
	var script common.NativeScript
	_, err = cbor.Decode(raw, &script)
	require.NoError(t, err)
	return script
}

// v1beta cannot express a require-guard native script: an output omits it, as
// the v1alpha conversion does, and a witness set refuses it.
func TestUtxorpcV1BetaRequireGuardScript(t *testing.T) {
	t.Parallel()
	script := betaGuardScript(t)
	out := &babbage.BabbageTransactionOutput{
		OutputAddress: betaAddress(t, 0x60, 0x0a),
		OutputAmount:  mary.MaryTransactionOutputValue{Amount: 1234},
		TxOutScriptRef: &common.ScriptRef{
			Type:   common.ScriptRefTypeNativeScript,
			Script: script,
		},
	}
	got, err := out.UtxorpcV1Beta()
	require.NoError(t, err)
	require.Nil(t, got.GetScript())
	require.Equal(t, int64(1234), got.GetCoin().GetInt())

	tx, err := fixtures.NewDijkstraTransactionBuilder().
		WithBody(dijkstra.DijkstraTransactionBody{
			TxInputs: betaConwayInputs(0x11),
		}).
		WithWitnessSet(dijkstra.DijkstraTransactionWitnessSet{
			WsNativeScripts: cbor.NewSetType(
				[]common.NativeScript{script}, true,
			),
		}).
		Build()
	require.NoError(t, err)
	_, err = tx.UtxorpcV1Beta()
	require.ErrorIs(t, err, common.ErrScriptNotRepresentable)
}

// A parameter update converts to the v1beta parameters its v1alpha form
// carries.
func TestUtxorpcV1BetaConwayParameterUpdate(t *testing.T) {
	t.Parallel()
	update := conway.ConwayProtocolParameterUpdate{
		NOpt:      new(uint(500)),
		MaxTxSize: new(uint(16384)),
	}
	got, err := update.UtxorpcV1Beta()
	require.NoError(t, err)
	require.Equal(t, uint64(500), got.GetDesiredNumberOfPools())
	require.Equal(t, uint64(16384), got.GetMaxTxSize())
	old, err := update.UtxorpcV1Alpha()
	require.NoError(t, err)
	requireBetaEqual(t, rewire[v1beta.PParams](t, old), got, "update")
	requireNoBetaUnknownFields(t, got)
}
