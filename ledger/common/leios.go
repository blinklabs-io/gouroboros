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
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
)

const LeiosBlsSignatureSize = 48

// MaxLeiosCommitteeSize is the largest Leios committee a signer bitfield can
// address. cardano-ledger derives its decode-time ceiling from the same value
// (Cardano.Ledger.Binary.Decoding.DecCBOR.maxLeiosCertSignersBytes), which the
// generated Dijkstra CDDL emits as `signers : bytes .size (0 .. 8192)` with the
// comment "bitfield with up to 65536 entries".
const MaxLeiosCommitteeSize = 65536

// MaxLeiosSignerBitfieldSize is the largest signer bitfield, in bytes, that any
// legal Leios committee can occupy. It bounds the field at decode; the exact
// length still depends on the committee and is checked by
// ValidateLeiosSignerBitfield once that size is known.
const MaxLeiosSignerBitfieldSize = MaxLeiosCommitteeSize / 8

// ErrDecodeBoundExceeded marks a decode failure where the wire layout was
// read in full and a value exceeded a bound the CDDL sets on it (a collection
// length or an integer width). Such a failure is a validation verdict on a
// representable block, not an unreadable layout, so callers that tell the
// two apart must not route the block around it.
var ErrDecodeBoundExceeded = errors.New("CDDL bound exceeded")

// ErrDecodeNotAccepted marks a decode failure where the wire layout was read
// in full and holds an encoding cardano-ledger does not decode at that
// position: a misplaced CBOR tag, a reward address as an output address, or
// a reference script language the era does not know. Like
// ErrDecodeBoundExceeded, it is a verdict on a representable block.
var ErrDecodeNotAccepted = errors.New("encoding not accepted by the ledger")

// LeiosSignerBitfieldTooLargeError reports a Leios signer bitfield that is
// larger than any addressable committee, and so cannot be interpreted.
type LeiosSignerBitfieldTooLargeError struct {
	Size int
	Max  int
}

func (e *LeiosSignerBitfieldTooLargeError) Error() string {
	return fmt.Sprintf(
		"leios signer bitfield of %d bytes exceeds the maximum of %d",
		e.Size,
		e.Max,
	)
}

// Is reports the bound-violation class to errors.Is.
func (e *LeiosSignerBitfieldTooLargeError) Is(target error) bool {
	return target == ErrDecodeBoundExceeded
}

// ValidateLeiosSignerBitfieldSize enforces the CDDL bound on a signer bitfield
// without reference to a committee size.
func ValidateLeiosSignerBitfieldSize(signers []byte) error {
	if len(signers) > MaxLeiosSignerBitfieldSize {
		return &LeiosSignerBitfieldTooLargeError{
			Size: len(signers),
			Max:  MaxLeiosSignerBitfieldSize,
		}
	}
	return nil
}

// LeiosVoteId names a vote by its election slot and voter. A seat votes once
// per election slot, whichever announcement it votes for, so the pair names
// at most one vote the reference keeps.
type LeiosVoteId struct {
	cbor.StructAsArray
	SlotNo  uint64
	VoterId uint64
}

// LeiosVote is a CIP-0164 vote, [announcing_rb_hash, voter_id,
// vote_signature]: the voter's seat index in the epoch's committee and its
// BLS signature over the announcing ranking block's hash. The election slot
// is the announcing block's, which the consumer resolves. VoterId is 16 bits,
// as the reference decodes it (ouroboros-consensus Leios.Types
// decodeLeiosVote), since a committee has at most 65536 seats.
type LeiosVote struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	AnnouncingRbHash Blake2b256
	VoterId          uint16
	VoteSignature    []byte
}

// LeiosLegacyVote is the vote shape of earlier CIP-0164 drafts,
// [slot, eb_hash, voter_id, signature], still accepted in LeiosNotify vote
// offers from peers that send it.
type LeiosLegacyVote struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	SlotNo            uint64
	EndorserBlockHash Blake2b256
	VoterId           uint64
	VoteSignature     []byte
}

