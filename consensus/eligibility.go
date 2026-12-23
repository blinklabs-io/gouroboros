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

package consensus

import (
	"errors"
	"fmt"
	"math/big"
	"math/bits"

	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"golang.org/x/crypto/blake2b"
)

// ConsensusMode represents the consensus protocol variant.
type ConsensusMode int

const (
	// ConsensusModeCPraos is the current Praos consensus (Babbage+).
	// Uses BLAKE2b-256("L" || vrfOutput), a 256-bit certified natural.
	ConsensusModeCPraos ConsensusMode = iota

	// ConsensusModeTPraos is the transitional Praos consensus (Shelley-Alonzo).
	// Uses the raw 64-byte output, a 512-bit certified natural.
	ConsensusModeTPraos
)

// Certified-natural widths, excluding the artificial endpoint M itself.
const (
	// CPraos uses the BLAKE2b-256 leader hash.
	vrfOutputBitsCPraos = 256
	// TPraos uses the raw 64-byte output.
	vrfOutputBitsTPraos = 512
)

// twoTo256 is the CPraos certified-natural maximum M.
// WARNING: These package-level big.Int values must not be mutated. Always use
// them as read-only constants. Create new big.Int instances for calculations.
var twoTo256 = new(
	big.Int,
).Exp(big.NewInt(2), big.NewInt(vrfOutputBitsCPraos), nil)

// twoTo512 is the TPraos certified-natural maximum M.
// WARNING: This package-level big.Int value must not be mutated. Always use
// it as a read-only constant. Create new big.Int instances for calculations.
var twoTo512 = new(
	big.Int,
).Exp(big.NewInt(2), big.NewInt(vrfOutputBitsTPraos), nil)

// LeaderEligibility is an immutable prepared node E34 leader predicate.
// Its methods support concurrent reads. Reassigning a wrapper does not change
// other evaluators or cached state; concurrent reassignment of that same
// wrapper is not supported.
type LeaderEligibility struct {
	state *leaderEligibilityState
}

// Every integer in a published state is read-only. Decision scratch belongs
// to the call, never the state or cache.
type leaderEligibilityState struct {
	mode          ConsensusMode
	maximum       big.Int
	scaledMaximum big.Int
	sigma         big.Int
	c             big.Int
	x             big.Int
	firstLower    big.Int
	firstUpper    big.Int
	unconditional bool
}

// NewLeaderEligibility prepares the pinned node's finite E34 predicate.
// activeSlotCoeff must be in [1/10^19, 1], with a reduced numerator and
// denominator representable as uint64; nondecimal rationals are supported.
// A zero total stake is an error. Pool stake above a positive total is clamped
// as library policy. Unlike pool-election adapters, this primitive accepts
// zero pool stake unconditionally when the exact coefficient is one.
// The caller may mutate activeSlotCoeff after this function returns, but not
// concurrently with construction.
func NewLeaderEligibility(
	poolStake, totalStake uint64,
	activeSlotCoeff *big.Rat,
	mode ConsensusMode,
) (*LeaderEligibility, error) {
	return newLeaderEligibility(
		leaderEligibilityMemo,
		poolStake,
		totalStake,
		activeSlotCoeff,
		mode,
	)
}

func validateConsensusMode(mode ConsensusMode) error {
	switch mode {
	case ConsensusModeCPraos, ConsensusModeTPraos:
		return nil
	default:
		return fmt.Errorf("unknown consensus mode: %d", mode)
	}
}

func validateActiveSlotCoefficient(f *big.Rat) error {
	if f == nil {
		return errors.New("activeSlotCoeff is nil")
	}
	if f.Sign() > 0 && f.Num().Cmp(f.Denom()) <= 0 &&
		f.Num().IsUint64() && f.Denom().IsUint64() {
		// The validated Word64 operands fit a two-word exact product.
		hi, lo := bits.Mul64(
			f.Num().Uint64(), 10_000_000_000_000_000_000,
		)
		if hi != 0 || lo >= f.Denom().Uint64() {
			return nil
		}
	}
	return errors.New(
		"activeSlotCoeff is outside the node PositiveUnitInterval domain",
	)
}

