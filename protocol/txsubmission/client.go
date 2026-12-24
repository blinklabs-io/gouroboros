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

package txsubmission

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/blinklabs-io/gouroboros/protocol"
)

type clientLifecycleState uint8

const (
	clientStateNew clientLifecycleState = iota
	clientStateStarting
	clientStateRunning
	clientStateStopped
)

// Client implements the TxSubmission client
type Client struct {
	*protocol.Protocol
	// protocolMu guards the replacement of Protocol. It is replaced only with
	// lifecycleMutex also held, so a holder of that lock, and the instance's
	// own handlers, read it without protocolMu.
	protocolMu      sync.RWMutex
	config          *Config
	callbackContext CallbackContext
	protoOptions    protocol.ProtocolOptions
	// lifecycleMutex guards lifecycleState, startingDone, initSent and
	// protoStarted, and serializes Start, Stop and Init.
	lifecycleMutex sync.Mutex
	lifecycleState clientLifecycleState
	startingDone   chan struct{}
	initSent       bool // tracks whether Init message has been sent
	protoStarted   bool // tracks whether Protocol.Start() was called
	// unackedMu guards unackedTxIds.
	unackedMu sync.Mutex
	// unackedTxIds are the transaction IDs sent in MsgReplyTxIds that the
	// peer has not yet acknowledged. The protocol's count-only Ack removes a
	// prefix of this list; RequestTxs must name IDs from the remaining list.
	unackedTxIds []TxIdAndSize
}

// NewClient returns a new TxSubmission client object
func NewClient(protoOptions protocol.ProtocolOptions, cfg *Config) *Client {
	if cfg == nil {
		tmpCfg := NewConfig()
		cfg = &tmpCfg
	}
	c := &Client{
		config:         cfg,
		protoOptions:   protoOptions,
		lifecycleState: clientStateNew,
	}
	c.callbackContext = CallbackContext{
		Client:       c,
		ConnectionId: protoOptions.ConnectionId,
	}
	c.initProtocol()
	return c
}

func (c *Client) initProtocol() {
	// Copy the global StateMap to avoid mutating shared state.
	stateMap := StateMap.Copy()
	// Configure underlying Protocol
	protoConfig := protocol.ProtocolConfig{
		Name:                ProtocolName,
		ProtocolId:          ProtocolId,
		Muxer:               c.protoOptions.Muxer,
		Logger:              c.protoOptions.Logger,
		ErrorChan:           c.protoOptions.ErrorChan,
		Mode:                c.protoOptions.Mode,
		Role:                protocol.ProtocolRoleClient,
		MessageHandlerFunc:  c.messageHandler,
		MessageFromCborFunc: NewMsgFromCbor,
		StateMap:            stateMap,
		InitialState:        stateInit,
		IngressLimit:        MaxPendingMessageBytes,
	}
	p := protocol.New(protoConfig)
	c.protocolMu.Lock()
	c.Protocol = p
	c.protocolMu.Unlock()
	c.callbackContext.DoneChan = c.DoneChan()
	// Reset state so Init() can be called again after restart
	c.initSent = false
	c.protoStarted = false
	// A new protocol instance starts a new tx-submission session, so nothing
	// sent by the previous one is still outstanding.
	c.unackedMu.Lock()
	c.unackedTxIds = nil
	c.unackedMu.Unlock()
}

func (c *Client) ProtocolInstance() *protocol.Protocol {
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	return c.Protocol
}

