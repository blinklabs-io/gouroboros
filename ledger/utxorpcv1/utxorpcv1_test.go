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
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/gouroboros/ledger/utxorpcv1"
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

func hash28(b byte) common.Blake2b224 {
	return common.NewBlake2b224(bytes.Repeat([]byte{b}, 28))
}

func keyCred(b byte) common.Credential {
	return common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: hash28(b),
	}
}

func scriptCred(b byte) common.Credential {
	return common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: hash28(b),
	}
}

func account(t *testing.T, header, b byte) (common.Address, []byte) {
	t.Helper()
	raw := append([]byte{header}, bytes.Repeat([]byte{b}, 28)...)
	addr, err := common.NewAddressFromBytes(raw)
	require.NoError(t, err)
	return addr, raw
}

func requireGuardScript(
	t *testing.T,
	cred common.Credential,
) common.NativeScript {
	t.Helper()
	raw, err := cbor.Encode([]any{6, cred})
	require.NoError(t, err)
	var script common.NativeScript
	_, err = cbor.Decode(raw, &script)
	require.NoError(t, err)
	return script
}

func output(
	t *testing.T,
	script common.Script,
) *babbage.BabbageTransactionOutput {
	t.Helper()
	addr, _ := account(t, 0x60, 0x0a)
	ret := &babbage.BabbageTransactionOutput{
		OutputAddress: addr,
		OutputAmount:  mary.MaryTransactionOutputValue{Amount: 1234},
	}
	if script != nil {
		ret.TxOutScriptRef = &common.ScriptRef{
			Type:   common.ScriptRefTypeNativeScript,
			Script: script,
		}
	}
	return ret
}

func inputs(b byte) conway.ConwayTransactionInputSet {
	return conway.NewConwayTransactionInputSet(
		[]shelley.ShelleyTransactionInput{{
			TxId:        common.NewBlake2b256(bytes.Repeat([]byte{b}, 32)),
			OutputIndex: 1,
		}},
	)
}

func requireCredential(
	t *testing.T,
	want common.Credential,
	got *v1.StakeCredential,
) {
	t.Helper()
	if want.CredType == common.CredentialTypeScriptHash {
		require.Equal(t, want.Credential.Bytes(), got.GetScriptHash())
		return
	}
	require.Equal(t, want.Credential.Bytes(), got.GetAddrKeyHash())
}

// dijkstraTx carries every Dijkstra-only transaction field.
func dijkstraTx(t *testing.T) *dijkstra.DijkstraTransaction {
	t.Helper()
	guardScript := requireGuardScript(t, keyCred(0x31))
	subAccount, _ := account(t, 0xe0, 0x41)
	subRaw, err := subAccount.Bytes()
	require.NoError(t, err)
	subBody := dijkstra.DijkstraSubTransactionBody{
		TxInputs: inputs(0x22),
		TxOutputs: []dijkstra.DijkstraTransactionOutput{
			{Output: output(t, guardScript)},
		},
		TxGuards: &dijkstra.DijkstraGuards{
			Credentials: []common.Credential{scriptCred(0x32)},
		},
		TxDirectDeposits: dijkstra.DijkstraDirectDeposits{
			cbor.NewByteString(subRaw): 77,
		},
		TxRequiredTopLevelGuards: dijkstra.DijkstraRequiredTopLevelGuards{
			new(keyCred(0x33)): {Data: data.NewInteger(big.NewInt(9))},
		},
	}
	// Decoded from CBOR so the auxiliary data is retained.
	subCbor, err := cbor.Encode([]any{
		subBody,
		map[uint]any{},
		cbor.Tag{Number: 259, Content: map[uint]any{1: []any{guardScript}}},
	})
	require.NoError(t, err)
	var sub dijkstra.DijkstraSubTransaction
	_, err = cbor.Decode(subCbor, &sub)
	require.NoError(t, err)

	keyAccount, _ := account(t, 0xe0, 0x51)
	scriptAccount, _ := account(t, 0xf0, 0x52)
	redeemer := common.RedeemerValue{
		Data:    common.Datum{Data: data.NewInteger(big.NewInt(42))},
		ExUnits: common.ExUnits{Memory: 3, Steps: 4},
	}
	tx, err := fixtures.NewDijkstraTransactionBuilder().
		WithBody(dijkstra.DijkstraTransactionBody{
			TxInputs: inputs(0x11),
			TxFee:    170000,
			TxOutputs: []dijkstra.DijkstraTransactionOutput{
				{Output: output(t, guardScript)},
			},
			TxCollateralReturn: &dijkstra.DijkstraTransactionOutput{
				Output: output(t, guardScript),
			},
			TxRequiredTopLevelGuards: dijkstra.DijkstraRequiredTopLevelGuards{
				new(keyCred(0x61)):    nil,
				new(scriptCred(0x62)): {Data: data.NewInteger(big.NewInt(7))},
			},
		}).
		WithTxGuards(&dijkstra.DijkstraGuards{
			Credentials: []common.Credential{scriptCred(0x71), keyCred(0x72)},
		}).
		WithSubTransactions(sub).
		WithDirectDeposit(keyAccount, 500).
		WithDirectDeposit(scriptAccount, 600).
		WithWitnessSet(dijkstra.DijkstraTransactionWitnessSet{
			WsNativeScripts: cbor.NewSetType(
				[]common.NativeScript{guardScript}, true,
			),
		}).
		WithRedeemers(dijkstra.DijkstraRedeemers{
			Redeemers: map[common.RedeemerKey]common.RedeemerValue{
				{Tag: common.RedeemerTagGuarding, Index: 0}: redeemer,
				{Tag: common.RedeemerTagSpend, Index: 0}:    redeemer,
			},
		}).
		Build()
	require.NoError(t, err)
	return tx
}

