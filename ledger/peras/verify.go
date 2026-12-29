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
	"errors"
	"fmt"
	"math/big"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
)

var (
	// ErrRoundOutOfContext reports a certificate round outside the rounds
	// the epoch context covers.
	ErrRoundOutOfContext = errors.New("round outside epoch context")
	// ErrNotPersistentMember reports a voter without a proof that does not
	// hold a persistent seat, or whose seat does not exist.
	ErrNotPersistentMember = errors.New("voter is not a persistent member")
	// ErrNotNonPersistentMember reports a voter with a proof that holds a
	// persistent seat, or whose seat does not exist.
	ErrNotNonPersistentMember = errors.New(
		"voter is not a non-persistent member",
	)
	// ErrZeroSeats reports a non-persistent voter that local sortition
	// grants no seats.
	ErrZeroSeats = errors.New("local sortition granted no seats")
	// ErrInvalidSignature reports a bad aggregate vote signature.
	ErrInvalidSignature = errors.New("invalid Peras aggregate signature")
	// ErrInvalidEligibilityProof reports bad non-persistent VRF outputs.
	ErrInvalidEligibilityProof = errors.New("invalid Peras eligibility proof")
	// ErrQuorumNotReached reports a certificate whose voters weigh less
	// than the quorum threshold plus safety margin.
	ErrQuorumNotReached = errors.New("peras quorum not reached")
	// ErrInvalidContext reports an unusable epoch context.
	ErrInvalidContext = errors.New("invalid Peras epoch context")
)

// EpochContext is what a certificate is verified against: the committee of
// the epoch the certificate's round falls in and the quorum parameters.
type EpochContext struct {
	Committee *Committee
	// StartRound is the first round of the context and EndRound the first
	// round after it.
	StartRound, EndRound uint64
	// QuorumThreshold is the share of voting weight a certificate needs
	// (3/4 in the reference) and SafetyMargin the ledger parameter added
	// on top. Both are fractions of the total stake.
	QuorumThreshold *big.Rat
	SafetyMargin    *big.Rat
}

// VerifyCertificate checks a certificate against an epoch context and
// returns the total normalized voting weight of its voters. It verifies, in
// order: the round is in the context, every voter holds a seat of the kind
// its proof claims, the aggregate vote signature, the non-persistent VRF
// outputs, and that the weight reaches QuorumThreshold plus SafetyMargin.
//
// It does not check that the boosted block exists or is not newer than the
// start of the round; that needs chain and slot context.
func VerifyCertificate(
	ctx *EpochContext,
	cert *Certificate,
) (*big.Rat, error) {
	if ctx == nil || ctx.Committee == nil || ctx.QuorumThreshold == nil ||
		ctx.SafetyMargin == nil {
		return nil, ErrInvalidContext
	}
	if cert == nil {
		return nil, fmt.Errorf("%w: nil certificate", ErrMalformedCertificate)
	}
	if cert.RoundNo < ctx.StartRound || cert.RoundNo >= ctx.EndRound {
		return nil, fmt.Errorf(
			"%w: round %d, context [%d, %d)",
			ErrRoundOutOfContext, cert.RoundNo, ctx.StartRound, ctx.EndRound,
		)
	}
	if err := cert.Voters.validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformedCertificate, err)
	}
	committee := ctx.Committee
	voters := cert.Voters.All()
	voteKeys := make([]bls12381.G2Affine, 0, len(voters))
	var vrfKeys []bls12381.G2Affine
	var vrfOutputs []VRFOutput
	weight := new(big.Rat)
	totalStake := new(big.Rat).Add(
		committee.totalPersistentStake, committee.totalNonPersistentStake,
	)
	one := big.NewRat(1, 1)
	// Seats are checked before any signature, as in the reference.
	type member struct {
		key    []byte
		weight *big.Rat
	}
	members := make([]member, 0, len(voters))
	for _, v := range voters {
		index := int(v.Seat)
		if index >= len(committee.seats) {
			if v.Proof == nil {
				return nil, fmt.Errorf(
					"%w: seat %d", ErrNotPersistentMember, v.Seat,
				)
			}
			return nil, fmt.Errorf(
				"%w: seat %d", ErrNotNonPersistentMember, v.Seat,
			)
		}
		s := &committee.seats[index]
		if v.Proof == nil {
			if !committee.isPersistent(index) {
				return nil, fmt.Errorf(
					"%w: seat %d", ErrNotPersistentMember, v.Seat,
				)
			}
			members = append(members, member{
				key:    s.key,
				weight: new(big.Rat).Quo(s.stake, totalStake),
			})
			continue
		}
		if committee.isPersistent(index) {
			return nil, fmt.Errorf(
				"%w: seat %d", ErrNotNonPersistentMember, v.Seat,
			)
		}
		seats := numSeats(
			committee.nonPersistentSize,
			committee.totalNonPersistentStake,
			s.stake,
			vrfNormalized(*v.Proof),
		)
		if seats == 0 {
			return nil, fmt.Errorf("%w: seat %d", ErrZeroSeats, v.Seat)
		}
		// Each seat carries total non-persistent stake over the target
		// number of seats.
		w := new(big.Rat).Quo(
			committee.totalNonPersistentStake,
			new(big.Rat).SetInt(
				new(big.Int).SetUint64(committee.nonPersistentSize),
			),
		)
		w.Mul(w, new(big.Rat).SetInt(new(big.Int).SetUint64(seats)))
		w.Quo(w, totalStake)
		members = append(members, member{key: s.key, weight: w})
		vrfOutputs = append(vrfOutputs, *v.Proof)
	}
	for _, m := range members {
		key, err := decodePublicKey(m.key)
		if err != nil {
			return nil, err
		}
		voteKeys = append(voteKeys, *key)
		if m.weight.Cmp(one) > 0 {
			weight.Add(weight, one)
		} else {
			weight.Add(weight, m.weight)
		}
	}
	// Non-persistent voters are the trailing members, in proof order.
	vrfKeys = voteKeys[len(voteKeys)-len(vrfOutputs):]

	if err := verifyAggregateVote(
		voteKeys, cert.RoundNo, cert.BoostedBlock, cert.Signature[:],
	); err != nil {
		if errors.Is(err, ErrCrypto) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrInvalidSignature, err)
	}
	if len(vrfOutputs) > 0 {
		if err := verifyVRFBatch(
			vrfKeys, vrfOutputs, cert.RoundNo, committee.nonce,
		); err != nil {
			if errors.Is(err, ErrCrypto) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %w", ErrInvalidEligibilityProof, err)
		}
	}
	required := new(big.Rat).Add(ctx.QuorumThreshold, ctx.SafetyMargin)
	if weight.Cmp(required) < 0 {
		return nil, fmt.Errorf(
			"%w: weight %s, required %s",
			ErrQuorumNotReached, weight.RatString(), required.RatString(),
		)
	}
	return weight, nil
}
