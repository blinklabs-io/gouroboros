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
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Spacing follows dmq-node 0.8.0.0 DMQ/Protocol/SigSubmission/SigSpacing.hs:
// two messages of one pool conflict when their expiries are less than
// minSigDelay apart, whatever the order or time of arrival, and the check
// follows the signature and counter checks (Validate.hs).

func spacedMessage(
	t *testing.T,
	p *ratePool,
	tag byte,
	issue uint64,
	offset uint32,
) DmqMessage {
	t.Helper()
	return p.messageExpiring(t, tag, false, issue, rateExpiry+offset)
}

func TestSpacingBurstAcceptedInAnyArrivalOrder(t *testing.T) {
	t.Parallel()
	orders := [][]int{{0, 1, 2, 3}, {3, 2, 1, 0}, {2, 0, 3, 1}, {1, 3, 0, 2}}
	for _, order := range orders {
		t.Run("single", func(t *testing.T) {
			t.Parallel()
			auth, stake, _ := newRateAuthenticator(t)
			pool := newRatePool(t, stake)
			for _, i := range order {
				msg := spacedMessage(t, pool, byte(i+1), 1, uint32(i)*60)
				require.NoError(t, verifyOne(auth, msg), "order %v", order)
			}
		})
		t.Run("one batch", func(t *testing.T) {
			t.Parallel()
			auth, stake, _ := newRateAuthenticator(t)
			pool := newRatePool(t, stake)
			var batch []DmqMessage
			for _, i := range order {
				batch = append(
					batch, spacedMessage(t, pool, byte(i+1), 1, uint32(i)*60),
				)
			}
			require.NoError(t, auth.VerifyMessages(batch), "order %v", order)
		})
	}
}

func TestSpacingCloseExpiriesRefusedWhateverTheArrivalGap(t *testing.T) {
	t.Parallel()
	for _, gap := range []time.Duration{0, time.Second, time.Hour} {
		t.Run(gap.String(), func(t *testing.T) {
			t.Parallel()
			auth, stake, clock := newRateAuthenticator(t)
			pool := newRatePool(t, stake)
			require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 1, 1, 100)))
			clock.t = clock.t.Add(gap)
			for _, offset := range []uint32{41, 100, 159} {
				require.ErrorIs(
					t,
					verifyOne(auth, spacedMessage(t, pool, 2, 1, offset)),
					ErrMessageTooFrequent,
					"offset %d", offset,
				)
			}
			require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 3, 1, 40)))
			require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 4, 1, 160)))
		})
	}
}

func TestSpacingBatchRefusesCloseExpiriesWithinOneBatch(t *testing.T) {
	t.Parallel()
	auth, stake, _ := newRateAuthenticator(t)
	pool := newRatePool(t, stake)
	err := auth.VerifyMessages([]DmqMessage{
		spacedMessage(t, pool, 1, 1, 0),
		spacedMessage(t, pool, 2, 1, 59),
	})
	require.ErrorIs(t, err, ErrMessageTooFrequent)
	// The refused batch recorded nothing.
	require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 3, 1, 30)))
}

func TestSpacingCommitRechecksExpiries(t *testing.T) {
	t.Parallel()
	auth, stake, _ := newRateAuthenticator(t)
	pool := newRatePool(t, stake)
	commitOther, err := auth.PrepareMessages(
		[]DmqMessage{spacedMessage(t, pool, 1, 1, 0)},
	)
	require.NoError(t, err)
	batch := []DmqMessage{
		spacedMessage(t, pool, 2, 1, 59),
		spacedMessage(t, pool, 3, 1, 120),
	}
	errs, commit := auth.PrepareEach(batch)
	require.Equal(t, []error{nil, nil}, errs)
	require.NoError(t, commitOther())
	commitErrs := commit()
	require.ErrorIs(t, commitErrs[0], ErrMessageTooFrequent)
	require.NoError(t, commitErrs[1])
	require.ErrorIs(t, verifyOne(auth, batch[0]), ErrMessageTooFrequent)
	require.NoError(t, verifyOne(auth, batch[1]))
}

