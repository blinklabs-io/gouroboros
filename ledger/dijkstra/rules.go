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
	"bytes"
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"math/big"
	"reflect"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/leios"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
)

const minUtxoOverheadBytes = 160

var utxoValidationRuleDescriptors = []common.UtxoValidationRuleDescriptor{
	// BadInputs runs first. cardano-ledger accumulates every failure, so a
	// missing input always yields BadInputsUTxO; this list stops at the first
	// failure, and the rules below resolve collateral and reference inputs
	// and would otherwise report the same missing input in their own terms.
	{
		Id:        common.UtxoValidationRuleBadInputs,
		Validator: UtxoValidateBadInputsUtxo,
	},
	{
		Id:        common.UtxoValidationRuleCurrentTreasuryValue,
		Validator: common.UtxoValidateCurrentTreasuryValueAnyPhase,
	},
	{
		Id:        common.UtxoValidationRuleMetadata,
		Validator: UtxoValidateMetadata,
	},
	{
		Id:        common.UtxoValidationRuleProposalProcedures,
		Validator: UtxoValidateProposalProcedures,
	},
	{
		Id:        common.UtxoValidationRuleGovActionWellFormedness,
		Validator: UtxoValidateGovActionWellFormedness,
	},
	{
		Id:        common.UtxoValidationRuleHardForkCanFollow,
		Validator: UtxoValidateHardForkCanFollow,
	},
	{
		Id:        common.UtxoValidationRuleProposalAncestry,
		Validator: UtxoValidateProposalAncestry,
	},
	{
		Id:        common.UtxoValidationRuleProposalDeposit,
		Validator: UtxoValidateProposalDeposit,
	},
	{
		Id:        common.UtxoValidationRuleProposalNetworkIds,
		Validator: UtxoValidateProposalNetworkIds,
	},
	{
		Id:        common.UtxoValidationRuleProposalReturnAccounts,
		Validator: UtxoValidateProposalReturnAccounts,
	},
	{
		Id:        common.UtxoValidationRuleEmptyTreasuryWithdrawals,
		Validator: UtxoValidateEmptyTreasuryWithdrawals,
	},
	{
		Id:        common.UtxoValidationRuleBootstrapAllowedGovActions,
		Validator: UtxoValidateBootstrapAllowedGovActions,
	},
	{
		Id:        common.UtxoValidationRuleProposalReturnAddressShape,
		Validator: UtxoValidateProposalReturnAddressShape,
	},
	{
		Id:        common.UtxoValidationRuleIsValidFlag,
		Validator: UtxoValidateIsValidFlag,
	},
	{
		Id:        common.UtxoValidationRuleRequiredVKeyWitnesses,
		Validator: UtxoValidateRequiredVKeyWitnesses,
	},
	{
		Id:        common.UtxoValidationRuleCollateralVKeyWitnesses,
		Validator: conway.UtxoValidateCollateralVKeyWitnesses,
	},
	{
		Id:        common.UtxoValidationRuleCollateralKeyLocked,
		Validator: common.UtxoValidateCollateralKeyLocked,
	},
	{
		Id:        common.UtxoValidationRuleRedeemerAndScriptWitnesses,
		Validator: UtxoValidateRedeemerAndScriptWitnesses,
	},
	{
		Id:        common.UtxoValidationRuleSignatures,
		Validator: UtxoValidateSignatures,
	},
	{
		Id:        common.UtxoValidationRuleCostModelsPresent,
		Validator: UtxoValidateCostModelsPresent,
	},
	{
		Id:        common.UtxoValidationRuleScriptDataHash,
		Validator: UtxoValidateScriptDataHash,
	},
	{
		Id:        common.UtxoValidationRuleInlineDatumsWithPlutusV1,
		Validator: UtxoValidateInlineDatumsWithPlutusV1,
	},
	{
		Id:        common.UtxoValidationRuleConwayFeaturesWithPlutusV1V2,
		Validator: UtxoValidateConwayFeaturesWithPlutusV1V2,
	},
	{
		Id:        common.UtxoValidationRuleOutsideValidityInterval,
		Validator: UtxoValidateOutsideValidityIntervalUtxo,
	},
	{
		Id:        common.UtxoValidationRuleOutsideForecast,
		Validator: UtxoValidateOutsideForecast,
	},
	{
		Id:        common.UtxoValidationRuleInputSetEmpty,
		Validator: UtxoValidateInputSetEmptyUtxo,
	},
	{
		Id:        common.UtxoValidationRuleNoDuplicateInputs,
		Validator: UtxoValidateNoDuplicateInputs,
	},
	{
		Id:        common.UtxoValidationRuleFeeTooSmall,
		Validator: UtxoValidateFeeTooSmallUtxo,
	},
	{
		Id:        common.UtxoValidationRuleInsufficientCollateral,
		Validator: UtxoValidateInsufficientCollateral,
	},
	{
		Id:        common.UtxoValidationRuleCollateralContainsNonAda,
		Validator: UtxoValidateCollateralContainsNonAda,
	},
	{
		Id:        common.UtxoValidationRuleCollateralEqBalance,
		Validator: conway.UtxoValidateCollateralEqBalance,
	},
	{
		Id:        common.UtxoValidationRulePtrPresentInCollateralReturn,
		Validator: UtxoValidatePtrPresentInCollateralReturn,
	},
	{
		Id:        common.UtxoValidationRuleNoCollateralInputs,
		Validator: UtxoValidateNoCollateralInputs,
	},
	{
		Id:        common.UtxoValidationRuleScriptWitnesses,
		Validator: UtxoValidateScriptWitnesses,
	},
	{
		Id:        common.UtxoValidationRuleRequiredRedeemers,
		Validator: conway.UtxoValidateRequiredRedeemers,
	},
	{
		Id:        common.UtxoValidationRuleBatchWithdrawals,
		Validator: UtxoValidateBatchWithdrawals,
	},
	{
		Id:        common.UtxoValidationRuleAccountBalanceIntervals,
		Validator: UtxoValidateAccountBalanceIntervals,
	},
	{
		Id:        common.UtxoValidationRuleTreasuryDonationScripts,
		Validator: UtxoValidateTreasuryDonationScripts,
	},
	{
		Id:        common.UtxoValidationRuleValueNotConserved,
		Validator: UtxoValidateValueNotConservedUtxo,
	},
	{
		Id:        common.UtxoValidationRuleValueNotConservedLegacyMode,
		Validator: UtxoValidateValueNotConservedLegacyModeUtxo,
	},
	{
		Id:        common.UtxoValidationRuleOutputTooSmall,
		Validator: UtxoValidateOutputTooSmallUtxo,
	},
	{
		Id:        common.UtxoValidationRuleOutputTooBig,
		Validator: UtxoValidateOutputTooBigUtxo,
	},
	{
		Id:        common.UtxoValidationRuleOutputBootAddrAttrsTooBig,
		Validator: UtxoValidateOutputBootAddrAttrsTooBig,
	},
	{
		Id:        common.UtxoValidationRuleWrongNetwork,
		Validator: UtxoValidateWrongNetwork,
	},
	{
		Id:        common.UtxoValidationRuleWrongNetworkWithdrawal,
		Validator: UtxoValidateWrongNetworkWithdrawal,
	},
	{
		Id:        common.UtxoValidationRuleTransactionNetworkId,
		Validator: UtxoValidateTransactionNetworkId,
	},
	{
		Id:        common.UtxoValidationRuleMaxTxSize,
		Validator: UtxoValidateMaxTxSizeUtxo,
	},
	{
		Id:        common.UtxoValidationRuleExUnitsTooBig,
		Validator: UtxoValidateExUnitsTooBigUtxo,
	},
	{
		Id:        common.UtxoValidationRuleTooManyCollateralInputs,
		Validator: UtxoValidateTooManyCollateralInputs,
	},
	{
		Id:        common.UtxoValidationRuleSupplementalDatums,
		Validator: UtxoValidateSupplementalDatums,
	},
	{
		Id:        common.UtxoValidationRuleExtraneousRedeemers,
		Validator: UtxoValidateExtraneousRedeemers,
	},
	{
		Id:        common.UtxoValidationRuleMalformedReferenceScripts,
		Validator: UtxoValidateMalformedReferenceScripts,
	},
	{
		Id:        common.UtxoValidationRulePlutusScripts,
		Validator: UtxoValidatePlutusScripts,
	},
	{
		Id:        common.UtxoValidationRuleNativeScripts,
		Validator: UtxoValidateNativeScripts,
	},
	{
		Id:        common.UtxoValidationRuleDelegation,
		Validator: UtxoValidateDelegation,
	},
	{
		Id:        common.UtxoValidationRuleWithdrawals,
		Validator: UtxoValidateWithdrawals,
	},
	{
		Id:        common.UtxoValidationRuleCertificateDeposits,
		Validator: UtxoValidateCertificateDeposits,
	},
	{
		Id:        common.UtxoValidationRuleCommitteeCertificates,
		Validator: UtxoValidateCommitteeCertificates,
	},
	{
		Id:        common.UtxoValidationRuleUnknownVoters,
		Validator: UtxoValidateUnknownVoters,
	},
	{
		Id:        common.UtxoValidationRuleUnknownGovActionIds,
		Validator: UtxoValidateUnknownGovActionIds,
	},
	{
		Id:        common.UtxoValidationRuleVotingOnExpiredGovAction,
		Validator: UtxoValidateVotingOnExpiredGovAction,
	},
	{
		Id:        common.UtxoValidationRuleBootstrapVotingRestrictions,
		Validator: UtxoValidateBootstrapVotingRestrictions,
	},
	{
		Id:        common.UtxoValidationRuleStakePoolVotingRestrictions,
		Validator: UtxoValidateStakePoolVotingRestrictions,
	},
	{
		Id:        common.UtxoValidationRuleCCVotingRestrictions,
		Validator: UtxoValidateCCVotingRestrictions,
	},
	{
		Id:        common.UtxoValidationRuleUnelectedCommitteeVoters,
		Validator: UtxoValidateUnelectedCommitteeVoters,
	},
	{
		Id:        common.UtxoValidationRuleRefScriptSizePerTx,
		Validator: UtxoValidateRefScriptSizePerTx,
	},
	{
		Id:        common.UtxoValidationRulePoolCertificates,
		Validator: UtxoValidatePoolCertificates,
	},
}

// UtxoValidationRuleDescriptors returns the authoritative ordered rule
// descriptors. The returned slice is a defensive copy and may be modified by
// callers without changing package state.
func UtxoValidationRuleDescriptors() []common.UtxoValidationRuleDescriptor {
	return append(
		[]common.UtxoValidationRuleDescriptor(nil),
		utxoValidationRuleDescriptors...,
	)
}

type dijkstraUtxoValidationPhase uint8

const (
	dijkstraUtxoValidationAlways dijkstraUtxoValidationPhase = iota
	dijkstraUtxoValidationPhase2Valid
)

// Rule phases follow the Dijkstra LEDGER / SUBLEDGER transitions. Keep this
// classification explicit by rule ID so adding a descriptor without choosing
// a phase fails initialization and the classification test.
var dijkstraUtxoValidationRulePhases = map[common.UtxoValidationRuleId]dijkstraUtxoValidationPhase{
	common.UtxoValidationRuleCurrentTreasuryValue:         dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleMetadata:                     dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleProposalProcedures:           dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleGovActionWellFormedness:      dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleHardForkCanFollow:            dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleProposalAncestry:             dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleProposalDeposit:              dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleProposalNetworkIds:           dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleProposalReturnAccounts:       dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleProposalReturnAddressShape:   dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleEmptyTreasuryWithdrawals:     dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleBootstrapAllowedGovActions:   dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleIsValidFlag:                  dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleRequiredVKeyWitnesses:        dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleCollateralVKeyWitnesses:      dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleCollateralKeyLocked:          dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleRedeemerAndScriptWitnesses:   dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleSignatures:                   dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleCostModelsPresent:            dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleScriptDataHash:               dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleInlineDatumsWithPlutusV1:     dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleConwayFeaturesWithPlutusV1V2: dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleOutsideValidityInterval:      dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleOutsideForecast:              dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleInputSetEmpty:                dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleNoDuplicateInputs:            dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleFeeTooSmall:                  dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleInsufficientCollateral:       dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleCollateralContainsNonAda:     dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleCollateralEqBalance:          dijkstraUtxoValidationAlways,
	common.UtxoValidationRulePtrPresentInCollateralReturn: dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleNoCollateralInputs:           dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleBadInputs:                    dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleScriptWitnesses:              dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleRequiredRedeemers:            dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleBatchWithdrawals:             dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleAccountBalanceIntervals:      dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleTreasuryDonationScripts:      dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleValueNotConserved:            dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleValueNotConservedLegacyMode:  dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleOutputTooSmall:               dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleOutputTooBig:                 dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleOutputBootAddrAttrsTooBig:    dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleWrongNetwork:                 dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleWrongNetworkWithdrawal:       dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleTransactionNetworkId:         dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleMaxTxSize:                    dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleExUnitsTooBig:                dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleTooManyCollateralInputs:      dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleSupplementalDatums:           dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleExtraneousRedeemers:          dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleMalformedReferenceScripts:    dijkstraUtxoValidationAlways,
	common.UtxoValidationRulePlutusScripts:                dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleNativeScripts:                dijkstraUtxoValidationAlways,
	common.UtxoValidationRuleDelegation:                   dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleWithdrawals:                  dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleCertificateDeposits:          dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleCommitteeCertificates:        dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleUnknownVoters:                dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleUnknownGovActionIds:          dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleVotingOnExpiredGovAction:     dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleBootstrapVotingRestrictions:  dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleStakePoolVotingRestrictions:  dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleCCVotingRestrictions:         dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleUnelectedCommitteeVoters:     dijkstraUtxoValidationPhase2Valid,
	common.UtxoValidationRuleRefScriptSizePerTx:           dijkstraUtxoValidationAlways,
	common.UtxoValidationRulePoolCertificates:             dijkstraUtxoValidationPhase2Valid,
}

func buildDijkstraUtxoValidationRules() []common.UtxoValidationRuleFunc {
	if _, err := common.UtxoValidationRulesFromDescriptors(
		utxoValidationRuleDescriptors,
	); err != nil {
		panic(err)
	}
	rules := make(
		[]common.UtxoValidationRuleFunc,
		0,
		len(utxoValidationRuleDescriptors),
	)
	for _, descriptor := range utxoValidationRuleDescriptors {
		phase, ok := dijkstraUtxoValidationRulePhases[descriptor.Id]
		if !ok {
			panic(
				fmt.Sprintf(
					"Dijkstra validation rule %q has no phase",
					descriptor.Id,
				),
			)
		}
		switch phase {
		case dijkstraUtxoValidationAlways:
			rules = append(rules, descriptor.Validator)
		case dijkstraUtxoValidationPhase2Valid:
			group := common.Phase2ValidUtxoValidationRules(descriptor.Validator)
			rules = append(rules, common.ComposeUtxoValidationRules(group)[0])
		default:
			panic(
				fmt.Sprintf(
					"Dijkstra validation rule %q has unknown phase %d",
					descriptor.Id,
					phase,
				),
			)
		}
	}
	return rules
}

// UtxoValidationRules is initialized from the authoritative descriptors and
// explicit phase classifications. It remains mutable for compatibility;
// mutations are not reflected by UtxoValidationRuleDescriptors.
var UtxoValidationRules = buildDijkstraUtxoValidationRules()

func dijkstraPparams(
	pp common.ProtocolParameters,
) (*DijkstraProtocolParameters, error) {
	var ret DijkstraProtocolParameters
	switch p := pp.(type) {
	case *DijkstraProtocolParameters:
		if p == nil {
			return nil, errors.New("pparams are not expected type")
		}
		ret = *p
	case *conway.ConwayProtocolParameters:
		if p == nil {
			return nil, errors.New("pparams are not expected type")
		}
		ret.ConwayProtocolParameters = *p
	default:
		return nil, errors.New("pparams are not expected type")
	}
	ApplyConwayRefScriptFeeDefaults(&ret)
	return &ret, nil
}

func conwayPparams(
	pp common.ProtocolParameters,
) (*conway.ConwayProtocolParameters, error) {
	switch p := pp.(type) {
	case *DijkstraProtocolParameters:
		return &p.ConwayProtocolParameters, nil
	case *conway.ConwayProtocolParameters:
		return p, nil
	default:
		return nil, errors.New("pparams are not expected type")
	}
}

func isInDijkstraBootstrapPhase(pp common.ProtocolParameters) (bool, error) {
	conwayPp, err := conwayPparams(pp)
	if err != nil {
		return false, err
	}
	major := conwayPp.ProtocolVersion.Major
	return major >= common.ProtocolVersionConway &&
		major < common.ProtocolVersionPlomin, nil
}

type dijkstraGovernanceStateView struct {
	common.LedgerState
	actions           map[common.GovActionId]common.GovActionState
	stakeCredentials  map[dijkstraAccountKey]bool
	drepCredentials   map[dijkstraAccountKey]bool
	poolRegistrations map[common.PoolKeyHash]*common.PoolRegistrationCertificate
	committeeCold     map[dijkstraAccountKey]*common.CommitteeMember
	// committeeColdHot tracks, for a cold credential an earlier level's
	// certificates touched, the typed hot credential currently authorized
	// for it (nil if resigned). CommitteeHotCredentialMembers derives its
	// answer from this map and committeeCold on every call rather than from
	// a separate hot-keyed cache, because a hot credential may be shared by
	// more than one cold credential: GOVCERT's csCommitteeCreds is keyed by
	// cold credential, and a hot credential is a known voter whenever *any*
	// entry currently authorizes it. See conway/certs_overlay.go's
	// committeeColdHot field, which this mirrors, including why the hot
	// credential keeps its key/script tag.
	committeeColdHot map[dijkstraAccountKey]*dijkstraAccountKey
}

type dijkstraCommitteeCredentialView struct {
	common.LedgerState
	state *dijkstraGovernanceStateView
}

type dijkstraCommitteeVotingView struct {
	dijkstraCommitteeCredentialView
	votingState common.CommitteeVotingState
}

func (s dijkstraCommitteeCredentialView) CommitteeStateAvailable() (bool, error) {
	return s.state.CommitteeStateAvailable()
}

func (s dijkstraCommitteeCredentialView) CommitteeCredentialMember(
	credential common.Credential,
) (*common.CommitteeMember, error) {
	return s.state.CommitteeCredentialMember(credential)
}

func (s dijkstraCommitteeCredentialView) CommitteeHotCredentialMember(
	credential common.Credential,
) (*common.CommitteeMember, error) {
	return s.state.CommitteeHotCredentialMember(credential)
}

func (s dijkstraCommitteeCredentialView) CommitteeHotCredentialMembers(
	credential common.Credential,
) ([]*common.CommitteeMember, error) {
	return s.state.CommitteeHotCredentialMembers(credential)
}

func (s dijkstraCommitteeVotingView) CommitteeHotCredentialColdCredentials(
	hot common.Credential,
) ([]common.Credential, error) {
	return s.state.committeeHotCredentialColdCredentials(hot, s.votingState)
}

func (s dijkstraCommitteeVotingView) CommitteeCredentialIsElected(
	cold common.Credential,
) (bool, error) {
	return s.votingState.CommitteeCredentialIsElected(cold)
}

// CapabilityParentLedgerState lets first-provider capability lookups, such as
// the epoch common.PoolRegistered needs for a pool with a pending retirement,
// reach the wrapped state. The view does not implement UnwrapLedgerState
// because common.CommitteeCredentialStateFor and its siblings unwrap fully and
// would then bypass the earlier levels' committee certificates.
func (s dijkstraCommitteeCredentialView) CapabilityParentLedgerState() common.LedgerState {
	return s.LedgerState
}

func dijkstraCommitteeCredentialState(
	ls common.LedgerState,
) common.LedgerState {
	state, ok := ls.(*dijkstraGovernanceStateView)
	if !ok {
		return ls
	}
	view := dijkstraCommitteeCredentialView{LedgerState: ls, state: state}
	votingState, ok := common.CommitteeVotingStateFor(state.LedgerState)
	if !ok {
		return view
	}
	return dijkstraCommitteeVotingView{
		dijkstraCommitteeCredentialView: view,
		votingState:                     votingState,
	}
}

func (s *dijkstraGovernanceStateView) UnwrapLedgerState() common.LedgerState {
	return s.LedgerState
}

func (s *dijkstraGovernanceStateView) GovActionById(
	id common.GovActionId,
) (*common.GovActionState, error) {
	if action, ok := s.actions[id]; ok {
		return &action, nil
	}
	if s.LedgerState == nil {
		return nil, nil
	}
	return s.LedgerState.GovActionById(id)
}

func (s *dijkstraGovernanceStateView) GovActionExists(
	id common.GovActionId,
) bool {
	if _, ok := s.actions[id]; ok {
		return true
	}
	return s.LedgerState != nil && s.LedgerState.GovActionExists(id)
}

func (s *dijkstraGovernanceStateView) IsStakeCredentialRegistered(
	credential common.Credential,
) bool {
	if registered, ok := s.stakeCredentials[dijkstraAccountKeyFor(credential)]; ok {
		return registered
	}
	return s.LedgerState != nil &&
		s.LedgerState.IsStakeCredentialRegistered(credential)
}

func (s *dijkstraGovernanceStateView) DRepRegistration(
	credential common.Credential,
) (*common.DRepRegistration, error) {
	if registered, ok := s.drepCredentials[dijkstraAccountKeyFor(credential)]; ok {
		if !registered {
			return nil, nil
		}
		return &common.DRepRegistration{Credential: credential}, nil
	}
	if s.LedgerState == nil {
		return nil, nil
	}
	return s.LedgerState.DRepRegistration(credential)
}

