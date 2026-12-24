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

package blockfetch

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

// ReceiveFailure identifies the native boundary that rejected a received body.
type ReceiveFailure uint8

const (
	ReceiveFailureNone ReceiveFailure = iota
	ReceiveFailureProtocol
	ReceiveFailureWrapper
	ReceiveFailureDecode
	ReceiveFailureHeader
	ReceiveFailureRange
	ReceiveFailureShutdown
	ReceiveFailureConsumer
	ReceiveFailureCompression
	ReceiveFailureInterrupted
)

// ReceiveRecord retains one body or compressed frame without retaining payload
// bytes. ReceivedAt follows outer protocol-message decoding and precedes the
// receive queue and block decoding; it is not a NIC timestamp. FrameID links
// expanded bodies to their compressed frame, whose receipt timestamp they share.
// An expanded body's pre-handler delay includes decompression and earlier body
// handlers; the frame record isolates receive-queue waiting.
// Decode timestamps describe this client's typed block decoder or compressed
// frame decompressor, not a raw callback or configured processing pipeline.
// Zero timestamps mean a stage was not
// reached. Complete measurements require quiescent writers, zero recorder loss
// counters and no Lost records. After quiescence, a record with neither
// HandlingStartedAt nor CompletedAt was admitted but abandoned before handling.
// An interrupted handler is reported explicitly rather than as success.
type ReceiveRecord struct {
	ID, FrameID, FrameIndex  uint64
	FrameBlocks              uint64
	FrameComplete            bool
	Connection               string
	Session, RequestID       uint64
	RangeIndex               uint64
	MessageType              uint8
	EncodedBytes, BlockBytes int
	// EncodedHash is SHA-256 of the encoded message, not a Cardano block hash.
	EncodedHash         [32]byte
	BlockType           uint
	HasBlockType        bool
	Start, End, Point   muxer.WritePoint
	HasPoint            bool
	ParentHash          [32]byte
	ReceivedAt          time.Time
	HandlingStartedAt   time.Time
	WrapperStartedAt    time.Time
	WrapperCompletedAt  time.Time
	DecodeStartedAt     time.Time
	DecodeCompletedAt   time.Time
	CorrelatedAt        time.Time
	CallbackStartedAt   time.Time
	CallbackCompletedAt time.Time
	CompletedAt         time.Time
	DecodeSucceeded     bool
	RawFallback         bool
	Pipeline            bool
	Failure             ReceiveFailure
	Lost                bool
}

// ReceiveRecorder retains a bounded history of BlockFetch body receipt,
// decoding and delivery. Recording never calls an exporter or waits on a
// snapshot. Exhaustion and concurrent snapshots expose loss instead of changing
// protocol behavior. A zero-value recorder rejects every observation.
type ReceiveRecorder struct {
	slots    []receiveObservation
	next     atomic.Uint64
	rejected atomic.Uint64
	lost     atomic.Uint64
}

// NewReceiveRecorder allocates capacity records, including pending records and
// compressed frames. Capacity must be between 1 and 1,000,000.
func NewReceiveRecorder(capacity int) (*ReceiveRecorder, error) {
	if capacity < 1 || capacity > 1_000_000 {
		return nil, errors.New("receive recorder capacity must be 1..1000000")
	}
	return &ReceiveRecorder{slots: make([]receiveObservation, capacity)}, nil
}

// Rejected reports observations refused by capacity or an overlong connection
// label. Connection labels are limited to 1024 bytes.
func (r *ReceiveRecorder) Rejected() uint64 { return r.rejected.Load() }

// Lost reports updates discarded rather than waiting on a live snapshot, or
// point metadata that cannot be represented as origin or a 32-byte hash.
func (r *ReceiveRecorder) Lost() uint64 { return r.lost.Load() }

// Snapshot returns immutable copies in reservation order. It does not reset the
// recorder. Final measurements require stopped protocol and pipeline writers;
// an admitted message abandoned before handling retains a zero CompletedAt.
func (r *ReceiveRecorder) Snapshot() []ReceiveRecord {
	ret := make([]ReceiveRecord, 0, min(r.next.Load(), uint64(len(r.slots))))
	for i := range r.slots {
		o := &r.slots[i]
		if o.ready.Load() != receiveSlotReady {
			continue
		}
		o.mu.Lock()
		record := o.record
		record.Lost = o.lost.Load()
		o.mu.Unlock()
		ret = append(ret, record)
	}
	return ret
}

