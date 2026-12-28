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
	"bytes"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/utxorpcv1"
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

func hash32(b byte) common.Blake2b256 {
	return common.NewBlake2b256(bytes.Repeat([]byte{b}, 32))
}

func coin(v uint64) *uint64 { return &v }

func rawAccount(t *testing.T, header, b byte) cbor.ByteString {
	t.Helper()
	_, raw := account(t, header, b)
	return cbor.NewByteString(raw)
}

func leiosKey() *common.LeiosKey {
	return &common.LeiosKey{
		PublicKey: bytes.Repeat(
			[]byte{0xe1},
			common.LeiosBlsPublicKeySize,
		),
		PossessionProof: bytes.Repeat(
			[]byte{0xe2},
			common.LeiosBlsPossessionProofSize,
		),
	}
}

func poolRegistration(t *testing.T) common.CertificateWrapper {
	t.Helper()
	certificate := &common.PoolRegistrationCertificate{
		CertType: uint(common.CertificateTypePoolRegistration),
		Operator: common.PoolKeyHash{0x01},
		LeiosKey: leiosKey(),
		Cost:     340_000_000,
		Margin:   cbor.Rat{Rat: big.NewRat(0, 1)},
	}
	require.NoError(t, certificate.SetRewardAccountCredential(
		common.Credential{CredType: common.CredentialTypeAddrKeyHash},
		common.AddressNetworkTestnet,
	))
	return common.CertificateWrapper{
		Type:        uint(common.CertificateTypePoolRegistration),
		Certificate: certificate,
	}
}

func voter(voterType uint8, b byte) *common.Voter {
	return &common.Voter{Type: voterType, Hash: hash28(b)}
}

func actionId(b byte, idx uint32) *common.GovActionId {
	return &common.GovActionId{TransactionId: hash32(b), GovActionIdx: idx}
}

// fieldsTx carries every optional body field and a bootstrap witness, in the
// transaction and in its sub-transaction.
func fieldsTx(t *testing.T) *dijkstra.DijkstraTransaction {
	t.Helper()
	subBody := dijkstra.DijkstraSubTransactionBody{
		TxInputs:               inputs(0x22),
		TxAuxDataHash:          new(hash32(0xa5)),
		TxScriptDataHash:       new(hash32(0xa6)),
		TxNetworkId:            new(uint8(1)),
		TxCurrentTreasuryValue: 9000,
		TxDonation:             3,
		TxVotingProcedures: common.VotingProcedures{
			voter(common.VoterTypeDRepScriptHash, 0xb5): {
				actionId(0xc5, 1): {Vote: common.GovVoteNo},
			},
		},
		TxCertificates: []common.CertificateWrapper{poolRegistration(t)},
		TxAccountBalanceIntervals: dijkstra.DijkstraAccountBalanceIntervals{
			rawAccount(t, 0xe0, 0xd5): {Exact: coin(77)},
		},
	}
	tx, err := fixtures.NewDijkstraTransactionBuilder().
		WithBody(dijkstra.DijkstraTransactionBody{
			TxInputs:               inputs(0x11),
			TxFee:                  170000,
			TxOutputs:              []dijkstra.DijkstraTransactionOutput{{Output: output(t, nil)}},
			TxAuxDataHash:          new(hash32(0xa1)),
			TxScriptDataHash:       new(hash32(0xa2)),
			TxNetworkId:            new(uint8(0)),
			TxCurrentTreasuryValue: 5000,
			TxDonation:             25,
			TxCertificates: []common.CertificateWrapper{
				{
					Type: uint(common.CertificateTypeDeregistration),
					Certificate: &common.DeregistrationCertificate{
						CertType:        uint(common.CertificateTypeDeregistration),
						StakeCredential: scriptCred(0x93),
						Amount:          2000000,
					},
				},
				poolRegistration(t),
			},
			TxVotingProcedures: common.VotingProcedures{
				voter(common.VoterTypeStakingPoolKeyHash, 0xb3): {
					actionId(0xc0, 0): {Vote: common.GovVoteNo},
				},
				voter(common.VoterTypeDRepKeyHash, 0xb1): {
					actionId(0xc1, 2): {
						Vote: common.GovVoteYes,
						Anchor: &common.GovAnchor{
							Url:      "https://example.com/r.json",
							DataHash: hash32(0xc9),
						},
					},
					actionId(0xc0, 7): {Vote: common.GovVoteNo},
				},
				voter(common.VoterTypeConstitutionalCommitteeHotScriptHash, 0xb2): {
					actionId(0xc0, 0): {Vote: common.GovVoteAbstain},
				},
			},
			TxStartingBalanceIntervals: dijkstra.DijkstraAccountBalanceIntervals{
				rawAccount(t, 0xe0, 0xd1): {Exact: coin(100)},
			},
		}).
		WithAccountBalanceInterval(
			mustAccount(t, 0xe0, 0xd2),
			dijkstra.DijkstraAccountBalanceInterval{LowerBound: coin(5)},
		).
		WithAccountBalanceInterval(
			mustAccount(t, 0xf0, 0xd3),
			dijkstra.DijkstraAccountBalanceInterval{UpperBound: coin(900)},
		).
		WithWitnessSet(dijkstra.DijkstraTransactionWitnessSet{
			BootstrapWitnesses: cbor.NewSetType(
				[]common.BootstrapWitness{{
					PublicKey:  bytes.Repeat([]byte{0xf1}, 32),
					Signature:  bytes.Repeat([]byte{0xf2}, 64),
					ChainCode:  bytes.Repeat([]byte{0xf3}, 32),
					Attributes: []byte{0xa0},
				}},
				true,
			),
		}).
		WithSubTransactions(dijkstra.DijkstraSubTransaction{Body: subBody}).
		Build()
	require.NoError(t, err)
	return tx
}

