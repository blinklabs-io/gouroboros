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

package conway

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
)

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
		Validator: common.UtxoValidateCurrentTreasuryValue,
	},
	{Id: common.UtxoValidationRuleMetadata, Validator: UtxoValidateMetadata},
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
		Validator: common.UtxoValidateProposalReturnAddressShape,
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
		Validator: UtxoValidateCollateralVKeyWitnesses,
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
		Id:        common.UtxoValidationRuleDisjointRefInputs,
		Validator: UtxoValidateDisjointRefInputs,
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
		Validator: UtxoValidateCollateralEqBalance,
	},
	{
		Id:        common.UtxoValidationRuleNoCollateralInputs,
		Validator: UtxoValidateNoCollateralInputs,
	},
	// Ensure script witness presence/absence is validated after the
	// redeemer/script relation.
	{
		Id:        common.UtxoValidationRuleScriptWitnesses,
		Validator: UtxoValidateScriptWitnesses,
	},
	{
		Id:        common.UtxoValidationRuleRequiredRedeemers,
		Validator: UtxoValidateRequiredRedeemers,
	},
	{
		Id:        common.UtxoValidationRuleValueNotConserved,
		Validator: UtxoValidateValueNotConservedUtxo,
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

// UtxoValidationRules is initialized from the authoritative descriptors. It
// remains mutable for compatibility; mutations are not reflected by
// UtxoValidationRuleDescriptors.
var UtxoValidationRules = common.ComposeUtxoValidationRules(
	common.AlwaysUtxoValidationRules(UtxoValidateBadInputsUtxo),
	common.AlwaysUtxoValidationRules(common.UtxoValidateCurrentTreasuryValue),
	common.AlwaysUtxoValidationRules(UtxoValidateMetadata),
	common.Phase2ValidUtxoValidationRules(UtxoValidateProposalProcedures),
	common.AlwaysUtxoValidationRules(UtxoValidateGovActionWellFormedness),
	common.Phase2ValidUtxoValidationRules(
		UtxoValidateHardForkCanFollow,
		UtxoValidateProposalAncestry,
		UtxoValidateProposalDeposit,
		UtxoValidateProposalNetworkIds,
		UtxoValidateProposalReturnAccounts,
		UtxoValidateEmptyTreasuryWithdrawals,
		UtxoValidateBootstrapAllowedGovActions,
	),
	common.AlwaysUtxoValidationRules(
		common.UtxoValidateProposalReturnAddressShape,
	),
	common.AlwaysUtxoValidationRules(
		UtxoValidateIsValidFlag, UtxoValidateRequiredVKeyWitnesses,
		UtxoValidateCollateralVKeyWitnesses,
		common.UtxoValidateCollateralKeyLocked,
	),
	common.AlwaysUtxoValidationRules(
		UtxoValidateRedeemerAndScriptWitnesses,
		UtxoValidateSignatures,
		UtxoValidateCostModelsPresent,
		UtxoValidateScriptDataHash,
		UtxoValidateInlineDatumsWithPlutusV1,
		UtxoValidateConwayFeaturesWithPlutusV1V2,
		UtxoValidateDisjointRefInputs,
		UtxoValidateOutsideValidityIntervalUtxo,
		UtxoValidateOutsideForecast,
		UtxoValidateInputSetEmptyUtxo,
		UtxoValidateNoDuplicateInputs,
		UtxoValidateFeeTooSmallUtxo,
		UtxoValidateInsufficientCollateral,
		UtxoValidateCollateralContainsNonAda,
		UtxoValidateCollateralEqBalance,
		UtxoValidateNoCollateralInputs,
		UtxoValidateScriptWitnesses,
		UtxoValidateRequiredRedeemers,
		UtxoValidateValueNotConservedUtxo,
		UtxoValidateOutputTooSmallUtxo,
		UtxoValidateOutputTooBigUtxo,
		UtxoValidateOutputBootAddrAttrsTooBig,
		UtxoValidateWrongNetwork,
		UtxoValidateWrongNetworkWithdrawal,
		UtxoValidateTransactionNetworkId,
		UtxoValidateMaxTxSizeUtxo,
		UtxoValidateExUnitsTooBigUtxo,
		UtxoValidateTooManyCollateralInputs,
		UtxoValidateSupplementalDatums,
		UtxoValidateExtraneousRedeemers,
		UtxoValidateMalformedReferenceScripts,
		UtxoValidatePlutusScripts,
		UtxoValidateNativeScripts,
	),
	common.Phase2ValidUtxoValidationRules(
		UtxoValidateDelegation,
		UtxoValidateWithdrawals,
		UtxoValidateCertificateDeposits,
		UtxoValidateCommitteeCertificates,
		UtxoValidateUnknownVoters,
		UtxoValidateUnknownGovActionIds,
		UtxoValidateVotingOnExpiredGovAction,
		UtxoValidateBootstrapVotingRestrictions,
		UtxoValidateStakePoolVotingRestrictions,
		UtxoValidateCCVotingRestrictions,
		UtxoValidateUnelectedCommitteeVoters,
		UtxoValidateRefScriptSizePerTx,
		UtxoValidatePoolCertificates,
	),
)

// isInConwayBootstrapPhase reports whether the given protocol parameters
// are in the Conway bootstrap phase: protocol major version in the range
// [PV9, PV10). The Plomin hard fork at PV10 lifts the bootstrap restrictions
// on governance actions.
//
// The predicate is bounded on both sides: a sub-PV9 major (e.g., a Babbage
// pp accidentally wrapped in *ConwayProtocolParameters) returns false, and
// PV10+ returns false. Returns false for non-Conway parameter types as a
// defensive fallback; callers in this package always pass
// *ConwayProtocolParameters.
func isInConwayBootstrapPhase(pp common.ProtocolParameters) bool {
	conwayPp, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return false
	}
	major := conwayPp.ProtocolVersion.Major
	return major >= common.ProtocolVersionConway &&
		major < common.ProtocolVersionPlomin
}

// UtxoValidateDisjointRefInputs ensures reference inputs don't overlap with regular inputs.
// At PV11 and later, the transaction-wide restriction is removed. The Plutus
// V3 context applies its own restriction when a V3 script executes.
func UtxoValidateDisjointRefInputs(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	conwayPp, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return babbage.UtxoValidateDisjointRefInputs(tx, slot, ls, pp)
	}
	// PV11 removes the transaction-wide rule. The Plutus V3 context applies
	// its own restriction only when a V3 script is actually executed.
	if common.IsProtocolVersionAtLeast(
		conwayPp.ProtocolVersion.Major, 0, common.ProtocolVersionVanRossem,
	) {
		return nil
	}
	return babbage.UtxoValidateDisjointRefInputs(tx, slot, ls, pp)
}

// UtxoValidateProposalProcedures validates governance proposal contents
func UtxoValidateProposalProcedures(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}
	var currentEpoch uint64
	epochKnown := false
	for _, proposal := range tx.ProposalProcedures() {
		govAction := proposal.GovAction()
		if isNilGovAction(govAction) {
			continue
		}

		// Committee additions expire strictly after the current epoch. This
		// lower bound is a transaction rule; the maximum term is ratification-only.
		paramChangeAction, ok := govAction.(*ConwayParameterChangeGovAction)
		if committeeUpdate, ok := govAction.(*common.UpdateCommitteeGovAction); ok &&
			len(committeeUpdate.CredEpochs) > 0 {
			if !epochKnown {
				epochState, ok := common.EpochStateFor(ls)
				if !ok {
					return CommitteeExpiryEpochUnavailableError{}
				}
				var err error
				currentEpoch, err = epochState.EpochForSlot(slot)
				if err != nil {
					return CommitteeExpiryEpochUnavailableError{Err: err}
				}
				epochKnown = true
			}
			for credential, expiry := range committeeUpdate.CredEpochs {
				if credential == nil {
					return errors.New(
						"update committee contains a nil credential",
					)
				}
				if expiry <= currentEpoch {
					return CommitteeMemberAlreadyExpiredError{
						Credential:   credential,
						ExpiryEpoch:  expiry,
						CurrentEpoch: currentEpoch,
					}
				}
			}
		}
		if !ok {
			continue
		}

		// Validate the protocol parameter update
		if err := validateProtocolParameterUpdate(
			&paramChangeAction.ParamUpdate,
			pp,
		); err != nil {
			return err
		}
	}
	return nil
}

// UtxoValidateEmptyTreasuryWithdrawals validates that TreasuryWithdrawalGovAction proposals
// do not have empty withdrawal maps and have at least one non-zero withdrawal amount.
// This is distinct from transaction reward withdrawals.
func UtxoValidateEmptyTreasuryWithdrawals(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	for _, proposal := range tx.ProposalProcedures() {
		govAction := proposal.GovAction()
		if isNilGovAction(govAction) {
			continue
		}

		// Check if this is a TreasuryWithdrawalGovAction with empty withdrawals
		if twAction, ok := govAction.(*common.TreasuryWithdrawalGovAction); ok &&
			twAction != nil {
			if len(twAction.Withdrawals) == 0 {
				return EmptyTreasuryWithdrawalsError{}
			}
			// Check that at least one withdrawal has a non-zero amount
			hasNonZero := false
			for _, amount := range twAction.Withdrawals {
				if amount > 0 {
					hasNonZero = true
					break
				}
			}
			if !hasNonZero {
				return ZeroTreasuryWithdrawalAmountError{}
			}
		}
	}
	return nil
}

// UtxoValidateBootstrapAllowedGovActions enforces the Conway bootstrap-phase
// restriction on which governance action types may be proposed.
//
// Pre-Plomin (PV9), only InfoAction, HardForkInitiation, and ParameterChange
// are permitted; TreasuryWithdrawal, NoConfidence, UpdateCommittee, and
// NewConstitution are rejected. A permitted ParameterChange is unrestricted in
// which parameters it updates, matching cardano-ledger's isBootstrapAction
// (Cardano.Ledger.Conway.Rules.Gov), whose ParameterChange arm matches
// unconditionally.
//
// At PV10 (Plomin) and later, all governance action types are allowed.
func UtxoValidateBootstrapAllowedGovActions(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !isInConwayBootstrapPhase(pp) {
		return nil
	}
	for _, proposal := range tx.ProposalProcedures() {
		govAction := proposal.GovAction()
		if isNilGovAction(govAction) {
			continue
		}
		// NOTE: closed-set type-switch over the 7 GovActionType constants in
		// ledger/common/gov.go. Unknown GovAction implementations are rejected
		// by the default arm; add an explicit case when a new action is supported.
		switch govAction.(type) {
		case *common.InfoGovAction:
			// always allowed
		case *common.HardForkInitiationGovAction:
			// allowed because it is the path out of bootstrap
		case *ConwayParameterChangeGovAction:
			// allowed whatever parameters it updates
		case *common.TreasuryWithdrawalGovAction:
			return BootstrapDisallowedGovActionError{
				ActionType: common.GovActionTypeTreasuryWithdrawal,
			}
		case *common.NoConfidenceGovAction:
			return BootstrapDisallowedGovActionError{
				ActionType: common.GovActionTypeNoConfidence,
			}
		case *common.UpdateCommitteeGovAction:
			return BootstrapDisallowedGovActionError{
				ActionType: common.GovActionTypeUpdateCommittee,
			}
		case *common.NewConstitutionGovAction:
			return BootstrapDisallowedGovActionError{
				ActionType: common.GovActionTypeNewConstitution,
			}
		default:
			return fmt.Errorf("unknown governance action type %T", govAction)
		}
	}
	return nil
}

// UtxoValidateProposalNetworkIds validates that all addresses in proposal procedures use correct network ID
func UtxoValidateProposalNetworkIds(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	networkId := ls.NetworkId()
	badAddrs := []common.Address{}

	for _, proposal := range tx.ProposalProcedures() {
		// Check the return address (where deposit goes back)
		returnAddr := proposal.RewardAccount()
		if returnAddr.NetworkId() != networkId {
			badAddrs = append(badAddrs, returnAddr)
		}

		// Check addresses within governance actions
		govAction := proposal.GovAction()
		if isNilGovAction(govAction) {
			continue
		}

		// TreasuryWithdrawalGovAction contains withdrawal addresses
		if twAction, ok := govAction.(*common.TreasuryWithdrawalGovAction); ok &&
			twAction != nil {
			for addr := range twAction.Withdrawals {
				if addr.NetworkId() != networkId {
					badAddrs = append(badAddrs, *addr)
				}
			}
		}
	}

	if len(badAddrs) == 0 {
		return nil
	}
	return WrongNetworkProposalAddressError{
		NetId: networkId,
		Addrs: badAddrs,
	}
}

// govActionPurpose identifies the "purpose" chain a governance action
// belongs to for ancestry (PrevGovActionId) validation, mirroring the
// GovPurposeId groupings in the cardano-ledger spec: HardFork, Committee
// (shared by NoConfidence and UpdateCommittee), Constitution, and
// PParamUpdate. TreasuryWithdrawal and Info actions have no ancestor field
// and therefore no purpose.
type govActionPurpose int

const (
	govPurposePParamUpdate govActionPurpose = iota
	govPurposeHardFork
	govPurposeCommittee
	govPurposeConstitution
)

// govActionAncestor returns the optional ancestor GovActionId referenced by
// a governance action along with its purpose group. ok is false for action
// types that carry no ancestor field (TreasuryWithdrawal, Info).
func govActionAncestor(
	ga common.GovAction,
) (ancestor *common.GovActionId, purpose govActionPurpose, ok bool) {
	if isNilGovAction(ga) {
		return nil, 0, false
	}
	switch a := ga.(type) {
	case common.ParameterChangeGovAction:
		return a.PreviousGovActionId(), govPurposePParamUpdate, true
	case *common.HardForkInitiationGovAction:
		return a.ActionId, govPurposeHardFork, true
	case *common.NoConfidenceGovAction:
		return a.ActionId, govPurposeCommittee, true
	case *common.UpdateCommitteeGovAction:
		return a.ActionId, govPurposeCommittee, true
	case *common.NewConstitutionGovAction:
		return a.ActionId, govPurposeConstitution, true
	default:
		return nil, 0, false
	}
}

// govActionTypePurpose maps a GovActionState's ActionType to its purpose
// group, for comparison against a proposal's referenced ancestor.
func govActionTypePurpose(
	actionType common.GovActionType,
) (govActionPurpose, bool) {
	switch actionType {
	case common.GovActionTypeParameterChange:
		return govPurposePParamUpdate, true
	case common.GovActionTypeHardForkInitiation:
		return govPurposeHardFork, true
	case common.GovActionTypeNoConfidence, common.GovActionTypeUpdateCommittee:
		return govPurposeCommittee, true
	case common.GovActionTypeNewConstitution:
		return govPurposeConstitution, true
	case common.GovActionTypeTreasuryWithdrawal, common.GovActionTypeInfo:
		// TreasuryWithdrawal and Info actions carry no ancestor and
		// therefore have no purpose chain.
		return 0, false
	default:
		return 0, false
	}
}

// protocolVersionCanFollow reports whether newPV may legally succeed curPV,
// per the cardano-ledger pvCanFollow predicate: either the major version
// increments by exactly one and the minor version resets to zero, or the
// major version is unchanged and the minor version increments by exactly
// one. The minor version is 32 bits wide and its successor is computed in
// 32 bits, so it wraps from the maximum to zero.
func protocolVersionCanFollow(
	curMajor, curMinor, newMajor, newMinor uint,
) bool {
	if newMajor == curMajor+1 && newMinor == 0 {
		return true
	}
	return newMajor == curMajor && curMinor <= math.MaxUint32 &&
		newMinor == uint(uint32(curMinor)+1)
}

// txGovProposal is a governance action proposed by the transaction under
// validation, together with its position in the transaction's proposal
// procedures.
type txGovProposal struct {
	idx    int
	action common.GovAction
}

// governanceProposalIndexFits reports whether an int can be represented by
// the uint32 index carried in a governance action ID. Converting first to
// uint64 keeps the comparison well-typed on 32-bit targets, where the
// untyped math.MaxUint32 constant cannot be represented by int.
func governanceProposalIndexFits(idx int) bool {
	return idx >= 0 && int64(idx) <= int64(math.MaxUint32)
}

// txProposalActions indexes the governance actions proposed by tx itself by
// the governance action id each one receives once the transaction is
// accepted, (transaction id, proposal index).
//
// cardano-ledger's conwayGovTransition folds processProposal over the
// proposal procedures in order and threads the accumulated Proposals through
// every subsequent check, so a proposal may name an earlier proposal of the
// same transaction as its predecessor, and a vote may refer to an action
// proposed by its own transaction. Rules that only consult the ledger state
// would reject those as unknown.
func txProposalActions(
	tx common.Transaction,
) map[common.GovActionId]txGovProposal {
	proposals := tx.ProposalProcedures()
	if len(proposals) == 0 {
		return nil
	}
	txId := tx.Hash()
	ret := make(map[common.GovActionId]txGovProposal, len(proposals))
	for idx, proposal := range proposals {
		if !governanceProposalIndexFits(idx) {
			break
		}
		actionId := common.GovActionId{
			TransactionId: txId,
			GovActionIdx:  uint32(idx), // #nosec G115 -- bounded above
		}
		ret[actionId] = txGovProposal{idx: idx, action: proposal.GovAction()}
	}
	return ret
}

