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

package dijkstra

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	commontestdata "github.com/blinklabs-io/gouroboros/ledger/common/testdata"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

type dijkstraRootsState struct {
	common.LedgerState
}

func (dijkstraRootsState) GovPurposeRoots() (*common.GovPurposeRoots, error) {
	return &common.GovPurposeRoots{}, nil
}

func TestDijkstraMetadataRuleAcceptsConwayTransactionsWithDijkstraParams(
	t *testing.T,
) {
	tx := &conway.ConwayTransaction{}
	pp := &DijkstraProtocolParameters{}

	require.NoError(t, UtxoValidateMetadata(tx, 0, nil, pp))
}

func dijkstraValidationRuleName(rule common.UtxoValidationRuleFunc) string {
	return runtime.FuncForPC(reflect.ValueOf(rule).Pointer()).Name()
}

func dijkstraValidationRuleDescriptor(
	t *testing.T,
	id common.UtxoValidationRuleId,
) (common.UtxoValidationRuleDescriptor, int) {
	t.Helper()
	var found common.UtxoValidationRuleDescriptor
	foundIndex := -1
	for idx, descriptor := range UtxoValidationRuleDescriptors() {
		if descriptor.Id != id {
			continue
		}
		if foundIndex >= 0 {
			t.Fatalf(
				"Dijkstra validation rule %q is registered at indexes %d and %d",
				id,
				foundIndex,
				idx,
			)
		}
		found = descriptor
		foundIndex = idx
	}
	if foundIndex < 0 {
		t.Fatalf("Dijkstra validation rule %q is not registered", id)
	}
	return found, foundIndex
}

func dijkstraValidationRuleIndex(
	t *testing.T,
	id common.UtxoValidationRuleId,
) int {
	t.Helper()
	_, idx := dijkstraValidationRuleDescriptor(t, id)
	return idx
}

func dijkstraValidationRule(
	t *testing.T,
	want string,
) (common.UtxoValidationRuleFunc, int) {
	t.Helper()
	for idx, descriptor := range UtxoValidationRuleDescriptors() {
		if strings.HasSuffix(
			dijkstraValidationRuleName(descriptor.Validator),
			want,
		) {
			// The production slice preserves descriptor positions, but wraps
			// phase-2-valid-only entries so invalid transactions can skip them.
			return UtxoValidationRules[idx], idx
		}
	}
	t.Fatalf("validation rule %s is not registered", want)
	return nil, -1
}

func TestDijkstraWellFormednessPrecedesPlutusExecution(t *testing.T) {
	malformedScript := common.PlutusV4Script{0xff}
	guardCred := testGuardScriptCredential(malformedScript)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guardCred},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsPlutusV4Scripts: cbor.NewSetType(
				[]common.PlutusV4Script{malformedScript},
				false,
			),
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}
	params := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: 12,
			},
			CostModels: map[uint][]int64{3: nil},
		},
	}
	state := mockledger.NewLedgerStateBuilder().Build()

	execErr := UtxoValidatePlutusScripts(tx, 0, state, params)
	var scriptFailed conway.PlutusScriptFailedError
	require.ErrorAs(t, execErr, &scriptFailed)

	_, wellFormedIdx := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateMalformedReferenceScripts",
	)
	_, phase2Idx := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidatePlutusScripts",
	)
	firstIdx, lastIdx := wellFormedIdx, phase2Idx
	if firstIdx > lastIdx {
		firstIdx, lastIdx = lastIdx, firstIdx
	}
	err := common.VerifyTransaction(
		tx,
		0,
		state,
		params,
		UtxoValidationRules[firstIdx:lastIdx+1],
	)
	require.ErrorIs(t, err, common.ErrMalformedScriptWitnesses)
	require.NotErrorAs(t, err, &scriptFailed)
}

func TestDijkstraGovernanceValidationRules(t *testing.T) {
	expected := []string{
		"ledger/dijkstra.UtxoValidateProposalProcedures",
		"ledger/dijkstra.UtxoValidateGovActionWellFormedness",
		"ledger/dijkstra.UtxoValidateHardForkCanFollow",
		"ledger/dijkstra.UtxoValidateProposalAncestry",
		"ledger/dijkstra.UtxoValidateProposalDeposit",
		"ledger/dijkstra.UtxoValidateProposalNetworkIds",
		"ledger/dijkstra.UtxoValidateProposalReturnAccounts",
		"ledger/dijkstra.UtxoValidateEmptyTreasuryWithdrawals",
		"ledger/dijkstra.UtxoValidateCommitteeCertificates",
		"ledger/dijkstra.UtxoValidateUnknownVoters",
		"ledger/dijkstra.UtxoValidateUnknownGovActionIds",
		"ledger/dijkstra.UtxoValidateVotingOnExpiredGovAction",
		"ledger/dijkstra.UtxoValidateBootstrapVotingRestrictions",
		"ledger/dijkstra.UtxoValidateStakePoolVotingRestrictions",
		"ledger/dijkstra.UtxoValidateCCVotingRestrictions",
		"ledger/dijkstra.UtxoValidateUnelectedCommitteeVoters",
	}

	previous := -1
	for _, ruleName := range expected {
		_, idx := dijkstraValidationRule(t, ruleName)
		require.Greater(
			t,
			idx,
			previous,
			"validation rule %s is out of order",
			ruleName,
		)
		previous = idx
	}
}

func TestDijkstraPhase2InvalidSkipsDelegation(t *testing.T) {
	credential := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: common.Blake2b224{0x01},
	}
	certificates := []common.CertificateWrapper{{
		Type: uint(common.CertificateTypeStakeDelegation),
		Certificate: &common.StakeDelegationCertificate{
			CertType:        uint(common.CertificateTypeStakeDelegation),
			StakeCredential: &credential,
			PoolKeyHash:     common.PoolKeyHash{0x02},
		},
	}}
	state := mockledger.NewLedgerStateBuilder().Build()
	params := &DijkstraProtocolParameters{}

	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateDelegation",
	)
	validTx := &DijkstraTransaction{
		Body:      DijkstraTransactionBody{TxCertificates: certificates},
		TxIsValid: true,
	}
	invalidTx := &DijkstraTransaction{
		Body:      DijkstraTransactionBody{TxCertificates: certificates},
		TxIsValid: false,
	}

	var poolError shelley.DelegateToUnregisteredPoolError
	require.ErrorAs(t, rule(validTx, 0, state, params), &poolError)
	require.NoError(t, rule(invalidTx, 0, state, params))

	// The phase-2-valid gate must not replace the always-run structural check
	// that rejects an invalid transaction without a phase-2 redeemer.
	var invalidFlag common.InvalidIsValidFlagError
	err := common.VerifyTransaction(
		invalidTx,
		0,
		state,
		params,
		UtxoValidationRules,
	)
	require.ErrorAs(t, err, &invalidFlag)
}

func TestDijkstraValidationRulePhasesAreComplete(t *testing.T) {
	phase2Valid := map[common.UtxoValidationRuleId]struct{}{
		common.UtxoValidationRuleProposalProcedures:          {},
		common.UtxoValidationRuleNoDuplicateInputs:           {},
		common.UtxoValidationRuleValueNotConserved:           {},
		common.UtxoValidationRuleHardForkCanFollow:           {},
		common.UtxoValidationRuleProposalAncestry:            {},
		common.UtxoValidationRuleProposalDeposit:             {},
		common.UtxoValidationRuleProposalNetworkIds:          {},
		common.UtxoValidationRuleProposalReturnAccounts:      {},
		common.UtxoValidationRuleEmptyTreasuryWithdrawals:    {},
		common.UtxoValidationRuleBootstrapAllowedGovActions:  {},
		common.UtxoValidationRuleBatchWithdrawals:            {},
		common.UtxoValidationRuleAccountBalanceIntervals:     {},
		common.UtxoValidationRuleValueNotConservedLegacyMode: {},
		common.UtxoValidationRuleDelegation:                  {},
		common.UtxoValidationRuleWithdrawals:                 {},
		common.UtxoValidationRuleCertificateDeposits:         {},
		common.UtxoValidationRuleCommitteeCertificates:       {},
		common.UtxoValidationRuleUnknownVoters:               {},
		common.UtxoValidationRuleUnknownGovActionIds:         {},
		common.UtxoValidationRuleVotingOnExpiredGovAction:    {},
		common.UtxoValidationRuleBootstrapVotingRestrictions: {},
		common.UtxoValidationRuleStakePoolVotingRestrictions: {},
		common.UtxoValidationRuleCCVotingRestrictions:        {},
		common.UtxoValidationRuleUnelectedCommitteeVoters:    {},
		common.UtxoValidationRulePoolCertificates:            {},
	}
	descriptors := UtxoValidationRuleDescriptors()
	require.Len(t, dijkstraUtxoValidationRulePhases, len(descriptors))
	for _, descriptor := range descriptors {
		phase, ok := dijkstraUtxoValidationRulePhases[descriptor.Id]
		require.Truef(
			t,
			ok,
			"rule %q has no phase classification",
			descriptor.Id,
		)
		if _, expected := phase2Valid[descriptor.Id]; expected {
			require.Equal(
				t,
				dijkstraUtxoValidationPhase2Valid,
				phase,
				descriptor.Id,
			)
		} else {
			require.Equal(t, dijkstraUtxoValidationAlways, phase, descriptor.Id)
		}
	}
}

func TestDijkstraPhase2InvalidSkipsHardForkCanFollow(t *testing.T) {
	action := &common.HardForkInitiationGovAction{}
	action.ProtocolVersion.Major = common.ProtocolVersionDijkstra
	action.ProtocolVersion.Minor = 2
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{{
				PPRewardAccount: testAccountAddress(t),
				PPGovAction:     DijkstraGovAction{Action: action},
			}},
		},
		TxIsValid: false,
	}
	pp := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionDijkstra,
			},
		},
	}
	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateHardForkCanFollow",
	)
	require.NoError(t, rule(tx, 0, nil, pp))
	tx.TxIsValid = true
	var canFollowErr conway.BadHardForkProtocolVersionError
	require.ErrorAs(t, rule(tx, 0, nil, pp), &canFollowErr)
	tx.TxIsValid = false
	var invalidFlag common.InvalidIsValidFlagError
	err := common.VerifyTransaction(tx, 0, nil, pp, UtxoValidationRules)
	require.ErrorAs(t, err, &invalidFlag)
	require.NotErrorAs(t, err, &canFollowErr)
}

func TestDijkstraHardForkProtocolVersionWireBounds(t *testing.T) {
	newWireAction := func(major, minor uint) []byte {
		action := &common.HardForkInitiationGovAction{}
		action.Type = uint(common.GovActionTypeHardForkInitiation)
		action.ProtocolVersion.Major = major
		action.ProtocolVersion.Minor = minor
		raw, err := cbor.Encode(action)
		require.NoError(t, err)
		return raw
	}
	t.Run("major above era decoder bound", func(t *testing.T) {
		var decoded DijkstraGovAction
		err := decoded.UnmarshalCBOR(
			newWireAction(common.ProtocolVersionDijkstra+2, 0),
		)
		require.ErrorContains(t, err, "exceeds Dijkstra decoder limit")
	})
	t.Run("minor above Word32", func(t *testing.T) {
		if uint64(math.MaxUint) <= math.MaxUint32 {
			t.Skip("platform uint cannot encode a value above Word32")
		}
		aboveWord32 := uint64(math.MaxUint32) + 1
		var decoded DijkstraGovAction
		err := decoded.UnmarshalCBOR(
			newWireAction(common.ProtocolVersionDijkstra, uint(aboveWord32)),
		)
		require.ErrorContains(t, err, "exceeds Word32")
	})
	t.Run("maximum valid version", func(t *testing.T) {
		var decoded DijkstraGovAction
		err := decoded.UnmarshalCBOR(
			newWireAction(
				common.ProtocolVersionDijkstra+1,
				uint(math.MaxUint32),
			),
		)
		require.NoError(t, err)
	})
}

func TestDijkstraPhase2InvalidStillChecksCollateral(t *testing.T) {
	input, utxo := dijkstraSubUtxoInput(0)
	assets := common.NewMultiAsset[common.MultiAssetTypeOutput](
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeOutput{
			common.Blake2b224Hash([]byte("policy")): {
				cbor.NewByteString([]byte("asset")): big.NewInt(1),
			},
		},
	)
	utxo.Output = babbage.BabbageTransactionOutput{
		OutputAmount: mary.MaryTransactionOutputValue{
			Amount: dijkstraSubUtxoInputAmount,
			Assets: &assets,
		},
	}
	state := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{utxo}).
		Build()
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxCollateral: cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{input},
				false,
			),
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{{}: {}},
			},
		},
		TxIsValid: false,
	}
	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateCollateralContainsNonAda",
	)
	var collateralErr alonzo.CollateralContainsNonAdaError
	require.ErrorAs(
		t,
		rule(tx, 0, state, &DijkstraProtocolParameters{}),
		&collateralErr,
	)
}