func newLeaderEligibility(
	cache *leaderEligibilityCache,
	poolStake, totalStake uint64,
	activeSlotCoeff *big.Rat,
	mode ConsensusMode,
) (*LeaderEligibility, error) {
	if err := validateConsensusMode(mode); err != nil {
		return nil, fmt.Errorf(
			"newLeaderEligibility: validate consensus mode: %w",
			err,
		)
	}
	if err := validateActiveSlotCoefficient(activeSlotCoeff); err != nil {
		return nil, fmt.Errorf(
			"newLeaderEligibility: validate active slot coefficient: %w",
			err,
		)
	}
	if totalStake == 0 {
		return nil, errors.New("total stake cannot be zero")
	}
	if poolStake > totalStake {
		poolStake = totalStake
	}
	key := leaderEligibilityCacheKey{
		poolStake:   poolStake,
		totalStake:  totalStake,
		numerator:   activeSlotCoeff.Num().Uint64(),
		denominator: activeSlotCoeff.Denom().Uint64(),
		mode:        mode,
	}
	if state, ok := cache.get(key); ok {
		return &LeaderEligibility{state: state}, nil
	}
	state, err := prepareLeaderEligibility(key)
	if err != nil {
		return nil, fmt.Errorf(
			"newLeaderEligibility: prepare leader eligibility: %w",
			err,
		)
	}
	cache.put(key, state)
	return &LeaderEligibility{state: state}, nil
}

func prepareLeaderEligibility(
	key leaderEligibilityCacheKey,
) (*leaderEligibilityState, error) {
	state := &leaderEligibilityState{mode: key.mode}
	if key.mode == ConsensusModeCPraos {
		state.maximum.Set(twoTo256)
	} else {
		state.maximum.Set(twoTo512)
	}
	state.scaledMaximum.Mul(&state.maximum, e34Scale)
	var numerator, denominator, f, oneMinusF big.Int
	numerator.SetUint64(key.poolStake)
	denominator.SetUint64(key.totalStake)
	if err := e34FromRatio(&state.sigma, &numerator, &denominator); err != nil {
		return nil, fmt.Errorf(
			"prepareLeaderEligibility: e34 from ratio: %w",
			err,
		)
	}
	if key.numerator == key.denominator {
		state.unconditional = true
		return state, nil
	}
	numerator.SetUint64(key.numerator)
	denominator.SetUint64(key.denominator)
	if err := e34FromRatio(&f, &numerator, &denominator); err != nil {
		return nil, fmt.Errorf(
			"prepareLeaderEligibility: e34 from ratio: %w",
			err,
		)
	}
	oneMinusF.Sub(e34Scale, &f)
	if err := e34Ln(&state.c, &oneMinusF); err != nil {
		return nil, fmt.Errorf("prepareLeaderEligibility: e34 ln: %w", err)
	}
	// Negating before the floor multiplication changes raw boundary decisions.
	e34Mul(&state.x, &state.sigma, &state.c)
	state.x.Neg(&state.x)
	// The first comparator step depends only on x. Its exact E34 error
	// interval can be shared by every slot decision for this predicate.
	var nextErr, acc, errorBound big.Int
	nextErr.Mul(&state.x, &state.x)
	nextErr.Quo(&nextErr, e34Scale)
	nextErr.Rsh(&nextErr, 1)
	acc.Add(e34Scale, &state.x)
	errorBound.Mul(&nextErr, big.NewInt(3))
	errorBound.Abs(&errorBound)
	state.firstLower.Sub(&acc, &errorBound)
	state.firstUpper.Add(&acc, &errorBound)
	return state, nil
}

func (e *LeaderEligibility) initialized() error {
	if e == nil || e.state == nil {
		return errors.New("leader eligibility evaluator is uninitialized")
	}
	return nil
}