func TestSpacingPrepareEachRefusesCloseExpiryInBatch(t *testing.T) {
	t.Parallel()
	auth, stake, _ := newRateAuthenticator(t)
	pool := newRatePool(t, stake)
	errs, commit := auth.PrepareEach([]DmqMessage{
		spacedMessage(t, pool, 1, 1, 60),
		spacedMessage(t, pool, 2, 1, 119),
		spacedMessage(t, pool, 3, 1, 1),
	})
	require.NoError(t, errs[0])
	require.ErrorIs(t, errs[1], ErrMessageTooFrequent)
	require.ErrorIs(t, errs[2], ErrMessageTooFrequent)
	require.Equal(t, []error{nil, nil, nil}, commit())
}

func TestSpacingAdmittedBatchSkipsLimit(t *testing.T) {
	t.Parallel()
	auth, stake, _ := newRateAuthenticator(t)
	pool := newRatePool(t, stake)
	commit, err := auth.PrepareAdmitted([]DmqMessage{
		spacedMessage(t, pool, 1, 1, 0),
		spacedMessage(t, pool, 2, 1, 1),
	})
	require.NoError(t, err)
	require.NoError(t, commit())
	require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 3, 1, 2)))
}

func TestSpacingExpiryBlocksForMinDelayAfterItPasses(t *testing.T) {
	t.Parallel()
	auth, stake, clock := newRateAuthenticator(t)
	pool := newRatePool(t, stake)
	require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 1, 1, 0)))
	clock.t = time.Unix(int64(rateExpiry)+30, 0)
	require.ErrorIs(
		t,
		verifyOne(auth, spacedMessage(t, pool, 2, 1, 59)),
		ErrMessageTooFrequent,
	)
	require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 3, 1, 60)))
}

func TestSpacingForgedMessageRefusedAsInvalid(t *testing.T) {
	t.Parallel()
	t.Run("too frequent pool, forged cold signature", func(t *testing.T) {
		t.Parallel()
		auth, stake, _ := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 1, 1, 0)))
		forged := pool.messageExpiring(t, 2, true, 1, rateExpiry+1)
		err := verifyOne(auth, forged)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrMessageTooFrequent)
		require.ErrorContains(t, err, "cold signature verification failed")
	})
	t.Run("too frequent pool, forged KES signature", func(t *testing.T) {
		t.Parallel()
		auth, stake, _ := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 1, 1, 0)))
		forged := spacedMessage(t, pool, 2, 1, 1)
		forged.KESSignature[0] ^= 0xff
		err := verifyOne(auth, forged)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrMessageTooFrequent)
		require.ErrorContains(t, err, "KES signature verification failed")
	})
	t.Run("regressed counter, forged KES signature", func(t *testing.T) {
		t.Parallel()
		auth, stake, _ := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 1, 2, 0)))
		forged := spacedMessage(t, pool, 2, 1, 120)
		forged.KESSignature[0] ^= 0xff
		err := verifyOne(auth, forged)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrOpCertCounterRegressed)
		require.ErrorContains(t, err, "KES signature verification failed")
	})
}

func TestSpacingCounterRegressionWrapsSentinel(t *testing.T) {
	t.Parallel()
	t.Run("single", func(t *testing.T) {
		t.Parallel()
		auth, stake, _ := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 1, 2, 0)))
		err := verifyOne(auth, spacedMessage(t, pool, 2, 1, 120))
		require.ErrorIs(t, err, ErrOpCertCounterRegressed)
		require.NotErrorIs(t, err, ErrMessageTooFrequent)
	})
	t.Run("commit recheck", func(t *testing.T) {
		t.Parallel()
		auth, stake, _ := newRateAuthenticator(t)
		pool := newRatePool(t, stake)
		errs, commit := auth.PrepareEach(
			[]DmqMessage{spacedMessage(t, pool, 1, 1, 0)},
		)
		require.NoError(t, errs[0])
		require.NoError(t, verifyOne(auth, spacedMessage(t, pool, 2, 2, 120)))
		require.ErrorIs(t, commit()[0], ErrOpCertCounterRegressed)
	})
}
