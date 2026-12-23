// Copyright 2025 Blink Labs Software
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
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/protocol/internal/cborpreflight"
	"golang.org/x/crypto/blake2b"
)

// DMQ Message structures following CIP-0137 specification
// https://github.com/cardano-foundation/CIPs/tree/master/CIP-0137

// DmqMessagePayload represents the unsigned message payload for DMQ messages.
//
// A payload decoded in the current CIP-0137 shape keeps the bytes it was
// decoded from: the message ID hashes them, the KES signature covers them,
// and MarshalCBOR emits them unchanged. Call SetCbor(nil) after changing a
// decoded payload's fields, or the old bytes are hashed and sent.
type DmqMessagePayload struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	// MessageID is a legacy alias kept for source compatibility. It is not
	// part of the current CIP-0137 messagePayload CBOR encoding.
	MessageID []byte `cbor:"-"`
	// MessageBody contains the actual message data
	MessageBody []byte
	// KESPeriod is the KES key evolution step period
	KESPeriod uint64
	// ExpiresAt is the Unix timestamp when the message expires
	ExpiresAt uint32
}

// OperationalCertificate represents an SPO's operational certificate used for message authentication.
type OperationalCertificate struct {
	cbor.StructAsArray
	// KESVerificationKey is the 32-byte KES public key
	KESVerificationKey []byte
	// IssueNumber is the certificate issue number (for rotation tracking)
	IssueNumber uint64
	// KESPeriod is the KES period at certificate creation
	KESPeriod uint64
	// ColdSignature is the 64-byte signature by the cold key
	ColdSignature []byte
}

// DmqMessage represents a complete authenticated DMQ message with cryptographic proofs.
type DmqMessage struct {
	cbor.StructAsArray
	// MessageID is the Blake2b-256 hash of the CBOR-encoded payload.
	MessageID []byte
	// Payload is the unsigned message payload
	Payload DmqMessagePayload
	// KESSignature is the 448-byte KES signature over the payload
	KESSignature []byte
	// OperationalCertificate contains the KES certificate and cold signature
	OperationalCertificate OperationalCertificate
	// ColdVerificationKey is the 32-byte SPO cold public key
	ColdVerificationKey []byte
}

// MarshalCBOR returns the bytes the payload was decoded from, if any, and
// otherwise encodes it in the current CIP-0137 shape:
// [messageBody, kesPeriod, expiresAt]. dmq-node signs, hashes and relays a
// payload's bytes as received, so a decoded payload is never re-encoded.
func (p DmqMessagePayload) MarshalCBOR() ([]byte, error) {
	if raw := p.Cbor(); raw != nil {
		return raw, nil
	}
	return cbor.Encode([]any{
		p.MessageBody,
		p.KESPeriod,
		p.ExpiresAt,
	})
}

// UnmarshalCBOR decodes both the current payload shape and the legacy V1
// implementation shape, which included messageId inside messagePayload.
func (p *DmqMessagePayload) UnmarshalCBOR(data []byte) error {
	var current struct {
		cbor.StructAsArray
		MessageBody []byte
		KESPeriod   uint64
		ExpiresAt   uint32
	}
	if _, err := cbor.Decode(data, &current); err == nil {
		if err := checkMessageBodySize(current.MessageBody); err != nil {
			return fmt.Errorf(
				"DmqMessagePayload.UnmarshalCBOR: check message body size: %w",
				err,
			)
		}
		p.MessageID = nil
		p.MessageBody = current.MessageBody
		p.KESPeriod = current.KESPeriod
		p.ExpiresAt = current.ExpiresAt
		p.SetCbor(data)
		return nil
	}

	var legacy struct {
		cbor.StructAsArray
		MessageID   []byte
		MessageBody []byte
		KESPeriod   uint64
		ExpiresAt   uint32
	}
	if _, err := cbor.Decode(data, &legacy); err != nil {
		return fmt.Errorf(
			"DmqMessagePayload.UnmarshalCBOR: cbor decode: %w",
			err,
		)
	}
	if err := checkMessageBodySize(legacy.MessageBody); err != nil {
		return fmt.Errorf(
			"DmqMessagePayload.UnmarshalCBOR: check message body size: %w",
			err,
		)
	}
	p.MessageID = legacy.MessageID
	p.MessageBody = legacy.MessageBody
	p.KESPeriod = legacy.KESPeriod
	p.ExpiresAt = legacy.ExpiresAt
	// The legacy shape carries the message ID inside the payload, so its
	// bytes are not the payload the ID and signature cover.
	p.SetCbor(nil)
	return nil
}

