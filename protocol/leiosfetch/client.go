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

package leiosfetch

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/blinklabs-io/gouroboros/protocol/internal/stopping"
)

type Client struct {
	*protocol.Protocol
	config          *Config
	callbackContext CallbackContext
	onceStart       sync.Once
	onceStop        sync.Once
	maxRangeReplies int
	maxRangeBytes   int
	// Block and BlockTxs share one slot because both requests use the same
	// connection-wide agency and have no request identifier.
	blockRequestSlot requestSlot
}

// requestSlot serializes a single outstanding request/response exchange for a
// ping-pong or streaming leios-fetch state and correlates the response
// with the caller that is actually waiting for it.
//
// These mini-protocol states carry no request identifier and the underlying
// protocol is strictly serialized (a new request message is not sent until the
// previous response returns the state to Idle). Correlation is therefore
// enforced structurally:
//   - a request registers its own capacity-1 delivery channel BEFORE the
//     request message is sent, so a response that arrives before the caller
//     parks cannot be dropped; and
//   - a new request blocks until any previously abandoned response has been
//     drained, so a late response to an abandoned request is never
//     mis-delivered to a subsequent request; and
//   - the slot retains the request it was acquired for, and a response that
//     does not describe that request is rejected instead of delivered. The
//     state machine only checks the response's message type.
type requestSlot struct {
	// mu guards every field below except beforeDrainWait, which tests set
	// before the slot is in use. It is not held while waiting on drainedCh.
	mu           sync.Mutex
	request      protocol.Message
	rangeSeen    map[lcommon.Blake2b256]struct{}
	waiter       chan protocol.Message
	delivery     *requestDelivery
	busy         bool
	abandoned    bool
	maxReplies   int
	maxBytes     int
	rangeReplies int
	rangeBytes   int
	rangeTxCount int
	maxBlockTxs  int
	maxVotes     int
	drainedCh    chan struct{}
	// finishedRanges holds the delivery of each range whose last reply has
	// arrived, keyed by its waiter, until that caller leaves. The last reply
	// frees the slot while earlier replies may still be unread, so the
	// caller's abandon or release no longer matches the waiter; without this
	// the delivery goroutine would block forever on the full channel.
	finishedRanges  map[chan protocol.Message]*requestDelivery
	beforeDrainWait func() // test hook for an acquirer reaching the drain wait
}

type requestDelivery struct {
	// mu guards queue, and orders enqueue's check of stopped against stop
	// discarding the queue.
	mu      sync.Mutex
	queue   []queuedResponse
	signal  chan struct{}
	stopped chan struct{}
	once    sync.Once
	out     chan protocol.Message
}

type queuedResponse struct {
	msg      protocol.Message
	terminal bool
}

func newRequestDelivery(out chan protocol.Message) *requestDelivery {
	d := &requestDelivery{
		signal:  make(chan struct{}, 1),
		stopped: make(chan struct{}),
		out:     out,
	}
	go d.run()
	return d
}

func (d *requestDelivery) enqueue(msg protocol.Message, terminal bool) bool {
	d.mu.Lock()
	select {
	case <-d.stopped:
		d.mu.Unlock()
		return false
	default:
	}
	d.queue = append(d.queue, queuedResponse{msg: msg, terminal: terminal})
	d.mu.Unlock()
	select {
	case d.signal <- struct{}{}:
	default:
	}
	return true
}

func (d *requestDelivery) stop() {
	d.once.Do(func() {
		close(d.stopped)
		d.mu.Lock()
		d.queue = nil
		d.mu.Unlock()
	})
}

func (d *requestDelivery) run() {
	for {
		d.mu.Lock()
		if len(d.queue) == 0 {
			d.mu.Unlock()
			select {
			case <-d.signal:
				continue
			case <-d.stopped:
				return
			}
		}
		response := d.queue[0]
		d.queue = d.queue[1:]
		d.mu.Unlock()
		select {
		case d.out <- response.msg:
		case <-d.stopped:
			return
		}
		if response.terminal {
			d.stop()
			return
		}
	}
}

