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
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/require"
)

// parityCase is a ledger value that every conversion entry point must convert
// to the same message. kind is "block", "tx", "output" or "pparams".
type parityCase struct {
	name    string
	kind    string
	subject any
}

// proposalTx wraps one governance action in a Dijkstra transaction.
func proposalTx(
	t *testing.T,
	action common.GovAction,
	kind common.GovActionType,
) *dijkstra.DijkstraTransaction {
	t.Helper()
	rewardAddr, _ := account(t, 0xe0, 0x92)
	return &dijkstra.DijkstraTransaction{
		Body: dijkstra.DijkstraTransactionBody{
			TxInputs: inputs(0x11),
			TxProposalProcedures: []dijkstra.DijkstraProposalProcedure{{
				PPRewardAccount: rewardAddr,
				PPGovAction: dijkstra.DijkstraGovAction{
					Type:   uint(kind),
					Action: action,
				},
			}},
		},
	}
}

// conwayParityTx carries a mint, a withdrawal, a certificate, metadata,
// redeemers and the Conway governance actions.
func conwayParityTx(t *testing.T) *conway.ConwayTransaction {
	t.Helper()
	policy := hash28(0x91)
	mint := common.NewMultiAsset[common.MultiAssetTypeMint](
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			policy: {cbor.NewByteString([]byte("a")): big.NewInt(-5)},
		},
	)
	rewardAddr, _ := account(t, 0xe0, 0x92)
	return &conway.ConwayTransaction{
		TxIsValid: true,
		TxMetadata: common.MetaMap{Pairs: []common.MetaPair{{
			Key:   common.MetaInt{Value: big.NewInt(674)},
			Value: common.MetaText{Value: "hello"},
		}}},
		Body: conway.ConwayTransactionBody{
			TxInputs:                inputs(0x11),
			TxValidityIntervalStart: 10,
			Ttl:                     20,
			TxMint:                  &mint,
			TxWithdrawals:           map[*common.Address]uint64{&rewardAddr: 8},
			TxCertificates: []common.CertificateWrapper{{
				Type: uint(common.CertificateTypeStakeDeregistration),
				Certificate: &common.StakeDeregistrationCertificate{
					CertType: uint(
						common.CertificateTypeStakeDeregistration,
					),
					StakeCredential: scriptCred(0x93),
				},
			}},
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
							MinCommitteeSize: new(uint),
							NOpt:             new(uint(500)),
							MaxTxSize:        new(uint(0)),
						},
						PolicyHash: policy.Bytes(),
					},
				},
			}},
		},
		WitnessSet: conway.ConwayTransactionWitnessSet{
			WsRedeemers: conway.ConwayRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagMint}: {
						Data: common.Datum{
							Data: data.NewInteger(big.NewInt(1)),
						},
					},
					{Tag: common.RedeemerTagCert}: {
						Data: common.Datum{
							Data: data.NewInteger(big.NewInt(3)),
						},
					},
					{Tag: common.RedeemerTagReward}: {
						Data: common.Datum{
							Data: data.NewInteger(big.NewInt(2)),
						},
					},
				},
			},
		},
	}
}

// dijkstraParityParams sets every Dijkstra parameter, including the optional
// ones.
func dijkstraParityParams() *dijkstra.DijkstraProtocolParameters {
	bootstrap := uint32(21)
	return &dijkstra.DijkstraProtocolParameters{
		ConwayProtocolParameters:       conwayParams(),
		MaxRefScriptSizePerBlock:       1,
		MaxRefScriptSizePerTx:          2,
		RefScriptCostStride:            3,
		RefScriptCostMultiplier:        rat(6, 5),
		MaxPledgeLeverage:              rat(4, 1),
		MinPoolMargin:                  rat(1, 100),
		LeiosAnnouncementPeriodLength:  5,
		LeiosVotePeriodLength:          6,
		LeiosDiffusionPeriodLength:     7,
		LeiosCommitteeSize:             8,
		LeiosQuorumStakeThreshold:      rat(3, 4),
		MaxEndorserBlockReferencesSize: 9,
		MaxEndorserBlockTxsSize:        10,
		MaxEndorserBlockExUnits: common.ExUnits{
			Memory: 11,
			Steps:  12,
		},
		MaxRefScriptSizePerEndorserBlock: 13,
		PerasMinCandidateBlockAge:        14,
		PerasHealingFactor:               rat(1, 15),
		PerasCertBoost:                   16,
		PerasTargetCommitteeSize:         17,
		PerasBootstrapRound:              &bootstrap,
		PerasQuorumThresholdSafetyMargin: rat(1, 18),
		RefInputsCostPerMultiAssetByte:   19,
		RefInputsCostPerDatumByte:        20,
	}
}

