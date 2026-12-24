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

package peras

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/blake2b"
)

// The committee has seven pools with stakes 40, 30, 20, 5, 3, 1, 1 and a
// target of four seats: seats 0 to 2 are persistent (90 percent of the
// stake) and seat 3 is the only non-persistent seat that local sortition
// grants a seat, one seat in round 12 and none in round 10.
var verifyStakes = []int64{40, 30, 20, 5, 3, 1, 1}

const verifyRound = 12

func TestCommitteeSplitsPersistentSeats(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	assert.Equal(t, uint64(3), n.committee.persistentSize)
	assert.Equal(t, uint64(1), n.committee.nonPersistentSize)
	assert.Equal(t, big.NewRat(10, 1), n.committee.totalNonPersistentStake)
	assert.Equal(t, big.NewRat(90, 1), n.committee.totalPersistentStake)
}

func TestCommitteeErrors(t *testing.T) {
	t.Parallel()
	_, err := NewCommittee(CommitteeInput{})
	assert.ErrorIs(t, err, ErrEmptyStakeDistribution)

	pub := newTestKey(1).public
	key := pub.RawBytes()
	_, err = NewCommittee(CommitteeInput{
		TargetSize: 2,
		Candidates: []Candidate{
			{Stake: big.NewRat(1, 1), PublicKey: key[:]},
		},
	})
	assert.ErrorIs(t, err, ErrNotEnoughPools)

	_, err = NewCommittee(CommitteeInput{
		TargetSize: 1,
		Candidates: []Candidate{
			{Stake: big.NewRat(1, 1), PublicKey: key[:]},
			{Stake: big.NewRat(1, 1), PublicKey: key[:]},
		},
	})
	assert.ErrorIs(t, err, ErrInvalidCandidate)
}

func TestVerifyCertificateAccepts(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	cases := map[string]struct {
		seats  []uint16
		weight *big.Rat
	}{
		"persistent voters": {[]uint16{0, 1, 2}, big.NewRat(9, 10)},
		"with non-persistent voter": {
			[]uint16{0, 1, 3}, big.NewRat(4, 5),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cert := n.forge(t, verifyRound, testBlock(), tc.seats)
			weight, err := VerifyCertificate(n.context(), cert)
			require.NoError(t, err)
			assert.Equal(t, 0, tc.weight.Cmp(weight), weight)
		})
	}
}

func TestVerifyCertificateAcceptsOriginAndSurvivesEncoding(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	cert := n.forge(t, verifyRound, BoostedBlock{IsOrigin: true},
		[]uint16{0, 1, 3})
	raw, err := cert.MarshalCBOR()
	require.NoError(t, err)
	decoded, err := DecodeCertificate(raw)
	require.NoError(t, err)
	_, err = VerifyCertificate(n.context(), decoded)
	require.NoError(t, err)
}

// Pools with equal stake are seated by blake2b-256(nonce || pool id), so
// the same pools take different seats under nonces that hash them in a
// different order.
func TestCommitteeTieBreakUsesEpochNonce(t *testing.T) {
	t.Parallel()
	var idA, idB PoolID
	idA[0], idB[0] = 1, 2
	pub := newTestKey(1).public
	key := pub.RawBytes()
	rank := func(nonce []byte, id PoolID) [32]byte {
		return blake2b.Sum256(append(append([]byte(nil), nonce...), id[:]...))
	}
	firstFor := func(nonce []byte) PoolID {
		a, b := rank(nonce, idA), rank(nonce, idB)
		if bytes.Compare(a[:], b[:]) < 0 {
			return idA
		}
		return idB
	}
	nonceX := bytes32(1)
	var nonceY []byte
	for b := byte(2); b != 0; b++ {
		if firstFor(bytes32(b)) != firstFor(nonceX) {
			nonceY = bytes32(b)
			break
		}
	}
	require.Len(t, nonceY, 32, "no nonce orders the pools differently")

	for _, nonce := range [][]byte{nonceX, nonceY} {
		c, err := NewCommittee(CommitteeInput{
			EpochNonce: nonce,
			TargetSize: 1,
			Candidates: []Candidate{
				{PoolID: idA, Stake: big.NewRat(5, 1), PublicKey: key[:]},
				{PoolID: idB, Stake: big.NewRat(5, 1), PublicKey: key[:]},
			},
		})
		require.NoError(t, err)
		require.Len(t, c.seats, 2)
		assert.Equal(t, firstFor(nonce), c.seats[0].poolID)
	}
}

