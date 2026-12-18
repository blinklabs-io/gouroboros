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
	"math/big"
	"strings"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// MissingRequiredGuards represents guard credentials that subtransactions
// require but that are absent from the top-level guard set.
type MissingRequiredGuards struct {
	Guards []common.Credential
}

func (e *MissingRequiredGuards) UnmarshalCBOR(cborData []byte) error {
	if _, err := cbor.Decode(cborData, &e.Guards); err != nil {
		return err
	}
	return nil
}

func (e *MissingRequiredGuards) Error() string {
	var sb strings.Builder
	sb.WriteString("MissingRequiredGuards ([")
	for idx, cred := range e.Guards {
		sb.WriteString(cred.Credential.String())
		if idx < len(e.Guards)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// MalformedGuardDatums represents guard credentials whose datum presence in
// requiredTopLevelGuards is inconsistent with the guard script kind.
type MalformedGuardDatums struct {
	Guards []common.Credential
}

func (e *MalformedGuardDatums) UnmarshalCBOR(cborData []byte) error {
	if _, err := cbor.Decode(cborData, &e.Guards); err != nil {
		return err
	}
	return nil
}

func (e *MalformedGuardDatums) Error() string {
	var sb strings.Builder
	sb.WriteString("MalformedGuardDatums ([")
	for idx, cred := range e.Guards {
		sb.WriteString(cred.Credential.String())
		if idx < len(e.Guards)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// PlutusScriptLevelFailedError is a Plutus script failure in a Dijkstra
// transaction, naming the level whose redeemer failed. A
// sub-transaction and the top-level transaction can carry redeemers with the
// same tag and index, so the redeemer key alone does not identify the script.
type PlutusScriptLevelFailedError struct {
	// SubTransactionIndex is the position of the sub-transaction whose script
	// failed, or nil for the top-level transaction.
	SubTransactionIndex *uint32
	// Err is the failure, a conway.PlutusScriptFailedError.
	Err error
}

func (e PlutusScriptLevelFailedError) Error() string {
	if e.SubTransactionIndex == nil {
		return "top-level transaction: " + e.Err.Error()
	}
	return fmt.Sprintf(
		"sub-transaction %d: %v",
		*e.SubTransactionIndex,
		e.Err,
	)
}

func (e PlutusScriptLevelFailedError) Unwrap() error {
	return e.Err
}

// UnsupportedScriptInSubtransactionError reports the Dijkstra rule that
// Plutus V1 through V3 scripts cannot be required by a subtransaction.
type UnsupportedScriptInSubtransactionError struct {
	Version             uint
	SubtransactionIndex uint32
	TransactionId       common.Blake2b256
}

// WithdrawalsExceedAccountBalanceError reports aggregate Dijkstra batch
// withdrawals that exceed their accounts' original balances.
type WithdrawalsExceedAccountBalanceError struct {
	Withdrawals map[cbor.ByteString][]uint64
}

func (e WithdrawalsExceedAccountBalanceError) Error() string {
	return fmt.Sprintf(
		"withdrawals exceed account balance: %v",
		e.Withdrawals,
	)
}

// AssetNotWhitelistedError reports a CIP-0159 Phase 2 direct deposit or
// withdrawal of a native asset that is not in the account's whitelist.
type AssetNotWhitelistedError struct {
	Credential common.Credential
	PolicyId   common.Blake2b224
	AssetName  []byte
}

func (e AssetNotWhitelistedError) Error() string {
	return fmt.Sprintf(
		"asset %x.%x is not whitelisted for account %x",
		e.PolicyId[:],
		e.AssetName,
		e.Credential.Credential[:],
	)
}

// InsufficientAccountAssetBalanceError reports a CIP-0159 Phase 2 native-asset
// withdrawal that exceeds the account's current balance of that asset.
type InsufficientAccountAssetBalanceError struct {
	Credential common.Credential
	PolicyId   common.Blake2b224
	AssetName  []byte
	Requested  uint64
	Available  uint64
}

func (e InsufficientAccountAssetBalanceError) Error() string {
	return fmt.Sprintf(
		"asset %x.%x withdrawal of %d exceeds account %x balance of %d",
		e.PolicyId[:],
		e.AssetName,
		e.Requested,
		e.Credential.Credential[:],
		e.Available,
	)
}

func (e UnsupportedScriptInSubtransactionError) Error() string {
	return fmt.Sprintf(
		"PlutusV%d script is unsupported in Dijkstra subtransaction %d (%x)",
		e.Version+1,
		e.SubtransactionIndex,
		e.TransactionId[:],
	)
}

type LeiosCommitteeStakeParametersError struct {
	Reason string
}

func (e LeiosCommitteeStakeParametersError) Error() string {
	return "invalid Leios committee stake parameters: " + e.Reason
}

func validateLeiosCommitteeStakeParameters(
	committeeStakeCoverage *cbor.Rat,
	quorumStakeThreshold *cbor.Rat,
) error {
	one := big.NewRat(1, 1)
	if committeeStakeCoverage != nil {
		if committeeStakeCoverage.Rat == nil {
			return LeiosCommitteeStakeParametersError{
				Reason: "committee stake coverage is unset",
			}
		}
		if committeeStakeCoverage.Sign() <= 0 ||
			committeeStakeCoverage.Cmp(one) > 0 {
			return LeiosCommitteeStakeParametersError{
				Reason: "committee stake coverage must be in (0, 1]",
			}
		}
	}
	if quorumStakeThreshold != nil {
		if quorumStakeThreshold.Rat == nil {
			return LeiosCommitteeStakeParametersError{
				Reason: "quorum stake threshold is unset",
			}
		}
		if quorumStakeThreshold.Sign() < 0 ||
			quorumStakeThreshold.Cmp(one) > 0 {
			return LeiosCommitteeStakeParametersError{
				Reason: "quorum stake threshold must be in [0, 1]",
			}
		}
	}
	if committeeStakeCoverage != nil &&
		quorumStakeThreshold != nil &&
		quorumStakeThreshold.Cmp(committeeStakeCoverage.Rat) >= 0 {
		return LeiosCommitteeStakeParametersError{
			Reason: "quorum stake threshold must be less than committee stake coverage",
		}
	}
	return nil
}

// AccountBalanceIntervalMismatch is one account_balance_intervals entry whose
// current reward-account balance falls outside the interval it asserts.
type AccountBalanceIntervalMismatch struct {
	Credential common.Credential
	Balance    uint64
	Interval   DijkstraAccountBalanceInterval
}

// WrongNetworkAccountAddressesError reports Dijkstra reward-account fields
// whose account-address network differs from the ledger network.
type WrongNetworkAccountAddressesError struct {
	Field     string
	NetworkID uint
	Addresses []string
}

func (e WrongNetworkAccountAddressesError) Error() string {
	return fmt.Sprintf(
		"%s contain reward accounts for the wrong network (expected %d): %v",
		e.Field,
		e.NetworkID,
		e.Addresses,
	)
}

// DirectDepositAccountsMissingError reports direct deposits to reward
// accounts that do not exist after the level's certificates have run.
type DirectDepositAccountsMissingError struct {
	Credentials []common.Credential
}

func (e DirectDepositAccountsMissingError) Error() string {
	return fmt.Sprintf(
		"direct deposits target unregistered accounts: %v",
		e.Credentials,
	)
}

// MissingAccountsInBalanceIntervalsError reports account_balance_intervals
// (body key 26) entries whose reward account is not registered. It
// corresponds to cardano-ledger's
// MissingAccountsInAccountBalanceIntervals.
type MissingAccountsInBalanceIntervalsError struct {
	Credentials []common.Credential
	Starting    bool
}

func (e MissingAccountsInBalanceIntervalsError) Error() string {
	field := "account balance intervals"
	if e.Starting {
		field = "starting account balance intervals"
	}
	return fmt.Sprintf(
		"%s reference unregistered accounts: %v",
		field,
		e.Credentials,
	)
}

// BalancesOutsideAccountBalanceIntervalsError reports
// account_balance_intervals entries whose reward-account balance falls
// outside the asserted interval. It corresponds to cardano-ledger's
// BalancesOutsideAccountBalanceIntervals.
type BalancesOutsideAccountBalanceIntervalsError struct {
	Mismatches []AccountBalanceIntervalMismatch
	Starting   bool
}

func (e BalancesOutsideAccountBalanceIntervalsError) Error() string {
	field := "account balance intervals"
	if e.Starting {
		field = "starting account balance intervals"
	}
	return fmt.Sprintf(
		"account balances outside %s: %v",
		field,
		e.Mismatches,
	)
}

// LeiosCertifiedBlockTransactionsError reports a block body that carries both
// a Leios certificate and Dijkstra transactions. CIP-0164 admits one or the
// other: "RB' contains either a certificate for the EB announced in RB, or a
// list of transactions forming a valid extension of RB." blockMatchesHeader
// in ouroboros-consensus 5cc95f4c rejects such a block.
type LeiosCertifiedBlockTransactionsError struct {
	TransactionCount int
}

func (e *LeiosCertifiedBlockTransactionsError) Error() string {
	return fmt.Sprintf(
		"dijkstra block body carries a Leios certificate and %d transactions; CIP-0164 permits a certificate or transactions, not both",
		e.TransactionCount,
	)
}

// HeaderProtVerTooLowError reports a Dijkstra header whose highest supported
// major protocol version is below the major version in force.
type HeaderProtVerTooLowError struct {
	Supplied uint64
	Expected uint64
}

func (e *HeaderProtVerTooLowError) Error() string {
	return fmt.Sprintf(
		"HeaderProtVerTooLow (supplied %d, expected at least %d)",
		e.Supplied,
		e.Expected,
	)
}

// LeiosEbTooBigError reports a header announcing an endorser block larger than
// maxEndorserBlockReferencesSize, the LeiosEbTooBig failure of
// ouroboros-consensus 5cc95f4c.
type LeiosEbTooBigError struct {
	Announced uint32
	Maximum   uint32
}

func (e *LeiosEbTooBigError) Error() string {
	return fmt.Sprintf(
		"LeiosEbTooBig (announced %d, maximum %d)",
		e.Announced,
		e.Maximum,
	)
}

// LeiosClosureTooBigError reports a CertRB whose inlined EB transactions
// total more than maxEndorserBlockTxsSize bytes (ExnLeiosClosureTooBig in
// ouroboros-consensus).
type LeiosClosureTooBigError struct {
	ClosureSize uint64
	Maximum     uint32
}

func (e *LeiosClosureTooBigError) Error() string {
	return fmt.Sprintf(
		"LeiosClosureTooBig (EB transactions total %d bytes, maximum %d)",
		e.ClosureSize,
		e.Maximum,
	)
}

// LeiosCertWithoutAnnouncementError reports a header that sets its certificate
// flag although its immediate predecessor announced no endorser block.
type LeiosCertWithoutAnnouncementError struct{}

func (e *LeiosCertWithoutAnnouncementError) Error() string {
	return "LeiosCertWithoutAnnouncement"
}

// LeiosCertTooYoungError reports a header that certifies an endorser block
// before the announcement, vote and diffusion periods have elapsed, the
// LeiosCertTooYoung failure of ouroboros-consensus 5cc95f4c.
type LeiosCertTooYoungError struct {
	AnnouncingSlot  uint64
	Slot            uint64
	EarliestAllowed uint64
}

func (e *LeiosCertTooYoungError) Error() string {
	return fmt.Sprintf(
		"LeiosCertTooYoung (announcing slot %d, slot %d, earliest allowed %d)",
		e.AnnouncingSlot,
		e.Slot,
		e.EarliestAllowed,
	)
}

// LeiosCertificateFlagMismatchError reports a header certificate flag that
// disagrees with the presence of a Leios certificate in the block body.
type LeiosCertificateFlagMismatchError struct {
	HeaderCertified    bool
	BodyHasCertificate bool
}

func (e *LeiosCertificateFlagMismatchError) Error() string {
	return fmt.Sprintf(
		"dijkstra header certificate flag %t does not match block-body certificate presence %t",
		e.HeaderCertified,
		e.BodyHasCertificate,
	)
}

// PerasCertValidationFailedError reports a block body carrying a Peras
// certificate, which Dijkstra rejects while Peras is disabled.
type PerasCertValidationFailedError struct {
	Certificate []byte
}

func (e *PerasCertValidationFailedError) Error() string {
	return fmt.Sprintf(
		"PerasCertValidationFailed (%d-byte certificate)",
		len(e.Certificate),
	)
}

// BlsKeyInvalidProofOfPossessionError reports a stake pool (re-)registration
// whose Leios BLS key carries a proof of possession that does not verify.
type BlsKeyInvalidProofOfPossessionError struct {
	PoolId common.PoolKeyHash
	Key    common.LeiosKey
	Err    error
}

func (e *BlsKeyInvalidProofOfPossessionError) Error() string {
	return fmt.Sprintf(
		"BlsKeyInvalidProofOfPossession (pool %s: %v)",
		e.PoolId.String(),
		e.Err,
	)
}

func (e *BlsKeyInvalidProofOfPossessionError) Unwrap() error {
	return e.Err
}

// BlsKeyWrongEncodingError reports a pool registration whose BLS key does not
// use the encoding selected for the network.
type BlsKeyWrongEncodingError struct {
	PoolId   common.PoolKeyHash
	Expected common.DijkstraBlsKeyEncoding
	Actual   common.DijkstraBlsKeyEncoding
}

func (e *BlsKeyWrongEncodingError) Error() string {
	return fmt.Sprintf(
		"BlsKeyWrongEncoding (pool %s: expected %s, got %s)",
		e.PoolId.String(),
		e.Expected.String(),
		e.Actual.String(),
	)
}

// ValueNotConservedInLegacyModeError reports that the top-level body of a
// Plutus legacy mode transaction does not balance once its sub-transactions
// are removed.
type ValueNotConservedInLegacyModeError struct {
	Consumed *big.Int
	Produced *big.Int
}

func (e ValueNotConservedInLegacyModeError) Error() string {
	consumed := "<nil>"
	produced := "<nil>"
	if e.Consumed != nil {
		consumed = e.Consumed.String()
	}
	if e.Produced != nil {
		produced = e.Produced.String()
	}
	return fmt.Sprintf(
		"value not conserved in legacy mode: consumed %s, produced %s",
		consumed,
		produced,
	)
}
