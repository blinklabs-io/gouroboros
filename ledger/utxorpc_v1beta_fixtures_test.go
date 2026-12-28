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
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/require"
)

func betaHash28(b byte) common.Blake2b224 {
	return common.NewBlake2b224(bytes.Repeat([]byte{b}, 28))
}

func betaHash32(b byte) common.Blake2b256 {
	return common.NewBlake2b256(bytes.Repeat([]byte{b}, 32))
}

func betaKeyCred(b byte) common.Credential {
	return common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: betaHash28(b),
	}
}

func betaScriptCred(b byte) common.Credential {
	return common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: betaHash28(b),
	}
}

func betaAddress(t *testing.T, header, b byte) common.Address {
	t.Helper()
	raw := append([]byte{header}, bytes.Repeat([]byte{b}, 28)...)
	addr, err := common.NewAddressFromBytes(raw)
	require.NoError(t, err)
	return addr
}

func betaInputs(ids ...byte) []shelley.ShelleyTransactionInput {
	var ret []shelley.ShelleyTransactionInput
	for _, id := range ids {
		ret = append(ret, shelley.ShelleyTransactionInput{
			TxId:        betaHash32(id),
			OutputIndex: uint32(id % 3),
		})
	}
	return ret
}

func betaOutput(t *testing.T, b byte) babbage.BabbageTransactionOutput {
	t.Helper()
	assets := common.NewMultiAsset[common.MultiAssetTypeOutput](
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			betaHash28(0x95): {
				cbor.NewByteString([]byte("tok")): big.NewInt(12),
				cbor.NewByteString([]byte("nft")): big.NewInt(1),
			},
		},
	)
	return babbage.BabbageTransactionOutput{
		OutputAddress: betaAddress(t, 0x60, b),
		OutputAmount: mary.MaryTransactionOutputValue{
			Amount: 1_234_567 + uint64(b),
			Assets: &assets,
		},
	}
}

func betaRedeemer(n int64, mem, steps int64) common.RedeemerValue {
	return common.RedeemerValue{
		Data:    common.Datum{Data: data.NewInteger(big.NewInt(n))},
		ExUnits: common.ExUnits{Memory: mem, Steps: steps},
	}
}

func betaVotes() common.VotingProcedures {
	action := func(b byte, idx uint32) *common.GovActionId {
		return &common.GovActionId{TransactionId: betaHash32(b), GovActionIdx: idx}
	}
	return common.VotingProcedures{
		&common.Voter{
			Type: common.VoterTypeStakingPoolKeyHash,
			Hash: betaHash28(0xb3),
		}: {action(0xc0, 0): {Vote: common.GovVoteNo}},
		&common.Voter{
			Type: common.VoterTypeDRepKeyHash,
			Hash: betaHash28(0xb1),
		}: {
			action(0xc1, 2): {
				Vote: common.GovVoteYes,
				Anchor: &common.GovAnchor{
					Url:      "https://example.com/r.json",
					DataHash: betaHash32(0xc9),
				},
			},
			action(0xc0, 7): {Vote: common.GovVoteAbstain},
		},
		&common.Voter{
			Type: common.VoterTypeConstitutionalCommitteeHotScriptHash,
			Hash: betaHash28(0xb2),
		}: {action(0xc0, 0): {Vote: common.GovVoteAbstain}},
	}
}

func betaCertificates() []common.CertificateWrapper {
	return []common.CertificateWrapper{{
		Type: uint(common.CertificateTypeStakeDeregistration),
		Certificate: &common.StakeDeregistrationCertificate{
			CertType:        uint(common.CertificateTypeStakeDeregistration),
			StakeCredential: betaScriptCred(0x93),
		},
	}, {
		Type: uint(common.CertificateTypeVoteDelegation),
		Certificate: &common.VoteDelegationCertificate{
			CertType:        uint(common.CertificateTypeVoteDelegation),
			StakeCredential: betaKeyCred(0x94),
			Drep: common.Drep{
				Type:       common.DrepTypeAddrKeyHash,
				Credential: bytes.Repeat([]byte{0x96}, 28),
			},
		},
	}, {
		Type: uint(common.CertificateTypeRegistrationDrep),
		Certificate: &common.RegistrationDrepCertificate{
			CertType:       uint(common.CertificateTypeRegistrationDrep),
			DrepCredential: betaKeyCred(0x97),
			Amount:         500_000_000,
		},
	}}
}