func TestDijkstraCollateralReturnAssetsWithAdaOnlyInputs(t *testing.T) {
	input, utxo := dijkstraSubUtxoInput(0)
	state := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{utxo}).
		Build()
	assets := common.NewMultiAsset[common.MultiAssetTypeOutput](
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeOutput{
			common.Blake2b224Hash([]byte("policy")): {
				cbor.NewByteString([]byte("asset")): big.NewInt(1),
			},
		},
	)
	newTx := func(collReturn *DijkstraTransactionOutput) *DijkstraTransaction {
		return &DijkstraTransaction{
			Body: DijkstraTransactionBody{
				TxCollateral: cbor.NewSetType(
					[]shelley.ShelleyTransactionInput{input},
					false,
				),
				TxCollateralReturn: collReturn,
			},
			WitnessSet: DijkstraTransactionWitnessSet{
				WsRedeemers: DijkstraRedeemers{
					Redeemers: map[common.RedeemerKey]common.RedeemerValue{
						{}: {},
					},
				},
			},
			TxIsValid: true,
		}
	}
	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateCollateralContainsNonAda",
	)
	pp := &DijkstraProtocolParameters{}

	// ADA-only inputs with no collateral return
	require.NoError(t, rule(newTx(nil), 0, state, pp))
	// ADA-only inputs with an ADA-only collateral return
	require.NoError(t, rule(newTx(&DijkstraTransactionOutput{
		Output: babbage.BabbageTransactionOutput{
			OutputAmount: mary.MaryTransactionOutputValue{Amount: 1},
		},
	}), 0, state, pp))
	// ADA-only inputs with a collateral return that carries tokens
	var collateralErr alonzo.CollateralContainsNonAdaError
	require.ErrorAs(t, rule(newTx(&DijkstraTransactionOutput{
		Output: babbage.BabbageTransactionOutput{
			OutputAmount: mary.MaryTransactionOutputValue{
				Amount: 1,
				Assets: &assets,
			},
		},
	}), 0, state, pp), &collateralErr)
}

func TestDijkstraPhase2InvalidChecksProposalReturnAddressShape(t *testing.T) {
	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateProposalReturnAddressShape",
	)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{{
				PPGovAction: DijkstraGovAction{
					Action: &common.InfoGovAction{
						Type: uint(common.GovActionTypeInfo),
					},
				},
			}},
		},
		TxIsValid: false,
	}
	require.ErrorContains(
		t,
		rule(tx, 0, nil, nil),
		"invalid account address type",
	)
}

func TestUtxoValidatePtrPresentInCollateralReturn(t *testing.T) {
	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidatePtrPresentInCollateralReturn",
	)
	for _, addressType := range []uint8{
		common.AddressTypeKeyPointer,
		common.AddressTypeScriptPointer,
	} {
		rawAddress := append([]byte{addressType << 4}, make([]byte, 28)...)
		rawAddress = append(rawAddress, 0, 0, 0)
		wire, err := cbor.Encode(map[uint]any{0: rawAddress, 1: 0})
		require.NoError(t, err)
		var output babbage.BabbageTransactionOutput
		err = output.UnmarshalCBOR(wire)
		require.NoError(t, err)
		tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
			TxCollateralReturn: &DijkstraTransactionOutput{
				Output: output,
			},
		}}
		err = rule(tx, 0, nil, nil)
		pointerErr, ok := err.(*common.PtrPresentInCollateralReturn)
		if !ok || pointerErr == nil {
			t.Fatalf("expected *PtrPresentInCollateralReturn, got %T", err)
		}
		require.EqualValues(t, 22, pointerErr.Type)
	}

	tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
		TxCollateralReturn: &DijkstraTransactionOutput{
			Output: babbage.BabbageTransactionOutput{},
		},
	}}
	require.NoError(t, rule(tx, 0, nil, nil))
}

func TestDijkstraGovernanceValidationEnforcesGuardrails(t *testing.T) {
	guardrailsHash := common.Blake2b224Hash([]byte("constitution-guardrails"))
	newTx := func(isValid bool, policyHash []byte) *DijkstraTransaction {
		return &DijkstraTransaction{
			Body: DijkstraTransactionBody{
				TxProposalProcedures: []DijkstraProposalProcedure{{
					PPRewardAccount: testAccountAddress(t),
					PPGovAction: DijkstraGovAction{
						Action: &DijkstraParameterChangeGovAction{
							PolicyHash: policyHash,
						},
					},
				}},
			},
			TxIsValid: isValid,
		}
	}
	state := mockledger.NewLedgerStateBuilder().
		WithConstitutionValue(&common.Constitution{
			ScriptHash: guardrailsHash.Bytes(),
		}).
		Build()
	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateGovActionWellFormedness",
	)

	validate := func(tx common.Transaction) error {
		return common.VerifyTransaction(
			tx,
			0,
			state,
			&DijkstraProtocolParameters{},
			[]common.UtxoValidationRuleFunc{rule},
		)
	}
	require.NoError(t, validate(newTx(true, guardrailsHash.Bytes())))
	err := validate(newTx(true, nil))
	var target conway.InvalidGuardrailsScriptHashError
	require.ErrorAs(t, err, &target)
	require.NoError(t, validate(newTx(false, nil)))
}

func TestConwayGovActionRejectsDijkstraParameterChange(t *testing.T) {
	_, err := conway.NewConwayGovAction(&DijkstraParameterChangeGovAction{})
	require.Error(t, err)
}

func TestDijkstraGovernanceValidationRejectsTypedNilParameterChange(
	t *testing.T,
) {
	var action *DijkstraParameterChangeGovAction
	tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
		TxProposalProcedures: []DijkstraProposalProcedure{{
			PPRewardAccount: testAccountAddress(t),
			PPGovAction:     DijkstraGovAction{Action: action},
		}},
	}}
	var err error
	require.NotPanics(t, func() {
		err = common.VerifyTransaction(
			tx,
			0,
			nil,
			&DijkstraProtocolParameters{},
			UtxoValidationRules,
		)
	})
	var malformedErr conway.MalformedGovActionError
	require.ErrorAs(t, err, &malformedErr)
}

func TestDijkstraBootstrapVotingRestrictionsAreRegistered(t *testing.T) {
	newTx := func(action common.GovAction) *DijkstraTransaction {
		tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{{
				PPRewardAccount: testAccountAddress(t),
				PPGovAction:     DijkstraGovAction{Action: action},
			}},
		}, TxIsValid: true}
		encodedBody, err := cbor.Encode(&tx.Body)
		require.NoError(t, err)
		tx.Body.SetCborReference(encodedBody)
		actionId := common.GovActionId{TransactionId: tx.Hash()}
		voter := common.Voter{
			Type: common.VoterTypeDRepKeyHash,
			Hash: common.Blake2b224{0x04},
		}
		tx.Body.TxVotingProcedures = common.VotingProcedures{
			&voter: {
				&actionId: {Vote: common.GovVoteYes},
			},
		}
		return tx
	}
	pp := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionConway,
			},
		},
	}

	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateBootstrapVotingRestrictions",
	)
	err := rule(newTx(&DijkstraParameterChangeGovAction{}), 0, nil, pp)
	var bootstrapErr conway.BootstrapVotingRestrictionError
	require.ErrorAs(t, err, &bootstrapErr)
	invalidTx := newTx(&DijkstraParameterChangeGovAction{})
	invalidTx.TxIsValid = false
	require.NoError(t, rule(invalidTx, 0, nil, pp))
	require.NoError(t, rule(newTx(&common.InfoGovAction{}), 0, nil, pp))
}

func TestDijkstraParameterChangeSecurityGroupFields(t *testing.T) {
	maxRefScriptSizePerBlock := uint32(1)
	maxRefScriptSizePerTx := uint32(2)
	refScriptCostStride := uint32(3)
	maxPledgeLeverage := &cbor.Rat{Rat: big.NewRat(1, 1)}
	minPoolMargin := &cbor.Rat{Rat: big.NewRat(1, 10)}
	leiosAnnouncementPeriodLength := uint32(4)
	leiosVotePeriodLength := uint32(5)
	leiosDiffusionPeriodLength := uint32(6)
	leiosCommitteeSize := uint16(7)
	leiosQuorumStakeThreshold := &cbor.Rat{Rat: big.NewRat(3, 4)}
	maxEndorserBlockReferencesSize := uint32(8)
	maxEndorserBlockTxsSize := uint32(9)
	maxEndorserBlockExUnits := common.ExUnits{Memory: 10, Steps: 11}
	maxRefScriptSizePerEndorserBlock := uint32(12)
	perasMinCandidateBlockAge := uint32(13)
	perasHealingFactor := &cbor.Rat{Rat: big.NewRat(3, 2)}
	perasCertBoost := uint16(14)
	perasTargetCommitteeSize := uint16(15)
	perasBootstrapRound := uint32(16)
	perasQuorumThresholdSafetyMargin := &cbor.Rat{Rat: big.NewRat(1, 4)}
	refInputsCostPerMultiAssetPolicy := uint64(17)
	refInputsCostPerDatumByte := uint64(18)
	action := DijkstraParameterChangeGovAction{
		ParamUpdate: DijkstraProtocolParameterUpdate{
			MaxRefScriptSizePerBlock:         &maxRefScriptSizePerBlock,
			MaxRefScriptSizePerTx:            &maxRefScriptSizePerTx,
			RefScriptCostStride:              &refScriptCostStride,
			RefScriptCostMultiplier:          new(cbor.Rat),
			MaxPledgeLeverage:                maxPledgeLeverage,
			MinPoolMargin:                    minPoolMargin,
			LeiosAnnouncementPeriodLength:    &leiosAnnouncementPeriodLength,
			LeiosVotePeriodLength:            &leiosVotePeriodLength,
			LeiosDiffusionPeriodLength:       &leiosDiffusionPeriodLength,
			LeiosCommitteeSize:               &leiosCommitteeSize,
			LeiosQuorumStakeThreshold:        leiosQuorumStakeThreshold,
			MaxEndorserBlockReferencesSize:   &maxEndorserBlockReferencesSize,
			MaxEndorserBlockTxsSize:          &maxEndorserBlockTxsSize,
			MaxEndorserBlockExUnits:          &maxEndorserBlockExUnits,
			MaxRefScriptSizePerEndorserBlock: &maxRefScriptSizePerEndorserBlock,
			PerasMinCandidateBlockAge:        &perasMinCandidateBlockAge,
			PerasHealingFactor:               perasHealingFactor,
			PerasCertBoost:                   &perasCertBoost,
			PerasTargetCommitteeSize:         &perasTargetCommitteeSize,
			PerasBootstrapRound:              &perasBootstrapRound,
			PerasQuorumThresholdSafetyMargin: perasQuorumThresholdSafetyMargin,
			RefInputsCostPerMultiAssetPolicy: &refInputsCostPerMultiAssetPolicy,
			RefInputsCostPerDatumByte:        &refInputsCostPerDatumByte,
		},
	}
	require.Equal(t, []string{
		"MaxRefScriptSizePerBlock",
		"MaxRefScriptSizePerTx",
		"RefScriptCostStride",
		"RefScriptCostMultiplier",
		"LeiosAnnouncementPeriodLength",
		"LeiosVotePeriodLength",
		"LeiosDiffusionPeriodLength",
		"LeiosCommitteeSize",
		"LeiosQuorumStakeThreshold",
		"MaxEndorserBlockReferencesSize",
		"MaxEndorserBlockTxsSize",
		"MaxEndorserBlockExUnits",
		"MaxRefScriptSizePerEndorserBlock",
		"PerasMinCandidateBlockAge",
		"PerasHealingFactor",
		"PerasCertBoost",
		"PerasTargetCommitteeSize",
		"PerasBootstrapRound",
		"PerasQuorumThresholdSafetyMargin",
		"RefInputsCostPerMultiAssetByte",
		"RefInputsCostPerDatumByte",
	}, action.SecurityGroupFields())
}

