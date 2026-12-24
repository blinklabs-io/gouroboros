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

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/ed25519strict"
	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
	"github.com/blinklabs-io/gouroboros/kes"
	"golang.org/x/crypto/blake2b"
)

// PoolKeyHashSize is the byte width of a Cardano pool ID: Blake2b-224 of the
// pool's cold verification key.
const PoolKeyHashSize = 28

// MinMessageBodySize and MaxMessageBodySize bound a DMQ message body, in
// bytes: CIP-0137 messageBody = bstr .size (90..2000).
const (
	MinMessageBodySize = 90
	MaxMessageBodySize = 2000
)

// DefaultMinSigDelay is dmq-node's minimum delay between two messages from
// one pool (DMQ.Policy.minSigDelay).
const DefaultMinSigDelay = 60 * time.Second

// DefaultMaxKESEvolutions is the Cardano mainnet maxKESEvolutions genesis value.
const DefaultMaxKESEvolutions uint64 = 62

// PoolKeyHash identifies a Cardano stake pool: Blake2b-224 of its cold
// verification key. This is a true alias for [PoolKeyHashSize]byte (not a
// defined type), so it accepts ledger/common.PoolKeyHash values (and any
// other [28]byte-shaped pool ID) directly, with no conversion required —
// this package cannot import ledger/common without an import cycle
// (ledger -> ledger/common -> protocol/common).
type PoolKeyHash = [PoolKeyHashSize]byte

// StakeAuthority reports a pool's active stake for CIP-0137 message
// authorization. A message's issuing pool must hold stake in the current
// distribution for MessageAuthenticator to accept it.
//
// A pool absent from the current stake distribution snapshot should return
// (0, nil), not an error. Implementations typically adapt a node's live
// ledger state (e.g. ledger.LedgerView.GetPoolStake against the Praos-active
// epoch) to this interface.
type StakeAuthority interface {
	PoolActiveStake(poolKeyHash PoolKeyHash) (uint64, error)
}

// Sentinel errors returned by MessageAuthenticator. Wrap with errors.Is
// rather than matching message text.
var (
	// ErrAuthenticatorMisconfigured is returned by NewMessageAuthenticator
	// when a required config field is missing.
	ErrAuthenticatorMisconfigured = errors.New(
		"protocol/common: message authenticator missing required configuration",
	)
	// ErrPoolNotInStakeDistribution is returned when the issuing pool holds
	// no stake in the current distribution.
	ErrPoolNotInStakeDistribution = errors.New(
		"protocol/common: issuing pool holds no stake in the current distribution",
	)
	// ErrMessageBodySize is returned when a message body is outside
	// [MinMessageBodySize, MaxMessageBodySize].
	ErrMessageBodySize = errors.New(
		"protocol/common: message body size out of range",
	)
	// ErrMessageTooFrequent is returned when a message's expiry lies less
	// than the minimum delay from the expiry of another message accepted
	// from the same pool (dmq-node's SigTooFrequent).
	ErrMessageTooFrequent = errors.New(
		"protocol/common: message expiry too close to the pool's other messages",
	)
	// ErrOpCertCounterRegressed is returned when a message's operational
	// certificate counter is below the highest counter seen from the same
	// pool (dmq-node's InvalidOCertCounter). Like ErrMessageTooFrequent it
	// is not evidence of a misbehaving peer.
	ErrOpCertCounterRegressed = errors.New(
		"protocol/common: opcert number went backwards",
	)
	// ErrStakeDistributionUnavailable wraps a StakeAuthority error: the
	// node cannot tell yet whether the issuing pool holds stake.
	ErrStakeDistributionUnavailable = errors.New(
		"protocol/common: stake distribution unavailable",
	)
	// ErrKESPeriodOverflow reported a claimed KES period too large to convert
	// to a slot.
	//
	// Deprecated: verification checks the claimed KES period against the
	// operational certificate's window and never converts it to a slot, so
	// this error is no longer returned.
	ErrKESPeriodOverflow = errors.New(
		"protocol/common: message KES period would overflow when converted to a slot",
	)
)