// PoolCurrentState reports a pool an earlier level registered. A registration
// cancels any pending retirement. When the wrapped state returns no
// registration the level's certificate becomes current; otherwise the current
// parameters stay, as for a re-registration. common.PoolRegistered decides
// registration from this method, so it must see earlier levels as
// IsPoolRegistered does.
func (s *dijkstraGovernanceStateView) PoolCurrentState(
	pool common.PoolKeyHash,
) (*common.PoolRegistrationCertificate, *uint64, error) {
	var (
		reg        *common.PoolRegistrationCertificate
		retirement *uint64
		err        error
	)
	if s.LedgerState != nil {
		reg, retirement, err = s.LedgerState.PoolCurrentState(pool)
		if err != nil {
			return nil, nil, err
		}
	}
	levelReg, ok := s.poolRegistrations[pool]
	if !ok {
		return reg, retirement, nil
	}
	if reg == nil {
		return levelReg, nil, nil
	}
	return reg, nil, nil
}

func (s *dijkstraGovernanceStateView) IsPoolRegistered(
	pool common.PoolKeyHash,
) bool {
	if _, ok := s.poolRegistrations[pool]; ok {
		return true
	}
	return s.LedgerState != nil && s.LedgerState.IsPoolRegistered(pool)
}

func (s *dijkstraGovernanceStateView) committeeCredentialState() (
	common.CommitteeCredentialState,
	bool,
) {
	state, ok := common.CommitteeCredentialStateFor(s.LedgerState)
	if !ok {
		return nil, false
	}
	return state, true
}

func (s *dijkstraGovernanceStateView) CommitteeStateAvailable() (bool, error) {
	state, ok := s.committeeCredentialState()
	if !ok {
		return false, nil
	}
	return state.CommitteeStateAvailable()
}

func (s *dijkstraGovernanceStateView) CommitteeCredentialMember(
	cold common.Credential,
) (*common.CommitteeMember, error) {
	if member, tracked := s.committeeCold[dijkstraAccountKeyFor(cold)]; tracked {
		return member, nil
	}
	if state, ok := s.committeeCredentialState(); ok {
		member, err := state.CommitteeCredentialMember(cold)
		if err != nil || member != nil {
			return member, err
		}
	}
	return s.proposedCommitteeMember(cold), nil
}

// proposedCommitteeMember returns the member an earlier level's
// UpdateCommittee proposal would add for cold, or nil. GOVCERT treats such
// a credential as a potential future member, and each level's certificates
// see the proposals the levels before it left (isPotentialFutureMember in
// cardano-ledger Conway Rules/GovCert.hs; Dijkstra Rules/SubLedger.hs and
// Rules/Ledger.hs). Where several proposals add it, the latest expiry is
// reported; GOVCERT ignores it.
func (s *dijkstraGovernanceStateView) proposedCommitteeMember(
	cold common.Credential,
) *common.CommitteeMember {
	coldKey := dijkstraAccountKeyFor(cold)
	var member *common.CommitteeMember
	for _, proposal := range s.actions {
		action, ok := proposal.Action.(*common.UpdateCommitteeGovAction)
		if !ok || action == nil {
			continue
		}
		for credential, expiry := range action.CredEpochs {
			if credential == nil || dijkstraAccountKeyFor(*credential) != coldKey {
				continue
			}
			if member == nil || expiry > member.ExpiryEpoch {
				member = &common.CommitteeMember{
					ColdKey:     credential.Credential,
					ExpiryEpoch: expiry,
				}
			}
		}
	}
	return member
}

// committeeHotCredentialMembersState resolves ls's optional
// CommitteeHotCredentialMembers capability; see
// conway/certs_overlay.go's identical helper and the committeeColdHot
// field comment.
func (s *dijkstraGovernanceStateView) committeeHotCredentialMembersState() (
	common.CommitteeHotCredentialMembers,
	bool,
) {
	state, ok := common.CommitteeHotCredentialMembersFor(s.LedgerState)
	if !ok {
		return nil, false
	}
	return state, true
}

// CommitteeHotCredentialMembers resolves every cold credential currently
// authorizing hot after earlier levels' certificates: every touched cold
// credential in committeeColdHot that currently maps to hot, plus whatever
// ls itself reports for any cold credential those levels did not touch. See
// conway/certs_overlay.go's identical method and the committeeColdHot
// field comment for why a plural lookup is needed.
func (s *dijkstraGovernanceStateView) CommitteeHotCredentialMembers(
	hot common.Credential,
) ([]*common.CommitteeMember, error) {
	var members []*common.CommitteeMember
	hotKey := dijkstraAccountKeyFor(hot)
	for coldKey, curHot := range s.committeeColdHot {
		if curHot == nil || *curHot != hotKey {
			continue
		}
		if member, tracked := s.committeeCold[coldKey]; tracked &&
			member != nil {
			members = append(members, member)
		}
	}
	if plural, ok := s.committeeHotCredentialMembersState(); ok {
		lsMembers, err := plural.CommitteeHotCredentialMembers(hot)
		if err != nil {
			return nil, err
		}
		for _, member := range lsMembers {
			if member == nil || s.coldCredentialTouched(member.ColdKey) {
				continue
			}
			members = append(members, member)
		}
		return members, nil
	}
	state, ok := s.committeeCredentialState()
	if !ok {
		return members, nil
	}
	member, err := state.CommitteeHotCredentialMember(hot)
	if err != nil {
		return nil, err
	}
	// ls resolved hot against a cold credential from before earlier
	// levels' certificates ran. If those levels touched that cold
	// credential, the loop above already returned its current answer, or
	// found none because it moved away from hot -- either way ls's answer
	// is stale here and must not be returned.
	if member != nil && !s.coldCredentialTouched(member.ColdKey) {
		members = append(members, member)
	}
	return members, nil
}

// CommitteeHotCredentialMember resolves one hot committee credential
// witness after earlier levels' certificates. Prefer
// CommitteeHotCredentialMembers when a hot credential shared by more than
// one cold credential must be resolved correctly.
func (s *dijkstraGovernanceStateView) CommitteeHotCredentialMember(
	hot common.Credential,
) (*common.CommitteeMember, error) {
	members, err := s.CommitteeHotCredentialMembers(hot)
	if err != nil || len(members) == 0 {
		return nil, err
	}
	return members[0], nil
}

func (s *dijkstraGovernanceStateView) committeeHotCredentialColdCredentials(
	hot common.Credential,
	votingState common.CommitteeVotingState,
) ([]common.Credential, error) {
	ret := make([]common.Credential, 0)
	hotKey := dijkstraAccountKeyFor(hot)
	for coldKey, curHot := range s.committeeColdHot {
		if curHot != nil && *curHot == hotKey {
			ret = append(ret, common.Credential{
				CredType:   coldKey.typeID,
				Credential: common.CredentialHash(coldKey.hash),
			})
		}
	}
	baseCredentials, err := votingState.CommitteeHotCredentialColdCredentials(
		hot,
	)
	if err != nil {
		return nil, err
	}
	for _, cold := range baseCredentials {
		if _, touched := s.committeeColdHot[dijkstraAccountKeyFor(cold)]; touched {
			continue
		}
		ret = append(ret, cold)
	}
	slices.SortFunc(ret, dijkstraCompareCredentials)
	return ret, nil
}

// coldCredentialTouched reports whether an earlier level's certificates
// recorded any state for a cold credential with this bare hash. See
// conway/certs_overlay.go's identical helper for why matching on the hash
// alone cannot conflate two cold credentials.
func (s *dijkstraGovernanceStateView) coldCredentialTouched(
	coldHash common.Blake2b224,
) bool {
	for coldKey := range s.committeeColdHot {
		if coldKey.hash == coldHash {
			return true
		}
	}
	return false
}

func (s *dijkstraGovernanceStateView) applyCommitteeCertificates(
	certificates []common.Certificate,
) {
	for _, certificate := range certificates {
		switch cert := certificate.(type) {
		case *common.AuthCommitteeHotCertificate:
			s.authorizeCommitteeHot(cert.ColdCredential, cert.HotCredential)
		case *common.ResignCommitteeColdCertificate:
			s.resignCommitteeCold(cert.ColdCredential)
		}
	}
}

// authorizeCommitteeHot applies an AuthCommitteeHotCertificate: cold now
// authorizes hot, superseding whichever hot credential cold authorized
// before. A different cold credential that separately authorizes the
// superseded hot credential is unaffected; see the committeeColdHot field
// comment.
func (s *dijkstraGovernanceStateView) authorizeCommitteeHot(
	cold, hot common.Credential,
) {
	coldKey := dijkstraAccountKeyFor(cold)
	member, err := s.CommitteeCredentialMember(cold)
	if err != nil || member == nil {
		return
	}
	updated := *member
	updated.HotKey = &hot.Credential
	updated.Resigned = false
	s.committeeCold[coldKey] = &updated
	newHot := dijkstraAccountKeyFor(hot)
	s.committeeColdHot[coldKey] = &newHot
}

// resignCommitteeCold applies a ResignCommitteeColdCertificate: cold no
// longer authorizes any hot credential. A different cold credential that
// separately authorizes the same hot credential is unaffected; see the
// committeeColdHot field comment.
func (s *dijkstraGovernanceStateView) resignCommitteeCold(
	cold common.Credential,
) {
	coldKey := dijkstraAccountKeyFor(cold)
	member, err := s.CommitteeCredentialMember(cold)
	if err == nil && member != nil {
		updated := *member
		updated.HotKey = nil
		updated.Resigned = true
		s.committeeCold[coldKey] = &updated
	}
	s.committeeColdHot[coldKey] = nil
}

func dijkstraGovActionType(
	action common.GovAction,
) (common.GovActionType, bool) {
	switch action.(type) {
	case common.ParameterChangeGovAction:
		return common.GovActionTypeParameterChange, true
	case *common.HardForkInitiationGovAction:
		return common.GovActionTypeHardForkInitiation, true
	case *common.TreasuryWithdrawalGovAction:
		return common.GovActionTypeTreasuryWithdrawal, true
	case *common.NoConfidenceGovAction:
		return common.GovActionTypeNoConfidence, true
	case *common.UpdateCommitteeGovAction:
		return common.GovActionTypeUpdateCommittee, true
	case *common.NewConstitutionGovAction:
		return common.GovActionTypeNewConstitution, true
	case *common.InfoGovAction:
		return common.GovActionTypeInfo, true
	default:
		return 0, false
	}
}

func validateDijkstraGovernanceLevels(
	tx common.Transaction,
	ls common.LedgerState,
	validate func(common.Transaction, common.LedgerState) error,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return validate(tx, ls)
	}
	levels := dijkstraTransactionLevels(dijkstraTx)
	if len(levels) == 1 && len(dijkstraTx.Body.TxProposalProcedures) == 0 &&
		len(dijkstraTx.Body.TxCertificates) == 0 {
		// Keep the level projection and governance capabilities. With no
		// proposals or certificates to stage, the view can use nil maps.
		return validate(
			levels[0],
			&dijkstraGovernanceStateView{LedgerState: ls},
		)
	}
	state := &dijkstraGovernanceStateView{
		LedgerState:      ls,
		actions:          make(map[common.GovActionId]common.GovActionState),
		stakeCredentials: make(map[dijkstraAccountKey]bool),
		drepCredentials:  make(map[dijkstraAccountKey]bool),
		poolRegistrations: make(
			map[common.PoolKeyHash]*common.PoolRegistrationCertificate,
		),
		committeeCold:    make(map[dijkstraAccountKey]*common.CommitteeMember),
		committeeColdHot: make(map[dijkstraAccountKey]*dijkstraAccountKey),
	}
	for _, level := range levels {
		if err := validate(level, state); err != nil {
			return err
		}
		for idx, proposal := range level.ProposalProcedures() {
			if idx > int(common.MaxGovActionIdx) {
				break
			}
			action := proposal.GovAction()
			actionType, valid := dijkstraGovActionType(action)
			if !valid || isNilGovAction(action) {
				continue
			}
			id := common.GovActionId{
				TransactionId: level.Hash(),
				GovActionIdx:  uint32(idx), // #nosec G115 -- bounded above
			}
			state.actions[id] = common.GovActionState{
				ActionId:   id,
				ActionType: actionType,
				ExpirySlot: math.MaxUint64,
				Action:     action,
			}
		}
		for _, certificate := range level.Certificates() {
			switch cert := certificate.(type) {
			case *common.StakeRegistrationCertificate:
				state.stakeCredentials[dijkstraAccountKeyFor(cert.StakeCredential)] = true
			case *common.RegistrationCertificate:
				state.stakeCredentials[dijkstraAccountKeyFor(cert.StakeCredential)] = true
			case *common.StakeRegistrationDelegationCertificate:
				state.stakeCredentials[dijkstraAccountKeyFor(cert.StakeCredential)] = true
			case *common.VoteRegistrationDelegationCertificate:
				state.stakeCredentials[dijkstraAccountKeyFor(cert.StakeCredential)] = true
			case *common.StakeVoteRegistrationDelegationCertificate:
				state.stakeCredentials[dijkstraAccountKeyFor(cert.StakeCredential)] = true
			case *common.StakeDeregistrationCertificate:
				state.stakeCredentials[dijkstraAccountKeyFor(cert.StakeCredential)] = false
			case *common.DeregistrationCertificate:
				state.stakeCredentials[dijkstraAccountKeyFor(cert.StakeCredential)] = false
			case *common.RegistrationDrepCertificate:
				state.drepCredentials[dijkstraAccountKeyFor(cert.DrepCredential)] = true
			case *common.DeregistrationDrepCertificate:
				state.drepCredentials[dijkstraAccountKeyFor(cert.DrepCredential)] = false
			case *common.PoolRegistrationCertificate:
				state.poolRegistrations[cert.Operator] = cert
			}
		}
		state.applyCommitteeCertificates(level.Certificates())
	}
	return nil
}

func validateDijkstraConwayGovernanceLevels(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
	validate func(
		common.Transaction,
		uint64,
		common.LedgerState,
		common.ProtocolParameters,
	) error,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	return validateDijkstraGovernanceLevels(tx, ls, func(
		level common.Transaction,
		state common.LedgerState,
	) error {
		return validate(level, slot, state, tmpPparams)
	})
}

func UtxoValidateGovActionWellFormedness(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(
		tx, slot, ls, pp, conway.UtxoValidateGovActionWellFormedness,
	)
}

func UtxoValidateProposalAncestry(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(
		tx, slot, ls, pp, conway.UtxoValidateProposalAncestry,
	)
}

func UtxoValidateProposalNetworkIds(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(
		tx, slot, ls, pp, conway.UtxoValidateProposalNetworkIds,
	)
}

func UtxoValidateProposalReturnAccounts(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(
		tx, slot, ls, pp, conway.UtxoValidateProposalReturnAccounts,
	)
}

func UtxoValidateProposalDeposit(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(
		tx, slot, ls, pp, conway.UtxoValidateProposalDeposit,
	)
}

func UtxoValidateHardForkCanFollow(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(
		tx, slot, ls, pp, conway.UtxoValidateHardForkCanFollow,
	)
}

func UtxoValidateEmptyTreasuryWithdrawals(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraGovernanceLevels(tx, ls, func(
		level common.Transaction,
		state common.LedgerState,
	) error {
		return conway.UtxoValidateEmptyTreasuryWithdrawals(
			level, slot, state, pp,
		)
	})
}

func UtxoValidateProposalReturnAddressShape(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraGovernanceLevels(tx, ls, func(
		level common.Transaction,
		state common.LedgerState,
	) error {
		return common.UtxoValidateProposalReturnAddressShape(
			level, slot, state, pp,
		)
	})
}

func UtxoValidateUnknownVoters(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateUnknownVoters(
			level, levelSlot, dijkstraCommitteeCredentialState(state), params,
		)
	})
}

func UtxoValidateUnknownGovActionIds(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// The Conway rule skips the votes of voters that do not exist, so it
	// needs the committee view UtxoValidateUnknownVoters resolves them in.
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateUnknownGovActionIds(
			level, levelSlot, dijkstraCommitteeCredentialState(state), params,
		)
	})
}

func UtxoValidateVotingOnExpiredGovAction(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// The Conway rule skips the votes of voters that do not exist, so it
	// needs the committee view UtxoValidateUnknownVoters resolves them in.
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateVotingOnExpiredGovAction(
			level, levelSlot, dijkstraCommitteeCredentialState(state), params,
		)
	})
}

func UtxoValidateStakePoolVotingRestrictions(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// The Conway rule skips the votes of voters that do not exist, so it
	// needs the committee view UtxoValidateUnknownVoters resolves them in.
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateStakePoolVotingRestrictions(
			level, levelSlot, dijkstraCommitteeCredentialState(state), params,
		)
	})
}

func UtxoValidateCCVotingRestrictions(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// The Conway rule skips the votes of voters that do not exist, so it
	// needs the committee view UtxoValidateUnknownVoters resolves them in.
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateCCVotingRestrictions(
			level, levelSlot, dijkstraCommitteeCredentialState(state), params,
		)
	})
}

func UtxoValidateDelegation(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(
		tx, slot, ls, pp, conway.UtxoValidateDelegation,
	)
}

func UtxoValidateCommitteeCertificates(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateCommitteeCertificates(
			level, levelSlot, dijkstraCommitteeCredentialState(state), params,
		)
	})
}

// UtxoValidatePoolCertificates applies the Conway POOL predicates to every
// transaction level, then the Dijkstra one: a registration carrying a Leios
// BLS key must carry a proof of possession that verifies.
func UtxoValidatePoolCertificates(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		if err := conway.UtxoValidatePoolCertificates(tx, slot, ls, pp); err != nil {
			return err
		}
		return validateDijkstraPoolBlsKeys(tx, ls)
	}
	if !tx.IsValid() {
		return nil
	}
	params, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	state := common.NewBlockLedgerStateAt(ls, slot)
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := conway.UtxoValidatePoolCertificates(
			level, slot, state, params,
		); err != nil {
			return err
		}
		if err := validateDijkstraPoolBlsKeys(level, state); err != nil {
			return err
		}
		if err := state.ApplyPoolCertificates(level.Certificates()); err != nil {
			return err
		}
	}
	return nil
}

func validateDijkstraPoolBlsKeys(
	tx common.Transaction,
	ls common.LedgerState,
) error {
	// Only a phase-2-valid transaction reaches the POOL rule.
	if !tx.IsValid() {
		return nil
	}
	for _, certificate := range tx.Certificates() {
		registration, ok := certificate.(*common.PoolRegistrationCertificate)
		if !ok || registration.LeiosKey == nil {
			continue
		}
		encoding, err := common.DijkstraBlsKeyEncodingOf(*registration.LeiosKey)
		if err != nil {
			return &BlsKeyInvalidProofOfPossessionError{
				PoolId: registration.Operator,
				Key:    *registration.LeiosKey,
				Err:    fmt.Errorf("%w: %w", leios.ErrInvalidProof, err),
			}
		}
		expectedEncoding := common.DijkstraBlsKeyEncodingFor(ls)
		if expectedEncoding != common.DijkstraBlsKeyEncodingUncompressed &&
			expectedEncoding != common.DijkstraBlsKeyEncodingCompressed {
			return common.NewValidationError(
				common.ValidationErrorTypeConfiguration,
				"unsupported Dijkstra BLS key encoding",
				map[string]any{"encoding": expectedEncoding},
				nil,
			)
		}
		if encoding != expectedEncoding {
			return &BlsKeyWrongEncodingError{
				PoolId:   registration.Operator,
				Expected: expectedEncoding,
				Actual:   encoding,
			}
		}
		if err := leios.VerifyPossessionProofForDomain(
			*registration.LeiosKey,
			common.DijkstraBlsProofDomainFor(ls),
		); err != nil {
			var configErr *common.ValidationError
			if errors.As(err, &configErr) &&
				configErr.Type == common.ValidationErrorTypeConfiguration {
				return err
			}
			return &BlsKeyInvalidProofOfPossessionError{
				PoolId: registration.Operator,
				Key:    *registration.LeiosKey,
				Err:    err,
			}
		}
	}
	return nil
}

func UtxoValidateCertificateDeposits(
	tx common.Transaction, slot uint64, ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateCertificateDeposits(tx, slot, ls, pp)
	}
	if !tx.IsValid() {
		return nil
	}
	effects, err := dijkstraTx.LedgerEffectLevels()
	if err != nil {
		return err
	}
	levels := dijkstraTransactionLevels(dijkstraTx)
	if len(effects) != len(levels) {
		return errors.New(
			"dijkstra transaction level effects do not match validation levels",
		)
	}
	state := common.NewBlockLedgerStateAt(ls, slot)
	for idx, level := range levels {
		if err := conway.UtxoValidateCertificateDeposits(
			level, slot, state, pp,
		); err != nil {
			return err
		}
		if err := state.ApplyCertificateDepositLevel(effects[idx], pp); err != nil {
			return err
		}
	}
	return nil
}

func UtxoValidateProposalProcedures(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if _, ok := tx.(*DijkstraTransaction); !ok {
		return conway.UtxoValidateProposalProcedures(tx, slot, ls, pp)
	}
	return validateDijkstraGovernanceLevels(tx, ls, func(
		level common.Transaction,
		state common.LedgerState,
	) error {
		validateCommitteeExpiry := false
		for _, proposal := range level.ProposalProcedures() {
			switch action := proposal.GovAction().(type) {
			case *DijkstraParameterChangeGovAction:
				if action != nil {
					if err := validateDijkstraProtocolParameterUpdate(
						&action.ParamUpdate,
						pp,
					); err != nil {
						return err
					}
				}
			case *common.UpdateCommitteeGovAction:
				validateCommitteeExpiry = true
			}
		}
		if !validateCommitteeExpiry {
			return nil
		}
		params, err := conwayPparams(pp)
		if err != nil {
			return err
		}
		return conway.UtxoValidateProposalProcedures(
			level,
			slot,
			state,
			params,
		)
	})
}

