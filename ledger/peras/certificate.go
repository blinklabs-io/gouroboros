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

// Package peras implements the Peras V1 certificate carried in the Dijkstra
// block body: its CBOR encoding and its verification against a weighted
// Fait-Accompli with local sortition (wFA^LS) voting committee.
//
// The certificate, committee selection, local sortition and BLS12-381
// scheme follow the Peras implementation in ouroboros-consensus. It is
// independent of protocol/perasvotes, which tracks an earlier CIP-0140 draft.
package peras

import (
	"errors"
	"fmt"
	"math"

	"github.com/blinklabs-io/gouroboros/cbor"
)

const (
	// SignatureSize is the size of a compressed BLS12-381 G1 signature.
	SignatureSize = 48
	// BlockHashSize is the size of a boosted block hash.
	BlockHashSize = 32
)

// VRFOutput is the BLS signature a non-persistent voter produces as its
// local sortition eligibility proof.
type VRFOutput [SignatureSize]byte

// BoostedBlock is the block a certificate boosts. A zero IsOrigin value
// means a real block identified by Slot and Hash.
type BoostedBlock struct {
	// IsOrigin marks the genesis point, which has no slot or hash.
	IsOrigin bool
	Slot     uint64
	Hash     [BlockHashSize]byte
}

// Voters is the compact voter set of a certificate: the seat indices that
// voted, in strictly ascending order, and the VRF outputs of the
// non-persistent voters. The last len(NonPersistent) seats are the
// non-persistent voters, in the same order as their VRF outputs; every
// earlier seat is a persistent voter.
type Voters struct {
	Seats         []uint16
	NonPersistent []VRFOutput
}

// Voter is one entry of a certificate's voter set.
type Voter struct {
	Seat uint16
	// Proof is nil for a persistent voter and the VRF output for a
	// non-persistent one.
	Proof *VRFOutput
}

// All returns the voters in ascending seat order.
func (v Voters) All() []Voter {
	out := make([]Voter, len(v.Seats))
	firstNonPersistent := len(v.Seats) - len(v.NonPersistent)
	for i, seat := range v.Seats {
		out[i].Seat = seat
		if i >= firstNonPersistent {
			out[i].Proof = &v.NonPersistent[i-firstNonPersistent]
		}
	}
	return out
}

// Certificate is a Peras V1 certificate:
//
//	peras_cert = [ round_no : uint .size 8
//	             , boosted_block : [] / [[slot : uint .size 8, hash : bytes .size 32]]
//	             , voters : [ bitmap : [max_seat : uint .size 2, bits : bytes]
//	                        , non_persistent : [* vrf_output : bytes .size 48] ]
//	             , signature : bytes .size 48 ]
//
// The non_persistent list is an indefinite-length array. The Dijkstra block
// body carries these bytes in its peras_certificate field.
type Certificate struct {
	cbor.DecodeStoreCbor
	RoundNo      uint64
	BoostedBlock BoostedBlock
	Voters       Voters
	// Signature is the aggregate BLS signature over the round and boosted
	// block, made by every voter's signing key.
	Signature [SignatureSize]byte
}

// DecodeCertificate decodes a complete Peras certificate and keeps the
// original bytes available through Cbor.
func DecodeCertificate(data []byte) (*Certificate, error) {
	c := &Certificate{}
	if err := c.UnmarshalCBOR(data); err != nil {
		return nil, err
	}
	return c, nil
}

// UnmarshalCBOR decodes a complete Peras certificate and stores the original
// bytes. Input with trailing bytes is rejected.
func (c *Certificate) UnmarshalCBOR(data []byte) error {
	r := &reader{data: data}
	var decoded Certificate
	if err := decoded.decode(r); err != nil {
		return err
	}
	if err := r.done(); err != nil {
		return err
	}
	decoded.SetCbor(data)
	*c = decoded
	return nil
}

func (c *Certificate) decode(r *reader) error {
	if err := r.arrayLen(4); err != nil {
		return err
	}
	var err error
	if c.RoundNo, err = r.uint(64); err != nil {
		return err
	}
	if err = c.BoostedBlock.decode(r); err != nil {
		return err
	}
	if c.Voters, err = decodeVoters(r); err != nil {
		return err
	}
	sig, err := r.bytesOf(SignatureSize)
	if err != nil {
		return err
	}
	copy(c.Signature[:], sig)
	return nil
}