// govActionResolver answers questions about the governance action a voting
// procedure names, consulting the proposals of the transaction under
// validation before the ledger state.
//
// cardano-ledger's conwayGovTransition folds the transaction's proposals into
// the proposal set before checking its votes
// (eras/conway/impl/src/Cardano/Ledger/Conway/Rules/Gov.hs at commit
// 08773e9a8f911f67209560a4e401369cbb21a0cb), so a vote may name an action its
// own transaction proposes. A rule that only consults the ledger state either
// rejects such a vote as unknown or leaves its restriction unenforced.
//
// The proposal index is built lazily, so a transaction with no voting
// procedures or no proposals pays nothing.
type govActionResolver struct {
	tx        common.Transaction
	ls        common.LedgerState
	proposals map[common.GovActionId]txGovProposal
	loaded    bool
}

// txProposal returns the proposal of the transaction under validation that
// receives actionId once the transaction is accepted.
func (r *govActionResolver) txProposal(
	actionId common.GovActionId,
) (txGovProposal, bool) {
	if !r.loaded {
		r.proposals = txProposalActions(r.tx)
		r.loaded = true
	}
	proposal, ok := r.proposals[actionId]
	return proposal, ok
}

// exists reports whether actionId names a governance action the ledger state
// records or the transaction under validation proposes. A proposal whose
// action contents are absent still counts as existing: a proposal procedure
// always carries an action on the wire, and cardano-ledger adds the proposal
// to the folded proposal set regardless of what it proposes.
func (r *govActionResolver) exists(actionId common.GovActionId) bool {
	if r.ls != nil && r.ls.GovActionExists(actionId) {
		return true
	}
	_, ok := r.txProposal(actionId)
	return ok
}

func (r *govActionResolver) resolveRequired(
	actionId common.GovActionId,
) (actionType common.GovActionType, action common.GovAction, err error) {
	if proposal, found := r.txProposal(actionId); found {
		if isNilGovAction(proposal.action) {
			return 0, nil, GovernanceStateUnavailableError{
				ActionId: &actionId,
				Field:    "transaction proposal contents",
			}
		}
		resolvedType, ok := govActionValidationType(proposal.action)
		if !ok {
			return 0, nil, GovernanceStateUnavailableError{
				ActionId: &actionId,
				Field:    "transaction proposal type",
			}
		}
		return resolvedType, proposal.action, nil
	}
	if r.ls == nil {
		return 0, nil, GovernanceStateUnavailableError{
			ActionId: &actionId,
			Field:    "ledger state",
		}
	}
	actionState, lookupErr := r.ls.GovActionById(actionId)
	if lookupErr != nil {
		return 0, nil, GovernanceStateUnavailableError{
			ActionId: &actionId,
			Field:    "governance action lookup",
			Err:      lookupErr,
		}
	}
	if actionState == nil {
		return 0, nil, UnknownGovActionIdError{
			ActionIds: []common.GovActionId{actionId},
		}
	}
	return actionState.ActionType, actionState.Action, nil
}

// resolveVoted resolves the action a vote names for the vote restriction
// rules. found is false for an action neither the transaction nor the ledger
// state records: like checkBootstrapVotes and checkVotersAreValid
// (Rules/Gov.hs), which see only votes on existing actions, those rules leave
// it to UtxoValidateUnknownGovActionIds.
func (r *govActionResolver) resolveVoted(
	actionId common.GovActionId,
) (
	actionType common.GovActionType,
	action common.GovAction,
	found bool,
	err error,
) {
	actionType, action, err = r.resolveRequired(actionId)
	var unknown UnknownGovActionIdError
	if errors.As(err, &unknown) {
		return 0, nil, false, nil
	}
	return actionType, action, err == nil, err
}

// govActionValidationType classifies an action for shared governance rules.
// Unlike the Conway wire constructor, validation accepts the era-independent
// parameter-change action contract implemented by later eras.
func govActionValidationType(
	action common.GovAction,
) (common.GovActionType, bool) {
	if isNilGovAction(action) {
		return 0, false
	}
	if _, ok := action.(common.ParameterChangeGovAction); ok {
		return common.GovActionTypeParameterChange, true
	}
	actionType, err := conwayGovActionType(action)
	if err != nil {
		return 0, false
	}
	return common.GovActionType(actionType), true
}

// hardForkProposedVersion returns the protocol version proposed by a
// HardForkInitiation action. ok is false for any other action type, matching
// the pattern match on HardForkInitiation in cardano-ledger's
// preceedingHardFork.
func hardForkProposedVersion(
	action common.GovAction,
) (major, minor uint, ok bool) {
	hf, isHardFork := action.(*common.HardForkInitiationGovAction)
	if !isHardFork || hf == nil {
		return 0, 0, false
	}
	return hf.ProtocolVersion.Major, hf.ProtocolVersion.Minor, true
}

// govPurposeRoots returns the current root of each governance-action purpose
// chain.
func govPurposeRoots(
	ls common.LedgerState,
) (*common.GovPurposeRoots, error) {
	rootsState, ok := common.GovPurposeRootsStateFor(ls)
	if !ok {
		return nil, GovernanceStateUnavailableError{
			Field: "governance purpose roots",
		}
	}
	roots, err := rootsState.GovPurposeRoots()
	if err != nil {
		return nil, GovernanceStateUnavailableError{
			Field: "governance purpose roots",
			Err:   err,
		}
	}
	if roots == nil {
		return nil, GovernanceStateUnavailableError{
			Field: "governance purpose roots",
		}
	}
	return roots, nil
}

// govPurposeRootId returns the root governance action id recorded for a
// purpose, or nil when nothing of that purpose has been enacted yet.
func govPurposeRootId(
	roots *common.GovPurposeRoots,
	purpose govActionPurpose,
) *common.GovActionId {
	if roots == nil {
		return nil
	}
	switch purpose {
	case govPurposePParamUpdate:
		return roots.PParamUpdate
	case govPurposeHardFork:
		return roots.HardFork
	case govPurposeCommittee:
		return roots.Committee
	case govPurposeConstitution:
		return roots.Constitution
	default:
		return nil
	}
}

// UtxoValidateGovActionWellFormedness performs structural well-formedness
// checks on governance actions beyond the ParameterChange-specific checks in
// UtxoValidateProposalProcedures (ConwayGovPredFailure.MalformedProposal),
// plus the ConflictingCommitteeUpdate check for UpdateCommittee actions.
func UtxoValidateGovActionWellFormedness(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	for _, proposal := range tx.ProposalProcedures() {
		govAction := proposal.GovAction()
		if isNilGovAction(govAction) {
			return MalformedGovActionError{
				Reason: "governance action cannot be nil",
			}
		}

		// A governance policy hash, when present, must be a 28-byte script
		// hash.
		if withPolicy, ok := govAction.(common.GovActionWithPolicy); ok {
			policyHash := withPolicy.GetPolicyHash()
			if policyHash != nil &&
				len(policyHash) != common.Blake2b224Size {
				return MalformedGovActionError{
					Reason: fmt.Sprintf(
						"policy hash has invalid length %d, expected %d",
						len(policyHash),
						common.Blake2b224Size,
					),
				}
			}
		}

		switch a := govAction.(type) {
		case *common.NewConstitutionGovAction:
			if l := len(a.Constitution.ScriptHash); a.Constitution.ScriptHash != nil &&
				l != common.Blake2b224Size {
				return MalformedGovActionError{
					Reason: fmt.Sprintf(
						"constitution script hash has invalid length %d, expected %d",
						l,
						common.Blake2b224Size,
					),
				}
			}

		case *common.UpdateCommitteeGovAction:
			if !tx.IsValid() {
				continue
			}
			if err := a.Validate(); err != nil {
				return MalformedGovActionError{Reason: err.Error()}
			}
			// common.Credential embeds cbor.DecodeStoreCbor (a slice field),
			// making it non-comparable, so key the set on its logical
			// (CredType, Credential hash) value instead.
			type credKey struct {
				credType uint
				hash     common.Blake2b224
			}
			removed := make(map[credKey]bool, len(a.Credentials))
			for _, cred := range a.Credentials {
				removed[credKey{credType: cred.CredType, hash: cred.Credential}] = true
			}
			var conflicting []common.Credential
			for cred := range a.CredEpochs {
				if cred == nil {
					continue
				}
				if removed[credKey{credType: cred.CredType, hash: cred.Credential}] {
					conflicting = append(conflicting, *cred)
				}
			}
			if len(conflicting) > 0 {
				// Map iteration order is non-deterministic; sort before
				// constructing the error so the message is reproducible
				// across runs.
				slices.SortFunc(
					conflicting,
					func(a, b common.Credential) int {
						if a.CredType != b.CredType {
							if a.CredType < b.CredType {
								return -1
							}
							return 1
						}
						return bytes.Compare(
							a.Credential.Bytes(),
							b.Credential.Bytes(),
						)
					},
				)
				return ConflictingCommitteeUpdateError{Credentials: conflicting}
			}
		}
	}
	return UtxoValidateGuardrailsScriptHash(tx, slot, ls, pp)
}

// UtxoValidateGuardrailsScriptHash requires parameter-change and
// treasury-withdrawal proposals to carry exactly the optional guardrails
// script hash of the current constitution. Nil is the absent representation,
// so absent/absent succeeds while either one-sided presence or differing
// hashes fails.
func UtxoValidateGuardrailsScriptHash(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}
	var actions []common.GovActionWithPolicy
	for _, proposal := range tx.ProposalProcedures() {
		if proposal == nil {
			continue
		}
		govAction := proposal.GovAction()
		if isNilGovAction(govAction) {
			continue
		}
		withPolicy, ok := govAction.(common.GovActionWithPolicy)
		if ok {
			actions = append(actions, withPolicy)
		}
	}
	if len(actions) == 0 {
		return nil
	}
	if ls == nil {
		return ConstitutionLookupError{
			Err: errors.New("ledger state is nil"),
		}
	}
	constitution, err := ls.Constitution()
	if err != nil {
		return ConstitutionLookupError{Err: err}
	}
	var expected []byte
	if constitution != nil {
		expected = constitution.ScriptHash
		if expected != nil && len(expected) != common.Blake2b224Size {
			return MalformedConstitutionError{
				ScriptHashLength: len(expected),
			}
		}
	}
	for _, action := range actions {
		actual := action.GetPolicyHash()
		if (actual == nil) != (expected == nil) ||
			!bytes.Equal(actual, expected) {
			return InvalidGuardrailsScriptHashError{
				Actual:   bytes.Clone(actual),
				Expected: bytes.Clone(expected),
			}
		}
	}
	return nil
}

// UtxoValidateHardForkCanFollow checks that a HardForkInitiation governance
// action's proposed protocol version can legally follow the protocol version
// it succeeds (ConwayGovPredFailure.ProposalCantFollow).
//
// This mirrors preceedingHardFork plus the pvCanFollow guard in
// cardano-ledger's conwayGovTransition
// (eras/conway/impl/src/Cardano/Ledger/Conway/Rules/Gov.hs lines 488-499 and
// 673-695 at commit 08773e9a8f911f67209560a4e401369cbb21a0cb):
//
//   - a proposed major version more than one above the currently enacted
//     major version is compared against the enacted version, so a chain of
//     pending proposals cannot be used to jump ahead;
//   - otherwise a proposal with a predecessor is compared against that
//     predecessor's proposed protocol version, taken from the transaction
//     itself for a predecessor proposed by the same transaction, from the
//     current protocol parameters for the hard-fork purpose root, or from
//     the ledger state's record of another referenced action;
//   - a proposal with no predecessor is compared against the enacted
//     version.
//
// A predecessor not proposed by the same transaction needs the purpose roots
// (common.GovPurposeRootsState): GovActionById does not return the enacted
// root, so without them a root predecessor would look unknown. Missing roots
// are reported as GovernanceStateUnavailableError.
//
// A non-root predecessor whose contents the ledger state does not record (see
// common.GovActionState.Action) is reported as GovernanceStateUnavailableError
// rather than checked against the wrong reference version; the predecessor's
// existence and purpose are validated by UtxoValidateProposalAncestry.
func UtxoValidateHardForkCanFollow(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	conwayPp, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	curPV := conwayPp.ProtocolVersion
	var txProposals map[common.GovActionId]txGovProposal
	txProposalsLoaded := false
	for idx, proposal := range tx.ProposalProcedures() {
		hf, ok := proposal.GovAction().(*common.HardForkInitiationGovAction)
		if !ok || hf == nil {
			continue
		}
		newPV := hf.ProtocolVersion
		// Equivalent to `Just (pvMajor newProtVer) > succVersion (pvMajor
		// current)` without risking an overflow on curPV.Major+1.
		majorTooHigh := newPV.Major > curPV.Major &&
			newPV.Major-curPV.Major > 1
		refMajor, refMinor := curPV.Major, curPV.Minor
		if hf.ActionId != nil && !majorTooHigh {
			if !txProposalsLoaded {
				txProposals = txProposalActions(tx)
				txProposalsLoaded = true
			}
			var ancestorAction common.GovAction
			rootPredecessor := false
			if txProposal, ok := txProposals[*hf.ActionId]; ok {
				if txProposal.idx >= idx {
					// Only an earlier proposal of the same transaction has
					// been folded into the proposal set at this point; a
					// forward or self reference is reported by
					// UtxoValidateProposalAncestry.
					continue
				}
				ancestorAction = txProposal.action
			} else {
				// GovActionById does not return the enacted root, so the
				// root must be known before a lookup miss can mean that
				// the predecessor does not exist.
				roots, err := govPurposeRoots(ls)
				if err != nil {
					return err
				}
				rootPredecessor = roots.HardFork != nil &&
					*roots.HardFork == *hf.ActionId
				if !rootPredecessor {
					if ls == nil {
						return GovernanceStateUnavailableError{
							ActionId: hf.ActionId,
							Field:    "hard-fork predecessor",
						}
					}
					ancestorState, err := ls.GovActionById(*hf.ActionId)
					if err != nil {
						return GovernanceStateUnavailableError{
							ActionId: hf.ActionId,
							Field:    "hard-fork predecessor",
							Err:      err,
						}
					}
					if ancestorState == nil {
						return InvalidGovActionAncestorError{
							ActionId: *hf.ActionId,
							Reason:   "referenced hard-fork predecessor does not exist",
						}
					}
					ancestorAction = ancestorState.Action
				}
			}
			if !rootPredecessor {
				if isNilGovAction(ancestorAction) {
					return GovernanceStateUnavailableError{
						ActionId: hf.ActionId,
						Field:    "hard-fork predecessor contents",
					}
				}
				major, minor, isHardFork := hardForkProposedVersion(
					ancestorAction,
				)
				if !isHardFork {
					// A predecessor of another purpose is reported by
					// UtxoValidateProposalAncestry.
					continue
				}
				refMajor, refMinor = major, minor
			}
		}
		if !protocolVersionCanFollow(
			refMajor,
			refMinor,
			newPV.Major,
			newPV.Minor,
		) {
			return BadHardForkProtocolVersionError{
				Supplied: common.ProtocolParametersProtocolVersion{
					Major: newPV.Major,
					Minor: newPV.Minor,
				},
				Expected: common.ProtocolParametersProtocolVersion{
					Major: refMajor,
					Minor: refMinor,
				},
			}
		}
	}
	return nil
}

// UtxoValidateProposalAncestry checks that a governance action's optional
// PrevGovActionId names a valid predecessor in its purpose chain
// (ConwayGovPredFailure.InvalidPrevGovActionId).
//
// cardano-ledger accepts a proposal only when runProposalsAddAction can
// attach it to the purpose's tree
// (eras/conway/impl/src/Cardano/Ledger/Conway/Governance/Proposals.hs lines
// 305-334 at commit 08773e9a8f911f67209560a4e401369cbb21a0cb, reached from
// the proposalsAddAction call in conwayGovTransition,
// eras/conway/impl/src/Cardano/Ledger/Conway/Rules/Gov.hs lines 550-556):
// the proposal's predecessor must either equal the current root of that
// purpose chain, including the case where both are absent, or be a live
// proposal of that purpose. A RATIFY expiry classification remains live until
// EPOCH applies it and removes the action from the proposal tree.
//
// The current root is required whenever the transaction proposes an action
// that belongs to a purpose chain.
func UtxoValidateProposalAncestry(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	proposals := tx.ProposalProcedures()
	if len(proposals) == 0 {
		return nil
	}
	needsRoots := false
	for _, proposal := range proposals {
		if proposal == nil {
			continue
		}
		_, _, hasPurpose := govActionAncestor(proposal.GovAction())
		if hasPurpose {
			needsRoots = true
			break
		}
	}
	if !needsRoots {
		return nil
	}
	roots, err := govPurposeRoots(ls)
	if err != nil {
		return fmt.Errorf("governance purpose roots lookup failed: %w", err)
	}
	txProposals := txProposalActions(tx)
	for idx, proposal := range proposals {
		govAction := proposal.GovAction()
		if isNilGovAction(govAction) {
			continue
		}
		ancestorId, purpose, hasPurpose := govActionAncestor(govAction)
		if !hasPurpose {
			continue
		}
		rootId := govPurposeRootId(roots, purpose)
		if ancestorId == nil {
			// A proposal without a predecessor is only valid while the
			// purpose chain has no root.
			if rootId == nil {
				continue
			}
			return InvalidGovActionAncestorError{
				ActionId: *rootId,
				Reason: "proposal has no predecessor but the purpose chain " +
					"root is set",
			}
		}
		// The predecessor is the current root of its purpose chain.
		if rootId != nil && rootId.Equal(*ancestorId) {
			continue
		}
		// The predecessor is an earlier proposal of the same purpose in this
		// same transaction.
		if txProposal, ok := txProposals[*ancestorId]; ok {
			if txProposal.idx < idx && txProposal.action != nil {
				_, txPurpose, txHasPurpose := govActionAncestor(
					txProposal.action,
				)
				if txHasPurpose && txPurpose == purpose {
					continue
				}
			}
			return InvalidGovActionAncestorError{
				ActionId: *ancestorId,
				Reason: "referenced ancestor governance action is not an " +
					"earlier proposal of the same purpose in this transaction",
			}
		}
		// Otherwise the predecessor must be a live proposal of the same
		// purpose recorded in the ledger state.
		if ls == nil {
			return InvalidGovActionAncestorError{
				ActionId: *ancestorId,
				Reason:   "no ledger state available to resolve the ancestor",
			}
		}
		ancestorState, err := ls.GovActionById(*ancestorId)
		if err != nil {
			return InvalidGovActionAncestorError{
				ActionId: *ancestorId,
				Reason:   fmt.Sprintf("lookup failed: %v", err),
			}
		}
		if ancestorState == nil {
			return InvalidGovActionAncestorError{
				ActionId: *ancestorId,
				Reason:   "referenced ancestor governance action does not exist",
			}
		}
		ancestorPurpose, ok := govActionTypePurpose(ancestorState.ActionType)
		if !ok || ancestorPurpose != purpose {
			return InvalidGovActionAncestorError{
				ActionId: *ancestorId,
				Reason:   "referenced ancestor governance action has a mismatched purpose",
			}
		}
		// Expiry classification does not remove an action from the live
		// proposal tree. EPOCH applies that result later; until then, child
		// proposals may still name this ancestor. Votes have a separate
		// expiry check in UtxoValidateVotingOnExpiredGovAction.
	}
	return nil
}