func UtxoValidateBootstrapVotingRestrictions(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// The Conway rule skips the votes of voters that do not exist, so it
	// needs the committee view UtxoValidateUnknownVoters resolves them in.
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateBootstrapVotingRestrictions(
			level, levelSlot, dijkstraCommitteeCredentialState(state), params,
		)
	})
}

func UtxoValidateBootstrapAllowedGovActions(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	inBootstrap, err := isInDijkstraBootstrapPhase(pp)
	if err != nil {
		return err
	}
	if !inBootstrap {
		return nil
	}
	return validateDijkstraGovernanceLevels(tx, ls, func(
		level common.Transaction,
		state common.LedgerState,
	) error {
		for _, proposal := range level.ProposalProcedures() {
			govAction := proposal.GovAction()
			if isNilGovAction(govAction) {
				continue
			}
			switch govAction.(type) {
			case *common.InfoGovAction:
			case *common.HardForkInitiationGovAction:
			case *DijkstraParameterChangeGovAction:
			case *common.TreasuryWithdrawalGovAction:
				return conway.BootstrapDisallowedGovActionError{
					ActionType: common.GovActionTypeTreasuryWithdrawal,
				}
			case *common.NoConfidenceGovAction:
				return conway.BootstrapDisallowedGovActionError{
					ActionType: common.GovActionTypeNoConfidence,
				}
			case *common.UpdateCommitteeGovAction:
				return conway.BootstrapDisallowedGovActionError{
					ActionType: common.GovActionTypeUpdateCommittee,
				}
			case *common.NewConstitutionGovAction:
				return conway.BootstrapDisallowedGovActionError{
					ActionType: common.GovActionTypeNewConstitution,
				}
			default:
				return fmt.Errorf("unknown governance action type %T", govAction)
			}
		}
		return nil
	})
}

func validateDijkstraProtocolParameterUpdate(
	ppu *DijkstraProtocolParameterUpdate,
	protocolParameters ...common.ProtocolParameters,
) error {
	if ppu == nil || !ppu.hasUpdate() {
		return conway.ProtocolParameterUpdateEmptyError{}
	}
	if err := validateDijkstraProtocolParameterUpdateDomains(ppu); err != nil {
		return err
	}
	if err := conway.ValidateProtocolParameterUpdateNonZeroFields(
		ppu.conwayUpdate(),
		protocolParameters...,
	); err != nil {
		return err
	}
	if ppu.RefScriptCostStride != nil && *ppu.RefScriptCostStride == 0 {
		return conway.ProtocolParameterUpdateFieldZeroError{
			FieldName: "refScriptCostStride",
			Value:     uint(*ppu.RefScriptCostStride),
		}
	}
	// Dijkstra's ppuWellFormed adds these two to Conway's (cardano-ledger
	// Dijkstra PParams.hs): eMax may not be set to zero, and a pledge
	// leverage cap below 1 is refused. Removing the cap is allowed.
	if ppu.MaxEpoch != nil && *ppu.MaxEpoch == 0 {
		return conway.ProtocolParameterUpdateFieldZeroError{FieldName: "eMax"}
	}
	if ppu.MaxPledgeLeverage != nil && ppu.MaxPledgeLeverage.Rat != nil &&
		ppu.MaxPledgeLeverage.Cmp(big.NewRat(1, 1)) < 0 {
		return conway.ConwayProtocolParameterUpdateError{
			FieldName: "maxPledgeLeverage",
			Reason:    "must be at least 1",
		}
	}
	return validateLeiosCommitteeStakeParameters(
		ppu.CommitteeStakeCoverage,
		ppu.QuorumStakeThreshold,
	)
}

func validateDijkstraProtocolParameterUpdateDomains(
	ppu *DijkstraProtocolParameterUpdate,
) error {
	if ppu == nil {
		return errors.New("dijkstra protocol parameter update cannot be nil")
	}
	if _, err := ppu.refInputsCostPerMultiAssetByteChecked(); err != nil {
		return err
	}
	if err := validateLeiosGenesisOnlyParameters(ppu); err != nil {
		return err
	}
	if err := common.ValidateCostModelLanguageIDs(ppu.CostModels); err != nil {
		return err
	}
	if err := conway.ValidateProtocolParameterUpdate(ppu.conwayUpdate()); err != nil {
		return err
	}
	if ppu.RefScriptCostStride != nil && *ppu.RefScriptCostStride == 0 {
		return errors.New("refScriptCostStride must be positive")
	}
	if rat := ppu.RefScriptCostMultiplier; rat != nil &&
		!validPositiveDijkstraRat(rat) {
		return errors.New(
			"refScriptCostMultiplier must be a positive bounded ratio",
		)
	}
	if rat := ppu.MaxPledgeLeverage; rat != nil &&
		!validNonNegativeDijkstraRat(rat) {
		return errors.New(
			"maxPledgeLeverage must be a non-negative bounded ratio",
		)
	}
	if rat := ppu.MinPoolMargin; rat != nil && !validUnitDijkstraRat(rat) {
		return errors.New("minPoolMargin must be a bounded unit interval")
	}
	if rat := ppu.LeiosQuorumStakeThreshold; rat != nil &&
		!validUnitDijkstraRat(rat) {
		return errors.New(
			"leiosQuorumStakeThreshold must be a bounded unit interval",
		)
	}
	if err := validateDijkstraPerasParameterDomains(
		ppu.PerasHealingFactor,
		ppu.PerasQuorumThresholdSafetyMargin,
	); err != nil {
		return err
	}
	if ppu.MaxEndorserBlockExUnits != nil &&
		(ppu.MaxEndorserBlockExUnits.Memory < 0 || ppu.MaxEndorserBlockExUnits.Steps < 0) {
		return errors.New("maxEndorserBlockExUnits must be nonnegative")
	}
	return nil
}

func validNonNegativeDijkstraRat(rat *cbor.Rat) bool {
	return common.ValidateNonNegativeInterval(rat, false) == nil
}

func validPositiveDijkstraRat(rat *cbor.Rat) bool {
	return validNonNegativeDijkstraRat(rat) && rat.Num().Sign() > 0
}

func validateDijkstraRewardParameterDomains(
	maxPledgeLeverage *cbor.Rat,
	minPoolMargin *cbor.Rat,
) error {
	if maxPledgeLeverage != nil &&
		!validNonNegativeDijkstraRat(maxPledgeLeverage) {
		return errors.New(
			"maxPledgeLeverage must be a non-negative bounded ratio",
		)
	}
	if minPoolMargin != nil && !validUnitDijkstraRat(minPoolMargin) {
		return errors.New("minPoolMargin must be a bounded unit interval")
	}
	return nil
}

func validateDijkstraPerasParameterDomains(
	healingFactor *cbor.Rat,
	quorumThresholdSafetyMargin *cbor.Rat,
) error {
	if healingFactor != nil && !validPositiveDijkstraRat(healingFactor) {
		return errors.New("perasHealingFactor must be a positive bounded ratio")
	}
	if quorumThresholdSafetyMargin != nil &&
		!validUnitDijkstraRat(quorumThresholdSafetyMargin) {
		return errors.New(
			"perasQuorumThresholdSafetyMargin must be a bounded unit interval",
		)
	}
	return nil
}

func validateDijkstraCurrentPerasParameterDomains(
	healingFactor *cbor.Rat,
	quorumThresholdSafetyMargin *cbor.Rat,
) error {
	if healingFactor == nil {
		return errors.New("perasHealingFactor is required")
	}
	if quorumThresholdSafetyMargin == nil {
		return errors.New("perasQuorumThresholdSafetyMargin is required")
	}
	return validateDijkstraPerasParameterDomains(
		healingFactor,
		quorumThresholdSafetyMargin,
	)
}

func validUnitDijkstraRat(rat *cbor.Rat) bool {
	return common.ValidateNonNegativeInterval(rat, true) == nil
}

// UtxoValidateDisjointRefInputs is a compatibility no-op for Dijkstra.
func UtxoValidateDisjointRefInputs(
	_ common.Transaction,
	_ uint64,
	_ common.LedgerState,
	_ common.ProtocolParameters,
) error {
	// Dijkstra permits the same original UTxO to be a spend and reference
	// input, so this Babbage predicate is not part of Dijkstra UTXO validation.
	return nil
}

// dijkstraConwayFeatureTransaction presents one sub-transaction's body and
// witnesses while retaining the enclosing transaction's unrelated methods.
// Script purposes remain scoped to this body; callers can aggregate script
// availability across transaction levels separately.
type dijkstraConwayFeatureTransaction struct {
	common.Transaction
	body                  common.TransactionBody
	witnesses             common.TransactionWitnessSet
	metadata              common.TransactionMetadatum
	auxData               common.AuxiliaryData
	withdrawalExactAmount *bool
}

func (t dijkstraConwayFeatureTransaction) Metadata() common.TransactionMetadatum {
	return t.metadata
}

func (t dijkstraConwayFeatureTransaction) AuxiliaryData() common.AuxiliaryData {
	return t.auxData
}

func (t dijkstraConwayFeatureTransaction) Inputs() []common.TransactionInput {
	return t.body.Inputs()
}

func (t dijkstraConwayFeatureTransaction) Outputs() []common.TransactionOutput {
	return t.body.Outputs()
}

func (t dijkstraConwayFeatureTransaction) Fee() *big.Int {
	return t.body.Fee()
}

func (t dijkstraConwayFeatureTransaction) Id() common.Blake2b256 {
	return t.body.Id()
}

func (t dijkstraConwayFeatureTransaction) Hash() common.Blake2b256 {
	return t.body.Id()
}

func (t dijkstraConwayFeatureTransaction) TTL() uint64 {
	return t.body.TTL()
}

func (t dijkstraConwayFeatureTransaction) ValidityIntervalUpperBound() (uint64, bool) {
	return common.TransactionValidityIntervalUpperBound(t.body)
}

func (t dijkstraConwayFeatureTransaction) ValidityIntervalLowerBound() (uint64, bool) {
	return common.TransactionValidityIntervalLowerBound(t.body)
}

func (t dijkstraConwayFeatureTransaction) ValidityIntervalStart() uint64 {
	return t.body.ValidityIntervalStart()
}

func (t dijkstraConwayFeatureTransaction) ReferenceInputs() []common.TransactionInput {
	return t.body.ReferenceInputs()
}

func (t dijkstraConwayFeatureTransaction) Collateral() []common.TransactionInput {
	return t.body.Collateral()
}

func (t dijkstraConwayFeatureTransaction) CollateralReturn() common.TransactionOutput {
	return t.body.CollateralReturn()
}

func (t dijkstraConwayFeatureTransaction) TotalCollateral() *big.Int {
	return t.body.TotalCollateral()
}

func (t dijkstraConwayFeatureTransaction) Witnesses() common.TransactionWitnessSet {
	return t.witnesses
}

func (t dijkstraConwayFeatureTransaction) AuxDataHash() *common.Blake2b256 {
	return t.body.AuxDataHash()
}

func (t dijkstraConwayFeatureTransaction) RequiredSigners() []common.Blake2b224 {
	return t.body.RequiredSigners()
}

func (t dijkstraConwayFeatureTransaction) ScriptDataHash() *common.Blake2b256 {
	return t.body.ScriptDataHash()
}

func (t dijkstraConwayFeatureTransaction) CurrentTreasuryValue() *big.Int {
	return t.body.CurrentTreasuryValue()
}

func (t dijkstraConwayFeatureTransaction) CurrentTreasuryValuePresent() bool {
	return common.TransactionCurrentTreasuryValuePresent(t.body)
}

func (t dijkstraConwayFeatureTransaction) ProposalProcedures() []common.ProposalProcedure {
	return t.body.ProposalProcedures()
}

func (t dijkstraConwayFeatureTransaction) VotingProcedures() common.VotingProcedures {
	return t.body.VotingProcedures()
}

func (t dijkstraConwayFeatureTransaction) Certificates() []common.Certificate {
	return t.body.Certificates()
}

func (t dijkstraConwayFeatureTransaction) Withdrawals() map[*common.Address]*big.Int {
	return t.body.Withdrawals()
}

func (t dijkstraConwayFeatureTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	return t.body.AssetMint()
}

func (t dijkstraConwayFeatureTransaction) Donation() *big.Int {
	return t.body.Donation()
}

// WithdrawalRequiresExactAmount exposes Dijkstra's batch-level legacy mode,
// in which the top-level withdrawal must equal the observed account balance
// or be zero. Sub-transaction withdrawals are only bounded by the balance.
func (t dijkstraConwayFeatureTransaction) WithdrawalRequiresExactAmount() (
	bool,
	bool,
) {
	if t.withdrawalExactAmount == nil {
		return false, false
	}
	return *t.withdrawalExactAmount, true
}

func (t dijkstraConwayFeatureTransaction) Consumed() []common.TransactionInput {
	if t.IsValid() {
		return t.Inputs()
	}
	return t.Collateral()
}

func (t dijkstraConwayFeatureTransaction) Produced() []common.Utxo {
	outputs := t.Outputs()
	txId := t.Id()
	ret := make([]common.Utxo, 0, len(outputs))
	for idx, output := range outputs {
		ret = append(ret, common.Utxo{
			Id: shelley.ShelleyTransactionInput{
				TxId:        txId,
				OutputIndex: uint32(idx),
			},
			Output: output,
		})
	}
	return ret
}

// GuardingCredentials exposes only this transaction level's guards to the
// shared script-purpose resolver. Script availability is aggregated across
// levels separately by UtxoValidateConwayFeaturesWithPlutusV1V2.
func (t dijkstraConwayFeatureTransaction) GuardingCredentials() []common.Credential {
	guardingBody, ok := t.body.(interface {
		GuardingCredentials() []common.Credential
	})
	if !ok {
		return nil
	}
	return guardingBody.GuardingCredentials()
}

func dijkstraTransactionLevels(
	tx *DijkstraTransaction,
) []dijkstraConwayFeatureTransaction {
	subTxs := tx.Body.TxSubTransactions.Items()
	levels := make([]dijkstraConwayFeatureTransaction, 0, len(subTxs)+1)
	for idx := range subTxs {
		levels = append(levels, dijkstraConwayFeatureTransaction{
			Transaction: tx,
			body:        &subTxs[idx].Body,
			witnesses:   subTxs[idx].WitnessSet,
			metadata:    subTxs[idx].TxMetadata,
			auxData:     subTxs[idx].auxData,
		})
	}
	return append(levels, dijkstraConwayFeatureTransaction{
		Transaction: tx,
		body:        &tx.Body,
		witnesses:   tx.WitnessSet,
		metadata:    tx.TxMetadata,
		auxData:     tx.auxData,
	})
}

// UtxoValidateMetadata validates the auxiliary data attached to each Dijkstra
// transaction level against that level's body hash.
func UtxoValidateMetadata(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		conwayPp, err := conwayPparams(pp)
		if err != nil {
			return err
		}
		return conway.UtxoValidateMetadata(tx, slot, ls, conwayPp)
	}
	params, err := dijkstraPparams(pp)
	if err != nil {
		return err
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := conway.UtxoValidateMetadata(
			level,
			slot,
			ls,
			&params.ConwayProtocolParameters,
		); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateIsValidFlag accepts a phase-2-invalid Dijkstra transaction when
// any transaction level supplies a redeemer.
func UtxoValidateIsValidFlag(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateIsValidFlag(tx, slot, ls, pp)
	}
	if tx.IsValid() {
		return nil
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		wits := level.Witnesses()
		if wits == nil || wits.Redeemers() == nil {
			continue
		}
		for range wits.Redeemers().Iter() {
			return nil
		}
	}
	return common.InvalidIsValidFlagError{}
}

// UtxoValidateRequiredVKeyWitnesses validates required signers independently
// at the transaction level where the requirement occurs.
//
// Pool owners are exempt from witnessing a pool registration when the
// transaction is phase-2 invalid, and when the registration only changes the
// BLS key of a registered pool (see common.PoolOwnersWitnessRequired). Every
// level uses the top-level transaction's validity, and the pool state left by
// the pool certificates of the levels before it, as the reference threads the
// certificate state through the sub-transactions and gives the top level the
// state after all of them. The operator witness is always required.
func UtxoValidateRequiredVKeyWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateRequiredVKeyWitnesses(tx, slot, ls, pp)
	}
	valid := dijkstraTx.IsValid()
	// Without a ledger state no owner can be shown exempt, and wrapping a nil
	// state would make every pool lookup panic.
	var state *common.BlockLedgerState
	if ls != nil && !dijkstraLedgerStateIsNil(ls) {
		state = common.NewBlockLedgerStateAt(ls, slot)
	}
	ownersRequired := func(cert *common.PoolRegistrationCertificate) bool {
		return valid && (state == nil ||
			common.PoolOwnersWitnessRequired(state, slot, cert))
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := common.ValidateRequiredVKeyWitnessesWithPoolOwners(
			level,
			ownersRequired,
		); err != nil {
			return err
		}
		// A phase-2 invalid transaction applies no certificates.
		if !valid || state == nil {
			continue
		}
		if err := state.ApplyPoolCertificates(level.Certificates()); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateSignatures verifies each transaction level's witnesses against
// that level's body hash.
func UtxoValidateSignatures(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateSignatures(tx, slot, ls, pp)
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := common.UtxoValidateSignatures(
			level,
			slot,
			ls,
			pp,
		); err != nil {
			return err
		}
	}
	return nil
}

type dijkstraScriptLevel struct {
	tx         dijkstraConwayFeatureTransaction
	resolved   []common.Utxo
	view       script.TxScriptView
	slotState  common.SlotState
	subTxIndex *uint32
	// txInfoV4 holds the level's V4 TxInfo conversion, which is the same for
	// every redeemer of the level. It is shared by copies of the level.
	txInfoV4 *dijkstraTxInfoV4Cache
	// subLevels holds the sub-transaction levels, in order, on the top level
	// only; a top-level guard script's context embeds them.
	subLevels []dijkstraScriptLevel
}

func dijkstraScriptLevels(
	tx *DijkstraTransaction,
	ls common.LedgerState,
) ([]dijkstraScriptLevel, map[common.ScriptHash]common.Script, error) {
	txLevels := dijkstraTransactionLevels(tx)
	levels := make([]dijkstraScriptLevel, 0, len(txLevels))
	available := make(map[common.ScriptHash]common.Script)
	for levelIndex, txLevel := range txLevels {
		addDijkstraWitnessScripts(available, txLevel.Witnesses())
		var inputs, refInputs, resolved []common.Utxo
		if len(txLevel.Inputs())+len(txLevel.ReferenceInputs()) > 0 {
			if ls == nil {
				return nil, nil, errors.New(
					"ledger state is required for Dijkstra script validation",
				)
			}
			var err error
			inputs, refInputs, err = script.ResolveTxInputs(txLevel, ls)
			if err != nil {
				return nil, nil, err
			}
			resolved = script.ConcatResolvedInputs(inputs, refInputs)
			for _, utxo := range resolved {
				if utxo.Output == nil || utxo.Output.ScriptRef() == nil {
					continue
				}
				candidate := utxo.Output.ScriptRef()
				available[candidate.Hash()] = candidate
			}
		}
		level := dijkstraScriptLevel{
			tx:        txLevel,
			resolved:  resolved,
			slotState: ls,
			txInfoV4:  &dijkstraTxInfoV4Cache{},
			view: script.TxScriptView{
				ResolvedInputs:          inputs,
				ResolvedReferenceInputs: refInputs,
			},
		}
		if levelIndex < len(txLevels)-1 {
			idx := uint32(
				levelIndex,
			) // #nosec G115 -- bounded by transaction size
			level.subTxIndex = &idx
		}
		levels = append(levels, level)
	}
	for idx := range levels {
		levels[idx].view = levels[idx].view.WithAvailableScripts(
			levels[idx].tx,
			available,
		)
	}
	if len(levels) > 0 {
		levels[len(levels)-1].subLevels = levels[:len(levels)-1]
	}
	return levels, available, nil
}

// dijkstraWitnessRuleLevels builds the global script view used by phase-1
// witness predicates. Missing consumed inputs are left to BadInputs, while a
// missing reference input remains a reference-input resolution failure.
func dijkstraWitnessRuleLevels(
	tx *DijkstraTransaction,
	ls common.LedgerState,
) ([]dijkstraScriptLevel, map[common.ScriptHash]common.Script, error) {
	txLevels := dijkstraTransactionLevels(tx)
	levels := make([]dijkstraScriptLevel, 0, len(txLevels))
	available := make(map[common.ScriptHash]common.Script)
	for levelIndex, txLevel := range txLevels {
		view, err := script.NewTxScriptView(txLevel, ls)
		if err != nil {
			if !errors.Is(err, common.ErrInputResolution) {
				return nil, nil, err
			}
			// The partial view leaves the resolved inputs unset, which would
			// drop the spending purposes of every input that did resolve.
			inputs, refInputs, err := dijkstraResolvableLevelInputs(
				txLevel,
				ls,
			)
			if err != nil {
				return nil, nil, err
			}
			view.ResolvedInputs = inputs
			view.ResolvedReferenceInputs = refInputs
		}
		for hash, candidate := range view.Available {
			available[hash] = candidate
		}
		level := dijkstraScriptLevel{
			tx:        txLevel,
			resolved:  view.AllResolvedInputs(),
			view:      view,
			slotState: ls,
			txInfoV4:  &dijkstraTxInfoV4Cache{},
		}
		if levelIndex < len(txLevels)-1 {
			idx := uint32(levelIndex) // #nosec G115 -- bounded by tx size
			level.subTxIndex = &idx
		}
		levels = append(levels, level)
	}
	for idx := range levels {
		levels[idx].view = levels[idx].view.WithAvailableScripts(
			levels[idx].tx,
			available,
		)
	}
	if len(levels) > 0 {
		levels[len(levels)-1].subLevels = levels[:len(levels)-1]
	}
	return levels, available, nil
}