const abandonedRequestWait = time.Second

// acquire waits until the slot is free (any previously abandoned response has
// been drained), bounded by ctx and the protocol done channel, then registers
// and returns a fresh capacity-1 delivery channel for this request. If a
// previous request was abandoned, it waits briefly for the late response and
// then fails rather than parking indefinitely; the protocol cannot safely
// correlate a new request until that response is received.
func (s *requestSlot) acquire(
	ctx context.Context,
	done <-chan struct{},
	request protocol.Message,
) (chan protocol.Message, error) {
	return s.acquireWithRangeLimits(ctx, done, request, 0, 0)
}

func (s *requestSlot) acquireWithRangeLimits(
	ctx context.Context,
	done <-chan struct{},
	request protocol.Message,
	maxReplies int,
	maxBytes int,
) (chan protocol.Message, error) {
	s.mu.Lock()
	for s.busy {
		if s.abandoned {
			timer := time.NewTimer(abandonedRequestWait)
			drained := s.drainedCh
			s.mu.Unlock()
			select {
			case <-drained:
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-done:
				timer.Stop()
				return nil, protocol.ErrProtocolShuttingDown
			case <-timer.C:
				// A response may drain the abandoned request at the same
				// instant the grace timer fires. Prefer recovery when that
				// response has already arrived.
				select {
				case <-drained:
					s.mu.Lock()
					continue
				default:
					return nil, ErrRequestSlotAbandoned
				}
			}
			timer.Stop()
			s.mu.Lock()
			continue
		}
		drained := s.drainedCh
		beforeDrainWait := s.beforeDrainWait
		s.mu.Unlock()
		if beforeDrainWait != nil {
			beforeDrainWait()
		}
		select {
		case <-drained:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
			return nil, protocol.ErrProtocolShuttingDown
		}
		s.mu.Lock()
	}
	w := make(chan protocol.Message, 1)
	s.waiter = w
	s.delivery = newRequestDelivery(w)
	s.busy = true
	s.abandoned = false
	s.request = request
	s.rangeSeen = nil
	s.maxReplies = maxReplies
	s.maxBytes = maxBytes
	s.rangeReplies = 0
	s.rangeBytes = 0
	s.rangeTxCount = 0
	s.drainedCh = make(chan struct{})
	s.mu.Unlock()
	return w, nil
}

func (s *requestSlot) deliverRange(
	msg protocol.Message,
	terminal bool,
) (bool, error) {
	if err := s.validate(msg); err != nil {
		return false, fmt.Errorf("requestSlot.deliverRange: validate: %w", err)
	}
	s.mu.Lock()
	w := s.waiter
	d := s.delivery
	if w == nil && d == nil && terminal && s.abandoned {
		s.freeLocked()
		s.mu.Unlock()
		return true, nil
	}
	if terminal && w != nil {
		s.waiter = nil
		s.delivery = nil
		s.freeLocked()
		if s.finishedRanges == nil {
			s.finishedRanges = make(map[chan protocol.Message]*requestDelivery)
		}
		s.finishedRanges[w] = d
	}
	s.mu.Unlock()
	if w == nil || d == nil {
		return false, nil
	}
	return d.enqueue(msg, terminal), nil
}

// stopFinishedRangeLocked stops the delivery of w's range if its last reply
// has arrived. The caller must hold s.mu.
func (s *requestSlot) stopFinishedRangeLocked(w chan protocol.Message) {
	lockcheck.Held(&s.mu)
	if d, ok := s.finishedRanges[w]; ok {
		d.stop()
		delete(s.finishedRanges, w)
	}
}

