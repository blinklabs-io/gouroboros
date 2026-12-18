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

package common

// Related files:
//   - tx.go: Transaction interface that validation rules operate on
//   - rules.go: Validation rules that use LedgerState
//   - github.com/blinklabs-io/ouroboros-mock/ledger: MockLedgerState for testing
//   - ledger/{era}/rules.go: Era-specific validation using these interfaces

import (
	"errors"
	"math/big"
	"time"

	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

// ErrUtxoNotFound is the error a UtxoState wraps to report that an input is
// absent, as distinct from a failure to look it up. The per-transaction and
// per-block reference-script measurements count a reference input reported
// this way as zero and return every other reference-input lookup error. A
// UtxoState whose not-found error does not wrap ErrUtxoNotFound therefore still
// makes those measurements fail for a missing reference input.
var ErrUtxoNotFound = errors.New("utxo not found")

// UtxoState defines the interface for querying the UTxO state
type UtxoState interface {
	UtxoById(TransactionInput) (Utxo, error)
}

// CertState defines the interface for querying the certificate state
type CertState interface {
	StakeRegistration([]byte) ([]StakeRegistrationCertificate, error)
	// IsStakeCredentialRegistered checks if a stake credential is currently registered.
	// Returns true if the credential has an active registration (not deregistered).
	// This is the authoritative check for stake credential presence in the ledger state.
	IsStakeCredentialRegistered(Credential) bool
}

// StakeCredentialDepositState is the optional ledger-state capability used by
// Conway certificate validation to retrieve the deposit held for a registered
// stake credential. The returned pointer is nil when the credential is not
// registered.
type StakeCredentialDepositState interface {
	StakeCredentialDeposit(Credential) (*uint64, error)
}

// StakeCredentialDepositOrDefault returns the recorded deposit when the
// ledger state can report it, and fallback otherwise.
func StakeCredentialDepositOrDefault(
	ls LedgerState,
	cred Credential,
	fallback uint64,
) (uint64, error) {
	depositState, ok := StakeCredentialDepositStateFor(ls)
	if !ok {
		return fallback, nil
	}
	deposit, err := depositState.StakeCredentialDeposit(cred)
	if err != nil {
		return 0, err
	}
	if deposit == nil {
		return fallback, nil
	}
	return *deposit, nil
}

// EpochState maps a slot to the epoch containing it. Rules that need an epoch
// require this capability and fail closed when it is unavailable. The Shelley
// POOL rule's retirement bound
// (StakePoolRetirementWrongEpochPOOL) is expressed relative to the current
// epoch, which the (transaction, slot, state, params) validation contract does
// not otherwise carry.
type EpochState interface {
	// EpochForSlot returns the epoch number containing the given slot.
	EpochForSlot(slot uint64) (uint64, error)
}

// ClassicProtocolParameterUpdateWindowState supplies the Shelley-family PPUP
// voting boundary for a slot. SlotOfNoReturn is the first slot at which
// proposals target the following epoch rather than the current one.
type ClassicProtocolParameterUpdateWindowState interface {
	ProtocolParameterUpdateWindow(
		slot uint64,
	) (currentEpoch, slotOfNoReturn uint64, err error)
}

// PoolState defines the interface for querying the current pool state
type PoolState interface {
	// PoolCurrentState returns the latest active registration certificate for the given pool key hash.
	// It also returns the epoch of a pending retirement certificate, if one exists.
	// If the pool is not registered, the registration certificate will be nil.
	//
	// The returned retirement epoch must be pending relative to the returned
	// registration. A retirement that a later registration superseded is no
	// longer pending and must be reported as nil, not as the pool's most
	// recent retirement.
	//
	// This method is the authority for whether a pool is registered: every
	// validation rule that needs it calls PoolRegistered, which reads the
	// pair together. A pool must be returned with a registration whenever it
	// is in the ledger's current stake-pool map. Once POOLREAP has removed a
	// pool, an implementation may return nil or the pool's last registration
	// with the retirement epoch that removed it; PoolRegistered treats a
	// retirement epoch the current epoch has reached as not registered.
	//
	// An implementation that returned the latest retirement unconditionally
	// would make a re-registered pool look reaped once that epoch passed: it
	// would refuse delegations to the pool and charge a second pool deposit
	// on every parameter update, rejecting a canonical block.
	PoolCurrentState(PoolKeyHash) (*PoolRegistrationCertificate, *uint64, error)
	// IsPoolRegistered reports whether the pool is in the ledger's current
	// stake-pool map. It must agree with PoolRegistered over
	// PoolCurrentState at the current slot; in particular it must be false
	// for a pool whose retirement epoch has been reached. gOuroboros'
	// validation rules do not rely on it alone, because an implementation
	// that derives it from a stale PoolCurrentState answer would report a
	// reaped pool as registered.
	IsPoolRegistered(PoolKeyHash) bool
	// IsVrfKeyInUse checks if a VRF key hash is registered by another pool.
	// Returns (inUse, owningPoolId, error). Used for PV11+ VRF uniqueness validation.
	IsVrfKeyInUse(vrfKeyHash Blake2b256) (bool, PoolKeyHash, error)
}

// FuturePoolParametersState exposes the VRF-key index retained for pool
// parameter updates that take effect at the next epoch boundary.
type FuturePoolParametersState interface {
	IsFutureVrfKeyInUse(vrfKeyHash Blake2b256) (bool, PoolKeyHash, error)
}

// RewardState defines the interface for reward calculation and querying
type RewardState interface {
	// CalculateRewards calculates rewards for the given epoch based on stake snapshot
	CalculateRewards(
		pots AdaPots,
		snapshot RewardSnapshot,
		params RewardParameters,
	) (*RewardCalculationResult, error)

	// GetAdaPots returns the current ADA pots
	GetAdaPots() AdaPots

	// UpdateAdaPots updates the ADA pots (typically called after reward calculation)
	UpdateAdaPots(pots AdaPots) error

	// GetRewardSnapshot returns the stake snapshot for reward calculation
	GetRewardSnapshot(epoch uint64) (RewardSnapshot, error)

	// IsRewardAccountRegistered checks if a reward account (by stake credential) is registered.
	// Returns true if the stake credential has an active registration, meaning the reward
	// account exists and can receive rewards or be withdrawn from.
	// This is typically equivalent to IsStakeCredentialRegistered but exists on RewardState
	// to allow checking registration without requiring full CertState access.
	IsRewardAccountRegistered(Credential) bool

	// RewardAccountBalance returns the current reward balance for a stake credential.
	//
	// Return value semantics:
	//   - nil, nil: The reward account is not registered (credential never registered or
	//     has been deregistered). Callers should use IsRewardAccountRegistered to
	//     distinguish this from an error condition if needed.
	//   - *uint64 (including 0), nil: The reward account is registered. The pointed-to
	//     value is the current balance, which may be zero if no rewards have accrued
	//     or if all rewards have been withdrawn.
	//   - nil, error: An error occurred while querying the balance.
	//
	// Callers needing to distinguish "unregistered" from "registered with zero balance"
	// should check for nil before examining the value.
	RewardAccountBalance(Credential) (*uint64, error)
}

// AccountAsset identifies one native asset entry in a CIP-0159 Phase 2
// account whitelist/balance map.
type AccountAsset struct {
	PolicyId  Blake2b224
	AssetName string
}

// AccountWhitelistState is CIP-0159 Phase 2's optional ledger-state
// capability reporting a registered account's native-asset whitelist and
// current per-asset balances, keyed by policy ID and asset name. An asset
// absent from the returned map is not whitelisted for that account: direct
// depositing or withdrawing it must fail Phase 1 validation, and a
// stake_credential_adjust_whitelist certificate is required to initialize
// its balance at zero before it can be deposited into or withdrawn from.
//
// NOTE: CIP-0159 Phase 2 has no reference ledger implementation yet
// (https://github.com/blinklabs-io/gouroboros/issues/2669). Unlike
// RewardAccountBalance, this capability is not folded through
// BlockLedgerState: an implementation only sees the whitelist as of the
// state ls was constructed from, not as adjusted by an earlier transaction
// in the same block. Validation within one (possibly nested) transaction
// still threads its own sub-transactions' effects in ledger order.
type AccountWhitelistState interface {
	AccountAssetBalances(cred Credential) (map[AccountAsset]uint64, error)
}

// AccountWhitelistStateFor returns ls's AccountWhitelistState, or false when
// the provider does not implement it.
func AccountWhitelistStateFor(ls LedgerState) (AccountWhitelistState, bool) {
	state, ok := UnwrapLedgerState(ls).(AccountWhitelistState)
	return state, ok
}

// LedgerState defines the interface for querying the ledger
type LedgerState interface {
	UtxoState
	CertState
	SlotState
	PoolState
	RewardState
	GovState
	NetworkId() uint

	// Plutus cost models
	CostModels() map[PlutusLanguage]CostModel
}

// TipState defines the interface for querying the current tip
type TipState interface {
	Tip() (pcommon.Tip, error)
}

// DijkstraLeiosCertificateContext is the ledger state needed to verify a
// Dijkstra block's Leios certificate. Committee seats are ordered by their
// signer-bitfield index. A nil key represents a keyless seat. KeyAge is
// required: verification refuses a context whose KeyAge is unset.
type DijkstraLeiosCertificateContext struct {
	AnnouncingBlockHash Blake2b256
	TotalActiveStake    uint64
	Committee           []DijkstraLeiosCommitteeMember
	KeyAge              DijkstraLeiosKeyAgeContext
}

// DijkstraLeiosCommitteeMember is one ordered Leios committee seat.
// KeyRegisteredIn is the epoch in which Key was registered; a key is honoured
// only for a bounded number of epochs after it (see
// DijkstraLeiosKeyAgeContext).
type DijkstraLeiosCommitteeMember struct {
	Stake           uint64
	Key             *LeiosKey
	KeyRegisteredIn uint64
}

// DijkstraLeiosKeyAgeContext is what deciding whether a committee seat's
// voting key is still honoured needs. A key registered in epoch r is honoured
// while Epoch < r + maxKeyAge, where maxKeyAge is
// ceil(MaxKESEvolutions * SlotsPerKESPeriod / MarkEpochLength) + 2 epochs
// (cardano-ledger Cardano.Ledger.Dijkstra.Rules.Snap.kesMaxKeyAgeEpochs); a
// seat whose key is not honoured is keyless.
type DijkstraLeiosKeyAgeContext struct {
	// Epoch is the epoch whose committee verifies the certificate: the
	// certifying block's epoch.
	Epoch uint64
	// MarkEpochLength is the length, in slots, of the epoch in which the
	// committee's stake snapshot was taken, the epoch before Epoch.
	MarkEpochLength uint64
	// MaxKESEvolutions and SlotsPerKESPeriod are the Shelley genesis
	// maxKESEvolutions and slotsPerKESPeriod.
	MaxKESEvolutions  uint64
	SlotsPerKESPeriod uint64
}

// DijkstraLeiosCertificateState is an optional capability required when a
// Dijkstra block carries a Leios certificate. Implementations resolve the
// announcing ranking block, epoch stake snapshot, and ordered committee for
// the supplied header. Returned keys must be from the snapshot's registered
// pool parameters, each with its registration epoch; verification checks
// each key's proof of possession and age. DijkstraLeiosKeyAgeContext returns
// the inputs to the age check for the supplied header.
type DijkstraLeiosCertificateState interface {
	DijkstraLeiosCertificateContext(
		header BlockHeader,
	) (DijkstraLeiosCertificateContext, error)
	DijkstraLeiosKeyAgeContext(
		header BlockHeader,
	) (DijkstraLeiosKeyAgeContext, error)
}

// DijkstraLeiosHeaderContext is the chain state needed to check a Dijkstra
// header that sets its Leios certificate flag.
type DijkstraLeiosHeaderContext struct {
	// Predecessor is the header immediately preceding the checked header on
	// its chain, whose hash is the checked header's PrevHash, or nil when the
	// checked header follows the chain origin.
	Predecessor BlockHeader
	// SlotLength is the slot length in force at the checked header's slot.
	SlotLength time.Duration
}

// DijkstraLeiosHeaderState is an optional capability required when a Dijkstra
// header sets its Leios certificate flag. Implementations resolve the header's
// immediate predecessor and the slot length at the header's slot.
type DijkstraLeiosHeaderState interface {
	DijkstraLeiosHeaderContext(
		header BlockHeader,
	) (DijkstraLeiosHeaderContext, error)
}

// SlotState defines the interface for querying slots
type SlotState interface {
	SlotToTime(uint64) (time.Time, error)
	TimeToSlot(time.Time) (uint64, error)
}

// Constitution is the current enacted constitution. ScriptHash is the
// optional guardrails script hash: nil means that the constitution has no
// guardrails script.
type Constitution struct {
	Anchor     GovAnchor
	ScriptHash []byte
}

// Minimal placeholder types used by the extended interface. These are
// intentionally lightweight so tests and era packages can compile while we
// wire real parsing.
type (
	PlutusLanguage uint8
	CostModel      struct{}
)

// Governance-related types required by the extended LedgerState.
type CommitteeMember struct {
	ColdKey     Blake2b224
	HotKey      *Blake2b224 // nil if not authorized
	ExpiryEpoch uint64
	Resigned    bool
}

// CommitteeCredentialState is the optional authoritative committee-state
// capability used by Conway certificate and voter validation. Credentials are
// passed with their key/script tag intact so providers cannot alias identities
// that share the same hash.
//
// CommitteeStateAvailable distinguishes an authoritative empty committee from
// a provider that cannot answer committee queries for the validation snapshot.
// Validation fails closed when this capability is absent or reports false.
type CommitteeCredentialState interface {
	CommitteeStateAvailable() (bool, error)
	CommitteeCredentialMember(Credential) (*CommitteeMember, error)
	CommitteeHotCredentialMember(Credential) (*CommitteeMember, error)
}

// CommitteeVotingState is the optional exact-identity capability used to
// validate elected committee voters. It distinguishes enacted committee
// credentials from members that appear only in pending UpdateCommittee
// proposals, and preserves the credential tags on both hot and cold keys.
type CommitteeVotingState interface {
	// CommitteeHotCredentialColdCredentials returns only cold credentials
	// currently authorized by this exact tagged key or script hot credential
	// in the validation snapshot. Implementations must preserve the credential
	// tag; the same hash under a key and script credential is a different hot
	// credential. This lookup does not filter cold credentials by enacted
	// membership or expiry. Callers combine it with CommitteeCredentialIsElected
	// to apply the reference view. Pending committee proposals do not make a
	// credential elected.
	CommitteeHotCredentialColdCredentials(Credential) ([]Credential, error)
	// CommitteeCredentialIsElected reports whether this cold credential is a
	// member of the enacted committee at the validation snapshot. Expired
	// enacted members still count; members present only in pending
	// UpdateCommittee proposals do not. A snapshot without an enacted committee
	// has no elected members. Resigned members have no active hot authorization
	// and therefore must not be returned by CommitteeHotCredentialColdCredentials.
	CommitteeCredentialIsElected(Credential) (bool, error)
}

// CommitteeHotCredentialMembers is an optional capability that resolves
// every committee authorization -- seated or not, elected or not -- for an
// exact hot credential. Reference: cardano-ledger-core's
// authorizedHotCommitteeCredentials folds every csCommitteeCreds entry into
// a Set of hot credentials, because (per that function's own doc comment)
// "there is no unique mapping from Hot to Cold credential"; GOVCERT's
// per-cold-credential certificate handlers do not prevent two cold
// credentials from authorizing the same hot credential at once. A
// known-voter check must therefore accept a hot credential whenever *any*
// entry currently authorizes it, which the single-valued
// CommitteeHotCredentialMember cannot express once more than one cold
// credential shares a hot credential: it returns one witness, and callers
// have no way to ask for another when that witness turns out unusable.
//
// The hot credential is matched with its key/script tag intact.
// Implementations must omit a resigned cold credential's entry, and must
// not otherwise filter by seated, elected, or expiry status -- an
// authorized-but-unseated cold credential (for example, one named only in a
// pending UpdateCommittee proposal) is still a known voter at every
// protocol version; CommitteeVotingState applies the elected-only view
// separately, from protocol version 11.
//
// This capability is optional and additive. It is separate from
// CommitteeVotingState so that adopting the protocol-version-11 elected-voter
// capability does not by itself change which committee votes the known-voter
// rule accepts at earlier protocol versions. A provider that implements
// only CommitteeCredentialState continues to resolve a shared hot credential
// to one witness, which the known-voter rule cannot replace when this
// transaction's own certificates moved that witness away from the hot
// credential.
type CommitteeHotCredentialMembers interface {
	CommitteeHotCredentialMembers(Credential) ([]*CommitteeMember, error)
}

// DRepRegistration is the ledger state held for a registered DRep.
type DRepRegistration struct {
	// Credential identifies the DRep by its full credential, credential
	// type included. The reference ledger keys DRep state by Credential
	// (Cardano.Ledger.Conway.Governance vsDReps), so the same 28 hash
	// bytes under a key-hash and a script-hash credential are two
	// distinct DReps; a hash alone does not identify one.
	Credential Credential
	Anchor     *GovAnchor
	// Deposit is the deposit recorded against this DRep's registration.
	// It is a pointer for the same reason StakeCredentialDeposit returns
	// one: nil is the absence of a recorded deposit, distinct from a
	// recorded zero. The reference ledger's DRepState carries a
	// non-optional drepDeposit, so a ledger state that reports a
	// registration without one is internally inconsistent, and refund
	// validation fails closed on nil rather than reading it as zero.
	Deposit *uint64
}

// DRepDelegationState is the optional ledger-state capability used to query
// governance vote delegations. Ledger states used to validate PV10 or PV11
// key-hash reward withdrawals must implement this interface.
type DRepDelegationState interface {
	DRepDelegation(Credential) (*Drep, error)
}

// GenesisDelegationState is the optional ledger-state capability used to
// authorize move-instantaneous-rewards certificates. MIR certificates carry no
// field-level author, so Shelley through Babbage authorize them with signatures
// from a quorum of the currently delegated genesis keys. Ledger states used to
// validate those eras must implement this interface.
type GenesisDelegationState interface {
	// GenesisDelegateKeyHashes returns the currently delegated signing-key
	// hashes at slot.
	GenesisDelegateKeyHashes(slot uint64) ([]Blake2b224, error)
	// GenesisDelegateForGenesisKey returns the currently delegated signing key
	// for a genesis key at slot, or false if the key is not in the delegation
	// map.
	GenesisDelegateForGenesisKey(
		genesisKeyHash Blake2b224,
		slot uint64,
	) (Blake2b224, bool, error)
	// GenesisUpdateQuorum returns the number of distinct genesis delegate
	// signatures required to authorize an MIR certificate.
	GenesisUpdateQuorum() (uint, error)
}

// GenesisDelegation is one genesis-key delegation: the delegate signing-key
// hash and VRF key hash a genesis key delegates to.
type GenesisDelegation struct {
	GenesisKeyHash  Blake2b224
	DelegateKeyHash Blake2b224
	VrfKeyHash      Blake2b256
}

// GenesisDelegationRegistryState is the optional ledger-state capability that
// reports the genesis delegations the DELEG rule checks a genesis key
// delegation certificate against (GenesisKeyNotInMappingDELEG,
// DuplicateGenesisDelegateDELEG and DuplicateGenesisVRFDELEG). Ledger states
// used to validate Shelley through Babbage must implement this interface;
// without it, a transaction carrying such a certificate is rejected as
// undecidable.
type GenesisDelegationRegistryState interface {
	// CurrentGenesisDelegations returns the genesis delegation map in force
	// at slot, one entry per genesis key.
	CurrentGenesisDelegations(slot uint64) ([]GenesisDelegation, error)
	// FutureGenesisDelegations returns the delegations scheduled by earlier
	// certificates that are not yet in force at slot. A genesis key may have
	// several.
	FutureGenesisDelegations(slot uint64) ([]GenesisDelegation, error)
}

// PendingInstantaneousRewardsState is the optional ledger-state capability that
// reports the instantaneous rewards accumulated by move instantaneous rewards
// certificates earlier in the current epoch. The DELEG rule bounds a new
// certificate by them (MIRProducesNegativeUpdate). Without it, a negative
// delta the block's own earlier certificates do not cover is rejected as
// undecidable.
type PendingInstantaneousRewardsState interface {
	// PendingInstantaneousRewards returns the delta pending for cred in the
	// pot named by source (0 reserves, 1 treasury), or nil when none is.
	PendingInstantaneousRewards(source uint, cred Credential) (*big.Int, error)
}

// StabilityWindowState is the optional ledger-state capability that locates
// the epoch boundary and the stability window. The DELEG rule rejects a move
// instantaneous rewards certificate in the last stability window of an epoch
// (MIRCertificateTooLateinEpochDELEG). Ledger states used to validate
// Shelley through Babbage must implement this interface; without it, a
// transaction carrying such a certificate is rejected as undecidable.
type StabilityWindowState interface {
	// NextEpochFirstSlot returns the first slot of the epoch that follows the
	// epoch containing slot.
	NextEpochFirstSlot(slot uint64) (uint64, error)
	// StabilityWindow returns the stability window in slots.
	StabilityWindow() (uint64, error)
}

// InstantaneousRewardsTotalsState is the optional ledger-state capability that
// reports the move instantaneous rewards accumulated earlier in the current
// epoch, as totals over the whole pot. The DELEG rule bounds a new certificate
// by the pot net of them (InsufficientForInstantaneousRewardsDELEG and
// InsufficientForTransferDELEG); the pot itself comes from
// RewardState.GetAdaPots. Ledger states used to validate Shelley through
// Babbage must implement this interface; without it, a transaction carrying
// such a certificate is rejected as undecidable.
//
// The pot named by source is 0 for reserves and 1 for treasury.
type InstantaneousRewardsTotalsState interface {
	// InstantaneousRewardsTotal returns the sum of the instantaneous rewards
	// pending for stake credentials in the pot (the sum of iRReserves or
	// iRTreasury).
	InstantaneousRewardsTotal(source uint) (*big.Int, error)
	// InstantaneousPotTransfer returns the net pot-to-pot transfer pending
	// into the pot (deltaReserves or deltaTreasury): positive for funds moved
	// in from the opposite pot, negative for funds moved out.
	InstantaneousPotTransfer(source uint) (*big.Int, error)
}

type PoolDelegation struct {
	Pool Blake2b224
}

// GovActionState holds the state of a governance proposal
type GovActionState struct {
	ActionId   GovActionId
	ActionType GovActionType
	// ExpirySlot is the last slot in which a vote on the action is still
	// accepted: the final slot of the epoch named by the action's
	// gasExpiresAfter (proposal epoch plus govActionLifetime). The reference
	// refuses a vote once the current epoch is past gasExpiresAfter, so the
	// first slot of that epoch would refuse votes a whole epoch early. Zero
	// means unknown, and votes on the action then fail closed.
	ExpirySlot uint64
	// Action is the governance action itself, as proposed. Rules that need
	// proposal contents fail closed when it is nil.
	Action GovAction
	// Add more fields as needed for validation
}

// GovPurposeRoots holds the current root of each governance-action purpose
// chain: the most recently enacted action of that purpose, or nil when
// nothing of that purpose has been enacted yet. It mirrors the GovRelation
// record reachable through pRootsL/toPrevGovActionIds in cardano-ledger's
// Cardano.Ledger.Conway.Governance.Proposals.
type GovPurposeRoots struct {
	PParamUpdate *GovActionId
	HardFork     *GovActionId
	Committee    *GovActionId
	Constitution *GovActionId
}

// GovPurposeRootsState exposes the current root of each governance-action
// purpose chain. The Conway ancestry rule requires this capability whenever a
// transaction proposes an action that belongs to a purpose chain.
type GovPurposeRootsState interface {
	GovPurposeRoots() (*GovPurposeRoots, error)
}

// GovState defines the interface for querying governance state
type GovState interface {
	// Committee queries
	// CommitteeMember resolves a cold credential against both the current
	// committee and every pending UpdateCommittee proposal. It returns nil only
	// when the credential is neither a current nor a potential future member.
	CommitteeMember(coldKey Blake2b224) (*CommitteeMember, error)
	// CommitteeMembers returns the current committee members.
	CommitteeMembers() ([]CommitteeMember, error)

	// DRep queries
	// DRepRegistration returns the registration held for the given DRep
	// credential, or nil when that credential is not a registered DRep.
	// The credential carries its type: a key-hash and a script-hash DRep
	// sharing the same hash are distinct registrations.
	// Callers migrating from the hash-only API must provide the matching
	// CredentialType in Credential.CredType.
	DRepRegistration(credential Credential) (*DRepRegistration, error)
	DRepRegistrations() ([]DRepRegistration, error)

	// Constitution
	Constitution() (*Constitution, error)

	// Treasury value
	TreasuryValue() (uint64, error)

	// GovActionById returns a governance action that is still in the
	// proposals set, or nil when there is none. An action RATIFY has
	// classified as expired stays until EPOCH removes it. An action that was
	// enacted, or removed with its rivals or an expired ancestor, must not be
	// returned. That includes the current root of each purpose: the rules
	// read roots from GovPurposeRootsState, and a vote naming an action this
	// method returns is accepted, while the reference refuses a vote on an
	// enacted action as GovActionsDoNotExist.
	GovActionById(GovActionId) (*GovActionState, error)
	// GovActionExists reports whether GovActionById would return an action.
	GovActionExists(GovActionId) bool
}