// dijkstraResolvableLevelInputs resolves a level's inputs as the witness
// predicates see them. A consumed input absent from ls is skipped and keeps no
// spending purpose, as in cardano-ledger's getSpendingScriptsNeeded, while the
// inputs that resolve keep theirs; a missing reference input is reported.
func dijkstraResolvableLevelInputs(
	tx common.Transaction,
	ls common.LedgerState,
) (inputs, refInputs []common.Utxo, err error) {
	if ls == nil || dijkstraLedgerStateIsNil(ls) {
		if refs := tx.ReferenceInputs(); len(refs) > 0 {
			return nil, nil, common.ReferenceInputResolutionError{
				Input: refs[0],
				Err:   errDijkstraLedgerStateUnavailable,
			}
		}
		return nil, nil, nil
	}
	for _, input := range tx.Inputs() {
		utxo, err := ls.UtxoById(input)
		if err != nil {
			continue
		}
		inputs = append(inputs, utxo)
	}
	for _, input := range tx.ReferenceInputs() {
		utxo, err := ls.UtxoById(input)
		if err != nil {
			return nil, nil, common.ReferenceInputResolutionError{
				Input: input,
				Err:   err,
			}
		}
		refInputs = append(refInputs, utxo)
	}
	return inputs, refInputs, nil
}

var errDijkstraLedgerStateUnavailable = errors.New("ledger state unavailable")

func dijkstraLedgerStateIsNil(ls common.LedgerState) bool {
	rv := reflect.ValueOf(ls)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

func addDijkstraWitnessScripts(
	available map[common.ScriptHash]common.Script,
	wits common.TransactionWitnessSet,
) {
	if wits == nil {
		return
	}
	for _, candidate := range wits.NativeScripts() {
		available[candidate.Hash()] = candidate
	}
	for _, candidate := range wits.PlutusV1Scripts() {
		available[candidate.Hash()] = candidate
	}
	for _, candidate := range wits.PlutusV2Scripts() {
		available[candidate.Hash()] = candidate
	}
	for _, candidate := range wits.PlutusV3Scripts() {
		available[candidate.Hash()] = candidate
	}
	for _, candidate := range common.PlutusV4ScriptsFromWitnessSet(wits) {
		available[candidate.Hash()] = candidate
	}
}

// UtxoValidateConwayFeaturesWithPlutusV1V2 applies the complete Conway
// compatibility predicate to each Dijkstra sub-transaction before the
// top-level transaction. Script availability is shared across every level,
// matching Dijkstra script resolution, while each level computes its own
// needed scripts and checks only its own Conway features.
func UtxoValidateConwayFeaturesWithPlutusV1V2(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateConwayFeaturesWithPlutusV1V2(
			tx,
			slot,
			ls,
			pp,
		)
	}

	levels, _, err := dijkstraWitnessRuleLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	for _, level := range levels {
		if err := conway.ValidateConwayFeaturesWithPlutusV1V2(
			level.tx,
			level.view,
		); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateInlineDatumsWithPlutusV1 applies the PlutusV1 translation
// restriction at each Dijkstra transaction level. Scripts are available across
// levels, while needed scripts and translated outputs stay level-local.
func UtxoValidateInlineDatumsWithPlutusV1(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateInlineDatumsWithPlutusV1(tx, slot, ls, pp)
	}
	levels, _, err := dijkstraWitnessRuleLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	for _, level := range levels {
		if err := babbage.ValidateInlineDatumsWithPlutusV1(
			level.tx,
			level.view,
		); err != nil {
			return err
		}
	}
	return nil
}

// dijkstraBatchTransaction presents a Dijkstra transaction's top-level body
// and every sub-transaction body as a single transaction, so a rule that folds
// inputs, outputs, certificates, withdrawals, mints, proposals or donations
// covers the whole batch.
//
// Cardano's DIJKSTRA UTXO rule checks value conservation once over the batch,
// against the UTxO set as it stood before any of the batch was applied, and
// its SUBUTXO rule repeats the per-body input and output checks for each
// sub-transaction. Fee is deliberately not overridden: the reference counts it
// once from the top-level body, and a sub-transaction body has no fee field.
//
// Reference inputs are also not overridden. A sub-transaction may legitimately
// reference the same UTxO as another level, so folding them would make the
// duplicate-input rule reject a valid batch.
type dijkstraBatchTransaction struct {
	common.Transaction
	bodies []common.TransactionBody
}

// dijkstraBatchView returns tx flattened across its transaction levels when it
// is a Dijkstra transaction carrying sub-transactions, and tx itself
// otherwise.
func dijkstraBatchView(tx common.Transaction) common.Transaction {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return tx
	}
	subTxs := dijkstraTx.Body.TxSubTransactions.Items()
	if len(subTxs) == 0 {
		return tx
	}
	bodies := make([]common.TransactionBody, 0, len(subTxs)+1)
	for idx := range subTxs {
		bodies = append(bodies, &subTxs[idx].Body)
	}
	bodies = append(bodies, &dijkstraTx.Body)
	return dijkstraBatchTransaction{Transaction: dijkstraTx, bodies: bodies}
}

func (t dijkstraBatchTransaction) Inputs() []common.TransactionInput {
	var ret []common.TransactionInput
	for _, body := range t.bodies {
		ret = append(ret, body.Inputs()...)
	}
	return ret
}

func (t dijkstraBatchTransaction) Outputs() []common.TransactionOutput {
	var ret []common.TransactionOutput
	for _, body := range t.bodies {
		ret = append(ret, body.Outputs()...)
	}
	return ret
}

func (t dijkstraBatchTransaction) Certificates() []common.Certificate {
	var ret []common.Certificate
	for _, body := range t.bodies {
		ret = append(ret, body.Certificates()...)
	}
	return ret
}

func (t dijkstraBatchTransaction) Withdrawals() map[*common.Address]*big.Int {
	ret := make(map[*common.Address]*big.Int)
	for _, body := range t.bodies {
		for address, amount := range body.Withdrawals() {
			if amount == nil {
				continue
			}
			if existing, ok := ret[address]; ok {
				ret[address] = new(big.Int).Add(existing, amount)
				continue
			}
			ret[address] = amount
		}
	}
	return ret
}

func (t dijkstraBatchTransaction) ProposalProcedures() []common.ProposalProcedure {
	var ret []common.ProposalProcedure
	for _, body := range t.bodies {
		ret = append(ret, body.ProposalProcedures()...)
	}
	return ret
}

func (t dijkstraBatchTransaction) Donation() *big.Int {
	var ret *big.Int
	for _, body := range t.bodies {
		donation := body.Donation()
		if donation == nil {
			continue
		}
		if ret == nil {
			ret = new(big.Int)
		}
		ret.Add(ret, donation)
	}
	return ret
}

func (t dijkstraBatchTransaction) AssetMint() *common.MultiAsset[common.MultiAssetTypeMint] {
	var ret *common.MultiAsset[common.MultiAssetTypeMint]
	for _, body := range t.bodies {
		mint := body.AssetMint()
		if mint == nil {
			continue
		}
		if ret == nil {
			merged := common.NewMultiAsset[common.MultiAssetTypeMint](nil)
			ret = &merged
		}
		ret.Add(mint)
	}
	return ret
}

// dijkstraDirectDepositsTotal sums the direct deposits (body key 25) of every
// transaction level.
func dijkstraDirectDepositsTotal(tx common.Transaction) *big.Int {
	ret := new(big.Int)
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return ret
	}
	for _, amount := range dijkstraTx.Body.TxDirectDeposits {
		ret.Add(ret, new(big.Int).SetUint64(amount.Amount))
	}
	subTxs := dijkstraTx.Body.TxSubTransactions.Items()
	for idx := range subTxs {
		for _, amount := range subTxs[idx].Body.TxDirectDeposits {
			ret.Add(ret, new(big.Int).SetUint64(amount.Amount))
		}
	}
	return ret
}

// dijkstraProducedAdjustmentTransaction adds batch deposits and donations to
// the produced side of value conservation.
//
// Cardano's localProducedValue (Cardano.Ledger.Dijkstra.UTxO) sums a body's
// outputs, treasury donation, proposal deposits, burned multi-assets and
// direct deposits; dijkstraProducedValue applies it to the top-level body and
// to every sub-transaction body, then adds the fee once. Direct deposits are
// an independent produced-side term, disjoint from the proposal deposits and
// treasury donations dijkstraBatchTransaction already folds, so counting them
// as well cannot double-count either. Donations are included here after their
// Plutus compatibility check has run at each transaction level.
//
// conway.UtxoValidateValueNotConservedUtxo derives its produced coin total
// from Outputs(), Fee(), certificate deposits, ProposalProcedures() and
// Donation(), and has no direct deposit term. Both batch totals are therefore
// carried on Fee(), the produced-side term with no other meaning inside that
// rule. Donation() is suppressed because its Plutus gate was checked per level.
type dijkstraProducedAdjustmentTransaction struct {
	common.Transaction
	directDeposits *big.Int
	donations      *big.Int
}

func (t dijkstraProducedAdjustmentTransaction) Fee() *big.Int {
	ret := new(big.Int).Set(t.directDeposits)
	ret.Add(ret, t.donations)
	if fee := t.Transaction.Fee(); fee != nil {
		ret.Add(ret, fee)
	}
	return ret
}

func (t dijkstraProducedAdjustmentTransaction) Donation() *big.Int {
	return nil
}

// UtxoValidateTreasuryDonationScripts rejects a treasury donation at a
// transaction level whose needed scripts include Plutus V1 or V2, which have no
// donation field. cardano-ledger raises this as a script-context translation
// failure while collecting scripts, for phase-2-invalid transactions as well,
// so it runs regardless of the validity flag.
func UtxoValidateTreasuryDonationScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return nil
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := conway.ValidateTreasuryDonationScriptCompatibility(
			level, ls,
		); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateValueNotConservedUtxo balances consumed against produced value
// across every transaction level. A sub-transaction's inputs, outputs,
// withdrawals, certificates, mints, proposal deposits, treasury donation and
// direct deposits all count towards the enclosing transaction's balance.
// The production rule list skips it for phase-2-invalid transactions, which
// change no ledger state that affects conservation. The treasury donation's
// script compatibility is checked separately by
// UtxoValidateTreasuryDonationScripts, which does not skip them.
func UtxoValidateValueNotConservedUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	view := dijkstraBatchView(tx)
	directDeposits := dijkstraDirectDepositsTotal(tx)
	donations := new(big.Int)
	if dijkstraTx, ok := tx.(*DijkstraTransaction); ok {
		for _, level := range dijkstraTransactionLevels(dijkstraTx) {
			if donation := level.Donation(); donation != nil {
				donations.Add(donations, donation)
			}
		}
	}
	if directDeposits.Sign() > 0 || donations.Sign() > 0 {
		view = dijkstraProducedAdjustmentTransaction{
			Transaction:    view,
			directDeposits: directDeposits,
			donations:      donations,
		}
	}
	return conway.UtxoValidateValueNotConservedUtxo(
		view,
		slot,
		ls,
		tmpPparams,
	)
}

// UtxoValidateValueNotConservedLegacyModeUtxo repeats value conservation for
// the top-level body alone when the transaction is in Plutus legacy mode.
// The sub-transactions are removed, and the body is judged against the pool,
// stake and DRep state as the sub-transactions left it, so a pool a
// sub-transaction already registered owes no second deposit and a credential
// a sub-transaction registered can be deregistered at the top level. Legacy-mode scripts cannot see
// the sub-transactions, so the top-level body must balance on its own.
// Like UtxoValidateValueNotConservedUtxo, the production rule list skips it
// for phase-2-invalid transactions.
func UtxoValidateValueNotConservedLegacyModeUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return nil
	}
	subTxs := dijkstraTx.Body.TxSubTransactions.Items()
	if len(subTxs) == 0 {
		// Without sub-transactions the batch check already covers exactly
		// the top-level body; script resolution is not needed.
		return nil
	}
	levels, _, err := dijkstraScriptLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	if !dijkstraPlutusLegacyMode(levels[len(levels)-1]) {
		return nil
	}
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	directDeposits := new(big.Int)
	for _, amount := range dijkstraTx.Body.TxDirectDeposits {
		directDeposits.Add(directDeposits, new(big.Int).SetUint64(amount.Amount))
	}
	donations := new(big.Int)
	if donation := dijkstraTx.Body.Donation(); donation != nil {
		donations.Set(donation)
	}
	var view common.Transaction = dijkstraTx
	if directDeposits.Sign() > 0 || donations.Sign() > 0 {
		view = dijkstraProducedAdjustmentTransaction{
			Transaction:    dijkstraTx,
			directDeposits: directDeposits,
			donations:      donations,
		}
	}
	effects, err := dijkstraTx.LedgerEffectLevels()
	if err != nil {
		return err
	}
	state := common.NewBlockLedgerStateAt(ls, slot)
	for _, level := range effects[:len(effects)-1] {
		if err := state.ApplyCertificateDepositLevel(level, pp); err != nil {
			return err
		}
		if err := state.ApplyPoolCertificates(
			level.Body.Certificates(),
		); err != nil {
			return err
		}
	}
	err = conway.UtxoValidateValueNotConservedUtxo(
		view,
		slot,
		state,
		tmpPparams,
	)
	var notConserved shelley.ValueNotConservedUtxoError
	if errors.As(err, &notConserved) {
		return ValueNotConservedInLegacyModeError{
			Consumed: notConserved.Consumed,
			Produced: notConserved.Produced,
		}
	}
	return err
}

// UtxoValidateBadInputsUtxo requires every transaction level's inputs to
// resolve against the UTxO set.
func UtxoValidateBadInputsUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateBadInputsUtxo(tx, slot, ls, pp)
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := conway.UtxoValidateBadInputsUtxo(level, slot, ls, pp); err != nil {
			return err
		}
		for _, refInput := range level.ReferenceInputs() {
			if ls == nil {
				return common.ReferenceInputResolutionError{
					Input: refInput,
					Err: errors.New(
						"ledger state is required to resolve reference input",
					),
				}
			}
			utxo, err := ls.UtxoById(refInput)
			if err != nil {
				return common.ReferenceInputResolutionError{
					Input: refInput,
					Err:   err,
				}
			}
			if utxo.Output == nil {
				return common.ReferenceInputResolutionError{
					Input: refInput,
					Err:   errors.New("resolved UTxO has nil output"),
				}
			}
		}
	}
	return nil
}

// UtxoValidateOutsideValidityIntervalUtxo applies SUBUTXO's interval check to
// every sub-transaction before checking the enclosing transaction.
func UtxoValidateOutsideValidityIntervalUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateOutsideValidityIntervalUtxo(tx, slot, ls, pp)
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := conway.UtxoValidateOutsideValidityIntervalUtxo(
			level, slot, ls, pp,
		); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateOutsideForecast checks each Dijkstra child with its own upper
// validity bound and redeemer set, then checks the enclosing transaction.
func UtxoValidateOutsideForecast(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	validate := func(level common.Transaction) error {
		err := common.UtxoValidateOutsideForecast(level, slot, ls, pp)
		var outsideForecast *common.OutsideForecastError
		if errors.As(err, &outsideForecast) {
			outsideForecast.Type = 16
		}
		return err
	}
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return validate(tx)
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := validate(level); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateInputSetEmptyUtxo enforces the non-empty input predicate for
// each child SUBUTXO and the enclosing UTXO transition.
func UtxoValidateInputSetEmptyUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateInputSetEmptyUtxo(tx, slot, ls, pp)
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := conway.UtxoValidateInputSetEmptyUtxo(level, slot, ls, pp); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateNoDuplicateInputs rejects an input spent by more than one
// transaction level, which would otherwise count towards consumed value once
// per level. The production rule list skips it for phase-2-invalid
// transactions: their sub-transactions leave the UTxO unchanged, so no input
// is spent twice.
func UtxoValidateNoDuplicateInputs(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return conway.UtxoValidateNoDuplicateInputs(
		dijkstraBatchView(tx),
		slot,
		ls,
		pp,
	)
}

// UtxoValidateWrongNetwork checks every transaction level's output addresses
// against the ledger network.
func UtxoValidateWrongNetwork(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return conway.UtxoValidateWrongNetwork(
		dijkstraBatchView(tx),
		slot,
		ls,
		pp,
	)
}

// UtxoValidateOutputBootAddrAttrsTooBig checks every transaction level's
// bootstrap output addresses.
func UtxoValidateOutputBootAddrAttrsTooBig(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return conway.UtxoValidateOutputBootAddrAttrsTooBig(
		dijkstraBatchView(tx),
		slot,
		ls,
		pp,
	)
}

type batchWithdrawal struct {
	address    common.Address
	rawAddress []byte
	credential common.Credential
	amount     *big.Int
}

// UtxoValidateBatchWithdrawals rejects a Dijkstra transaction when the total
// withdrawal for an account across the entire batch exceeds its original
// reward-account balance. In Plutus legacy mode the top-level withdrawal is
// excluded from the sum. This is unconditional: phase-2-invalid transactions
// still undergo this UTXOW check.
func UtxoValidateBatchWithdrawals(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return nil
	}

	subBodies := common.SubTransactionBodiesFromTransaction(dijkstraTx)
	hasWithdrawals := len(dijkstraTx.Body.Withdrawals()) > 0
	for _, body := range subBodies {
		if len(body.Withdrawals()) > 0 {
			hasWithdrawals = true
			break
		}
	}
	if !hasWithdrawals {
		// Legacy-mode detection resolves script witnesses, which can fail
		// on inputs the input rules already reject; a batch without
		// withdrawals must not surface those failures here.
		return nil
	}

	// In legacy mode only sub-transaction withdrawals are bounded by the
	// original balance. The top-level withdrawal is checked against the
	// threaded account state by UtxoValidateWithdrawals, where it must
	// equal the balance including sub-transaction effects, or be zero.
	legacyWithdrawalMode, err := dijkstraLegacyWithdrawalMode(dijkstraTx, ls)
	if err != nil {
		return err
	}
	bodies := make([]common.TransactionBody, 0, 1+len(subBodies))
	if !legacyWithdrawalMode {
		bodies = append(bodies, &dijkstraTx.Body)
	}
	bodies = append(bodies, subBodies...)

	withdrawals := make(map[string]batchWithdrawal)
	for _, body := range bodies {
		bodyWithdrawals := body.Withdrawals()
		if len(bodyWithdrawals) == 0 {
			continue
		}
		if err := common.ValidateWithdrawalAddresses(bodyWithdrawals); err != nil {
			return err
		}
		for address, amount := range bodyWithdrawals {
			credential, err := address.RewardAccountCredential()
			if err != nil {
				return err
			}
			rawAddress, err := address.Bytes()
			if err != nil {
				return fmt.Errorf("encode batch withdrawal address: %w", err)
			}
			key := string(rawAddress)
			entry, exists := withdrawals[key]
			if !exists {
				entry = batchWithdrawal{
					address:    *address,
					rawAddress: rawAddress,
					credential: credential,
					amount:     new(big.Int),
				}
			}
			if amount != nil {
				entry.amount.Add(entry.amount, amount)
			}
			withdrawals[key] = entry
		}
	}

	if len(withdrawals) == 0 {
		return nil
	}
	if ls == nil {
		return errors.New(
			"ledger state is required for batch withdrawal validation",
		)
	}

	mismatches := make(map[cbor.ByteString][]uint64)
	for _, withdrawal := range withdrawals {
		balance, err := ls.RewardAccountBalance(withdrawal.credential)
		if err != nil {
			return err
		}
		if balance == nil {
			return shelley.WithdrawalFromUnregisteredRewardAccountError{
				RewardAddress: withdrawal.address,
			}
		}
		expected := *balance
		expectedAmount := new(big.Int).SetUint64(expected)
		if withdrawal.amount.Cmp(expectedAmount) <= 0 {
			continue
		}
		if !withdrawal.amount.IsUint64() {
			return fmt.Errorf(
				"batch withdrawal amount for %x exceeds uint64",
				withdrawal.rawAddress,
			)
		}
		mismatches[cbor.NewByteString(withdrawal.rawAddress)] = []uint64{
			withdrawal.amount.Uint64(),
			expected,
		}
	}
	if len(mismatches) == 0 {
		return nil
	}
	return WithdrawalsExceedAccountBalanceError{Withdrawals: mismatches}
}