// MessageAuthenticator handles DMQ message authentication verification per
// CIP-0137. It verifies message-ID integrity, pool-ID derivation and
// stake-distribution authorization, the operational certificate's cold-key
// signature, the KES signature over the message payload, and
// operational-certificate issue-number monotonicity (replay protection).
type MessageAuthenticator struct {
	logger *slog.Logger

	// When true, all authentication checks are skipped. Intended for testing or
	// environments that explicitly opt out; use NewNoOpAuthenticator to create.
	disableValidation bool

	// stakeAuthority backs pool authorization. Immutable after construction,
	// so it needs no lock.
	stakeAuthority StakeAuthority

	// mu guards kesOpCertCache, expiries, acceptedIDs and lastPrune, and
	// makes a commit's re-check of a batch and its recording atomic.
	mu sync.Mutex

	// KES period tracking from opcerts, keyed by pool ID. Entries are added
	// only by a commit, for messages that passed stake authorization and both
	// signature checks, so a pool ID is recorded only once its holder has
	// proved active stake and possession of the matching cold and KES keys. The key space is the stake distribution
	// -- a few thousand 36-byte entries on mainnet -- not anything a remote
	// peer can choose, so the map needs no size bound.
	//
	// There is deliberately no automatic eviction. Dropping an entry
	// restores the pool to "never seen" and lets a stale operational
	// certificate be replayed, so a TTL or LRU policy would trade replay
	// protection away for memory that is already bounded.
	kesOpCertCache map[PoolKeyHash]uint64

	// expiries and acceptedIDs back the per-pool spacing limit. expiries
	// holds the expiry of each message accepted from a pool, which later
	// messages of the pool must differ from by at least minSigDelay;
	// acceptedIDs the IDs of accepted, unexpired messages,
	// which verify again without the spacing or the opcert counter check, as
	// dmq-node never re-validates a message already in its mempool. Both are
	// written only once every check has passed, so their keys are staked
	// pools and the messages those pools signed: at most one per pool per
	// minSigDelay of expiry. An expiry is forgotten minSigDelay after it
	// passes, as dmq-node's SigSpacing does.
	expiries    map[PoolKeyHash][]uint32
	acceptedIDs map[string]uint32
	lastPrune   time.Time
	minSigDelay time.Duration
	now         func() time.Time

	// parent and batchAccepted are set only on PrepareMessages' private
	// authenticator: spacing lookups fall through to parent, and the
	// batch's acceptances wait in batchAccepted until commit.
	parent        *MessageAuthenticator
	batchAccepted []rateRecord

	// Maximum evolution distance allowed from an operational certificate.
	maxKESEvolutions uint64
}

// rateRecord is one accepted message, as the spacing limit records it: at is
// the time the batch was verified, which dates the pruning only.
type rateRecord struct {
	pool      PoolKeyHash
	id        string
	expiresAt uint32
	at        time.Time
}

// MessageAuthenticatorConfig configures a MessageAuthenticator.
type MessageAuthenticatorConfig struct {
	// StakeAuthority backs the pool-authorization check. Required; a nil
	// StakeAuthority is a configuration error rather than a silent skip of
	// the check.
	StakeAuthority StakeAuthority
	// CurrentSlot is not used. A message's KES signature is checked at the
	// period the message claims, inside its operational certificate's window,
	// and the node's own slot plays no part, as in dmq-node.
	//
	// Deprecated: ignored; leave it nil.
	CurrentSlot func() (uint64, error)
	// PoolOpCertIssueNumber is not used. A message's operational-certificate
	// counter is compared only with the counters seen in earlier messages from
	// the same pool, as dmq-node does; comparing it with the chain's counter
	// would refuse messages dmq-node accepts and relays.
	//
	// Deprecated: ignored; leave it nil.
	PoolOpCertIssueNumber func(PoolKeyHash) (uint64, bool, error)
	// SlotsPerKESPeriod is not used: no slot is converted to a KES period.
	//
	// Deprecated: ignored; leave it zero.
	SlotsPerKESPeriod uint64
	// MaxKESEvolutions is the Shelley genesis maxKESEvolutions parameter.
	// Defaults to 62 (Cardano mainnet) when zero.
	MaxKESEvolutions uint64
	// MinSigDelay is the least gap between the expiries of two messages
	// accepted from one pool, whatever the times they arrive. Defaults to
	// DefaultMinSigDelay when zero; a negative value turns the limit off, as
	// a vcMinSigDelay of zero does in dmq-node.
	MinSigDelay time.Duration
	// Now returns the current time, read once per verification call.
	// Defaults to time.Now.
	Now func() time.Time
	// Logger, when nil, defaults to slog.Default().
	Logger *slog.Logger
}