func (v LeiosLegacyVote) MarshalCBOR() ([]byte, error) {
	if raw := v.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	return cbor.Encode([]any{
		v.SlotNo,
		v.EndorserBlockHash,
		v.VoterId,
		v.VoteSignature,
	})
}

func (v *LeiosLegacyVote) UnmarshalCBOR(cborData []byte) error {
	type tLeiosLegacyVote LeiosLegacyVote
	var tmp tLeiosLegacyVote
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"LeiosLegacyVote.UnmarshalCBOR: decode tLeiosLegacyVote: %w",
			err,
		)
	}
	if err := LeiosLegacyVote(tmp).Validate(); err != nil {
		return fmt.Errorf("LeiosLegacyVote.UnmarshalCBOR: validate: %w", err)
	}
	*v = LeiosLegacyVote(tmp)
	v.SetCbor(cborData)
	return nil
}

func (v LeiosLegacyVote) Validate() error {
	return ValidateLeiosSignature(
		"LeiosLegacyVote: VoteSignature",
		v.VoteSignature,
	)
}

// LeiosPrototypeVote is the current prototype vote wire shape. Its signature
// covers AnnouncingRbHash: the reference node signs the hash's raw 32 bytes,
// while the rc-2026w41 prototype signs the hash's CBOR encoding (see
// DijkstraLeiosCertificateMessage). Slot and endorser-block identity are
// resolved from the announcing ranking block by the consumer.
type LeiosPrototypeVote struct {
	cbor.StructAsArray
	AnnouncingRbHash Blake2b256
	VoterId          uint64
	VoteSignature    []byte
}

func (v *LeiosPrototypeVote) UnmarshalCBOR(cborData []byte) error {
	type tLeiosPrototypeVote LeiosPrototypeVote
	var tmp tLeiosPrototypeVote
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"LeiosPrototypeVote.UnmarshalCBOR: decode tLeiosPrototypeVote: %w",
			err,
		)
	}
	if err := LeiosPrototypeVote(tmp).Validate(); err != nil {
		return fmt.Errorf("LeiosPrototypeVote.UnmarshalCBOR: validate: %w", err)
	}
	*v = LeiosPrototypeVote(tmp)
	return nil
}

func (v LeiosPrototypeVote) Validate() error {
	return ValidateLeiosSignature(
		"LeiosPrototypeVote: VoteSignature",
		v.VoteSignature,
	)
}

func (v LeiosVote) MarshalCBOR() ([]byte, error) {
	if raw := v.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	return cbor.Encode([]any{
		v.AnnouncingRbHash,
		v.VoterId,
		v.VoteSignature,
	})
}

func (v *LeiosVote) UnmarshalCBOR(cborData []byte) error {
	type tLeiosVote LeiosVote
	var tmp tLeiosVote
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf("LeiosVote.UnmarshalCBOR: decode tLeiosVote: %w", err)
	}
	if err := LeiosVote(tmp).Validate(); err != nil {
		return fmt.Errorf("LeiosVote.UnmarshalCBOR: validate: %w", err)
	}
	*v = LeiosVote(tmp)
	v.SetCbor(cborData)
	return nil
}

func (v LeiosVote) Validate() error {
	return ValidateLeiosSignature("LeiosVote: VoteSignature", v.VoteSignature)
}

// LeiosEbCertificate is the CIP-0164 EB certificate payload shape used by
// Leios vote aggregation helpers. It is intentionally separate from Dijkstra
// block certificate slots: the generated Dijkstra CDDL currently defines
// leios_cert = [] and peras_cert = [], implemented by ledger/dijkstra.
type LeiosEbCertificate struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	SlotNo              uint64
	EndorserBlockHash   Blake2b256
	Signers             []byte
	AggregatedSignature []byte
}

func (c LeiosEbCertificate) MarshalCBOR() ([]byte, error) {
	if raw := c.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	return cbor.Encode([]any{
		c.SlotNo,
		c.EndorserBlockHash,
		c.Signers,
		c.AggregatedSignature,
	})
}