// Start begins the TxSubmission client protocol. Safe to call multiple times.
func (c *Client) Start() {
	for {
		c.lifecycleMutex.Lock()

		switch c.lifecycleState {
		case clientStateRunning:
			c.lifecycleMutex.Unlock()
			return

		case clientStateStarting:
			// Another goroutine is already starting. Wait for it to complete.
			ch := c.startingDone
			c.lifecycleMutex.Unlock()
			if ch != nil {
				<-ch
			}
			// Re-check state after the in-flight start completes
			continue

		case clientStateStopped, clientStateNew:
			// We will be the goroutine that performs initialization/start.
			prevState := c.lifecycleState
			c.lifecycleState = clientStateStarting
			ch := make(chan struct{})
			c.startingDone = ch

			oldProto := c.Protocol
			oldProtoStarted := c.protoStarted
			var oldDone <-chan struct{}
			// Only wait for old protocol if it was actually started.
			// If Stop() was called during clientStateStarting before Protocol.Start(),
			// the protocol's DoneChan will never close.
			if prevState == clientStateStopped && oldProto != nil &&
				oldProtoStarted {
				oldDone = oldProto.DoneChan()
			}
			c.lifecycleMutex.Unlock()

			// If we were stopped, ensure the old instance is fully stopped before re-registering.
			if oldDone != nil {
				_ = oldProto.Stop(context.Background())
				<-oldDone
			}

			c.lifecycleMutex.Lock()
			// If we were stopped by someone else while waiting, don't continue.
			if c.lifecycleState != clientStateStarting {
				if c.startingDone == ch {
					close(ch)
					c.startingDone = nil
				}
				c.lifecycleMutex.Unlock()
				return
			}

			// Reinitialize protocol when transitioning from stopped->start (or if nil).
			if c.Protocol == nil || prevState == clientStateStopped {
				c.initProtocol()
			}

			c.Protocol.Logger().
				Debug("starting client protocol",
					"component", "network",
					"protocol", ProtocolName,
					"connection_id", c.callbackContext.ConnectionId.String(),
				)
			c.Protocol.Start()
			c.protoStarted = true
			c.lifecycleState = clientStateRunning
			if c.startingDone == ch {
				close(ch)
				c.startingDone = nil
			}
			c.lifecycleMutex.Unlock()
			return

		default:
			// Should not happen; treat as stopped.
			c.lifecycleState = clientStateStopped
			c.lifecycleMutex.Unlock()
			continue
		}
	}
}

// Stop stops the TxSubmission client protocol.
// Note: Unlike other protocols, TxSubmission can only send Done from the TxIdsBlocking
// state per protocol spec. This method stops the protocol without sending Done.
// To send Done gracefully, use the callback mechanism with ErrStopServerProcess.
//
// Stop signals shutdown at once. When ctx is the Context of a
// CallbackContext this client passed to a callback, Stop returns without
// waiting, since the goroutine running the callback is one it would wait
// for. Otherwise it waits until the protocol's goroutines have returned, or
// until ctx is done, in which case it returns ctx.Err() and shutdown still
// proceeds.
func (c *Client) Stop(ctx context.Context) error {
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()

	switch c.lifecycleState {
	case clientStateNew, clientStateStopped:
		return nil
	case clientStateStarting:
		// Mark as stopped so Start() will abort when it re-checks state
		c.lifecycleState = clientStateStopped
		// Unblock Start() if it's waiting
		if c.startingDone != nil {
			close(c.startingDone)
			c.startingDone = nil
		}
		return nil
	case clientStateRunning:
		// Continue with normal stop logic below
	}

	c.Protocol.Logger().
		Debug("stopping client protocol",
			"component", "network",
			"protocol", ProtocolName,
			"connection_id", c.callbackContext.ConnectionId.String(),
		)

	// Stop/unregister the underlying protocol instance. The callback marker
	// makes Stop only signal: lifecycleMutex is held, and a callback may
	// need it to return.
	proto := c.Protocol
	_ = proto.Stop(proto.CallbackContext()) //nolint:contextcheck // the callback marker makes this Stop only signal
	c.lifecycleState = clientStateStopped
	// Unblock any goroutine waiting for an in-progress start.
	if c.startingDone != nil {
		close(c.startingDone)
		c.startingDone = nil
	}
	c.lifecycleMutex.Unlock()
	err := proto.Stop(ctx)
	c.lifecycleMutex.Lock()
	if err != nil {
		err = fmt.Errorf("Client.Stop: stop protocol: %w", err)
	}
	return err
}