func TestDijkstraParameterChangeSPOVotingRestrictions(t *testing.T) {
	spo := common.Voter{
		Type: common.VoterTypeStakingPoolKeyHash,
		Hash: common.Blake2b224{0x01},
	}
	parameterChangeId := common.GovActionId{
		TransactionId: common.Blake2b256{0x02},
	}
	maxPledgeLeverage := &cbor.Rat{Rat: big.NewRat(1, 1)}
	minPoolMargin := &cbor.Rat{Rat: big.NewRat(1, 10)}
	leiosPeriod := uint32(1000)

	govActionKey := fmt.Sprintf(
		"%x#%d",
		parameterChangeId.TransactionId[:],
		parameterChangeId.GovActionIdx,
	)
	govActions := map[string]*common.GovActionState{
		govActionKey: {
			ActionId:   parameterChangeId,
			ActionType: common.GovActionTypeParameterChange,
			Action: &DijkstraParameterChangeGovAction{
				ParamUpdate: DijkstraProtocolParameterUpdate{
					LeiosAnnouncementPeriodLength: &leiosPeriod,
				},
			},
		},
	}
	state := mockledger.NewLedgerStateBuilder().
		WithGovActions(govActions).
		Build()

	validateVote := func(id common.GovActionId) error {
		voter := spo
		actionId := id
		tx := &DijkstraTransaction{TxIsValid: true}
		tx.Body.TxVotingProcedures = common.VotingProcedures{
			&voter: {
				&actionId: common.VotingProcedure{Vote: common.GovVoteYes},
			},
		}
		return conway.UtxoValidateStakePoolVotingRestrictions(
			tx, 0, state, &DijkstraProtocolParameters{},
		)
	}

	// Leios parameter changes use the security-group path, while the two
	// neighboring new parameters remain outside SPO voting authorization.
	require.NoError(t, validateVote(parameterChangeId))

	for name, update := range map[string]DijkstraProtocolParameterUpdate{
		"max pledge leverage": {MaxPledgeLeverage: maxPledgeLeverage},
		"minimum pool margin": {MinPoolMargin: minPoolMargin},
	} {
		t.Run(name, func(t *testing.T) {
			id := common.GovActionId{TransactionId: common.Blake2b256{0x03}}
			govActionKey := fmt.Sprintf(
				"%x#%d",
				id.TransactionId[:],
				id.GovActionIdx,
			)
			govActions := map[string]*common.GovActionState{
				govActionKey: {
					ActionId:   id,
					ActionType: common.GovActionTypeParameterChange,
					Action: &DijkstraParameterChangeGovAction{
						ParamUpdate: update,
					},
				},
			}
			state := mockledger.NewLedgerStateBuilder().
				WithGovActions(govActions).
				Build()
			voter := spo
			actionId := id
			tx := &DijkstraTransaction{TxIsValid: true}
			tx.Body.TxVotingProcedures = common.VotingProcedures{
				&voter: {
					&actionId: common.VotingProcedure{Vote: common.GovVoteYes},
				},
			}
			err := conway.UtxoValidateStakePoolVotingRestrictions(
				tx, 0, state, &DijkstraProtocolParameters{},
			)
			var restriction conway.StakePoolVotingRestrictionError
			require.ErrorAs(t, err, &restriction)
		})
	}
}

func TestDijkstraGovernanceValidationRulesRejectInvalidProposalsAndVotes(
	t *testing.T,
) {
	pp := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionDijkstra,
			},
			GovActionDeposit: 500,
		},
	}

	t.Run("proposal deposit", func(t *testing.T) {
		tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{{
				PPDeposit:       1,
				PPRewardAccount: testAccountAddress(t),
				PPGovAction: DijkstraGovAction{
					Action: &common.InfoGovAction{},
				},
			}},
		}, TxIsValid: true}
		rule, _ := dijkstraValidationRule(
			t,
			"ledger/dijkstra.UtxoValidateProposalDeposit",
		)
		err := rule(tx, 0, nil, pp)
		var depositErr conway.ProposalDepositIncorrectError
		require.ErrorAs(t, err, &depositErr)
		tx.TxIsValid = false
		require.NoError(t, rule(tx, 0, nil, pp))
	})

	t.Run("parameter-change ancestry", func(t *testing.T) {
		missing := common.GovActionId{TransactionId: common.Blake2b256{0x01}}
		tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{{
				PPRewardAccount: testAccountAddress(t),
				PPGovAction: DijkstraGovAction{
					Action: &DijkstraParameterChangeGovAction{
						ActionId: &missing,
					},
				},
			}},
		}, TxIsValid: true}
		ls := dijkstraRootsState{
			LedgerState: mockledger.NewLedgerStateBuilder().Build(),
		}
		rule, _ := dijkstraValidationRule(
			t,
			"ledger/dijkstra.UtxoValidateProposalAncestry",
		)
		err := rule(tx, 0, ls, pp)
		var ancestryErr conway.InvalidGovActionAncestorError
		require.ErrorAs(t, err, &ancestryErr)
		tx.TxIsValid = false
		require.NoError(t, rule(tx, 0, ls, pp))
	})

	t.Run("stake-pool parameter-change vote", func(t *testing.T) {
		keyDeposit := uint(2_000_000)
		tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{{
				PPRewardAccount: testAccountAddress(t),
				PPGovAction: DijkstraGovAction{
					Action: &DijkstraParameterChangeGovAction{
						ParamUpdate: DijkstraProtocolParameterUpdate{
							KeyDeposit: &keyDeposit,
						},
					},
				},
			}},
		}, TxIsValid: true}
		encodedBody, err := cbor.Encode(&tx.Body)
		require.NoError(t, err)
		tx.Body.SetCborReference(encodedBody)
		actionId := common.GovActionId{TransactionId: tx.Hash()}
		voter := common.Voter{
			Type: common.VoterTypeStakingPoolKeyHash,
			Hash: common.Blake2b224{0x02},
		}
		tx.Body.TxVotingProcedures = common.VotingProcedures{
			&voter: {
				&actionId: {Vote: common.GovVoteYes},
			},
		}
		ls := mockledger.NewLedgerStateBuilder().Build()
		rule, _ := dijkstraValidationRule(
			t,
			"ledger/dijkstra.UtxoValidateStakePoolVotingRestrictions",
		)
		err = rule(tx, 0, ls, pp)
		var votingErr conway.StakePoolVotingRestrictionError
		require.ErrorAs(t, err, &votingErr)
		tx.TxIsValid = false
		require.NoError(t, rule(tx, 0, ls, pp))
	})

	t.Run("stake-pool Dijkstra security parameter vote", func(t *testing.T) {
		maxRefScriptSizePerTx := uint32(200_000)
		tx := &DijkstraTransaction{Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{{
				PPRewardAccount: testAccountAddress(t),
				PPGovAction: DijkstraGovAction{
					Action: &DijkstraParameterChangeGovAction{
						ParamUpdate: DijkstraProtocolParameterUpdate{
							MaxRefScriptSizePerTx: &maxRefScriptSizePerTx,
						},
					},
				},
			}},
		}}
		encodedBody, err := cbor.Encode(&tx.Body)
		require.NoError(t, err)
		tx.Body.SetCborReference(encodedBody)
		actionId := common.GovActionId{TransactionId: tx.Hash()}
		voter := common.Voter{
			Type: common.VoterTypeStakingPoolKeyHash,
			Hash: common.Blake2b224{0x03},
		}
		tx.Body.TxVotingProcedures = common.VotingProcedures{
			&voter: {
				&actionId: {Vote: common.GovVoteYes},
			},
		}
		ls := mockledger.NewLedgerStateBuilder().Build()
		rule, _ := dijkstraValidationRule(
			t,
			"ledger/dijkstra.UtxoValidateStakePoolVotingRestrictions",
		)
		require.NoError(t, rule(tx, 0, ls, pp))
	})
}

func TestUtxoValidateBootstrapAllowedGovActionsRejectsUnknown(t *testing.T) {
	tx := &DijkstraTransaction{}
	tx.Body.TxProposalProcedures = []DijkstraProposalProcedure{{
		PPRewardAccount: testAccountAddress(t),
		PPGovAction: DijkstraGovAction{
			Action: commontestdata.UnsupportedGovAction{},
		},
	}}
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionConway
	require.Error(t, UtxoValidateBootstrapAllowedGovActions(tx, 0, nil, pp))
}

func testGuardCredential() common.Credential {
	var guardHash common.Blake2b224
	for i := range guardHash {
		guardHash[i] = byte(i + 1)
	}
	return common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: guardHash,
	}
}

func testRequireGuardNativeScript(
	t *testing.T,
	credential common.Credential,
) common.NativeScript {
	t.Helper()
	scriptCbor, err := cbor.Encode(common.NativeScriptRequireGuard{
		Type:       6,
		Credential: credential,
	})
	require.NoError(t, err)
	var script common.NativeScript
	require.NoError(t, script.UnmarshalCBOR(scriptCbor))
	return script
}

func testDijkstraWitnessSet(
	t *testing.T,
	script common.Script,
) DijkstraTransactionWitnessSet {
	t.Helper()
	var witnesses DijkstraTransactionWitnessSet
	if script != nil {
		switch script := script.(type) {
		case common.NativeScript:
			witnesses.WsNativeScripts = cbor.NewSetType(
				[]common.NativeScript{script},
				false,
			)
		case common.PlutusV1Script:
			witnesses.WsPlutusV1Scripts = cbor.NewSetType(
				[]common.PlutusV1Script{script},
				false,
			)
		case common.PlutusV2Script:
			witnesses.WsPlutusV2Scripts = cbor.NewSetType(
				[]common.PlutusV2Script{script},
				false,
			)
		case common.PlutusV3Script:
			witnesses.WsPlutusV3Scripts = cbor.NewSetType(
				[]common.PlutusV3Script{script},
				false,
			)
		case common.PlutusV4Script:
			witnesses.WsPlutusV4Scripts = cbor.NewSetType(
				[]common.PlutusV4Script{script},
				false,
			)
		default:
			t.Fatalf("unsupported withdrawal script type %T", script)
		}
	}
	return witnesses
}

func testDijkstraWithdrawalTx(
	t *testing.T,
	withdrawal uint64,
	withdrawalScript common.Script,
) (*DijkstraTransaction, common.Credential) {
	t.Helper()
	credentialHash := common.Blake2b224Hash([]byte("withdrawal-stake-key"))
	addressType := uint8(common.AddressTypeNoneKey)
	if withdrawalScript != nil {
		credentialHash = withdrawalScript.Hash()
		addressType = common.AddressTypeNoneScript
	}
	rewardAddr, err := common.NewAddressFromParts(
		addressType,
		common.AddressNetworkTestnet,
		nil,
		credentialHash.Bytes(),
	)
	require.NoError(t, err)
	credential, ok := rewardAddr.StakeCredential()
	require.True(t, ok)
	return &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxWithdrawals: map[*common.Address]uint64{
				&rewardAddr: withdrawal,
			},
		},
		WitnessSet: testDijkstraWitnessSet(t, withdrawalScript),
		TxIsValid:  true,
	}, credential
}

func TestUtxoValidateWithdrawalsDijkstraAmountModes(t *testing.T) {
	const balance = uint64(1_000_000)
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra

	for _, tc := range []struct {
		name                 string
		withdrawalScript     common.Script
		scriptInSubTx        bool
		unrelatedSubTxScript common.Script
		partialAllowed       bool
	}{
		{name: "key withdrawal", partialAllowed: true},
		{
			name:             "native script withdrawal",
			withdrawalScript: testRequireGuardNativeScript(t, testGuardCredential()),
			partialAllowed:   true,
		},
		{
			name:             "Plutus V1 withdrawal",
			withdrawalScript: common.PlutusV1Script{0x41, 0x00},
		},
		{
			name:             "Plutus V2 withdrawal",
			withdrawalScript: common.PlutusV2Script{0x41, 0x00},
		},
		{
			name:             "Plutus V3 withdrawal",
			withdrawalScript: common.PlutusV3Script{0x41, 0x00},
		},
		{
			name:             "Plutus V4 withdrawal",
			withdrawalScript: common.PlutusV4Script{0x41, 0x00},
			partialAllowed:   true,
		},
		{
			name:             "Plutus V1 supplied by sub-transaction",
			withdrawalScript: common.PlutusV1Script{0x41, 0x00},
			scriptInSubTx:    true,
		},
		{
			name:             "Plutus V4 supplied by sub-transaction",
			withdrawalScript: common.PlutusV4Script{0x41, 0x00},
			scriptInSubTx:    true,
			partialAllowed:   true,
		},
		{
			name:                 "unrelated Plutus V1 in sub-transaction",
			unrelatedSubTxScript: common.PlutusV1Script{0x41, 0x00},
			partialAllowed:       true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, credential := testDijkstraWithdrawalTx(
				t,
				balance/2,
				tc.withdrawalScript,
			)
			if tc.scriptInSubTx {
				subTxWitnesses := tx.WitnessSet
				tx.WitnessSet = DijkstraTransactionWitnessSet{}
				tx.Body.TxSubTransactions = cbor.NewSetType(
					[]DijkstraSubTransaction{{
						WitnessSet: subTxWitnesses,
					}},
					false,
				)
			} else if tc.unrelatedSubTxScript != nil {
				tx.Body.TxSubTransactions = cbor.NewSetType(
					[]DijkstraSubTransaction{{
						WitnessSet: testDijkstraWitnessSet(
							t,
							tc.unrelatedSubTxScript,
						),
					}},
					false,
				)
			}
			ls := mockledger.NewLedgerStateBuilder().
				WithRewardAccountCredentialBalance(credential, balance).
				Build()

			err := conway.UtxoValidateWithdrawals(tx, 0, ls, pp)
			if tc.partialAllowed {
				require.NoError(t, err)
			} else {
				var target shelley.IncorrectWithdrawalAmountError
				require.ErrorAs(t, err, &target)
			}

			for rewardAddr := range tx.Body.TxWithdrawals {
				tx.Body.TxWithdrawals[rewardAddr] = balance + 1
			}
			var target shelley.IncorrectWithdrawalAmountError
			require.ErrorAs(
				t,
				conway.UtxoValidateWithdrawals(tx, 0, ls, pp),
				&target,
			)

			for rewardAddr := range tx.Body.TxWithdrawals {
				tx.Body.TxWithdrawals[rewardAddr] = balance
			}
			require.NoError(t, conway.UtxoValidateWithdrawals(tx, 0, ls, pp))
		})
	}
}