func mustAccount(t *testing.T, header, b byte) common.Address {
	t.Helper()
	addr, _ := account(t, header, b)
	return addr
}

func requireExact(
	t *testing.T,
	account cbor.ByteString,
	want int64,
	got *v1.AccountBalanceInterval,
) {
	t.Helper()
	assert.Equal(t, account.Bytes(), got.GetRewardAccount())
	require.NotNil(t, got.GetExact())
	assert.Equal(t, want, got.GetExact().GetInt())
}

func TestTransactionAccountBalanceIntervals(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionToUtxorpc(fieldsTx(t))
	require.NoError(t, err)

	starting := got.GetStartingAccountBalanceIntervals()
	require.Len(t, starting, 1)
	requireExact(t, rawAccount(t, 0xe0, 0xd1), 100, starting[0])

	// Script accounts sort before key accounts, as for direct deposits.
	intervals := got.GetCommon().GetAccountBalanceIntervals()
	require.Len(t, intervals, 2)
	assert.Equal(
		t,
		rawAccount(t, 0xf0, 0xd3).Bytes(),
		intervals[0].GetRewardAccount(),
	)
	upperOnly := intervals[0].GetRange()
	require.NotNil(t, upperOnly)
	assert.Nil(t, upperOnly.InclusiveLowerBound)
	assert.Equal(t, int64(900), upperOnly.GetExclusiveUpperBound().GetInt())
	assert.Equal(
		t,
		rawAccount(t, 0xe0, 0xd2).Bytes(),
		intervals[1].GetRewardAccount(),
	)
	lowerOnly := intervals[1].GetRange()
	require.NotNil(t, lowerOnly)
	assert.Equal(t, int64(5), lowerOnly.GetInclusiveLowerBound().GetInt())
	assert.Nil(t, lowerOnly.ExclusiveUpperBound)

	require.Len(t, got.GetSubTransactions(), 1)
	sub := got.GetSubTransactions()[0].GetAccountBalanceIntervals()
	require.Len(t, sub, 1)
	requireExact(t, rawAccount(t, 0xe0, 0xd5), 77, sub[0])
}

func TestTransactionBodyFields(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionToUtxorpc(fieldsTx(t))
	require.NoError(t, err)
	body := got.GetCommon()
	assert.Equal(t, hash32(0xa1).Bytes(), body.GetAuxiliaryDataHash())
	assert.Equal(t, hash32(0xa2).Bytes(), body.GetScriptDataHash())
	require.NotNil(t, body.NetworkId, "network ID 0 stays present")
	assert.Equal(t, uint32(0), body.GetNetworkId())
	assert.Equal(t, int64(5000), body.GetTreasuryValue().GetInt())
	assert.Equal(t, int64(25), body.GetTreasuryDonation().GetInt())

	require.Len(t, got.GetSubTransactions(), 1)
	sub := got.GetSubTransactions()[0]
	assert.Equal(t, hash32(0xa5).Bytes(), sub.GetAuxiliaryDataHash())
	assert.Equal(t, hash32(0xa6).Bytes(), sub.GetScriptDataHash())
	assert.Equal(t, uint32(1), sub.GetNetworkId())
	assert.Equal(t, int64(9000), sub.GetTreasuryValue().GetInt())
	assert.Equal(t, int64(3), sub.GetTreasuryDonation().GetInt())
}