// dijkstraAccountBalanceIntervalContains reports whether balance satisfies
// interval. cardano-ledger's accountBalanceIntervalContains
// (Cardano.Ledger.Dijkstra.Rules.Entities) reads the lower bound as inclusive
// and the upper bound as exclusive. An interval with no bound at all is
// unsatisfiable rather than vacuously true: the wire decoder rejects that
// shape, and a directly constructed one asserts nothing.
func dijkstraAccountBalanceIntervalContains(
	balance uint64,
	interval *DijkstraAccountBalanceInterval,
) bool {
	if interval == nil {
		return false
	}
	if interval.Exact != nil {
		return balance == *interval.Exact
	}
	if interval.LowerBound == nil && interval.UpperBound == nil {
		return false
	}
	if interval.LowerBound != nil && balance < *interval.LowerBound {
		return false
	}
	if interval.UpperBound != nil && balance >= *interval.UpperBound {
		return false
	}
	return true
}

func dijkstraCompareCredentials(a, b common.Credential) int {
	if a.CredType != b.CredType {
		if a.CredType < b.CredType {
			return -1
		}
		return 1
	}
	return bytes.Compare(a.Credential[:], b.Credential[:])
}

// dijkstraValidateAccountBalanceIntervals checks one transaction level's
// intervals against the reward-account balances in ls. Failures are collected
// per category and reported in cardano-ledger's order, missing accounts
// before out-of-range balances, with credentials sorted so a level with more
// than one failure produces the same error on every run.
type dijkstraAccountKey struct {
	typeID uint
	hash   common.CredentialHash
}

type dijkstraAccountBalance struct {
	registered bool
	balance    uint64
	// assets and whitelisted hold CIP-0159 Phase 2 native-asset account state
	// threaded through this transaction's levels. assetsLoaded is false until
	// the ledger state's whitelist has been consulted (or a
	// whitelist-adjustment certificate in this transaction initialized it),
	// distinguishing "never loaded" from "loaded but empty".
	assets       map[dijkstraAssetKey]uint64
	whitelisted  map[dijkstraAssetKey]struct{}
	assetsLoaded bool
}

// dijkstraAssetKey identifies one native asset in a CIP-0159 account
// whitelist/balance map.
type dijkstraAssetKey struct {
	policy common.Blake2b224
	asset  string
}

type dijkstraAccountStateOverlay struct {
	ledgerState common.LedgerState
	accounts    map[dijkstraAccountKey]dijkstraAccountBalance
}

func newDijkstraAccountStateOverlay(
	ledgerState common.LedgerState,
) *dijkstraAccountStateOverlay {
	return &dijkstraAccountStateOverlay{
		ledgerState: ledgerState,
		accounts:    make(map[dijkstraAccountKey]dijkstraAccountBalance),
	}
}

func dijkstraAccountKeyFor(credential common.Credential) dijkstraAccountKey {
	return dijkstraAccountKey{
		typeID: credential.CredType,
		hash:   credential.Credential,
	}
}

func (s *dijkstraAccountStateOverlay) account(
	credential common.Credential,
) (dijkstraAccountBalance, error) {
	key := dijkstraAccountKeyFor(credential)
	if account, ok := s.accounts[key]; ok {
		return account, nil
	}
	if s.ledgerState == nil {
		return dijkstraAccountBalance{}, errors.New(
			"ledger state is required for Dijkstra account validation",
		)
	}
	balance, err := s.ledgerState.RewardAccountBalance(credential)
	if err != nil {
		return dijkstraAccountBalance{}, err
	}
	account := dijkstraAccountBalance{}
	if balance != nil {
		account.registered = true
		account.balance = *balance
	}
	if whitelistState, ok := common.AccountWhitelistStateFor(s.ledgerState); ok {
		assetBalances, err := whitelistState.AccountAssetBalances(credential)
		if err != nil {
			return dijkstraAccountBalance{}, err
		}
		account.assets = make(map[dijkstraAssetKey]uint64, len(assetBalances))
		account.whitelisted = make(
			map[dijkstraAssetKey]struct{},
			len(assetBalances),
		)
		for asset, assetBalance := range assetBalances {
			key := dijkstraAssetKey{
				policy: asset.PolicyId,
				asset:  asset.AssetName,
			}
			account.assets[key] = assetBalance
			account.whitelisted[key] = struct{}{}
		}
	}
	account.assetsLoaded = true
	s.accounts[key] = account
	return account, nil
}

func (s *dijkstraAccountStateOverlay) set(
	credential common.Credential,
	account dijkstraAccountBalance,
) {
	s.accounts[dijkstraAccountKeyFor(credential)] = account
}

func dijkstraAccountCredential(
	address *common.Address,
) (common.Credential, error) {
	if address == nil {
		return common.Credential{}, errors.New("nil reward account address")
	}
	return address.RewardAccountCredential()
}

func validateDijkstraAccountAddressNetwork[V any](
	addresses map[cbor.ByteString]V,
	field string,
	networkID uint,
) error {
	if err := validateDijkstraAccountAddressMapKeys(addresses, field); err != nil {
		return err
	}
	var wrongNetwork []string
	for _, addressKey := range sortedDijkstraAccountAddresses(addresses) {
		address, err := dijkstraAddressFromKey(addressKey)
		if err != nil {
			return err
		}
		if address.NetworkId() != networkID {
			wrongNetwork = append(wrongNetwork, address.String())
		}
	}
	if len(wrongNetwork) > 0 {
		return WrongNetworkAccountAddressesError{
			Field:     field,
			NetworkID: networkID,
			Addresses: wrongNetwork,
		}
	}
	return nil
}

func validateDijkstraAccountBalanceIntervals(
	intervals DijkstraAccountBalanceIntervals,
	state *dijkstraAccountStateOverlay,
	networkID uint,
	starting bool,
) error {
	if len(intervals) == 0 {
		return nil
	}
	field := "account balance intervals"
	if starting {
		field = "starting account balance intervals"
	}
	if err := validateDijkstraAccountAddressNetwork(intervals, field, networkID); err != nil {
		return err
	}
	var missing []common.Credential
	var outside []AccountBalanceIntervalMismatch
	for _, addressKey := range sortedDijkstraAccountAddresses(intervals) {
		interval := intervals[addressKey]
		if interval == nil {
			return errors.New(
				"account balance intervals contains a nil interval",
			)
		}
		if err := validateDijkstraAccountBalanceInterval(interval); err != nil {
			return err
		}
		address, err := dijkstraAddressFromKey(addressKey)
		if err != nil {
			return err
		}
		credential, err := dijkstraAccountCredential(address)
		if err != nil {
			return err
		}
		account, err := state.account(credential)
		if err != nil {
			return err
		}
		if !account.registered {
			missing = append(missing, credential)
			continue
		}
		if !dijkstraAccountBalanceIntervalContains(account.balance, interval) {
			outside = append(outside, AccountBalanceIntervalMismatch{
				Credential: credential,
				Balance:    account.balance,
				Interval:   *interval,
			})
		}
	}
	if len(missing) > 0 {
		slices.SortFunc(missing, dijkstraCompareCredentials)
		return MissingAccountsInBalanceIntervalsError{
			Credentials: missing,
			Starting:    starting,
		}
	}
	if len(outside) > 0 {
		slices.SortFunc(
			outside,
			func(a, b AccountBalanceIntervalMismatch) int {
				return dijkstraCompareCredentials(a.Credential, b.Credential)
			},
		)
		return BalancesOutsideAccountBalanceIntervalsError{
			Mismatches: outside,
			Starting:   starting,
		}
	}
	return nil
}

func dijkstraLevelDirectDeposits(
	body common.TransactionBody,
) DijkstraDirectDeposits {
	switch body := body.(type) {
	case *DijkstraSubTransactionBody:
		return body.TxDirectDeposits
	case *DijkstraTransactionBody:
		return body.TxDirectDeposits
	default:
		return nil
	}
}

// dijkstraAssetWithdrawalsBody is the optional capability a Dijkstra
// transaction body implements to expose the CIP-0159 Phase 2 native-asset
// portion of its withdrawals, alongside the ADA-only Withdrawals() the
// shared common.TransactionBody interface requires.
type dijkstraAssetWithdrawalsBody interface {
	WithdrawalAssets() map[*common.Address]*common.MultiAsset[common.MultiAssetTypeOutput]
}

func dijkstraApplyAccountWithdrawals(
	body common.TransactionBody,
	state *dijkstraAccountStateOverlay,
) error {
	withdrawals := body.Withdrawals()
	for address, amount := range withdrawals {
		if amount == nil {
			continue
		}
		credential, err := dijkstraAccountCredential(address)
		if err != nil {
			return err
		}
		account, err := state.account(credential)
		if err != nil {
			return err
		}
		if !account.registered {
			continue
		}
		if !amount.IsUint64() || amount.Uint64() > account.balance {
			continue
		}
		account.balance -= amount.Uint64()
		state.set(credential, account)
	}
	assetBody, ok := body.(dijkstraAssetWithdrawalsBody)
	if !ok {
		return nil
	}
	for address, assets := range assetBody.WithdrawalAssets() {
		credential, err := dijkstraAccountCredential(address)
		if err != nil {
			return err
		}
		account, err := state.account(credential)
		if err != nil {
			return err
		}
		if !account.registered {
			continue
		}
		if err := dijkstraApplyAssetDelta(
			&account,
			credential,
			assets,
			false,
		); err != nil {
			return err
		}
		state.set(credential, account)
	}
	return nil
}

func dijkstraApplyAccountCertificates(
	body common.TransactionBody,
	state *dijkstraAccountStateOverlay,
	pp *DijkstraProtocolParameters,
) error {
	for _, cert := range body.Certificates() {
		var credential common.Credential
		var registered bool
		changes := false
		switch cert := cert.(type) {
		case *common.StakeRegistrationCertificate:
			credential, registered, changes = cert.StakeCredential, true, true
		case *common.RegistrationCertificate:
			credential, registered, changes = cert.StakeCredential, true, true
		case *common.StakeRegistrationDelegationCertificate:
			credential, registered, changes = cert.StakeCredential, true, true
		case *common.VoteRegistrationDelegationCertificate:
			credential, registered, changes = cert.StakeCredential, true, true
		case *common.StakeVoteRegistrationDelegationCertificate:
			credential, registered, changes = cert.StakeCredential, true, true
		case *common.StakeDeregistrationCertificate:
			credential, changes = cert.StakeCredential, true
		case *common.DeregistrationCertificate:
			credential, changes = cert.StakeCredential, true
		case *common.StakeCredentialAdjustWhitelistCertificate:
			if err := dijkstraApplyWhitelistAdjustment(cert, state, pp); err != nil {
				return err
			}
			continue
		}
		if changes {
			state.set(
				credential,
				dijkstraAccountBalance{registered: registered},
			)
		}
	}
	return nil
}

// dijkstraApplyWhitelistAdjustment applies a CIP-0159
// stake_credential_adjust_whitelist certificate to the account overlay: it
// requires the account to be registered, requires every removed asset's
// current balance in this transaction to be zero (the asset must be
// withdrawn in the same transaction before it can leave the whitelist, per
// CIP-0159), checks the deposit delta against
// accountWhitelistCostPerByte * the byte-size change of the whitelist, and
// then idempotently inserts/removes the certificate's assets.
func dijkstraApplyWhitelistAdjustment(
	cert *common.StakeCredentialAdjustWhitelistCertificate,
	state *dijkstraAccountStateOverlay,
	pp *DijkstraProtocolParameters,
) error {
	credential := cert.StakeCredential
	account, err := state.account(credential)
	if err != nil {
		return err
	}
	if !account.registered {
		return errors.New(
			"stake credential adjust whitelist certificate: account is not registered",
		)
	}
	if account.assets == nil {
		account.assets = make(map[dijkstraAssetKey]uint64)
	}
	if account.whitelisted == nil {
		account.whitelisted = make(map[dijkstraAssetKey]struct{})
	}
	if cert.RemoveFromWhitelist != nil {
		var rangeErr error
		cert.RemoveFromWhitelist.RangeUnordered(
			func(
				policyId common.Blake2b224,
				assetName []byte,
				_ common.MultiAssetTypeOutput,
			) bool {
				key := dijkstraAssetKey{
					policy: policyId,
					asset:  string(assetName),
				}
				if balance := account.assets[key]; balance != 0 {
					rangeErr = fmt.Errorf(
						"stake credential adjust whitelist certificate: "+
							"asset %x.%x has a non-zero balance of %d and "+
							"must be withdrawn before removal",
						policyId[:],
						assetName,
						balance,
					)
					return false
				}
				return true
			},
		)
		if rangeErr != nil {
			return rangeErr
		}
	}
	requiredDelta, err := dijkstraWhitelistDepositDelta(cert, pp)
	if err != nil {
		return err
	}
	if cert.DeltaCoin == nil || cert.DeltaCoin.Cmp(requiredDelta) != 0 {
		return fmt.Errorf(
			"stake credential adjust whitelist certificate: delta coin %v "+
				"does not match the required deposit delta %v",
			cert.DeltaCoin,
			requiredDelta,
		)
	}
	if cert.AddToWhitelist != nil {
		cert.AddToWhitelist.RangeUnordered(
			func(
				policyId common.Blake2b224,
				assetName []byte,
				_ common.MultiAssetTypeOutput,
			) bool {
				key := dijkstraAssetKey{
					policy: policyId,
					asset:  string(assetName),
				}
				account.whitelisted[key] = struct{}{}
				if _, ok := account.assets[key]; !ok {
					account.assets[key] = 0
				}
				return true
			},
		)
	}
	if cert.RemoveFromWhitelist != nil {
		cert.RemoveFromWhitelist.RangeUnordered(
			func(
				policyId common.Blake2b224,
				assetName []byte,
				_ common.MultiAssetTypeOutput,
			) bool {
				key := dijkstraAssetKey{
					policy: policyId,
					asset:  string(assetName),
				}
				delete(account.whitelisted, key)
				delete(account.assets, key)
				return true
			},
		)
	}
	account.assetsLoaded = true
	state.set(credential, account)
	return nil
}

// dijkstraWhitelistDepositDelta computes the required protocol-deposit delta
// for a whitelist adjustment: accountWhitelistCostPerByte multiplied by the
// signed byte-size change the adjustment makes to the account's whitelist,
// mirroring how minUTxOValue prices an output's multi-asset value. Checked
// (non-overflowing) arithmetic is used throughout.
//
// NOTE: CIP-0159 does not specify this calculation and cardano-ledger has not
// implemented accountWhitelistCostPerByte yet
// (https://github.com/blinklabs-io/gouroboros/issues/2669); this mirrors the
// existing minUTxOValue costing model as the closest documented analogue and
// may need to change once an authoritative calculation exists.
func dijkstraWhitelistDepositDelta(
	cert *common.StakeCredentialAdjustWhitelistCertificate,
	pp *DijkstraProtocolParameters,
) (*big.Int, error) {
	addSize, err := dijkstraMultiAssetByteSize(cert.AddToWhitelist)
	if err != nil {
		return nil, err
	}
	removeSize, err := dijkstraMultiAssetByteSize(cert.RemoveFromWhitelist)
	if err != nil {
		return nil, err
	}
	costPerByte := new(big.Int).SetUint64(pp.AccountWhitelistCostPerByte)
	added := new(big.Int).Mul(new(big.Int).SetUint64(addSize), costPerByte)
	removed := new(big.Int).Mul(new(big.Int).SetUint64(removeSize), costPerByte)
	return new(big.Int).Sub(added, removed), nil
}

func dijkstraMultiAssetByteSize(
	assets *common.MultiAsset[common.MultiAssetTypeOutput],
) (uint64, error) {
	if assets == nil {
		return 0, nil
	}
	size, err := assets.EncodedSize()
	if err != nil {
		return 0, err
	}
	if size < 0 {
		return 0, errors.New("multiasset encoded size is negative")
	}
	return uint64(size), nil // #nosec G115 -- checked non-negative above
}

func dijkstraApplyDirectDeposits(
	deposits DijkstraDirectDeposits,
	state *dijkstraAccountStateOverlay,
	networkID uint,
) error {
	if len(deposits) == 0 {
		return nil
	}
	if err := validateDijkstraAccountAddressNetwork(
		map[cbor.ByteString]DijkstraValue(deposits),
		"direct deposits",
		networkID,
	); err != nil {
		return err
	}
	var missing []common.Credential
	credentials := make(map[cbor.ByteString]common.Credential, len(deposits))
	for _, addressKey := range sortedDijkstraAccountAddresses(deposits) {
		address, err := dijkstraAddressFromKey(addressKey)
		if err != nil {
			return err
		}
		credential, err := dijkstraAccountCredential(address)
		if err != nil {
			return err
		}
		credentials[addressKey] = credential
		account, err := state.account(credential)
		if err != nil {
			return err
		}
		if !account.registered {
			missing = append(missing, credential)
		}
	}
	if len(missing) > 0 {
		slices.SortFunc(missing, dijkstraCompareCredentials)
		return DirectDepositAccountsMissingError{Credentials: missing}
	}
	for addressKey, value := range deposits {
		credential := credentials[addressKey]
		account, err := state.account(credential)
		if err != nil {
			return err
		}
		if value.Amount > ^uint64(0)-account.balance {
			return errors.New("direct deposit overflows reward account balance")
		}
		account.balance += value.Amount
		if err := dijkstraApplyAssetDelta(
			&account,
			credential,
			value.Assets,
			true,
		); err != nil {
			return err
		}
		state.set(credential, account)
	}
	return nil
}

// dijkstraApplyAssetDelta credits (credit=true) or debits (credit=false)
// assets to/from account's per-asset balances, rejecting an asset that is
// not in the account's CIP-0159 whitelist, a quantity that overflows
// uint64, and — when debiting — a quantity larger than the account's
// current balance of that asset.
func dijkstraApplyAssetDelta(
	account *dijkstraAccountBalance,
	credential common.Credential,
	assets *common.MultiAsset[common.MultiAssetTypeOutput],
	credit bool,
) error {
	if assets == nil || assets.PolicyCount() == 0 {
		return nil
	}
	if account.assets == nil {
		account.assets = make(map[dijkstraAssetKey]uint64)
	}
	var rangeErr error
	assets.RangeUnordered(
		func(
			policyId common.Blake2b224,
			assetName []byte,
			quantity common.MultiAssetTypeOutput,
		) bool {
			if quantity == nil || !quantity.IsUint64() {
				rangeErr = errors.New(
					"account asset amount must be a non-negative uint64",
				)
				return false
			}
			key := dijkstraAssetKey{policy: policyId, asset: string(assetName)}
			if _, ok := account.whitelisted[key]; !ok {
				rangeErr = AssetNotWhitelistedError{
					Credential: credential,
					PolicyId:   policyId,
					AssetName:  assetName,
				}
				return false
			}
			amount := quantity.Uint64()
			current := account.assets[key]
			if credit {
				if amount > ^uint64(0)-current {
					rangeErr = errors.New(
						"direct deposit overflows account asset balance",
					)
					return false
				}
				account.assets[key] = current + amount
				return true
			}
			if amount > current {
				rangeErr = InsufficientAccountAssetBalanceError{
					Credential: credential,
					PolicyId:   policyId,
					AssetName:  assetName,
					Requested:  amount,
					Available:  current,
				}
				return false
			}
			account.assets[key] = current - amount
			return true
		},
	)
	return rangeErr
}

func dijkstraApplyAccountLevel(
	body common.TransactionBody,
	state *dijkstraAccountStateOverlay,
	networkID uint,
	pp *DijkstraProtocolParameters,
) error {
	deposits := dijkstraLevelDirectDeposits(body)
	if err := validateDijkstraAccountAddressNetwork(
		map[cbor.ByteString]DijkstraValue(deposits),
		"direct deposits",
		networkID,
	); err != nil && len(deposits) > 0 {
		return err
	}
	if err := dijkstraApplyAccountWithdrawals(body, state); err != nil {
		return err
	}
	if err := dijkstraApplyAccountCertificates(body, state, pp); err != nil {
		return err
	}
	return dijkstraApplyDirectDeposits(deposits, state, networkID)
}

// UtxoValidateAccountBalanceIntervals validates Dijkstra direct deposits,
// ordinary account-balance intervals, and top-level starting intervals using
// the account state threaded through subtransactions in ledger order.
func UtxoValidateAccountBalanceIntervals(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return nil
	}
	networkID := uint(0)
	if ls != nil {
		networkID = ls.NetworkId()
	}
	dijkstraParams, err := dijkstraPparams(pp)
	if err != nil {
		return err
	}
	state := newDijkstraAccountStateOverlay(ls)
	subTxs := dijkstraTx.Body.TxSubTransactions.Items()
	for idx := range subTxs {
		body := &subTxs[idx].Body
		if len(body.TxDirectDeposits) > 0 ||
			len(body.TxAccountBalanceIntervals) > 0 {
			if ls == nil {
				return errors.New(
					"ledger state is required for Dijkstra account validation",
				)
			}
		}
		if len(body.TxDirectDeposits) > 0 {
			if err := validateDijkstraAccountAddressNetwork(
				map[cbor.ByteString]DijkstraValue(body.TxDirectDeposits),
				"direct deposits",
				networkID,
			); err != nil {
				return err
			}
		}
		if err := validateDijkstraAccountBalanceIntervals(
			body.TxAccountBalanceIntervals,
			state,
			networkID,
			false,
		); err != nil {
			return err
		}
		if err := dijkstraApplyAccountLevel(body, state, networkID, dijkstraParams); err != nil {
			return err
		}
	}
	if ls == nil && (len(dijkstraTx.Body.TxDirectDeposits) > 0 ||
		len(dijkstraTx.Body.TxBalanceIntervals) > 0 ||
		len(dijkstraTx.Body.TxStartingBalanceIntervals) > 0) {
		return errors.New(
			"ledger state is required for Dijkstra account validation",
		)
	}
	if len(dijkstraTx.Body.TxDirectDeposits) > 0 {
		if err := validateDijkstraAccountAddressNetwork(
			map[cbor.ByteString]DijkstraValue(dijkstraTx.Body.TxDirectDeposits),
			"direct deposits",
			networkID,
		); err != nil {
			return err
		}
	}
	if err := validateDijkstraAccountBalanceIntervals(
		dijkstraTx.Body.TxBalanceIntervals,
		state,
		networkID,
		false,
	); err != nil {
		return err
	}
	if err := validateDijkstraAccountBalanceIntervals(
		dijkstraTx.Body.TxStartingBalanceIntervals,
		newDijkstraAccountStateOverlay(ls),
		networkID,
		true,
	); err != nil {
		return err
	}
	return dijkstraApplyAccountLevel(&dijkstraTx.Body, state, networkID, dijkstraParams)
}

