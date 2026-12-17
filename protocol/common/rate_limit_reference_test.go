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
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/kes"
	"github.com/stretchr/testify/require"
)

// ratePool signs messages for one pool.
type ratePool struct {
	coldPub  ed25519.PublicKey
	coldPriv ed25519.PrivateKey
	kesSK    *kes.SecretKey
	kesPub   []byte
	id       PoolKeyHash
}

func newRatePool(t *testing.T, stake *stubStakeAuthority) *ratePool {
	t.Helper()
	coldPub, coldPriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	seed := make([]byte, kes.SeedSize)
	_, err = rand.Read(seed)
	require.NoError(t, err)
	sk, kesPub, err := kes.KeyGen(kes.CardanoKesDepth, seed)
	require.NoError(t, err)
	id, err := poolKeyHash(coldPub)
	require.NoError(t, err)
	stake.register(id, 1000)
	return &ratePool{coldPub, coldPriv, sk, kesPub, id}
}

// message signs a distinct message (by tag) at KES period 100. A forged one
// carries a cold signature that does not verify.
func (p *ratePool) message(t *testing.T, tag byte, forged bool) DmqMessage {
	t.Helper()
	return p.messageWithIssue(t, tag, forged, 1)
}

// messageWithIssue signs a message as message does, under an opcert with the
// given issue number.
func (p *ratePool) messageWithIssue(
	t *testing.T,
	tag byte,
	forged bool,
	issue uint64,
) DmqMessage {
	t.Helper()
	return p.messageExpiring(t, tag, forged, issue, rateExpiry)
}

// rateExpiry is the expiry message gives every message, so messages of one
// pool conflict under the spacing limit unless a test spaces them.
var rateExpiry = uint32(time.Now().Add(time.Hour).Unix())

// messageExpiring signs a message as messageWithIssue does, expiring at
// expiresAt.
func (p *ratePool) messageExpiring(
	t *testing.T,
	tag byte,
	forged bool,
	issue uint64,
	expiresAt uint32,
) DmqMessage {
	t.Helper()
	opcert := OperationalCertificate{
		KESVerificationKey: p.kesPub,
		IssueNumber:        issue,
		KESPeriod:          100,
	}
	opcert.ColdSignature = ed25519.Sign(p.coldPriv, opCertSignableBytes(
		opcert.KESVerificationKey, opcert.IssueNumber, opcert.KESPeriod,
	))
	if forged {
		opcert.ColdSignature = make([]byte, ed25519.SignatureSize)
	}
	payload := DmqMessagePayload{
		MessageBody: bytes.Repeat([]byte{tag}, 100),
		KESPeriod:   100,
		ExpiresAt:   expiresAt,
	}
	payloadCbor, err := cbor.Encode(payload)
	require.NoError(t, err)
	sig, err := kes.Sign(p.kesSK, 0, payloadCbor)
	require.NoError(t, err)
	msg := DmqMessage{
		Payload:                payload,
		KESSignature:           sig,
		OperationalCertificate: opcert,
		ColdVerificationKey:    p.coldPub,
	}
	require.NoError(t, msg.SetComputedMessageID())
	return msg
}

// rateClock is a settable clock for the authenticator.
type rateClock struct{ t time.Time }

func (c *rateClock) now() time.Time { return c.t }

func newRateAuthenticator(
	t *testing.T,
) (*MessageAuthenticator, *stubStakeAuthority, *rateClock) {
	t.Helper()
	stake := newStubStakeAuthority()
	clock := &rateClock{t: time.Unix(1_000_000, 0)}
	auth, err := NewMessageAuthenticator(MessageAuthenticatorConfig{
		StakeAuthority: stake,
		CurrentSlot: func() (uint64, error) {
			return 100 * 129600, nil
		},
		PoolOpCertIssueNumber: testPoolOpCertIssueNumber,
		Now:                   clock.now,
	})
	require.NoError(t, err)
	return auth, stake, clock
}

func verifyOne(auth *MessageAuthenticator, msg DmqMessage) error {
	return auth.VerifyMessages([]DmqMessage{msg})
}

