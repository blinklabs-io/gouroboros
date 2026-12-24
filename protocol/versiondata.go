// Copyright 2023 Blink Labs, LLC.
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

package protocol

import (
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
)

// Diffusion modes
const (
	DiffusionModeInitiatorOnly         = true
	DiffusionModeInitiatorAndResponder = false
)

// Peer sharing modes
const (
	PeerSharingModeNoPeerSharing         = 0
	PeerSharingModePeerSharingPublic     = 1
	PeerSharingModeV11NoPeerSharing      = 0
	PeerSharingModeV11PeerSharingPrivate = 1
	PeerSharingModeV11PeerSharingPublic  = 2
)

// Query modes
const (
	QueryModeDisabled = false
	QueryModeEnabled  = true
)

type VersionData interface {
	NetworkMagic() uint32
	Query() bool
	// NtN only
	DiffusionMode() bool
	PeerSharing() bool
}

type VersionDataNtC9to14 uint32

func NewVersionDataNtC9to14FromCbor(cborData []byte) (VersionData, error) {
	var v VersionDataNtC9to14
	_, err := cbor.Decode(cborData, &v)
	if err != nil {
		err = fmt.Errorf("NewVersionDataNtC9to14FromCbor: cbor decode: %w", err)
	}
	return v, err
}

func (v VersionDataNtC9to14) NetworkMagic() uint32 {
	return uint32(v)
}

func (v VersionDataNtC9to14) DiffusionMode() bool {
	return DiffusionModeInitiatorOnly
}

func (v VersionDataNtC9to14) PeerSharing() bool {
	return false
}

func (v VersionDataNtC9to14) Query() bool {
	return false
}

type VersionDataNtC15andUp struct {
	cbor.StructAsArray
	CborNetworkMagic uint32
	CborQuery        bool
}

func NewVersionDataNtC15andUpFromCbor(cborData []byte) (VersionData, error) {
	var v VersionDataNtC15andUp
	_, err := cbor.Decode(cborData, &v)
	if err != nil {
		err = fmt.Errorf(
			"NewVersionDataNtC15andUpFromCbor: decode VersionDataNtC15andUp: %w",
			err,
		)
	}
	return v, err
}

func (v VersionDataNtC15andUp) NetworkMagic() uint32 {
	return v.CborNetworkMagic
}

func (v VersionDataNtC15andUp) DiffusionMode() bool {
	return DiffusionModeInitiatorOnly
}

func (v VersionDataNtC15andUp) PeerSharing() bool {
	return false
}

func (v VersionDataNtC15andUp) Query() bool {
	return v.CborQuery
}

type VersionDataNtN7to10 struct {
	cbor.StructAsArray
	CborNetworkMagic                       uint32
	CborInitiatorAndResponderDiffusionMode bool
}

func NewVersionDataNtN7to10FromCbor(cborData []byte) (VersionData, error) {
	var v VersionDataNtN7to10
	_, err := cbor.Decode(cborData, &v)
	if err != nil {
		err = fmt.Errorf(
			"NewVersionDataNtN7to10FromCbor: decode VersionDataNtN7to10: %w",
			err,
		)
	}
	return v, err
}

func (v VersionDataNtN7to10) NetworkMagic() uint32 {
	return v.CborNetworkMagic
}

func (v VersionDataNtN7to10) DiffusionMode() bool {
	return v.CborInitiatorAndResponderDiffusionMode
}

func (v VersionDataNtN7to10) PeerSharing() bool {
	return false
}

func (v VersionDataNtN7to10) Query() bool {
	return false
}

type VersionDataNtN11to12 struct {
	cbor.StructAsArray
	CborNetworkMagic                       uint32
	CborInitiatorAndResponderDiffusionMode bool
	CborPeerSharing                        uint
	CborQuery                              bool
}

func NewVersionDataNtN11to12FromCbor(cborData []byte) (VersionData, error) {
	var v VersionDataNtN11to12
	_, err := cbor.Decode(cborData, &v)
	if err != nil {
		err = fmt.Errorf(
			"NewVersionDataNtN11to12FromCbor: decode VersionDataNtN11to12: %w",
			err,
		)
	}
	return v, err
}

func (v VersionDataNtN11to12) NetworkMagic() uint32 {
	return v.CborNetworkMagic
}

func (v VersionDataNtN11to12) DiffusionMode() bool {
	return v.CborInitiatorAndResponderDiffusionMode
}

func (v VersionDataNtN11to12) PeerSharing() bool {
	// V11/V12 advertised three modes: 0 = no peer sharing, 1 = private,
	// 2 = public. Private and public both mean the peer sharing protocol
	// is active, just with different selection policy. V13+ collapsed this
	// to two modes (0 = no, 1 = public), which is why the caller cannot
	// simply compare against a single constant across versions.
	return v.CborPeerSharing != PeerSharingModeV11NoPeerSharing
}