func (s *requestSlot) decodeRangeResponse(
	msgType uint,
	data []byte,
) (protocol.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy {
		return nil, fmt.Errorf(
			"%w: no active range request",
			ErrBlockRangeResponseLimitExceeded,
		)
	}
	if s.maxReplies > 0 && s.rangeReplies >= s.maxReplies {
		return nil, fmt.Errorf(
			"%w: received more than %d messages",
			ErrBlockRangeResponseLimitExceeded,
			s.maxReplies,
		)
	}
	remainingBytes := s.maxBytes - s.rangeBytes
	if remainingBytes < 0 || len(data) > remainingBytes {
		return nil, fmt.Errorf(
			"%w: response bytes exceed %d",
			ErrBlockRangeResponseLimitExceeded,
			s.maxBytes,
		)
	}
	remainingTxCount := maxRangeTransactionCount(s.maxBytes) - s.rangeTxCount
	if remainingTxCount < 0 {
		remainingTxCount = 0
	}
	msg, err := decodeBlockAndTxsInRange(
		msgType,
		data,
		remainingTxCount,
		remainingBytes,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"requestSlot.decodeRangeResponse: decode block and txs in range: %w",
			err,
		)
	}
	s.rangeReplies++
	s.rangeBytes += len(data)
	switch typedMsg := msg.(type) {
	case *MsgNextBlockAndTxsInRange:
		s.rangeTxCount += len(typedMsg.TxsRaw)
	case *MsgLastBlockAndTxsInRange:
		s.rangeTxCount += len(typedMsg.TxsRaw)
	}
	return msg, nil
}

// abandon clears the live waiter so that a late response is dropped by deliver
// rather than mis-delivered, while leaving the slot busy until that response
// arrives (or the protocol shuts down). Subsequent acquire calls have a bounded
// grace period while the slot is abandoned instead of parking indefinitely, and
// on its expiry the client fails the connection (see acquireSlot). It is used
// when a caller's context expires before a response is received.
//
// The caller passes the delivery channel it registered in acquire. The slot is
// only mutated while that channel is still the live waiter (s.waiter == w). If
// the response already arrived (deliver cleared and freed the slot) and a
// different request has since acquired the slot, s.waiter now belongs to that
// newer request, so this leaves the newer waiter intact. It only stops the
// delivery of w's own range, if that range's last reply has arrived.
func (s *requestSlot) abandon(w chan protocol.Message) {
	s.mu.Lock()
	if s.waiter == w {
		s.waiter = nil
		s.delivery.stop()
		s.delivery = nil
		s.abandoned = true
		// Acquirers that started before this request was abandoned are
		// waiting on the current channel through the non-abandoned path.
		// Wake them so they recheck abandoned and use its bounded grace
		// period. Keep the slot busy on a fresh channel until the late
		// response drains it, preserving response correlation.
		close(s.drainedCh)
		s.drainedCh = make(chan struct{})
	} else {
		s.stopFinishedRangeLocked(w)
	}
	s.mu.Unlock()
}

// release frees the slot without a response having been received, waking any
// goroutine waiting in acquire. It is used when the request message could not
// be sent, or the protocol is shutting down, so no response will ever arrive
// to drain the slot.
//
// As with abandon, the caller passes the delivery channel it registered in
// acquire and the slot is only cleared and freed while that channel is still
// the live waiter (s.waiter == w). If the slot was already freed and reacquired
// by a newer request, the newer request's registration is not disturbed; only
// the delivery of w's own finished range, if any, is stopped.
func (s *requestSlot) release(w chan protocol.Message) {
	s.mu.Lock()
	if s.waiter == w {
		s.waiter = nil
		s.delivery.stop()
		s.delivery = nil
		s.freeLocked()
	} else {
		s.stopFinishedRangeLocked(w)
	}
	s.mu.Unlock()
}

// validate checks a response against the request still waiting for it. A
// response with no waiting request is an abandoned request's late reply: the
// caller is gone, so it is left for the drain path rather than rejected.
//
// Decoding runs outside the slot lock so that abandon and release from caller
// goroutines are not held up by it.
func (s *requestSlot) validate(msg protocol.Message) error {
	s.mu.Lock()
	request := s.request
	waiting := s.waiter != nil
	s.mu.Unlock()
	if !waiting {
		return nil
	}
	rangeBlock, err := validateResponse(request, msg)
	if err != nil {
		return fmt.Errorf("requestSlot.validate: validate response: %w", err)
	}
	if rangeBlock == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiter == nil {
		// Abandoned while decoding; the reply is dropped and the stream state
		// is reset when the slot is freed.
		return nil
	}
	if _, repeated := s.rangeSeen[*rangeBlock]; repeated {
		return fmt.Errorf(
			"%w: endorser block %x repeats in the range",
			ErrUnexpectedResponse,
			rangeBlock.Bytes(),
		)
	}
	if s.rangeSeen == nil {
		s.rangeSeen = make(map[lcommon.Blake2b256]struct{})
	}
	s.rangeSeen[*rangeBlock] = struct{}{}
	return nil
}

