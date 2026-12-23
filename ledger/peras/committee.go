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
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"

	"golang.org/x/crypto/blake2b"
)

// PoolIDSize is the size of a stake pool key hash.
const PoolIDSize = 28

// nonceSize is the size of a non-neutral epoch nonce.
const nonceSize = 32

var (
	// ErrEmptyStakeDistribution reports a committee with no candidates.
	ErrEmptyStakeDistribution = errors.New("empty stake distribution")
	// ErrNotEnoughPools reports a target committee size above the number
	// of candidates with positive stake.
	ErrNotEnoughPools = errors.New(
		"target committee size exceeds pools with positive stake",
	)
	// ErrInvalidCandidate reports a malformed committee candidate.
	ErrInvalidCandidate = errors.New("invalid committee candidate")
)

// PoolID identifies a committee candidate by its stake pool key hash.
type PoolID [PoolIDSize]byte

// Candidate is a stake pool that can be seated in the committee.
type Candidate struct {
	PoolID PoolID
	// Stake is the pool's ledger stake. Only ratios between stakes matter,
	// so it may be relative or absolute, but must be the same for all
	// candidates.
	Stake *big.Rat
	// PublicKey is the pool's BLS12-381 public key from the ledger, in the
	// compressed (96 byte) or uncompressed (192 byte) G2 encoding. It is
	// used under LedgerKeyScope.
	PublicKey []byte
}

// CommitteeInput is the data a committee is derived from at the start of an
// epoch.
type CommitteeInput struct {
	// EpochNonce is empty for the neutral nonce, and otherwise 32 bytes.
	EpochNonce []byte
	// TargetSize is the target number of seats, persistent plus
	// non-persistent.
	TargetSize uint64
	// Candidates are the pools with a registered BLS key.
	Candidates []Candidate
}

type seat struct {
	poolID PoolID
	key    []byte
	stake  *big.Rat
	// cumulative is the stake of this seat and every later seat.
	cumulative *big.Rat
}

// Committee is the weighted Fait-Accompli with local sortition voting
// committee of one epoch. Candidates are seated in descending stake order,
// ties broken by a hash with the epoch nonce. The leading seats that pass the
// persistent threshold are persistent members; the others may vote when
// local sortition grants them seats.
type Committee struct {
	seats                   []seat
	nonce                   []byte
	persistentSize          uint64
	nonPersistentSize       uint64
	totalPersistentStake    *big.Rat
	totalNonPersistentStake *big.Rat
}

// NewCommittee seats the candidates and splits them into persistent and
// non-persistent members.
func NewCommittee(in CommitteeInput) (*Committee, error) {
	if len(in.EpochNonce) != 0 && len(in.EpochNonce) != nonceSize {
		return nil, fmt.Errorf(
			"%w: epoch nonce has %d bytes, want 0 or %d",
			ErrInvalidCandidate, len(in.EpochNonce), nonceSize,
		)
	}
	if len(in.Candidates) == 0 {
		return nil, ErrEmptyStakeDistribution
	}
	candidates := make([]Candidate, len(in.Candidates))
	copy(candidates, in.Candidates)
	sort.Slice(candidates, func(i, j int) bool {
		return bytes.Compare(
			candidates[i].PoolID[:],
			candidates[j].PoolID[:],
		) < 0
	})
	for i := range candidates {
		c := &candidates[i]
		if i > 0 && c.PoolID == candidates[i-1].PoolID {
			return nil, fmt.Errorf(
				"%w: duplicate pool %x", ErrInvalidCandidate, c.PoolID,
			)
		}
		if c.Stake == nil || c.Stake.Sign() < 0 {
			return nil, fmt.Errorf(
				"%w: pool %x has no valid stake", ErrInvalidCandidate, c.PoolID,
			)
		}
		if len(c.PublicKey) != compressedG2Size &&
			len(c.PublicKey) != uncompressedG2Size {
			return nil, fmt.Errorf(
				"%w: pool %x public key has %d bytes",
				ErrInvalidCandidate, c.PoolID, len(c.PublicKey),
			)
		}
	}
	nonce := append([]byte(nil), in.EpochNonce...)
	tiebreak := func(p PoolID) [32]byte {
		return blake2b.Sum256(append(append([]byte(nil), nonce...), p[:]...))
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := &candidates[i], &candidates[j]
		if c := a.Stake.Cmp(b.Stake); c != 0 {
			return c > 0
		}
		ha, hb := tiebreak(a.PoolID), tiebreak(b.PoolID)
		return bytes.Compare(ha[:], hb[:]) < 0
	})

	seats := make([]seat, len(candidates))
	cumulative := new(big.Rat)
	positive := uint64(0)
	for i := len(candidates) - 1; i >= 0; i-- {
		c := candidates[i]
		cumulative = new(big.Rat).Add(cumulative, c.Stake)
		if c.Stake.Sign() > 0 {
			positive++
		}
		seats[i] = seat{
			poolID:     c.PoolID,
			key:        append([]byte(nil), c.PublicKey...),
			stake:      new(big.Rat).Set(c.Stake),
			cumulative: cumulative,
		}
	}
	if positive < in.TargetSize {
		return nil, fmt.Errorf(
			"%w: target %d, pools with stake %d",
			ErrNotEnoughPools, in.TargetSize, positive,
		)
	}

	committee := &Committee{
		seats:                   seats,
		nonce:                   nonce,
		totalPersistentStake:    new(big.Rat),
		totalNonPersistentStake: new(big.Rat),
	}
	persistent := true
	for i := range seats {
		persistent = persistent &&
			abovePersistentThreshold(in.TargetSize, uint64(i), &seats[i])
		if persistent {
			committee.persistentSize++
			committee.totalPersistentStake.Add(
				committee.totalPersistentStake, seats[i].stake,
			)
		} else {
			committee.totalNonPersistentStake.Add(
				committee.totalNonPersistentStake, seats[i].stake,
			)
		}
	}
	committee.nonPersistentSize = in.TargetSize - committee.persistentSize
	return committee, nil
}

// abovePersistentThreshold reports whether the voter in seat index may hold a
// persistent seat: (1 - stake/cumulative)^2 < (target-index-1)/(target-index).
func abovePersistentThreshold(target, index uint64, s *seat) bool {
	if s.cumulative.Sign() <= 0 || index >= target {
		return false
	}
	share := new(big.Rat).Quo(s.stake, s.cumulative)
	rest := new(big.Rat).Sub(big.NewRat(1, 1), share)
	left := new(big.Rat).Mul(rest, rest)
	right := new(big.Rat).SetFrac(
		new(big.Int).SetUint64(target-index-1),
		new(big.Int).SetUint64(target-index),
	)
	return left.Cmp(right) < 0
}

// isPersistent reports whether a seat index holds a persistent seat.
func (c *Committee) isPersistent(index int) bool {
	return index >= 0 && uint64(index&math.MaxInt) < c.persistentSize
}