func TestDijkstraWrongNetworkWithdrawalPhase2Gate(t *testing.T) {
	tx, _ := testDijkstraWithdrawalTx(t, 1, nil)
	ls := mockledger.NewLedgerStateBuilder().
		WithNetworkId(common.AddressNetworkMainnet).
		Build()
	pp := &DijkstraProtocolParameters{}

	_, ruleIndex := dijkstraValidationRuleDescriptor(
		t,
		common.UtxoValidationRuleWrongNetworkWithdrawal,
	)
	validate := func(tx common.Transaction) error {
		return common.VerifyTransaction(
			tx,
			0,
			ls,
			pp,
			UtxoValidationRules[ruleIndex:ruleIndex+1],
		)
	}

	var wrongNetworkErr shelley.WrongNetworkWithdrawalError
	require.ErrorAs(t, validate(tx), &wrongNetworkErr)

	tx.TxIsValid = false
	require.NoError(t, validate(tx))
}

func TestDijkstraDelegationInheritsDRepDeregistrationTombstone(t *testing.T) {
	drep := common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: common.Blake2b224Hash([]byte("dijkstra-drep-tombstone")),
	}
	drepDeposit := uint64(500_000_000)
	stake := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: common.Blake2b224Hash([]byte("dijkstra-drep-stake")),
	}
	state := mockledger.NewLedgerStateBuilder().
		WithDRepRegistrations([]common.DRepRegistration{{
			Credential: drep,
			Deposit:    &drepDeposit,
		}}).
		WithStakeCredentialRegistered(stake.Credential, true).
		Build()
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxCertificates: []common.CertificateWrapper{
				{Certificate: &common.DeregistrationDrepCertificate{
					DrepCredential: drep,
					Amount:         drepDeposit,
				}},
				{Certificate: &common.VoteDelegationCertificate{
					StakeCredential: stake,
					Drep: common.Drep{
						Type:       common.DrepTypeScriptHash,
						Credential: drep.Credential.Bytes(),
					},
				}},
			},
		},
		TxIsValid: true,
	}
	descriptor, _ := dijkstraValidationRuleDescriptor(
		t,
		common.UtxoValidationRuleDelegation,
	)
	require.ErrorAs(
		t,
		descriptor.Validator(tx, 0, state, &DijkstraProtocolParameters{}),
		&conway.DelegateVoteToUnregisteredDRepError{},
	)
}

func TestUtxoValidateBatchWithdrawals(t *testing.T) {
	const balance = uint64(1_000_000)
	const topWithdrawal = uint64(400_000)
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra

	newBatchTx := func(
		subWithdrawal uint64,
		isValid bool,
	) (*DijkstraTransaction, *common.Address, common.Credential) {
		tx, credential := testDijkstraWithdrawalTx(t, topWithdrawal, nil)
		var address *common.Address
		for candidate := range tx.Body.TxWithdrawals {
			address = candidate
		}
		tx.Body.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{{
				Body: DijkstraSubTransactionBody{
					TxWithdrawals: map[*common.Address]uint64{
						address: subWithdrawal,
					},
				},
			}},
			false,
		)
		tx.TxIsValid = isValid
		return tx, address, credential
	}

	rule, batchIdx := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateBatchWithdrawals",
	)
	_, valueIdx := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateValueNotConservedUtxo",
	)
	require.Less(t, batchIdx, valueIdx)

	tx, address, credential := newBatchTx(balance-topWithdrawal, true)
	ls := mockledger.NewLedgerStateBuilder().
		WithRewardAccountCredentialBalance(credential, balance).
		Build()
	require.NoError(t, rule(tx, 0, ls, pp))

	tx, address, _ = newBatchTx(balance-topWithdrawal+1, true)
	require.NotNil(t, address)
	err := rule(tx, 0, ls, pp)
	var balanceErr WithdrawalsExceedAccountBalanceError
	require.ErrorAs(t, err, &balanceErr)
	require.Equal(
		t,
		[]uint64{balance + 1, balance},
		balanceErr.Withdrawals[cbor.NewByteString(mustAddressBytes(t, address))],
	)

	tx, _, _ = newBatchTx(balance-topWithdrawal+1, false)
	err = rule(tx, 0, ls, pp)
	require.NoError(t, err)
}

func TestUtxoValidateBatchWithdrawalsLegacyMode(t *testing.T) {
	t.Parallel()
	const (
		startingBalance = uint64(100)
		deposit         = uint64(50)
		topWithdrawal   = uint64(150)
	)
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra
	rule, _ := dijkstraValidationRule(
		t,
		"ledger/dijkstra.UtxoValidateBatchWithdrawals",
	)
	legacyScript := common.PlutusV1Script{0x41, 0x00}

	newTx := func(
		script common.Script,
		top uint64,
		sub func(*common.Address) DijkstraSubTransactionBody,
	) (*DijkstraTransaction, *common.Address, common.LedgerState) {
		tx, credential := testDijkstraWithdrawalTx(t, top, script)
		var address *common.Address
		for candidate := range tx.Body.TxWithdrawals {
			address = candidate
		}
		tx.Body.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{{Body: sub(address)}},
			false,
		)
		ls := mockledger.NewLedgerStateBuilder().
			WithRewardAccountCredentialBalance(credential, startingBalance).
			Build()
		return tx, address, ls
	}
	depositSub := func(address *common.Address) DijkstraSubTransactionBody {
		return DijkstraSubTransactionBody{
			TxDirectDeposits: DijkstraDirectDeposits{
				dijkstraIntervalKey(t, address): deposit,
			},
		}
	}

	// Legacy mode: the top-level withdrawal is bounded by the current
	// accounts, which include the sub-transaction direct deposit.
	tx, address, ls := newTx(legacyScript, topWithdrawal, depositSub)
	require.NotNil(t, address)
	require.NotNil(t, ls)
	require.NoError(t, UtxoValidateWithdrawals(tx, 0, ls, pp))
	require.NoError(t, rule(tx, 0, ls, pp))

	// Legacy mode: a top-level withdrawal that does not drain the
	// post-sub-transaction balance is still rejected.
	tx.Body.TxWithdrawals[address] = topWithdrawal - 1
	var amountErr shelley.IncorrectWithdrawalAmountError
	require.ErrorAs(
		t,
		UtxoValidateWithdrawals(tx, 0, ls, pp),
		&amountErr,
	)

	// Legacy mode: sub-transaction withdrawals stay bounded by the
	// original balance.
	tx, address, ls = newTx(
		legacyScript,
		0,
		func(address *common.Address) DijkstraSubTransactionBody {
			return DijkstraSubTransactionBody{
				TxWithdrawals: map[*common.Address]uint64{
					address: startingBalance + 1,
				},
			}
		},
	)
	require.NotNil(t, address)
	var balanceErr WithdrawalsExceedAccountBalanceError
	require.ErrorAs(t, rule(tx, 0, ls, pp), &balanceErr)
	require.Equal(
		t,
		[]uint64{startingBalance + 1, startingBalance},
		balanceErr.Withdrawals[cbor.NewByteString(mustAddressBytes(t, address))],
	)

	// Normal mode: the same deposit does not raise the original-balance
	// bound.
	tx, _, ls = newTx(nil, topWithdrawal, depositSub)
	require.ErrorAs(t, rule(tx, 0, ls, pp), &balanceErr)
}

func TestUtxoValidateBatchWithdrawalsIgnoresScriptsWithoutWithdrawals(
	t *testing.T,
) {
	t.Parallel()
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra
	tx, _ := testDijkstraWithdrawalTx(t, 0, nil)
	tx.Body.TxWithdrawals = nil
	tx.Body.TxReferenceInputs = cbor.NewSetType(
		[]shelley.ShelleyTransactionInput{
			shelley.MustNewShelleyTransactionInput(
				"5555555555555555555555555555555555555555555555555555555555555555",
				0,
			),
		},
		false,
	)
	ls := mockledger.NewLedgerStateBuilder().Build()

	// Unresolvable reference inputs belong to the input rules; a batch
	// without withdrawals has nothing for this rule to check.
	require.NoError(t, UtxoValidateBatchWithdrawals(tx, 0, ls, pp))
	require.NoError(t, UtxoValidateBatchWithdrawals(tx, 0, nil, pp))
}

func TestDijkstraLegacyTopLevelWithdrawalUsesPostSubTransactionBalance(
	t *testing.T,
) {
	const startingBalance = uint64(100)
	const subWithdrawal = uint64(40)
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra
	script := common.PlutusV1Script{0x41, 0x00}
	tx, credential := testDijkstraWithdrawalTx(t, 60, script)
	var address *common.Address
	for candidate := range tx.Body.TxWithdrawals {
		address = candidate
	}
	tx.Body.TxSubTransactions = cbor.NewSetType(
		[]DijkstraSubTransaction{{
			Body: DijkstraSubTransactionBody{
				TxWithdrawals: map[*common.Address]uint64{
					address: subWithdrawal,
				},
			},
		}},
		false,
	)
	ls := mockledger.NewLedgerStateBuilder().
		WithRewardAccountCredentialBalance(credential, startingBalance).
		Build()

	require.NoError(t, UtxoValidateWithdrawals(tx, 0, ls, pp))

	tx.Body.TxWithdrawals[address] = 59
	var amountErr shelley.IncorrectWithdrawalAmountError
	require.ErrorAs(
		t,
		UtxoValidateWithdrawals(tx, 0, ls, pp),
		&amountErr,
	)
}

func mustAddressBytes(t *testing.T, address *common.Address) []byte {
	t.Helper()
	rawAddress, err := address.Bytes()
	require.NoError(t, err)
	return rawAddress
}

func testGuardScriptCredential(script common.PlutusV4Script) common.Credential {
	return common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: script.Hash(),
	}
}

func TestUtxoValidateNativeScriptsRequireGuard(t *testing.T) {
	guardCred := testGuardCredential()
	nativeScript := testRequireGuardNativeScript(t, guardCred)
	nativeScriptCred := common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: nativeScript.Hash(),
	}

	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{
					nativeScriptCred,
					guardCred,
				},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsNativeScripts: cbor.NewSetType(
				[]common.NativeScript{nativeScript},
				false,
			),
		},
		TxIsValid: true,
	}
	require.NoError(t, UtxoValidateNativeScripts(tx, 0, nil, nil))

	tx.Body.TxGuards = &DijkstraGuards{
		Credentials: []common.Credential{nativeScriptCred},
	}
	require.Error(t, UtxoValidateNativeScripts(tx, 0, nil, nil))
}

func TestUtxoValidateGuardingRedeemerRejectsNativeScriptGuard(t *testing.T) {
	guardCred := testGuardCredential()
	nativeScript := testRequireGuardNativeScript(t, guardCred)
	nativeScriptCred := common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: nativeScript.Hash(),
	}
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{
					nativeScriptCred,
					guardCred,
				},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsNativeScripts: cbor.NewSetType(
				[]common.NativeScript{nativeScript},
				false,
			),
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}

	err := UtxoValidateRedeemerAndScriptWitnesses(
		tx,
		0,
		mockledger.NewLedgerStateBuilder().Build(),
		nil,
	)
	require.ErrorAs(t, err, &conway.ExtraRedeemerError{})

	err = UtxoValidateExtraneousRedeemers(tx, 0, nil, nil)
	require.ErrorAs(t, err, &conway.ExtraRedeemerError{})

	err = UtxoValidatePlutusScripts(
		tx,
		0,
		mockledger.NewLedgerStateBuilder().Build(),
		&DijkstraProtocolParameters{},
	)
	require.ErrorAs(t, err, &conway.ExtraRedeemerError{})
}