// NewMessageAuthenticator constructs a MessageAuthenticator. It returns
// ErrAuthenticatorMisconfigured when StakeAuthority is nil.
func NewMessageAuthenticator(
	cfg MessageAuthenticatorConfig,
) (*MessageAuthenticator, error) {
	if cfg.StakeAuthority == nil {
		return nil, fmt.Errorf(
			"%w: StakeAuthority is required",
			ErrAuthenticatorMisconfigured,
		)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	maxKESEvolutions := cfg.MaxKESEvolutions
	if maxKESEvolutions == 0 {
		maxKESEvolutions = DefaultMaxKESEvolutions
	}
	minSigDelay := cfg.MinSigDelay
	switch {
	case minSigDelay == 0:
		minSigDelay = DefaultMinSigDelay
	case minSigDelay < 0:
		minSigDelay = 0
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &MessageAuthenticator{
		expiries:         make(map[PoolKeyHash][]uint32),
		acceptedIDs:      make(map[string]uint32),
		minSigDelay:      minSigDelay,
		now:              now,
		logger:           logger,
		stakeAuthority:   cfg.StakeAuthority,
		kesOpCertCache:   make(map[PoolKeyHash]uint64),
		maxKESEvolutions: maxKESEvolutions,
	}, nil
}

// NewNoOpAuthenticator returns an authenticator that performs no validation.
// Suitable for testing or trusted environments where authentication is
// intentionally disabled. Unlike NewMessageAuthenticator, it needs no
// StakeAuthority since no check ever runs.
func NewNoOpAuthenticator(logger *slog.Logger) *MessageAuthenticator {
	if logger == nil {
		logger = slog.Default()
	}
	return &MessageAuthenticator{
		logger:            logger,
		kesOpCertCache:    make(map[PoolKeyHash]uint64),
		maxKESEvolutions:  DefaultMaxKESEvolutions,
		disableValidation: true,
	}
}

// VerifyMessage performs complete message authentication as per CIP-0137.
// It verifies: message ID, pool-ID derivation and stake-distribution
// authorization, operational certificate, KES signature, and KES period
// rotation, then spacing of the message's expiry from the pool's other
// messages. Returns error if verification fails (which is a protocol
// violation and should result in peer disconnection).
func (m *MessageAuthenticator) VerifyMessage(msg *DmqMessage) error {
	if m.disableValidation {
		return nil
	}
	if msg == nil {
		return errors.New("message is nil")
	}
	// Prepare and commit, so that the counter and the spacing are
	// recorded together or not at all.
	return m.VerifyMessages([]DmqMessage{*msg})
}

// PrepareMessages verifies a batch and returns a function that atomically
// commits its observations. Verification does not mutate the authenticator
// until the returned function succeeds. One failing message fails the batch.
func (m *MessageAuthenticator) PrepareMessages(
	messages []DmqMessage,
) (func() error, error) {
	return m.prepareAll(messages, true)
}

// PrepareAdmitted verifies a batch another node has already admitted, such
// as a local node's notifications, as PrepareMessages does but without the
// per-pool expiry spacing: the admitting node applied it when it accepted
// each message, and may have accepted a message since expired from its
// state, so messages of one pool whose expiries lie closer than the minimum
// delay may arrive together. Nothing is recorded for the spacing.
func (m *MessageAuthenticator) PrepareAdmitted(
	messages []DmqMessage,
) (func() error, error) {
	return m.prepareAll(messages, false)
}

// PrepareEach verifies each message of a batch on its own: errs[i] is
// message i's verdict, and a refused message leaves the state the later ones
// are checked against unchanged. The returned function re-checks each
// accepted message against the state at commit, records the ones that still
// pass, and returns their verdicts: commitErrs[i] is non-nil for a message
// accepted when prepared but refused at commit, such as one whose pool had
// another message accepted meanwhile. A refusal at commit refuses only that
// message.
func (m *MessageAuthenticator) PrepareEach(
	messages []DmqMessage,
) (errs []error, commit func() (commitErrs []error)) {
	errs, judge := m.prepare(messages, false, true)
	return errs, func() []error { return judge(false) }
}

// PrepareEachUnpaced judges a batch as PrepareEach does but without the
// per-pool rate limit, for a peer that sends a pool's messages without
// pacing. Nothing is recorded for the rate limit.
func (m *MessageAuthenticator) PrepareEachUnpaced(
	messages []DmqMessage,
) (errs []error, commit func() (commitErrs []error)) {
	errs, judge := m.prepare(messages, false, false)
	return errs, func() []error { return judge(false) }
}

func (m *MessageAuthenticator) prepareAll(
	messages []DmqMessage,
	rateLimit bool,
) (func() error, error) {
	errs, judge := m.prepare(messages, true, rateLimit)
	for i, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("message %d authentication failed: %w", i, err)
		}
	}
	return func() error {
		for _, err := range judge(true) {
			if err != nil {
				return err
			}
		}
		return nil
	}, nil
}

// preparedMessage is what commit re-checks for one message that passed
// verification: its pool's counter and, unless it was already held or the
// rate limit is off, its rate-limit record.
type preparedMessage struct {
	index int
	pool  PoolKeyHash
	id    string
	issue uint64
	rate  *rateRecord
}