type receiveObservation struct {
	// mu guards record once ready is set; begin fills it before that.
	mu       sync.Mutex
	ready    atomic.Uint32
	lost     atomic.Bool
	recorder *ReceiveRecorder
	id       uint64
	received time.Time
	record   ReceiveRecord
}

const (
	receiveSlotEmpty uint32 = iota
	receiveSlotReserved
	receiveSlotReady
)

func (r *ReceiveRecorder) begin(
	record ReceiveRecord,
	encoded []byte,
) *receiveObservation {
	if r == nil {
		return nil
	}
	if len(record.Connection) > 1024 {
		r.rejected.Add(1)
		return nil
	}
	i := r.next.Add(1) - 1
	if i >= uint64(len(r.slots)) {
		r.rejected.Add(1)
		return nil
	}
	o := &r.slots[i]
	if !o.ready.CompareAndSwap(receiveSlotEmpty, receiveSlotReserved) {
		r.rejected.Add(1)
		return nil
	}
	record.ID = i + 1
	record.EncodedHash = sha256.Sum256(encoded)
	o.id, o.received, o.recorder = record.ID, record.ReceivedAt, r
	o.record = record
	o.ready.Store(receiveSlotReady)
	return o
}

func (o *receiveObservation) update(fn func(*ReceiveRecord)) {
	if o == nil {
		return
	}
	if !o.mu.TryLock() {
		o.lost.Store(true)
		o.recorder.lost.Add(1)
		return
	}
	fn(&o.record)
	o.mu.Unlock()
}

func (o *receiveObservation) setRange(
	id, index uint64,
	start, end pcommon.Point,
) {
	if o == nil {
		return
	}
	from, to := receivePoint(start), receivePoint(end)
	if from.HashLength == 1 || to.HashLength == 1 {
		o.lost.Store(true)
		o.recorder.lost.Add(1)
	}
	o.update(func(r *ReceiveRecord) {
		r.RequestID, r.RangeIndex, r.Start, r.End = id, index, from, to
	})
}

func (o *receiveObservation) finish(err error) {
	if o == nil {
		return
	}
	at := time.Now()
	o.update(func(r *ReceiveRecord) {
		r.CompletedAt = at
		if err != nil && r.Failure == ReceiveFailureNone {
			r.Failure = ReceiveFailureProtocol
		}
		if err == nil && r.Failure == ReceiveFailureNone &&
			((r.MessageType == MessageTypeBlock &&
				(r.CorrelatedAt.IsZero() ||
					(!r.CallbackStartedAt.IsZero() && r.CallbackCompletedAt.IsZero()))) ||
				(r.MessageType == MessageTypeCompressedBlocks && !r.FrameComplete)) {
			r.Failure = ReceiveFailureInterrupted
		}
	})
}

// Only enabled recording decorates messages; ordinary message allocation and
// the public wire types remain unchanged. The wrapper retains no payload after
// the normal protocol queue releases the message.
type receivedMessage struct {
	protocol.Message
	observation *receiveObservation
}

func (c *Client) receiveMessageFromCbor(
	kind uint,
	data []byte,
) (protocol.Message, error) {
	msg, err := NewMsgFromCbor(kind, data)
	if err != nil ||
		(kind != MessageTypeBlock && kind != MessageTypeCompressedBlocks) {
		if err != nil {
			err = fmt.Errorf(
				"Client.receiveMessageFromCbor: new msg from cbor: %w",
				err,
			)
		}
		return msg, err
	}
	return c.observeReceivedMessage(msg, time.Now(), 0, 0), nil
}

func (c *Client) observeReceivedMessage(
	msg protocol.Message,
	received time.Time,
	frameID, index uint64,
) protocol.Message {
	observation := c.receiveRecorder.begin(ReceiveRecord{
		Connection: c.writeConnection, Session: c.writeSession,
		MessageType: msg.Type(), EncodedBytes: len(msg.Cbor()),
		ReceivedAt: received, FrameID: frameID, FrameIndex: index,
	}, msg.Cbor())
	if observation == nil {
		return msg
	}
	return &receivedMessage{Message: msg, observation: observation}
}

func unwrapReceived(
	msg protocol.Message,
) (protocol.Message, *receiveObservation) {
	if received, ok := msg.(*receivedMessage); ok {
		return received.Message, received.observation
	}
	return msg, nil
}

func receivePoint(point pcommon.Point) muxer.WritePoint {
	ret := muxer.WritePoint{Slot: point.Slot}
	switch len(point.Hash) {
	case 0:
	case 32:
		ret.HashLength = 32
		copy(ret.Hash[:], point.Hash)
	default:
		ret.HashLength = 1
	}
	return ret
}