// The witness case above pins the guard's native script arriving through the
// witness set. A native script arriving as a *reference* script on a
// resolved input exercises a different path -- script.AvailablePlutusScripts
// filters it out by PlutusScriptVersion, not by TransactionWitnessSet.
// NativeScripts -- so it needs its own rule-level case rather than assuming
// the witness test covers it too.
func TestUtxoValidateGuardingRedeemerRejectsNativeReferenceScriptGuard(
	t *testing.T,
) {
	guardCred := testGuardCredential()
	nativeScript := testRequireGuardNativeScript(t, guardCred)
	nativeScriptCred := common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: nativeScript.Hash(),
	}
	refInput := shelley.MustNewShelleyTransactionInput(
		"4444444444444444444444444444444444444444444444444444444444444444",
		0,
	)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{
					nativeScriptCred,
					guardCred,
				},
			},
			TxReferenceInputs: cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{refInput},
				false,
			),
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}
	refOutput := babbage.BabbageTransactionOutput{
		TxOutScriptRef: &common.ScriptRef{
			Type:   common.ScriptRefTypeNativeScript,
			Script: nativeScript,
		},
	}
	ls := mockledger.NewLedgerStateBuilder().
		WithUtxoById(func(input common.TransactionInput) (common.Utxo, error) {
			return common.Utxo{Id: input, Output: &refOutput}, nil
		}).
		Build()

	err := UtxoValidatePlutusScripts(
		tx,
		0,
		ls,
		&DijkstraProtocolParameters{},
	)
	require.ErrorAs(t, err, &conway.ExtraRedeemerError{})
}

func TestUtxoValidateCostModelsPresentPlutusV4(t *testing.T) {
	script := common.PlutusV4Script{0x41, 0x00}
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{
					dijkstraGuardCredentialForScript(script),
				},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsPlutusV4Scripts: cbor.NewSetType(
				[]common.PlutusV4Script{script},
				false,
			),
		},
		TxIsValid: true,
	}

	err := UtxoValidateCostModelsPresent(
		tx,
		0,
		nil,
		&DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{
				CostModels: map[uint][]int64{3: {1}},
			},
		},
	)
	require.NoError(t, err)

	err = UtxoValidateCostModelsPresent(
		tx,
		0,
		nil,
		&DijkstraProtocolParameters{},
	)
	require.ErrorAs(t, err, &common.MissingCostModelError{})
}

func TestUtxoValidateCostModelsPresentSubTransactionPlutus(t *testing.T) {
	cases := []struct {
		name       string
		witnessSet DijkstraTransactionWitnessSet
		script     common.Script
		version    uint
	}{
		{
			name: "plutus v1",
			witnessSet: DijkstraTransactionWitnessSet{
				WsPlutusV1Scripts: cbor.NewSetType(
					[]common.PlutusV1Script{{0x41, 0x00}},
					false,
				),
			},
			script:  common.PlutusV1Script{0x41, 0x00},
			version: 0,
		},
		{
			name: "plutus v2",
			witnessSet: DijkstraTransactionWitnessSet{
				WsPlutusV2Scripts: cbor.NewSetType(
					[]common.PlutusV2Script{{0x41, 0x00}},
					false,
				),
			},
			script:  common.PlutusV2Script{0x41, 0x00},
			version: 1,
		},
		{
			name: "plutus v3",
			witnessSet: DijkstraTransactionWitnessSet{
				WsPlutusV3Scripts: cbor.NewSetType(
					[]common.PlutusV3Script{{0x41, 0x00}},
					false,
				),
			},
			script:  common.PlutusV3Script{0x41, 0x00},
			version: 2,
		},
		{
			name: "plutus v4",
			witnessSet: DijkstraTransactionWitnessSet{
				WsPlutusV4Scripts: cbor.NewSetType(
					[]common.PlutusV4Script{{0x41, 0x00}},
					false,
				),
			},
			script:  common.PlutusV4Script{0x41, 0x00},
			version: 3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx := &DijkstraTransaction{
				TxIsValid: true,
				Body: DijkstraTransactionBody{
					TxSubTransactions: cbor.NewSetType(
						[]DijkstraSubTransaction{
							{
								Body: DijkstraSubTransactionBody{
									TxGuards: &DijkstraGuards{
										Credentials: []common.Credential{
											dijkstraGuardCredentialForScript(
												tc.script,
											),
										},
									},
								},
								WitnessSet: tc.witnessSet,
							},
						},
						false,
					),
				},
			}

			err := UtxoValidateCostModelsPresent(
				tx,
				0,
				nil,
				&DijkstraProtocolParameters{},
			)
			var missing common.MissingCostModelError
			require.ErrorAs(t, err, &missing)
			require.Equal(t, tc.version, missing.Version)

			err = UtxoValidateCostModelsPresent(
				tx,
				0,
				nil,
				&DijkstraProtocolParameters{
					ConwayProtocolParameters: conway.ConwayProtocolParameters{
						CostModels: map[uint][]int64{tc.version: {1}},
					},
				},
			)
			require.NoError(t, err)
		})
	}
}

func TestUtxoValidateProposalProceduresDijkstraProtocolParameterUpdate(
	t *testing.T,
) {
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{
				{
					PPRewardAccount: testAccountAddress(t),
					PPGovAction: DijkstraGovAction{
						Action: &DijkstraParameterChangeGovAction{
							ParamUpdate: DijkstraProtocolParameterUpdate{},
						},
					},
				},
			},
		},
	}
	err := UtxoValidateProposalProcedures(tx, 0, nil, nil)
	require.ErrorAs(t, err, &conway.ProtocolParameterUpdateEmptyError{})

	maxRefScriptSizePerBlock := uint32(1000)
	tx.Body.TxProposalProcedures[0].PPGovAction.Action = &DijkstraParameterChangeGovAction{
		ParamUpdate: DijkstraProtocolParameterUpdate{
			MaxRefScriptSizePerBlock: &maxRefScriptSizePerBlock,
		},
	}
	require.NoError(t, UtxoValidateProposalProcedures(tx, 0, nil, nil))
	for _, leverage := range []*big.Rat{
		big.NewRat(0, 1),
		big.NewRat(1, 2),
		big.NewRat(1, 1),
		big.NewRat(10_000, 1),
		big.NewRat(10_001, 1),
	} {
		update := DijkstraProtocolParameterUpdate{
			MaxPledgeLeverage: &cbor.Rat{Rat: leverage},
		}
		tx.Body.TxProposalProcedures[0].PPGovAction.Action = &DijkstraParameterChangeGovAction{
			ParamUpdate: update,
		}
		err := UtxoValidateProposalProcedures(tx, 0, nil, nil)
		if leverage.Cmp(big.NewRat(1, 1)) < 0 {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
	}

	for _, update := range []DijkstraProtocolParameterUpdate{
		{RefScriptCostMultiplier: &cbor.Rat{Rat: big.NewRat(0, 1)}},
		{MaxPledgeLeverage: &cbor.Rat{Rat: big.NewRat(-1, 1)}},
		{MinPoolMargin: &cbor.Rat{Rat: big.NewRat(2, 1)}},
		{LeiosQuorumStakeThreshold: &cbor.Rat{Rat: big.NewRat(-1, 1)}},
		{MaxEndorserBlockExUnits: &common.ExUnits{Memory: -1}},
		{A0: &cbor.Rat{Rat: big.NewRat(-1, 1)}},
	} {
		tx.Body.TxProposalProcedures[0].PPGovAction.Action = &DijkstraParameterChangeGovAction{
			ParamUpdate: update,
		}
		require.Error(t, UtxoValidateProposalProcedures(tx, 0, nil, nil))
	}
	tx.Body.TxProposalProcedures[0].PPGovAction.Action = &DijkstraParameterChangeGovAction{
		ParamUpdate: DijkstraProtocolParameterUpdate{
			MaxPledgeLeverageSet: true,
		},
	}
	require.NoError(t, UtxoValidateProposalProcedures(tx, 0, nil, nil))
}

func TestDijkstraGovernanceValidationChecksUpdateCommitteeValues(t *testing.T) {
	credential := common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: common.Blake2b224Hash([]byte("committee-removal")),
	}
	for _, test := range []struct {
		name   string
		action *common.UpdateCommitteeGovAction
	}{
		{
			name: "out-of-range quorum",
			action: &common.UpdateCommitteeGovAction{
				Quorum: cbor.Rat{Rat: big.NewRat(3, 2)},
			},
		},
		{
			name: "duplicate removals",
			action: &common.UpdateCommitteeGovAction{
				Credentials: []common.Credential{credential, credential},
				Quorum:      cbor.Rat{Rat: big.NewRat(1, 2)},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx := &DijkstraTransaction{
				TxIsValid: true,
				Body: DijkstraTransactionBody{
					TxProposalProcedures: []DijkstraProposalProcedure{{
						PPGovAction: DijkstraGovAction{Action: test.action},
					}},
				},
			}
			var rule common.UtxoValidationRuleFunc
			for _, descriptor := range UtxoValidationRuleDescriptors() {
				if descriptor.Id == common.UtxoValidationRuleGovActionWellFormedness {
					rule = descriptor.Validator
					break
				}
			}
			require.NotNil(t, rule)
			err := common.VerifyTransaction(
				tx,
				0,
				mockledger.NewLedgerStateBuilder().Build(),
				&conway.ConwayProtocolParameters{},
				[]common.UtxoValidationRuleFunc{rule},
			)
			require.ErrorAs(t, err, &conway.MalformedGovActionError{})
		})
	}
}

func TestDijkstraProposalRejectsVersionedZeroParameters(t *testing.T) {
	zero := uint(0)
	zero64 := uint64(0)
	zero32 := uint32(0)
	zeroRat := &cbor.Rat{Rat: new(big.Rat)}
	tests := []struct {
		name  string
		major uint
		ppu   DijkstraProtocolParameterUpdate
		bad   bool
		typed bool
	}{
		{
			"ada per byte allowed PV9",
			9,
			DijkstraProtocolParameterUpdate{AdaPerUtxoByte: &zero64},
			false,
			false,
		},
		{
			"ada per byte rejected PV10",
			10,
			DijkstraProtocolParameterUpdate{AdaPerUtxoByte: &zero64},
			true,
			true,
		},
		{
			"nopt allowed PV10",
			10,
			DijkstraProtocolParameterUpdate{NOpt: &zero},
			false,
			false,
		},
		{
			"nopt rejected PV11",
			11,
			DijkstraProtocolParameterUpdate{NOpt: &zero},
			true,
			true,
		},
		{
			"max pledge leverage zero rejected",
			12,
			DijkstraProtocolParameterUpdate{MaxPledgeLeverage: zeroRat},
			true,
			false,
		},
		{
			"eMax zero rejected",
			12,
			DijkstraProtocolParameterUpdate{MaxEpoch: &zero},
			true,
			true,
		},
		{
			"reference script stride zero rejected",
			12,
			DijkstraProtocolParameterUpdate{RefScriptCostStride: &zero32},
			true,
			false,
		},
		{
			"committee term zero rejected",
			12,
			DijkstraProtocolParameterUpdate{CommitteeTermLimit: &zero64},
			true,
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := &DijkstraTransaction{
				Body: DijkstraTransactionBody{
					TxProposalProcedures: []DijkstraProposalProcedure{{
						PPGovAction: DijkstraGovAction{
							Action: &DijkstraParameterChangeGovAction{
								ParamUpdate: tt.ppu,
							},
						},
					}},
				},
			}
			pp := &DijkstraProtocolParameters{
				ConwayProtocolParameters: conway.ConwayProtocolParameters{
					ProtocolVersion: common.ProtocolParametersProtocolVersion{
						Major: tt.major,
					},
				},
			}
			err := UtxoValidateProposalProcedures(tx, 0, nil, pp)
			if tt.bad {
				require.Error(t, err)
				if tt.typed {
					require.ErrorAs(
						t,
						err,
						&conway.ProtocolParameterUpdateFieldZeroError{},
					)
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestDijkstraProposalRejectsVersionedZeroWithoutParameters(t *testing.T) {
	zero := uint(0)
	zero64 := uint64(0)
	tests := []struct {
		name string
		ppu  DijkstraProtocolParameterUpdate
	}{
		{
			"ada per byte",
			DijkstraProtocolParameterUpdate{AdaPerUtxoByte: &zero64},
		},
		{"nopt", DijkstraProtocolParameterUpdate{NOpt: &zero}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDijkstraProtocolParameterUpdate(&tt.ppu)
			require.ErrorAs(
				t,
				err,
				&common.ProtocolParameterUpdateProtocolVersionUnavailableError{},
			)
		})
	}
}

// TestBootstrapPhaseAllowsDijkstraParameterChangeFields covers the Dijkstra
// side of the bootstrap rule set with a ParameterChange carrying a
// Dijkstra-only parameter. Every bootstrap-phase rule must accept it: the
// bootstrap gate restricts governance action types, never the parameters a
// ParameterChange updates.
func TestBootstrapPhaseAllowsDijkstraParameterChangeFields(t *testing.T) {
	refScriptCostStride := uint32(25600)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxProposalProcedures: []DijkstraProposalProcedure{
				{
					PPRewardAccount: testAccountAddress(t),
					PPGovAction: DijkstraGovAction{
						Action: &DijkstraParameterChangeGovAction{
							ParamUpdate: DijkstraProtocolParameterUpdate{
								RefScriptCostStride: &refScriptCostStride,
							},
						},
					},
				},
			},
		},
	}
	pv9Params := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionConway,
			},
		},
	}

	var bootstrapRules int
	for _, descriptor := range UtxoValidationRuleDescriptors() {
		if !strings.HasPrefix(string(descriptor.Id), "bootstrap-") {
			continue
		}
		bootstrapRules++
		require.NoErrorf(
			t,
			descriptor.Validator(tx, 0, nil, pv9Params),
			"rule %q rejected a bootstrap-phase ParameterChange",
			descriptor.Id,
		)
	}
	require.NotZero(t, bootstrapRules, "no bootstrap-phase rule descriptors")

	// The loop matches descriptors by id prefix, so it would still pass if the
	// surviving action-type gate stopped being registered. Naming the function
	// keeps that symbol referenced from the test.
	require.NoError(
		t,
		UtxoValidateBootstrapAllowedGovActions(tx, 0, nil, pv9Params),
	)
}

