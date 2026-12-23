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
	"errors"
	"fmt"
	"math/bits"
	"time"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// ValidateHeaderProtocolVersion applies the Dijkstra BBODY header version
// rule: the issuer's highest supported major protocol version, carried in the
// header's version info, must not be below the major version in force. Unlike
// earlier eras, Dijkstra places no upper bound on it.
func ValidateHeaderProtocolVersion(
	header *DijkstraBlockHeader,
	pp *DijkstraProtocolParameters,
) error {
	supplied := header.Body.ProtoVersion.Major
	expected := uint64(pp.ProtocolVersion.Major)
	if supplied < expected {
		return &HeaderProtVerTooLowError{
			Supplied: supplied,
			Expected: expected,
		}
	}
	return nil
}

// ValidateLeiosAnnouncementSize rejects a header that announces an endorser
// block larger than maxEndorserBlockReferencesSize, matching LeiosEbTooBig in
// leiosContextFreeHeaderChecks (PolyPraos.hs) at ouroboros-consensus 5cc95f4c,
// the revision the rc-2026w41 node runs. The bound is inclusive. pp must be
// the protocol parameters in force at the header's slot.
func ValidateLeiosAnnouncementSize(
	header *DijkstraBlockHeader,
	pp *DijkstraProtocolParameters,
) error {
	_, size, ok := header.LeiosAnnouncement()
	if !ok {
		return nil
	}
	if size > uint64(pp.MaxEndorserBlockReferencesSize) {
		return &LeiosEbTooBigError{
			// The header decoder bounds the announced size to uint32.
			Announced: uint32(size), // #nosec G115
			Maximum:   pp.MaxEndorserBlockReferencesSize,
		}
	}
	return nil
}

// LeiosMinCertificationSlot returns the earliest slot in which a ranking block
// may certify the endorser block announced at announcingSlot: the
// announcement, vote and diffusion periods, with the announcement period
// counted three times, rounded up to whole slots of slotLength. It follows
// minCertificationSlot (Ouroboros/Consensus/Leios/Types.hs) at
// ouroboros-consensus 5cc95f4c.
func LeiosMinCertificationSlot(
	slotLength time.Duration,
	announcementMs, voteMs, diffusionMs uint32,
	announcingSlot uint64,
) (uint64, error) {
	// The reference converts the slot length with slotLengthToMillisec, whole
	// milliseconds, so a finer duration is truncated the same way.
	slotMs := uint64(slotLength.Milliseconds()) // #nosec G115
	if slotLength <= 0 || slotMs == 0 {
		return 0, errors.New("leios certification slot: zero slot length")
	}
	// Three uint32 periods plus two more cannot overflow uint64.
	totalMs := 3*uint64(announcementMs) + uint64(voteMs) +
		uint64(diffusionMs)
	slots := (totalMs + slotMs - 1) / slotMs
	earliest, carry := bits.Add64(announcingSlot, slots, 0)
	if carry != 0 {
		return 0, errors.New("leios certification slot overflows uint64")
	}
	return earliest, nil
}

// leiosAnnouncer is the part of a Dijkstra header the certification timing
// check reads from its predecessor. A chain state may hand back a wrapper
// around the header, so the check does not require the concrete type.
type leiosAnnouncer interface {
	SlotNumber() uint64
	LeiosAnnouncement() (
		hash common.Blake2b256,
		size uint64,
		ok bool,
	)
}

// ValidateLeiosCertificateTiming applies the header checks that depend on the
// immediately preceding header. A header that sets its certificate flag must
// follow a header that announced an endorser block, and must not be earlier
// than LeiosMinCertificationSlot after that announcement. predecessor is the
// header the given one extends, or nil at the chain origin; a pre-Dijkstra
// predecessor announces nothing. pp and slotLength must be those in force at
// the header's slot. These are the LeiosCertWithoutAnnouncement and
// LeiosCertTooYoung rules of leiosHeaderChecks (PolyPraos.hs) at
// ouroboros-consensus 5cc95f4c, which measure the gap from the predecessor's
// slot using the slot length at the checked header's slot.
func ValidateLeiosCertificateTiming(
	header *DijkstraBlockHeader,
	predecessor common.BlockHeader,
	pp *DijkstraProtocolParameters,
	slotLength time.Duration,
) error {
	if certified, _ := header.LeiosCertified(); !certified {
		return nil
	}
	// Only the immediate predecessor counts: the reference chain state keeps
	// one announcement and replaces it on every header, including with
	// nothing.
	if concrete, isConcrete := predecessor.(*DijkstraBlockHeader); isConcrete &&
		concrete == nil {
		return &LeiosCertWithoutAnnouncementError{}
	}
	announcing, ok := predecessor.(leiosAnnouncer)
	if !ok {
		return &LeiosCertWithoutAnnouncementError{}
	}
	if _, _, announced := announcing.LeiosAnnouncement(); !announced {
		return &LeiosCertWithoutAnnouncementError{}
	}
	earliest, err := LeiosMinCertificationSlot(
		slotLength,
		pp.LeiosAnnouncementPeriodLength,
		pp.LeiosVotePeriodLength,
		pp.LeiosDiffusionPeriodLength,
		announcing.SlotNumber(),
	)
	if err != nil {
		return fmt.Errorf(
			"ValidateLeiosCertificateTiming: leios min certification slot: %w",
			err,
		)
	}
	if header.SlotNumber() < earliest {
		return &LeiosCertTooYoungError{
			AnnouncingSlot:  announcing.SlotNumber(),
			Slot:            header.SlotNumber(),
			EarliestAllowed: earliest,
		}
	}
	return nil
}