// UtxoValidateProposalDeposit checks that every proposal procedure's deposit
// exactly matches the protocol's GovActionDeposit parameter
// (ConwayGovPredFailure.ProposalDepositIncorrect).
func UtxoValidateProposalDeposit(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	conwayPp, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	for _, proposal := range tx.ProposalProcedures() {
		if proposal.Deposit() != conwayPp.GovActionDeposit {
			return ProposalDepositIncorrectError{
				Supplied: proposal.Deposit(),
				Expected: conwayPp.GovActionDeposit,
			}
		}
	}
	return nil
}

// UtxoValidateProposalReturnAccounts checks that a proposal's return
// (refund) address, and any treasury withdrawal destination addresses, are
// registered reward accounts (ConwayGovPredFailure.ProposalReturnAccountDoesNotExist
// and TreasuryWithdrawalReturnAccountsDoNotExist).
//
// NOTE: this check is genuinely skipped during the Conway bootstrap phase
// (PV9) per the reference implementation: `conwayGovTransition` in
// cardano-ledger's `Cardano.Ledger.Conway.Rules.Gov`
// (eras/conway/impl/src/Cardano/Ledger/Conway/Rules/Gov.hs) wraps this exact
// pair of checks in
// `unless (hardforkConwayBootstrapPhase $ pp ^. ppProtocolVersionL) $ do ...`
// immediately before the ProposalDepositIncorrect check. Bootstrap-phase
// proposals are otherwise restricted to a narrow allow-list of action types
// (see UtxoValidateBootstrapAllowedGovActions /
// DisallowedProposalDuringBootstrap upstream), so this is a deliberate spec
// relaxation, not an oversight.
func UtxoValidateProposalReturnAccounts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if isInConwayBootstrapPhase(pp) {
		return nil
	}
	proposals := tx.ProposalProcedures()
	if len(proposals) == 0 {
		return nil
	}
	// The reference (conwayGovTransition, processProposal) checks the
	// return address and treasury withdrawal addresses against
	// certStateAfterCERTS, not against pre-transaction ledger state: a
	// stake account this same transaction registers via an earlier
	// certificate is a valid return account (gouroboros#2386).
	overlay := newConwayCertsOverlay(tx, ls)
	isRegistered := func(addr common.Address) bool {
		// The CDDL reward_account type only permits the two
		// none-payment-credential address types (AddressTypeNoneKey /
		// AddressTypeNoneScript). addr.StakeCredential() also succeeds for
		// base, pointer, and enterprise addresses that happen to carry a
		// staking payload, so without this check a base address would be
		// wrongly accepted as a valid reward account here.
		addrType := addr.Type()
		if addrType != common.AddressTypeNoneKey &&
			addrType != common.AddressTypeNoneScript {
			return false
		}
		cred, ok := addr.StakeCredential()
		return ok && overlay.IsStakeCredentialRegistered(cred)
	}
	for _, proposal := range proposals {
		returnAddr := proposal.RewardAccount()
		if !isRegistered(returnAddr) {
			return ProposalReturnAccountDoesNotExistError{Address: returnAddr}
		}

		govAction := proposal.GovAction()
		twAction, ok := govAction.(*common.TreasuryWithdrawalGovAction)
		if !ok || twAction == nil {
			continue
		}
		var badAddrs []common.Address
		for addr := range twAction.Withdrawals {
			if addr == nil {
				continue
			}
			if !isRegistered(*addr) {
				badAddrs = append(badAddrs, *addr)
			}
		}
		if len(badAddrs) > 0 {
			// Map iteration order is non-deterministic; sort before
			// constructing the error so the message is reproducible
			// across runs.
			slices.SortFunc(
				badAddrs,
				func(a, b common.Address) int {
					aBytes, _ := a.Bytes()
					bBytes, _ := b.Bytes()
					return bytes.Compare(aBytes, bBytes)
				},
			)
			return TreasuryWithdrawalReturnAccountsDoNotExistError{
				Addresses: badAddrs,
			}
		}
	}
	return nil
}

// validateProtocolParameterUpdate validates that a PPU is well-formed
func validateProtocolParameterUpdate(
	ppu *ConwayProtocolParameterUpdate,
	protocolParameters ...common.ProtocolParameters,
) error {
	if err := validateConwayProtocolParameterUpdate(ppu); err != nil {
		return err
	}
	// Check if PPU is empty (no fields set)
	if ppu.MinFeeA == nil &&
		ppu.MinFeeB == nil &&
		ppu.MaxBlockBodySize == nil &&
		ppu.MaxTxSize == nil &&
		ppu.MaxBlockHeaderSize == nil &&
		ppu.KeyDeposit == nil &&
		ppu.PoolDeposit == nil &&
		ppu.MaxEpoch == nil &&
		ppu.NOpt == nil &&
		ppu.A0 == nil &&
		ppu.Rho == nil &&
		ppu.Tau == nil &&
		ppu.ProtocolVersion == nil &&
		ppu.MinPoolCost == nil &&
		ppu.AdaPerUtxoByte == nil &&
		len(ppu.CostModels) == 0 &&
		ppu.ExecutionCosts == nil &&
		ppu.MaxTxExUnits == nil &&
		ppu.MaxBlockExUnits == nil &&
		ppu.MaxValueSize == nil &&
		ppu.CollateralPercentage == nil &&
		ppu.MaxCollateralInputs == nil &&
		ppu.PoolVotingThresholds == nil &&
		ppu.DRepVotingThresholds == nil &&
		ppu.MinCommitteeSize == nil &&
		ppu.CommitteeTermLimit == nil &&
		ppu.GovActionValidityPeriod == nil &&
		ppu.GovActionDeposit == nil &&
		ppu.DRepDeposit == nil &&
		ppu.DRepInactivityPeriod == nil &&
		ppu.MinFeeRefScriptCostPerByte == nil {
		return ProtocolParameterUpdateEmptyError{}
	}

	return ValidateProtocolParameterUpdateNonZeroFields(
		ppu,
		protocolParameters...,
	)
}

// ValidateProtocolParameterUpdateNonZeroFields applies shared Conway and
// Dijkstra zero-value and protocol-version checks to Conway-era fields.
func ValidateProtocolParameterUpdateNonZeroFields(
	ppu *ConwayProtocolParameterUpdate,
	protocolParameters ...common.ProtocolParameters,
) error {
	if ppu == nil {
		return ConwayProtocolParameterUpdateError{
			FieldName: "update",
			Reason:    "cannot be nil",
		}
	}
	// Validate individual fields that cannot be zero.
	if ppu.MaxBlockHeaderSize != nil && *ppu.MaxBlockHeaderSize == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "maxBHSize",
			Value:     *ppu.MaxBlockHeaderSize,
		}
	}

	if ppu.MaxTxSize != nil && *ppu.MaxTxSize == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "maxTxSize",
			Value:     *ppu.MaxTxSize,
		}
	}

	if ppu.MaxValueSize != nil && *ppu.MaxValueSize == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "maxValSize",
			Value:     uint(*ppu.MaxValueSize),
		}
	}

	if ppu.MaxBlockBodySize != nil && *ppu.MaxBlockBodySize == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "maxBlockBodySize",
			Value:     *ppu.MaxBlockBodySize,
		}
	}
	var major uint
	var pp common.ProtocolParameters
	if len(protocolParameters) > 0 {
		pp = protocolParameters[0]
	}
	if pp == nil &&
		((ppu.AdaPerUtxoByte != nil && *ppu.AdaPerUtxoByte == 0) ||
			(ppu.NOpt != nil && *ppu.NOpt == 0)) {
		return common.ProtocolParameterUpdateProtocolVersionUnavailableError{}
	}
	if pp != nil {
		versionedPparams, ok := pp.(interface{ ProtocolMajorVersion() uint })
		if !ok {
			return common.ProtocolParameterUpdateProtocolVersionUnavailableError{}
		}
		major = versionedPparams.ProtocolMajorVersion()
	}
	if ppu.CollateralPercentage != nil && *ppu.CollateralPercentage == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "collateralPercentage",
		}
	}
	if ppu.CommitteeTermLimit != nil && *ppu.CommitteeTermLimit == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "committeeMaxTermLength",
		}
	}
	if ppu.GovActionValidityPeriod != nil && *ppu.GovActionValidityPeriod == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "govActionLifetime",
		}
	}
	if ppu.PoolDeposit != nil && *ppu.PoolDeposit == 0 {
		return ProtocolParameterUpdateFieldZeroError{FieldName: "poolDeposit"}
	}
	if ppu.GovActionDeposit != nil && *ppu.GovActionDeposit == 0 {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "govActionDeposit",
		}
	}
	if ppu.DRepDeposit != nil && *ppu.DRepDeposit == 0 {
		return ProtocolParameterUpdateFieldZeroError{FieldName: "drepDeposit"}
	}
	if ppu.AdaPerUtxoByte != nil && *ppu.AdaPerUtxoByte == 0 &&
		major >= common.ProtocolVersionPlomin {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "coinsPerUTxOByte",
		}
	}
	if ppu.NOpt != nil && *ppu.NOpt == 0 &&
		major >= common.ProtocolVersionVanRossem {
		return ProtocolParameterUpdateFieldZeroError{
			FieldName: "nOptimalPoolCount",
		}
	}

	return nil
}

// validateConwayProtocolParameterUpdate enforces the domains from the
// Conway protocol-parameter CDDL. It is shared by CBOR decoding and the
// proposal rule so programmatically constructed updates cannot bypass the
// wire checks.
func validateConwayProtocolParameterUpdate(
	ppu *ConwayProtocolParameterUpdate,
) error {
	if ppu == nil {
		return ConwayProtocolParameterUpdateError{
			FieldName: "update",
			Reason:    "cannot be nil",
		}
	}
	if err := common.ValidateCostModelLanguageIDs(ppu.CostModels); err != nil {
		return invalidConwayParameterField("costModels", err.Error())
	}
	if err := validateConwayProtocolParameterIntegerWidths(ppu); err != nil {
		return err
	}
	if ppu.A0 != nil && !validNonNegativeRat(ppu.A0) {
		return invalidConwayParameterField("a0", "must be nonnegative")
	}
	if ppu.Rho != nil && !validUnitRat(ppu.Rho) {
		return invalidConwayParameterField("rho", "must be in [0,1]")
	}
	if ppu.Tau != nil && !validUnitRat(ppu.Tau) {
		return invalidConwayParameterField("tau", "must be in [0,1]")
	}
	if ppu.ExecutionCosts != nil {
		if !validNonNegativeRat(ppu.ExecutionCosts.MemPrice) {
			return invalidConwayParameterField(
				"executionCosts.memory", "must be nonnegative",
			)
		}
		if !validNonNegativeRat(ppu.ExecutionCosts.StepPrice) {
			return invalidConwayParameterField(
				"executionCosts.steps", "must be nonnegative",
			)
		}
	}
	if err := validateConwayExUnits(ppu.MaxTxExUnits, "maxTxExUnits"); err != nil {
		return err
	}
	if err := validateConwayExUnits(ppu.MaxBlockExUnits, "maxBlockExUnits"); err != nil {
		return err
	}
	if ppu.MinFeeRefScriptCostPerByte != nil &&
		!validNonNegativeRat(ppu.MinFeeRefScriptCostPerByte) {
		return invalidConwayParameterField(
			"minFeeRefScriptCostPerByte", "must be nonnegative",
		)
	}
	if ppu.PoolVotingThresholds != nil {
		for _, item := range []struct {
			name string
			rat  cbor.Rat
		}{
			{"motionNoConfidence", ppu.PoolVotingThresholds.MotionNoConfidence},
			{"committeeNormal", ppu.PoolVotingThresholds.CommitteeNormal},
			{"committeeNoConfidence", ppu.PoolVotingThresholds.CommitteeNoConfidence},
			{"hardForkInitiation", ppu.PoolVotingThresholds.HardForkInitiation},
			{"ppSecurityGroup", ppu.PoolVotingThresholds.PpSecurityGroup},
		} {
			name, rat := item.name, item.rat
			if !validUnitRat(&rat) {
				return invalidConwayParameterField(
					"poolVotingThresholds."+name, "must be in [0,1]",
				)
			}
		}
	}
	if ppu.DRepVotingThresholds != nil {
		for _, item := range []struct {
			name string
			rat  cbor.Rat
		}{
			{"motionNoConfidence", ppu.DRepVotingThresholds.MotionNoConfidence},
			{"committeeNormal", ppu.DRepVotingThresholds.CommitteeNormal},
			{"committeeNoConfidence", ppu.DRepVotingThresholds.CommitteeNoConfidence},
			{"updateToConstitution", ppu.DRepVotingThresholds.UpdateToConstitution},
			{"hardForkInitiation", ppu.DRepVotingThresholds.HardForkInitiation},
			{"ppNetworkGroup", ppu.DRepVotingThresholds.PpNetworkGroup},
			{"ppEconomicGroup", ppu.DRepVotingThresholds.PpEconomicGroup},
			{"ppTechnicalGroup", ppu.DRepVotingThresholds.PpTechnicalGroup},
			{"ppGovGroup", ppu.DRepVotingThresholds.PpGovGroup},
			{"treasuryWithdrawal", ppu.DRepVotingThresholds.TreasuryWithdrawal},
		} {
			name, rat := item.name, item.rat
			if !validUnitRat(&rat) {
				return invalidConwayParameterField(
					"drepVotingThresholds."+name, "must be in [0,1]",
				)
			}
		}
	}
	return nil
}

// ValidateProtocolParameterUpdate checks Conway protocol-parameter update
// domains for both decoded and programmatically constructed updates.
func ValidateProtocolParameterUpdate(
	update *ConwayProtocolParameterUpdate,
) error {
	return validateConwayProtocolParameterUpdate(update)
}

func validateConwayProtocolParameterIntegerWidths(
	ppu *ConwayProtocolParameterUpdate,
) error {
	word32Fields := []struct {
		name  string
		value *uint
	}{
		{"maxBlockBodySize", ppu.MaxBlockBodySize},
		{"maxTxSize", ppu.MaxTxSize},
		{"maxEpoch", ppu.MaxEpoch},
		{"maxValueSize", ppu.MaxValueSize},
	}
	for _, field := range word32Fields {
		if field.value != nil && uint64(*field.value) > math.MaxUint32 {
			return invalidConwayParameterField(field.name, "must fit Word32")
		}
	}
	word16Fields := []struct {
		name  string
		value *uint
	}{
		{"maxBlockHeaderSize", ppu.MaxBlockHeaderSize},
		{"nOpt", ppu.NOpt},
		{"collateralPercentage", ppu.CollateralPercentage},
		{"maxCollateralInputs", ppu.MaxCollateralInputs},
		{"minCommitteeSize", ppu.MinCommitteeSize},
	}
	for _, field := range word16Fields {
		if field.value != nil && uint64(*field.value) > math.MaxUint16 {
			return invalidConwayParameterField(field.name, "must fit Word16")
		}
	}
	word32EpochFields := []struct {
		name  string
		value *uint64
	}{
		{"committeeTermLimit", ppu.CommitteeTermLimit},
		{"govActionValidityPeriod", ppu.GovActionValidityPeriod},
		{"dRepInactivityPeriod", ppu.DRepInactivityPeriod},
	}
	for _, field := range word32EpochFields {
		if field.value != nil && *field.value > math.MaxUint32 {
			return invalidConwayParameterField(field.name, "must fit Word32")
		}
	}
	return nil
}

func invalidConwayParameterField(field, reason string) error {
	return ConwayProtocolParameterUpdateError{FieldName: field, Reason: reason}
}