// prepare verifies messages against a private copy of the state and returns
// each message's verdict and a commit function. commit(atomic) re-checks
// every message that passed, in order, against the state at commit and the
// earlier messages of the batch, and returns a verdict per message. With
// atomic set, one refusal records nothing; otherwise the messages that pass
// are recorded and the rest are not.
func (m *MessageAuthenticator) prepare(
	messages []DmqMessage,
	stopOnError bool,
	rateLimit bool,
) ([]error, func(atomic bool) []error) {
	errs := make([]error, len(messages))
	noCommit := func(bool) []error { return make([]error, len(messages)) }
	if m.disableValidation || len(messages) == 0 {
		return errs, noCommit
	}
	m.mu.Lock()
	cacheSnapshot := make(map[PoolKeyHash]uint64, len(m.kesOpCertCache))
	for poolID, issueNumber := range m.kesOpCertCache {
		cacheSnapshot[poolID] = issueNumber
	}
	m.mu.Unlock()
	batchNow := m.now()
	minSigDelay := m.minSigDelay
	if !rateLimit {
		minSigDelay = 0
	}
	batchAuthenticator := &MessageAuthenticator{
		parent:           m,
		minSigDelay:      minSigDelay,
		now:              func() time.Time { return batchNow },
		logger:           m.logger,
		stakeAuthority:   m.stakeAuthority,
		kesOpCertCache:   cacheSnapshot,
		maxKESEvolutions: m.maxKESEvolutions,
	}
	// Every message is re-checked at commit against the pool's recorded
	// counter, as if it were validated then; checking only the batch's final
	// counter would let an earlier, lower one through after a concurrent
	// commit recorded a higher one.
	var prepared []preparedMessage
	for i := range messages {
		// Looked up before verifying, which records the message.
		held := batchAuthenticator.holds(&messages[i])
		records := len(batchAuthenticator.batchAccepted)
		if err := batchAuthenticator.verifyMessageInternal(&messages[i]); err != nil {
			errs[i] = err
			if stopOnError {
				return errs, noCommit
			}
			continue
		}
		poolID, err := poolKeyHash(messages[i].ColdVerificationKey)
		if err != nil {
			errs[i] = fmt.Errorf("MessageAuthenticator.prepare: compute pool id: %w", err)
			if stopOnError {
				return errs, noCommit
			}
			continue
		}
		// A held message is a duplicate: commit neither re-checks nor
		// records it.
		if held {
			continue
		}
		p := preparedMessage{
			index: i,
			pool:  poolID,
			id:    string(messages[i].ID()),
			issue: messages[i].OperationalCertificate.IssueNumber,
		}
		if rateLimit && len(batchAuthenticator.batchAccepted) > records {
			r := batchAuthenticator.batchAccepted[records]
			p.rate = &r
		}
		prepared = append(prepared, p)
	}

	return errs, func(atomic bool) []error {
		verdicts := make([]error, len(messages))
		m.mu.Lock()
		defer m.mu.Unlock()
		// The batch's own acceptances so far, over the recorded state.
		issues := make(map[PoolKeyHash]uint64)
		batchExpiries := make(map[PoolKeyHash][]uint32)
		ids := make(map[string]struct{})
		var passed []preparedMessage
		for _, p := range prepared {
			// A message accepted meanwhile by another commit is a
			// duplicate: valid, and already recorded, so it is neither
			// refused nor recorded again. This comes before the counter
			// re-check, which a later message of the pool may since have
			// raised past it.
			if _, held := m.acceptedIDs[p.id]; held {
				p.rate = nil
				passed = append(passed, p)
				continue
			}
			current, exists := issues[p.pool]
			if !exists {
				current, exists = m.kesOpCertCache[p.pool]
			}
			if exists && p.issue < current {
				verdicts[p.index] = fmt.Errorf(
					"%w: previous=%d, current=%d",
					ErrOpCertCounterRegressed,
					current,
					p.issue,
				)
				continue
			}
			rate := p.rate
			if rate != nil {
				if _, heldInBatch := ids[rate.id]; heldInBatch {
					rate = nil
				}
			}
			if rate != nil {
				if other, conflict := m.spacingConflict(
					rate.expiresAt,
					m.expiries[p.pool],
					batchExpiries[p.pool],
				); conflict {
					verdicts[p.index] = m.tooFrequentError(
						rate.expiresAt,
						other,
					)
					continue
				}
				batchExpiries[p.pool] = append(
					batchExpiries[p.pool],
					rate.expiresAt,
				)
				ids[rate.id] = struct{}{}
			}
			if !exists || p.issue > current {
				issues[p.pool] = p.issue
			}
			p.rate = rate
			passed = append(passed, p)
		}
		if atomic && len(passed) < len(prepared) {
			return verdicts
		}
		for _, p := range passed {
			if p.rate != nil {
				m.recordRateLocked(*p.rate)
			}
		}
		for poolID, issueNumber := range issues {
			m.kesOpCertCache[poolID] = issueNumber
		}
		return verdicts
	}
}

// VerifyMessages verifies a batch and commits its authentication state.
func (m *MessageAuthenticator) VerifyMessages(messages []DmqMessage) error {
	commit, err := m.PrepareMessages(messages)
	if err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.VerifyMessages: prepare messages: %w",
			err,
		)
	}
	return commit()
}

// VerifyMessageWithSlot verifies a message as VerifyMessage does. The slot
// is not used.
//
// Deprecated: use VerifyMessage; no check depends on the slot.
func (m *MessageAuthenticator) VerifyMessageWithSlot(
	msg *DmqMessage,
	_ uint64,
) error {
	return m.VerifyMessage(msg)
}