// CheckCertifiedNatural evaluates a natural in [0, M], where M is 2^256 for
// CPraos and 2^512 for TPraos. M itself is an artificial oracle endpoint, not
// an N-bit wire value. The caller's natural is never modified. Only the E34
// comparator's BELOW result elects; exhausting 1000 iterations returns false.
func (e *LeaderEligibility) CheckCertifiedNatural(v *big.Int) (bool, error) {
	if err := e.initialized(); err != nil {
		return false, fmt.Errorf(
			"LeaderEligibility.CheckCertifiedNatural: initialized: %w",
			err,
		)
	}
	if v == nil {
		return false, errors.New("certified natural is nil")
	}
	if v.Sign() < 0 || v.Cmp(&e.state.maximum) > 0 {
		return false, errors.New("certified natural is outside [0, M]")
	}
	if e.state.unconditional {
		return true, nil
	}
	var q, denominator big.Int
	denominator.Sub(&e.state.maximum, v)
	if denominator.Sign() != 0 {
		q.Quo(&e.state.scaledMaximum, &denominator)
	} else {
		q.Set(&e.state.scaledMaximum)
	}
	if q.Cmp(&e.state.firstUpper) >= 0 {
		return false, nil
	}
	if q.Cmp(&e.state.firstLower) < 0 {
		return true, nil
	}
	classification, _, _, err := e34Compare(&q, &e.state.x)
	if err != nil {
		return false, fmt.Errorf(
			"LeaderEligibility.CheckCertifiedNatural: e34 compare: %w",
			err,
		)
	}
	return classification == e34Below, nil
}

// CheckVRFOutput evaluates exactly 64 raw VRF output bytes. TPraos reads an
// unsigned big-endian 512-bit natural; CPraos reads the 256-bit natural from
// BLAKE2b-256("L" || output). This method does not verify a VRF proof.
func (e *LeaderEligibility) CheckVRFOutput(output []byte) (bool, error) {
	if err := e.initialized(); err != nil {
		return false, fmt.Errorf(
			"LeaderEligibility.CheckVRFOutput: initialized: %w",
			err,
		)
	}
	if len(output) != 64 {
		return false, fmt.Errorf(
			"VRF output: expected 64 bytes, got %d", len(output),
		)
	}
	var natural big.Int
	if e.state.mode == ConsensusModeCPraos {
		leaderValue := vrfLeaderValueHash(output)
		natural.SetBytes(leaderValue[:])
	} else {
		natural.SetBytes(output)
	}
	return e.CheckCertifiedNatural(&natural)
}

// CheckLaVOutput evaluates exactly 128 raw LaV VRF output bytes. It applies
// the CPraos rule to the larger output: the 256-bit natural is
// BLAKE2b-256("L" || output). TPraos has no LaV form. This method does not
// verify a VRF proof.
func (e *LeaderEligibility) CheckLaVOutput(output []byte) (bool, error) {
	if err := e.initialized(); err != nil {
		return false, err
	}
	if e.state.mode != ConsensusModeCPraos {
		return false, errors.New("LaV VRF output requires CPraos")
	}
	if len(output) != pqcrypto.VRFOutputSize {
		return false, fmt.Errorf(
			"LaV VRF output: expected %d bytes, got %d",
			pqcrypto.VRFOutputSize,
			len(output),
		)
	}
	var natural big.Int
	natural.SetBytes(VrfLeaderValue(output))
	return e.CheckCertifiedNatural(&natural)
}

// VrfLeaderValue computes the CPRAOS leader value from a VRF output.
// This applies domain separation by hashing with "L" prefix:
//
//	leaderValue = BLAKE2b-256("L" || vrfOutput)
//
// The result is 32 bytes (256 bits).
func VrfLeaderValue(vrfOutput []byte) []byte {
	hash := vrfLeaderValueHash(vrfOutput)
	return hash[:]
}

func vrfLeaderValueHash(vrfOutput []byte) [32]byte {
	var buf [65]byte // 1 + 64 for VRF output
	buf[0] = 0x4C    // "L" prefix for domain separation
	if len(vrfOutput) <= 64 {
		copy(buf[1:], vrfOutput)
		return blake2b.Sum256(buf[:1+len(vrfOutput)])
	}
	// The public helper also accepts inputs beyond the 64-byte VRF output.
	data := make([]byte, 1+len(vrfOutput))
	data[0] = 0x4C
	copy(data[1:], vrfOutput)
	return blake2b.Sum256(data)
}

// VRFOutputToInt interprets output as an unsigned big-endian integer.
func VRFOutputToInt(output []byte) *big.Int {
	return new(big.Int).SetBytes(output)
}