func (c *LeiosEbCertificate) UnmarshalCBOR(
	cborData []byte,
) error {
	type tLeiosEbCertificate LeiosEbCertificate
	var tmp tLeiosEbCertificate
	if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"LeiosEbCertificate.UnmarshalCBOR: decode tLeiosEbCertificate: %w",
			err,
		)
	}
	if err := ValidateLeiosSignature(
		"LeiosEbCertificate: AggregatedSignature",
		tmp.AggregatedSignature,
	); err != nil {
		return err
	}
	if err := ValidateLeiosSignerBitfieldSize(tmp.Signers); err != nil {
		return fmt.Errorf(
			"LeiosEbCertificate.UnmarshalCBOR: validate leios signer bitfield size: %w",
			err,
		)
	}
	*c = LeiosEbCertificate(tmp)
	c.SetCbor(cborData)
	return nil
}

// Validate checks committee-dependent fields that cannot be verified from CBOR
// alone.
func (c *LeiosEbCertificate) Validate(committeeSize uint64) error {
	if err := ValidateLeiosSignature(
		"LeiosEbCertificate: AggregatedSignature",
		c.AggregatedSignature,
	); err != nil {
		return fmt.Errorf(
			"LeiosEbCertificate.Validate: validate leios signature: %w",
			err,
		)
	}
	return ValidateLeiosSignerBitfield(c.Signers, committeeSize)
}

func (c *LeiosEbCertificate) Signer(voterId uint64) bool {
	return LeiosSignerBit(c.Signers, voterId)
}

// GetAggregatedSignature returns the aggregated vote signature as a byte slice.
func (c *LeiosEbCertificate) GetAggregatedSignature() []byte {
	return c.AggregatedSignature
}

// SetAggregatedSignature sets the aggregated vote signature from a byte slice
// and validates it meets the 48-byte BLS signature requirement per CIP-0164.
func (c *LeiosEbCertificate) SetAggregatedSignature(sig []byte) error {
	if err := ValidateLeiosSignature(
		"LeiosEbCertificate: AggregatedSignature",
		sig,
	); err != nil {
		return fmt.Errorf(
			"LeiosEbCertificate.SetAggregatedSignature: validate leios signature: %w",
			err,
		)
	}
	c.AggregatedSignature = sig
	c.SetCbor(nil)
	return nil
}

// ValidateLeiosSignature checks a vote or certificate signature field: a
// 48-byte BLS signature, or a CIP-0206 signature object of a post-quantum
// scheme. A compressed BLS point always has its top bit set, so it never
// starts with the object version byte and the two forms cannot be confused.
// Which form a network accepts is the verifier's decision.
func ValidateLeiosSignature(name string, sig []byte) error {
	if pqcrypto.IsSignatureObject(sig) {
		return nil
	}
	if len(sig) != LeiosBlsSignatureSize {
		return fmt.Errorf(
			"%s must be %d bytes (BLS signature), got %d",
			name,
			LeiosBlsSignatureSize,
			len(sig),
		)
	}
	return nil
}

func LeiosSignerBitfieldSize(committeeSize uint64) uint64 {
	return (committeeSize + 7) / 8
}

// ValidateLeiosSignerBitfield checks that signers is exactly
// LeiosSignerBitfieldSize(committeeSize) bytes. Bits at or beyond the committee
// size are padding and are deliberately not inspected: the reference collects
// the signer set with only the bit indices below the committee size
// (Cardano.Crypto.Leios), so a certificate that sets them still verifies.
func ValidateLeiosSignerBitfield(signers []byte, committeeSize uint64) error {
	expectedLen := LeiosSignerBitfieldSize(committeeSize)
	if uint64(len(signers)) != expectedLen {
		return fmt.Errorf(
			"leios signer bitfield must be %d bytes for committee size %d, got %d",
			expectedLen,
			committeeSize,
			len(signers),
		)
	}
	return nil
}

func LeiosSignerBit(signers []byte, voterId uint64) bool {
	byteIdx := voterId / 8
	if byteIdx >= uint64(len(signers)) {
		return false
	}
	bitIdx := 7 - voterId%8
	return signers[byteIdx]&(1<<bitIdx) != 0
}