// verifyMessageInternal contains the core verification logic. It runs on a
// batch's private authenticator, so the counter it records goes to the batch's
// snapshot and the rate record to batchAccepted, both until commit.
//
// After the body size, the checks run in dmq-node's order (Validate.hs):
// message ID, the claimed KES period against the opcert's window, the
// pool's stake, the cold and KES signatures, the opcert counter, then the
// spacing of the message's expiry from the pool's other messages. The first
// failure names the error, and a node-to-node receiver drops a message for
// some errors (the pool holds no stake) but disconnects for others (a bad
// signature), so the order decides what happens to a message with both: a
// forged message is refused as invalid, never as too frequent.
func (m *MessageAuthenticator) verifyMessageInternal(msg *DmqMessage) error {
	if m.disableValidation {
		return nil
	}

	if msg == nil {
		return errors.New("message is nil")
	}

	// A decoded message was size-checked already; this covers one built
	// locally, before it is relayed.
	if err := checkMessageBodySize(msg.Payload.MessageBody); err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageInternal: check message body size: %w",
			err,
		)
	}

	poolID, err := poolKeyHash(msg.ColdVerificationKey)
	if err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageInternal: compute pool id: %w",
			err,
		)
	}

	now := m.now()
	held := m.holds(msg)

	// Step 1: Verify deterministic message ID before heavier auth checks.
	if err := m.verifyMessageID(msg); err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageInternal: message ID verification failed: %w",
			err,
		)
	}

	// Step 2: The claimed KES period lies in the opcert's window.
	if err := m.checkClaimedKESPeriod(msg); err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageInternal: KES signature verification failed: %w",
			err,
		)
	}

	// Step 3: Stake authorization, before either signature check.
	stake, err := m.stakeAuthority.PoolActiveStake(poolID)
	if err != nil {
		return fmt.Errorf(
			"%w: look up pool stake: %w",
			ErrStakeDistributionUnavailable,
			err,
		)
	}
	if stake == 0 {
		return ErrPoolNotInStakeDistribution
	}

	// Step 4: Verify operational certificate validity
	if err := m.verifyOperationalCertificate(&msg.OperationalCertificate, msg.ColdVerificationKey); err != nil {
		return fmt.Errorf(
			"operational certificate verification failed: %w",
			err,
		)
	}

	// Step 5: Verify KES signature over message payload.
	if err := m.verifyKESSignature(msg); err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageInternal: KES signature verification failed: %w",
			err,
		)
	}

	// A held message skips the counter and spacing checks: dmq-node drops a
	// message it already holds before validating it, so a pool's later,
	// higher counter or a neighbouring expiry never refuses it.
	if held {
		return nil
	}

	// Step 6: The opcert counter has not gone backwards, then the expiry is
	// spaced from the pool's other messages. Both follow the signature
	// checks, so a forged message never reaches them.
	if err := m.checkKESPeriodRotation(poolID, &msg.OperationalCertificate); err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageInternal: KES period rotation verification failed: %w",
			err,
		)
	}
	if other, conflict := m.poolSpacingConflict(
		poolID,
		msg.Payload.ExpiresAt,
	); conflict {
		return m.tooFrequentError(msg.Payload.ExpiresAt, other)
	}

	// Step 7: Record the counter, which is not updated until every earlier
	// check has passed, so a message that fails one cannot poison replay
	// protection for a later, legitimately higher-numbered certificate from
	// the same pool.
	if err := m.verifyKESPeriodRotation(poolID, &msg.OperationalCertificate); err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageInternal: KES period rotation verification failed: %w",
			err,
		)
	}
	// Held until commit, which re-checks the spacing against the
	// state at that time.
	m.batchAccepted = append(m.batchAccepted, rateRecord{
		pool:      poolID,
		id:        string(msg.ID()),
		expiresAt: msg.Payload.ExpiresAt,
		at:        now,
	})
	return nil
}