func requireGuardNative(t *testing.T, got *v1.Script) {
	t.Helper()
	requireCredential(
		t,
		keyCred(0x31),
		got.GetNative().GetScriptRequireGuard(),
	)
}

func TestTransactionDijkstraFields(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionToUtxorpc(dijkstraTx(t))
	require.NoError(t, err)

	body := got.GetCommon()
	require.Len(t, body.GetGuards(), 2)
	requireCredential(t, scriptCred(0x71), body.GetGuards()[0])
	requireCredential(t, keyCred(0x72), body.GetGuards()[1])

	required := body.GetRequiredTopLevelGuards()
	require.Len(t, required, 2)
	// cardano-ledger orders script credentials before key credentials.
	requireCredential(t, scriptCred(0x62), required[0].GetCredential())
	assert.Equal(t, int64(7), required[0].GetDatum().GetBigInt().GetInt())
	requireCredential(t, keyCred(0x61), required[1].GetCredential())
	assert.Nil(t, required[1].GetDatum())

	deposits := body.GetDirectDeposits()
	require.Len(t, deposits, 2)
	_, scriptRaw := account(t, 0xf0, 0x52)
	_, keyRaw := account(t, 0xe0, 0x51)
	assert.Equal(t, scriptRaw, deposits[0].GetRewardAccount())
	assert.Equal(t, int64(600), deposits[0].GetCoin().GetInt())
	assert.Equal(t, keyRaw, deposits[1].GetRewardAccount())
	assert.Equal(t, int64(500), deposits[1].GetCoin().GetInt())

	redeemers := body.GetWitnesses().GetRedeemers()
	require.Len(t, redeemers, 2)
	assert.Equal(
		t,
		v1.RedeemerPurpose_REDEEMER_PURPOSE_GUARDING,
		redeemers[1].GetPurpose(),
	)
	assert.Equal(t, int64(42), redeemers[1].GetPayload().GetBigInt().GetInt())
	assert.Equal(t, uint64(4), redeemers[1].GetExUnits().GetSteps())
	require.Len(t, body.GetInputs(), 1)
	assert.Equal(
		t,
		v1.RedeemerPurpose_REDEEMER_PURPOSE_SPEND,
		body.GetInputs()[0].GetRedeemer().GetPurpose(),
	)

	require.Len(t, body.GetWitnesses().GetScript(), 1)
	requireGuardNative(t, body.GetWitnesses().GetScript()[0])
	require.Len(t, body.GetOutputs(), 1)
	requireGuardNative(t, body.GetOutputs()[0].GetScript())
	assert.Equal(t, int64(1234), body.GetOutputs()[0].GetCoin().GetInt())
	requireGuardNative(t, got.GetCollateral().GetCollateralReturn().GetScript())
	assert.Equal(t, int64(170000), got.GetFee().GetInt())
	assert.True(t, got.GetSuccessful())

	require.Len(t, got.GetSubTransactions(), 1)
	sub := got.GetSubTransactions()[0]
	assert.Len(t, sub.GetHash(), 32)
	assert.NotEqual(t, body.GetHash(), sub.GetHash())
	require.Len(t, sub.GetInputs(), 1)
	assert.Equal(
		t,
		bytes.Repeat([]byte{0x22}, 32),
		sub.GetInputs()[0].GetTxHash(),
	)
	require.Len(t, sub.GetOutputs(), 1)
	requireGuardNative(t, sub.GetOutputs()[0].GetScript())
	require.Len(t, sub.GetGuards(), 1)
	requireCredential(t, scriptCred(0x32), sub.GetGuards()[0])
	require.Len(t, sub.GetDirectDeposits(), 1)
	assert.Equal(t, int64(77), sub.GetDirectDeposits()[0].GetCoin().GetInt())
	require.Len(t, sub.GetRequiredTopLevelGuards(), 1)
	requireCredential(
		t,
		keyCred(0x33),
		sub.GetRequiredTopLevelGuards()[0].GetCredential(),
	)
	require.Len(t, sub.GetAuxiliary().GetScripts(), 1)
	requireGuardNative(t, sub.GetAuxiliary().GetScripts()[0])
}