func TestUtxoValidateRedeemerAndScriptWitnessesPlutusV4(t *testing.T) {
	plutusScript := common.PlutusV4Script{0x41, 0x00}
	guardCred := testGuardScriptCredential(plutusScript)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guardCred},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsPlutusV4Scripts: cbor.NewSetType(
				[]common.PlutusV4Script{plutusScript},
				false,
			),
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}

	err := UtxoValidateRedeemerAndScriptWitnesses(
		tx,
		0,
		mockledger.NewLedgerStateBuilder().Build(),
		nil,
	)
	require.NoError(t, err)
}

func TestUtxoValidateRedeemerAndScriptWitnessesGuardingRedeemer(t *testing.T) {
	guardScript := common.PlutusV4Script{0x41, 0x00}
	guardCred := testGuardScriptCredential(guardScript)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guardCred},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}

	ledgerState := mockledger.NewLedgerStateBuilder().Build()
	err := UtxoValidateRedeemerAndScriptWitnesses(tx, 0, ledgerState, nil)
	var missing common.MissingScriptWitnessesError
	require.ErrorAs(t, err, &missing)
	require.Equal(t, guardScript.Hash(), missing.ScriptHash)

	tx.Body.TxSubTransactions = cbor.NewSetType([]DijkstraSubTransaction{
		{
			WitnessSet: DijkstraTransactionWitnessSet{
				WsPlutusV4Scripts: cbor.NewSetType(
					[]common.PlutusV4Script{guardScript},
					false,
				),
			},
		},
	}, false)

	err = UtxoValidateRedeemerAndScriptWitnesses(tx, 0, ledgerState, nil)
	require.NoError(t, err)
}

func TestUtxoValidateExtraneousRedeemersGuarding(t *testing.T) {
	guardScript := common.PlutusV4Script{0x41, 0x00}
	guardCred := testGuardScriptCredential(guardScript)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guardCred},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}

	err := UtxoValidateExtraneousRedeemers(tx, 0, nil, nil)
	require.NoError(t, err)

	tx.Body.TxGuards = &DijkstraGuards{
		Credentials: []common.Credential{testGuardCredential()},
	}
	err = UtxoValidateExtraneousRedeemers(tx, 0, nil, nil)
	require.ErrorAs(t, err, &conway.ExtraRedeemerError{})

	tx.Body.TxGuards = &DijkstraGuards{
		Credentials: []common.Credential{guardCred},
	}
	delete(tx.WitnessSet.WsRedeemers.Redeemers, common.RedeemerKey{
		Tag:   common.RedeemerTagGuarding,
		Index: 0,
	})
	tx.WitnessSet.WsRedeemers.Redeemers[common.RedeemerKey{
		Tag:   common.RedeemerTagGuarding,
		Index: 1,
	}] = common.RedeemerValue{
		ExUnits: common.ExUnits{Steps: 1, Memory: 1},
	}

	err = UtxoValidateExtraneousRedeemers(tx, 0, nil, nil)
	require.ErrorAs(t, err, &conway.ExtraRedeemerError{})
}

func TestUtxoValidatePlutusScriptsGuardingRedeemer(t *testing.T) {
	guardScript := common.PlutusV4Script{0x41, 0x00}
	guardCred := testGuardScriptCredential(guardScript)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guardCred},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}

	err := UtxoValidatePlutusScripts(
		tx,
		0,
		mockledger.NewLedgerStateBuilder().Build(),
		&DijkstraProtocolParameters{},
	)
	require.ErrorAs(t, err, &common.MissingScriptWitnessesError{})
}

// TestNewTxInfoFromTransactionGuardingRedeemer proves that
// transactionWithoutGuardingRedeemers (used by validateGuardingPlutusScripts
// when building a TxInfo for guard-script evaluation) is both necessary and
// sufficient to keep a genuine RedeemerTagGuarding entry from tripping the
// generic redeemer-purpose builder's fail-closed check.
//
// Without the wrapper, the shared script-context code can't build a
// ScriptPurpose for a guarding redeemer (it's handled separately, outside
// the generic purpose builder) and now correctly rejects it with
// UnmatchedRedeemerError. With the wrapper in place, the guarding redeemer
// is filtered out before reaching the purpose builder, so TxInfo
// construction succeeds, matching how validateGuardingPlutusScripts already
// calls it in production for the non-guarding path.
func TestNewTxInfoFromTransactionGuardingRedeemer(t *testing.T) {
	guardScript := common.PlutusV4Script{0x41, 0x00}
	guardCred := testGuardScriptCredential(guardScript)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guardCred},
			},
		},
		WitnessSet: DijkstraTransactionWitnessSet{
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					{Tag: common.RedeemerTagGuarding, Index: 0}: {
						ExUnits: common.ExUnits{Steps: 1, Memory: 1},
					},
				},
			},
		},
		TxIsValid: true,
	}
	ls := mockledger.NewLedgerStateBuilder().Build()

	// A script-hash guard makes the V1 to V3 feature check fail first, so both
	// subtests bypass that check to isolate the redeemer handling.
	t.Run("unwrapped fails closed", func(t *testing.T) {
		unwrapped := v1v3CheckSkipped{Transaction: tx}
		_, err := script.NewTxInfoV1FromTransaction(
			ls, unwrapped, nil, true, common.ProtocolVersionDijkstra,
		)
		var unmatchedErr script.UnmatchedRedeemerError
		require.ErrorAs(t, err, &unmatchedErr)

		_, err = script.NewTxInfoV2FromTransaction(
			ls, unwrapped, nil, true, common.ProtocolVersionDijkstra,
		)
		require.ErrorAs(t, err, &unmatchedErr)

		_, err = script.NewTxInfoV3FromTransaction(
			ls,
			unwrapped,
			nil,
			common.ProtocolVersionDijkstra,
		)
		require.ErrorAs(t, err, &unmatchedErr)
	})

	t.Run("wrapped succeeds", func(t *testing.T) {
		wrapped := plutusV4BaseTransaction{
			transactionWithoutGuardingRedeemers{Transaction: tx},
		}

		_, err := script.NewTxInfoV1FromTransaction(
			ls, wrapped, nil, true, common.ProtocolVersionDijkstra,
		)
		require.NoError(t, err)

		_, err = script.NewTxInfoV2FromTransaction(
			ls, wrapped, nil, true, common.ProtocolVersionDijkstra,
		)
		require.NoError(t, err)

		_, err = script.NewTxInfoV3FromTransaction(
			ls,
			wrapped,
			nil,
			common.ProtocolVersionDijkstra,
		)
		require.NoError(t, err)
	})
}

func txWithRefScripts(sizes ...int) *DijkstraTransaction {
	outputs := make([]DijkstraTransactionOutput, len(sizes))
	for i, size := range sizes {
		script := make(common.PlutusV4Script, size)
		outputs[i] = DijkstraTransactionOutput{
			Output: babbage.BabbageTransactionOutput{
				TxOutScriptRef: &common.ScriptRef{
					Script: script,
				},
			},
		}
	}
	return &DijkstraTransaction{
		Body: DijkstraTransactionBody{TxOutputs: outputs},
	}
}

func dijkstraRefScriptInput(
	t *testing.T,
	hashByte byte,
	index int,
	scriptSize int,
) (shelley.ShelleyTransactionInput, common.Utxo) {
	t.Helper()
	input := shelley.MustNewShelleyTransactionInput(
		strings.Repeat(fmt.Sprintf("%02x", hashByte), 32),
		index,
	)
	output := &babbage.BabbageTransactionOutput{
		TxOutScriptRef: &common.ScriptRef{
			Script: make(common.PlutusV4Script, scriptSize),
		},
	}
	return input, common.Utxo{Id: input, Output: output}
}

func dijkstraRefScriptLedgerState(
	t *testing.T,
	utxos ...common.Utxo,
) common.LedgerState {
	t.Helper()
	byInput := make(map[string]common.Utxo, len(utxos))
	for _, utxo := range utxos {
		byInput[utxo.Id.String()] = utxo
	}
	return mockledger.NewLedgerStateBuilder().
		WithUtxoById(func(input common.TransactionInput) (common.Utxo, error) {
			utxo, ok := byInput[input.String()]
			if !ok {
				return common.Utxo{}, fmt.Errorf("utxo not found: %s", input)
			}
			return utxo, nil
		}).
		Build()
}

func blockWithRefScripts(txScriptSizes ...[]int) *DijkstraBlock {
	txs := make([]DijkstraTransaction, len(txScriptSizes))
	for i, sizes := range txScriptSizes {
		txs[i] = *txWithRefScripts(sizes...)
	}
	return &DijkstraBlock{
		BlockBody: DijkstraBlockBody{Transactions: txs},
	}
}

func dijkstraTxWithReferenceInputs(
	inputs ...shelley.ShelleyTransactionInput,
) *DijkstraTransaction {
	return &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxReferenceInputs: cbor.NewSetType(inputs, false),
		},
		TxIsValid: true,
	}
}

func dijkstraBlockWithTransactions(
	txs ...*DijkstraTransaction,
) *DijkstraBlock {
	transactions := make([]DijkstraTransaction, len(txs))
	for idx, tx := range txs {
		transactions[idx] = *tx
	}
	return &DijkstraBlock{
		BlockBody: DijkstraBlockBody{Transactions: transactions},
	}
}

// Verifies a transaction with reference scripts below the per-tx limit passes.
func TestUtxoValidateRefScriptSizePerTxBelowLimit(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 100)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerTx: 200}
	err := UtxoValidateRefScriptSizePerTx(
		dijkstraTxWithReferenceInputs(input),
		0,
		dijkstraRefScriptLedgerState(t, utxo),
		pp,
	)
	require.NoError(t, err)
}

// Verifies a transaction with reference scripts exactly at the per-tx limit passes.
func TestUtxoValidateRefScriptSizePerTxAtLimit(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 100)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerTx: 100}
	err := UtxoValidateRefScriptSizePerTx(
		dijkstraTxWithReferenceInputs(input),
		0,
		dijkstraRefScriptLedgerState(t, utxo),
		pp,
	)
	require.NoError(t, err)
}

// Verifies a transaction exceeding the per-tx reference-script limit fails.
func TestUtxoValidateRefScriptSizePerTxExceedsLimit(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 101)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxReferenceInputs: cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{input},
				false,
			),
		},
		TxIsValid: true,
	}
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerTx: 100}
	err := UtxoValidateRefScriptSizePerTx(
		tx,
		0,
		dijkstraRefScriptLedgerState(t, utxo),
		pp,
	)
	require.ErrorAs(t, err, &common.RefScriptSizePerTxTooLargeError{})
}

// Verifies publishing a reference script does not consume the per-tx limit.
func TestUtxoValidateRefScriptSizePerTxPublishingOnly(t *testing.T) {
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerTx: 100}
	err := UtxoValidateRefScriptSizePerTx(
		txWithRefScripts(101),
		0,
		dijkstraRefScriptLedgerState(t),
		pp,
	)
	require.NoError(t, err)
}