// betaConwayTx carries every field the v1beta conversion treats specially: a
// burn, every redeemer purpose, votes, an info action, a bootstrap witness and
// a collateral return.
func betaConwayTx(t *testing.T) *conway.ConwayTransaction {
	t.Helper()
	policy := betaHash28(0x91)
	mint := common.NewMultiAsset[common.MultiAssetTypeMint](
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			policy: {
				cbor.NewByteString([]byte("a")): big.NewInt(-5),
				cbor.NewByteString([]byte("b")): big.NewInt(9),
			},
			betaHash28(0x90): {cbor.NewByteString([]byte("c")): big.NewInt(1)},
		},
	)
	rewardAddr := betaAddress(t, 0xe0, 0x92)
	collateralReturn := betaOutput(t, 0x44)
	return &conway.ConwayTransaction{
		TxIsValid: true,
		TxMetadata: common.MetaMap{Pairs: []common.MetaPair{{
			Key:   common.MetaInt{Value: big.NewInt(674)},
			Value: common.MetaText{Value: "hello"},
		}}},
		Body: conway.ConwayTransactionBody{
			TxInputs: betaConwayInputs(0x31, 0x11, 0x21),
			TxOutputs: []babbage.BabbageTransactionOutput{
				betaOutput(t, 0x01),
				betaOutput(t, 0x02),
			},
			TxFee:                   170_000,
			Ttl:                     20,
			TxValidityIntervalStart: 10,
			TxMint:                  &mint,
			TxWithdrawals: map[*common.Address]uint64{
				&rewardAddr: 8,
			},
			TxCertificates: betaCertificates(),
			TxCollateral: cbor.NewSetType(
				betaInputs(0x51),
				true,
			),
			TxCollateralReturn: &collateralReturn,
			TxTotalCollateral:  300_000,
			TxReferenceInputs:  cbor.NewSetType(betaInputs(0x61), true),
			TxVotingProcedures: betaVotes(),
			TxProposalProcedures: []conway.ConwayProposalProcedure{{
				PPDeposit:       100,
				PPRewardAccount: rewardAddr,
				PPGovAction: conway.ConwayGovAction{
					Type:   uint(common.GovActionTypeInfo),
					Action: &common.InfoGovAction{},
				},
			}, {
				PPRewardAccount: rewardAddr,
				PPGovAction: conway.ConwayGovAction{
					Type:   uint(common.GovActionTypeNoConfidence),
					Action: &common.NoConfidenceGovAction{},
				},
			}, {
				PPRewardAccount: rewardAddr,
				PPGovAction: conway.ConwayGovAction{
					Type: uint(common.GovActionTypeParameterChange),
					Action: &conway.ConwayParameterChangeGovAction{
						ParamUpdate: conway.ConwayProtocolParameterUpdate{
							NOpt:      new(uint(500)),
							MaxTxSize: new(uint(16384)),
						},
						PolicyHash: policy.Bytes(),
					},
				},
			}},
		},
		WitnessSet: conway.ConwayTransactionWitnessSet{
			VkeyWitnesses: cbor.NewSetType(
				[]common.VkeyWitness{{
					Vkey:      bytes.Repeat([]byte{0x05}, 32),
					Signature: bytes.Repeat([]byte{0x06}, 64),
				}},
				true,
			),
			BootstrapWitnesses: cbor.NewSetType(
				[]common.BootstrapWitness{{
					PublicKey:  bytes.Repeat([]byte{0xf1}, 32),
					Signature:  bytes.Repeat([]byte{0xf2}, 64),
					ChainCode:  bytes.Repeat([]byte{0xf3}, 32),
					Attributes: []byte{0xa0},
				}},
				true,
			),
			WsPlutusData: cbor.NewSetType(
				[]common.Datum{{Data: data.NewInteger(big.NewInt(77))}},
				true,
			),
			WsRedeemers: conway.ConwayRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagSpend, Index: 0}:     betaRedeemer(10, 1, 2),
					{Tag: common.RedeemerTagSpend, Index: 2}:     betaRedeemer(11, 3, 4),
					{Tag: common.RedeemerTagMint, Index: 1}:      betaRedeemer(12, 5, 6),
					{Tag: common.RedeemerTagCert, Index: 0}:      betaRedeemer(13, 7, 8),
					{Tag: common.RedeemerTagReward, Index: 0}:    betaRedeemer(14, 9, 10),
					{Tag: common.RedeemerTagVoting, Index: 1}:    betaRedeemer(15, 11, 12),
					{Tag: common.RedeemerTagProposing, Index: 2}: betaRedeemer(16, 13, 14),
				},
			},
		},
	}
}

// betaDijkstraTx carries Dijkstra fields v1beta has no schema for, a guard
// redeemer next to a spend redeemer.
func betaDijkstraTx(t *testing.T) *dijkstra.DijkstraTransaction {
	t.Helper()
	rewardAddr := betaAddress(t, 0xe0, 0x92)
	subBody := dijkstra.DijkstraSubTransactionBody{
		TxInputs:               betaConwayInputs(0x22),
		TxCurrentTreasuryValue: 9000,
		TxDonation:             3,
	}
	tx, err := fixtures.NewDijkstraTransactionBuilder().
		WithBody(dijkstra.DijkstraTransactionBody{
			TxInputs: betaConwayInputs(0x11),
			TxFee:    170_000,
			TxOutputs: []dijkstra.DijkstraTransactionOutput{
				{Output: &babbage.BabbageTransactionOutput{
					OutputAddress: betaAddress(t, 0x60, 0x0a),
					OutputAmount: mary.MaryTransactionOutputValue{
						Amount: 2_000_000,
					},
				}},
			},
			TxVotingProcedures: betaVotes(),
		}).
		WithTxGuards(&dijkstra.DijkstraGuards{
			Credentials: []common.Credential{betaScriptCred(0x71)},
		}).
		WithSubTransactions(dijkstra.DijkstraSubTransaction{Body: subBody}).
		WithDirectDeposit(rewardAddr, 500).
		WithRedeemers(dijkstra.DijkstraRedeemers{
			Redeemers: map[common.RedeemerKey]common.RedeemerValue{
				{Tag: common.RedeemerTagGuarding, Index: 0}: betaRedeemer(1, 3, 4),
				{Tag: common.RedeemerTagSpend, Index: 0}:    betaRedeemer(2, 5, 6),
			},
		}).
		Build()
	require.NoError(t, err)
	return tx
}

func betaConwayInputs(ids ...byte) conway.ConwayTransactionInputSet {
	return conway.NewConwayTransactionInputSet(betaInputs(ids...))
}