// TestVerifyMessageRateLimitAsReference checks the per-pool spacing against
// dmq-node 0.8.0.0:
//   - src/DMQ/Protocol/SigSubmission/SigSpacing.hs: two messages of a pool
//     conflict (SigTooFrequent) when their sigExpiresAt differ by less than
//     vcMinSigDelay, in either direction and whatever their arrival times; a
//     refused message leaves the state unchanged;
//   - src/DMQ/Policy.hs: vcMinSigDelay is 60 s;
//   - ouroboros-network Ouroboros/Network/TxSubmission/Mempool/Simple.hs: a
//     message already accepted is a duplicate that is not validated again,
//     so the spacing never refuses it.
//
// dmq-node ships no vectors for this rule; the cases are derived from that
// code and signed here.
func TestVerifyMessageRateLimitAsReference(t *testing.T) {
	t.Run("expiries under 60 s apart are refused whatever the arrival gap", func(t *testing.T) {
		auth, stake, clock := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		at := func(tag byte, offset int64) DmqMessage {
			return pool.messageExpiring(
				t, tag, false, 1, uint32(int64(rateExpiry)+offset),
			)
		}
		require.NoError(t, verifyOne(auth, at(1, 0)))
		clock.t = clock.t.Add(time.Hour)
		require.ErrorIs(t, verifyOne(auth, at(2, 59)), ErrMessageTooFrequent)
		require.ErrorIs(t, verifyOne(auth, at(3, -59)), ErrMessageTooFrequent)
		require.NoError(t, verifyOne(auth, at(4, 60)))
		require.NoError(t, verifyOne(auth, at(5, -60)))
		require.ErrorIs(t, verifyOne(auth, at(6, -30)), ErrMessageTooFrequent)
	})
	t.Run("a refused message records no expiry", func(t *testing.T) {
		auth, stake, _ := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		at := func(tag byte, forged bool, offset uint32) DmqMessage {
			return pool.messageExpiring(t, tag, forged, 1, rateExpiry+offset)
		}
		require.Error(t, verifyOne(auth, at(1, true, 0)))
		require.NoError(t, verifyOne(auth, at(2, false, 1)))
		require.ErrorIs(
			t, verifyOne(auth, at(3, false, 30)), ErrMessageTooFrequent,
		)
		require.NoError(t, verifyOne(auth, at(4, false, 61)))
	})
	t.Run("an accepted message verifies again", func(t *testing.T) {
		auth, stake, clock := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		first := pool.message(t, 1, false)
		require.NoError(t, verifyOne(auth, first))
		clock.t = clock.t.Add(time.Second)
		require.NoError(t, verifyOne(auth, first))
		require.NoError(t, auth.VerifyMessage(&first))
		require.NoError(t, verifyOne(auth, pool.messageExpiring(
			t, 2, false, 1, rateExpiry+60,
		)))
	})
	t.Run("an expiry blocks for 60 s after it passes", func(t *testing.T) {
		auth, stake, clock := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		require.NoError(t, verifyOne(auth, pool.message(t, 1, false)))
		clock.t = time.Unix(int64(rateExpiry)+30, 0)
		require.ErrorIs(
			t,
			verifyOne(auth, pool.messageExpiring(
				t, 2, false, 1, rateExpiry+59,
			)),
			ErrMessageTooFrequent,
		)
		require.NoError(t, verifyOne(auth, pool.messageExpiring(
			t, 3, false, 1, rateExpiry+60,
		)))
	})
	t.Run("pools are limited separately", func(t *testing.T) {
		auth, stake, _ := newRateAuthenticator(t)
		a := newRatePool(t, stake)
		b := newRatePool(t, stake)
		require.NoError(t, verifyOne(auth, a.message(t, 1, false)))
		require.NoError(t, verifyOne(auth, b.message(t, 1, false)))
	})
	t.Run("two messages of one pool in one batch", func(t *testing.T) {
		auth, stake, clock := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		require.ErrorIs(t, auth.VerifyMessages([]DmqMessage{
			pool.message(t, 1, false),
			pool.message(t, 2, false),
		}), ErrMessageTooFrequent)
		clock.t = clock.t.Add(time.Second)
		require.NoError(t, verifyOne(auth, pool.message(t, 3, false)))
	})
	t.Run("concurrent submissions of one pool", func(t *testing.T) {
		auth, stake, _ := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		commitA, err := auth.PrepareMessages(
			[]DmqMessage{pool.message(t, 1, false)},
		)
		require.NoError(t, err)
		commitB, err := auth.PrepareMessages(
			[]DmqMessage{pool.message(t, 2, false)},
		)
		require.NoError(t, err)
		require.NoError(t, commitA())
		require.ErrorIs(t, commitB(), ErrMessageTooFrequent)
	})
	t.Run("concurrent submissions of one message", func(t *testing.T) {
		auth, stake, clock := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		msg := pool.message(t, 1, false)
		commitA, err := auth.PrepareMessages([]DmqMessage{msg})
		require.NoError(t, err)
		commitB, err := auth.PrepareMessages([]DmqMessage{msg})
		require.NoError(t, err)
		require.NoError(t, commitA())
		require.NoError(t, commitB())
		clock.t = clock.t.Add(60 * time.Second)
		require.NoError(t, verifyOne(auth, pool.messageExpiring(
			t, 2, false, 1, rateExpiry+60,
		)))
	})
}