func validNonNegativeRat(rat *cbor.Rat) bool {
	return common.ValidateNonNegativeInterval(rat, false) == nil
}

func validUnitRat(rat *cbor.Rat) bool {
	return common.ValidateNonNegativeInterval(rat, true) == nil
}

func validateConwayExUnits(units *common.ExUnits, field string) error {
	if units == nil {
		return nil
	}
	if units.Memory < 0 || units.Steps < 0 {
		return invalidConwayParameterField(field, "must be nonnegative")
	}
	return nil
}

// UtxoValidateIsValidFlag ensures transactions marked invalid have Plutus scripts
func UtxoValidateIsValidFlag(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// If IsValid is true, no check needed
	if tx.IsValid() {
		return nil
	}

	// If IsValid is false, transaction must have redeemers (indicating phase-2 validation)
	w := tx.Witnesses()
	if w != nil && w.Redeemers() != nil {
		for range w.Redeemers().Iter() {
			// Has at least one redeemer
			return nil
		}
	}

	// IsValid=false but no redeemers present
	return common.InvalidIsValidFlagError{}
}

// UtxoValidateRequiredVKeyWitnesses ensures each required signer key hash is
// provided by a vkey witness or a bootstrap witness address root
func UtxoValidateRequiredVKeyWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return common.ValidateRequiredVKeyWitnesses(tx)
}

// UtxoValidateCollateralVKeyWitnesses ensures each key-locked collateral input
// has its key hash provided by a vkey witness or a bootstrap witness address root
func UtxoValidateCollateralVKeyWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return common.ValidateCollateralVKeyWitnesses(tx, ls)
}

// UtxoValidateRedeemerAndScriptWitnesses performs lightweight UTXOW checks for presence/absence of scripts vs redeemers
// Note: Conway needs custom handling for reference scripts. This function
// intentionally performs its own reference-input-aware checks instead of
// delegating to common.ValidateRedeemerAndScriptWitnesses because Conway
// treats reference scripts differently for extraneous witness validation:
// reference scripts alone do not trigger an extraneous witness error if no
// redeemers are present, unlike the common helper which considers any Plutus
// scripts (witnessed or referenced) as extraneous without redeemers.
func UtxoValidateRedeemerAndScriptWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// Redeemer/script relation applies only to Plutus scripts. Native scripts
	// do NOT require redeemers.
	wits := tx.Witnesses()
	if conwayPp, ok := pp.(*ConwayProtocolParameters); ok &&
		conwayPp.ProtocolVersion.Major >= common.ProtocolVersionConway &&
		wits != nil {
		if rawWitnesses, ok := wits.(interface{ Cbor() []byte }); ok &&
			len(rawWitnesses.Cbor()) > 0 {
			if err := cbor.ValidateMapFields(
				rawWitnesses.Cbor(),
				[]uint64{},
				[]uint64{0, 1, 2, 3, 4, 5, 6, 7},
			); err != nil {
				return fmt.Errorf("invalid Conway witness set: %w", err)
			}
		}
	}
	redeemerCount := 0
	if wits != nil {
		if r := wits.Redeemers(); r != nil {
			for range r.Iter() {
				redeemerCount++
			}
		}
	}
	// Detect Plutus availability separately for explicit witnesses and reference scripts.
	// This prevents reference scripts from being treated the same as provided script witnesses
	// when checking for extraneous witnesses.
	hasPlutusWitness := false
	hasPlutusReference := false
	if wits != nil {
		hasPlutusWitness = len(wits.PlutusV1Scripts()) > 0 ||
			len(wits.PlutusV2Scripts()) > 0 ||
			len(wits.PlutusV3Scripts()) > 0 ||
			len(common.PlutusV4ScriptsFromWitnessSet(wits)) > 0
	}

	// Consider Plutus reference scripts on reference inputs. If a reference input
	// cannot be resolved (UTxO lookup fails) validation should fail fast because
	// we cannot determine script availability deterministically without the UTxO.
	for _, refInput := range tx.ReferenceInputs() {
		utxo, err := ls.UtxoById(refInput)
		if err != nil {
			return common.ReferenceInputResolutionError{
				Input: refInput,
				Err:   err,
			}
		}
		if utxo.Output == nil {
			continue
		}
		script := utxo.Output.ScriptRef()
		if script == nil {
			continue
		}
		if _, ok := common.PlutusScriptVersion(script); ok {
			hasPlutusReference = true
		}
		if hasPlutusReference {
			break
		}
	}

	// Per CIP-33, ScriptRef can also be provided via regular (spent) inputs.
	// Check regular inputs if not found in reference inputs.
	if !hasPlutusReference {
		for _, input := range tx.Inputs() {
			utxo, err := ls.UtxoById(input)
			if err != nil {
				// Skip errors - BadInputsUtxo will catch this
				continue
			}
			if utxo.Output == nil {
				continue
			}
			script := utxo.Output.ScriptRef()
			if script == nil {
				continue
			}
			if _, ok := common.PlutusScriptVersion(script); ok {
				hasPlutusReference = true
			}
			if hasPlutusReference {
				break
			}
		}
	}

	// If the body carries a script data hash, either redeemers or witness
	// datums must be present. Per the Cardano ledger spec, the script data
	// hash is required when the transaction has redeemers OR witness datums
	// (e.g. script deployment transactions that provide datum pre-images
	// without executing any scripts).
	if tx.ScriptDataHash() != nil && redeemerCount == 0 {
		hasDatums := wits != nil && len(wits.PlutusData()) > 0
		if !hasDatums {
			return MissingRedeemersForScriptDataHashError{}
		}
	}

	// If redeemers are present, we expect either a provided Plutus script witness
	// or a Plutus reference script on a reference input.
	if redeemerCount > 0 && (!hasPlutusWitness && !hasPlutusReference) {
		return MissingPlutusScriptWitnessesError{}
	}

	// If no redeemers are present but explicit Plutus script witnesses are supplied,
	// treat those supplied witnesses as extraneous. Reference scripts alone should
	// not trigger an extraneous-witness error since they don't represent supplied
	// script witnesses in the transaction.
	if redeemerCount == 0 && hasPlutusWitness {
		return ExtraneousPlutusScriptWitnessesError{}
	}

	return nil
}

// UtxoValidateScriptWitnesses checks that script witnesses are provided for all script address inputs
// and that there are no extraneous script witnesses.
func UtxoValidateScriptWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return common.ValidateScriptWitnesses(tx, ls)
}

// UtxoValidateRequiredRedeemers checks that every Plutus script-address
// input -- whether its script is provided as an explicit witness or as a
// CIP-33 reference script -- has a matching spend redeemer. See
// script.ValidateRequiredRedeemers for details on the gap this closes.
func UtxoValidateRequiredRedeemers(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return script.ValidateRequiredRedeemers(tx, ls)
}

// UtxoValidateExtraneousRedeemers checks that all redeemers have valid purposes.
// A redeemer is "extraneous" if its index is out of bounds for its purpose type:
// - Spending redeemer index >= number of transaction inputs
// - Minting redeemer index >= number of distinct mint policies
// - Certificate redeemer index >= number of certificates
// - Reward redeemer index >= number of withdrawals
// - Voting redeemer index >= number of voters
// - Proposing redeemer index >= number of proposals
func UtxoValidateExtraneousRedeemers(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if err := common.ValidateExactExtraneousRedeemers(tx, ls); err != nil {
		var extraErr common.ExtraneousRedeemerError
		if errors.As(err, &extraErr) {
			return ExtraRedeemerError(extraErr)
		}
		return err
	}
	return nil
}

// UtxoValidateCostModelsPresent ensures Plutus scripts have corresponding cost models in protocol parameters
func UtxoValidateCostModelsPresent(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	required, err := common.UsedPlutusVersions(tx, ls)
	if err != nil {
		return err
	}

	if len(required) == 0 {
		return nil
	}

	for version := range required {
		model, ok := tmpPparams.CostModels[version]
		if !ok || len(model) == 0 {
			return common.MissingCostModelError{Version: version}
		}
	}

	return nil
}

// UtxoValidateScriptDataHash validates the transaction's ScriptDataHash against the expected hash
// computed from redeemers, datums, and cost models (language views).
func UtxoValidateScriptDataHash(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	tmpTx, ok := tx.(*ConwayTransaction)
	if !ok {
		return errors.New("transaction is not expected type")
	}

	wits := tmpTx.WitnessSet
	hasRedeemers := wits.WsRedeemers.Len() > 0
	hasDatums := len(wits.WsPlutusData.Items()) > 0

	declaredHash := tx.ScriptDataHash()

	// ScriptDataHash is required only when the transaction has redeemers or
	// witness datums, indicating actual script execution. The mere presence
	// of ScriptRefs in consumed/referenced UTxOs does NOT require a hash —
	// they are inert data unless matched by a redeemer.
	if !hasRedeemers && !hasDatums {
		if declaredHash != nil {
			return common.ExtraneousScriptDataHashError{Provided: *declaredHash}
		}
		return nil
	}

	if declaredHash == nil {
		return common.MissingScriptDataHashError{}
	}

	// The language views cover the Plutus scripts some script purpose of this
	// transaction requires, not every script it can reach. A reference script
	// on a spent or referenced input that no purpose needs is inert data (see
	// the comment above), and counting it adds a view the producer did not,
	// which rejects a canonical transaction on a hash it never declared
	// (gouroboros #2188).
	view, err := script.NewTxScriptView(tx, ls)
	if err != nil {
		if errors.Is(err, common.ErrInputResolution) {
			// A spent input that does not resolve is left to
			// UtxoValidateBadInputsUtxo, which runs first in this era's rule
			// list and reports it as the reference does.
			return nil
		}
		return err
	}
	usedVersions := view.UsedPlutusVersions()

	// Verify cost models are present for all used Plutus versions
	// (required for phase-2 validation even if we can't verify the exact hash)
	for version := range usedVersions {
		if _, ok := tmpPparams.CostModels[version]; !ok {
			return common.MissingCostModelError{Version: version}
		}
	}

	// Compute the expected ScriptDataHash
	// ScriptDataHash = blake2b256(redeemers_cbor || datums_cbor || langviews_cbor)
	//
	// Use preserved CBOR bytes from the original transaction for exact byte-for-byte match.
	// The hash was computed by the original submitter using their CBOR encoding.

	redeemersCbor := wits.WsRedeemers.Cbor()
	if len(redeemersCbor) == 0 {
		// Fall back to re-encoding if no preserved CBOR.
		// Note: Must encode empty map explicitly, as nil map encodes
		// as 0xf6 (CBOR null) but the spec expects 0xa0 (empty map)
		// for Conway empty redeemers.
		if wits.WsRedeemers.Len() == 0 && !wits.WsRedeemers.legacy {
			redeemersCbor = []byte{0xa0}
		} else {
			var err error
			redeemersCbor, err = cbor.Encode(wits.WsRedeemers)
			if err != nil {
				return err
			}
		}
	}

	// Get preserved CBOR bytes for datums (only if non-empty)
	var datumsCbor []byte
	if hasDatums {
		datumsCbor = wits.WsPlutusData.Cbor()
		if len(datumsCbor) == 0 {
			// Fall back to re-encoding if no preserved CBOR
			var err error
			datumsCbor, err = cbor.Encode(wits.WsPlutusData)
			if err != nil {
				return err
			}
		}
	}

	// Encode language views per the Cardano spec
	langViewsCbor, err := common.EncodeLangViews(
		usedVersions,
		tmpPparams.CostModels,
	)
	if err != nil {
		return err
	}

	// Concatenate and hash
	hashInput := make(
		[]byte,
		0,
		len(redeemersCbor)+len(datumsCbor)+len(langViewsCbor),
	)
	hashInput = append(hashInput, redeemersCbor...)
	hashInput = append(hashInput, datumsCbor...)
	hashInput = append(hashInput, langViewsCbor...)

	computedHash := common.Blake2b256Hash(hashInput)

	// Compare with declared hash
	// Note: declaredHash is guaranteed non-nil here due to earlier checks,
	// but we add an explicit check to satisfy static analysis
	if declaredHash == nil {
		return common.MissingScriptDataHashError{}
	}
	if *declaredHash != computedHash {
		return common.ScriptDataHashMismatchError{
			Declared: *declaredHash,
			Computed: computedHash,
		}
	}

	return nil
}

// UtxoValidateSignatures verifies vkey and bootstrap signatures present in the transaction.
func UtxoValidateSignatures(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return common.UtxoValidateSignatures(tx, slot, ls, pp)
}

func UtxoValidateOutsideValidityIntervalUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return allegra.UtxoValidateOutsideValidityIntervalUtxo(tx, slot, ls, pp)
}

func UtxoValidateOutsideForecast(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	_ common.ProtocolParameters,
) error {
	return common.ValidateOutsideForecast(
		tx,
		slot,
		ls,
		common.OutsideForecastTypeConway,
	)
}

func UtxoValidateInputSetEmptyUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateInputSetEmptyUtxo(tx, slot, ls, pp)
}