// Init tells the server to begin asking us for transactions
func (c *Client) Init() {
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()

	if c.initSent {
		return
	}

	c.Protocol.Logger().
		Debug("calling Init()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	// Send our Init message
	msg := NewMsgInit()
	if err := c.SendMessage(msg); err != nil {
		c.Protocol.Logger().
			Warn("failed to send txsubmission init",
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
				"error", err,
			)
		// Init cannot return this error, so log it and still clean up. The
		// callback marker makes Stop only signal, as lifecycleMutex is held.
		proto := c.Protocol
		_ = proto.Stop(proto.CallbackContext())
		c.lifecycleState = clientStateStopped
		return
	}
	c.initSent = true
}

func (c *Client) messageHandler(msg protocol.Message) error {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("%s: client message for %+v", ProtocolName, c.callbackContext.ConnectionId.RemoteAddr))
	var err error
	switch msg.Type() {
	case MessageTypeRequestTxIds:
		err = c.handleRequestTxIds(msg)
	case MessageTypeRequestTxs:
		err = c.handleRequestTxs(msg)
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

func (c *Client) handleRequestTxIds(msg protocol.Message) error {
	c.Protocol.Logger().
		Debug("requesting tx ids",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if c.config.RequestTxIdsFunc == nil {
		return errors.New(
			"received tx-submission RequestTxIds message but no callback function is defined",
		)
	}
	msgRequestTxIds := msg.(*MsgRequestTxIds)

	// Bound the request by the outstanding window rather than by the uint16
	// wire range, which is no bound at all. This is the reference
	// implementation's condition in Ouroboros.Network.TxSubmission.Outbound:
	// ProtocolErrorAckedTooManyTxids when the peer acknowledges more IDs than
	// it was sent, and ProtocolErrorRequestedTooManyTxids when
	// unackedNo - ackNo + reqNo exceeds maxUnacked (before NodeToNodeV_16; the
	// clamp below replaces it from then on). MaxPendingMessageBytes is
	// derived from that same window, and a request far outside it can ask for
	// a reply larger than our own outbound queue limit, so SendMessage would
	// fail the protocol, dropping the connection over a request we should
	// have refused.
	c.unackedMu.Lock()
	unacked := append([]TxIdAndSize(nil), c.unackedTxIds...)
	c.unackedMu.Unlock()
	ack := int(msgRequestTxIds.Ack)
	req := int(msgRequestTxIds.Req)
	if ack > len(unacked) {
		c.Protocol.Logger().
			Error("TxSubmission ack count exceeded",
				"ack", ack,
				"unacknowledged", len(unacked),
			)
		return protocol.ErrProtocolViolationRequestExceeded
	}
	// A blocking request must ask for something and leave nothing
	// unacknowledged (the reference's ProtocolErrorRequestedNothing and
	// ProtocolErrorRequestBlocking). Refusing it before the clamp below is
	// what keeps a blocking request from being clamped to zero: its reply
	// must not be empty.
	if msgRequestTxIds.Blocking {
		if req == 0 {
			return invalidTxSubmissionMessage(
				"blocking request for no transaction IDs",
			)
		}
		if remaining := len(unacked) - ack; remaining != 0 {
			return invalidTxSubmissionMessage(
				"blocking request leaves %d transaction IDs unacknowledged",
				remaining,
			)
		}
	}
	// From NodeToNodeV_16 the window is a local setting of each side, so the
	// peer cannot know ours and a request past it is not an error: the reply
	// carries only as many IDs as fit (the reference's TxOutboundV_2). Only
	// the reply size changes; req keeps the requested count, which the
	// blocking-style rules are stated in.
	reply := req
	if c.protoOptions.Version >= txOutboundClampVersion {
		reply = min(req, MaxUnackedTxIds-(len(unacked)-ack))
	}
	if len(unacked)-ack+reply > MaxUnackedTxIds {
		c.Protocol.Logger().
			Error("TxSubmission request count exceeded",
				"req", req,
				"ack", ack,
				"unacknowledged", len(unacked),
				"limit", MaxUnackedTxIds,
			)
		return protocol.ErrProtocolViolationRequestExceeded
	}
	if err := checkRequestTxIdsStyle(
		msgRequestTxIds.Blocking,
		ack,
		req,
		len(unacked),
	); err != nil {
		return fmt.Errorf(
			"Client.handleRequestTxIds: check request tx ids style: %w",
			err,
		)
	}

	// Call the user callback function
	txIds, err := c.config.RequestTxIdsFunc(
		c.callbackContext.withOwner(c.ProtocolInstance()),
		msgRequestTxIds.Blocking,
		msgRequestTxIds.Ack,
		uint16(reply), // #nosec G115 -- at most the request's own uint16
	)
	if err != nil {
		if !errors.Is(err, ErrStopServerProcess) {
			return err
		}
		if !msgRequestTxIds.Blocking {
			return errors.New(
				"cannot stop server process during a non-blocking operation",
			)
		}
		resp := NewMsgDone()
		if err := c.SendMessage(resp); err != nil {
			return fmt.Errorf(
				"Client.handleRequestTxIds: send message: %w",
				err,
			)
		}
		return nil
	}
	if len(txIds) > reply {
		c.Protocol.Logger().
			Error("TxSubmission reply count exceeded request",
				"returned", len(txIds),
				"requested", reply,
			)
		return protocol.ErrProtocolViolationRequestExceeded
	}
	txIds = append([]TxIdAndSize(nil), txIds...)
	nextUnacked, err := reconcileTxIds(
		unacked,
		ack,
		reply,
		msgRequestTxIds.Blocking,
		txIds,
	)
	if err != nil {
		return fmt.Errorf(
			"Client.handleRequestTxIds: reconcile tx ids: %w",
			err,
		)
	}
	resp := NewMsgReplyTxIds(txIds)
	if err := c.SendMessage(resp); err != nil {
		return fmt.Errorf("Client.handleRequestTxIds: send message: %w", err)
	}
	// Record what the peer now holds unacknowledged. A callback that returns
	// more IDs than were requested over-subscribes the window, which then
	// refuses the peer's next request; a peer sees the same overrun in
	// Server.RequestTxIds.
	c.unackedMu.Lock()
	c.unackedTxIds = nextUnacked
	c.unackedMu.Unlock()
	return nil
}

func (c *Client) handleRequestTxs(msg protocol.Message) error {
	c.Protocol.Logger().
		Debug("requesting txs",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if c.config.RequestTxsFunc == nil {
		return errors.New(
			"received tx-submission RequestTxs message but no callback function is defined",
		)
	}
	msgRequestTxs := msg.(*MsgRequestTxs)
	// A peer may only request transactions it has left unacknowledged, so a
	// larger request cannot be satisfied: the receiver bounds the reply by
	// MaxPendingMessageBytes, which is derived from the same window. Refuse
	// it here rather than let the callback materialize every body first.
	if len(msgRequestTxs.TxIds) > MaxUnackedTxIds {
		c.Protocol.Logger().
			Error("TxSubmission tx request count exceeded",
				"requested", len(msgRequestTxs.TxIds),
				"limit", MaxUnackedTxIds,
			)
		return protocol.ErrProtocolViolationRequestExceeded
	}
	requestedTxIds := append([]TxId(nil), msgRequestTxs.TxIds...)
	c.unackedMu.Lock()
	unacked := append([]TxIdAndSize(nil), c.unackedTxIds...)
	c.unackedMu.Unlock()
	if err := requestedTxIdsAreOutstanding(unacked, requestedTxIds); err != nil {
		return fmt.Errorf(
			"Client.handleRequestTxs: requested tx ids are outstanding: %w",
			err,
		)
	}
	advertisedSizes := make(map[TxId]uint32, len(requestedTxIds))
	for _, txIdAndSize := range unacked {
		advertisedSizes[txIdAndSize.TxId] = txIdAndSize.Size
	}
	// Call the user callback function
	txs, err := c.config.RequestTxsFunc(
		c.callbackContext.withOwner(c.ProtocolInstance()),
		append([]TxId(nil), requestedTxIds...),
	)
	if err != nil {
		return fmt.Errorf(
			"Client.handleRequestTxs: run request txs callback: %w",
			err,
		)
	}
	if len(txs) > len(msgRequestTxs.TxIds) {
		c.Protocol.Logger().
			Error("TxSubmission transaction reply count exceeded request",
				"returned", len(txs),
				"requested", len(msgRequestTxs.TxIds),
			)
		return protocol.ErrProtocolViolationRequestExceeded
	}
	orderedTxs, err := validateAndOrderTxBodies(
		requestedTxIds,
		txs,
		advertisedSizes,
		MaxTxWireSizeBytes,
	)
	if err != nil {
		// The callback produced these bodies, not a peer, so a rejection
		// is a local failure and carries no peer-reply classification.
		if rejected, ok := errors.AsType[*ReplyRejectedError](err); ok {
			return rejected.err
		}
		return fmt.Errorf(
			"Client.handleRequestTxs: validate and order tx bodies: %w",
			err,
		)
	}
	resp := NewMsgReplyTxs(orderedTxs)
	if err := c.SendMessage(resp); err != nil {
		return fmt.Errorf("Client.handleRequestTxs: send message: %w", err)
	}
	return nil
}
