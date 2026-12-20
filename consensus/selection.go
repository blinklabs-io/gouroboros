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
	"bytes"
	"log/slog"
	"math"
	"sync"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// PraosChainSelector implements Ouroboros chain selection. Candidate switching
// additionally follows the era restriction selected by ProtocolMajor.
//
// Selection is routed explicitly on how deep the fork is, and the two
// regimes are kept separate:
//
//  1. Shallow forks (rollback of at most k blocks) use the ordinary
//     longest-chain rule: prefer more blocks. At equal height, prefer the
//     higher opcert issue number for the same issuer and slot, then the
//     lower VRF output. Density is never consulted here.
//  2. Deep forks (rollback of more than k blocks — the syncing regime the
//     Genesis rule governs) compare density first: the candidate with MORE
//     BLOCKS within the genesis window wins regardless of total length,
//     and only an exact tie falls back to the ordinary rule. This is what
//     stops a longer but sparser (adversarial) deep fork from winning.
//
// The routing predicate is IsDeepFork, and it is the only thing that
// decides which regime applies; every density entry point takes the depth
// inputs it needs, so a caller cannot reach the density rule for a shallow
// fork.
//
// Units: the security parameter k bounds a number of BLOCKS, not slots.
// Ouroboros.Consensus.Config.SecurityParam: "NOTE: This talks about the
// number of /blocks/ we can roll back, not the number of /slots/". Fork
// depth is therefore measured between block numbers, while the genesis
// window is a span of SLOTS; ForkPoint carries both so the two units
// cannot be transposed at a call site.
//
// NOTE: the density comparison here is an ORDERING derived from the
// Genesis density rule; it is not the GDD governor. In
// ouroboros-consensus (Ouroboros.Consensus.Genesis.Governor,
// densityDisconnect) the rule disconnects sparser PEERS and an exact tie
// disconnects both; an ordering cannot express "both lose", so an exact
// tie falls through to the ordinary comparison here — the same adaptation
// the Dingo node uses for fork resolution. Peer management remains the
// caller's concern.
type PraosChainSelector struct {
	// ProtocolMajor is the active ledger protocol's major version. Set it
	// from the chain's protocol parameters and update it at hard forks.
	// Conway (version 9) and later restrict VRF-based candidate switching
	// to tips at most five slots apart. Zero preserves pre-Conway behavior.
	// Compare and the ordering-only Preferred methods remain unrestricted.
	ProtocolMajor uint
	// SecurityParam is the security parameter k: the maximum rollback
	// depth, in BLOCKS (not slots).
	SecurityParam uint64
	// GenesisWindowSlots is the Ouroboros Genesis density window sgen, in
	// SLOTS after the fork point. For Shelley-family eras this is 3k/f
	// (see genesis.ComputeGenesisWindow; mainnet 129600).
	//
	// When it is non-zero, every candidate is ordered by its block count
	// within that window: a tip implementing WindowBlockCounter answers
	// directly, and a legacy tip that does not has its ChainTip.Density ratio
	// projected onto the window as an explicitly non-canonical compatibility
	// approximation. This keeps every candidate on one comparison scale.
	//
	// Only when it is zero does comparison fall back to the ChainTip.Density
	// ratio. See compareDensity.
	GenesisWindowSlots uint64

	// warnFallbackDensity throttles the legacy-metric warning to once per
	// selector.
	//
	// It is a POINTER deliberately. A sync.Once value would make
	// PraosChainSelector non-copyable, and `go vet` copylocks would then
	// fail any downstream code that passes or stores the selector by
	// value — which it could do before this field existed. A nil pointer
	// (zero-value selector) simply skips the warning; see
	// warnLegacyDensity.
	warnFallbackDensity *sync.Once
}

// ForkPoint identifies the intersection between the current selection and
// the candidate chains being compared: the last block they share.
//
// Selection needs that point in two different units, so both are carried
// explicitly rather than inferred from one another:
//
//   - Slot anchors the genesis window, which spans SLOTS.
//   - BlockNumber measures rollback depth, which is what k bounds (BLOCKS).
//
// Naming the fields keeps the two from being transposed at call sites,
// where both are plain uint64.
type ForkPoint struct {
	// Slot is the slot of the last block common to the chains compared.
	Slot uint64
	// BlockNumber is the block height of that same common block.
	BlockNumber uint64
}