// ValidateLeiosBlockBody checks the block body against its header: the
// header's certificate flag must match the presence of a Leios certificate, a
// certificate excludes transactions, and no Peras certificate is accepted. A
// header without the Leios extension counts as uncertified. The first two are
// the Leios clauses of blockMatchesHeader (Shelley/Ledger/Block.hs) at
// ouroboros-consensus 5cc95f4c.
func ValidateLeiosBlockBody(block *DijkstraBlock) error {
	return validateLeiosBlockBody(block, false)
}

// ValidateLeiosBlockBodyNodeToClient is ValidateLeiosBlockBody for a block
// received over node-to-client, where a CertRB carries its EB's transactions.
func ValidateLeiosBlockBodyNodeToClient(block *DijkstraBlock) error {
	return validateLeiosBlockBody(block, true)
}

// ValidateLeiosClosureSize rejects a CertRB whose inlined EB transactions
// total more than maxEndorserBlockTxsSize bytes, as the reference node does.
//
// NOTE: maxEndorserBlockExUnits and maxRefScriptSizePerEndorserBlock are not
// checked on purpose. The node only applies them when building an EB, never
// to one it receives, so checking them here could reject a CertRB the node
// accepted. VerifyBlockState logs a warning when the ExUnits total is over.
func ValidateLeiosClosureSize(
	block *DijkstraBlock,
	pparams *DijkstraProtocolParameters,
) error {
	if pparams == nil {
		return errors.New(
			"EB transaction size validation requires Dijkstra protocol parameters",
		)
	}
	total, err := LeiosClosureSize(block)
	if err != nil {
		return fmt.Errorf(
			"ValidateLeiosClosureSize: leios closure size: %w",
			err,
		)
	}
	if total > uint64(pparams.MaxEndorserBlockTxsSize) {
		return &LeiosClosureTooBigError{
			ClosureSize: total,
			Maximum:     pparams.MaxEndorserBlockTxsSize,
		}
	}
	return nil
}

// LeiosClosureSize returns the total size in bytes of a CertRB's inlined EB
// transactions, the value ValidateLeiosClosureSize checks against
// maxEndorserBlockTxsSize.
func LeiosClosureSize(block *DijkstraBlock) (uint64, error) {
	var total uint64
	for _, tx := range block.Transactions() {
		size, err := common.TxSize(tx)
		if err != nil {
			return 0, fmt.Errorf("LeiosClosureSize: common tx size: %w", err)
		}
		// TxSize is a byte length, never negative.
		total += uint64(size) // #nosec G115
	}
	return total, nil
}

func validateLeiosBlockBody(block *DijkstraBlock, allowInlined bool) error {
	var certified bool
	if block.BlockHeader != nil {
		certified, _ = block.BlockHeader.LeiosCertified()
	}
	hasCertificate := block.BlockBody.LeiosCertificate != nil
	if certified != hasCertificate {
		return &LeiosCertificateFlagMismatchError{
			HeaderCertified:    certified,
			BodyHasCertificate: hasCertificate,
		}
	}
	if hasCertificate && !allowInlined &&
		len(block.BlockBody.Transactions) > 0 {
		return &LeiosCertifiedBlockTransactionsError{
			TransactionCount: len(block.BlockBody.Transactions),
		}
	}
	// The reference ledger fails every Peras certificate until Peras is
	// enabled, so even an empty byte string is rejected.
	if block.BlockBody.PerasCertificate != nil {
		return &PerasCertValidationFailedError{
			Certificate: block.BlockBody.PerasCertificate,
		}
	}
	return nil
}