// deliver queues a received response for the waiting caller. Streaming range
// responses retain the slot until terminal is true. A response that does not
// satisfy the active request is returned as an error and never delivered.
func (s *requestSlot) deliver(
	msg protocol.Message,
	terminal bool,
) (bool, error) {
	if err := s.validate(msg); err != nil {
		return false, fmt.Errorf("requestSlot.deliver: validate: %w", err)
	}
	s.mu.Lock()
	w := s.waiter
	d := s.delivery
	if w == nil && d == nil && terminal && s.abandoned {
		s.freeLocked()
		s.mu.Unlock()
		return true, nil
	}
	if terminal && w != nil {
		s.waiter = nil
		s.delivery = nil
		s.freeLocked()
	}
	s.mu.Unlock()
	if w == nil || d == nil {
		return false, nil
	}
	return d.enqueue(msg, terminal), nil
}

// freeLocked marks the slot as no longer busy and wakes any goroutine waiting
// in acquire. The caller must hold s.mu.
func (s *requestSlot) freeLocked() {
	lockcheck.Held(&s.mu)
	if !s.busy {
		return
	}
	s.busy = false
	s.abandoned = false
	s.request = nil
	s.rangeSeen = nil
	s.maxBlockTxs = 0
	if s.drainedCh != nil {
		close(s.drainedCh)
		s.drainedCh = nil
	}
}

func NewClient(protoOptions protocol.ProtocolOptions, cfg *Config) *Client {
	if cfg == nil {
		tmpCfg := NewConfig()
		cfg = &tmpCfg
	}
	maxRangeReplies := cfg.MaxBlockRangeResponses
	if maxRangeReplies <= 0 {
		maxRangeReplies = DefaultMaxBlockRangeResponses
	}
	maxRangeBytes := cfg.MaxBlockRangeResponseBytes
	if maxRangeBytes <= 0 {
		maxRangeBytes = DefaultMaxBlockRangeResponseBytes
	}
	c := &Client{
		config:          cfg,
		maxRangeReplies: maxRangeReplies,
		maxRangeBytes:   maxRangeBytes,
		// Each request uses a delivery queue so streaming range responses do
		// not block the protocol receive loop or get dropped.
	}
	c.callbackContext = CallbackContext{
		Client:       c,
		ConnectionId: protoOptions.ConnectionId,
	}
	// Update state map with timeout
	stateMap := StateMap.Copy()
	// NOTE: StateBlock and StateBlockTxs intentionally do NOT get a
	// protocol-level timeout. A slow response to a BlockRequest /
	// BlockTxsRequest must fail only that individual request (bounded by the
	// caller-supplied context), never tear down the shared multiplexed
	// connection. The protocol-level timeout fires p.SendError(), which is
	// fatal to every mini-protocol on the same bearer (chainsync, blockfetch,
	// etc.), so it must not be wired for these two states: it would fire for
	// a healthy relay that merely responded later than the timeout.
	//
	// A response that never arrives at all is a different case and IS fatal,
	// but only once acquireSlot has proven the exchange is desynchronised --
	// see acquireSlot.
	if entry, ok := stateMap[StateVotes]; ok {
		entry.Timeout = c.config.Timeout
		stateMap[StateVotes] = entry
	}
	if entry, ok := stateMap[StateBlockRange]; ok {
		entry.Timeout = c.config.Timeout
		entry.PendingMessageByteLimit = maxRangeBytes
		stateMap[StateBlockRange] = entry
	}
	// Configure underlying Protocol
	protoConfig := protocol.ProtocolConfig{
		Name:                ProtocolName,
		ProtocolId:          ProtocolId,
		Muxer:               protoOptions.Muxer,
		Logger:              protoOptions.Logger,
		ErrorChan:           protoOptions.ErrorChan,
		Mode:                protoOptions.Mode,
		Role:                protocol.ProtocolRoleClient,
		MessageHandlerFunc:  c.messageHandler,
		MessageFromCborFunc: c.messageFromCbor,
		StateMap:            stateMap,
		InitialState:        StateIdle,
	}
	c.Protocol = protocol.New(protoConfig)
	return c
}