// holds reports whether msg is already accepted and unexpired, in this
// batch or by the authenticator.
func (m *MessageAuthenticator) holds(msg *DmqMessage) bool {
	poolID, err := poolKeyHash(msg.ColdVerificationKey)
	if err != nil {
		return false
	}
	id := string(msg.ID())
	for _, r := range m.batchAccepted {
		if r.pool == poolID && r.id == id {
			return true
		}
	}
	owner := m
	if m.parent != nil {
		owner = m.parent
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	_, held := owner.acceptedIDs[id]
	return held
}

// poolSpacingConflict looks for an accepted expiry of pool within the
// minimum delay of expiresAt: this batch's acceptances first, then the
// authenticator's.
func (m *MessageAuthenticator) poolSpacingConflict(
	pool PoolKeyHash,
	expiresAt uint32,
) (uint32, bool) {
	var batch []uint32
	for _, r := range m.batchAccepted {
		if r.pool == pool {
			batch = append(batch, r.expiresAt)
		}
	}
	owner := m
	if m.parent != nil {
		owner = m.parent
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	return m.spacingConflict(expiresAt, batch, owner.expiries[pool])
}

// spacingConflict returns a value of recorded that lies less than the
// minimum delay from expiresAt, in either direction, as dmq-node's
// SigSpacing.insert does. With the limit off nothing conflicts.
func (m *MessageAuthenticator) spacingConflict(
	expiresAt uint32,
	recorded ...[]uint32,
) (uint32, bool) {
	if m.minSigDelay <= 0 {
		return 0, false
	}
	for _, values := range recorded {
		for _, v := range values {
			gap := expiresAt - v
			if v > expiresAt {
				gap = v - expiresAt
			}
			if time.Duration(gap)*time.Second < m.minSigDelay {
				return v, true
			}
		}
	}
	return 0, false
}

func (m *MessageAuthenticator) tooFrequentError(
	expiresAt uint32,
	other uint32,
) error {
	return fmt.Errorf(
		"%w: expiresAt=%d, recorded expiresAt=%d, minimum gap %s",
		ErrMessageTooFrequent,
		expiresAt,
		other,
		m.minSigDelay,
	)
}

// recordRateLocked stores r and, at most once a minute, forgets accepted IDs
// whose messages have expired and expiries that passed more than the minimum
// delay ago. The caller must hold m.mu.
func (m *MessageAuthenticator) recordRateLocked(r rateRecord) {
	lockcheck.Held(&m.mu)
	if m.minSigDelay > 0 {
		m.expiries[r.pool] = append(m.expiries[r.pool], r.expiresAt)
	}
	m.acceptedIDs[r.id] = r.expiresAt
	if r.at.Sub(m.lastPrune) < time.Minute {
		return
	}
	m.lastPrune = r.at
	for id, expiresAt := range m.acceptedIDs {
		if !r.at.Before(time.Unix(int64(expiresAt), 0)) {
			delete(m.acceptedIDs, id)
		}
	}
	horizon := r.at.Add(-m.minSigDelay)
	for pool, values := range m.expiries {
		kept := values[:0]
		for _, v := range values {
			if time.Unix(int64(v), 0).After(horizon) {
				kept = append(kept, v)
			}
		}
		if len(kept) == 0 {
			delete(m.expiries, pool)
			continue
		}
		m.expiries[pool] = kept
	}
}

// verifyOperationalCertificate verifies the operational certificate signature by the cold key.
func (m *MessageAuthenticator) verifyOperationalCertificate(
	opcert *OperationalCertificate,
	coldVerificationKey []byte,
) error {
	if opcert == nil {
		return errors.New("operational certificate is nil")
	}

	if len(coldVerificationKey) != 32 {
		return fmt.Errorf(
			"cold verification key must be 32 bytes, got %d",
			len(coldVerificationKey),
		)
	}

	if len(opcert.ColdSignature) != 64 {
		return fmt.Errorf(
			"cold signature must be 64 bytes, got %d",
			len(opcert.ColdSignature),
		)
	}

	// The cold key signs the raw OCertSignable representation used by
	// cardano-node/cardano-ledger — KES vkey || issue number (8-byte BE) ||
	// KES period (8-byte BE) — NOT a CBOR encoding. A DMQ message's
	// operational certificate is the pool's existing, already-issued
	// certificate (the same one used for block production), so verifying it
	// against any other byte representation rejects every real pool's
	// message. This mirrors ledger.VerifyOpCertSignature /
	// ledger/common.OpCertSignableBytes; it is reimplemented locally
	// (opCertSignableBytes below) rather than imported, to avoid a package
	// import cycle (ledger -> ledger/common -> protocol/common).
	signable := opCertSignableBytes(
		opcert.KESVerificationKey,
		opcert.IssueNumber,
		opcert.KESPeriod,
	)

	// Verify signature using cold verification key
	if !ed25519strict.Verify(
		coldVerificationKey,
		signable,
		opcert.ColdSignature,
	) {
		return errors.New("cold signature verification failed")
	}

	return nil
}

// opCertSignableBytes returns the bytes an operational certificate's cold key
// signs: the raw concatenation of the KES (hot) verification key, the issue
// number as big-endian uint64, and the KES period as big-endian uint64. This
// is the cardano-ledger OCertSignable representation
// (Cardano.Protocol.TPraos.OCert.OCertSignable), not a CBOR encoding. Kept in
// sync with ledger/common.OpCertSignableBytes, which this package cannot
// import without an import cycle (ledger -> ledger/common -> protocol/common).
func opCertSignableBytes(
	kesVkey []byte,
	issueNumber uint64,
	kesPeriod uint64,
) []byte {
	out := make([]byte, 0, len(kesVkey)+16)
	out = append(out, kesVkey...)
	out = binary.BigEndian.AppendUint64(out, issueNumber)
	out = binary.BigEndian.AppendUint64(out, kesPeriod)
	return out
}

// verifyKESSignature verifies the KES signature over the message payload (CBOR
// encoded). The signature is checked at the evolution from the certificate's
// issuance period (msg.OperationalCertificate.KESPeriod) to the message's
// claimed signing period (msg.Payload.KESPeriod), which must lie in the
// certificate's window. As in dmq-node, the node's own slot is not
// consulted: a certificate that has ended, or not yet started, at the
// node's current period does not by itself make a message invalid.
func (m *MessageAuthenticator) verifyKESSignature(msg *DmqMessage) error {
	if len(msg.KESSignature) != kes.CardanoKesSignatureSize {
		return fmt.Errorf(
			"KES signature must be %d bytes, got %d",
			kes.CardanoKesSignatureSize,
			len(msg.KESSignature),
		)
	}

	// The KES signature covers the payload array's own CBOR bytes, the same
	// bytes the message ID hashes. Wrapping them in a byte string first
	// produces a different signed message than dmq-node signs and verifies.
	payloadCbor, err := cbor.Encode(msg.Payload)
	if err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyKESSignature: failed to encode payload: %w",
			err,
		)
	}

	if len(msg.OperationalCertificate.KESVerificationKey) != 32 {
		return errors.New("KES verification key must be 32 bytes")
	}

	// The certificate's own issuance period is the evolution baseline; the
	// message's claimed signing period must not precede it, or the message
	// is claiming a KES evolution that predates the key it was allegedly
	// signed with.
	certPeriod := msg.OperationalCertificate.KESPeriod
	msgPeriod := msg.Payload.KESPeriod
	if msgPeriod < certPeriod {
		return fmt.Errorf(
			"message KES period %d precedes certificate issuance period %d",
			msgPeriod,
			certPeriod,
		)
	}
	if err := m.checkKESWindow(msgPeriod, certPeriod); err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyKESSignature: check kes window: %w",
			err,
		)
	}

	m.logger.Debug(
		"KES verification",
		"cert_period", certPeriod,
		"msg_period", msgPeriod,
	)

	// The signer evolves its key to the period it claims, so the signature
	// is checked at that evolution, not at the node's current period: a
	// message signed late in one period is still valid in the next
	// (dmq-node Validate.hs verifyKES at sigKESPeriod - ocertKESPeriod).
	if !kes.VerifySignedKES(
		msg.OperationalCertificate.KESVerificationKey,
		msgPeriod-certPeriod,
		payloadCbor,
		msg.KESSignature,
	) {
		return errors.New("KES signature verification failed")
	}
	m.logger.Debug(
		"KES signature verified",
		"payload_size", len(payloadCbor),
	)
	return nil
}