// checkMessageBodySize refuses a body outside [MinMessageBodySize,
// MaxMessageBodySize]. dmq-node checks it while decoding (Codec.hs
// decodeBody), before any other check, so a node-to-node peer that sends
// one is disconnected even when the message has also expired.
func checkMessageBodySize(body []byte) error {
	if n := len(body); n < MinMessageBodySize || n > MaxMessageBodySize {
		return fmt.Errorf(
			"%w: %d bytes, want %d to %d",
			ErrMessageBodySize,
			n,
			MinMessageBodySize,
			MaxMessageBodySize,
		)
	}
	return nil
}

// MarshalCBOR encodes the message using the current CIP-0137 shape:
// [messageId, messagePayload, kesSignature, operationalCertificate,
// coldVerificationKey].
func (m DmqMessage) MarshalCBOR() ([]byte, error) {
	msgID := m.ID()
	if len(msgID) == 0 {
		var err error
		msgID, err = ComputeDmqMessageID(m.Payload)
		if err != nil {
			return nil, fmt.Errorf(
				"DmqMessage.MarshalCBOR: compute dmq message id: %w",
				err,
			)
		}
	}
	return cbor.Encode([]any{
		msgID,
		m.Payload,
		m.KESSignature,
		m.OperationalCertificate,
		m.ColdVerificationKey,
	})
}

// UnmarshalCBOR decodes both the current CIP-0137 message shape and the
// legacy V1 implementation shape, which encoded [payload, signature, opcert,
// coldKey] and kept messageId inside payload.
func (m *DmqMessage) UnmarshalCBOR(data []byte) error {
	var current struct {
		cbor.StructAsArray
		MessageID              []byte
		Payload                DmqMessagePayload
		KESSignature           []byte
		OperationalCertificate OperationalCertificate
		ColdVerificationKey    []byte
	}
	_, err := cbor.Decode(data, &current)
	if errors.Is(err, ErrMessageBodySize) {
		if err != nil {
			err = fmt.Errorf("DmqMessage.UnmarshalCBOR: cbor decode: %w", err)
		}
		return err
	}
	if err == nil {
		m.MessageID = current.MessageID
		m.Payload = current.Payload
		m.Payload.MessageID = current.MessageID
		m.KESSignature = current.KESSignature
		m.OperationalCertificate = current.OperationalCertificate
		m.ColdVerificationKey = current.ColdVerificationKey
		return nil
	}

	var legacy struct {
		cbor.StructAsArray
		Payload                DmqMessagePayload
		KESSignature           []byte
		OperationalCertificate OperationalCertificate
		ColdVerificationKey    []byte
	}
	if _, err := cbor.Decode(data, &legacy); err != nil {
		return fmt.Errorf("DmqMessage.UnmarshalCBOR: cbor decode: %w", err)
	}
	m.MessageID = legacy.Payload.MessageID
	m.Payload = legacy.Payload
	m.KESSignature = legacy.KESSignature
	m.OperationalCertificate = legacy.OperationalCertificate
	m.ColdVerificationKey = legacy.ColdVerificationKey
	return nil
}

// ID returns the message id, accepting Payload.MessageID as a legacy alias.
func (m *DmqMessage) ID() []byte {
	if len(m.MessageID) > 0 {
		return m.MessageID
	}
	return m.Payload.MessageID
}

// SetMessageID updates both the current field and the legacy payload alias.
func (m *DmqMessage) SetMessageID(messageID []byte) {
	m.MessageID = cloneBytes(messageID)
	m.Payload.MessageID = cloneBytes(messageID)
}

// SetComputedMessageID computes and stores the CIP-0137 message id.
func (m *DmqMessage) SetComputedMessageID() error {
	messageID, err := ComputeDmqMessageID(m.Payload)
	if err != nil {
		return fmt.Errorf(
			"DmqMessage.SetComputedMessageID: compute dmq message id: %w",
			err,
		)
	}
	m.SetMessageID(messageID)
	return nil
}

// ComputeDmqMessageID returns Blake2b-256(cbor(messagePayload)), over the
// payload's decoded bytes when it has them.
func ComputeDmqMessageID(payload DmqMessagePayload) ([]byte, error) {
	payload.MessageID = nil
	payloadCbor, err := cbor.Encode(payload)
	if err != nil {
		return nil, fmt.Errorf(
			"ComputeDmqMessageID: encode DmqMessagePayload: %w",
			err,
		)
	}
	sum := blake2b.Sum256(payloadCbor)
	return cloneBytes(sum[:]), nil
}