func UtxoValidateUnelectedCommitteeVoters(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return validateDijkstraConwayGovernanceLevels(tx, slot, ls, pp, func(
		level common.Transaction,
		levelSlot uint64,
		state common.LedgerState,
		params common.ProtocolParameters,
	) error {
		return conway.UtxoValidateUnelectedCommitteeVoters(
			level,
			levelSlot,
			dijkstraCommitteeCredentialState(state),
			params,
		)
	})
}

func UtxoValidatePlutusScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidatePlutusScripts(tx, slot, ls, tmpPparams)
	}
	levels, available, err := dijkstraScriptLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	if err := validateDijkstraPlutusScriptLevels(
		levels,
		available,
	); err != nil {
		return err
	}
	_, err = evaluateDijkstraPlutusLevels(
		levels,
		available,
		ls,
		tmpPparams,
		nil,
	)
	return common.ValidatePlutusScriptResult(tx, err)
}

// validateDijkstraPlutusScriptLevels applies the structural script checks
// that precede script execution: no Plutus V1-V3 script in a
// sub-transaction, a script for every required purpose, and a redeemer for
// exactly the purposes a Plutus script serves.
func validateDijkstraPlutusScriptLevels(
	levels []dijkstraScriptLevel,
	available map[common.ScriptHash]common.Script,
) error {
	for _, level := range levels {
		if level.subTxIndex == nil {
			continue
		}
		for _, candidate := range level.view.Needed {
			version, ok := common.PlutusScriptVersion(candidate)
			if ok && version < 3 {
				return UnsupportedScriptInSubtransactionError{
					Version:             version,
					SubtransactionIndex: *level.subTxIndex,
					TransactionId:       level.tx.Id(),
				}
			}
		}
	}
	for _, level := range levels {
		for _, required := range dijkstraRequiredScriptPurposes(level) {
			hash := required.purpose.ScriptHash()
			if _, ok := available[hash]; !ok {
				return common.MissingScriptWitnessesError{ScriptHash: hash}
			}
		}
	}
	for _, level := range levels {
		if err := validateDijkstraPlutusRedeemers(
			level,
			available,
		); err != nil {
			return err
		}
	}
	return nil
}

type dijkstraRequiredScriptPurpose struct {
	key     common.RedeemerKey
	purpose script.ScriptPurpose
}

func dijkstraRequiredPlutusPurposes(
	level dijkstraScriptLevel,
	available map[common.ScriptHash]common.Script,
) []dijkstraRequiredScriptPurpose {
	allPurposes := dijkstraRequiredScriptPurposes(level)
	ret := make([]dijkstraRequiredScriptPurpose, 0, len(allPurposes))
	for _, required := range allPurposes {
		candidate, ok := available[required.purpose.ScriptHash()]
		if !ok {
			continue
		}
		if _, ok := common.PlutusScriptVersion(candidate); !ok {
			continue
		}
		ret = append(ret, required)
	}
	return ret
}

// dijkstraRequiredScriptPurposes lists the script purposes one transaction
// level defines, with the redeemer pointer each one requires.
//
// The walk itself is script.ScriptPurposes, shared with neededScripts and
// script.ValidateRequiredRedeemers. Dijkstra kept its own copy of the six-way
// purpose walk until issue #2250; a second list is how a purpose comes to be
// enforced in one place and not the other, which is the defect that issue
// records for the non-spending purposes.
func dijkstraRequiredScriptPurposes(
	level dijkstraScriptLevel,
) []dijkstraRequiredScriptPurpose {
	purposes := script.ScriptPurposes(level.tx, level.view.ResolvedInputs)
	ret := make([]dijkstraRequiredScriptPurpose, 0, len(purposes))
	for _, needed := range purposes {
		ret = append(ret, dijkstraRequiredScriptPurpose{
			key:     needed.Key,
			purpose: needed.Purpose,
		})
	}
	return ret
}

func validateDijkstraPlutusRedeemers(
	level dijkstraScriptLevel,
	available map[common.ScriptHash]common.Script,
) error {
	requiredPurposes := dijkstraRequiredPlutusPurposes(level, available)
	required := make(map[common.RedeemerKey]struct{}, len(requiredPurposes))
	for _, purpose := range requiredPurposes {
		required[purpose.key] = struct{}{}
	}
	provided := make(map[common.RedeemerKey]struct{})
	if wits := level.tx.Witnesses(); wits != nil {
		if redeemers := wits.Redeemers(); redeemers != nil {
			for key := range redeemers.Iter() {
				provided[key] = struct{}{}
				if _, ok := required[key]; !ok {
					return conway.ExtraRedeemerError{RedeemerKey: key}
				}
			}
		}
	}
	for _, purpose := range requiredPurposes {
		if _, ok := provided[purpose.key]; ok {
			continue
		}
		return conway.MissingRedeemerForScriptError{
			ScriptHash: purpose.purpose.ScriptHash(),
			Tag:        purpose.key.Tag,
			Index:      purpose.key.Index,
		}
	}
	return nil
}

func dijkstraPlutusV4RedeemerKeys(
	level dijkstraScriptLevel,
	available map[common.ScriptHash]common.Script,
) (map[common.RedeemerKey]struct{}, error) {
	ret := make(map[common.RedeemerKey]struct{})
	wits := level.tx.Witnesses()
	if wits == nil || wits.Redeemers() == nil {
		return ret, nil
	}
	for key := range wits.Redeemers().Iter() {
		purpose, err := dijkstraPurposeForKey(level, key)
		if err != nil {
			return nil, conway.ExtraRedeemerError{RedeemerKey: key}
		}
		if _, ok := available[purpose.ScriptHash()].(common.PlutusV4Script); ok {
			ret[key] = struct{}{}
		}
	}
	return ret, nil
}

func validateDijkstraPlutusV4Scripts(
	level dijkstraScriptLevel,
	pp *conway.ConwayProtocolParameters,
	available map[common.ScriptHash]common.Script,
	keys map[common.RedeemerKey]struct{},
	budget *common.ExUnits,
) (map[common.RedeemerKey]common.PlutusScriptEvaluation, error) {
	used := make(map[common.RedeemerKey]common.PlutusScriptEvaluation)
	if len(keys) == 0 {
		return used, nil
	}
	wits := level.tx.Witnesses()
	if wits == nil {
		return used, nil
	}
	redeemers := wits.Redeemers()
	if redeemers == nil {
		return used, nil
	}
	evalContext, err := common.PooledEvalContext(
		lang.LanguageVersionV4,
		pp.ProtocolVersion.Major,
		pp.CostModels[3],
	)
	if err != nil {
		return nil, fmt.Errorf("build Plutus V4 evaluation context: %w", err)
	}
	for key, value := range redeemers.Iter() {
		if _, ok := keys[key]; !ok {
			continue
		}
		purpose, err := dijkstraPurposeForKey(level, key)
		if err != nil {
			return nil, conway.ExtraRedeemerError{RedeemerKey: key}
		}
		candidate, ok := available[purpose.ScriptHash()].(common.PlutusV4Script)
		if !ok {
			return nil, common.MissingScriptWitnessesError{
				ScriptHash: purpose.ScriptHash(),
			}
		}
		scriptContext, err := dijkstraPlutusV4Context(
			level,
			purpose,
			key,
			value,
		)
		if err != nil {
			return nil, conway.ScriptContextConstructionError{Err: err}
		}
		units := value.ExUnits
		if budget != nil {
			units = *budget
		}
		usedUnits, logs, err := candidate.EvaluateContextWithLogs(
			context.Background(),
			scriptContext,
			units,
			evalContext,
		)
		if err != nil {
			return used, conway.PlutusScriptFailedError{
				ScriptHash: purpose.ScriptHash(),
				Tag:        key.Tag,
				Index:      key.Index,
				Err:        err,
				Logs:       logs,
			}
		}
		used[key] = common.PlutusScriptEvaluation{
			ExUnits: usedUnits,
			Logs:    logs,
		}
	}
	return used, nil
}

type transactionWithAvailablePlutusScripts struct {
	common.Transaction
	available map[common.ScriptHash]common.Script
}

func (t transactionWithAvailablePlutusScripts) Witnesses() common.TransactionWitnessSet {
	return witnessSetWithAvailablePlutusScripts{
		TransactionWitnessSet: t.Transaction.Witnesses(),
		available:             t.available,
	}
}

type witnessSetWithAvailablePlutusScripts struct {
	common.TransactionWitnessSet
	available map[common.ScriptHash]common.Script
}

func (w witnessSetWithAvailablePlutusScripts) Vkey() []common.VkeyWitness {
	if w.TransactionWitnessSet == nil {
		return nil
	}
	return w.TransactionWitnessSet.Vkey()
}

func (w witnessSetWithAvailablePlutusScripts) NativeScripts() []common.NativeScript {
	if w.TransactionWitnessSet == nil {
		return nil
	}
	return w.TransactionWitnessSet.NativeScripts()
}

func (w witnessSetWithAvailablePlutusScripts) Bootstrap() []common.BootstrapWitness {
	if w.TransactionWitnessSet == nil {
		return nil
	}
	return w.TransactionWitnessSet.Bootstrap()
}

func (w witnessSetWithAvailablePlutusScripts) PlutusData() []common.Datum {
	if w.TransactionWitnessSet == nil {
		return nil
	}
	return w.TransactionWitnessSet.PlutusData()
}

func (w witnessSetWithAvailablePlutusScripts) Redeemers() common.TransactionWitnessRedeemers {
	if w.TransactionWitnessSet == nil {
		return nil
	}
	return w.TransactionWitnessSet.Redeemers()
}

func (w witnessSetWithAvailablePlutusScripts) PlutusV1Scripts() []common.PlutusV1Script {
	ret := make([]common.PlutusV1Script, 0)
	for _, candidate := range w.available {
		if plutusScript, ok := candidate.(common.PlutusV1Script); ok {
			ret = append(ret, plutusScript)
		}
	}
	return ret
}

func (w witnessSetWithAvailablePlutusScripts) PlutusV2Scripts() []common.PlutusV2Script {
	ret := make([]common.PlutusV2Script, 0)
	for _, candidate := range w.available {
		if plutusScript, ok := candidate.(common.PlutusV2Script); ok {
			ret = append(ret, plutusScript)
		}
	}
	return ret
}

func (w witnessSetWithAvailablePlutusScripts) PlutusV3Scripts() []common.PlutusV3Script {
	ret := make([]common.PlutusV3Script, 0)
	for _, candidate := range w.available {
		if plutusScript, ok := candidate.(common.PlutusV3Script); ok {
			ret = append(ret, plutusScript)
		}
	}
	return ret
}

func (w witnessSetWithAvailablePlutusScripts) PlutusV4Scripts() []common.PlutusV4Script {
	ret := make([]common.PlutusV4Script, 0)
	for _, candidate := range w.available {
		if plutusScript, ok := candidate.(common.PlutusV4Script); ok {
			ret = append(ret, plutusScript)
		}
	}
	return ret
}

type transactionWithoutGuardingRedeemers struct {
	common.Transaction
}

type transactionWithoutRedeemers struct {
	common.Transaction
	excluded map[common.RedeemerKey]struct{}
	guarding bool
}

func (t transactionWithoutRedeemers) Witnesses() common.TransactionWitnessSet {
	wits := t.Transaction.Witnesses()
	if wits == nil {
		return nil
	}
	return witnessSetWithoutRedeemers{
		TransactionWitnessSet: wits,
		excluded:              t.excluded,
		guarding:              t.guarding,
	}
}

type witnessSetWithoutRedeemers struct {
	common.TransactionWitnessSet
	excluded map[common.RedeemerKey]struct{}
	guarding bool
}

func (w witnessSetWithoutRedeemers) PlutusV4Scripts() []common.PlutusV4Script {
	return common.PlutusV4ScriptsFromWitnessSet(w.TransactionWitnessSet)
}

func (w witnessSetWithoutRedeemers) Redeemers() common.TransactionWitnessRedeemers {
	redeemers := w.TransactionWitnessSet.Redeemers()
	if redeemers == nil {
		return nil
	}
	return filteredDijkstraRedeemers{
		TransactionWitnessRedeemers: redeemers,
		excluded:                    w.excluded,
		guarding:                    w.guarding,
	}
}

type filteredDijkstraRedeemers struct {
	common.TransactionWitnessRedeemers
	excluded map[common.RedeemerKey]struct{}
	guarding bool
}

func (r filteredDijkstraRedeemers) excludedKey(key common.RedeemerKey) bool {
	if r.guarding && key.Tag == common.RedeemerTagGuarding {
		return true
	}
	_, ok := r.excluded[key]
	return ok
}

func (r filteredDijkstraRedeemers) Indexes(tag common.RedeemerTag) []uint {
	ret := make([]uint, 0)
	for key := range r.Iter() {
		if key.Tag == tag {
			ret = append(ret, uint(key.Index))
		}
	}
	return ret
}

func (r filteredDijkstraRedeemers) Value(
	index uint,
	tag common.RedeemerTag,
) common.RedeemerValue {
	key := common.RedeemerKey{Tag: tag, Index: uint32(index)} // #nosec G115
	if r.excludedKey(key) {
		return common.RedeemerValue{}
	}
	return r.TransactionWitnessRedeemers.Value(index, tag)
}

func (r filteredDijkstraRedeemers) Iter() iter.Seq2[common.RedeemerKey, common.RedeemerValue] {
	return func(yield func(common.RedeemerKey, common.RedeemerValue) bool) {
		for key, value := range r.TransactionWitnessRedeemers.Iter() {
			if r.excludedKey(key) {
				continue
			}
			if !yield(key, value) {
				return
			}
		}
	}
}

func (t transactionWithoutGuardingRedeemers) Witnesses() common.TransactionWitnessSet {
	wits := t.Transaction.Witnesses()
	if wits == nil {
		return nil
	}
	return witnessSetWithoutGuardingRedeemers{TransactionWitnessSet: wits}
}

type witnessSetWithoutGuardingRedeemers struct {
	common.TransactionWitnessSet
}

func (w witnessSetWithoutGuardingRedeemers) PlutusV4Scripts() []common.PlutusV4Script {
	return common.PlutusV4ScriptsFromWitnessSet(w.TransactionWitnessSet)
}

func (w witnessSetWithoutGuardingRedeemers) Redeemers() common.TransactionWitnessRedeemers {
	redeemers := w.TransactionWitnessSet.Redeemers()
	if redeemers == nil {
		return nil
	}
	return redeemersWithoutGuarding{TransactionWitnessRedeemers: redeemers}
}

type redeemersWithoutGuarding struct {
	common.TransactionWitnessRedeemers
}

func (r redeemersWithoutGuarding) Indexes(tag common.RedeemerTag) []uint {
	if tag == common.RedeemerTagGuarding {
		return nil
	}
	return r.TransactionWitnessRedeemers.Indexes(tag)
}

func (r redeemersWithoutGuarding) Value(
	index uint,
	tag common.RedeemerTag,
) common.RedeemerValue {
	if tag == common.RedeemerTagGuarding {
		return common.RedeemerValue{}
	}
	return r.TransactionWitnessRedeemers.Value(index, tag)
}

func (r redeemersWithoutGuarding) Iter() iter.Seq2[common.RedeemerKey, common.RedeemerValue] {
	return func(yield func(common.RedeemerKey, common.RedeemerValue) bool) {
		for key, value := range r.TransactionWitnessRedeemers.Iter() {
			if key.Tag == common.RedeemerTagGuarding {
				continue
			}
			if !yield(key, value) {
				return
			}
		}
	}
}

func validateGuardingPlutusScripts(
	tx common.Transaction,
	ls common.LedgerState,
	pp *conway.ConwayProtocolParameters,
	availableScripts map[common.ScriptHash]common.Script,
	resolvedInputs []common.Utxo,
	budget *common.ExUnits,
) (map[common.RedeemerKey]common.PlutusScriptEvaluation, error) {
	used := make(map[common.RedeemerKey]common.PlutusScriptEvaluation)
	wits := tx.Witnesses()
	if wits == nil || wits.Redeemers() == nil {
		return used, nil
	}

	var txInfoV1 script.TxInfoV1
	// Cached so each redeemer reuses one PlutusData conversion of the TxInfo.
	var txInfoV1Cached *script.CachedTxInfo
	var txInfoV2 script.TxInfoV2
	var txInfoV2Cached *script.CachedTxInfo
	var txInfoV3 script.TxInfoV3
	var txInfoV3Cached *script.CachedTxInfo
	var txInfoV1Built, txInfoV2Built, txInfoV3Built bool

	for redeemerKey, redeemerValue := range wits.Redeemers().Iter() {
		if redeemerKey.Tag != common.RedeemerTagGuarding {
			continue
		}
		purpose, ok := dijkstraGuardingPurpose(tx, redeemerKey)
		if !ok {
			return nil, conway.ExtraRedeemerError{RedeemerKey: redeemerKey}
		}
		scriptHash := purpose.ScriptHash()
		plutusScript, ok := availableScripts[scriptHash]
		if !ok {
			return nil, common.MissingScriptWitnessesError{
				ScriptHash: scriptHash,
			}
		}
		if _, ok := plutusScript.(common.NativeScript); ok {
			return nil, conway.ExtraRedeemerError{RedeemerKey: redeemerKey}
		}
		if ls == nil {
			return nil, errors.New(
				"ledger state is required for Dijkstra guarding Plutus validation",
			)
		}

		units := redeemerValue.ExUnits
		if budget != nil {
			units = *budget
		}
		var execErr error
		var usedUnits common.ExUnits
		var logs []string
		switch s := plutusScript.(type) {
		case common.PlutusV4Script:
			// V4 guarding scripts are evaluated with the Dijkstra V4 context by
			// validateDijkstraPlutusV4Scripts.
			continue
		case common.PlutusV3Script:
			if !txInfoV3Built {
				if err := script.ValidatePlutusV3ReferenceInputs(
					tx,
					pp.ProtocolVersion.Major,
				); err != nil {
					return nil, conway.ScriptContextConstructionError{Err: err}
				}
				var err error
				txInfoV3, err = script.NewTxInfoV3FromTransaction(
					ls,
					transactionWithoutGuardingRedeemers{Transaction: tx},
					resolvedInputs,
					pp.ProtocolVersion.Major,
				)
				if err != nil {
					return nil, conway.ScriptContextConstructionError{Err: err}
				}
				txInfoV3Built = true
				txInfoV3Cached = script.NewCachedTxInfo(txInfoV3)
			}
			ctx := script.NewScriptContextV3(
				txInfoV3Cached,
				guardingRedeemer(redeemerKey, redeemerValue),
				purpose,
			)
			evalContext, err := common.PooledEvalContext(
				lang.LanguageVersionV3,
				pp.ProtocolVersion.Major,
				pp.CostModels[2],
			)
			if err != nil {
				return nil, fmt.Errorf("build evaluation context: %w", err)
			}
			usedUnits, logs, execErr = s.EvaluateContextWithLogs(
				context.Background(),
				ctx.ToPlutusData(),
				units,
				evalContext,
			)
		case common.PlutusV2Script:
			if !txInfoV2Built {
				var err error
				txInfoV2, err = script.NewTxInfoV2FromTransaction(
					ls,
					transactionWithoutGuardingRedeemers{Transaction: tx},
					resolvedInputs,
					script.StrictValidityUpperBoundForTransaction(tx),
					pp.ProtocolVersion.Major,
				)
				if err != nil {
					return nil, conway.ScriptContextConstructionError{Err: err}
				}
				txInfoV2Built = true
				txInfoV2Cached = script.NewCachedTxInfo(txInfoV2)
			}
			ctx := script.NewScriptContextV1V2(txInfoV2Cached, purpose)
			evalContext, err := common.PooledEvalContext(
				lang.LanguageVersionV2,
				pp.ProtocolVersion.Major,
				pp.CostModels[1],
			)
			if err != nil {
				return nil, fmt.Errorf("build evaluation context: %w", err)
			}
			var datum data.PlutusData
			usedUnits, logs, execErr = s.EvaluateContextWithLogs(
				context.Background(),
				datum,
				data.NormalizeShared(redeemerValue.Data.Data),
				ctx.ToPlutusData(),
				units,
				evalContext,
			)
		case common.PlutusV1Script:
			if !txInfoV1Built {
				var err error
				txInfoV1, err = script.NewTxInfoV1FromTransaction(
					ls,
					transactionWithoutGuardingRedeemers{Transaction: tx},
					resolvedInputs,
					script.StrictValidityUpperBoundForTransaction(tx),
					pp.ProtocolVersion.Major,
				)
				if err != nil {
					return nil, conway.ScriptContextConstructionError{Err: err}
				}
				txInfoV1Built = true
				txInfoV1Cached = script.NewCachedTxInfo(txInfoV1)
			}
			ctx := script.NewScriptContextV1V2(txInfoV1Cached, purpose)
			evalContext, err := common.PooledEvalContext(
				lang.LanguageVersionV1,
				pp.ProtocolVersion.Major,
				pp.CostModels[0],
			)
			if err != nil {
				return nil, fmt.Errorf("build evaluation context: %w", err)
			}
			var datum data.PlutusData
			usedUnits, logs, execErr = s.EvaluateContextWithLogs(
				context.Background(),
				datum,
				data.NormalizeShared(redeemerValue.Data.Data),
				ctx.ToPlutusData(),
				units,
				evalContext,
			)
		default:
			continue
		}
		if execErr != nil {
			return used, conway.PlutusScriptFailedError{
				ScriptHash: scriptHash,
				Tag:        redeemerKey.Tag,
				Index:      redeemerKey.Index,
				Err:        execErr,
				Logs:       logs,
			}
		}
		used[redeemerKey] = common.PlutusScriptEvaluation{
			ExUnits: usedUnits,
			Logs:    logs,
		}
	}
	return used, nil
}