// dijkstraParityParamChange sets scalars, rationals and the unset markers of
// a Dijkstra parameter update.
func dijkstraParityParamChange() *dijkstra.DijkstraParameterChangeGovAction {
	u32 := func(v uint32) *uint32 { return &v }
	u16 := func(v uint16) *uint16 { return &v }
	u64 := func(v uint64) *uint64 { return &v }
	zero := uint(0)
	return &dijkstra.DijkstraParameterChangeGovAction{
		ParamUpdate: dijkstra.DijkstraProtocolParameterUpdate{
			MaxTxSize:                      &zero,
			MaxRefScriptSizePerBlock:       u32(1),
			RefScriptCostMultiplier:        rat(6, 5),
			MaxPledgeLeverageSet:           true,
			MinPoolMargin:                  rat(1, 100),
			LeiosCommitteeSize:             u16(8),
			MaxEndorserBlockExUnits:        &common.ExUnits{Memory: 11, Steps: 12},
			PerasBootstrapRoundSet:         true,
			RefInputsCostPerMultiAssetByte: u64(19),
			RefInputsCostPerDatumByte:      u64(20),
			GovActionDeposit:               u64(24),
		},
		PolicyHash: bytes.Repeat([]byte{0x42}, 28),
	}
}

// utxorpcParityCases lists the values the parity tests convert.
func utxorpcParityCases(t *testing.T) []parityCase {
	t.Helper()
	dtx := dijkstraTx(t)
	ftx := fieldsTx(t)
	leiosBlock, err := fixtures.NewDijkstraBlockBuilder().
		WithBlockNumber(5).
		WithSlot(6).
		WithTransactions(*dtx).
		WithLeiosCertificate(&dijkstra.DijkstraLeiosCertificate{
			Signers: []byte{0xc0, 0x01},
			AggregatedSignature: bytes.Repeat(
				[]byte{0x5a},
				common.LeiosBlsSignatureSize,
			),
		}).
		WithPerasCertificate([]byte{0x01, 0x02, 0x03}).
		WithEbAnnouncement(hash32(0xeb), 4096).
		Build()
	require.NoError(t, err)
	plainBlock, err := fixtures.NewDijkstraBlockBuilder().
		WithBlockNumber(7).
		WithSlot(8).
		WithTransactions(*ftx).
		Build()
	require.NoError(t, err)
	conwayParamsValue := conwayParams()
	return []parityCase{
		{"block/dijkstra-leios", "block", leiosBlock},
		{"block/dijkstra-plain", "block", plainBlock},
		{"tx/dijkstra", "tx", dtx},
		{"tx/dijkstra-value", "tx", *dtx},
		{"tx/dijkstra-fields", "tx", ftx},
		{"tx/conway", "tx", conwayParityTx(t)},
		{"tx/dijkstra-conway-param-change", "tx", proposalTx(
			t,
			&conway.ConwayParameterChangeGovAction{
				ParamUpdate: conway.ConwayProtocolParameterUpdate{
					NOpt: new(uint(500)),
				},
			},
			common.GovActionTypeParameterChange,
		)},
		{"tx/dijkstra-param-change", "tx", proposalTx(
			t,
			dijkstraParityParamChange(),
			common.GovActionTypeParameterChange,
		)},
		{"output/script-ref", "output", output(
			t,
			requireGuardScript(t, keyCred(0x31)),
		)},
		{"output/plain", "output", output(t, nil)},
		{"pparams/conway", "pparams", &conwayParamsValue},
		{"pparams/dijkstra", "pparams", dijkstraParityParams()},
		{
			"pparams/dijkstra-conway-only", "pparams",
			&dijkstra.DijkstraProtocolParameters{
				ConwayProtocolParameters: conwayParams(),
			},
		},
	}
}