// TestVerifyMessageRateLimitOff checks that a negative MinSigDelay turns the
// limit off everywhere, as a vcMinSigDelay of zero does in dmq-node
// (Validate.hs 124-145): a batch prepared before another message of its pool
// was accepted still commits, although its time precedes that message's.
func TestVerifyMessageRateLimitOff(t *testing.T) {
	stake := newStubStakeAuthority()
	clock := &rateClock{t: time.Unix(1_000_000, 0)}
	auth, err := NewMessageAuthenticator(MessageAuthenticatorConfig{
		StakeAuthority: stake,
		CurrentSlot: func() (uint64, error) {
			return 100 * 129600, nil
		},
		PoolOpCertIssueNumber: testPoolOpCertIssueNumber,
		MinSigDelay:           -1,
		Now:                   clock.now,
	})
	require.NoError(t, err)
	pool := newRatePool(t, stake)
	commit, err := auth.PrepareMessages(
		[]DmqMessage{pool.message(t, 1, false)},
	)
	require.NoError(t, err)
	clock.t = clock.t.Add(time.Second)
	require.NoError(t, verifyOne(auth, pool.message(t, 2, false)))
	require.NoError(t, commit())
}

// TestPrepareAdmittedSkipsRateLimit checks that a batch another node already
// admitted is neither refused by the rate limit nor recorded for it.
func TestPrepareAdmittedSkipsRateLimit(t *testing.T) {
	auth, stake, _ := newRateAuthenticator(t)
	pool := newRatePool(t, stake)
	commit, err := auth.PrepareAdmitted([]DmqMessage{
		pool.message(t, 1, false),
		pool.message(t, 2, false),
	})
	require.NoError(t, err)
	require.NoError(t, commit())
	require.NoError(t, verifyOne(auth, pool.message(t, 3, false)))
}

// TestPrepareEachCommitRefusesOnlyTheFailingMessage checks a batch of one
// message of pool A and one of pool B committed after another submission
// of pool A. dmq-node a267003c14e9 validates each message under its
// mempool's lock (Validate.hs 84-121; ouroboros-network 4646039f
// Mempool/Simple.hs 183-245), so only A's message is refused, and B's is
// recorded.
//
// A message's ID covers only its payload, so the pools' messages use
// distinct tags.
func TestPrepareEachCommitRefusesOnlyTheFailingMessage(t *testing.T) {
	t.Run("too frequent", func(t *testing.T) {
		auth, stake, _ := newRateAuthenticator(t)
		a := newRatePool(t, stake)
		b := newRatePool(t, stake)
		commitOther, err := auth.PrepareMessages(
			[]DmqMessage{a.message(t, 1, false)},
		)
		require.NoError(t, err)
		batch := []DmqMessage{a.message(t, 2, false), b.message(t, 3, false)}
		errs, commit := auth.PrepareEach(batch)
		require.Equal(t, []error{nil, nil}, errs)
		require.NoError(t, commitOther())
		commitErrs := commit()
		require.ErrorIs(t, commitErrs[0], ErrMessageTooFrequent)
		require.NoError(t, commitErrs[1])
		require.ErrorIs(t, verifyOne(auth, batch[0]), ErrMessageTooFrequent)
		require.NoError(t, verifyOne(auth, batch[1]))
		require.ErrorIs(
			t, verifyOne(auth, b.message(t, 9, false)), ErrMessageTooFrequent,
			"B's message is recorded for the rate limit",
		)
	})
	t.Run("counter gone backwards", func(t *testing.T) {
		auth, stake, _ := newRateAuthenticator(t)
		a := newRatePool(t, stake)
		b := newRatePool(t, stake)
		batch := []DmqMessage{a.message(t, 1, false), b.message(t, 3, false)}
		errs, commit := auth.PrepareEach(batch)
		require.Equal(t, []error{nil, nil}, errs)
		require.NoError(t, verifyOne(auth, a.messageWithIssue(t, 2, false, 2)))
		commitErrs := commit()
		require.ErrorContains(t, commitErrs[0], "opcert number went backwards")
		require.NoError(t, commitErrs[1])
		require.ErrorIs(
			t, verifyOne(auth, b.message(t, 9, false)), ErrMessageTooFrequent,
			"B's message is recorded for the rate limit",
		)
	})
}