func dijkstraGuardingPurpose(
	tx common.Transaction,
	redeemerKey common.RedeemerKey,
) (script.ScriptPurposeGuarding, bool) {
	guardingTx, ok := tx.(interface {
		GuardingCredentials() []common.Credential
	})
	if !ok {
		return script.ScriptPurposeGuarding{}, false
	}
	guards := guardingTx.GuardingCredentials()
	if uint64(redeemerKey.Index) >= uint64(len(guards)) {
		return script.ScriptPurposeGuarding{}, false
	}
	guard := guards[redeemerKey.Index]
	if guard.CredType != common.CredentialTypeScriptHash {
		return script.ScriptPurposeGuarding{}, false
	}
	return script.ScriptPurposeGuarding{Guard: guard}, true
}

func guardingRedeemer(
	redeemerKey common.RedeemerKey,
	redeemerValue common.RedeemerValue,
) script.Redeemer {
	return script.Redeemer{
		Tag:     redeemerKey.Tag,
		Index:   redeemerKey.Index,
		Data:    data.NormalizeShared(redeemerValue.Data.Data),
		ExUnits: redeemerValue.ExUnits,
	}
}

// dijkstraRequiredTopLevelGuards re-keys an already-decoded and validated
// required-guards map by dijkstraCredentialKey, the comparable key the guard
// validation rules below use for set membership.
func dijkstraRequiredTopLevelGuards(
	guards DijkstraRequiredTopLevelGuards,
) map[dijkstraCredentialKey]*common.Datum {
	if len(guards) == 0 {
		return nil
	}
	required := make(
		map[dijkstraCredentialKey]*common.Datum,
		len(guards),
	)
	for credential, datum := range guards {
		required[dijkstraCredentialKey{
			Type: credential.CredType,
			Hash: credential.Credential,
		}] = datum
	}
	return required
}

func dijkstraSortedCredentials(
	credentials map[dijkstraCredentialKey]struct{},
) []common.Credential {
	keys := make([]dijkstraCredentialKey, 0, len(credentials))
	for credential := range credentials {
		keys = append(keys, credential)
	}
	dijkstraSortCredentialKeys(keys)
	ret := make([]common.Credential, 0, len(keys))
	for _, credential := range keys {
		ret = append(ret, *credential.credential())
	}
	return ret
}

func validateDijkstraRequiredTopLevelGuards(
	tx *DijkstraTransaction,
) error {
	topLevel := make(map[dijkstraCredentialKey]struct{})
	topTx := dijkstraConwayFeatureTransaction{
		Transaction: tx,
		body:        &tx.Body,
		witnesses:   tx.WitnessSet,
		metadata:    tx.TxMetadata,
		auxData:     tx.auxData,
	}
	for _, guard := range nativeScriptGuardCredentials(topTx) {
		topLevel[dijkstraCredentialKey{
			Type: guard.CredType,
			Hash: guard.Credential,
		}] = struct{}{}
	}
	missing := make(map[dijkstraCredentialKey]struct{})
	for credential := range dijkstraRequiredTopLevelGuards(
		tx.Body.TxRequiredTopLevelGuards,
	) {
		if _, ok := topLevel[credential]; !ok {
			missing[credential] = struct{}{}
		}
	}
	subTxs := tx.Body.TxSubTransactions.Items()
	for idx := range subTxs {
		required := dijkstraRequiredTopLevelGuards(
			subTxs[idx].Body.TxRequiredTopLevelGuards,
		)
		for credential := range required {
			if _, ok := topLevel[credential]; !ok {
				missing[credential] = struct{}{}
			}
		}
	}
	if len(missing) > 0 {
		return &MissingRequiredGuards{
			Guards: dijkstraSortedCredentials(missing),
		}
	}
	return nil
}

func validateDijkstraGuardDatums(
	tx *DijkstraTransaction,
	available map[common.ScriptHash]common.Script,
) error {
	malformed := make(map[dijkstraCredentialKey]struct{})
	for credential, datum := range dijkstraRequiredTopLevelGuards(
		tx.Body.TxRequiredTopLevelGuards,
	) {
		hasDatum := datum != nil
		switch credential.Type {
		case common.CredentialTypeAddrKeyHash:
			if hasDatum {
				malformed[credential] = struct{}{}
			}
		case common.CredentialTypeScriptHash:
			candidate, ok := available[common.ScriptHash(credential.Hash)]
			if !ok {
				continue
			}
			_, plutus := common.PlutusScriptVersion(candidate)
			if plutus == hasDatum {
				continue
			}
			malformed[credential] = struct{}{}
		}
	}
	subTxs := tx.Body.TxSubTransactions.Items()
	for idx := range subTxs {
		required := dijkstraRequiredTopLevelGuards(
			subTxs[idx].Body.TxRequiredTopLevelGuards,
		)
		for credential, datum := range required {
			hasDatum := datum != nil
			switch credential.Type {
			case common.CredentialTypeAddrKeyHash:
				if hasDatum {
					malformed[credential] = struct{}{}
				}
			case common.CredentialTypeScriptHash:
				candidate, ok := available[common.ScriptHash(credential.Hash)]
				if !ok {
					continue
				}
				_, plutus := common.PlutusScriptVersion(candidate)
				if plutus == hasDatum {
					continue
				}
				malformed[credential] = struct{}{}
			}
		}
	}
	if len(malformed) > 0 {
		return &MalformedGuardDatums{
			Guards: dijkstraSortedCredentials(malformed),
		}
	}
	return nil
}

func UtxoValidateRedeemerAndScriptWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateRedeemerAndScriptWitnesses(
			tx,
			slot,
			ls,
			pp,
		)
	}
	levels, available, err := dijkstraWitnessRuleLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	hasPlutusWitness := false
	for _, level := range levels {
		hasPlutusWitness = hasPlutusWitness || witnessSetHasPlutus(
			level.tx.Witnesses(),
		)
	}
	for _, level := range levels {
		for _, required := range dijkstraRequiredScriptPurposes(level) {
			hash := required.purpose.ScriptHash()
			if _, ok := available[hash]; !ok {
				return common.MissingScriptWitnessesError{ScriptHash: hash}
			}
		}
	}
	if err := validateDijkstraRequiredTopLevelGuards(dijkstraTx); err != nil {
		return err
	}
	if err := validateDijkstraGuardDatums(dijkstraTx, available); err != nil {
		return err
	}
	for _, level := range levels {
		if err := validateDijkstraPlutusRedeemers(
			level,
			available,
		); err != nil {
			return err
		}
	}

	totalRedeemers := 0
	plutusRedeemers := 0
	for _, level := range levels {
		wits := level.tx.Witnesses()
		levelRedeemers := 0
		if wits != nil && wits.Redeemers() != nil {
			for key := range wits.Redeemers().Iter() {
				levelRedeemers++
				totalRedeemers++
				if key.Tag != common.RedeemerTagGuarding {
					plutusRedeemers++
					continue
				}
				purpose, ok := dijkstraGuardingPurpose(level.tx, key)
				if !ok {
					continue
				}
				switch available[purpose.ScriptHash()].(type) {
				case common.NativeScript, *common.NativeScript:
				default:
					plutusRedeemers++
				}
			}
		}
		if level.tx.ScriptDataHash() != nil && levelRedeemers == 0 &&
			(wits == nil || len(wits.PlutusData()) == 0) {
			return common.MissingRedeemersForScriptDataHashError{}
		}
	}

	hasAvailablePlutus := false
	for _, candidate := range available {
		if _, ok := common.PlutusScriptVersion(candidate); ok {
			hasAvailablePlutus = true
			break
		}
	}
	if plutusRedeemers > 0 && !hasAvailablePlutus {
		return common.MissingPlutusScriptWitnessesError{}
	}
	if totalRedeemers == 0 && hasPlutusWitness {
		return common.ExtraneousPlutusScriptWitnessesError{}
	}
	return nil
}

func witnessSetHasPlutus(wits common.TransactionWitnessSet) bool {
	if wits == nil {
		return false
	}
	return len(wits.PlutusV1Scripts()) > 0 ||
		len(wits.PlutusV2Scripts()) > 0 ||
		len(wits.PlutusV3Scripts()) > 0 ||
		len(common.PlutusV4ScriptsFromWitnessSet(wits)) > 0
}

// UtxoValidateScriptWitnesses compares globally supplied Dijkstra scripts to
// the scripts required across all transaction levels. Reference scripts from
// any level satisfy requirements without requiring a duplicate witness.
func UtxoValidateScriptWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateScriptWitnesses(tx, slot, ls, pp)
	}
	levels, available, err := dijkstraScriptLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	required := make(map[common.ScriptHash]struct{})
	referenceScripts := make(map[common.ScriptHash]struct{})
	witnessScripts := make(map[common.ScriptHash]struct{})
	for _, level := range levels {
		for _, purpose := range dijkstraRequiredScriptPurposes(level) {
			required[purpose.purpose.ScriptHash()] = struct{}{}
		}
		for _, utxo := range level.resolved {
			if utxo.Output == nil || utxo.Output.ScriptRef() == nil {
				continue
			}
			referenceScripts[utxo.Output.ScriptRef().Hash()] = struct{}{}
		}
		levelScripts := make(map[common.ScriptHash]common.Script)
		addDijkstraWitnessScripts(levelScripts, level.tx.Witnesses())
		for hash := range levelScripts {
			witnessScripts[hash] = struct{}{}
		}
	}
	for hash := range required {
		if _, ok := available[hash]; !ok {
			return common.MissingScriptWitnessesError{ScriptHash: hash}
		}
		if _, referenced := referenceScripts[hash]; referenced {
			continue
		}
		if _, witnessed := witnessScripts[hash]; !witnessed {
			return common.MissingScriptWitnessesError{ScriptHash: hash}
		}
	}
	for hash := range witnessScripts {
		if _, needed := required[hash]; !needed {
			return common.ExtraneousScriptWitnessesError{ScriptHash: hash}
		}
		if _, referenced := referenceScripts[hash]; referenced {
			return common.ExtraneousScriptWitnessesError{ScriptHash: hash}
		}
	}
	return nil
}

func UtxoValidateFeeTooSmallUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	minFee, err := MinFeeTxWithUtxo(tx, pp, ls)
	if err != nil {
		return err
	}
	minFeeBigInt := new(big.Int).SetUint64(minFee)
	fee := tx.Fee()
	if fee == nil {
		fee = new(big.Int)
	}
	if fee.Cmp(minFeeBigInt) >= 0 {
		return nil
	}
	return shelley.FeeTooSmallUtxoError{
		Provided: fee,
		Min:      minFeeBigInt,
	}
}

func MinFeeTx(
	tx common.Transaction,
	pp common.ProtocolParameters,
) (uint64, error) {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return 0, err
	}
	txSize, err := common.TxSizeForFee(tx)
	if err != nil {
		return 0, err
	}
	minFee, err := common.CalculateMinFee(
		txSize,
		tmpPparams.MinFeeA,
		tmpPparams.MinFeeB,
	)
	if err != nil {
		return 0, err
	}
	executionFee, err := common.CalculateExecutionUnitsFee(
		tx,
		tmpPparams.ExecutionCosts,
	)
	if err != nil {
		return 0, err
	}
	if minFee > math.MaxUint64-executionFee {
		return 0, errors.New("minimum transaction fee overflow")
	}
	return minFee + executionFee, nil
}

// MinFeeTxWithRefScriptSize adds the Dijkstra tiered reference-script fee to
// the size-based transaction fee. Conway parameters retain their fixed Conway
// stride and multiplier for compatibility with cross-era callers.
func MinFeeTxWithRefScriptSize(
	tx common.Transaction,
	pp common.ProtocolParameters,
	scriptSize uint64,
) (uint64, error) {
	dijkstraPp, err := dijkstraPparams(pp)
	if err != nil {
		return 0, err
	}
	baseFee, err := MinFeeTx(tx, pp)
	if err != nil {
		return 0, err
	}
	refScriptFee, err := conway.CalculateRefScriptFee(
		scriptSize,
		dijkstraPp.MinFeeRefScriptCostPerByte,
		uint64(dijkstraPp.RefScriptCostStride),
		dijkstraPp.RefScriptCostMultiplier,
	)
	if err != nil {
		return 0, err
	}
	if baseFee > math.MaxUint64-refScriptFee {
		return 0, errors.New("minimum transaction fee overflow")
	}
	return baseFee + refScriptFee, nil
}

// MinFeeTxWithUtxo calculates the Dijkstra minimum fee from reference scripts
// consumed by the top-level transaction and every subtransaction.
func MinFeeTxWithUtxo(
	tx common.Transaction,
	pp common.ProtocolParameters,
	utxoState common.UtxoState,
) (uint64, error) {
	scriptSize, err := consumedRefScriptSize(tx, utxoState)
	if err != nil {
		return 0, err
	}
	return MinFeeTxWithRefScriptSize(tx, pp, scriptSize)
}

func UtxoValidateCostModelsPresent(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	required, err := usedPlutusVersions(tx, ls)
	if err != nil {
		return err
	}
	for version := range required {
		model, ok := tmpPparams.CostModels[version]
		if !ok || len(model) == 0 {
			return common.MissingCostModelError{Version: version}
		}
	}
	return nil
}

func usedPlutusVersions(
	tx common.Transaction,
	ls common.LedgerState,
) (map[uint]struct{}, error) {
	used := make(map[uint]struct{})
	if dijkstraTx, ok := tx.(*DijkstraTransaction); ok {
		levels, _, err := dijkstraScriptLevels(dijkstraTx, ls)
		if err != nil {
			return nil, err
		}
		for _, level := range levels {
			addUsedPlutusVersionsFromNeeded(used, level.view)
		}
		return used, nil
	}
	addUsedPlutusVersionsFromWitnessSet(used, tx.Witnesses())
	if ls == nil {
		return used, nil
	}
	for _, refInput := range tx.ReferenceInputs() {
		utxo, err := ls.UtxoById(refInput)
		if err != nil {
			return nil, common.ReferenceInputResolutionError{
				Input: refInput,
				Err:   err,
			}
		}
		if utxo.Output == nil {
			continue
		}
		if version, ok := common.PlutusScriptVersion(utxo.Output.ScriptRef()); ok {
			used[version] = struct{}{}
		}
	}
	// Regular bad inputs are reported by BadInputsUtxo later in rule order.
	// Only resolved regular inputs can contribute script refs here.
	for _, input := range tx.Inputs() {
		utxo, err := ls.UtxoById(input)
		if err != nil || utxo.Output == nil {
			continue
		}
		if version, ok := common.PlutusScriptVersion(utxo.Output.ScriptRef()); ok {
			used[version] = struct{}{}
		}
	}
	return used, nil
}

// addUsedPlutusVersionsFromNeeded folds a script view's needed Plutus
// languages into used. It defers to script.TxScriptView.UsedPlutusVersions so
// the older eras, which had to be corrected to derive the set this way rather
// than from every reachable script (gouroboros #2188), and this one cannot
// drift apart.
func addUsedPlutusVersionsFromNeeded(
	used map[uint]struct{},
	view script.TxScriptView,
) {
	for version := range view.UsedPlutusVersions() {
		used[version] = struct{}{}
	}
}

func addUsedPlutusVersionsFromWitnessSet(
	used map[uint]struct{},
	wits common.TransactionWitnessSet,
) {
	if wits == nil {
		return
	}
	if len(wits.PlutusV1Scripts()) > 0 {
		used[0] = struct{}{}
	}
	if len(wits.PlutusV2Scripts()) > 0 {
		used[1] = struct{}{}
	}
	if len(wits.PlutusV3Scripts()) > 0 {
		used[2] = struct{}{}
	}
	if len(common.PlutusV4ScriptsFromWitnessSet(wits)) > 0 {
		used[3] = struct{}{}
	}
}

func UtxoValidateScriptDataHash(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return errors.New("transaction is not expected type")
	}
	levels, _, err := dijkstraScriptLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	for _, level := range levels {
		usedVersions := make(map[uint]struct{})
		addUsedPlutusVersionsFromNeeded(usedVersions, level.view)
		if err := validateDijkstraScriptDataHash(
			level,
			tmpPparams,
			usedVersions,
		); err != nil {
			return err
		}
	}
	return nil
}

func validateDijkstraScriptDataHash(
	level dijkstraScriptLevel,
	pp *conway.ConwayProtocolParameters,
	usedVersions map[uint]struct{},
) error {
	wits, ok := level.tx.Witnesses().(DijkstraTransactionWitnessSet)
	if !ok {
		return errors.New("witness set is not expected type")
	}
	hasRedeemers := wits.WsRedeemers.Len() > 0
	hasDatums := len(wits.WsPlutusData.Items()) > 0
	declaredHash := level.tx.ScriptDataHash()
	if !hasRedeemers && !hasDatums {
		if declaredHash != nil {
			return common.ExtraneousScriptDataHashError{Provided: *declaredHash}
		}
		return nil
	}
	if declaredHash == nil {
		return common.MissingScriptDataHashError{}
	}
	for version := range usedVersions {
		if _, ok := pp.CostModels[version]; !ok {
			return common.MissingCostModelError{Version: version}
		}
	}

	redeemersCbor := wits.WsRedeemers.Cbor()
	if len(redeemersCbor) == 0 {
		if wits.WsRedeemers.Len() == 0 {
			redeemersCbor = []byte{0xa0}
		} else {
			return errors.New(
				"missing preserved CBOR for redeemers: decode path must call SetCbor",
			)
		}
	}

	var datumsCbor []byte
	if hasDatums {
		datumsCbor = wits.WsPlutusData.Cbor()
		if len(datumsCbor) == 0 {
			return errors.New(
				"missing preserved CBOR for Plutus data: decode path must call SetCbor",
			)
		}
	}

	langViewsCbor, err := common.EncodeLangViews(
		usedVersions,
		pp.CostModels,
	)
	if err != nil {
		return err
	}

	hashInput := make(
		[]byte,
		0,
		len(redeemersCbor)+len(datumsCbor)+len(langViewsCbor),
	)
	hashInput = append(hashInput, redeemersCbor...)
	hashInput = append(hashInput, datumsCbor...)
	hashInput = append(hashInput, langViewsCbor...)

	computedHash := common.Blake2b256Hash(hashInput)
	if *declaredHash != computedHash {
		return common.ScriptDataHashMismatchError{
			Declared: *declaredHash,
			Computed: computedHash,
		}
	}
	return nil
}

func UtxoValidateSupplementalDatums(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateSupplementalDatums(tx, slot, ls, pp)
	}
	levels, _, err := dijkstraWitnessRuleLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	for idx, level := range levels {
		// A missing datum and an unjustified one are reported together, as
		// common.ValidateSpendingDatums does.
		requiredErr := common.ValidateRequiredSpendingDatumsWithAvailableScripts(
			level.tx,
			ls,
			level.view.Available,
		)
		// cardano-ledger getDijkstraSupplementalDataHashes: a top-level tx
		// may also carry datums justified by any sub-transaction body
		// (outputs and reference inputs), except in Plutus legacy mode,
		// where Dijkstra Utxow strips the sub-transactions before the datum
		// check. Sub-transactions keep their own body only.
		var extra []common.Transaction
		if idx == len(levels)-1 && !dijkstraPlutusLegacyMode(level) {
			for _, sub := range levels[:idx] {
				extra = append(extra, sub.tx)
			}
		}
		supplementalErr := common.ValidateSupplementalDatumsWithExtraBodies(
			level.tx,
			ls,
			level.view.Available,
			extra,
		)
		// A single failure keeps its concrete type.
		switch {
		case requiredErr != nil && supplementalErr != nil:
			return errors.Join(requiredErr, supplementalErr)
		case requiredErr != nil:
			return requiredErr
		case supplementalErr != nil:
			return supplementalErr
		}
	}
	return nil
}

// dijkstraPlutusLegacyMode mirrors cardano-ledger's dsattPlutusLegacyMode:
// the top-level body's own needed scripts include a Plutus V1, V2 or V3
// script. Scripts needed only by sub-transactions do not count.
func dijkstraPlutusLegacyMode(top dijkstraScriptLevel) bool {
	return top.view.NeedsAny(func(candidate common.Script) bool {
		version, ok := common.PlutusScriptVersion(candidate)
		return ok && version <= 2
	})
}

func redeemerCount(tx common.Transaction) int {
	count := 0
	for wits := range dijkstraTransactionWitnessSets(tx) {
		if wits == nil || wits.Redeemers() == nil {
			continue
		}
		for range wits.Redeemers().Iter() {
			count++
		}
	}
	return count
}