func (b *BoostedBlock) decode(r *reader) error {
	n, err := r.arrayLenAny()
	if err != nil {
		return err
	}
	switch n {
	case 0:
		b.IsOrigin = true
		return nil
	case 1:
	default:
		return r.fail("boosted block option has %d elements", n)
	}
	if err := r.arrayLen(2); err != nil {
		return err
	}
	if b.Slot, err = r.uint(64); err != nil {
		return err
	}
	hash, err := r.bytesOf(BlockHashSize)
	if err != nil {
		return err
	}
	copy(b.Hash[:], hash)
	return nil
}

func decodeVoters(r *reader) (v Voters, err error) {
	if err := r.arrayLen(2); err != nil {
		return v, err
	}
	// bitmap: [max_seat, bits]
	if err := r.arrayLen(2); err != nil {
		return v, err
	}
	raw, err := r.uint(16)
	if err != nil {
		return v, err
	}
	maxSeat := int(raw & math.MaxUint16)
	bits, err := r.byteString()
	if err != nil {
		return v, err
	}
	if len(bits) != maxSeat/8+1 {
		return v, r.fail(
			"bitmap has %d bytes, want %d for max seat %d",
			len(bits),
			maxSeat/8+1,
			maxSeat,
		)
	}
	// Bits above the logical upper bound are ignored, as the reference
	// bitmap does.
	for i := 0; i <= maxSeat; i++ {
		if bits[i/8]&(1<<(i%8)) != 0 {
			v.Seats = append(v.Seats, uint16(i&math.MaxUint16))
		}
	}
	// non-persistent VRF outputs: indefinite-length array
	if err := r.indefiniteArrayStart(); err != nil {
		return v, err
	}
	for !r.atBreak() {
		proof, err := r.bytesOf(SignatureSize)
		if err != nil {
			return v, err
		}
		var out VRFOutput
		copy(out[:], proof)
		v.NonPersistent = append(v.NonPersistent, out)
	}
	if len(v.Seats) == 0 {
		return v, r.fail("empty voters bitmap")
	}
	if len(v.NonPersistent) > len(v.Seats) {
		return v, r.fail(
			"%d non-persistent proofs for %d voters",
			len(v.NonPersistent),
			len(v.Seats),
		)
	}
	return v, nil
}

// MarshalCBOR returns the original bytes when the certificate was decoded
// from CBOR, and otherwise the canonical encoding.
func (c Certificate) MarshalCBOR() ([]byte, error) {
	if raw := c.Cbor(); raw != nil {
		return raw, nil
	}
	return c.encode()
}

var errUnencodableCertificate = errors.New("unencodable Peras certificate")

func (c *Certificate) encode() ([]byte, error) {
	if err := c.Voters.validate(); err != nil {
		return nil, err
	}
	out := appendHead(nil, cborMajorArray, 4)
	out = appendHead(out, cborMajorUint, c.RoundNo)
	if c.BoostedBlock.IsOrigin {
		out = appendHead(out, cborMajorArray, 0)
	} else {
		out = appendHead(out, cborMajorArray, 1)
		out = appendHead(out, cborMajorArray, 2)
		out = appendHead(out, cborMajorUint, c.BoostedBlock.Slot)
		out = appendBytes(out, c.BoostedBlock.Hash[:])
	}
	maxSeat := c.Voters.Seats[len(c.Voters.Seats)-1]
	bits := make([]byte, int(maxSeat)/8+1)
	for _, seat := range c.Voters.Seats {
		bits[seat/8] |= 1 << (seat % 8)
	}
	out = appendHead(out, cborMajorArray, 2)
	out = appendHead(out, cborMajorArray, 2)
	out = appendHead(out, cborMajorUint, uint64(maxSeat))
	out = appendBytes(out, bits)
	out = append(out, 0x9f)
	for i := range c.Voters.NonPersistent {
		out = appendBytes(out, c.Voters.NonPersistent[i][:])
	}
	out = append(out, 0xff)
	out = appendBytes(out, c.Signature[:])
	return out, nil
}

func (v Voters) validate() error {
	if len(v.Seats) == 0 {
		return fmt.Errorf("%w: no voters", errUnencodableCertificate)
	}
	if len(v.NonPersistent) > len(v.Seats) {
		return fmt.Errorf(
			"%w: %d non-persistent proofs for %d voters",
			errUnencodableCertificate,
			len(v.NonPersistent),
			len(v.Seats),
		)
	}
	for i := 1; i < len(v.Seats); i++ {
		if v.Seats[i] <= v.Seats[i-1] {
			return fmt.Errorf(
				"%w: seats not strictly ascending",
				errUnencodableCertificate,
			)
		}
	}
	return nil
}