func TestTransactionBodyFieldsAbsent(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionToUtxorpc(&conway.ConwayTransaction{
		Body: conway.ConwayTransactionBody{TxInputs: inputs(0x11)},
	})
	require.NoError(t, err)
	body := got.GetCommon()
	assert.Nil(t, body.GetAuxiliaryDataHash())
	assert.Nil(t, body.GetScriptDataHash())
	assert.Nil(t, body.NetworkId)
	assert.Nil(t, body.TreasuryValue)
	assert.Nil(t, body.TreasuryDonation)
	assert.Empty(t, body.GetVotes())
	assert.Empty(t, body.GetWitnesses().GetBootstrapWitnesses())
}

func TestTransactionConwayBodyFields(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionToUtxorpc(&conway.ConwayTransaction{
		Body: conway.ConwayTransactionBody{
			TxInputs:         inputs(0x11),
			TxAuxDataHash:    new(hash32(0xa1)),
			TxScriptDataHash: new(hash32(0xa2)),
			TxNetworkId:      new(uint8(1)),
			TxDonation:       25,
			TxVotingProcedures: common.VotingProcedures{
				voter(common.VoterTypeConstitutionalCommitteeHotKeyHash, 0xb4): {
					actionId(0xc4, 3): {Vote: common.GovVoteYes},
				},
			},
		},
	})
	require.NoError(t, err)
	body := got.GetCommon()
	assert.Equal(t, hash32(0xa1).Bytes(), body.GetAuxiliaryDataHash())
	assert.Equal(t, hash32(0xa2).Bytes(), body.GetScriptDataHash())
	assert.Equal(t, uint32(1), body.GetNetworkId())
	assert.Equal(t, int64(25), body.GetTreasuryDonation().GetInt())
	require.Len(t, body.GetVotes(), 1)
	requireCredential(
		t,
		keyCred(0xb4),
		body.GetVotes()[0].GetConstitutionalCommittee(),
	)
	require.Len(t, body.GetVotes()[0].GetVotes(), 1)
	assert.Equal(
		t,
		v1.Vote_VOTE_YES,
		body.GetVotes()[0].GetVotes()[0].GetVote(),
	)
}

func TestTransactionVotes(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionToUtxorpc(fieldsTx(t))
	require.NoError(t, err)

	// Committee, DRep, then pool voters, as cardano-ledger orders them.
	voters := got.GetCommon().GetVotes()
	require.Len(t, voters, 3)

	requireCredential(
		t,
		scriptCred(0xb2),
		voters[0].GetConstitutionalCommittee(),
	)
	require.Len(t, voters[0].GetVotes(), 1)
	assert.Equal(t, v1.Vote_VOTE_ABSTAIN, voters[0].GetVotes()[0].GetVote())
	assert.Nil(t, voters[0].GetVotes()[0].Anchor)

	requireCredential(t, keyCred(0xb1), voters[1].GetDrep())
	drepVotes := voters[1].GetVotes()
	require.Len(t, drepVotes, 2)
	// Ordered by governance action transaction ID, then index.
	assert.Equal(
		t,
		hash32(0xc0).Bytes(),
		drepVotes[0].GetGovActionId().GetTransactionId(),
	)
	assert.Equal(
		t,
		uint32(7),
		drepVotes[0].GetGovActionId().GetGovernanceActionIndex(),
	)
	assert.Equal(t, v1.Vote_VOTE_NO, drepVotes[0].GetVote())
	assert.Equal(
		t,
		hash32(0xc1).Bytes(),
		drepVotes[1].GetGovActionId().GetTransactionId(),
	)
	assert.Equal(
		t,
		uint32(2),
		drepVotes[1].GetGovActionId().GetGovernanceActionIndex(),
	)
	assert.Equal(t, v1.Vote_VOTE_YES, drepVotes[1].GetVote())
	assert.Equal(
		t,
		"https://example.com/r.json",
		drepVotes[1].GetAnchor().GetUrl(),
	)
	assert.Equal(
		t,
		hash32(0xc9).Bytes(),
		drepVotes[1].GetAnchor().GetContentHash(),
	)

	assert.Equal(t, hash28(0xb3).Bytes(), voters[2].GetSpo())
	require.Len(t, voters[2].GetVotes(), 1)
	assert.Equal(t, v1.Vote_VOTE_NO, voters[2].GetVotes()[0].GetVote())

	require.Len(t, got.GetSubTransactions(), 1)
	sub := got.GetSubTransactions()[0].GetVotes()
	require.Len(t, sub, 1)
	requireCredential(t, scriptCred(0xb5), sub[0].GetDrep())
	require.Len(t, sub[0].GetVotes(), 1)
	assert.Equal(t, v1.Vote_VOTE_NO, sub[0].GetVotes()[0].GetVote())
}