func (c *Client) messageFromCbor(
	msgType uint,
	data []byte,
) (protocol.Message, error) {
	switch msgType {
	case MessageTypeBlock, MessageTypeBlockTxs, MessageTypeVotes,
		MessageTypeNextBlockAndTxsInRange, MessageTypeLastBlockAndTxsInRange:
	default:
		return nil, fmt.Errorf(
			"%s: message type %d is not a server response",
			ProtocolName,
			msgType,
		)
	}
	if msgType == MessageTypeBlockTxs {
		c.blockRequestSlot.mu.Lock()
		maxCount := c.blockRequestSlot.maxBlockTxs
		c.blockRequestSlot.mu.Unlock()
		msg := &MsgBlockTxs{}
		if err := msg.unmarshalCBORWithLimit(data, maxCount); err != nil {
			return nil, fmt.Errorf(
				"Client.messageFromCbor: decode MsgBlockTxs: %w",
				err,
			)
		}
		if len(msg.TxsRaw) != maxCount {
			return nil, fmt.Errorf(
				"%w: block txs: %d transactions do not match the %d requested",
				ErrUnexpectedResponse,
				len(msg.TxsRaw),
				maxCount,
			)
		}
		if msg.Type() != MessageTypeBlockTxs {
			return nil, fmt.Errorf(
				"%s: message type mismatch: parser received %d, payload contains %d",
				ProtocolName,
				msgType,
				msg.Type(),
			)
		}
		return msg, nil
	}
	if msgType == MessageTypeVotes {
		c.blockRequestSlot.mu.Lock()
		maxCount := min(
			c.blockRequestSlot.maxVotes,
			MaxVotesPerMessage,
		)
		c.blockRequestSlot.mu.Unlock()
		msg := &MsgVotes{}
		if err := msg.unmarshalCBORWithLimits(
			data,
			maxCount,
			MaxVotesMessageBytes,
		); err != nil {
			return nil, fmt.Errorf(
				"Client.messageFromCbor: decode MsgVotes: %w",
				err,
			)
		}
		return msg, nil
	}
	if msgType == MessageTypeNextBlockAndTxsInRange ||
		msgType == MessageTypeLastBlockAndTxsInRange {
		return c.blockRequestSlot.decodeRangeResponse(msgType, data)
	}
	return NewMsgFromCbor(msgType, data)
}