// MarshalDmqMessageLegacyCBOR encodes the legacy V1 wire shape used before
// CIP-0137 moved messageId from messagePayload to message.
func MarshalDmqMessageLegacyCBOR(msg DmqMessage) ([]byte, error) {
	legacyPayload := struct {
		cbor.StructAsArray
		MessageID   []byte
		MessageBody []byte
		KESPeriod   uint64
		ExpiresAt   uint32
	}{
		MessageID:   msg.ID(),
		MessageBody: msg.Payload.MessageBody,
		KESPeriod:   msg.Payload.KESPeriod,
		ExpiresAt:   msg.Payload.ExpiresAt,
	}
	legacyMessage := struct {
		cbor.StructAsArray
		Payload                any
		KESSignature           []byte
		OperationalCertificate OperationalCertificate
		ColdVerificationKey    []byte
	}{
		Payload:                legacyPayload,
		KESSignature:           msg.KESSignature,
		OperationalCertificate: msg.OperationalCertificate,
		ColdVerificationKey:    msg.ColdVerificationKey,
	}
	return cbor.Encode(legacyMessage)
}

func cloneBytes(src []byte) []byte {
	if src == nil {
		return nil
	}
	ret := make([]byte, len(src))
	copy(ret, src)
	return ret
}

// MessageIDAndSize represents a message identifier with its serialized size in bytes.
type MessageIDAndSize struct {
	cbor.StructAsArray
	// MessageID is the unique message identifier
	MessageID []byte
	// SizeInBytes is the total size of the serialized message
	SizeInBytes uint32
}

// IsValid reports whether the message has not yet expired at the current
// time. See IsValidAt.
func (m *DmqMessage) IsValid() bool {
	return m.IsValidAt(time.Now())
}

// IsValidAt reports whether the message is still held at time t: true while
// t is strictly before its expiresAt, compared at t's full precision. This is
// when dmq-node's mempool drops a message (expiresAt <= now), which is one
// instant earlier than TTLValidator, whose admission rule accepts a message
// arriving exactly at its expiresAt.
func (m *DmqMessage) IsValidAt(t time.Time) bool {
	return t.Before(time.Unix(int64(m.Payload.ExpiresAt), 0))
}

// RejectReason provides information about why a submitted message was rejected.
// Implementations must support the following reason types via RejectReasonType().
type RejectReason interface {
	// RejectReasonType returns the reason code (0-3)
	RejectReasonType() uint8
}

// InvalidReason indicates the message failed validation checks.
type InvalidReason struct {
	// Message describes the validation error
	Message string
}

// RejectReasonType returns 0 for invalid reason
func (r InvalidReason) RejectReasonType() uint8 {
	return 0
}

// AlreadyReceivedReason indicates the message was already received and processed.
type AlreadyReceivedReason struct{}

// RejectReasonType returns 1 for already received reason
func (r AlreadyReceivedReason) RejectReasonType() uint8 {
	return 1
}

// ExpiredReason indicates the message's TTL has passed.
type ExpiredReason struct{}

// RejectReasonType returns 2 for expired reason
func (r ExpiredReason) RejectReasonType() uint8 {
	return 2
}

// OtherReason indicates some other rejection cause not covered by the standard reasons.
type OtherReason struct {
	// Message describes the other rejection reason
	Message string
}

// RejectReasonType returns 3 for other reason
func (r OtherReason) RejectReasonType() uint8 {
	return 3
}

// RejectReasonData is a concrete, CBOR-marshalable representation of a reject reason.
// It encodes as an array [type, message?] where type is 0..3 and message is optional.
type RejectReasonData struct {
	cbor.StructAsArray
	Type    uint8
	Message string
}

// RejectReasonType implements the RejectReason interface.
func (r RejectReasonData) RejectReasonType() uint8 {
	return r.Type
}