// Verifies a zero per-tx reference-script limit permits no consumed scripts.
func TestUtxoValidateRefScriptSizePerTxZeroLimit(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 1)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerTx: 0}
	err := UtxoValidateRefScriptSizePerTx(
		dijkstraTxWithReferenceInputs(input),
		0,
		dijkstraRefScriptLedgerState(t, utxo),
		pp,
	)
	require.ErrorAs(t, err, &common.RefScriptSizePerTxTooLargeError{})
}

// Verifies Conway protocol params use Conway's static per-tx limit.
func TestUtxoValidateRefScriptSizePerTxConwayParams(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(
		t,
		0x01,
		0,
		int(conway.MaxRefScriptSizePerTx+1),
	)
	pp := &conway.ConwayProtocolParameters{}
	err := UtxoValidateRefScriptSizePerTx(
		dijkstraTxWithReferenceInputs(input),
		0,
		dijkstraRefScriptLedgerState(t, utxo),
		pp,
	)
	require.ErrorAs(t, err, &common.RefScriptSizePerTxTooLargeError{})
}

func TestUtxoValidateRefScriptSizePerTxOverlappingInputCountedOnce(
	t *testing.T,
) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 100)
	tx := dijkstraTxWithReferenceInputs(input)
	tx.Body.TxInputs = conway.NewConwayTransactionInputSet(
		[]shelley.ShelleyTransactionInput{input},
	)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerTx: 100}
	err := UtxoValidateRefScriptSizePerTx(
		tx,
		0,
		dijkstraRefScriptLedgerState(t, utxo),
		pp,
	)
	require.NoError(t, err)
}

func TestUtxoValidateRefScriptSizePerTxDistinctIdenticalScriptsCountedTwice(
	t *testing.T,
) {
	inputA, utxoA := dijkstraRefScriptInput(t, 0x01, 0, 60)
	inputB, utxoB := dijkstraRefScriptInput(t, 0x02, 0, 60)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerTx: 100}
	err := UtxoValidateRefScriptSizePerTx(
		dijkstraTxWithReferenceInputs(inputA, inputB),
		0,
		dijkstraRefScriptLedgerState(t, utxoA, utxoB),
		pp,
	)
	require.ErrorAs(t, err, &common.RefScriptSizePerTxTooLargeError{})
}

func TestUtxoValidateRefScriptSizePerTxIncludesSubTransactions(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 101)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxSubTransactions: cbor.NewSetType(
				[]DijkstraSubTransaction{
					{
						Body: DijkstraSubTransactionBody{
							TxReferenceInputs: cbor.NewSetType(
								[]shelley.ShelleyTransactionInput{input},
								false,
							),
						},
					},
				},
				false,
			),
		},
		TxIsValid: true,
	}
	err := UtxoValidateRefScriptSizePerTx(
		tx,
		0,
		dijkstraRefScriptLedgerState(t, utxo),
		&DijkstraProtocolParameters{MaxRefScriptSizePerTx: 100},
	)
	require.ErrorAs(t, err, &common.RefScriptSizePerTxTooLargeError{})
}

func TestInvalidTxChecksPerTxRefScriptLimitAndCountsForBlock(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 101)
	tx := dijkstraTxWithReferenceInputs(input)
	tx.TxIsValid = false
	pp := &DijkstraProtocolParameters{
		MaxRefScriptSizePerTx:    100,
		MaxRefScriptSizePerBlock: 100,
	}
	ls := dijkstraRefScriptLedgerState(t, utxo)

	t.Run("per-tx limit applies", func(t *testing.T) {
		require.ErrorAs(
			t,
			UtxoValidateRefScriptSizePerTx(tx, 0, ls, pp),
			&common.RefScriptSizePerTxTooLargeError{},
		)
	})

	t.Run("block limit still counts invalid transaction", func(t *testing.T) {
		err := ValidateRefScriptSizePerBlock(
			dijkstraBlockWithTransactions(tx),
			pp,
			ls,
		)
		require.ErrorAs(
			t,
			err,
			&common.RefScriptSizePerBlockTooLargeError{},
		)
	})
}

// Verifies a block with reference scripts below the per-block limit passes.
func TestValidateRefScriptSizePerBlockBelowLimit(t *testing.T) {
	inputA, utxoA := dijkstraRefScriptInput(t, 0x01, 0, 100)
	inputB, utxoB := dijkstraRefScriptInput(t, 0x02, 0, 100)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 300}
	err := ValidateRefScriptSizePerBlock(
		dijkstraBlockWithTransactions(
			dijkstraTxWithReferenceInputs(inputA),
			dijkstraTxWithReferenceInputs(inputB),
		),
		pp,
		dijkstraRefScriptLedgerState(t, utxoA, utxoB),
	)
	require.NoError(t, err)
}

// Verifies Conway protocol params do not fail Dijkstra per-block validation.
func TestValidateRefScriptSizePerBlockConwayParams(t *testing.T) {
	pp := &conway.ConwayProtocolParameters{}
	err := ValidateRefScriptSizePerBlock(
		blockWithRefScripts([]int{99999}, []int{99999}),
		pp,
	)
	require.NoError(t, err)
}

func TestValidateRefScriptSizePerBlockPublishingOnly(t *testing.T) {
	err := ValidateRefScriptSizePerBlock(
		blockWithRefScripts([]int{101}),
		&DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 100},
	)
	require.NoError(t, err)
}

// Verifies a block with reference scripts exactly at the per-block limit passes.
func TestValidateRefScriptSizePerBlockAtLimit(t *testing.T) {
	inputA, utxoA := dijkstraRefScriptInput(t, 0x01, 0, 100)
	inputB, utxoB := dijkstraRefScriptInput(t, 0x02, 0, 100)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 200}
	err := ValidateRefScriptSizePerBlock(
		dijkstraBlockWithTransactions(
			dijkstraTxWithReferenceInputs(inputA),
			dijkstraTxWithReferenceInputs(inputB),
		),
		pp,
		dijkstraRefScriptLedgerState(t, utxoA, utxoB),
	)
	require.NoError(t, err)
}

// Verifies a block exceeding the per-block reference-script limit fails.
func TestValidateRefScriptSizePerBlockExceedsLimit(t *testing.T) {
	inputA, utxoA := dijkstraRefScriptInput(t, 0x01, 0, 101)
	inputB, utxoB := dijkstraRefScriptInput(t, 0x02, 0, 100)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 200}
	err := ValidateRefScriptSizePerBlock(
		dijkstraBlockWithTransactions(
			dijkstraTxWithReferenceInputs(inputA),
			dijkstraTxWithReferenceInputs(inputB),
		),
		pp,
		dijkstraRefScriptLedgerState(t, utxoA, utxoB),
	)
	require.ErrorAs(t, err, &common.RefScriptSizePerBlockTooLargeError{})
}

// Verifies a zero per-block reference-script limit permits no consumed scripts.
func TestValidateRefScriptSizePerBlockZeroLimit(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 1)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 0}
	err := ValidateRefScriptSizePerBlock(
		dijkstraBlockWithTransactions(dijkstraTxWithReferenceInputs(input)),
		pp,
		dijkstraRefScriptLedgerState(t, utxo),
	)
	require.ErrorAs(t, err, &common.RefScriptSizePerBlockTooLargeError{})
}

func dijkstraTxWithSubTransactionReferenceInputs(
	topInputs []shelley.ShelleyTransactionInput,
	subInputs ...shelley.ShelleyTransactionInput,
) *DijkstraTransaction {
	tx := dijkstraTxWithReferenceInputs(topInputs...)
	tx.Body.TxSubTransactions = cbor.NewSetType(
		[]DijkstraSubTransaction{
			{
				Body: DijkstraSubTransactionBody{
					TxReferenceInputs: cbor.NewSetType(subInputs, false),
				},
			},
		},
		false,
	)
	return tx
}

// The per-block rule measures top-level transactions only; sub-transaction
// reference scripts do not count toward it.
func TestValidateRefScriptSizePerBlockIgnoresSubTransactions(t *testing.T) {
	t.Parallel()
	top, topUtxo := dijkstraRefScriptInput(t, 0x01, 0, 100)
	sub, subUtxo := dijkstraRefScriptInput(t, 0x02, 0, 100)
	ls := dijkstraRefScriptLedgerState(t, topUtxo, subUtxo)
	pp := &DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 150}

	t.Run("top level and sub-transaction", func(t *testing.T) {
		t.Parallel()
		tx := dijkstraTxWithSubTransactionReferenceInputs(
			[]shelley.ShelleyTransactionInput{top},
			sub,
		)
		require.NoError(
			t,
			ValidateRefScriptSizePerBlock(
				dijkstraBlockWithTransactions(tx),
				pp,
				ls,
			),
		)
	})
	t.Run("sub-transaction only", func(t *testing.T) {
		t.Parallel()
		tx := dijkstraTxWithSubTransactionReferenceInputs(nil, sub, sub)
		require.NoError(
			t,
			ValidateRefScriptSizePerBlock(
				dijkstraBlockWithTransactions(tx),
				&DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 99},
				ls,
			),
		)
	})
	t.Run("top level over limit still rejected", func(t *testing.T) {
		t.Parallel()
		tx := dijkstraTxWithSubTransactionReferenceInputs(
			[]shelley.ShelleyTransactionInput{top},
			sub,
		)
		err := ValidateRefScriptSizePerBlock(
			dijkstraBlockWithTransactions(tx),
			&DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 99},
			ls,
		)
		require.ErrorAs(t, err, &common.RefScriptSizePerBlockTooLargeError{})
	})
	t.Run("top level exactly at limit accepted", func(t *testing.T) {
		t.Parallel()
		tx := dijkstraTxWithSubTransactionReferenceInputs(
			[]shelley.ShelleyTransactionInput{top},
			sub,
		)
		require.NoError(
			t,
			ValidateRefScriptSizePerBlock(
				dijkstraBlockWithTransactions(tx),
				&DijkstraProtocolParameters{MaxRefScriptSizePerBlock: 100},
				ls,
			),
		)
	})
}

// From protocol version 11 the per-block rule resolves each transaction
// against the starting UTxO plus the top-level outputs (or collateral return)
// of earlier transactions. Outputs created by an earlier transaction's
// sub-transactions are not added, so a later reference to one contributes
// nothing to the block total.
func TestValidateRefScriptSizePerBlockAccumulatesTopLevelOutputsOnly(
	t *testing.T,
) {
	t.Parallel()
	pp := func(limit uint32) *DijkstraProtocolParameters {
		ret := &DijkstraProtocolParameters{MaxRefScriptSizePerBlock: limit}
		ret.ProtocolVersion.Major = common.ProtocolVersionDijkstra
		return ret
	}
	refScriptOutput := DijkstraTransactionOutput{
		Output: babbage.BabbageTransactionOutput{
			TxOutScriptRef: &common.ScriptRef{
				Script: make(common.PlutusV4Script, 100),
			},
		},
	}
	producer := func(topLevel bool) *DijkstraTransaction {
		tx := &DijkstraTransaction{TxIsValid: true}
		tx.Body.SetCbor([]byte{0xa1, 0x02, 0x01})
		subTx := DijkstraSubTransaction{}
		subTx.Body.SetCbor([]byte{0xa1, 0x02, 0x02})
		if topLevel {
			tx.Body.TxOutputs = []DijkstraTransactionOutput{refScriptOutput}
		} else {
			subTx.Body.TxOutputs = []DijkstraTransactionOutput{
				refScriptOutput,
			}
		}
		tx.Body.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{subTx},
			false,
		)
		return tx
	}
	ls := dijkstraRefScriptLedgerState(t)

	t.Run("sub-transaction output", func(t *testing.T) {
		t.Parallel()
		first := producer(false)
		subTxs := first.Body.TxSubTransactions.Items()
		require.Len(t, subTxs, 1)
		output := shelley.ShelleyTransactionInput{
			TxId:        subTxs[0].Body.Id(),
			OutputIndex: 0,
		}
		require.NotEqual(t, first.Hash(), output.TxId)
		require.NoError(
			t,
			ValidateRefScriptSizePerBlock(
				dijkstraBlockWithTransactions(
					first,
					dijkstraTxWithReferenceInputs(output),
				),
				pp(99),
				ls,
			),
		)
	})
	t.Run("top-level output", func(t *testing.T) {
		t.Parallel()
		first := producer(true)
		output := shelley.ShelleyTransactionInput{
			TxId:        first.Hash(),
			OutputIndex: 0,
		}
		err := ValidateRefScriptSizePerBlock(
			dijkstraBlockWithTransactions(
				first,
				dijkstraTxWithReferenceInputs(output),
			),
			pp(99),
			ls,
		)
		require.ErrorAs(t, err, &common.RefScriptSizePerBlockTooLargeError{})
		require.NoError(
			t,
			ValidateRefScriptSizePerBlock(
				dijkstraBlockWithTransactions(
					first,
					dijkstraTxWithReferenceInputs(output),
				),
				pp(100),
				ls,
			),
		)
	})
}