func TestTransactionPoolBlsKey(t *testing.T) {
	t.Parallel()
	tx := fieldsTx(t)
	got, err := utxorpcv1.TransactionToUtxorpc(tx)
	require.NoError(t, err)
	key := leiosKey()

	certificates := got.GetCommon().GetCertificates()
	require.Len(t, certificates, 2)
	assert.NotNil(t, certificates[0].GetUnregCert())
	blsKey := certificates[1].GetPoolRegistration().GetBlsKey()
	require.NotNil(t, blsKey)
	assert.Equal(t, key.PublicKey, blsKey.GetBlsPubkey())
	assert.Equal(t, key.PossessionProof, blsKey.GetBlsPossessionProof())

	require.Len(t, got.GetSubTransactions(), 1)
	sub := got.GetSubTransactions()[0].GetCertificates()
	require.Len(t, sub, 1)
	subKey := sub[0].GetPoolRegistration().GetBlsKey()
	require.NotNil(t, subKey)
	assert.Equal(t, key.PublicKey, subKey.GetBlsPubkey())

	// The converted key does not share memory with the certificate.
	blsKey.BlsPubkey[0] ^= 0xff
	ledgerKey := tx.Body.TxCertificates[1].Certificate.(*common.PoolRegistrationCertificate).LeiosKey
	assert.Equal(t, key.PublicKey, ledgerKey.PublicKey)
}

func TestTransactionPoolWithoutBlsKey(t *testing.T) {
	t.Parallel()
	certificate := poolRegistration(t)
	certificate.Certificate.(*common.PoolRegistrationCertificate).LeiosKey = nil
	got, err := utxorpcv1.TransactionToUtxorpc(&conway.ConwayTransaction{
		Body: conway.ConwayTransactionBody{
			TxInputs:       inputs(0x11),
			TxCertificates: []common.CertificateWrapper{certificate},
		},
	})
	require.NoError(t, err)
	require.Len(t, got.GetCommon().GetCertificates(), 1)
	registration := got.GetCommon().GetCertificates()[0].GetPoolRegistration()
	require.NotNil(t, registration)
	assert.Nil(t, registration.BlsKey)
}

func TestTransactionBootstrapWitnesses(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionToUtxorpc(fieldsTx(t))
	require.NoError(t, err)
	witnesses := got.GetCommon().GetWitnesses().GetBootstrapWitnesses()
	require.Len(t, witnesses, 1)
	assert.Equal(t, bytes.Repeat([]byte{0xf1}, 32), witnesses[0].GetVkey())
	assert.Equal(t, bytes.Repeat([]byte{0xf2}, 64), witnesses[0].GetSignature())
	assert.Equal(t, bytes.Repeat([]byte{0xf3}, 32), witnesses[0].GetChainCode())
	assert.Equal(t, []byte{0xa0}, witnesses[0].GetAttributes())
}

func TestTransactionOutputOriginalCbor(t *testing.T) {
	t.Parallel()
	tx := fieldsTx(t)
	got, err := utxorpcv1.TransactionToUtxorpc(tx)
	require.NoError(t, err)
	want := tx.Outputs()[0].Cbor()
	require.NotEmpty(t, want)
	require.Len(t, got.GetCommon().GetOutputs(), 1)
	assert.Equal(t, want, got.GetCommon().GetOutputs()[0].GetOriginalCbor())

	single, err := utxorpcv1.TransactionOutputToUtxorpc(tx.Outputs()[0])
	require.NoError(t, err)
	assert.Equal(t, want, single.GetOriginalCbor())

	// An output built in memory has no original CBOR.
	built, err := utxorpcv1.TransactionOutputToUtxorpc(output(t, nil))
	require.NoError(t, err)
	assert.Nil(t, built.OriginalCbor)
}