// WindowBlockCounter is an optional extension of ChainTip that supplies the
// canonical Ouroboros Genesis density metric: an integer count of blocks
// within a fixed window of slots after the fork point.
//
// ChainTip itself is unchanged, so existing implementations keep working;
// a tip that also implements this interface gets the canonical metric
// instead of the ChainTip.Density ratio (see compareDensity).
type WindowBlockCounter interface {
	// BlocksInWindow returns the number of blocks on this chain whose slot
	// lies within the genesis window after forkSlot: a block at slot s
	// counts iff s > forkSlot && s-forkSlot <= windowSlots. State the
	// bound in that subtraction form in implementations too — computing
	// forkSlot+windowSlots can wrap near the uint64 maximum.
	//
	// This matches densityDisconnect, which clips each candidate suffix at
	// the first slot after the genesis window (succ(intersection) + sgen)
	// and counts the headers that remain. Selection may call this once per
	// pairwise comparison; implementations over large chains should
	// precompute or index rather than rescan.
	BlocksInWindow(forkSlot, windowSlots uint64) uint64
}

// NewPraosChainSelector creates a new Praos chain selector.
//
// The selector has no genesis window configured, so deep-fork comparison
// uses the legacy ChainTip.Density ratio. Use
// NewPraosChainSelectorWithWindow for the canonical Genesis metric.
func NewPraosChainSelector(securityParam uint64) *PraosChainSelector {
	return &PraosChainSelector{
		SecurityParam:       securityParam,
		warnFallbackDensity: new(sync.Once),
	}
}

// NewPraosChainSelectorWithWindow creates a selector that applies the
// canonical Genesis density metric, counting blocks within
// genesisWindowSlots slots after the fork point.
//
// securityParam is k in BLOCKS; genesisWindowSlots is sgen in SLOTS,
// derived with genesis.ComputeGenesisWindow(k, f).
func NewPraosChainSelectorWithWindow(
	securityParam uint64,
	genesisWindowSlots uint64,
) *PraosChainSelector {
	return &PraosChainSelector{
		SecurityParam:       securityParam,
		GenesisWindowSlots:  genesisWindowSlots,
		warnFallbackDensity: new(sync.Once),
	}
}

// Compare returns:
//   - positive if chain a is preferred over chain b
//   - negative if chain b is preferred over chain a
//   - zero if the chains are equivalent
//
// This orders tips without the era-specific switching restriction. Use
// PreferCandidate to decide whether to replace the current chain.
func (p *PraosChainSelector) Compare(a, b ChainTip) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}

	// Rule 1: Prefer longer chain (higher block number)
	if a.BlockNumber() != b.BlockNumber() {
		if a.BlockNumber() > b.BlockNumber() {
			return 1
		}
		return -1
	}

	// A replacement hot key must win over a compromised key from the same
	// issuer in the same slot. Other issuers' counters are unrelated.
	if a.Slot() == b.Slot() && a.IssuerVkey() == b.IssuerVkey() {
		aIssue, bIssue := a.OpCertSequenceNumber(), b.OpCertSequenceNumber()
		if aIssue > bIssue {
			return 1
		}
		if aIssue < bIssue {
			return -1
		}
	}

	aVRFBytes := a.VRFOutput()
	bVRFBytes := b.VRFOutput()

	// Handle empty VRF outputs - missing VRF is less preferred
	if len(aVRFBytes) == 0 && len(bVRFBytes) == 0 {
		return 0 // Both missing VRF, consider equal
	}
	if len(aVRFBytes) == 0 {
		return -1 // a missing VRF is less preferred
	}
	if len(bVRFBytes) == 0 {
		return 1 // b missing VRF is less preferred
	}

	// SetBytes treats leading zeros as insignificant. Compare the resulting
	// unsigned big-endian values without constructing big integers.
	aVRFBytes = bytes.TrimLeft(aVRFBytes, "\x00")
	bVRFBytes = bytes.TrimLeft(bVRFBytes, "\x00")
	if len(aVRFBytes) < len(bVRFBytes) {
		return 1
	}
	if len(aVRFBytes) > len(bVRFBytes) {
		return -1
	}
	return -bytes.Compare(aVRFBytes, bVRFBytes)
}

// IsDeepFork reports whether adopting a candidate that branches at fork
// would require rolling back more than k BLOCKS from the current
// selection, whose tip is at tipBlockNumber.
//
// This is the routing predicate for chain selection: false selects the
// ordinary longest-chain rule, true selects the Genesis density rule (see
// CompareWithDensity).
//
// The unit is deliberate. k bounds blocks, not slots
// (Ouroboros.Consensus.Config.SecurityParam: "NOTE: This talks about the
// number of /blocks/ we can roll back, not the number of /slots/"), so
// depth is measured between block numbers. Measuring it in slots
// misclassifies forks by roughly 1/f — about 20x at mainnet f=0.05 —
// treating ordinary shallow forks as deep.
//
// A fork point at or ahead of the tip requires no rollback and is never
// deep; the subtraction below therefore cannot underflow.
func (p *PraosChainSelector) IsDeepFork(
	fork ForkPoint,
	tipBlockNumber uint64,
) bool {
	if tipBlockNumber <= fork.BlockNumber {
		return false
	}
	return tipBlockNumber-fork.BlockNumber > p.SecurityParam
}