func TestDijkstraRefScriptFeeUsesConsumedScriptSet(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 150)
	tx := dijkstraTxWithReferenceInputs(input)
	tx.SetCbor([]byte{0x83, 0xa0, 0xa0, 0xf6})
	pp := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			MinFeeRefScriptCostPerByte: &cbor.Rat{Rat: big.NewRat(1, 1)},
		},
		MaxRefScriptSizePerTx:   150,
		RefScriptCostStride:     100,
		RefScriptCostMultiplier: &cbor.Rat{Rat: big.NewRat(2, 1)},
	}
	ls := dijkstraRefScriptLedgerState(t, utxo)
	minFee, err := MinFeeTxWithUtxo(tx, pp, ls)
	require.NoError(t, err)
	require.Equal(t, uint64(200), minFee)

	tx.Body.TxFee = minFee - 1
	err = UtxoValidateFeeTooSmallUtxo(tx, 0, ls, pp)
	require.ErrorAs(t, err, &shelley.FeeTooSmallUtxoError{})
	require.NoError(t, UtxoValidateRefScriptSizePerTx(tx, 0, ls, pp))

	publishingTx := txWithRefScripts(150)
	publishingTx.SetCbor([]byte{0x83, 0xa0, 0xa0, 0xf6})
	publishingFee, err := MinFeeTxWithUtxo(
		publishingTx,
		pp,
		dijkstraRefScriptLedgerState(t),
	)
	require.NoError(t, err)
	require.Zero(t, publishingFee)
}

func TestDijkstraRefScriptFeeExcludesSubTransactions(t *testing.T) {
	t.Parallel()
	input, utxo := dijkstraRefScriptInput(t, 0x01, 0, 101)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxSubTransactions: cbor.NewSetType(
				[]DijkstraSubTransaction{
					{
						Body: DijkstraSubTransactionBody{
							TxReferenceInputs: cbor.NewSetType(
								[]shelley.ShelleyTransactionInput{input},
								false,
							),
						},
					},
				},
				false,
			),
		},
		TxIsValid: true,
	}
	tx.SetCbor([]byte{0x83, 0xa0, 0xa0, 0xf6})
	pp := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			MinFeeRefScriptCostPerByte: &cbor.Rat{Rat: big.NewRat(1, 1)},
		},
		MaxRefScriptSizePerTx:   100,
		RefScriptCostStride:     100,
		RefScriptCostMultiplier: &cbor.Rat{Rat: big.NewRat(2, 1)},
	}
	ls := dijkstraRefScriptLedgerState(t, utxo)

	forms := []struct {
		name string
		wrap func(*DijkstraTransaction) common.Transaction
	}{
		{
			"pointer",
			func(tx *DijkstraTransaction) common.Transaction { return tx },
		},
		{
			"value",
			func(tx *DijkstraTransaction) common.Transaction { return *tx },
		},
		{"wrapped", func(tx *DijkstraTransaction) common.Transaction {
			return struct{ *DijkstraTransaction }{tx}
		}},
	}
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			t.Parallel()
			params := *pp
			params.MinFeeB = 3
			candidate := *tx
			candidate.Body.TxFee = 3
			minFee, err := MinFeeTxWithUtxo(form.wrap(&candidate), &params, ls)
			require.NoError(t, err)
			require.Equal(t, uint64(3), minFee)
			require.NoError(
				t,
				UtxoValidateFeeTooSmallUtxo(
					form.wrap(&candidate),
					0,
					ls,
					&params,
				),
			)
			candidate.Body.TxFee--
			require.ErrorAs(
				t,
				UtxoValidateFeeTooSmallUtxo(
					form.wrap(&candidate),
					0,
					ls,
					&params,
				),
				&shelley.FeeTooSmallUtxoError{},
			)

			candidate.Body.TxReferenceInputs = cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{input}, false,
			)
			minFee, err = MinFeeTxWithUtxo(form.wrap(&candidate), &params, ls)
			require.NoError(t, err)
			require.Equal(t, uint64(105), minFee)
			candidate.Body.TxFee = minFee - 1
			require.ErrorAs(
				t,
				UtxoValidateFeeTooSmallUtxo(
					form.wrap(&candidate),
					0,
					ls,
					&params,
				),
				&shelley.FeeTooSmallUtxoError{},
			)
			candidate.Body.TxFee = minFee
			require.NoError(
				t,
				UtxoValidateFeeTooSmallUtxo(
					form.wrap(&candidate),
					0,
					ls,
					&params,
				),
			)
		})
	}

	t.Run("per-tx limit uses batch reference scripts", func(t *testing.T) {
		err := UtxoValidateRefScriptSizePerTx(tx, 0, ls, pp)
		require.ErrorAs(t, err, &common.RefScriptSizePerTxTooLargeError{})
	})
}

func TestDijkstraRefScriptFeeUsesConwayDefaults(t *testing.T) {
	input, utxo := dijkstraRefScriptInput(
		t,
		0x01,
		0,
		int(conway.RefScriptCostStride*2),
	)
	tx := dijkstraTxWithReferenceInputs(input)
	tx.SetCbor([]byte{0x83, 0xa0, 0xa0, 0xf6})
	conwayPparams := conway.ConwayProtocolParameters{
		MinFeeRefScriptCostPerByte: &cbor.Rat{Rat: big.NewRat(1, 1)},
	}
	tests := []struct {
		name string
		pp   common.ProtocolParameters
	}{
		{
			name: "Dijkstra parameters",
			pp: &DijkstraProtocolParameters{
				ConwayProtocolParameters: conwayPparams,
			},
		},
		{
			name: "Conway parameters",
			pp:   &conwayPparams,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			minFee, err := MinFeeTxWithUtxo(
				tx,
				tc.pp,
				dijkstraRefScriptLedgerState(t, utxo),
			)
			require.NoError(t, err)
			require.Equal(t, uint64(56_320), minFee)
		})
	}
}

// See TestUtxoValidateInsufficientCollateralRoundsUp in ledger/alonzo:
// Dijkstra inherits the Alonzo collateral balance rule unchanged.
func TestUtxoValidateInsufficientCollateralRoundsUp(t *testing.T) {
	t.Parallel()
	testInputTxId := "d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22"
	testProtocolParams := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			CollateralPercentage: 150,
		},
	}
	validate := func(t *testing.T, fee, collateral uint64) error {
		t.Helper()
		tx := &DijkstraTransaction{
			Body: DijkstraTransactionBody{
				TxFee: fee,
				TxCollateral: cbor.NewSetType(
					[]shelley.ShelleyTransactionInput{
						shelley.MustNewShelleyTransactionInput(
							testInputTxId,
							0,
						),
					},
					false,
				),
			},
			WitnessSet: DijkstraTransactionWitnessSet{
				WsRedeemers: DijkstraRedeemers{
					Redeemers: map[common.RedeemerKey]common.RedeemerValue{
						{}: {},
					},
				},
			},
		}
		ls := mockledger.NewLedgerStateBuilder().WithUtxos(
			[]common.Utxo{
				{
					Id: shelley.MustNewShelleyTransactionInput(
						testInputTxId,
						0,
					),
					Output: shelley.ShelleyTransactionOutput{
						OutputAmount: collateral,
					},
				},
			},
		).Build()
		return UtxoValidateInsufficientCollateral(
			tx,
			0,
			ls,
			testProtocolParams,
		)
	}
	t.Run("one lovelace short of the ceiling", func(t *testing.T) {
		t.Parallel()
		err := validate(t, 101, 151)
		var collateralErr alonzo.InsufficientCollateralError
		require.ErrorAs(t, err, &collateralErr)
		require.Equal(t, uint64(152), collateralErr.Required)
		require.Equal(t, uint64(151), collateralErr.Provided)
	})
	t.Run("exactly the ceiling", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, validate(t, 101, 152))
	})
	t.Run("exact multiple of 100 is not rounded up", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, validate(t, 100, 150))
	})
}

// See TestBabbageMinCoinTxOutOverflow: Dijkstra carries the same uint64
// multiply.
func TestDijkstraMinCoinTxOutOverflow(t *testing.T) {
	t.Parallel()
	txOut := DijkstraTransactionOutput{}
	_, err := MinCoinTxOut(
		txOut,
		&DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{
				AdaPerUtxoByte: math.MaxUint64,
			},
		},
	)
	require.ErrorContains(t, err, "overflow")

	minCoin, err := MinCoinTxOut(
		txOut,
		&DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{
				AdaPerUtxoByte: 4310,
			},
		},
	)
	require.NoError(t, err)
	require.Positive(t, minCoin)
}

// The guard must sit exactly at the uint64 boundary: the largest product that
// still fits is a valid requirement and has to be returned exactly, while the
// next one up has to be rejected rather than wrapped to a small requirement.
func TestDijkstraMinCoinTxOutBoundary(t *testing.T) {
	t.Parallel()
	txOut := DijkstraTransactionOutput{}
	entrySize, err := MinCoinTxOut(
		txOut,
		&DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{
				AdaPerUtxoByte: 1,
			},
		},
	)
	require.NoError(t, err)
	require.Positive(t, entrySize)
	largest := uint64(math.MaxUint64) / entrySize
	minCoin, err := MinCoinTxOut(
		txOut,
		&DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{
				AdaPerUtxoByte: largest,
			},
		},
	)
	require.NoError(t, err)
	require.Equal(t, largest*entrySize, minCoin)
	_, err = MinCoinTxOut(
		txOut,
		&DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{
				AdaPerUtxoByte: largest + 1,
			},
		},
	)
	require.ErrorContains(t, err, "overflow")
}

func TestMinFeeIncludesDeclaredExecutionUnitsAcrossBatch(t *testing.T) {
	prices := common.ExUnitPrice{
		MemPrice:  &cbor.Rat{Rat: big.NewRat(1, 2)},
		StepPrice: &cbor.Rat{Rat: big.NewRat(1, 4)},
	}
	key := common.RedeemerKey{Tag: common.RedeemerTagSpend}
	tx := &DijkstraTransaction{
		WitnessSet: DijkstraTransactionWitnessSet{
			WsRedeemers: DijkstraRedeemers{
				Redeemers: map[common.RedeemerKey]common.RedeemerValue{
					key: {ExUnits: common.ExUnits{Memory: 2}},
				},
			},
		},
		Body: DijkstraTransactionBody{
			TxSubTransactions: cbor.NewSetType([]DijkstraSubTransaction{{
				WitnessSet: DijkstraTransactionWitnessSet{
					WsRedeemers: DijkstraRedeemers{
						Redeemers: map[common.RedeemerKey]common.RedeemerValue{
							key: {ExUnits: common.ExUnits{Memory: 1}},
						},
					},
				},
			}}, false),
		},
		TxIsValid: true,
	}
	tx.SetCbor([]byte{0x84, 0xa0, 0xa0, 0xf5, 0xf6})
	pp := &DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			MinFeeA:        2,
			MinFeeB:        3,
			ExecutionCosts: prices,
		},
	}
	txSize, err := common.TxSizeForFee(tx)
	require.NoError(t, err)
	baseFee, err := common.CalculateMinFee(txSize, pp.MinFeeA, pp.MinFeeB)
	require.NoError(t, err)
	minFee, err := MinFeeTx(tx, pp)
	require.NoError(t, err)
	require.Equal(t, baseFee+2, minFee)

	state := mockledger.NewLedgerStateBuilder().Build()
	tx.Body.TxFee = baseFee
	require.ErrorAs(
		t,
		UtxoValidateFeeTooSmallUtxo(tx, 0, state, pp),
		&shelley.FeeTooSmallUtxoError{},
	)
	tx.Body.TxFee = minFee
	require.NoError(t, UtxoValidateFeeTooSmallUtxo(tx, 0, state, pp))

	tx.WitnessSet = DijkstraTransactionWitnessSet{}
	tx.Body.TxSubTransactions = cbor.SetType[DijkstraSubTransaction]{}
	noRedeemerFee, err := MinFeeTx(tx, pp)
	require.NoError(t, err)
	require.Equal(t, baseFee, noRedeemerFee)
}

// v1v3CheckSkipped leaves the transaction untouched but skips the Plutus V1 to
// V3 feature check.
type v1v3CheckSkipped struct {
	common.Transaction
}

func (v1v3CheckSkipped) CheckPlutusV1V3Features() error {
	return nil
}