func TestBlockLeiosFields(t *testing.T) {
	t.Parallel()
	signature := bytes.Repeat([]byte{0x5a}, common.LeiosBlsSignatureSize)
	block, err := fixtures.NewDijkstraBlockBuilder().
		WithBlockNumber(5).
		WithSlot(6).
		WithLeiosCertificate(&dijkstra.DijkstraLeiosCertificate{
			Signers:             []byte{0xc0, 0x01},
			AggregatedSignature: signature,
		}).
		WithPerasCertificate([]byte{0x01, 0x02, 0x03}).
		WithEbAnnouncement(hash32(0xeb), 4096).
		Build()
	require.NoError(t, err)
	got, err := utxorpcv1.BlockToUtxorpc(block)
	require.NoError(t, err)

	header := got.GetHeader()
	assert.True(t, header.GetBodyContainsLeiosCertificate())
	require.NotNil(t, header.GetEndorserBlockAnnouncement())
	assert.Equal(
		t,
		hash32(0xeb).Bytes(),
		header.GetEndorserBlockAnnouncement().GetReferencesHash(),
	)
	assert.Equal(
		t,
		uint32(4096),
		header.GetEndorserBlockAnnouncement().GetReferencesSize(),
	)
	body := got.GetBody()
	require.NotNil(t, body.GetLeiosCertificate())
	assert.Equal(t, []byte{0xc0, 0x01}, body.GetLeiosCertificate().GetSigners())
	assert.Equal(t, signature, body.GetLeiosCertificate().GetSignature())
	assert.Equal(t, []byte{0x01, 0x02, 0x03}, body.GetPerasCertificate())
}

func TestBlockWithoutLeiosFields(t *testing.T) {
	t.Parallel()
	block, err := fixtures.NewDijkstraBlockBuilder().
		WithBlockNumber(5).
		WithSlot(6).
		Build()
	require.NoError(t, err)
	got, err := utxorpcv1.BlockToUtxorpc(block)
	require.NoError(t, err)
	assert.False(t, got.GetHeader().GetBodyContainsLeiosCertificate())
	assert.Nil(t, got.GetHeader().EndorserBlockAnnouncement)
	assert.Nil(t, got.GetBody().LeiosCertificate)
	assert.Nil(t, got.GetBody().GetPerasCertificate())
}

// The converted update does not share memory with the ledger update.
func TestParameterChangeCopiesScalars(t *testing.T) {
	t.Parallel()
	rewardAddr, _ := account(t, 0xe0, 0x92)
	update := conway.ConwayProtocolParameterUpdate{
		CommitteeTermLimit:      new(uint64(10)),
		GovActionValidityPeriod: new(uint64(11)),
		DRepInactivityPeriod:    new(uint64(12)),
	}
	tx := &conway.ConwayTransaction{
		Body: conway.ConwayTransactionBody{
			TxInputs: inputs(0x11),
			TxProposalProcedures: []conway.ConwayProposalProcedure{{
				PPRewardAccount: rewardAddr,
				PPGovAction: conway.ConwayGovAction{
					Type: uint(common.GovActionTypeParameterChange),
					Action: &conway.ConwayParameterChangeGovAction{
						ParamUpdate: update,
					},
				},
			}},
		},
	}
	got, err := utxorpcv1.TransactionToUtxorpc(tx)
	require.NoError(t, err)
	converted := got.GetCommon().GetProposals()[0].GetGovAction().
		GetParameterChangeAction().GetProtocolParamUpdate()
	require.NotNil(t, converted)
	assert.Equal(t, uint64(10), converted.GetCommitteeTermLimit())
	assert.Equal(t, uint64(11), converted.GetGovernanceActionValidityPeriod())
	assert.Equal(t, uint64(12), converted.GetDrepInactivityPeriod())
	*converted.CommitteeTermLimit = 99
	*converted.GovernanceActionValidityPeriod = 99
	*converted.DrepInactivityPeriod = 99
	assert.Equal(t, uint64(10), *update.CommitteeTermLimit)
	assert.Equal(t, uint64(11), *update.GovActionValidityPeriod)
	assert.Equal(t, uint64(12), *update.DRepInactivityPeriod)
}

func TestTransactionRejectsNilMapKeys(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]dijkstra.DijkstraTransactionBody{
		"required guard": {
			TxRequiredTopLevelGuards: dijkstra.DijkstraRequiredTopLevelGuards{
				nil:                nil,
				new(keyCred(0x61)): nil,
			},
		},
		"account balance interval": {
			TxBalanceIntervals: dijkstra.DijkstraAccountBalanceIntervals{
				rawAccount(t, 0xe0, 0xd1): nil,
			},
		},
		"starting account balance interval": {
			TxStartingBalanceIntervals: dijkstra.DijkstraAccountBalanceIntervals{
				rawAccount(t, 0xe0, 0xd1): {},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body.TxInputs = inputs(0x11)
			// Encoding rejects these maps, so the body carries its CBOR.
			body.SetCbor([]byte{0xa0})
			_, err := utxorpcv1.TransactionToUtxorpc(
				&dijkstra.DijkstraTransaction{Body: body},
			)
			require.Error(t, err)
		})
	}
}