func TestVerifyCertificateRejects(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	good := func(t *testing.T) *Certificate {
		return n.forge(t, verifyRound, testBlock(), []uint16{0, 1, 2})
	}
	withProof := func(t *testing.T) *Certificate {
		return n.forge(t, verifyRound, testBlock(), []uint16{0, 1, 3})
	}
	cases := []struct {
		name   string
		build  func(t *testing.T) *Certificate
		mutate func(c *Certificate)
		want   error
	}{
		{
			name:   "wrong round",
			build:  good,
			mutate: func(c *Certificate) { c.RoundNo++ },
			want:   ErrInvalidSignature,
		},
		{
			name:   "wrong block hash",
			build:  good,
			mutate: func(c *Certificate) { c.BoostedBlock.Hash[0] ^= 1 },
			want:   ErrInvalidSignature,
		},
		{
			name:   "wrong block slot",
			build:  good,
			mutate: func(c *Certificate) { c.BoostedBlock.Slot++ },
			want:   ErrInvalidSignature,
		},
		{
			name:   "origin instead of block",
			build:  good,
			mutate: func(c *Certificate) { c.BoostedBlock = BoostedBlock{IsOrigin: true} },
			want:   ErrInvalidSignature,
		},
		{
			name:  "signature of fewer voters",
			build: good,
			mutate: func(c *Certificate) {
				c.Signature = n.forge(t, verifyRound, testBlock(),
					[]uint16{0, 1}).Signature
			},
			want: ErrInvalidSignature,
		},
		{
			name:  "extra voter without signing",
			build: good,
			mutate: func(c *Certificate) {
				c.Voters.Seats = []uint16{0, 1, 2}
				c.Signature = n.forge(t, verifyRound, testBlock(),
					[]uint16{0, 1}).Signature
			},
			want: ErrInvalidSignature,
		},
		{
			name:  "insufficient stake",
			build: func(t *testing.T) *Certificate { return n.forge(t, verifyRound, testBlock(), []uint16{0, 1}) },
			want:  ErrQuorumNotReached,
		},
		{
			name:  "persistent seat claimed without proof is non-persistent",
			build: good,
			mutate: func(c *Certificate) {
				c.Voters.Seats = []uint16{0, 1, 5}
			},
			want: ErrNotPersistentMember,
		},
		{
			name:  "persistent seat carrying a proof",
			build: withProof,
			mutate: func(c *Certificate) {
				c.Voters.NonPersistent = append(
					[]VRFOutput{c.Voters.NonPersistent[0]},
					c.Voters.NonPersistent[0],
				)
			},
			want: ErrNotNonPersistentMember,
		},
		{
			name:  "seat outside the committee",
			build: good,
			mutate: func(c *Certificate) {
				c.Voters.Seats = []uint16{0, 1, 2000}
			},
			want: ErrNotPersistentMember,
		},
		{
			name:  "no voters",
			build: good,
			mutate: func(c *Certificate) {
				c.Voters = Voters{}
			},
			want: ErrMalformedCertificate,
		},
		{
			name:  "seats out of order",
			build: good,
			mutate: func(c *Certificate) {
				c.Voters.Seats = []uint16{1, 0, 2}
			},
			want: ErrMalformedCertificate,
		},
		{
			name:  "zero local sortition seats",
			build: func(t *testing.T) *Certificate { return n.forge(t, 10, testBlock(), []uint16{0, 1, 3}) },
			want:  ErrZeroSeats,
		},
		{
			name:   "non-persistent proof from another round",
			build:  withProof,
			mutate: func(c *Certificate) { c.Voters.NonPersistent[0] = otherProof(t, n) },
			want:   ErrInvalidEligibilityProof,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cert := tc.build(t)
			if tc.mutate != nil {
				tc.mutate(cert)
			}
			_, err := VerifyCertificate(n.context(), cert)
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

// otherProof is a valid VRF output of seat 3 for another round that still
// grants seats.
func otherProof(t *testing.T, n *testNetwork) VRFOutput {
	t.Helper()
	key := n.keyAt(3)
	for round := uint64(100); round < 200; round++ {
		var out VRFOutput
		copy(out[:], key.sign(t, "VRF:PERAS/LEDGER:V0",
			testVRFHash(round, n.nonce)))
		c := n.committee
		if numSeats(c.nonPersistentSize, c.totalNonPersistentStake,
			c.seats[3].stake, vrfNormalized(out)) > 0 {
			return out
		}
	}
	t.Fatal("no proof found")
	return VRFOutput{}
}

func TestVerifyCertificateRoundBounds(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	ctx := n.context()
	for _, round := range []uint64{ctx.StartRound - 1, ctx.EndRound} {
		cert := n.forge(t, round, testBlock(), []uint16{0, 1, 2})
		_, err := VerifyCertificate(ctx, cert)
		assert.ErrorIs(t, err, ErrRoundOutOfContext, round)
	}
	for _, round := range []uint64{ctx.StartRound, ctx.EndRound - 1} {
		cert := n.forge(t, round, testBlock(), []uint16{0, 1, 2})
		_, err := VerifyCertificate(ctx, cert)
		assert.NoError(t, err, round)
	}
}

// The weight of persistent voters is 9/10: a quorum of exactly that is
// met, one above is not.
func TestVerifyCertificateQuorumBoundary(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	cert := n.forge(t, verifyRound, testBlock(), []uint16{0, 1, 2})
	for _, tc := range []struct {
		margin *big.Rat
		ok     bool
	}{
		{big.NewRat(3, 20), true},
		{big.NewRat(31, 200), false},
		{big.NewRat(14, 100), true},
	} {
		ctx := n.context()
		ctx.SafetyMargin = tc.margin
		_, err := VerifyCertificate(ctx, cert)
		if tc.ok {
			assert.NoError(t, err, tc.margin)
		} else {
			assert.ErrorIs(t, err, ErrQuorumNotReached, tc.margin)
		}
	}
}

func TestVerifyCertificateRequiresContext(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	cert := n.forge(t, verifyRound, testBlock(), []uint16{0, 1, 2})
	_, err := VerifyCertificate(nil, cert)
	assert.ErrorIs(t, err, ErrInvalidContext)
}

// DecodePerasCertificate returns a nil certificate for a block without one,
// so a caller can pass that result straight in.
func TestVerifyCertificateRejectsNilCertificate(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, verifyStakes, 4, nil)
	_, err := VerifyCertificate(n.context(), nil)
	assert.ErrorIs(t, err, ErrMalformedCertificate)
}

// With a non-neutral epoch nonce the VRF input includes the nonce, so a
// proof made for the neutral nonce does not verify.
func TestVerifyCertificateEpochNonce(t *testing.T) {
	t.Parallel()
	nonce := bytes32(0x42)
	n := newTestNetwork(t, verifyStakes, 4, nonce)
	c := n.committee
	var round uint64
	for r := uint64(10); r < 20; r++ {
		var out VRFOutput
		copy(out[:], n.keyAt(3).sign(t, "VRF:PERAS/LEDGER:V0",
			testVRFHash(r, nonce)))
		if numSeats(c.nonPersistentSize, c.totalNonPersistentStake,
			c.seats[3].stake, vrfNormalized(out)) > 0 {
			round = r
			break
		}
	}
	require.NotZero(t, round, "no round grants seat 3 a seat")

	cert := n.forge(t, round, testBlock(), []uint16{0, 1, 3})
	_, err := VerifyCertificate(n.context(), cert)
	require.NoError(t, err)

	neutral := newTestNetwork(t, verifyStakes, 4, nil)
	wrong := neutral.forge(t, round, testBlock(), []uint16{0, 1, 3})
	_, err = VerifyCertificate(n.context(), wrong)
	require.Error(t, err)
}

func bytes32(b byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = b
	}
	return out
}

// Seats 5 and 7 of this committee both win local sortition in round 15,
// so swapping their VRF outputs keeps every seat count non-zero and only
// the per-output linearization of the batch check can reject it.
func TestVerifyCertificateRejectsSwappedProofs(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(
		t,
		[]int64{40, 30, 20, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1},
		5,
		nil,
	)
	ctx := n.context()
	cert := n.forge(t, 15, testBlock(), []uint16{0, 1, 2, 5, 7})
	_, err := VerifyCertificate(ctx, cert)
	require.NoError(t, err)

	np := cert.Voters.NonPersistent
	np[0], np[1] = np[1], np[0]
	_, err = VerifyCertificate(ctx, cert)
	assert.ErrorIs(t, err, ErrInvalidEligibilityProof)
}

// Seat 3 is the only non-persistent candidate and holds a tenth of the
// stake, so each seat weighs 1/10. Local sortition grants it 12 seats in
// round 5415, and its weight is clamped to 1 instead of 6/5.
func TestVerifyCertificateClampsVoterWeight(t *testing.T) {
	t.Parallel()
	n := newTestNetwork(t, []int64{40, 30, 20, 10}, 4, nil)
	ctx := n.context()
	ctx.StartRound, ctx.EndRound = 5415, 5416
	cert := n.forge(t, 5415, testBlock(), []uint16{3})
	weight, err := VerifyCertificate(ctx, cert)
	require.NoError(t, err)
	assert.Equal(t, 0, big.NewRat(1, 1).Cmp(weight), weight)
}