// checkClaimedKESPeriod checks that the message's claimed KES period lies in
// [opcert KES period, opcert KES period + maxKESEvolutions).
func (m *MessageAuthenticator) checkClaimedKESPeriod(msg *DmqMessage) error {
	certPeriod := msg.OperationalCertificate.KESPeriod
	msgPeriod := msg.Payload.KESPeriod
	if msgPeriod < certPeriod {
		return fmt.Errorf(
			"message KES period %d precedes certificate issuance period %d",
			msgPeriod,
			certPeriod,
		)
	}
	return m.checkKESWindow(msgPeriod, certPeriod)
}

func (m *MessageAuthenticator) checkKESWindow(
	period uint64,
	certPeriod uint64,
) error {
	if period >= certPeriod &&
		period-certPeriod >= m.maxKESEvolutions {
		return fmt.Errorf(
			"KES period %d exceeds the maximum %d evolutions from certificate period %d",
			period,
			m.maxKESEvolutions,
			certPeriod,
		)
	}
	return nil
}

// verifyMessageID verifies the message ID format and size constraints.
func (m *MessageAuthenticator) verifyMessageID(msg *DmqMessage) error {
	messageID := msg.ID()
	if len(messageID) == 0 {
		return errors.New("message ID cannot be empty")
	}

	if len(messageID) != blake2b.Size256 {
		return fmt.Errorf(
			"message ID must be %d bytes, got %d",
			blake2b.Size256,
			len(messageID),
		)
	}

	expected, err := ComputeDmqMessageID(msg.Payload)
	if err != nil {
		return fmt.Errorf(
			"MessageAuthenticator.verifyMessageID: failed to compute message ID: %w",
			err,
		)
	}
	if !bytes.Equal(messageID, expected) {
		return fmt.Errorf(
			"message ID mismatch: expected %x, got %x",
			expected,
			messageID,
		)
	}
	msg.SetMessageID(messageID)
	return nil
}

// poolKeyHash derives a Cardano pool ID from its cold verification key:
// Blake2b-224(coldVerificationKey). This matches
// ledger/common.Blake2b224Hash byte-for-byte; reimplemented locally to
// avoid the ledger -> ledger/common -> protocol/common import cycle.
func poolKeyHash(coldVerificationKey []byte) (PoolKeyHash, error) {
	var out PoolKeyHash
	h, err := blake2b.New(PoolKeyHashSize, nil)
	if err != nil {
		return out, fmt.Errorf(
			"unexpected error generating empty blake2b-224 hash: %w",
			err,
		)
	}
	h.Write(coldVerificationKey)
	copy(out[:], h.Sum(nil))
	return out, nil
}

// verifyKESPeriodRotation verifies that the opcert number doesn't go backwards for each pool,
// preventing replay attacks with stale credentials.
func (m *MessageAuthenticator) verifyKESPeriodRotation(
	poolID PoolKeyHash,
	opcert *OperationalCertificate,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	lastOpCertNumber, exists := m.kesOpCertCache[poolID]

	// If we've seen this pool before, opcert number must be >= previous
	if exists && opcert.IssueNumber < lastOpCertNumber {
		return fmt.Errorf(
			"%w: previous=%d, current=%d",
			ErrOpCertCounterRegressed,
			lastOpCertNumber,
			opcert.IssueNumber,
		)
	}

	// Update cache with latest opcert number
	m.kesOpCertCache[poolID] = opcert.IssueNumber

	return nil
}