func (v VersionDataNtN11to12) Query() bool {
	return v.CborQuery
}

// NOTE: the format stays the same, but the values for PeerSharing change
type VersionDataNtN13andUp struct {
	VersionDataNtN11to12
}

func NewVersionDataNtN13andUpFromCbor(cborData []byte) (VersionData, error) {
	var v VersionDataNtN13andUp
	if _, err := cbor.Decode(cborData, &v); err != nil {
		return v, fmt.Errorf(
			"NewVersionDataNtN13andUpFromCbor: decode VersionDataNtN13andUp: %w",
			err,
		)
	}
	return v, checkPeerSharingMode(v.CborPeerSharing)
}

// checkPeerSharingMode refuses a peer sharing mode other than none or
// public, the only two from node-to-node version 13 on. The reference
// decoder fails on any other value, so a server refuses it with DecodeError.
func checkPeerSharingMode(mode uint) error {
	if mode > PeerSharingModePeerSharingPublic {
		return fmt.Errorf("peer sharing mode %d out of range", mode)
	}
	return nil
}

func (v VersionDataNtN13andUp) PeerSharing() bool {
	return v.CborPeerSharing >= PeerSharingModePeerSharingPublic
}

func (v VersionDataNtN13andUp) Query() bool {
	return v.VersionDataNtN11to12.Query()
}

// VersionDataNtN16andUp is the five-field node-to-node data with the Peras
// capability flag. It is proposed for versions 16 and 17: a peer on the
// current reference (ouroboros-network 7732e7ec, cardano-diffusion
// NodeToNode/Version.hs) decodes only the data of the highest version both
// sides offer, which is 17 and carries the flag, while a peer on an earlier
// release that stops at 16 decodes the flag from version 16.
type VersionDataNtN16andUp struct {
	cbor.StructAsArray
	CborNetworkMagic                       uint32
	CborInitiatorAndResponderDiffusionMode bool
	CborPeerSharing                        uint
	CborQuery                              bool
	CborPerasSupport                       bool
}

// NewVersionDataNtN16andUpFromCbor decodes the five-field node-to-node data
// of version 17, and of version 16 from a peer that sends the flag there.
func NewVersionDataNtN16andUpFromCbor(cborData []byte) (VersionData, error) {
	var v VersionDataNtN16andUp
	if _, err := cbor.Decode(cborData, &v); err != nil {
		return v, fmt.Errorf(
			"NewVersionDataNtN16andUpFromCbor: decode VersionDataNtN16andUp: %w",
			err,
		)
	}
	return v, checkPeerSharingMode(v.CborPeerSharing)
}

// NewVersionDataNtN16FromCbor decodes node-to-node version 16 data of
// either shape. The reference changed version 16 from five fields to four
// when it moved perasSupport to version 17 (Version.hs: minPerasVersion =
// NodeToNodeV_17, the field is encoded only from that version), so both
// forms exist on the network. A four-field list is returned as
// VersionDataNtN13andUp, without the flag.
func NewVersionDataNtN16FromCbor(cborData []byte) (VersionData, error) {
	count, _, indefinite := cbor.ArrayInfo(cborData)
	if count < 0 {
		return nil, errors.New("node-to-node version 16 data is not an array")
	}
	if indefinite {
		// The field count is not in the header. The typed decoders check it
		// without materializing the fields.
		if v, err := NewVersionDataNtN16andUpFromCbor(cborData); err == nil {
			return v, nil
		}
		if v, err := NewVersionDataNtN13andUpFromCbor(cborData); err == nil {
			return v, nil
		}
		return nil, errors.New(
			"node-to-node version 16 data does not have 4 or 5 fields",
		)
	}
	switch count {
	case 4:
		return NewVersionDataNtN13andUpFromCbor(cborData)
	case 5:
		return NewVersionDataNtN16andUpFromCbor(cborData)
	}
	return nil, fmt.Errorf(
		"node-to-node version 16 data has %d fields, want 4 or 5",
		count,
	)
}

func (v VersionDataNtN16andUp) NetworkMagic() uint32 {
	return v.CborNetworkMagic
}

func (v VersionDataNtN16andUp) DiffusionMode() bool {
	return v.CborInitiatorAndResponderDiffusionMode
}

func (v VersionDataNtN16andUp) PeerSharing() bool {
	return v.CborPeerSharing >= PeerSharingModePeerSharingPublic
}

func (v VersionDataNtN16andUp) Query() bool {
	return v.CborQuery
}

// PerasSupported reports whether the remote node opted into Peras protocols.
func (v VersionDataNtN16andUp) PerasSupported() bool {
	return v.CborPerasSupport
}