// dijkstraTransactionWitnessSets visits the top-level witness set followed by
// each subtransaction witness set. The top level is retained first so existing
// Dijkstra behavior is unchanged when a transaction has no subtransactions.
func dijkstraTransactionWitnessSets(
	tx common.Transaction,
) iter.Seq[common.TransactionWitnessSet] {
	return func(yield func(common.TransactionWitnessSet) bool) {
		if !yield(tx.Witnesses()) {
			return
		}
		for _, wits := range common.SubTransactionWitnessSetsFromTransaction(tx) {
			if !yield(wits) {
				return
			}
		}
	}
}

func UtxoValidateInsufficientCollateral(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	if redeemerCount(tx) == 0 {
		return nil
	}
	totalCollateral := new(big.Int)
	for _, collateralInput := range tx.Collateral() {
		utxo, err := common.ResolveInputUtxo(ls, collateralInput)
		if err != nil {
			return err
		}
		if amount := utxo.Output.Amount(); amount != nil {
			totalCollateral.Add(totalCollateral, amount)
		}
	}
	if collateralReturn := tx.CollateralReturn(); collateralReturn != nil {
		if amount := collateralReturn.Amount(); amount != nil {
			totalCollateral.Sub(totalCollateral, amount)
		}
	}
	fee := tx.Fee()
	if fee == nil {
		fee = new(big.Int)
	}
	return alonzo.ValidateInsufficientCollateral(
		totalCollateral,
		fee,
		tmpPparams.CollateralPercentage,
	)
}

func UtxoValidateCollateralContainsNonAda(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if redeemerCount(tx) == 0 {
		return nil
	}
	totalCollateral := new(big.Int)
	totalAssets := common.NewMultiAsset[common.MultiAssetTypeOutput](nil)
	for _, collateralInput := range tx.Collateral() {
		utxo, err := common.ResolveInputUtxo(ls, collateralInput)
		if err != nil {
			return err
		}
		amount := utxo.Output.Amount()
		if amount != nil {
			totalCollateral.Add(totalCollateral, amount)
		}
		totalAssets.Add(utxo.Output.Assets())
	}
	// The net collateral (inputs minus the collateral return) must be ADA
	// only, so the return's assets have to match the inputs' assets even
	// when the inputs carry none.
	var collReturnAssets *common.MultiAsset[common.MultiAssetTypeOutput]
	if collReturn := tx.CollateralReturn(); collReturn != nil {
		collReturnAssets = collReturn.Assets()
	}
	if (&totalAssets).Compare(collReturnAssets) {
		return nil
	}
	var providedU uint64
	if totalCollateral.IsUint64() {
		providedU = totalCollateral.Uint64()
	}
	return alonzo.CollateralContainsNonAdaError{Provided: providedU}
}

func UtxoValidatePtrPresentInCollateralReturn(
	tx common.Transaction,
	_ uint64,
	_ common.LedgerState,
	_ common.ProtocolParameters,
) error {
	if tx == nil {
		return nil
	}
	output := tx.CollateralReturn()
	if output == nil {
		return nil
	}
	address := output.Address()
	if address.Type() != common.AddressTypeKeyPointer &&
		address.Type() != common.AddressTypeScriptPointer {
		return nil
	}
	var txOut common.TxOut
	if err := txOut.UnmarshalCBOR(output.Cbor()); err != nil {
		return err
	}
	return &common.PtrPresentInCollateralReturn{
		Type:   22,
		Output: txOut,
	}
}

func UtxoValidateNoCollateralInputs(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if redeemerCount(tx) == 0 {
		return nil
	}
	if len(tx.Collateral()) > 0 {
		return nil
	}
	return alonzo.NoCollateralInputsError{}
}

// UtxoValidateOutputTooSmallUtxo applies the minimum-coin check to every
// transaction level's outputs.
func UtxoValidateOutputTooSmallUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	var badOutputs []common.TransactionOutput
	for _, tmpOutput := range common.TransactionOutputsAndCollateralReturn(
		dijkstraBatchView(tx),
	) {
		minCoin, err := MinCoinTxOut(tmpOutput, pp)
		if err != nil {
			return err
		}
		minCoinBig := new(big.Int).SetUint64(minCoin)
		amount := tmpOutput.Amount()
		if amount == nil {
			amount = new(big.Int)
		}
		if amount.Cmp(minCoinBig) < 0 {
			badOutputs = append(badOutputs, tmpOutput)
		}
	}
	if len(badOutputs) == 0 {
		return nil
	}
	return shelley.OutputTooSmallUtxoError{Outputs: badOutputs}
}

func MinCoinTxOut(
	txOut common.TransactionOutput,
	pp common.ProtocolParameters,
) (uint64, error) {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return 0, err
	}
	txOutSize, err := common.TransactionOutputCborSize(txOut)
	if err != nil {
		return 0, err
	}
	// The reference computes this in unbounded Integer arithmetic, so a
	// coinsPerUTxOByte large enough to overflow uint64 yields a requirement
	// no output can meet. Wrapping would instead produce a small
	// requirement and admit those outputs.
	entrySize := minUtxoOverheadBytes + txOutSize
	if tmpPparams.AdaPerUtxoByte != 0 &&
		entrySize > math.MaxUint64/tmpPparams.AdaPerUtxoByte {
		return 0, errors.New("minimum UTxO value overflow")
	}
	return tmpPparams.AdaPerUtxoByte * entrySize, nil
}

// UtxoValidateOutputTooBigUtxo applies the maximum-value-size check to every
// transaction level's outputs.
func UtxoValidateOutputTooBigUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	var badOutputs []common.TransactionOutput
	for _, txOutput := range common.TransactionOutputsAndCollateralReturn(
		dijkstraBatchView(tx),
	) {
		outputVal, err := outputValue(txOutput)
		if err != nil {
			return err
		}
		outputValSize, err := outputVal.LedgerSerializedSize()
		if err != nil {
			return err
		}
		if uint(outputValSize) <= tmpPparams.MaxValueSize {
			continue
		}
		badOutputs = append(badOutputs, txOutput)
	}
	if len(badOutputs) == 0 {
		return nil
	}
	return mary.OutputTooBigUtxoError{Outputs: badOutputs}
}

func outputValue(
	output common.TransactionOutput,
) (mary.MaryTransactionOutputValue, error) {
	amount := output.Amount()
	if amount == nil {
		amount = new(big.Int)
	}
	if !amount.IsUint64() {
		return mary.MaryTransactionOutputValue{}, fmt.Errorf(
			"transaction output amount exceeds uint64: %s",
			amount,
		)
	}
	return mary.MaryTransactionOutputValue{
		Amount: amount.Uint64(),
		Assets: output.Assets(),
	}, nil
}

func UtxoValidateTransactionNetworkId(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return errors.New("transaction is not expected type")
	}
	if ls == nil {
		return nil
	}
	ledgerNetworkId := ls.NetworkId()
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		body, ok := level.body.(interface{ NetworkId() *uint8 })
		if !ok {
			continue
		}
		txNetworkId := body.NetworkId()
		if txNetworkId == nil {
			continue
		}
		if uint(*txNetworkId) != ledgerNetworkId {
			return conway.WrongTransactionNetworkIdError{
				TxNetworkId:     *txNetworkId,
				LedgerNetworkId: ledgerNetworkId,
			}
		}
	}
	return nil
}

// UtxoValidateWrongNetworkWithdrawal validates only phase-2-valid Dijkstra
// transactions. A phase-2-invalid transaction does not apply its withdrawal
// effects, so its withdrawal addresses are not checked by the withdrawal rule.
func UtxoValidateWrongNetworkWithdrawal(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateWrongNetworkWithdrawal(tx, slot, ls, pp)
	}
	for _, level := range dijkstraTransactionLevels(dijkstraTx) {
		if err := conway.UtxoValidateWrongNetworkWithdrawal(
			level, slot, ls, pp,
		); err != nil {
			return err
		}
	}
	return nil
}

type dijkstraRewardAccountStateView struct {
	common.LedgerState
	accounts *dijkstraAccountStateOverlay
}

// UnwrapLedgerState returns the wrapped state. The view answers only
// RewardAccountBalance, which no rule resolves by unwrapping, so optional
// capabilities belong to the wrapped state.
func (s dijkstraRewardAccountStateView) UnwrapLedgerState() common.LedgerState {
	return s.LedgerState
}

func (s dijkstraRewardAccountStateView) RewardAccountBalance(
	credential common.Credential,
) (*uint64, error) {
	account, err := s.accounts.account(credential)
	if err != nil {
		return nil, err
	}
	if !account.registered {
		return nil, nil
	}
	balance := account.balance
	return &balance, nil
}

// UtxoValidateWithdrawals applies each Dijkstra SUBENTITY withdrawal against
// the account state left by preceding subtransactions, then checks the
// enclosing ENTITIES withdrawal against that resulting state.
func UtxoValidateWithdrawals(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateWithdrawals(tx, slot, ls, pp)
	}
	if !tx.IsValid() {
		return nil
	}
	levels := dijkstraTransactionLevels(dijkstraTx)
	hasWithdrawals := false
	for _, level := range levels {
		if len(level.Withdrawals()) > 0 {
			hasWithdrawals = true
			break
		}
	}
	if !hasWithdrawals {
		return nil
	}
	legacyWithdrawalMode, err := dijkstraLegacyWithdrawalMode(dijkstraTx, ls)
	if err != nil {
		return err
	}
	dijkstraParams, err := dijkstraPparams(pp)
	if err != nil {
		return err
	}
	state := newDijkstraAccountStateOverlay(ls)
	networkID := uint(0)
	if ls != nil {
		networkID = ls.NetworkId()
	}
	for idx := range levels {
		requireExactAmount := legacyWithdrawalMode && idx == len(levels)-1
		levels[idx].withdrawalExactAmount = &requireExactAmount
		level := levels[idx]
		if len(level.Withdrawals()) > 0 && ls == nil {
			return errors.New(
				"ledger state is required for Dijkstra withdrawals",
			)
		}
		if err := conway.UtxoValidateWithdrawals(
			level,
			slot,
			dijkstraRewardAccountStateView{LedgerState: ls, accounts: state},
			pp,
		); err != nil {
			return err
		}
		if err := dijkstraApplyAccountLevel(level.body, state, networkID, dijkstraParams); err != nil {
			return err
		}
	}
	return nil
}

func dijkstraLegacyWithdrawalMode(
	tx *DijkstraTransaction,
	ls common.LedgerState,
) (bool, error) {
	levels, _, err := dijkstraWitnessRuleLevels(tx, ls)
	if err != nil {
		return false, err
	}
	for _, level := range levels {
		if level.view.NeedsAny(func(candidate common.Script) bool {
			version, ok := common.PlutusScriptVersion(candidate)
			return ok && version <= 2
		}) {
			return true, nil
		}
	}
	return false, nil
}

func UtxoValidateMaxTxSizeUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	txSize, sizeErr := common.TxSize(tx)
	if sizeErr != nil {
		return sizeErr
	}
	if uint(txSize) <= tmpPparams.MaxTxSize {
		return nil
	}
	return shelley.MaxTxSizeUtxoError{
		TxSize:    uint(txSize),
		MaxTxSize: tmpPparams.MaxTxSize,
	}
}

func UtxoValidateExUnitsTooBigUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	var totalSteps, totalMemory int64
	for wits := range dijkstraTransactionWitnessSets(tx) {
		if wits == nil || wits.Redeemers() == nil {
			continue
		}
		for _, redeemer := range wits.Redeemers().Iter() {
			newSteps, ok := common.AddInt64Checked(
				totalSteps,
				redeemer.ExUnits.Steps,
			)
			if !ok {
				return alonzo.ExUnitsTooBigUtxoError{
					TotalExUnits: common.ExUnits{
						Memory: totalMemory,
						Steps:  totalSteps,
					},
					MaxTxExUnits: tmpPparams.MaxTxExUnits,
				}
			}
			totalSteps = newSteps
			newMemory, ok := common.AddInt64Checked(
				totalMemory,
				redeemer.ExUnits.Memory,
			)
			if !ok {
				return alonzo.ExUnitsTooBigUtxoError{
					TotalExUnits: common.ExUnits{
						Memory: totalMemory,
						Steps:  totalSteps,
					},
					MaxTxExUnits: tmpPparams.MaxTxExUnits,
				}
			}
			totalMemory = newMemory
		}
	}
	if totalSteps <= tmpPparams.MaxTxExUnits.Steps &&
		totalMemory <= tmpPparams.MaxTxExUnits.Memory {
		return nil
	}
	return alonzo.ExUnitsTooBigUtxoError{
		TotalExUnits: common.ExUnits{
			Memory: totalMemory,
			Steps:  totalSteps,
		},
		MaxTxExUnits: tmpPparams.MaxTxExUnits,
	}
}

func UtxoValidateTooManyCollateralInputs(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	collateralCount := uint(len(tx.Collateral()))
	if collateralCount <= tmpPparams.MaxCollateralInputs {
		return nil
	}
	return babbage.TooManyCollateralInputsError{
		Provided: collateralCount,
		Max:      tmpPparams.MaxCollateralInputs,
	}
}

func UtxoValidateExtraneousRedeemers(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateExtraneousRedeemers(tx, slot, ls, pp)
	}
	levels, available, err := dijkstraWitnessRuleLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	for _, level := range levels {
		if err := validateDijkstraExtraneousRedeemers(
			level,
			available,
		); err != nil {
			return err
		}
	}
	return nil
}

func validateDijkstraExtraneousRedeemers(
	level dijkstraScriptLevel,
	available map[common.ScriptHash]common.Script,
) error {
	tx := level.tx
	wits := tx.Witnesses()
	if wits == nil {
		return nil
	}
	redeemers := wits.Redeemers()
	if redeemers == nil {
		return nil
	}

	needed := make(map[common.RedeemerKey]struct{})
	for _, required := range dijkstraRequiredPlutusPurposes(level, available) {
		needed[required.key] = struct{}{}
	}

	for redeemerKey := range redeemers.Iter() {
		if redeemerKey.Tag == common.RedeemerTagGuarding {
			needsPlutus := dijkstraGuardNeedsPlutusRedeemer(
				tx,
				available,
				redeemerKey.Index,
			)
			if needsPlutus {
				continue
			}
			return conway.ExtraRedeemerError{RedeemerKey: redeemerKey}
		}
		if _, ok := needed[redeemerKey]; !ok {
			return conway.ExtraRedeemerError{RedeemerKey: redeemerKey}
		}
	}

	return nil
}

func dijkstraGuardNeedsPlutusRedeemer(
	tx common.Transaction,
	available map[common.ScriptHash]common.Script,
	index uint32,
) bool {
	guard, ok := dijkstraGuardCredentialAt(tx, index)
	if !ok || guard.CredType != common.CredentialTypeScriptHash {
		return false
	}
	candidate, ok := available[common.ScriptHash(guard.Credential)]
	if !ok {
		// Missing scripts are reported by the script-witness predicate. Until
		// then, do not misclassify an otherwise well-shaped guarding key as an
		// extraneous redeemer.
		return true
	}
	switch candidate.(type) {
	case common.NativeScript, *common.NativeScript:
		return false
	default:
		return true
	}
}

func dijkstraGuardCredentialAt(
	tx common.Transaction,
	index uint32,
) (common.Credential, bool) {
	var guards *DijkstraGuards
	switch tx := tx.(type) {
	case *DijkstraTransaction:
		guards = tx.Body.TxGuards
	case dijkstraConwayFeatureTransaction:
		switch body := tx.body.(type) {
		case *DijkstraTransactionBody:
			guards = body.TxGuards
		case *DijkstraSubTransactionBody:
			guards = body.TxGuards
		}
	}
	if guards == nil {
		return common.Credential{}, false
	}
	if uint64(index) >= uint64(len(guards.Credentials)) {
		return common.Credential{}, false
	}
	return guards.Credentials[index], true
}

// UtxoValidateNativeScripts evaluates the native scripts this transaction has
// to satisfy, with Dijkstra's guard credentials in scope for RequireGuard.
//
// The scripts to evaluate come from the resolved transaction view, as in
// Babbage: a native script some script purpose requires counts whether the
// witness set, a reference input, or the spent input's own reference-script
// field supplies it. Dijkstra keeps its own body rather than delegating to
// Babbage because only it evaluates guards, and it runs the check at every
// transaction level so a sub-transaction's native scripts are covered too.
func UtxoValidateNativeScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	dijkstraTx, ok := tx.(*DijkstraTransaction)
	if !ok {
		return conway.UtxoValidateNativeScripts(tx, slot, ls, pp)
	}
	levels, _, err := dijkstraScriptLevels(dijkstraTx, ls)
	if err != nil {
		return err
	}
	for _, level := range levels {
		env := script.NewNativeScriptEnv(level.tx, slot)
		guardCredentials := nativeScriptGuardCredentials(level.tx)
		for _, nativeScript := range script.NativeScriptsToEvaluate(
			level.tx,
			level.view,
		) {
			if !nativeScript.EvaluateWithGuardsAndBounds(
				env.Slot,
				env.ValidityStart,
				env.ValidityEnd,
				env.ValidityStartPresent,
				env.ValidityEndPresent,
				env.KeyHashes,
				guardCredentials,
			) {
				return conway.NativeScriptFailedError{
					ScriptHash: nativeScript.Hash(),
				}
			}
		}
	}
	return nil
}

func nativeScriptGuardCredentials(tx common.Transaction) []common.Credential {
	var guards *DijkstraGuards
	switch tx := tx.(type) {
	case *DijkstraTransaction:
		guards = tx.Body.TxGuards
	case dijkstraConwayFeatureTransaction:
		switch body := tx.body.(type) {
		case *DijkstraTransactionBody:
			guards = body.TxGuards
		case *DijkstraSubTransactionBody:
			guards = body.TxGuards
		}
	}
	if guards == nil {
		return nil
	}
	ret := make(
		[]common.Credential,
		0,
		len(guards.Credentials)+len(guards.KeyHashes),
	)
	ret = append(ret, guards.Credentials...)
	for _, hash := range guards.KeyHashes {
		ret = append(ret, common.Credential{
			CredType:   common.CredentialTypeAddrKeyHash,
			Credential: hash,
		})
	}
	return ret
}

func UtxoValidateMalformedReferenceScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	params, err := dijkstraPparams(pp)
	if err != nil {
		return err
	}
	return common.ValidatePlutusScriptsWellFormed(
		tx,
		params.ProtocolVersion.Major,
	)
}

// UtxoValidateRefScriptSizePerTx limits the non-distinct reference-script
// size summed over the top-level transaction and every sub-transaction.
// Dijkstra LEDGER applies it before branching on Phase2Valid, so
// phase-2-invalid transactions are checked too.
func UtxoValidateRefScriptSizePerTx(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	maxSize, err := maxRefScriptSizePerTx(pp)
	if err != nil {
		return err
	}
	totalSize, err := consumedRefScriptSize(tx, ls)
	if err != nil {
		return err
	}
	if totalSize > maxSize {
		return common.RefScriptSizePerTxTooLargeError{
			TxSize:  totalSize,
			MaxSize: maxSize,
		}
	}
	return nil
}

// ValidateRefScriptSizePerBlock checks the block reference-script limit. Only
// top-level transactions are measured; sub-transaction reference scripts count
// toward the per-transaction limit alone.
func ValidateRefScriptSizePerBlock(
	block *DijkstraBlock,
	pp common.ProtocolParameters,
	utxoStates ...common.UtxoState,
) error {
	maxSize, err := maxRefScriptSizePerBlock(pp)
	if err != nil {
		return err
	}
	if len(utxoStates) > 1 {
		return errors.New("expected at most one ledger state")
	}
	var utxoState common.UtxoState
	if len(utxoStates) == 1 {
		utxoState = utxoStates[0]
	}
	conwayPp, err := conwayPparams(pp)
	if err != nil {
		return err
	}
	totalSize, err := common.ConsumedReferenceScriptSizePerBlock(
		block,
		utxoState,
		conwayPp.ProtocolVersion.Major >= common.ProtocolVersionVanRossem,
		nil,
	)
	if err != nil {
		return err
	}
	if totalSize > maxSize {
		return common.RefScriptSizePerBlockTooLargeError{
			BlockSize: totalSize,
			MaxSize:   maxSize,
		}
	}
	return nil
}

func maxRefScriptSizePerTx(pp common.ProtocolParameters) (uint64, error) {
	switch p := pp.(type) {
	case *DijkstraProtocolParameters:
		return uint64(p.MaxRefScriptSizePerTx), nil
	case *conway.ConwayProtocolParameters:
		return conway.MaxRefScriptSizePerTx, nil
	default:
		return 0, errors.New("pparams are not expected type")
	}
}

func maxRefScriptSizePerBlock(pp common.ProtocolParameters) (uint64, error) {
	switch p := pp.(type) {
	case *DijkstraProtocolParameters:
		return uint64(p.MaxRefScriptSizePerBlock), nil
	case *conway.ConwayProtocolParameters:
		return conway.MaxRefScriptSizePerBlock, nil
	default:
		return 0, errors.New("pparams are not expected type")
	}
}

func consumedRefScriptSize(
	tx common.Transaction,
	utxoState common.UtxoState,
) (uint64, error) {
	totalSize, err := common.ConsumedReferenceScriptSize(tx, utxoState)
	if err != nil {
		return 0, err
	}
	for _, subTxBody := range common.SubTransactionBodiesFromTransaction(tx) {
		subTxSize, err := common.ConsumedReferenceScriptSize(
			subTxBody,
			utxoState,
		)
		if err != nil {
			return 0, err
		}
		if totalSize > math.MaxUint64-subTxSize {
			return 0, errors.New("consumed reference-script size overflow")
		}
		totalSize += subTxSize
	}
	return totalSize, nil
}