func (c *Client) Start() {
	c.onceStart.Do(func() {
		c.Protocol.Logger().
			Debug("starting client protocol",
				"component", "network",
				"protocol", ProtocolName,
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
		c.Protocol.Start()
	})
}

// Stop sends the message that ends the client's run and waits up to 250ms
// for it to be written, then stops the protocol. It signals shutdown at
// once. When ctx is the Context of a CallbackContext this client passed to a
// callback, Stop returns without waiting for the protocol's goroutines,
// since the goroutine running the callback is one of them. Otherwise it
// waits until they have returned, or until ctx is done, in which case it
// returns ctx.Err() and shutdown still proceeds.
func (c *Client) Stop(ctx context.Context) error {
	var err error
	c.onceStop.Do(func() {
		c.Protocol.Logger().
			Debug("stopping client protocol",
				"component", "network",
				"protocol", ProtocolName,
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
		msg := NewMsgDone()
		err = stopping.SendDone(ctx, c.Protocol, msg)
	})
	if err := c.Protocol.Stop(ctx); err != nil {
		return fmt.Errorf("Client.Stop: stop protocol: %w", err)
	}
	return err
}

// acquireSlot acquires slot for a new request in the given server-agency
// state.
//
// A slot that is still holding an abandoned request's response means the peer
// took leios-fetch agency and never returned it. That is not recoverable on
// this connection: protocol.sendLoop waits on sendReadyChan for agency the
// state map only grants once the missing response arrives, so no later
// leios-fetch request can ever be written to this bearer. Keeping the bearer
// alive therefore keeps a permanently dead leios-fetch client attached to a
// peer that still looks healthy, which is exactly how dingo issue #3623
// stalled a node's ledger indefinitely.
//
// Fail the connection instead, so the consumer's peer governance drops and
// replaces the peer. This does not reintroduce the mis-delivery hazard the
// slot exists to prevent: the slot is never reused, the connection is
// discarded.
func (c *Client) acquireSlot(
	ctx context.Context,
	slot *requestSlot,
	state protocol.State,
	request protocol.Message,
) (chan protocol.Message, error) {
	return c.acquireSlotWithRangeLimits(ctx, slot, state, request, 0, 0)
}

func (c *Client) acquireBlockRangeSlot(
	ctx context.Context,
	request protocol.Message,
) (chan protocol.Message, error) {
	return c.acquireSlotWithRangeLimits(
		ctx,
		&c.blockRequestSlot,
		StateBlockRange,
		request,
		c.maxRangeReplies,
		c.maxRangeBytes,
	)
}

func (c *Client) acquireSlotWithRangeLimits(
	ctx context.Context,
	slot *requestSlot,
	state protocol.State,
	request protocol.Message,
	maxReplies int,
	maxBytes int,
) (chan protocol.Message, error) {
	var (
		w   chan protocol.Message
		err error
	)
	if maxReplies == 0 && maxBytes == 0 {
		w, err = slot.acquire(ctx, c.DoneChan(), request)
	} else {
		w, err = slot.acquireWithRangeLimits(
			ctx,
			c.DoneChan(),
			request,
			maxReplies,
			maxBytes,
		)
	}
	if err == nil {
		return w, nil
	}
	if errors.Is(err, ErrRequestSlotAbandoned) {
		c.SendError(
			fmt.Errorf(
				"%s: peer retained agency in state %s after an abandoned request: %w",
				ProtocolName,
				state,
				err,
			),
		)
	}
	return nil, err
}

// BlockRequest fetches the requested EB identified by the specified point.
//
// The wait for a response is bounded by the provided context. If the context
// is cancelled or its deadline is exceeded before a response arrives, the
// context error is returned. This failure is local to this request: it does
// NOT emit a protocol error and does NOT tear down the shared multiplexed
// connection. A response that arrives after the context is done is dropped by
// the receive path, and a subsequent request waits for that late response to
// drain so it can never be mis-delivered. If the late response never arrives,
// that subsequent request fails the connection rather than reusing the slot
// (see acquireSlot).
func (c *Client) BlockRequest(
	ctx context.Context,
	point pcommon.Point,
) (protocol.Message, error) {
	msg := NewMsgBlockRequest(point)
	w, err := c.acquireSlot(ctx, &c.blockRequestSlot, StateBlock, msg)
	if err != nil {
		return nil, fmt.Errorf("Client.BlockRequest: acquire slot: %w", err)
	}
	if err := c.SendMessageContext(ctx, msg); err != nil {
		c.blockRequestSlot.release(w)
		return nil, fmt.Errorf(
			"Client.BlockRequest: send message context: %w",
			err,
		)
	}
	select {
	case resp := <-w:
		return resp, nil
	case <-ctx.Done():
		c.blockRequestSlot.abandon(w)
		return nil, ctx.Err()
	case <-c.DoneChan():
		c.blockRequestSlot.release(w)
		return nil, protocol.ErrProtocolShuttingDown
	}
}

// BlockTxsRequest fetches the requested TXs identified by the specified point and TX bitmaps.
//
// As with BlockRequest, the wait is bounded by the provided context and a
// context cancellation/deadline returns the context error without tearing down
// the shared connection.
//
// No bitmaps, a bitmap key at or above the number of bitmaps an endorser block
// can need, or a zero bitmap, returns ErrInvalidBlockTxsBitmaps without
// sending.
func (c *Client) BlockTxsRequest(
	ctx context.Context,
	point pcommon.Point,
	bitmaps map[uint16]uint64,
) (protocol.Message, error) {
	if len(bitmaps) == 0 {
		return nil, fmt.Errorf(
			"%w: no bitmaps; a request must select a transaction",
			ErrInvalidBlockTxsBitmaps,
		)
	}
	for key, bitmap := range bitmaps {
		if int(key) >= maxWireBlockBitmaps || bitmap == 0 {
			return nil, fmt.Errorf(
				"%w: key %d, bitmap %#x; keys must be below %d and select a transaction",
				ErrInvalidBlockTxsBitmaps,
				key,
				bitmap,
				maxWireBlockBitmaps,
			)
		}
	}
	msg := NewMsgBlockTxsRequest(point, bitmaps)
	w, err := c.acquireSlot(ctx, &c.blockRequestSlot, StateBlockTxs, msg)
	if err != nil {
		return nil, fmt.Errorf("Client.BlockTxsRequest: acquire slot: %w", err)
	}
	maxTxs := bitmapTxCount(bitmaps)
	c.blockRequestSlot.mu.Lock()
	c.blockRequestSlot.maxBlockTxs = maxTxs
	c.blockRequestSlot.mu.Unlock()
	if err := c.SendMessageContext(ctx, msg); err != nil {
		c.blockRequestSlot.release(w)
		return nil, fmt.Errorf(
			"Client.BlockTxsRequest: send message context: %w",
			err,
		)
	}
	select {
	case resp := <-w:
		return resp, nil
	case <-ctx.Done():
		c.blockRequestSlot.abandon(w)
		return nil, ctx.Err()
	case <-c.DoneChan():
		c.blockRequestSlot.release(w)
		return nil, protocol.ErrProtocolShuttingDown
	}
}

// VotesRequest fetches the requested votes.
//
// Admission goes through the same slot as BlockRequest and BlockTxsRequest.
// The leios-fetch states share one connection-wide agency and carry no request
// identifier, so a block request whose caller gave up leaves the peer holding
// agency and nothing can be written to this bearer afterwards. Acquiring the
// slot here makes that condition surface as ErrRequestSlotAbandoned and fail
// the connection, instead of blocking this caller forever with no diagnosis.
//
// The votes response does not arrive through the slot, so unlike BlockRequest
// this releases it explicitly on success. A context that expires with the
// response still outstanding abandons instead: the peer still owes a reply and
// still holds agency, so the slot has to stay busy until that reply drains it.
//
// More than MaxVotesPerMessage IDs returns ErrVoteRequestTooLarge without
// sending: the reply carries one vote per ID, and a reply above that count is
// a protocol violation that fails the connection.
func (c *Client) VotesRequest(
	ctx context.Context,
	voteIds []MsgVotesRequestVoteId,
) (protocol.Message, error) {
	if len(voteIds) > MaxVotesPerMessage {
		return nil, fmt.Errorf(
			"%w: %d IDs, maximum is %d",
			ErrVoteRequestTooLarge,
			len(voteIds),
			MaxVotesPerMessage,
		)
	}
	msg := NewMsgVotesRequest(voteIds)
	w, err := c.acquireSlot(ctx, &c.blockRequestSlot, StateVotes, msg)
	if err != nil {
		return nil, fmt.Errorf("Client.VotesRequest: acquire slot: %w", err)
	}
	c.blockRequestSlot.mu.Lock()
	c.blockRequestSlot.maxVotes = len(voteIds)
	c.blockRequestSlot.mu.Unlock()
	if err := c.SendMessageContext(ctx, msg); err != nil {
		c.blockRequestSlot.release(w)
		return nil, fmt.Errorf(
			"Client.VotesRequest: send message context: %w",
			err,
		)
	}
	select {
	case resp, ok := <-w:
		if !ok {
			return nil, protocol.ErrProtocolShuttingDown
		}
		return resp, nil
	case <-ctx.Done():
		c.blockRequestSlot.abandon(w)
		return nil, ctx.Err()
	case <-c.DoneChan():
		c.blockRequestSlot.release(w)
		return nil, protocol.ErrProtocolShuttingDown
	}
}

// BlockRangeRequest fetches a range of EBs and their TXs that are certified by RBs within the provided range.
// This function will block until all EBs and TXs in the requested range have been received
// Admission goes through the same slot as BlockRequest, for the reason given
// on VotesRequest: one abandoned block request otherwise makes this block
// forever with no diagnosis. The slot is held for the whole multi-message
// range exchange and released once the last message arrives.
func (c *Client) BlockRangeRequest(
	ctx context.Context,
	start pcommon.Point,
	end pcommon.Point,
) ([]protocol.Message, error) {
	msg := NewMsgBlockRangeRequest(start, end)
	w, err := c.acquireBlockRangeSlot(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.BlockRangeRequest: acquire block range slot: %w",
			err,
		)
	}
	if err := c.SendMessageContext(ctx, msg); err != nil {
		c.blockRequestSlot.release(w)
		return nil, fmt.Errorf(
			"Client.BlockRangeRequest: send message context: %w",
			err,
		)
	}
	ret := make([]protocol.Message, 0, 20)
	for {
		select {
		case resp, ok := <-w:
			if !ok {
				c.blockRequestSlot.release(w)
				return nil, protocol.ErrProtocolShuttingDown
			}
			ret = append(ret, resp)
			if _, ok := resp.(*MsgLastBlockAndTxsInRange); ok {
				c.blockRequestSlot.release(w)
				return ret, nil
			}
		case <-ctx.Done():
			// Range responses are delivered through the shared slot, including
			// the terminal response. Keep the slot abandoned until that response
			// drains so it cannot be delivered to a later request.
			c.blockRequestSlot.abandon(w)
			return nil, ctx.Err()
		case <-c.DoneChan():
			c.blockRequestSlot.release(w)
			return nil, protocol.ErrProtocolShuttingDown
		}
	}
}

func (c *Client) messageHandler(msg protocol.Message) error {
	var err error
	switch msg.Type() {
	case MessageTypeBlock, MessageTypeBlockTxs, MessageTypeVotes:
		err = c.deliverResponse(msg)
	case MessageTypeNextBlockAndTxsInRange:
		err = c.deliverRangeResponse(msg, false)
	case MessageTypeLastBlockAndTxsInRange:
		err = c.deliverRangeResponse(msg, true)
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

// logDroppedResponse records that a response was dropped because no caller was
// waiting for it (for example, because the request was abandoned after its
// context expired). The mini-protocol state transition back to StateIdle is
// driven independently by protocol.handleMessage before this handler runs, so
// dropping the message here never leaves the mini-protocol wedged.
func (c *Client) logDroppedResponse(msg protocol.Message) {
	c.Protocol.Logger().
		Debug("dropping unawaited leios-fetch response",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
			"message_type", msg.Type(),
		)
}

// deliverResponse hands a response to its caller, dropping it if none is
// waiting. The send must not block: the protocol receive loop runs it, and a
// caller whose context expired is gone for good. A response that does not
// describe the active request is an error, which fails the connection.
func (c *Client) deliverResponse(msg protocol.Message) error {
	delivered, err := c.blockRequestSlot.deliver(msg, true)
	if err != nil {
		return fmt.Errorf("Client.deliverResponse: deliver: %w", err)
	}
	if !delivered {
		c.logDroppedResponse(msg)
	}
	return nil
}

func (c *Client) deliverRangeResponse(
	msg protocol.Message,
	terminal bool,
) error {
	delivered, err := c.blockRequestSlot.deliverRange(msg, terminal)
	if err != nil {
		return fmt.Errorf("Client.deliverRangeResponse: deliver range: %w", err)
	}
	if !delivered {
		c.logDroppedResponse(msg)
	}
	return nil
}