func UtxoValidateNoDuplicateInputs(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateNoDuplicateInputs(tx, slot, ls, pp)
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

func UtxoValidateInsufficientCollateral(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	tmpTx, ok := tx.(*ConwayTransaction)
	if !ok {
		return errors.New("transaction is not expected type")
	}
	// There's nothing to check if there are no redeemers
	if tmpTx.WitnessSet.WsRedeemers.Len() == 0 {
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
	fee := tmpTx.Fee()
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
	tmpTx, ok := tx.(*ConwayTransaction)
	if !ok {
		return errors.New("transaction is not expected type")
	}
	// There's nothing to check if there are no redeemers
	if tmpTx.WitnessSet.WsRedeemers.Len() == 0 {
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
	// Check if all collateral assets are accounted for in the collateral return
	collReturn := tx.CollateralReturn()
	var collReturnAssets *common.MultiAsset[common.MultiAssetTypeOutput]
	if collReturn != nil {
		collReturnAssets = collReturn.Assets()
	}
	if (&totalAssets).Compare(collReturnAssets) {
		return nil
	}
	var providedU uint64
	if totalCollateral.IsUint64() {
		providedU = totalCollateral.Uint64()
	}
	return alonzo.CollateralContainsNonAdaError{
		Provided: providedU,
	}
}

// UtxoValidateCollateralEqBalance ensures that the collateral return amount is equal to the collateral input amount minus the total collateral
func UtxoValidateCollateralEqBalance(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return babbage.UtxoValidateCollateralEqBalance(tx, slot, ls, pp)
}

func UtxoValidateNoCollateralInputs(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpTx, ok := tx.(*ConwayTransaction)
	if !ok {
		return errors.New("transaction is not expected type")
	}
	// There's nothing to check if there are no redeemers
	if tmpTx.WitnessSet.WsRedeemers.Len() == 0 {
		return nil
	}
	if len(tx.Collateral()) > 0 {
		return nil
	}
	return alonzo.NoCollateralInputsError{}
}

// UtxoValidateBadInputsUtxo ensures that every spent, collateral and
// reference input is in the ledger state, the input set of BadInputsUTxO
// from Babbage on. A reference input that is also spent is checked once;
// whether that overlap is allowed at all is UtxoValidateDisjointRefInputs'
// concern.
func UtxoValidateBadInputsUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.ValidateBadInputs(
		ls,
		tx.Inputs(),
		tx.Collateral(),
		tx.ReferenceInputs(),
	)
}

// conwayValueConservationDeposits returns the certificate refunds and
// deposits that value conservation counts, as the reference's
// conwayTotalRefundsTxCerts and conwayTotalDepositsTxCerts do: deposits at
// the protocol-parameter amounts, stake refunds at the recorded deposit, and
// DRep refunds at the certificate's amount. It never judges a supplied
// deposit or refund, nor the registration state a certificate needs: those
// are the deposit and delegation rules' failures, and a wrong supplied amount
// shows here only as the value mismatch it causes.
//
// Like shelleyTotalRefundsTxCerts, a stake deregistration refunds the key
// deposit when this transaction registered the credential earlier, and
// otherwise the deposit recorded before the transaction, if any. The recorded
// deposit is not cleared by a deregistration, so a repeated deregistration
// refunds it again; the certificate rules reject that transaction.
func conwayValueConservationDeposits(
	tx common.Transaction,
	ls common.LedgerState,
	pp *ConwayProtocolParameters,
) (*big.Int, *big.Int, error) {
	refunds := new(big.Int)
	deposits := new(big.Int)
	keyDeposit := uint64(pp.KeyDeposit)
	drepDeposit := pp.DRepDeposit
	registeredInTx := make(map[certificateStakeCredentialKey]struct{})
	deregisterStake := func(cred common.Credential) error {
		key := certificateStakeCredentialKey{
			credType: cred.CredType,
			hash:     cred.Credential,
		}
		if _, ok := registeredInTx[key]; ok {
			delete(registeredInTx, key)
			refunds.Add(refunds, new(big.Int).SetUint64(keyDeposit))
			return nil
		}
		if !ls.IsStakeCredentialRegistered(cred) {
			return nil
		}
		deposit, err := common.StakeCredentialDepositOrDefault(
			ls,
			cred,
			keyDeposit,
		)
		if err != nil {
			return err
		}
		refunds.Add(refunds, new(big.Int).SetUint64(deposit))
		return nil
	}
	registerStake := func(cred common.Credential) {
		deposits.Add(deposits, new(big.Int).SetUint64(keyDeposit))
		registeredInTx[certificateStakeCredentialKey{
			credType: cred.CredType,
			hash:     cred.Credential,
		}] = struct{}{}
	}
	for _, wrapped := range tx.Certificates() {
		switch cert := wrapped.(type) {
		case *common.StakeDeregistrationCertificate:
			if err := deregisterStake(cert.StakeCredential); err != nil {
				return nil, nil, err
			}
		case *common.DeregistrationCertificate:
			if err := deregisterStake(cert.StakeCredential); err != nil {
				return nil, nil, err
			}
		case *common.DeregistrationDrepCertificate:
			refunds.Add(refunds, new(big.Int).SetUint64(cert.Amount))
		case *common.StakeRegistrationCertificate:
			registerStake(cert.StakeCredential)
		case *common.RegistrationCertificate:
			registerStake(cert.StakeCredential)
		case *common.StakeRegistrationDelegationCertificate:
			registerStake(cert.StakeCredential)
		case *common.StakeVoteRegistrationDelegationCertificate:
			registerStake(cert.StakeCredential)
		case *common.VoteRegistrationDelegationCertificate:
			registerStake(cert.StakeCredential)
		case *common.RegistrationDrepCertificate:
			deposits.Add(deposits, new(big.Int).SetUint64(drepDeposit))
		}
	}
	return refunds, deposits, nil
}

// ValidateTreasuryDonationScriptCompatibility rejects donations at a
// transaction level that uses PlutusV1 or PlutusV2 scripts.
func ValidateTreasuryDonationScriptCompatibility(
	tx common.Transaction,
	ls common.LedgerState,
) error {
	donation := tx.Donation()
	if donation == nil || donation.Sign() <= 0 {
		return nil
	}
	view, err := script.NewTxScriptView(tx, ls)
	if err != nil && !errors.Is(err, common.ErrInputResolution) {
		return err
	}
	plutusVersion := ""
	if view.NeedsAny(func(candidate common.Script) bool {
		_, ok := candidate.(common.PlutusV1Script)
		return ok
	}) {
		plutusVersion = "PlutusV1"
	} else if view.NeedsAny(func(candidate common.Script) bool {
		_, ok := candidate.(common.PlutusV2Script)
		return ok
	}) {
		plutusVersion = "PlutusV2"
	}
	if plutusVersion == "" {
		return nil
	}
	var donationU uint64
	if donation.IsUint64() {
		donationU = donation.Uint64()
	}
	return TreasuryDonationWithPlutusV1V2Error{
		Donation: donationU, PlutusVersion: plutusVersion,
	}
}

// UtxoValidateValueNotConservedUtxo checks that consumed value equals
// produced value, and rejects a treasury donation in a transaction whose
// needed scripts include Plutus V1 or V2. cardano-ledger raises the donation
// failure while translating the script context (UTXOS), separately from the
// UTXO balance check, so both are reported together rather than the donation
// failure hiding an imbalance. The joined order follows cardano-node, which
// reports UTXO failures before those of its UTXOS sub-rule.
func UtxoValidateValueNotConservedUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	valueErr := conwayValidateValueConserved(tx, slot, ls, pp)
	donationErr := ValidateTreasuryDonationScriptCompatibility(tx, ls)
	// errors.Join would wrap a lone error and break callers that
	// type-assert it.
	switch {
	case donationErr == nil:
		return valueErr
	case valueErr == nil:
		return donationErr
	}
	return errors.Join(valueErr, donationErr)
}

func conwayValidateValueConserved(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	// Calculate consumed value
	// consumed = value from input(s) + withdrawals + refunds
	consumedValue := new(big.Int)
	for _, tmpInput := range tx.Inputs() {
		tmpUtxo, err := ls.UtxoById(tmpInput)
		// Ignore errors fetching the UTxO and exclude it from calculations
		if err != nil {
			continue
		}
		if amount := tmpUtxo.Output.Amount(); amount != nil {
			consumedValue.Add(consumedValue, amount)
		}
	}
	for _, tmpWithdrawalAmount := range tx.Withdrawals() {
		if tmpWithdrawalAmount != nil {
			consumedValue.Add(consumedValue, tmpWithdrawalAmount)
		}
	}
	certificateRefunds, certificateDeposits, err := conwayValueConservationDeposits(
		tx,
		ls,
		tmpPparams,
	)
	if err != nil {
		return err
	}
	consumedValue.Add(consumedValue, certificateRefunds)
	seenPoolRegistrations := make(map[common.PoolKeyHash]struct{})
	// Add minted/burned ADA
	if tx.AssetMint() != nil {
		mintedAda := tx.AssetMint().Asset(common.Blake2b224{}, []byte{})
		if mintedAda != nil {
			consumedValue.Add(consumedValue, mintedAda)
		}
	}
	// Calculate produced value
	// produced = value from output(s) + fee + deposits
	producedValue := new(big.Int)
	for _, tmpOutput := range tx.Outputs() {
		if amount := tmpOutput.Amount(); amount != nil {
			producedValue.Add(producedValue, amount)
		}
	}
	if fee := tx.Fee(); fee != nil {
		producedValue.Add(producedValue, fee)
	}
	producedValue.Add(producedValue, certificateDeposits)
	for _, cert := range tx.Certificates() {
		switch tmpCert := cert.(type) {
		case *common.PoolRegistrationCertificate:
			operator := common.Blake2b224(tmpCert.Operator)
			if _, seen := seenPoolRegistrations[operator]; seen {
				continue
			}
			seenPoolRegistrations[operator] = struct{}{}
			depositDue, err := common.PoolRegistrationDepositDue(
				ls, slot, operator,
			)
			if err != nil {
				return err
			}
			if depositDue {
				producedValue.Add(producedValue, new(big.Int).SetUint64(uint64(tmpPparams.PoolDeposit)))
			}
		}
	}
	for range tx.ProposalProcedures() {
		producedValue.Add(
			producedValue,
			new(big.Int).SetUint64(uint64(tmpPparams.GovActionDeposit)),
		)
	}
	// Add treasury donation - value leaving the transaction to go to the treasury.
	if donation := tx.Donation(); donation != nil && donation.Sign() > 0 {
		producedValue.Add(producedValue, donation)
	}
	if consumedValue.Cmp(producedValue) != 0 {
		return shelley.ValueNotConservedUtxoError{
			Consumed: consumedValue,
			Produced: producedValue,
		}
	}

	// Multi-asset value conservation check
	// For each policy and asset: consumed + minted == produced
	type assetKey struct {
		policy common.Blake2b224
		asset  string
	}

	consumedAssets := make(map[assetKey]*big.Int)
	producedAssets := make(map[assetKey]*big.Int)

	// Collect consumed multi-assets from inputs
	for _, tmpInput := range tx.Inputs() {
		tmpUtxo, err := ls.UtxoById(tmpInput)
		if err != nil {
			continue
		}
		if assets := tmpUtxo.Output.Assets(); assets != nil {
			assets.RangeUnordered(func(
				policy common.Blake2b224,
				assetName []byte,
				amount common.MultiAssetTypeOutput,
			) bool {
				if amount == nil {
					return true
				}
				key := assetKey{policy: policy, asset: string(assetName)}
				if consumedAssets[key] == nil {
					consumedAssets[key] = new(big.Int)
				}
				consumedAssets[key].Add(consumedAssets[key], amount)
				return true
			})
		}
	}

	// Add minted/burned assets to consumed (positive for mint, negative for burn)
	if mint := tx.AssetMint(); mint != nil {
		mint.RangeUnordered(func(
			policy common.Blake2b224,
			assetName []byte,
			amount common.MultiAssetTypeMint,
		) bool {
			if policy == (common.Blake2b224{}) && len(assetName) == 0 {
				return true
			}
			if amount == nil {
				return true
			}
			key := assetKey{policy: policy, asset: string(assetName)}
			if consumedAssets[key] == nil {
				consumedAssets[key] = new(big.Int)
			}
			consumedAssets[key].Add(consumedAssets[key], amount)
			return true
		})
	}

	// Collect produced multi-assets from outputs
	for _, tmpOutput := range tx.Outputs() {
		if assets := tmpOutput.Assets(); assets != nil {
			assets.RangeUnordered(func(
				policy common.Blake2b224,
				assetName []byte,
				amount common.MultiAssetTypeOutput,
			) bool {
				if amount == nil {
					return true
				}
				key := assetKey{policy: policy, asset: string(assetName)}
				if producedAssets[key] == nil {
					producedAssets[key] = new(big.Int)
				}
				producedAssets[key].Add(producedAssets[key], amount)
				return true
			})
		}
	}

	// Check that all consumed assets match produced assets without building
	// an intermediate union set of keys.
	zero := new(big.Int)
	for key, consumed := range consumedAssets {
		produced := producedAssets[key]
		if produced == nil {
			produced = zero
		}
		if consumed.Cmp(produced) != 0 {
			return shelley.ValueNotConservedUtxoError{
				Consumed: consumed,
				Produced: produced,
			}
		}
		delete(producedAssets, key)
	}
	for _, produced := range producedAssets {
		if produced.Cmp(zero) != 0 {
			return shelley.ValueNotConservedUtxoError{
				Consumed: zero,
				Produced: produced,
			}
		}
	}

	return nil
}

func UtxoValidateOutputTooSmallUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	var badOutputs []common.TransactionOutput
	for _, tmpOutput := range common.TransactionOutputsAndCollateralReturn(tx) {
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
	return shelley.OutputTooSmallUtxoError{
		Outputs: badOutputs,
	}
}

func UtxoValidateOutputTooBigUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	badOutputs := []common.TransactionOutput{}
	for _, txOutput := range common.TransactionOutputsAndCollateralReturn(tx) {
		tmpOutput, ok := txOutput.(*babbage.BabbageTransactionOutput)
		if !ok {
			return errors.New("transaction output is not expected type")
		}
		outputValSize, err := tmpOutput.OutputAmount.LedgerSerializedSize()
		if err != nil {
			return err
		}
		if uint(outputValSize) <= tmpPparams.MaxValueSize {
			continue
		}
		badOutputs = append(badOutputs, tmpOutput)
	}
	if len(badOutputs) == 0 {
		return nil
	}
	return mary.OutputTooBigUtxoError{
		Outputs: badOutputs,
	}
}

func UtxoValidateOutputBootAddrAttrsTooBig(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateOutputBootAddrAttrsTooBig(tx, slot, ls, pp)
}

func UtxoValidateInlineDatumsWithPlutusV1(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return babbage.UtxoValidateInlineDatumsWithPlutusV1(tx, slot, ls, pp)
}

// UtxoValidateConwayFeaturesWithPlutusV1V2 ensures Conway-specific features
// (CurrentTreasuryValue, ProposalProcedures, VotingProcedures, Conway certificates)
// are not used with PlutusV1/V2 scripts.
// These features are only available in the PlutusV3 script context.
func UtxoValidateConwayFeaturesWithPlutusV1V2(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	view, err := script.NewTxScriptView(tx, ls)
	if err != nil {
		if errors.Is(err, common.ErrInputResolution) {
			// UtxoValidateBadInputsUtxo reports regular input failures with the
			// canonical error. The partial view still contains witness scripts and
			// script purposes that do not depend on resolving those inputs.
			return ValidateConwayFeaturesWithPlutusV1V2(tx, view)
		}
		return err
	}
	return ValidateConwayFeaturesWithPlutusV1V2(tx, view)
}

// ValidateConwayFeaturesWithPlutusV1V2 applies the Conway compatibility
// predicate using an already resolved script view. Later eras can share script
// availability across transaction levels while keeping view.Needed scoped to
// the body whose Conway features are being checked.
func ValidateConwayFeaturesWithPlutusV1V2(
	tx common.Transaction,
	view script.TxScriptView,
) error {
	plutusVersion := ""
	if view.NeedsAny(func(candidate common.Script) bool {
		_, ok := candidate.(common.PlutusV1Script)
		return ok
	}) {
		plutusVersion = "PlutusV1"
	} else if view.NeedsAny(func(candidate common.Script) bool {
		_, ok := candidate.(common.PlutusV2Script)
		return ok
	}) {
		plutusVersion = "PlutusV2"
	}
	if plutusVersion == "" {
		return nil
	}

	// Check for Conway-specific features
	hasCurrentTreasuryValue := common.TransactionCurrentTreasuryValuePresent(tx)
	hasProposalProcedures := len(tx.ProposalProcedures()) > 0
	hasVotingProcedures := tx.VotingProcedures() != nil &&
		len(tx.VotingProcedures()) > 0

	// Return appropriate error based on which Conway feature is present
	if hasCurrentTreasuryValue {
		return CurrentTreasuryValueWithPlutusV1V2Error{
			PlutusVersion: plutusVersion,
		}
	}
	if hasProposalProcedures {
		return ProposalProceduresWithPlutusV1V2Error{
			PlutusVersion: plutusVersion,
		}
	}
	if hasVotingProcedures {
		return VotingProceduresWithPlutusV1V2Error{PlutusVersion: plutusVersion}
	}

	// Check for Conway-specific certificates that are NOT representable in V1/V2 contexts
	// Note: RegistrationCertificate and DeregistrationCertificate ARE supported (mapped to V1/V2 equivalents)
	for _, cert := range tx.Certificates() {
		certType := ""
		switch cert.(type) {
		case *common.AuthCommitteeHotCertificate:
			certType = "AuthCommitteeHot"
		case *common.ResignCommitteeColdCertificate:
			certType = "ResignCommitteeCold"
		case *common.RegistrationDrepCertificate:
			certType = "DRepRegistration"
		case *common.DeregistrationDrepCertificate:
			certType = "DRepDeregistration"
		case *common.UpdateDrepCertificate:
			certType = "DRepUpdate"
		case *common.StakeVoteDelegationCertificate:
			certType = "StakeVoteDelegation"
		case *common.StakeRegistrationDelegationCertificate:
			certType = "StakeRegistrationDelegation"
		case *common.VoteDelegationCertificate:
			certType = "VoteDelegation"
		case *common.VoteRegistrationDelegationCertificate:
			certType = "VoteRegistrationDelegation"
		case *common.StakeVoteRegistrationDelegationCertificate:
			certType = "StakeVoteRegistrationDelegation"
		}
		if certType != "" {
			return ConwayCertificateWithPlutusV1V2Error{
				PlutusVersion:   plutusVersion,
				CertificateType: certType,
			}
		}
	}

	return nil
}

func UtxoValidateWrongNetwork(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateWrongNetwork(tx, slot, ls, pp)
}

func UtxoValidateWrongNetworkWithdrawal(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateWrongNetworkWithdrawal(tx, slot, ls, pp)
}

// UtxoValidateTransactionNetworkId validates that if the transaction body
// specifies a NetworkId field, it must match the ledger state's network
func UtxoValidateTransactionNetworkId(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// Only Conway transactions have the NetworkId field in the body
	conwayTx, ok := tx.(*ConwayTransaction)
	if !ok {
		// Not a Conway transaction, skip this validation
		return nil
	}

	// Get the transaction's optional NetworkId field
	txNetworkId := conwayTx.NetworkId()
	if txNetworkId == nil {
		// NetworkId not specified in transaction, that's fine
		return nil
	}

	// NetworkId is specified, must match ledger state
	ledgerNetworkId := ls.NetworkId()
	if uint(*txNetworkId) != ledgerNetworkId {
		return WrongTransactionNetworkIdError{
			TxNetworkId:     *txNetworkId,
			LedgerNetworkId: ledgerNetworkId,
		}
	}

	return nil
}

func UtxoValidateMaxTxSizeUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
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
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	tmpTx, ok := tx.(*ConwayTransaction)
	if !ok {
		return errors.New("transaction is not expected type")
	}
	var totalSteps, totalMemory int64
	for _, redeemer := range tmpTx.WitnessSet.WsRedeemers.Iter() {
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
	tmpPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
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

// MinFeeTx calculates the minimum required fee for a transaction based on
// protocol parameters and the transaction size measured by
// common.TxSizeForFee.
func MinFeeTx(
	tx common.Transaction,
	pparams common.ProtocolParameters,
) (uint64, error) {
	tmpPparams, ok := pparams.(*ConwayProtocolParameters)
	if !ok {
		return 0, errors.New("pparams are not expected type")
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
	executionFee, err := CalculateExecutionUnitsFee(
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

// MinCoinTxOut calculates the minimum coin for a transaction output based on protocol parameters.
// Per CIP-55, the formula includes a 160-byte constant overhead to account for the transaction
// input and UTxO map entry overhead that is not captured in the CBOR serialization.
// Formula: minCoin = coinsPerUTxOByte * (160 + serializedOutputSize)
// Reference: https://cips.cardano.org/cip/CIP-55
const minUtxoOverheadBytes = 160

func MinCoinTxOut(
	txOut common.TransactionOutput,
	pparams common.ProtocolParameters,
) (uint64, error) {
	tmpPparams, ok := pparams.(*ConwayProtocolParameters)
	if !ok {
		return 0, errors.New("pparams are not expected type")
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

func UtxoValidateMetadata(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if err := shelley.UtxoValidateMetadata(tx, slot, ls, pp); err != nil {
		return err
	}
	params, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	return common.ValidateAuxiliaryDataScriptsWellFormed(
		tx,
		params.ProtocolVersion.Major,
	)
}

// UtxoValidateSupplementalDatums checks that every Plutus V1/V2 spending input
// has its datum, and that all datums in the witness set are justified by being
// referenced by a datum hash in spent inputs, reference inputs, or transaction
// outputs. Inline datums are not considered - only non-inline datum hashes
// justify witness datums. When both checks fail, both errors are returned.
func UtxoValidateSupplementalDatums(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return common.ValidateSpendingDatums(tx, ls)
}

// UtxoValidatePlutusScripts executes all Plutus scripts and checks the result
// against the transaction's phase-2 validity declaration.
func UtxoValidatePlutusScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	conwayPparams, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	_, err := EvaluatePlutusScripts(tx, ls, conwayPparams, nil)
	return common.ValidatePlutusScriptResult(tx, err)
}

// EvaluatePlutusScripts runs the Plutus script of each redeemer of tx and
// returns the execution units each one consumed. A nil budget limits each
// script to its redeemer's declared units; otherwise every script runs
// against budget. The IsValid flag is not consulted.
func EvaluatePlutusScripts(
	tx common.Transaction,
	ls common.LedgerState,
	conwayPparams *ConwayProtocolParameters,
	budget *common.ExUnits,
) (map[common.RedeemerKey]common.ExUnits, error) {
	return script.EvaluatePlutusScripts(
		tx,
		ls,
		conwayPparams.ProtocolVersion.Major,
		conwayPparams.CostModels,
		3,
		EraNameConway,
		budget,
	)
}

// EvaluatePlutusScriptsWithLogs is EvaluatePlutusScripts that also returns
// each script's trace messages. A script failure is returned as a
// PlutusScriptFailedError carrying the messages traced before it, together
// with the results of the scripts that succeeded before it.
func EvaluatePlutusScriptsWithLogs(
	tx common.Transaction,
	ls common.LedgerState,
	conwayPparams *ConwayProtocolParameters,
	budget *common.ExUnits,
) (map[common.RedeemerKey]common.PlutusScriptEvaluation, error) {
	return script.EvaluatePlutusScriptsWithLogs(
		tx,
		ls,
		conwayPparams.ProtocolVersion.Major,
		conwayPparams.CostModels,
		3,
		EraNameConway,
		budget,
	)
}

// UtxoValidateNativeScripts evaluates the native scripts this transaction has
// to satisfy. Conway inherits Babbage's rule unchanged: the scripts to
// evaluate are the needed ones the resolved transaction view provides, from
// the witness set or from a reference script on any resolved input.
func UtxoValidateNativeScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return babbage.UtxoValidateNativeScripts(tx, slot, ls, pp)
}

// UtxoValidateDelegation validates delegation certificates against ledger state.
// It checks:
// - Pool registration status for stake delegations
// - Stake credential registration for non-registration delegations
// - That a registration does not name an already registered stake credential
//
// Deposit amounts are UtxoValidateCertificateDeposits' to check and pool
// registrations, VRF key hashes included, UtxoValidatePoolCertificates', so
// that each certificate failure is reported once.
//
// The function tracks in-transaction registrations to handle cases where
// registration and delegation are in the same transaction. Delegation state
// transitions only apply to phase-2-valid transactions; this guard is kept in
// the rule itself because Dijkstra and the conformance harness register and
// invoke it directly rather than through Conway's composed rule groups.
func UtxoValidateDelegation(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}

	// Track credential registration state changes within this transaction.
	// The bool records both registrations and deregistrations so later
	// certificates observe the state produced by earlier certificates.
	type stakeCredentialKey struct {
		credType uint
		hash     common.Blake2b224
	}
	stakeKey := func(cred common.Credential) stakeCredentialKey {
		return stakeCredentialKey{
			credType: cred.CredType,
			hash:     cred.Credential,
		}
	}
	inTxStakeState := make(map[stakeCredentialKey]bool)
	inTxPoolRegs := make(map[common.PoolKeyHash]bool)
	// Keyed by the full DRep credential, not the bare hash: a key-hash and
	// a script-hash DRep sharing a hash are distinct registrations.
	inTxDRepRegs := make(map[stakeCredentialKey]bool)

	// Helper to check if stake credential is registered (in state or in-tx)
	isStakeRegistered := func(cred common.Credential) bool {
		if registered, ok := inTxStakeState[stakeKey(cred)]; ok {
			return registered
		}
		return ls.IsStakeCredentialRegistered(cred)
	}

	registerStakeCredential := func(cred common.Credential) error {
		if isStakeRegistered(cred) {
			return StakeCredentialAlreadyRegisteredError{
				Credential: cred,
			}
		}
		inTxStakeState[stakeKey(cred)] = true
		return nil
	}

	isPoolRegistered := func(poolKeyHash common.PoolKeyHash) (bool, error) {
		if inTxPoolRegs[poolKeyHash] {
			return true, nil
		}
		return common.PoolRegistered(ls, slot, poolKeyHash)
	}

	// Helper to convert Drep type to credential type. Any type other than
	// DrepTypeAddrKeyHash/DrepTypeScriptHash is rejected rather than
	// mapped to a default, so no caller can silently treat an
	// out-of-range type as a key-hash credential.
	drepTypeToCredType := func(drepType int) (uint, error) {
		switch drepType {
		case common.DrepTypeAddrKeyHash:
			return common.CredentialTypeAddrKeyHash, nil
		case common.DrepTypeScriptHash:
			return common.CredentialTypeScriptHash, nil
		default:
			return 0, InvalidDRepTypeError{DrepType: drepType}
		}
	}

	// Helper to check if DRep is registered (in state or in-tx).
	// Returns true for special DRep types (Abstain, NoConfidence) as they
	// don't need registration. Any DRep type other than key hash, script
	// hash, Abstain, or NoConfidence is rejected outright via
	// InvalidDRepTypeError -- this closes a gap where a programmatically
	// constructed (non-CBOR-decoded) common.Drep could carry an
	// out-of-range Type value and be treated as an unregistered key/script
	// hash DRep instead of being rejected.
	isDRepRegistered := func(drep common.Drep) (bool, error) {
		switch drep.Type {
		case common.DrepTypeAbstain, common.DrepTypeNoConfidence:
			// Special DRep types don't require registration
			return true, nil
		case common.DrepTypeAddrKeyHash, common.DrepTypeScriptHash:
			// For key hash and script hash types, check registration
			if len(drep.Credential) != 28 {
				return false, nil
			}
			// The DRep type fixes the credential type, and the
			// credential type is part of the DRep's identity: looking
			// the hash up on its own would answer for whichever of a
			// same-hash key/script pair the state happened to hold.
			credType, err := drepTypeToCredType(drep.Type)
			if err != nil {
				return false, err
			}
			cred := common.Credential{CredType: credType}
			copy(cred.Credential[:], drep.Credential)
			// An in-transaction tombstone must override a registration in
			// the initial ledger state.
			if registered, found := inTxDRepRegs[stakeKey(cred)]; found {
				return registered, nil
			}
			// Check ledger state
			reg, err := ls.DRepRegistration(cred)
			if err != nil {
				return false, err
			}
			return reg != nil, nil
		default:
			return false, InvalidDRepTypeError{DrepType: drep.Type}
		}
	}
	validateDRepTarget := func(drep common.Drep) error {
		if isInConwayBootstrapPhase(pp) {
			return nil
		}
		registered, err := isDRepRegistered(drep)
		if err != nil {
			return err
		}
		if registered {
			return nil
		}
		credType, err := drepTypeToCredType(drep.Type)
		if err != nil {
			return err
		}
		return DelegateVoteToUnregisteredDRepError{
			DRepCredential: common.Credential{
				CredType:   credType,
				Credential: common.NewBlake2b224(drep.Credential),
			},
		}
	}

	for _, cert := range tx.Certificates() {
		switch c := cert.(type) {
		// Track registrations for in-tx state
		case *common.RegistrationCertificate:
			if err := registerStakeCredential(c.StakeCredential); err != nil {
				return err
			}

		case *common.StakeRegistrationCertificate:
			if err := registerStakeCredential(c.StakeCredential); err != nil {
				return err
			}

		case *common.PoolRegistrationCertificate:
			inTxPoolRegs[c.Operator] = true

		case *common.RegistrationDrepCertificate:
			inTxDRepRegs[stakeKey(c.DrepCredential)] = true

		// Track deregistrations for in-tx state
		case *common.StakeDeregistrationCertificate:
			inTxStakeState[stakeKey(c.StakeCredential)] = false

		case *common.DeregistrationCertificate:
			inTxStakeState[stakeKey(c.StakeCredential)] = false

		case *common.PoolRetirementCertificate:
			// Retirement leaves the pool active until POOLREAP at the end of
			// the retirement epoch, so later delegations remain valid.

		case *common.DeregistrationDrepCertificate:
			inTxDRepRegs[stakeKey(c.DrepCredential)] = false

		// Check delegations
		case *common.StakeDelegationCertificate:
			// Check if pool is registered
			if registered, err := isPoolRegistered(c.PoolKeyHash); err != nil {
				return err
			} else if !registered {
				return DelegateToUnregisteredPoolError{PoolKeyHash: c.PoolKeyHash}
			}
			// Check if stake credential is registered
			if c.StakeCredential != nil && !isStakeRegistered(*c.StakeCredential) {
				return DelegateUnregisteredStakeCredentialError{Credential: *c.StakeCredential}
			}

		case *common.VoteDelegationCertificate:
			// Check if stake credential is registered
			if !isStakeRegistered(c.StakeCredential) {
				return DelegateUnregisteredStakeCredentialError{Credential: c.StakeCredential}
			}
			if err := validateDRepTarget(c.Drep); err != nil {
				return err
			}

		case *common.StakeVoteDelegationCertificate:
			// Check if pool is registered
			if registered, err := isPoolRegistered(c.PoolKeyHash); err != nil {
				return err
			} else if !registered {
				return DelegateToUnregisteredPoolError{PoolKeyHash: c.PoolKeyHash}
			}
			// Check if stake credential is registered
			if !isStakeRegistered(c.StakeCredential) {
				return DelegateUnregisteredStakeCredentialError{Credential: c.StakeCredential}
			}
			if err := validateDRepTarget(c.Drep); err != nil {
				return err
			}

		case *common.StakeRegistrationDelegationCertificate:
			if err := registerStakeCredential(c.StakeCredential); err != nil {
				return err
			}
			// Check if pool is registered
			if registered, err := isPoolRegistered(c.PoolKeyHash); err != nil {
				return err
			} else if !registered {
				return DelegateToUnregisteredPoolError{PoolKeyHash: c.PoolKeyHash}
			}

		case *common.VoteRegistrationDelegationCertificate:
			if err := registerStakeCredential(c.StakeCredential); err != nil {
				return err
			}
			if err := validateDRepTarget(c.Drep); err != nil {
				return err
			}

		case *common.StakeVoteRegistrationDelegationCertificate:
			if err := registerStakeCredential(c.StakeCredential); err != nil {
				return err
			}
			// Check if pool is registered
			if registered, err := isPoolRegistered(c.PoolKeyHash); err != nil {
				return err
			} else if !registered {
				return DelegateToUnregisteredPoolError{PoolKeyHash: c.PoolKeyHash}
			}
			if err := validateDRepTarget(c.Drep); err != nil {
				return err
			}
		}
	}
	return nil
}

// UtxoValidateWithdrawals validates withdrawals against ledger state.
// For phase-2 invalid transactions (IsValid=false), withdrawal validation is
// skipped since their effects are reverted and only collateral rules apply.
// PV10 and PV11 also require each key-hash stake credential present in the
// withdrawal map to have a DRep vote delegation, including zero-amount
// withdrawals. Script-hash stake credentials are exempt. PV12 removes the
// requirement per CIP-181.
func UtxoValidateWithdrawals(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}
	if err := shelley.UtxoValidateWithdrawals(tx, slot, ls, pp); err != nil {
		return err
	}
	withdrawals := tx.Withdrawals()
	if len(withdrawals) == 0 {
		return nil
	}
	versionedPparams, ok := pp.(interface {
		ProtocolMajorVersion() uint
	})
	if !ok {
		return nil
	}
	protocolMajor := versionedPparams.ProtocolMajorVersion()
	if protocolMajor < common.ProtocolVersionPlomin ||
		protocolMajor >= common.ProtocolVersionDijkstra {
		return nil
	}
	var delegationState common.DRepDelegationState
	for addr := range withdrawals {
		credential, ok := addr.StakeCredential()
		if !ok || credential.CredType != common.CredentialTypeAddrKeyHash {
			continue
		}
		if delegationState == nil {
			var ok bool
			delegationState, ok = common.DRepDelegationStateFor(ls)
			if !ok {
				return DRepDelegationStateUnavailableError{}
			}
		}
		delegation, err := delegationState.DRepDelegation(credential)
		if err != nil {
			return err
		}
		if delegation == nil {
			return WithdrawalNotDelegatedToDRepError{
				RewardAddress: *addr,
			}
		}
	}
	return nil
}

type certificateStakeCredentialKey struct {
	credType uint
	hash     common.Blake2b224
}

type certificateStakeState struct {
	registered bool
	deposit    uint64
	balance    uint64
}

// UtxoValidateCertificateDeposits validates Conway certificate deposits and
// refunds against the protocol parameters and the certificate state produced
// by the certificates that precede them in the transaction. Withdrawals are
// applied to the temporary reward-account state before certificates, matching
// the Conway LEDGER/CERTS transition ordering.
func UtxoValidateCertificateDeposits(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}
	depositPparams, ok := pp.(interface {
		KeyDepositAmount() *big.Int
		DRepDepositAmount() *big.Int
	})
	if !ok {
		return errors.New("pparams do not expose Conway certificate deposits")
	}
	keyDepositAmount := depositPparams.KeyDepositAmount()
	if keyDepositAmount == nil || !keyDepositAmount.IsUint64() {
		return errors.New("key deposit does not fit uint64")
	}
	keyDeposit := keyDepositAmount.Uint64()
	drepDepositAmount := depositPparams.DRepDepositAmount()
	if drepDepositAmount == nil || !drepDepositAmount.IsUint64() {
		return errors.New("DRep deposit does not fit uint64")
	}
	drepDeposit := drepDepositAmount.Uint64()
	stakeStates := make(map[certificateStakeCredentialKey]certificateStakeState)
	stakeKey := func(cred common.Credential) certificateStakeCredentialKey {
		return certificateStakeCredentialKey{
			credType: cred.CredType,
			hash:     cred.Credential,
		}
	}
	loadStakeState := func(cred common.Credential) (certificateStakeState, error) {
		key := stakeKey(cred)
		if state, found := stakeStates[key]; found {
			return state, nil
		}
		state := certificateStakeState{
			registered: ls.IsStakeCredentialRegistered(cred),
		}
		if state.registered {
			depositState, ok := common.StakeCredentialDepositStateFor(ls)
			if !ok {
				return state, CertificateDepositStateUnavailableError{}
			}
			deposit, err := depositState.StakeCredentialDeposit(cred)
			if err != nil {
				return state, err
			}
			if deposit == nil {
				return state, CertificateDepositStateInconsistentError{
					Credential: cred,
				}
			}
			state.deposit = *deposit
			balance, err := ls.RewardAccountBalance(cred)
			if err != nil {
				return state, err
			}
			if balance == nil {
				return state, CertificateDepositStateInconsistentError{
					Credential: cred,
				}
			}
			state.balance = *balance
		}
		stakeStates[key] = state
		return state, nil
	}
	storeStakeState := func(cred common.Credential, state certificateStakeState) {
		stakeStates[stakeKey(cred)] = state
	}

	deregisteredStakeCredentials := make(
		map[certificateStakeCredentialKey]struct{},
	)
	for _, cert := range tx.Certificates() {
		switch c := cert.(type) {
		case *common.StakeDeregistrationCertificate:
			deregisteredStakeCredentials[stakeKey(c.StakeCredential)] = struct{}{}
		case *common.DeregistrationCertificate:
			deregisteredStakeCredentials[stakeKey(c.StakeCredential)] = struct{}{}
		}
	}

	// The reference drains withdrawals before running CERTS. Withdrawal
	// validation runs immediately before this rule, so only valid withdrawal
	// amounts reach this transition.
	for addr, amount := range tx.Withdrawals() {
		cred, found := addr.StakeCredential()
		if !found || amount == nil || !amount.IsUint64() {
			continue
		}
		if _, found := deregisteredStakeCredentials[stakeKey(cred)]; !found {
			continue
		}
		state, err := loadStakeState(cred)
		if err != nil {
			return err
		}
		withdrawal := amount.Uint64()
		if withdrawal <= state.balance {
			state.balance -= withdrawal
			storeStakeState(cred, state)
		}
	}

	// markStakeRegistered holds the registration transition itself. Legacy
	// type-0 registration supplies no deposit to check, so it shares this
	// rather than repeating the state write. Registering a credential that is
	// already registered is UtxoValidateDelegation's failure to report; here
	// it leaves the recorded deposit in place for any later refund.
	markStakeRegistered := func(cred common.Credential) {
		key := stakeKey(cred)
		state, found := stakeStates[key]
		if !found {
			state.registered = ls.IsStakeCredentialRegistered(cred)
		}
		if state.registered {
			return
		}
		state.registered = true
		state.deposit = keyDeposit
		state.balance = 0
		storeStakeState(cred, state)
	}
	registerStake := func(
		cred common.Credential,
		certificateType common.CertificateType,
		supplied uint64,
	) error {
		if supplied != keyDeposit {
			return CertificateDepositIncorrectError{
				CertificateType: certificateType,
				Supplied:        supplied,
				Expected:        keyDeposit,
			}
		}
		markStakeRegistered(cred)
		return nil
	}
	deregisterStake := func(
		cred common.Credential,
		certificateType common.CertificateType,
		supplied *uint64,
	) error {
		state, err := loadStakeState(cred)
		if err != nil {
			return err
		}
		if !state.registered {
			return StakeCredentialNotRegisteredError{Credential: cred}
		}
		if supplied != nil && *supplied != state.deposit {
			return CertificateRefundIncorrectError{
				CertificateType: certificateType,
				Supplied:        *supplied,
				Expected:        state.deposit,
			}
		}
		if state.balance != 0 {
			return StakeCredentialNonZeroRewardBalanceError{
				Credential: cred,
				Balance:    state.balance,
			}
		}
		state.registered = false
		state.deposit = 0
		storeStakeState(cred, state)
		return nil
	}

	drepStates := make(
		map[certificateStakeCredentialKey]*common.DRepRegistration,
	)
	loadDRep := func(cred common.Credential) (*common.DRepRegistration, error) {
		key := stakeKey(cred)
		if state, found := drepStates[key]; found {
			return state, nil
		}
		state, err := ls.DRepRegistration(cred)
		if err != nil {
			return nil, err
		}
		drepStates[key] = state
		return state, nil
	}

	for _, cert := range tx.Certificates() {
		switch c := cert.(type) {
		case *common.StakeRegistrationCertificate:
			markStakeRegistered(c.StakeCredential)
		case *common.RegistrationCertificate:
			if err := registerStake(
				c.StakeCredential,
				common.CertificateType(c.CertType),
				c.Amount,
			); err != nil {
				return err
			}
		case *common.StakeRegistrationDelegationCertificate:
			if err := registerStake(
				c.StakeCredential,
				common.CertificateType(c.CertType),
				c.Amount,
			); err != nil {
				return err
			}
		case *common.VoteRegistrationDelegationCertificate:
			if err := registerStake(
				c.StakeCredential,
				common.CertificateType(c.CertType),
				c.Amount,
			); err != nil {
				return err
			}
		case *common.StakeVoteRegistrationDelegationCertificate:
			if err := registerStake(
				c.StakeCredential,
				common.CertificateType(c.CertType),
				c.Amount,
			); err != nil {
				return err
			}
		case *common.StakeDeregistrationCertificate:
			if err := deregisterStake(
				c.StakeCredential,
				common.CertificateType(c.CertType),
				nil,
			); err != nil {
				return err
			}
		case *common.DeregistrationCertificate:
			if err := deregisterStake(
				c.StakeCredential,
				common.CertificateType(c.CertType),
				&c.Amount,
			); err != nil {
				return err
			}
		case *common.RegistrationDrepCertificate:
			if c.Amount != drepDeposit {
				return CertificateDepositIncorrectError{
					CertificateType: common.CertificateType(c.CertType),
					Supplied:        c.Amount,
					Expected:        drepDeposit,
				}
			}
			registration, err := loadDRep(c.DrepCredential)
			if err != nil {
				return err
			}
			if registration != nil {
				return DRepAlreadyRegisteredError{Credential: c.DrepCredential}
			}
			registered := drepDeposit
			drepStates[stakeKey(c.DrepCredential)] = &common.DRepRegistration{
				Credential: c.DrepCredential,
				Deposit:    &registered,
			}
		case *common.DeregistrationDrepCertificate:
			registration, err := loadDRep(c.DrepCredential)
			if err != nil {
				return err
			}
			if registration == nil {
				return DRepNotRegisteredError{Credential: c.DrepCredential}
			}
			// A registration without a recorded deposit is a state the
			// reference ledger cannot hold, so there is no correct
			// refund to compare against. Fail closed instead of
			// reading the absence as a refund of zero, which would
			// reject the refund the network accepts.
			if registration.Deposit == nil {
				return DRepDepositStateInconsistentError{
					Credential: c.DrepCredential,
				}
			}
			if c.Amount != *registration.Deposit {
				return CertificateRefundIncorrectError{
					CertificateType: common.CertificateType(c.CertType),
					Supplied:        c.Amount,
					Expected:        *registration.Deposit,
				}
			}
			drepStates[stakeKey(c.DrepCredential)] = nil
		case *common.UpdateDrepCertificate:
			registration, err := loadDRep(c.DrepCredential)
			if err != nil {
				return err
			}
			if registration == nil {
				return DRepNotRegisteredError{Credential: c.DrepCredential}
			}
		}
	}
	return nil
}

func UtxoValidateCommitteeCertificates(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// Committee certificates belong to the CERTS state transition. A
	// phase-2-invalid transaction only applies its collateral effects, so it
	// must not inspect or reject against committee state.
	if !tx.IsValid() {
		return nil
	}
	var committeeState common.CommitteeCredentialState
	committeeStateLoaded := false
	committeeMembers := make(map[credOverlayKey]*common.CommitteeMember)
	committeeMember := func(
		coldCredential common.Credential,
	) (*common.CommitteeMember, error) {
		key := credKey(coldCredential)
		if member, ok := committeeMembers[key]; ok {
			return member, nil
		}
		if !committeeStateLoaded {
			var ok bool
			committeeState, ok = common.CommitteeCredentialStateFor(ls)
			if !ok {
				return nil, CommitteeMemberLookupError{
					Credential:       coldCredential.Credential,
					MemberCredential: coldCredential,
					Err:              CommitteeStateUnavailableError{},
				}
			}
			available, err := committeeState.CommitteeStateAvailable()
			if err != nil {
				return nil, CommitteeMemberLookupError{
					Credential:       coldCredential.Credential,
					MemberCredential: coldCredential,
					Err:              err,
				}
			}
			if !available {
				return nil, CommitteeMemberLookupError{
					Credential:       coldCredential.Credential,
					MemberCredential: coldCredential,
					Err:              CommitteeStateUnavailableError{},
				}
			}
			committeeStateLoaded = true
		}
		member, err := committeeState.CommitteeCredentialMember(coldCredential)
		if err != nil {
			return nil, CommitteeMemberLookupError{
				Credential:       coldCredential.Credential,
				MemberCredential: coldCredential,
				Err:              err,
			}
		}
		if member != nil {
			memberCopy := *member
			committeeMembers[key] = &memberCopy
		} else {
			committeeMembers[key] = nil
		}
		return member, nil
	}

	for _, cert := range tx.Certificates() {
		switch c := cert.(type) {
		case *common.AuthCommitteeHotCertificate:
			member, err := committeeMember(c.ColdCredential)
			if err != nil {
				return err
			}
			if member == nil {
				return NotCommitteeMemberError{
					Credential:     c.ColdCredential.Credential,
					ColdCredential: c.ColdCredential,
					Operation:      "authorize hot key",
				}
			}
			if member.Resigned {
				return ResignedCommitteeMemberHotKeyError{
					ColdKey:        c.ColdCredential.Credential,
					ColdCredential: c.ColdCredential,
				}
			}
			updated := *member
			updated.HotKey = &c.HotCredential.Credential
			committeeMembers[credKey(c.ColdCredential)] = &updated

		case *common.ResignCommitteeColdCertificate:
			member, err := committeeMember(c.ColdCredential)
			if err != nil {
				return err
			}
			if member == nil {
				return NotCommitteeMemberError{
					Credential:     c.ColdCredential.Credential,
					ColdCredential: c.ColdCredential,
					Operation:      "resign",
				}
			}
			if member.Resigned {
				return ResignedCommitteeMemberError{
					ColdCredential: c.ColdCredential,
				}
			}
			updated := *member
			updated.Resigned = true
			updated.HotKey = nil
			committeeMembers[credKey(c.ColdCredential)] = &updated
		}
	}
	return nil
}

// ValidateCommitteeTerm reports whether the expiry epochs proposed by an
// UpdateCommittee governance action are within the constitutional committee
// maximum term measured from currentEpoch. It mirrors validCommitteeTerm in
// Cardano.Ledger.Conway.Rules.Ratify.
//
// This is a ratification predicate, not a transaction-validity predicate. The
// reference evaluates it in ratifyTransition to gate enactment; the GOV rule
// that admits a proposal into the ledger does not bound committee terms, so a
// transaction proposing an over-limit expiry is valid and is simply not
// ratified. Two properties follow and both are lost if the predicate is moved
// onto the UTxO path. The verdict depends on the validating node's current
// epoch rather than on anything in the transaction, so mempool admission,
// block-body re-validation and replay would not agree; and the bound loosens
// every epoch, so a proposal outside it now becomes ratifiable later. Call
// this at the epoch boundary, never from a transaction or block validation
// rule: doing so would reject blocks the Haskell node accepts.
//
// An action with no proposed expiry epochs, such as a removal-only update, is
// within the bound. pp must implement common.CommitteeMaxTermLengthProvider;
// when it does not, the limit is unknown and the action is reported as
// unratifiable rather than enacted unchecked.
func ValidateCommitteeTerm(
	a *common.UpdateCommitteeGovAction,
	pp common.ProtocolParameters,
	currentEpoch uint64,
) error {
	if a == nil || len(a.CredEpochs) == 0 {
		return nil
	}
	termParams, ok := pp.(common.CommitteeMaxTermLengthProvider)
	if !ok {
		return CommitteeTermLimitUnavailableError{}
	}
	maxTermLength, ok := termParams.CommitteeMaxTermLength()
	if !ok {
		return CommitteeTermLimitUnavailableError{}
	}
	type committeeTerm struct {
		credential *common.Credential
		expiry     uint64
	}
	terms := make([]committeeTerm, 0, len(a.CredEpochs))
	for credential, expiryEpoch := range a.CredEpochs {
		if credential == nil {
			continue
		}
		terms = append(terms, committeeTerm{
			credential: credential,
			expiry:     expiryEpoch,
		})
	}
	// Map iteration order is unspecified, so sort before reporting a single
	// offending credential; otherwise the error names a different member
	// across runs.
	slices.SortFunc(terms, func(a, b committeeTerm) int {
		if a.credential.CredType != b.credential.CredType {
			return int(a.credential.CredType) - int(b.credential.CredType)
		}
		return bytes.Compare(
			a.credential.Credential.Bytes(),
			b.credential.Credential.Bytes(),
		)
	})
	// The reference bound is addEpochInterval currentEpoch
	// committeeMaxTermLength, defined as EpochNo (n + fromIntegral m) on
	// Word64, so it wraps on overflow. Go's uint64 addition wraps identically.
	// Computing the bound directly keeps that behavior: rearranging the
	// comparison to saturate instead would accept expiries near 2^64 that the
	// reference rejects against a wrapped bound.
	bound := currentEpoch + maxTermLength
	for _, term := range terms {
		if term.expiry > bound {
			return CommitteeTermTooLongError{
				Credential:    term.credential.Credential,
				CurrentEpoch:  currentEpoch,
				ExpiryEpoch:   term.expiry,
				MaxTermLength: maxTermLength,
			}
		}
	}
	return nil
}

// UtxoValidateUnknownGovActionIds rejects voting procedures that reference a
// governance action id that neither the ledger state records nor the
// transaction under validation proposes
// (ConwayGovPredFailure.GovActionsDoNotExist). This is the rule referenced
// by the "unknown action ID is handled by other validation rules" comment
// in UtxoValidateCCVotingRestrictions.
//
// An action proposed by the transaction under validation counts as existing:
// cardano-ledger folds the transaction's proposals into the proposal set
// before checking its votes, so a transaction that proposes an action and
// votes on it is not voting on an unknown action. Rejecting it here would
// also make the same-transaction resolution in
// UtxoValidateStakePoolVotingRestrictions unreachable, since this rule runs
// first in UtxoValidationRules.
//
// Votes cast by a voter UtxoValidateUnknownVoters rejects are not checked:
// conwayGovTransition (Rules/Gov.hs) collects unknown action ids only from
// the votes of known voters, so a vote by an unknown voter yields
// VotersDoNotExist alone.
func UtxoValidateUnknownGovActionIds(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	resolver := govActionResolver{tx: tx, ls: ls}
	voters := newConwayVoterResolver(tx, slot, ls)
	var unknown []common.GovActionId
	for voter, actionVotes := range tx.VotingProcedures() {
		if voter != nil && !voters.knownVoterOrUnresolved(*voter) {
			continue
		}
		for actionId := range actionVotes {
			if actionId == nil {
				// A nil action id cannot be looked up in the ledger
				// state and is therefore treated the same as a
				// reference to a nonexistent action, matching
				// UtxoValidateCCVotingRestrictions's convention of
				// erroring rather than silently skipping.
				unknown = append(unknown, common.GovActionId{})
				continue
			}
			if !resolver.exists(*actionId) {
				unknown = append(unknown, *actionId)
			}
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	// Map iteration order is non-deterministic; sort before constructing
	// the error so the message is reproducible across runs.
	slices.SortFunc(unknown, func(a, b common.GovActionId) int {
		if c := bytes.Compare(a.TransactionId[:], b.TransactionId[:]); c != 0 {
			return c
		}
		switch {
		case a.GovActionIdx < b.GovActionIdx:
			return -1
		case a.GovActionIdx > b.GovActionIdx:
			return 1
		default:
			return 0
		}
	})
	return UnknownGovActionIdError{ActionIds: unknown}
}

// snapshotElectedCommitteeColdCredentials returns the elected cold credentials
// that currently authorize hotCredential in votingState, ignoring any
// transaction.
func snapshotElectedCommitteeColdCredentials(
	votingState common.CommitteeVotingState,
	hotCredential common.Credential,
) (map[credOverlayKey]struct{}, error) {
	coldCredentials, err := votingState.CommitteeHotCredentialColdCredentials(
		hotCredential,
	)
	if err != nil {
		return nil, err
	}
	elected := make(map[credOverlayKey]struct{}, len(coldCredentials))
	for _, coldCredential := range coldCredentials {
		isElected, err := votingState.CommitteeCredentialIsElected(
			coldCredential,
		)
		if err != nil {
			return nil, err
		}
		if isElected {
			elected[credKey(coldCredential)] = struct{}{}
		}
	}
	return elected, nil
}

func electedCommitteeColdCredentials(
	tx common.Transaction,
	votingState common.CommitteeVotingState,
	hotCredential common.Credential,
) (map[credOverlayKey]struct{}, error) {
	elected, err := snapshotElectedCommitteeColdCredentials(
		votingState,
		hotCredential,
	)
	if err != nil {
		return nil, err
	}
	for _, cert := range tx.Certificates() {
		switch c := cert.(type) {
		case *common.AuthCommitteeHotCertificate:
			if credKey(c.HotCredential) == credKey(hotCredential) {
				isElected, err := votingState.CommitteeCredentialIsElected(
					c.ColdCredential,
				)
				if err != nil {
					return nil, err
				}
				if isElected {
					elected[credKey(c.ColdCredential)] = struct{}{}
				} else {
					delete(elected, credKey(c.ColdCredential))
				}
			} else {
				delete(elected, credKey(c.ColdCredential))
			}
		case *common.ResignCommitteeColdCertificate:
			delete(elected, credKey(c.ColdCredential))
		}
	}
	return elected, nil
}

// UtxoValidateUnknownVoters rejects votes cast by a voter that does not
// exist in the ledger state: an unregistered DRep, an unregistered stake
// pool, or a committee hot key that no cold credential currently authorizes
// (ConwayGovPredFailure.VotersDoNotExist). Committee election is
// UtxoValidateUnelectedCommitteeVoters' concern.
func UtxoValidateUnknownVoters(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// Voter existence belongs to the GOV state transition. A
	// phase-2-invalid transaction does not apply governance effects and must
	// not query committee state.
	if !tx.IsValid() {
		return nil
	}
	votes := tx.VotingProcedures()
	if len(votes) == 0 {
		return nil
	}

	voters := newConwayVoterResolver(tx, slot, ls)
	for voter := range votes {
		if voter == nil {
			continue
		}
		exists, err := voters.exists(*voter)
		if err != nil {
			return err
		}
		if !exists {
			return UnknownVoterError{Voter: *voter}
		}
	}
	return nil
}

// conwayVoterResolver decides whether a voter exists, for
// UtxoValidateUnknownVoters and for the rules that, like the reference, only
// look at the votes of voters that exist.
type conwayVoterResolver struct {
	slot                    uint64
	ls                      common.LedgerState
	overlay                 *conwayCertsOverlay
	committeeStateChecked   bool
	committeeStateAvailable bool
	committeeStateErr       error
}

func newConwayVoterResolver(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
) *conwayVoterResolver {
	// The reference (conwayGovTransition, internVoter) resolves every
	// voter type against certStateAfterCERTS, not against pre-transaction
	// ledger state: a DRep, pool, or committee hot key this same
	// transaction registers or authorizes via an earlier certificate is a
	// known voter.
	return &conwayVoterResolver{
		slot:    slot,
		ls:      ls,
		overlay: newConwayCertsOverlay(tx, ls),
	}
}

// exists reports whether voter exists. An error means existence could not be
// established.
func (r *conwayVoterResolver) exists(voter common.Voter) (bool, error) {
	switch voter.Type {
	case common.VoterTypeDRepKeyHash, common.VoterTypeDRepScriptHash:
		// The voter type fixes the DRep credential type, which is
		// part of the DRep's identity. Resolving the bare hash
		// would accept a key-hash voter against a script-hash DRep
		// registration that happens to share the hash.
		credentialType := uint(common.CredentialTypeAddrKeyHash)
		if voter.Type == common.VoterTypeDRepScriptHash {
			credentialType = common.CredentialTypeScriptHash
		}
		reg, err := r.overlay.DRepRegistration(common.Credential{
			CredType:   credentialType,
			Credential: common.Blake2b224(voter.Hash),
		})
		if err != nil {
			return false, err
		}
		return reg != nil, nil

	case common.VoterTypeStakingPoolKeyHash:
		return r.overlay.poolRegistered(
			r.slot,
			common.PoolKeyHash(voter.Hash),
		)

	case common.VoterTypeConstitutionalCommitteeHotKeyHash,
		common.VoterTypeConstitutionalCommitteeHotScriptHash:
		credentialType := uint(common.CredentialTypeAddrKeyHash)
		if voter.Type == common.VoterTypeConstitutionalCommitteeHotScriptHash {
			credentialType = common.CredentialTypeScriptHash
		}
		hotCredential := common.Credential{
			CredType:   credentialType,
			Credential: common.Blake2b224(voter.Hash),
		}
		lookupError := func(err error) error {
			return CommitteeMemberLookupError{
				Credential:       hotCredential.Credential,
				MemberCredential: hotCredential,
				Err:              err,
			}
		}
		if !r.committeeStateChecked {
			r.committeeStateChecked = true
			r.committeeStateAvailable, r.committeeStateErr = r.overlay.CommitteeStateAvailable()
		}
		if r.committeeStateErr != nil {
			return false, lookupError(r.committeeStateErr)
		}
		if !r.committeeStateAvailable {
			return false, lookupError(CommitteeStateUnavailableError{})
		}
		// A hot credential may be authorized by more than one cold
		// credential at once (cardano-ledger-core's
		// authorizedHotCommitteeCredentials: "there is no unique
		// mapping from Hot to Cold credential"), so hot is a known voter
		// whenever *any* authorization is unresigned, not merely
		// whichever single witness an older provider happens to name.
		// Election does not matter here: authorizedHotCommitteeCredentials
		// ignores it, and from PV11 an unelected voter is
		// UtxoValidateUnelectedCommitteeVoters' failure.
		members, err := r.overlay.CommitteeHotCredentialMembers(
			hotCredential,
		)
		if err != nil {
			return false, lookupError(err)
		}
		for _, member := range members {
			if member != nil && !member.Resigned {
				return true, nil
			}
		}
		return false, nil

	default:
		// Voter.Type is decoded from CBOR with no range check, so
		// values outside the five defined VoterType* constants are
		// possible on the wire. Reject them here rather than silently
		// falling through unvalidated, since no other rule in
		// UtxoValidationRules checks voter type validity.
		return false, nil
	}
}

// knownVoterOrUnresolved reports whether the votes of voter belong to the
// rules that check votes. Like the reference, which partitions voters before
// checking their votes, those rules skip a voter UtxoValidateUnknownVoters
// rejects. A voter whose existence cannot be established is kept: the lookup
// failure is UtxoValidateUnknownVoters' to report, and skipping the voter
// would let its votes through the other rules.
func (r *conwayVoterResolver) knownVoterOrUnresolved(voter common.Voter) bool {
	if r.ls == nil {
		return true
	}
	exists, err := r.exists(voter)
	return err != nil || exists
}

// UtxoValidateVotingOnExpiredGovAction rejects votes cast on a governance
// action whose expiry slot has already passed
// (ConwayGovPredFailure.VotingOnExpiredGovAction). A nil action id is
// rejected here directly (rather than silently skipped) so this rule does
// not depend on running after UtxoValidateUnknownGovActionIds in the
// pipeline for correctness, matching UtxoValidateCCVotingRestrictions's
// convention of erroring on a nil action id.
//
// Like checkVotesAreNotForExpiredActions (Rules/Gov.hs), which sees only
// votes by known voters on existing actions, this rule skips a voter
// UtxoValidateUnknownVoters rejects and an action
// UtxoValidateUnknownGovActionIds rejects, so each is reported once.
func UtxoValidateVotingOnExpiredGovAction(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	resolver := govActionResolver{tx: tx, ls: ls}
	voters := newConwayVoterResolver(tx, slot, ls)
	for voter, actionVotes := range tx.VotingProcedures() {
		if voter == nil || !voters.knownVoterOrUnresolved(*voter) {
			continue
		}
		for actionId := range actionVotes {
			if actionId == nil {
				return UnknownGovActionIdError{
					ActionIds: []common.GovActionId{{}},
				}
			}
			if _, proposed := resolver.txProposal(*actionId); proposed {
				continue
			}
			if ls == nil {
				return GovernanceStateUnavailableError{
					ActionId: actionId,
					Field:    "governance action expiry",
				}
			}
			actionState, err := ls.GovActionById(*actionId)
			if err != nil {
				return GovernanceStateUnavailableError{
					ActionId: actionId,
					Field:    "governance action expiry",
					Err:      err,
				}
			}
			if actionState == nil {
				// UtxoValidateUnknownGovActionIds reports the action.
				continue
			}
			if actionState.ExpirySlot == 0 {
				return GovernanceStateUnavailableError{
					ActionId: actionId,
					Field:    "governance action expiry",
				}
			}
			if slot > actionState.ExpirySlot {
				return VotingOnExpiredGovActionError{
					Voter:      *voter,
					ActionId:   *actionId,
					ExpirySlot: actionState.ExpirySlot,
					Slot:       slot,
				}
			}
		}
	}
	return nil
}

// UtxoValidateBootstrapVotingRestrictions enforces the Conway bootstrap-phase
// (PV9) voting restrictions (ConwayGovPredFailure.DisallowedVotesDuringBootstrap):
// DReps may only vote on InfoAction, and all other voter types may only vote
// on bootstrap-eligible actions (ParameterChange, HardForkInitiation,
// InfoAction). A nil action id is rejected directly here (matching
// UtxoValidateCCVotingRestrictions's convention) rather than silently
// skipped.
//
// The action type is resolved from the transaction's own proposals when the
// vote names an action that transaction proposes, so a same-transaction
// propose-and-vote does not escape the restriction.
//
// Like the reference, which checks only the votes of known voters on
// existing actions, this rule skips a voter UtxoValidateUnknownVoters rejects
// and an action UtxoValidateUnknownGovActionIds rejects.
func UtxoValidateBootstrapVotingRestrictions(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !isInConwayBootstrapPhase(pp) {
		return nil
	}
	isBootstrapAction := func(actionType common.GovActionType) bool {
		switch actionType {
		case common.GovActionTypeParameterChange,
			common.GovActionTypeHardForkInitiation,
			common.GovActionTypeInfo:
			return true
		case common.GovActionTypeTreasuryWithdrawal,
			common.GovActionTypeNoConfidence,
			common.GovActionTypeUpdateCommittee,
			common.GovActionTypeNewConstitution:
			return false
		default:
			return false
		}
	}
	resolver := govActionResolver{tx: tx, ls: ls}
	voters := newConwayVoterResolver(tx, slot, ls)
	for voter, actionVotes := range tx.VotingProcedures() {
		if voter == nil || !voters.knownVoterOrUnresolved(*voter) {
			continue
		}
		for actionId := range actionVotes {
			if actionId == nil {
				return BootstrapVotingRestrictionError{
					VoterId:     voter.Hash,
					ActionId:    common.GovActionId{},
					Restriction: "nil action ID in voting procedures",
				}
			}
			actionType, _, found, err := resolver.resolveVoted(*actionId)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			var allowed bool
			switch voter.Type {
			case common.VoterTypeDRepKeyHash, common.VoterTypeDRepScriptHash:
				allowed = actionType == common.GovActionTypeInfo
			default:
				allowed = isBootstrapAction(actionType)
			}
			if !allowed {
				return BootstrapVotingRestrictionError{
					VoterId:  voter.Hash,
					ActionId: *actionId,
					Restriction: fmt.Sprintf(
						"voter type %d cannot vote on action type %d during bootstrap phase",
						voter.Type,
						actionType,
					),
				}
			}
		}
	}
	return nil
}

// UtxoValidateStakePoolVotingRestrictions validates stake pool (SPO) voting
// restrictions per isStakePoolVotingAllowed and
// votingStakePoolThresholdInternal in cardano-ledger
// (eras/conway/impl/src/Cardano/Ledger/Conway/Governance/Internal.hs lines
// 353-405 at commit 08773e9a8f911f67209560a4e401369cbb21a0cb): SPOs may
// never vote on NewConstitution or TreasuryWithdrawal actions, and may vote
// on a ParameterChange only when at least one of the parameters it modifies
// belongs to the security group (see
// ConwayProtocolParameterUpdate.SecurityGroupFields). A nil action id is
// rejected directly here (matching UtxoValidateCCVotingRestrictions's
// convention) rather than silently skipped.
//
// Classifying a ParameterChange requires the proposed parameter update. It
// is read from the transaction itself when the action is proposed by the
// same transaction, otherwise from common.GovActionState.Action. A ledger
// state that does not record the action contents leaves the parameter-group
// restriction unenforced rather than guessed at.
//
// Like the reference, which checks only the votes of known voters on
// existing actions, this rule skips a voter UtxoValidateUnknownVoters rejects
// and an action UtxoValidateUnknownGovActionIds rejects.
func UtxoValidateStakePoolVotingRestrictions(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	votes := tx.VotingProcedures()
	if len(votes) == 0 {
		return nil
	}
	resolver := govActionResolver{tx: tx, ls: ls}
	voters := newConwayVoterResolver(tx, slot, ls)
	for voter, actionVotes := range votes {
		if voter == nil || voter.Type != common.VoterTypeStakingPoolKeyHash ||
			!voters.knownVoterOrUnresolved(*voter) {
			continue
		}
		for actionId := range actionVotes {
			if actionId == nil {
				return StakePoolVotingRestrictionError{
					VoterId:     common.PoolKeyHash(voter.Hash),
					ActionId:    common.GovActionId{},
					Restriction: "nil action ID in voting procedures",
				}
			}
			actionType, action, found, err := resolver.resolveVoted(*actionId)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			var restriction string
			switch actionType {
			case common.GovActionTypeNewConstitution:
				restriction = "stake pools cannot vote on NewConstitution"
			case common.GovActionTypeTreasuryWithdrawal:
				restriction = "stake pools cannot vote on TreasuryWithdrawal"
			case common.GovActionTypeParameterChange:
				paramChange, ok := action.(common.ParameterChangeGovAction)
				if !ok {
					return GovernanceStateUnavailableError{
						ActionId: actionId,
						Field:    "parameter-change contents",
					}
				}
				if len(paramChange.SecurityGroupFields()) > 0 {
					continue
				}
				restriction = "stake pools cannot vote on a parameter change " +
					"that does not modify security group parameters"
			case common.GovActionTypeHardForkInitiation,
				common.GovActionTypeNoConfidence,
				common.GovActionTypeUpdateCommittee,
				common.GovActionTypeInfo:
				continue
			default:
				continue
			}
			return StakePoolVotingRestrictionError{
				VoterId:     common.PoolKeyHash(voter.Hash),
				ActionId:    *actionId,
				Restriction: restriction,
			}
		}
	}
	return nil
}

// UtxoValidateCCVotingRestrictions validates CC voting restrictions per cardano-ledger spec.
// Constitutional Committee members cannot vote on NoConfidence or UpdateCommittee actions.
// These action restrictions apply at every Conway protocol version. PV11 adds
// the separate UnelectedCommitteeVoters membership restriction.
//
// The action type is resolved from the transaction's own proposals when the
// vote names an action that transaction proposes, so a same-transaction
// propose-and-vote does not escape the restriction.
//
// Like the reference, which checks only the votes of known voters on
// existing actions, this rule skips a voter UtxoValidateUnknownVoters rejects
// and an action UtxoValidateUnknownGovActionIds rejects.
func UtxoValidateCCVotingRestrictions(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if _, ok := pp.(*ConwayProtocolParameters); !ok {
		return errors.New("pparams are not expected type")
	}
	votes := tx.VotingProcedures()
	if len(votes) == 0 {
		return nil
	}

	resolver := govActionResolver{tx: tx, ls: ls}
	voters := newConwayVoterResolver(tx, slot, ls)
	for voter, actionVotes := range votes {
		// Only check CC voters
		if voter == nil ||
			(voter.Type != common.VoterTypeConstitutionalCommitteeHotKeyHash &&
				voter.Type != common.VoterTypeConstitutionalCommitteeHotScriptHash) ||
			!voters.knownVoterOrUnresolved(*voter) {
			continue
		}

		for actionId := range actionVotes {
			// Guard against nil action ID (malformed transaction)
			if actionId == nil {
				return CCVotingRestrictionError{
					VoterId:     voter.Hash,
					ActionId:    common.GovActionId{}, // zero value for nil action ID
					Restriction: "nil action ID in voting procedures",
				}
			}

			// Resolve the action type from the transaction's own proposals
			// or, failing that, from governance state. An action neither
			// names is reported by UtxoValidateUnknownGovActionIds.
			actionType, _, found, err := resolver.resolveVoted(*actionId)
			if err != nil {
				return err
			}
			if !found {
				continue
			}

			// CC members cannot vote on NoConfidence or UpdateCommittee
			if actionType == common.GovActionTypeNoConfidence ||
				actionType == common.GovActionTypeUpdateCommittee {
				restriction := "CC cannot vote on NoConfidence"
				if actionType == common.GovActionTypeUpdateCommittee {
					restriction = "CC cannot vote on UpdateCommittee"
				}
				return CCVotingRestrictionError{
					VoterId:     voter.Hash,
					ActionId:    *actionId,
					Restriction: restriction,
				}
			}
		}
	}

	return nil
}

// UtxoValidateUnelectedCommitteeVoters enforces the PV11+ elected committee
// membership restriction. Committee voter existence and action restrictions
// are validated separately by UtxoValidateUnknownVoters and
// UtxoValidateCCVotingRestrictions.
func UtxoValidateUnelectedCommitteeVoters(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	if !tx.IsValid() {
		return nil
	}
	conwayPp, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	if conwayPp.ProtocolVersion.Major < common.ProtocolVersionVanRossem {
		return nil
	}

	return validateElectedCommitteeVoters(tx, ls, true)
}

// validateElectedCommitteeVoters rejects the first committee voter whose hot
// credential no elected cold credential authorizes. With applyTxCertificates
// the transaction's own committee certificates are applied first, as the GOV
// rule sees them; without it only the supplied ledger state counts, as in the
// MEMPOOL rule.
func validateElectedCommitteeVoters(
	tx common.Transaction,
	ls common.LedgerState,
	applyTxCertificates bool,
) error {
	votes := tx.VotingProcedures()
	if len(votes) == 0 {
		return nil
	}

	committeeState, ok := common.CommitteeCredentialStateFor(ls)
	if !ok {
		return CommitteeStateUnavailableError{}
	}
	available, err := committeeState.CommitteeStateAvailable()
	if err != nil {
		return err
	}
	if !available {
		return CommitteeStateUnavailableError{}
	}
	votingState, ok := common.CommitteeVotingStateFor(ls)
	if !ok {
		return CommitteeStateUnavailableError{}
	}

	voters := make([]*common.Voter, 0, len(votes))
	for voter := range votes {
		if voter == nil ||
			(voter.Type != common.VoterTypeConstitutionalCommitteeHotKeyHash &&
				voter.Type != common.VoterTypeConstitutionalCommitteeHotScriptHash) {
			continue
		}
		voters = append(voters, voter)
	}
	slices.SortFunc(voters, func(a, b *common.Voter) int {
		if a.Type != b.Type {
			return int(a.Type) - int(b.Type)
		}
		return bytes.Compare(a.Hash[:], b.Hash[:])
	})

	for _, voter := range voters {
		hotType := uint(common.CredentialTypeAddrKeyHash)
		if voter.Type == common.VoterTypeConstitutionalCommitteeHotScriptHash {
			hotType = common.CredentialTypeScriptHash
		}
		hotCredential := common.Credential{
			CredType:   hotType,
			Credential: common.Blake2b224(voter.Hash),
		}
		lookupError := func(err error) error {
			return CommitteeMemberLookupError{
				Credential:       hotCredential.Credential,
				MemberCredential: hotCredential,
				Err:              err,
			}
		}
		var elected map[credOverlayKey]struct{}
		var err error
		if applyTxCertificates {
			elected, err = electedCommitteeColdCredentials(
				tx,
				votingState,
				hotCredential,
			)
		} else {
			elected, err = snapshotElectedCommitteeColdCredentials(
				votingState,
				hotCredential,
			)
		}
		if err != nil {
			return lookupError(err)
		}
		if len(elected) == 0 {
			return UnelectedCommitteeVoterError{Voter: *voter}
		}
	}
	return nil
}

// UtxoValidateMalformedReferenceScripts checks that Plutus witnesses and
// reference scripts are well-formed for the active protocol version.
func UtxoValidateMalformedReferenceScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	params, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	return common.ValidatePlutusScriptsWellFormed(
		tx,
		params.ProtocolVersion.Major,
	)
}

// UtxoValidatePoolCertificates applies the Shelley POOL rule, which this era
// inherits unchanged.
//
// Reference: eras/conway/impl/src/Cardano/Ledger/Conway/Rules/Pool.hs declares
// only the EraRuleFailure and EraRuleEvent instances and reuses
// Shelley.poolTransition.
func UtxoValidatePoolCertificates(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidatePoolCertificates(tx, slot, ls, pp)
}