// compareDensity compares the density of two tips over the genesis window
// after fork. It returns a positive value if a is denser, a negative value
// if b is denser, and zero if they are equal.
//
// Which metric applies is decided by the SELECTOR's configuration, never by
// the pair of tips in hand. That distinction is load-bearing: selection
// scans a candidate set pairwise, so a metric chosen per pair can order one
// pair by an integer block count and the next by a [0,1] ratio. Those are
// different scales, the resulting relation is not transitive, and a
// non-transitive comparator makes the selected chain depend on the order
// candidates happen to arrive in — two honest nodes holding the same
// candidates would disagree.
//
// So: with a genesis window configured every candidate is ordered by one
// integer count. WindowBlockCounter supplies the canonical count; a legacy
// tip's ratio is projected onto the window by windowBlocks as an explicitly
// non-canonical compatibility approximation. With no window configured every
// candidate is ordered by the legacy ratio. One scale either way.
func (p *PraosChainSelector) compareDensity(
	a, b ChainTip,
	fork ForkPoint,
) int {
	if p.GenesisWindowSlots > 0 {
		return compareUint64(
			p.windowBlocks(a, fork),
			p.windowBlocks(b, fork),
		)
	}

	p.warnLegacyDensity()

	return compareFloat64(
		legacyDensity(a, fork.Slot),
		legacyDensity(b, fork.Slot),
	)
}

// legacyDensity reads a tip's ratio for the no-window path, mapping NaN to
// zero the way windowBlocks does.
//
// NaN is the one value that would break the ordering rather than merely sort
// low: every comparison against NaN is false, so compareFloat64 returns 0 and
// the pair falls through to the ordinary Compare. Finite pairs would still be
// ordered by density, so the relation would mix two orderings and stop being
// transitive — the same defect this selector exists to avoid, reached through
// the no-window path.
//
// Infinities and negative densities need no such treatment: they are totally
// ordered by `<`, so they sort to the ends and transitivity holds. They are
// deliberately left to order naturally rather than collapsed to zero, which
// would discard the distinction between a negative ratio and an absent one.
func legacyDensity(tip ChainTip, forkSlot uint64) float64 {
	density := tip.Density(forkSlot)
	if math.IsNaN(density) {
		return 0
	}
	return density
}

// windowBlocks returns the tip's block count within the genesis window.
//
// A tip implementing WindowBlockCounter answers directly. A tip that does
// not has its legacy density ratio projected onto the configured window.
// That projection is explicitly non-canonical, but it preserves compatibility
// with ChainTip-only implementations while keeping mixed candidate sets on
// one total-order scale.
func (p *PraosChainSelector) windowBlocks(
	tip ChainTip,
	fork ForkPoint,
) uint64 {
	if counter, ok := tip.(WindowBlockCounter); ok {
		return counter.BlocksInWindow(fork.Slot, p.GenesisWindowSlots)
	}

	p.warnLegacyDensity()

	density := legacyDensity(tip, fork.Slot)
	if density <= 0 {
		return 0
	}
	projected := math.Round(density * float64(p.GenesisWindowSlots))
	if math.IsInf(projected, 1) || projected >= float64(math.MaxUint64) {
		return math.MaxUint64
	}
	return uint64(projected)
}

// warnLegacyDensity reports once per selector that a comparison could not
// use the canonical Genesis metric, so the degraded metric is never silent.
func (p *PraosChainSelector) warnLegacyDensity() {
	if p.warnFallbackDensity == nil {
		return
	}
	p.warnFallbackDensity.Do(func() {
		slog.Warn(
			"deep-fork comparison using legacy density ratio; configure a "+
				"genesis window and implement WindowBlockCounter for the "+
				"canonical Genesis metric",
			"securityParam", p.SecurityParam,
			"genesisWindowSlots", p.GenesisWindowSlots,
		)
	})
}

func compareUint64(a, b uint64) int {
	switch {
	case a > b:
		return 1
	case b > a:
		return -1
	}
	return 0
}

func compareFloat64(a, b float64) int {
	switch {
	case a > b:
		return 1
	case b > a:
		return -1
	}
	return 0
}