// Body key 14 holds key hashes in Alonzo through Conway and may still take that
// form in Dijkstra.
func TestTransactionKeyHashGuards(t *testing.T) {
	t.Parallel()
	dijkstraKeyHash, err := fixtures.NewDijkstraTransactionBuilder().
		WithTxGuards(&dijkstra.DijkstraGuards{
			KeyHashes: []common.Blake2b224{hash28(0x81)},
		}).
		Build()
	require.NoError(t, err)
	conwayTx := &conway.ConwayTransaction{
		Body: conway.ConwayTransactionBody{
			TxRequiredSigners: cbor.NewSetType(
				[]common.Blake2b224{hash28(0x81)}, true,
			),
		},
	}
	for name, tx := range map[string]common.Transaction{
		"dijkstra": dijkstraKeyHash,
		"conway":   conwayTx,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := utxorpcv1.TransactionToUtxorpc(tx)
			require.NoError(t, err)
			require.Len(t, got.GetCommon().GetGuards(), 1)
			requireCredential(t, keyCred(0x81), got.GetCommon().GetGuards()[0])
		})
	}
}

func TestTransactionConwayFields(t *testing.T) {
	t.Parallel()
	policy := hash28(0x91)
	mint := common.NewMultiAsset[common.MultiAssetTypeMint](
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			policy: {cbor.NewByteString([]byte("a")): big.NewInt(-5)},
		},
	)
	rewardAddr, rewardRaw := account(t, 0xe0, 0x92)
	start := uint64(10)
	tx := &conway.ConwayTransaction{
		TxIsValid: true,
		TxMetadata: common.MetaMap{Pairs: []common.MetaPair{{
			Key:   common.MetaInt{Value: big.NewInt(674)},
			Value: common.MetaText{Value: "hello"},
		}}},
		Body: conway.ConwayTransactionBody{
			TxInputs:                inputs(0x11),
			TxValidityIntervalStart: start,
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
	got, err := utxorpcv1.TransactionToUtxorpc(tx)
	require.NoError(t, err)
	body := got.GetCommon()
	require.NotNil(t, body.GetValidity())
	assert.Equal(t, uint64(10), body.GetValidity().GetStart())
	assert.Equal(t, uint64(20), body.GetValidity().GetTtl())
	require.Len(t, body.GetMint(), 1)
	assert.Equal(t, policy.Bytes(), body.GetMint()[0].GetPolicyId())
	require.Len(t, body.GetMint()[0].GetAssets(), 1)
	assert.Equal(
		t,
		int64(-5),
		body.GetMint()[0].GetAssets()[0].GetQuantity().GetInt(),
	)
	require.Len(t, body.GetWithdrawals(), 1)
	assert.Equal(t, rewardRaw, body.GetWithdrawals()[0].GetRewardAccount())
	assert.Equal(
		t,
		v1.RedeemerPurpose_REDEEMER_PURPOSE_REWARD,
		body.GetWithdrawals()[0].GetRedeemer().GetPurpose(),
	)
	require.Len(t, body.GetWitnesses().GetRedeemers(), 3)
	require.Len(t, body.GetCertificates(), 1)
	assert.Equal(
		t,
		v1.RedeemerPurpose_REDEEMER_PURPOSE_CERT,
		body.GetCertificates()[0].GetRedeemer().GetPurpose(),
	)
	require.Len(t, body.GetAuxiliary().GetMetadata(), 1)
	assert.Equal(
		t,
		uint64(674),
		body.GetAuxiliary().GetMetadata()[0].GetLabel(),
	)
	require.Len(t, body.GetProposals(), 3)
	assert.NotNil(
		t,
		body.GetProposals()[1].GetGovAction().GetNoConfidenceAction(),
	)
	change := body.GetProposals()[2].GetGovAction().GetParameterChangeAction()
	assert.Equal(t, policy.Bytes(), change.GetPolicyHash())
	update := change.GetProtocolParamUpdate()
	require.NotNil(t, update)
	require.NotNil(t, update.MinCommitteeSize, "explicit zero stays present")
	assert.Equal(t, uint64(500), update.GetDesiredNumberOfPools())
	assert.Nil(t, update.MaxTxSize)
	assert.NotNil(t, body.GetProposals()[0].GetGovAction().GetInfoAction())
	assert.Equal(t, int64(100), body.GetProposals()[0].GetDeposit().GetInt())
	assert.Empty(t, got.GetSubTransactions())
	assert.Empty(t, body.GetDirectDeposits())
}

func rat(n, d int64) *cbor.Rat { return &cbor.Rat{Rat: big.NewRat(n, d)} }

func requireRat(t *testing.T, n int32, d uint32, got *v1.RationalNumber) {
	t.Helper()
	require.NotNil(t, got)
	assert.Equal(t, n, got.GetNumerator())
	assert.Equal(t, d, got.GetDenominator())
}

func conwayParams() conway.ConwayProtocolParameters {
	return conway.ConwayProtocolParameters{
		MaxTxSize: 16384,
		A0:        rat(1, 2),
		Rho:       rat(1, 3),
		Tau:       rat(1, 5),
		ExecutionCosts: common.ExUnitPrice{
			MemPrice:  rat(1, 7),
			StepPrice: rat(1, 11),
		},
	}
}

func TestProtocolParameters(t *testing.T) {
	t.Parallel()
	params := conwayParams()
	got, err := utxorpcv1.ProtocolParametersToUtxorpc(&params)
	require.NoError(t, err)
	assert.Equal(t, uint64(16384), got.GetMaxTxSize())
	requireRat(t, 1, 2, got.GetPoolInfluence())
	assert.Nil(t, got.MaxRefScriptSizePerTx)
	assert.Nil(t, got.RefScriptCostStride)

	bootstrap := uint32(21)
	got, err = utxorpcv1.ProtocolParametersToUtxorpc(
		&dijkstra.DijkstraProtocolParameters{
			ConwayProtocolParameters:       params,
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
		},
	)
	require.NoError(t, err)
	assert.Equal(t, uint64(16384), got.GetMaxTxSize())
	assert.Equal(t, uint64(1), got.GetMaxRefScriptSizePerBlock())
	assert.Equal(t, uint64(2), got.GetMaxRefScriptSizePerTx())
	assert.Equal(t, uint64(3), got.GetRefScriptCostStride())
	requireRat(t, 6, 5, got.GetRefScriptCostMultiplier())
	requireRat(t, 4, 1, got.GetMaxPledgeLeverage())
	requireRat(t, 1, 100, got.GetMinPoolMargin())
	assert.Equal(t, uint64(5), got.GetLeiosAnnouncementPeriodLength())
	assert.Equal(t, uint64(6), got.GetLeiosVotePeriodLength())
	assert.Equal(t, uint64(7), got.GetLeiosDiffusionPeriodLength())
	assert.Equal(t, uint32(8), got.GetLeiosCommitteeSize())
	requireRat(t, 3, 4, got.GetLeiosQuorumStakeThreshold())
	assert.Equal(t, uint64(9), got.GetMaxEndorserBlockReferencesSize())
	assert.Equal(t, uint64(10), got.GetMaxEndorserBlockTxsSize())
	assert.Equal(
		t,
		uint64(11),
		got.GetMaxEndorserBlockExecutionUnits().GetMemory(),
	)
	assert.Equal(
		t,
		uint64(12),
		got.GetMaxEndorserBlockExecutionUnits().GetSteps(),
	)
	assert.Equal(t, uint64(13), got.GetMaxRefScriptSizePerEndorserBlock())
	assert.Equal(t, uint64(14), got.GetPerasMinCandidateBlockAge())
	requireRat(t, 1, 15, got.GetPerasHealingFactor())
	assert.Equal(t, uint32(16), got.GetPerasCertBoost())
	assert.Equal(t, uint32(17), got.GetPerasTargetCommitteeSize())
	assert.Equal(t, uint64(21), got.GetPerasBootstrapRound())
	requireRat(t, 1, 18, got.GetPerasQuorumThresholdSafetyMargin())
	assert.Equal(
		t,
		int64(19),
		got.GetRefInputsCostPerMultiAssetPolicy().GetInt(),
	)
	assert.Equal(t, int64(20), got.GetRefInputsCostPerDatumByte().GetInt())
}

func parameterUpdate(
	t *testing.T,
	action common.GovAction,
	kind common.GovActionType,
) *v1.PParamsUpdate {
	t.Helper()
	rewardAddr, _ := account(t, 0xe0, 0x92)
	tx := &dijkstra.DijkstraTransaction{
		Body: dijkstra.DijkstraTransactionBody{
			TxProposalProcedures: []dijkstra.DijkstraProposalProcedure{{
				PPRewardAccount: rewardAddr,
				PPGovAction: dijkstra.DijkstraGovAction{
					Type:   uint(kind),
					Action: action,
				},
			}},
		},
	}
	got, err := utxorpcv1.TransactionToUtxorpc(tx)
	require.NoError(t, err)
	require.Len(t, got.GetCommon().GetProposals(), 1)
	change := got.GetCommon().GetProposals()[0].GetGovAction().
		GetParameterChangeAction()
	require.NotNil(t, change)
	return change.GetProtocolParamUpdate()
}

func TestParameterChangeDijkstra(t *testing.T) {
	t.Parallel()
	u32 := func(v uint32) *uint32 { return &v }
	u16 := func(v uint16) *uint16 { return &v }
	u64 := func(v uint64) *uint64 { return &v }
	zero := uint(0)
	got := parameterUpdate(t, &dijkstra.DijkstraParameterChangeGovAction{
		ParamUpdate: dijkstra.DijkstraProtocolParameterUpdate{
			MaxTxSize:                      &zero,
			MaxRefScriptSizePerBlock:       u32(1),
			MaxRefScriptSizePerTx:          u32(2),
			RefScriptCostStride:            u32(3),
			RefScriptCostMultiplier:        rat(6, 5),
			MaxPledgeLeverageSet:           true,
			MinPoolMargin:                  rat(1, 100),
			LeiosAnnouncementPeriodLength:  u32(5),
			LeiosVotePeriodLength:          u32(6),
			LeiosDiffusionPeriodLength:     u32(7),
			LeiosCommitteeSize:             u16(8),
			LeiosQuorumStakeThreshold:      rat(3, 4),
			MaxEndorserBlockReferencesSize: u32(9),
			MaxEndorserBlockTxsSize:        u32(10),
			MaxEndorserBlockExUnits: &common.ExUnits{
				Memory: 11,
				Steps:  12,
			},
			MaxRefScriptSizePerEndorserBlock: u32(13),
			PerasMinCandidateBlockAge:        u32(14),
			PerasHealingFactor:               rat(1, 15),
			PerasCertBoost:                   u16(16),
			PerasTargetCommitteeSize:         u16(17),
			PerasBootstrapRoundSet:           true,
			PerasQuorumThresholdSafetyMargin: rat(1, 18),
			RefInputsCostPerMultiAssetByte:   u64(19),
			RefInputsCostPerDatumByte:        u64(20),
		},
	}, common.GovActionTypeParameterChange)
	require.NotNil(t, got.MaxTxSize, "explicit zero must stay present")
	assert.Equal(t, uint64(0), got.GetMaxTxSize())
	assert.Nil(t, got.MaxBlockBodySize)
	assert.Equal(t, uint64(1), got.GetMaxRefScriptSizePerBlock())
	assert.Equal(t, uint64(2), got.GetMaxRefScriptSizePerTx())
	assert.Equal(t, uint64(3), got.GetRefScriptCostStride())
	requireRat(t, 6, 5, got.GetRefScriptCostMultiplier())
	assert.True(t, got.GetMaxPledgeLeverage().GetNoLimit())
	requireRat(t, 1, 100, got.GetMinPoolMargin())
	assert.Equal(t, uint64(5), got.GetLeiosAnnouncementPeriodLength())
	assert.Equal(t, uint64(6), got.GetLeiosVotePeriodLength())
	assert.Equal(t, uint64(7), got.GetLeiosDiffusionPeriodLength())
	assert.Equal(t, uint32(8), got.GetLeiosCommitteeSize())
	requireRat(t, 3, 4, got.GetLeiosQuorumStakeThreshold())
	assert.Equal(t, uint64(9), got.GetMaxEndorserBlockReferencesSize())
	assert.Equal(t, uint64(10), got.GetMaxEndorserBlockTxsSize())
	assert.Equal(
		t,
		uint64(12),
		got.GetMaxEndorserBlockExecutionUnits().GetSteps(),
	)
	assert.Equal(t, uint64(13), got.GetMaxRefScriptSizePerEndorserBlock())
	assert.Equal(t, uint64(14), got.GetPerasMinCandidateBlockAge())
	requireRat(t, 1, 15, got.GetPerasHealingFactor())
	assert.Equal(t, uint32(16), got.GetPerasCertBoost())
	assert.Equal(t, uint32(17), got.GetPerasTargetCommitteeSize())
	assert.True(t, got.GetPerasBootstrapRound().GetUnset())
	requireRat(t, 1, 18, got.GetPerasQuorumThresholdSafetyMargin())
	assert.Equal(
		t,
		int64(19),
		got.GetRefInputsCostPerMultiAssetPolicy().GetInt(),
	)
	assert.Equal(t, int64(20), got.GetRefInputsCostPerDatumByte().GetInt())

	got = parameterUpdate(t, &dijkstra.DijkstraParameterChangeGovAction{
		ParamUpdate: dijkstra.DijkstraProtocolParameterUpdate{
			MaxPledgeLeverage:    rat(4, 1),
			PerasBootstrapRound:  u32(21),
			MaxTxExUnits:         &common.ExUnits{Memory: 22, Steps: 23},
			GovActionDeposit:     u64(24),
			DRepInactivityPeriod: u64(25),
		},
	}, common.GovActionTypeParameterChange)
	requireRat(t, 4, 1, got.GetMaxPledgeLeverage().GetLeverage())
	assert.Equal(t, uint64(21), got.GetPerasBootstrapRound().GetRound())
	assert.Equal(
		t,
		uint64(23),
		got.GetMaxExecutionUnitsPerTransaction().GetSteps(),
	)
	assert.Equal(t, int64(24), got.GetGovernanceActionDeposit().GetInt())
	assert.Equal(t, uint64(25), got.GetDrepInactivityPeriod())
}

func TestBlock(t *testing.T) {
	t.Parallel()
	block, err := fixtures.NewDijkstraBlockBuilder().
		WithBlockNumber(5).
		WithSlot(6).
		WithTransactions(*dijkstraTx(t)).
		Build()
	require.NoError(t, err)
	got, err := utxorpcv1.BlockToUtxorpc(block)
	require.NoError(t, err)
	assert.Equal(t, uint64(5), got.GetHeader().GetHeight())
	assert.Equal(t, uint64(6), got.GetHeader().GetSlot())
	assert.Equal(t, block.Hash().Bytes(), got.GetHeader().GetHash())
	require.Len(t, got.GetBody().GetTx(), 1)
	assert.Len(t, got.GetBody().GetTx()[0].GetSubTransactions(), 1)
}

// Datums nest deeper than protobuf's default recursion limit.
func TestPlutusDataDeeplyNested(t *testing.T) {
	t.Parallel()
	value := data.NewInteger(big.NewInt(1))
	for range 12000 {
		value = data.NewList(value)
	}
	got, err := utxorpcv1.PlutusDataToUtxorpc(value)
	require.NoError(t, err)
	assert.NotNil(t, got.GetArray())
}

func TestScriptPlutus(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.ScriptToUtxorpc(common.PlutusV4Script{0x01, 0x02})
	require.NoError(t, err)
	assert.NotEmpty(t, got.GetPlutusV4())
}

// v1alpha cannot express a require-guard script and omits it from an output.
func TestTransactionOutputRequireGuardScript(t *testing.T) {
	t.Parallel()
	got, err := utxorpcv1.TransactionOutputToUtxorpc(
		output(t, requireGuardScript(t, keyCred(0x31))),
	)
	require.NoError(t, err)
	assert.Equal(t, int64(1234), got.GetCoin().GetInt())
	requireGuardNative(t, got.GetScript())
}