// checkKESPeriodRotation reports whether opcert's counter is below the one
// last recorded for the pool, without recording anything.
func (m *MessageAuthenticator) checkKESPeriodRotation(
	poolID PoolKeyHash,
	opcert *OperationalCertificate,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if last, exists := m.kesOpCertCache[poolID]; exists &&
		opcert.IssueNumber < last {
		return fmt.Errorf(
			"%w: previous=%d, current=%d",
			ErrOpCertCounterRegressed,
			last,
			opcert.IssueNumber,
		)
	}
	return nil
}

// RemoveKESOpCertCacheEntry removes a pool entry from the KES opcert cache.
//
// Removing an entry restores the pool to "never seen", so the next message
// from it is accepted at any issue number -- including one this
// authenticator has already rejected as stale. Call it only for a pool known
// to have retired. It is not needed to bound memory: the cache only ever
// holds pools that passed stake authorization and signature verification.
func (m *MessageAuthenticator) RemoveKESOpCertCacheEntry(poolID PoolKeyHash) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.kesOpCertCache, poolID)
}

// ErrMessageExpired indicates that a DMQ message's expiration time has passed.
var ErrMessageExpired = errors.New("message has expired")

// TTLValidator enforces message time-to-live (TTL) constraints per CIP-0137.
// It validates that messages have not expired and rejects messages with
// expiration timestamps too far in the future.
type TTLValidator struct {
	maxAllowedTTL time.Duration
	logger        *slog.Logger
	disabled      bool
}

// NewTTLValidator creates a new TTL validator with configurable max TTL.
// If maxAllowedTTL is 0, defaults to 30 minutes per CIP-0137.
// Negative values are clamped to 0.
func NewTTLValidator(
	maxAllowedTTL time.Duration,
	logger *slog.Logger,
) *TTLValidator {
	if logger == nil {
		logger = slog.Default()
	}

	if maxAllowedTTL < 0 {
		maxAllowedTTL = 0
	}

	if maxAllowedTTL == 0 {
		// Default to 30 minutes as per CIP-0137
		maxAllowedTTL = 30 * time.Minute
	}

	return &TTLValidator{
		maxAllowedTTL: maxAllowedTTL,
		logger:        logger,
	}
}

// NewNoOpTTLValidator returns a validator that performs no TTL checks. Intended
// for trusted/testing environments where TTL enforcement is explicitly disabled.
func NewNoOpTTLValidator(logger *slog.Logger) *TTLValidator {
	if logger == nil {
		logger = slog.Default()
	}
	return &TTLValidator{disabled: true, logger: logger}
}

// ValidateMessageTTL checks if a message's expiration is valid (not expired and not too far in future).
// It evaluates the message against the current wall-clock time. For deterministic
// evaluation against a caller-supplied time, use [TTLValidator.ValidateMessageTTLAt].
func (v *TTLValidator) ValidateMessageTTL(msg *DmqMessage) error {
	return v.ValidateMessageTTLAt(msg, time.Now())
}

// ValidateMessageTTLAt checks if a message's expiration is valid (not expired and not too far in future)
// when evaluated at the provided point in time. This variant lets callers pin the
// evaluation moment explicitly, which is useful for tests, deterministic replay,
// or evaluating messages against a clock that is not the local wall clock.
//
// A disabled (no-op) validator returns nil regardless of the message or now value.
// A nil message returns an error. Otherwise the same max-TTL and expired/too-far-future
// rules used by [TTLValidator.ValidateMessageTTL] apply.
func (v *TTLValidator) ValidateMessageTTLAt(
	msg *DmqMessage,
	now time.Time,
) error {
	if v.disabled {
		return nil
	}
	if msg == nil {
		return errors.New("message is nil")
	}

	// Compare at the clock's full precision: dmq-node's now is a POSIXTime
	// with sub-second precision, so a message is already expired half a
	// second after its whole-second expiresAt. Truncating now to seconds
	// would accept it.
	expiresAt := msg.Payload.ExpiresAt
	expiry := time.Unix(int64(expiresAt), 0)
	if now.After(expiry) {
		return fmt.Errorf(
			"%w: now=%s, expiresAt=%d",
			ErrMessageExpired,
			now.UTC().Format(time.RFC3339Nano),
			expiresAt,
		)
	}

	// The bound is exclusive, as in dmq-node (expiresAt < now + maxTTL): an
	// expiry exactly maxTTL ahead is a protocol violation.
	bound := now.Add(v.maxAllowedTTL)
	if !expiry.Before(bound) {
		return fmt.Errorf(
			"message expiration too far in future: now=%s, expiresAt=%d, bound=%s",
			now.UTC().Format(time.RFC3339Nano),
			expiresAt,
			bound.UTC().Format(time.RFC3339Nano),
		)
	}

	return nil
}

// GetTimeUntilExpiration returns the time remaining before message expires, or 0 if already expired.
func (v *TTLValidator) GetTimeUntilExpiration(msg *DmqMessage) time.Duration {
	if msg == nil {
		return 0
	}

	// #nosec G115 -- Unix timestamp will not overflow uint32 until year 2106
	now := uint32(time.Now().Unix())
	if now >= msg.Payload.ExpiresAt {
		return 0
	}

	secondsLeft := msg.Payload.ExpiresAt - now
	return time.Duration(secondsLeft) * time.Second
}