// CompareWithDensity compares two chains using the Ouroboros Genesis rule,
// branching explicitly on how deep the fork is relative to the security
// parameter k:
//
//   - Forks requiring a rollback of at most k blocks (see IsDeepFork) are
//     not "deep" and are resolved using the ordinary longest-chain rule
//     (Compare), exactly as ordinary Praos selection would. Density is not
//     consulted, so a shorter but denser shallow candidate cannot win.
//   - Forks requiring a rollback of more than k blocks are resolved by
//     density over the genesis window *first*; the longest-chain rule is
//     only used as a tiebreaker when densities are equal. This prevents a
//     longer but sparser (and therefore potentially adversarial) deep fork
//     from beating a shorter, denser one.
//
// Parameters:
//   - a, b: the chain tips to compare
//   - fork: the intersection the chains diverge at, carrying both the slot
//     (which anchors the genesis window) and the block number (which
//     measures rollback depth)
//   - tipBlockNumber: block height of the current selection, against which
//     rollback depth is measured
//
// Returns the same values as Compare. For switching decisions use
// PreferCandidateWithDensity.
func (p *PraosChainSelector) CompareWithDensity(
	a, b ChainTip,
	fork ForkPoint,
	tipBlockNumber uint64,
) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}

	// Shallow forks (at most k blocks deep) use ordinary longest-chain
	// selection; density is not considered per the Genesis rule.
	if !p.IsDeepFork(fork, tipBlockNumber) {
		return p.Compare(a, b)
	}

	// Deep forks: density within the genesis window decides first.
	if result := p.compareDensity(a, b, fork); result != 0 {
		return result
	}

	// Equal density - fall back to the ordinary rule as a tiebreaker.
	return p.Compare(a, b)
}

// selectPreferred returns the preferred chain using the given comparison function.
// The compare function should return positive if the first argument is preferred.
func (p *PraosChainSelector) selectPreferred(
	candidates []ChainTip,
	compare func(a, b ChainTip) int,
) ChainTip {
	if len(candidates) == 0 {
		return nil
	}

	preferred := candidates[0]
	for i := 1; i < len(candidates); i++ {
		if compare(candidates[i], preferred) > 0 {
			preferred = candidates[i]
		}
	}

	return preferred
}

// Preferred ranks candidates without deciding whether to replace a current
// chain. Returns nil if candidates is empty.
//
// Deprecated: use PreferredCandidate with the current tip for chain selection.
func (p *PraosChainSelector) Preferred(candidates []ChainTip) ChainTip {
	return p.selectPreferred(candidates, p.Compare)
}

// PreferredWithDensity ranks chains without a current-tip switching check.
//
// Deprecated: use PreferredCandidateWithDensity for chain selection.
//
// It returns the preferred chain from a set of
// candidates, applying exactly the contract CompareWithDensity documents:
// shallow forks are resolved by the ordinary rule, and only forks deeper
// than k blocks are resolved by density.
//
// fork is the candidates' common intersection — the youngest point shared
// by ALL candidates, matching the anchor ouroboros-consensus derives via
// sharedCandidatePrefix — and tipBlockNumber is the current selection's
// height, so depth is measured on the same basis as CompareWithDensity.
func (p *PraosChainSelector) PreferredWithDensity(
	candidates []ChainTip,
	fork ForkPoint,
	tipBlockNumber uint64,
) ChainTip {
	return p.selectPreferred(candidates, func(a, b ChainTip) int {
		return p.CompareWithDensity(a, b, fork, tipBlockNumber)
	})
}

// SimpleChainTip is a simple implementation of ChainTip for testing.
//
// It deliberately does NOT implement WindowBlockCounter: it holds no
// per-block slots, so it cannot answer a window count. See
// WindowedChainTip for a tip that can.
type SimpleChainTip struct {
	slot                 uint64
	blockNumber          uint64
	vrfOutput            []byte
	issuer               common.IssuerVkey
	opCertSequenceNumber uint64
	// For the legacy density ratio
	blocksAfterFork uint64
	slotsAfterFork  uint64
}

// NewSimpleChainTip creates a test tip with a zero issuer and opcert sequence
// number. Use SetIssuer to model competing operational certificates.
func NewSimpleChainTip(
	slot, blockNumber uint64,
	vrfOutput []byte,
) *SimpleChainTip {
	return &SimpleChainTip{
		slot:        slot,
		blockNumber: blockNumber,
		vrfOutput:   vrfOutput,
	}
}