// ToRejectReasonData converts any RejectReason implementation into a concrete RejectReasonData.
func ToRejectReasonData(rr RejectReason) (RejectReasonData, error) {
	if rr == nil {
		return RejectReasonData{}, errors.New("reject reason is nil")
	}
	switch v := rr.(type) {
	case InvalidReason:
		return RejectReasonData{Type: 0, Message: v.Message}, nil
	case AlreadyReceivedReason:
		return RejectReasonData{Type: 1}, nil
	case ExpiredReason:
		return RejectReasonData{Type: 2}, nil
	case OtherReason:
		return RejectReasonData{Type: 3, Message: v.Message}, nil
	case RejectReasonData:
		if v.Type > 3 {
			return RejectReasonData{}, fmt.Errorf(
				"reject reason type out of range: %d",
				v.Type,
			)
		}
		return v, nil
	case *InvalidReason:
		if v == nil {
			return RejectReasonData{}, errors.New("reject reason is nil")
		}
		return RejectReasonData{Type: 0, Message: v.Message}, nil
	case *AlreadyReceivedReason:
		if v == nil {
			return RejectReasonData{}, errors.New("reject reason is nil")
		}
		return RejectReasonData{Type: 1}, nil
	case *ExpiredReason:
		if v == nil {
			return RejectReasonData{}, errors.New("reject reason is nil")
		}
		return RejectReasonData{Type: 2}, nil
	case *OtherReason:
		if v == nil {
			return RejectReasonData{}, errors.New("reject reason is nil")
		}
		return RejectReasonData{Type: 3, Message: v.Message}, nil
	case *RejectReasonData:
		if v == nil {
			return RejectReasonData{}, errors.New("reject reason is nil")
		}
		return ToRejectReasonData(*v)
	default:
		return RejectReasonData{}, fmt.Errorf("unsupported reject reason type %T", rr)
	}
}

// MarshalCBOR encodes RejectReasonData as [type, message] for the invalid and
// other reasons and as [type] alone for already-received and expired, which
// carry no message. A CIP-0137 peer decodes those two only without one.
func (r RejectReasonData) MarshalCBOR() ([]byte, error) {
	switch r.Type {
	case 1, 2:
		return cbor.Encode([]any{r.Type})
	default:
		return cbor.Encode([]any{r.Type, r.Message})
	}
}

// UnmarshalCBOR decodes a CBOR array [type, message?] back into RejectReasonData.
func (r *RejectReasonData) UnmarshalCBOR(data []byte) error {
	if r == nil {
		return errors.New("cannot unmarshal CBOR into nil RejectReasonData")
	}
	// Check the [type, message?] shape before decoding any element, so a
	// peer-declared count cannot size an allocation.
	items, err := cborpreflight.ArrayItems(data, 2, "RejectReasonData")
	if err != nil {
		return fmt.Errorf(
			"RejectReasonData.UnmarshalCBOR: failed to decode RejectReasonData: %w",
			err,
		)
	}
	if len(items) < 1 {
		return fmt.Errorf(
			"RejectReasonData array must have at least 1 element (type), got %d",
			len(items),
		)
	}

	// Checking the major type (0 is an unsigned integer) keeps the decoder
	// from accepting anything that merely converts to the Go type, such as a
	// bignum type or a tagged message.
	if items[0][0]&cbor.CborTypeMask != 0 {
		return errors.New("RejectReasonData type must be uint")
	}
	var typeVal uint64
	if _, err := cbor.Decode(items[0], &typeVal); err != nil {
		return fmt.Errorf(
			"RejectReasonData.UnmarshalCBOR: failed to decode RejectReasonData type: %w",
			err,
		)
	}
	if typeVal > 3 {
		return fmt.Errorf("RejectReasonData type out of range: %d", typeVal)
	}

	message := ""
	if len(items) > 1 && !isCborNullOrUndefined(items[1]) {
		if items[1][0]&cbor.CborTypeMask != cbor.CborTypeTextString {
			return errors.New("RejectReasonData message must be string or nil")
		}
		if _, err := cbor.Decode(items[1], &message); err != nil {
			return fmt.Errorf(
				"failed to decode RejectReasonData message: %w",
				err,
			)
		}
	}
	r.Type = uint8(typeVal)
	r.Message = message
	return nil
}

func isCborNullOrUndefined(data []byte) bool {
	return len(data) == 1 && (data[0] == 0xf6 || data[0] == 0xf7)
}

// FromRejectReasonData converts RejectReasonData back to a concrete public API type.
// This is used during decoding to reconstruct the public RejectReason interface type.
func FromRejectReasonData(data RejectReasonData) (RejectReason, error) {
	switch data.Type {
	case 0:
		return InvalidReason{Message: data.Message}, nil
	case 1:
		return AlreadyReceivedReason{}, nil
	case 2:
		return ExpiredReason{}, nil
	case 3:
		return OtherReason{Message: data.Message}, nil
	default:
		return nil, fmt.Errorf("unknown reject reason type: %d", data.Type)
	}
}