// NewSimpleChainTipWithDensity creates a SimpleChainTip with density information.
func NewSimpleChainTipWithDensity(
	slot, blockNumber uint64,
	vrfOutput []byte,
	blocksAfterFork, slotsAfterFork uint64,
) *SimpleChainTip {
	return &SimpleChainTip{
		slot:            slot,
		blockNumber:     blockNumber,
		vrfOutput:       vrfOutput,
		blocksAfterFork: blocksAfterFork,
		slotsAfterFork:  slotsAfterFork,
	}
}

// WindowedChainTip is a chain tip that carries the slot of each of its
// blocks and can therefore answer the canonical Genesis window count.
//
// It is a distinct type on purpose. WindowBlockCounter is satisfied by a
// type, not by an instance, so a tip that holds no per-block slots must not
// carry the method at all — otherwise it would claim the capability and
// answer zero, which selection cannot distinguish from a chain that
// genuinely has no blocks in the window. Keeping the capability and the
// data in the same type removes that hazard from the constructors.
//
// It does not make the state impossible: the struct and its embedded field
// are exported, so a composite literal can still produce a
// WindowedChainTip with no block slots, and the zero value has a nil
// embedded tip that panics on access. Use NewWindowedChainTip.
type WindowedChainTip struct {
	*SimpleChainTip
	// blockSlots holds the slot of each block on this chain.
	blockSlots []uint64
}

// NewWindowedChainTip creates a tip that supports the canonical Genesis
// window metric, from the slots of the blocks on the chain.
func NewWindowedChainTip(
	slot, blockNumber uint64,
	vrfOutput []byte,
	blockSlots []uint64,
) *WindowedChainTip {
	return &WindowedChainTip{
		SimpleChainTip: NewSimpleChainTip(slot, blockNumber, vrfOutput),
		blockSlots:     blockSlots,
	}
}

// Slot returns the tip slot.
func (s *SimpleChainTip) Slot() uint64 {
	return s.slot
}

// BlockNumber returns the tip block height.
func (s *SimpleChainTip) BlockNumber() uint64 {
	return s.blockNumber
}

// SetIssuer sets the test tip's cold verification key and opcert issue number.
func (s *SimpleChainTip) SetIssuer(
	issuer common.IssuerVkey,
	opCertSequenceNumber uint64,
) {
	s.issuer = issuer
	s.opCertSequenceNumber = opCertSequenceNumber
}

// IssuerVkey returns the tip issuer's cold verification key.
func (s *SimpleChainTip) IssuerVkey() common.IssuerVkey {
	return s.issuer
}

// OpCertSequenceNumber returns the tip's operational certificate issue number.
func (s *SimpleChainTip) OpCertSequenceNumber() uint64 {
	return s.opCertSequenceNumber
}

// VRFOutput returns the VRF output of the tip block.
func (s *SimpleChainTip) VRFOutput() []byte {
	return s.vrfOutput
}

// Density returns the block density from the given slot.
// Density = blocks / slots for the portion of the chain after forkSlot.
// Note: forkSlot is part of the ChainTip interface but unused here as
// blocksAfterFork/slotsAfterFork are pre-computed during construction.
func (s *SimpleChainTip) Density(_ uint64) float64 {
	if s.slotsAfterFork == 0 {
		return 0
	}
	return float64(s.blocksAfterFork) / float64(s.slotsAfterFork)
}

// BlocksInWindow implements WindowBlockCounter. A block at slot s counts
// iff s > forkSlot && s-forkSlot <= windowSlots; the bound is evaluated in
// that subtraction form so it cannot wrap near the uint64 maximum.
func (w *WindowedChainTip) BlocksInWindow(
	forkSlot, windowSlots uint64,
) uint64 {
	if windowSlots == 0 {
		return 0
	}
	var count uint64
	for _, blockSlot := range w.blockSlots {
		if blockSlot > forkSlot && blockSlot-forkSlot <= windowSlots {
			count++
		}
	}
	return count
}

// Density overrides the embedded ratio, which would otherwise report zero
// because a windowed tip carries block slots rather than precomputed
// blocks/slots totals. It derives the legacy ratio from those slots so a
// windowed tip stays comparable when the other side of a comparison
// implements only ChainTip and the selector must fall back.
func (w *WindowedChainTip) Density(forkSlot uint64) float64 {
	var blocks, maxSlot uint64
	for _, blockSlot := range w.blockSlots {
		if blockSlot <= forkSlot {
			continue
		}
		blocks++
		if blockSlot > maxSlot {
			maxSlot = blockSlot
		}
	}
	if blocks == 0 {
		return 0
	}
	return float64(blocks) / float64(maxSlot-forkSlot)
}
