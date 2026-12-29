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
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/chanlock"
	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
	"github.com/blinklabs-io/gouroboros/ledger"
	ledgerbyron "github.com/blinklabs-io/gouroboros/ledger/byron"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

type clientLifecycleState uint8

const (
	clientStateNew clientLifecycleState = iota
	clientStateStarting
	clientStateRunning
	clientStateStopped
)

// ErrNoBlocks is the error reported for a range the peer answered with
// MsgNoBlocks: through RangeDoneFunc for a request made with RequestRange,
// and as the return value of GetBlock. Consumers match on it with errors.Is.
// The message is unchanged because it was previously the only thing to match
// on.
var ErrNoBlocks = errors.New("block(s) not found")

// ErrRequestPipeliningDisabled is returned by RequestRange when the client
// was not configured with RequestPipelining.
var ErrRequestPipeliningDisabled = errors.New(
	"block-fetch request pipelining is not enabled on this client",
)

// ErrRangeBlockLimit is returned when a peer sends too many blocks for one
// range request.
var ErrRangeBlockLimit = errors.New("block-fetch range block limit exceeded")

// ErrRangeByteLimit is returned when a peer sends too many encoded block bytes
// for one range request.
var ErrRangeByteLimit = errors.New("block-fetch range byte limit exceeded")

// ErrStoppedWithoutDone is reported on the protocol's error channel when
// Client.Stop stops the protocol without delivering MsgClientDone while the
// server still owes an answer: a range was outstanding, or the protocol was
// not in StIdle, so MsgClientDone could not be sent. The server may still
// answer, so the block-fetch state on the connection is no longer known: the
// client stops the muxer so the connection carries nothing more, and
// Client.Start does not start the client again. A MsgClientDone that was
// sendable but slow to write is not reported.
var ErrStoppedWithoutDone = errors.New(
	"block-fetch stopped before MsgClientDone was delivered",
)

// ErrRangeTimeout is returned when a range exceeds its total lifetime.
var ErrRangeTimeout = errors.New("block-fetch range total deadline exceeded")

// requestDelivery selects how a queued range request delivers its blocks.
type requestDelivery uint8

const (
	// deliveryCallback delivers blocks through the configured block
	// callbacks or the block processing pipeline (GetBlockRange,
	// RequestRange).
	deliveryCallback requestDelivery = iota
	// deliveryChannel delivers a single decoded block through the request's
	// own channel (GetBlock).
	deliveryChannel
)

// rangeRequest tracks one MsgRequestRange that has been sent and not yet
// resolved. Block-fetch responses are ordered, so an entry's position in the
// client's FIFO queue identifies the response it will receive; the head entry
// owns the next MsgStartBatch, MsgNoBlocks, MsgBlock, and MsgBatchDone.
type rangeRequest struct {
	writeTrace *muxer.WriteTrace
	id         uint64
	// token is the caller's RangeRequest.Token, reported to callbacks as
	// CallbackContext.RequestToken. It is set when the request is created, so
	// no callback can run without it.
	token        uint64
	start        pcommon.Point
	end          pcommon.Point
	lastPoint    pcommon.Point
	hasLastPoint bool
	protocol     *protocol.Protocol
	// goroutines is the group of the instance in protocol, read with it.
	goroutines    *goroutineGroup
	delivery      requestDelivery
	pipelined     bool
	reservedBytes uint64
	// ingressBytes is the most the peer may send in answer to this request,
	// counted in the protocol's ingress allowance from before the request is
	// sent until it is resolved. It is zero for an unestimated request,
	// which turns on the protocol's ingress backpressure for that time
	// instead.
	ingressBytes   uint64
	estimated      bool
	busyToken      uint64
	hasBusyToken   bool
	started        bool
	blockDelivered bool
	blocksReceived uint64
	bytesReceived  uint64
	deadline       time.Time
	retired        chan struct{}
	// deliveryMu keeps terminal reporting behind any block handler that has
	// already claimed this request. A deadline may stop the protocol while a
	// callback is running, but it cannot report retirement until that callback
	// has returned.
	deliveryMu sync.Mutex
	// startChan carries the MsgStartBatch outcome to a synchronous caller.
	startChan chan error
	// blockChan carries the single block of a deliveryChannel request.
	blockChan chan ledger.Block
	// doneChan carries the terminal outcome of the request.
	doneChan chan error
	// resolveOnce ensures a request is resolved exactly once, whichever of
	// the response path and the shutdown path reaches it first.
	resolveOnce sync.Once
	// batchDoneReported prevents resolve from invoking BatchDoneFunc again
	// after handleBatchDone has already reported it.
	batchDoneReported atomic.Bool
	// sending is true from the queue append until the MsgRequestRange send
	// returns. Only the sender knows whether its caller will get an id or an
	// error, so a shutdown drain that finds a request in this window must
	// not resolve it: a caller that gets an error was never given the id,
	// and RangeDoneFunc must not run for it. Guarded by queueMutex.
	sending bool
	// drainErr is the error of a shutdown drain that took the request out of
	// the queue while it was sending. If the send then succeeds, the sender
	// resolves the request with it. Guarded by queueMutex.
	drainErr error
}

// RangeRequest describes a single block range request queued through
// Client.RequestRange.
type RangeRequest struct {
	Start pcommon.Point // Start point of the range (inclusive)
	End   pcommon.Point // End point of the range (inclusive)
	// ExpectedBytes is the caller's estimate of the total serialized size of
	// the blocks in this range, headers included. It is counted against the
	// client's in-flight byte bound, and with a 10% margin in the ingress
	// allowance that lets the connection hold the range while the block
	// consumer catches up. A caller driving block-fetch from chain-sync has
	// it from the headers: each header's block body size plus the size of
	// the header itself.
	//
	// Zero means unestimated. The request then counts as
	// DefaultRequestExpectedBytes against the in-flight bound, and adds
	// nothing to the ingress allowance: while it is outstanding the muxer
	// holds at most the allowance for estimated requests, or IngressLimit,
	// for block-fetch, and past that stops reading the connection until the
	// block consumer catches up. That pause holds up every protocol on the
	// connection, keep-alive included, so a consumer slower than the
	// keep-alive timeout can lose the connection. Set ExpectedBytes to avoid
	// it.
	ExpectedBytes uint64
	// Token is a caller-chosen identifier for this request, reported in
	// CallbackContext.RequestToken for every block of the range and in the
	// RangeDoneFunc call that completes it. It is known to the caller before
	// RequestRange is called, so callbacks that run before RequestRange
	// returns can be matched to the request.
	//
	// The client does not interpret the token, does not send it on the wire
	// and does not check it for uniqueness: that is the caller's concern. Zero
	// means no token.
	Token uint64
}

// Client implements the Block Fetch protocol client, which requests blocks from a server.
type Client struct {
	writeSession    uint64
	writeConnection string
	writeRecorder   *muxer.WriteRecorder
	receiveRecorder *ReceiveRecorder
	*protocol.Protocol
	// protocolMu guards the replacement of Protocol and goroutines. They are
	// replaced only with lifecycleMutex also held, so a holder of that lock
	// reads them without protocolMu. The instance's own handlers likewise
	// read Protocol without it.
	protocolMu      sync.RWMutex
	config          *Config         // Protocol configuration
	callbackContext CallbackContext // Callback context for client
	// busyMutex is a busy gate, held while a GetBlockRange or GetBlock is in
	// progress. releaseBusy unlocks it, often from another goroutine.
	busyMutex chanlock.Mutex
	// busyStateMutex guards busyLocked, busyToken and busyDoneChan.
	busyStateMutex sync.Mutex
	busyLocked     bool
	busyToken      uint64
	busyDoneChan   chan struct{}
	// lifecycleMutex guards lifecycleState, startingDone, protoStarted,
	// pipelineCtx, pipelineCancel and stoppedWithoutDone, and serializes
	// Start against Stop.
	lifecycleMutex sync.Mutex
	lifecycleState clientLifecycleState
	startingDone   chan struct{}
	protoOptions   protocol.ProtocolOptions
	protoStarted   bool // Whether Protocol.Start() was called
	pipelineCtx    context.Context
	pipelineCancel context.CancelFunc
	// stoppedWithoutDone is set, under lifecycleMutex, when Stop reported
	// ErrStoppedWithoutDone. The server may still answer the abandoned
	// ranges, so Start must not register a new instance on this connection.
	stoppedWithoutDone bool
	// stopUnlockedHook, when set, runs in Stop's running branch once
	// lifecycleMutex is released, before the join. Production code never
	// sets it.
	stopUnlockedHook func()

	// goroutines holds the goroutines started for the current Protocol. It
	// is replaced with the Protocol, under protocolMu.
	goroutines *goroutineGroup
	// queueMutex guards queue, nextRequestId, inFlightBytes,
	// shutdownResolving, shutdownResolved, bytesFreed and the mutable
	// progress fields of each rangeRequest.
	queueMutex    sync.Mutex
	queue         []*rangeRequest
	nextRequestId uint64
	inFlightBytes uint64
	// shutdownResolving counts the batches of ranges a shutdown drain has
	// taken out of the queue, and the ranges it left to their senders, that
	// are not resolved yet; shutdownResolved is closed when it is zero.
	// Start waits for it, since these callbacks can run on a goroutine that
	// no protocol instance or goroutine group tracks. Guarded by queueMutex.
	shutdownResolving int
	shutdownResolved  chan struct{}
	// bytesFreed is closed and replaced every time in-flight bytes are
	// released, to broadcast to callers waiting for admission.
	bytesFreed chan struct{}
	// rangeSendToken serializes queue append and MsgRequestRange enqueue so
	// FIFO queue order always matches wire order. Unlike a mutex, acquiring
	// the token can be canceled by RequestRange's context.
	rangeSendToken chan struct{}
	// beforeRequestAdmission is a test synchronization point at the start of
	// the admission path, before the in-flight wait and before the send token.
	// It exists to release two callers into that path together, which is what
	// makes the recheck under the token observable: the capacity check and the
	// reservation are already atomic by construction, sharing one queueMutex
	// hold, so no hook placed between them could observe anything.
	beforeRequestAdmission func()
	// testBatchFence synchronizes tests after BatchDone validates the request and
	// immediately before it waits for ordered pipeline completion.
	testBatchFence func()
	// beforeInFlightWait is a test synchronization point immediately before a
	// pipelined caller parks on the in-flight byte bound. The park is
	// otherwise unobservable, and the ordering it establishes is what proves
	// a parked caller holds nothing another caller needs.
	beforeInFlightWait func()
	// beforeRangeSend is a test synchronization point after a request has
	// been appended to the queue and before its MsgRequestRange is sent: the
	// only window in which a shutdown drain can find a request whose send
	// has not yet succeeded or failed.
	beforeRangeSend func()
	// afterRangeSend is a test synchronization point after MsgRequestRange
	// was enqueued and before its sender takes queueMutex again: the window
	// in which a shutdown drain leaves a sent request to its sender.
	afterRangeSend func()
	// afterAcquireBusy is a test synchronization point after a
	// GetBlockRange or GetBlock caller has taken the busy lock and before it
	// reads the protocol instance to send on.
	afterAcquireBusy func()
}

var nextWriteSession atomic.Uint64

// NewClient creates a new Block Fetch protocol client with the given options and configuration.
func NewClient(protoOptions protocol.ProtocolOptions, cfg *Config) *Client {
	if cfg == nil {
		tmpCfg, _ := NewConfig()
		cfg = &tmpCfg
	}
	c := &Client{
		busyMutex:       chanlock.New(),
		writeRecorder:   cfg.WriteRecorder,
		receiveRecorder: cfg.ReceiveRecorder,
		config:          cfg,
		protoOptions:    protoOptions,
		lifecycleState:  clientStateNew,
		bytesFreed:      make(chan struct{}),
		rangeSendToken:  make(chan struct{}, 1),
	}
	c.rangeSendToken <- struct{}{}
	if cfg.WriteRecorder != nil || cfg.ReceiveRecorder != nil {
		c.writeSession = nextWriteSession.Add(1)
		c.writeConnection = protoOptions.ConnectionId.String()
	}
	c.callbackContext = CallbackContext{
		Client:       c,
		ConnectionId: protoOptions.ConnectionId,
	}
	c.initProtocol()
	return c
}

func (c *Client) initProtocol() {
	if c.pipelineCancel != nil {
		c.pipelineCancel()
	}
	c.pipelineCtx, c.pipelineCancel = context.WithCancel(context.Background())
	c.protoStarted = false
	stateMap := c.protocolStateMap()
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
		InitialState:        StateIdle,
		IngressLimit:        IngressLimit,
	}
	if c.config != nil {
		protoConfig.RecvQueueSize = c.config.RecvQueueSize
		if c.config.IngressLimit > 0 {
			protoConfig.IngressLimit = c.config.IngressLimit
		}
	}
	if c.receiveRecorder != nil {
		protoConfig.MessageFromCborFunc = c.receiveMessageFromCbor
	}
	p := protocol.New(protoConfig)
	c.protocolMu.Lock()
	c.Protocol = p
	c.goroutines = newGoroutineGroup()
	c.protocolMu.Unlock()
}

func (c *Client) startPipelineStopWatcher(
	p *protocol.Protocol,
	group *goroutineGroup,
) {
	if c.config.Pipeline != nil {
		pipelineCtx := c.pipelineCtx
		pipelineCancel := c.pipelineCancel
		group.Go(func() {
			select {
			case <-p.StopChan():
				pipelineCancel()
			case <-pipelineCtx.Done():
			}
		})
	}
}

func (c *Client) protocolStateMap() protocol.StateMap {
	// Update state map with timeouts
	stateMap := StateMap.Copy()
	if c.config.CompressionEnabled {
		enableCompressedTransition(stateMap)
	}
	if entry, ok := stateMap[StateBusy]; ok {
		entry.Timeout = c.config.BatchStartTimeout
		if c.config.RequestPipelining {
			// The client may send the next MsgRequestRange while the peer is
			// still answering the previous one.
			entry.AllowPipelinedSend = true
		}
		stateMap[StateBusy] = entry
	}
	if entry, ok := stateMap[StateStreaming]; ok {
		entry.Timeout = c.config.BlockTimeout
		if c.config.RequestPipelining {
			entry.AllowPipelinedSend = true
		}
		stateMap[StateStreaming] = entry
	}
	if c.config.RequestPipelining {
		if entry, ok := stateMap[StateIdle]; ok {
			entry.PendingMessageByteLimit = PipelinedIdleMaxPendingMessageBytes
			stateMap[StateIdle] = entry
		}
	}
	return stateMap
}

// WriteObservationSession returns the session in this client's transport-write
// and receive records. It is zero when both recorders are disabled and remains
// unchanged across protocol restarts. Combine it with a callback's RequestId
// to identify the request record, including when connection addresses are reused.
func (c *Client) WriteObservationSession() uint64 {
	return c.writeSession
}

func (c *Client) ProtocolInstance() *protocol.Protocol {
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	return c.Protocol
}

// protocolAndGoroutines returns the current Protocol and the group that
// holds the goroutines started for it.
func (c *Client) protocolAndGoroutines() (*protocol.Protocol, *goroutineGroup) {
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	return c.Protocol, c.goroutines
}

// acquireBusy takes busyMutex and issues the token that releases it, unless
// ctx ends first.
func (c *Client) acquireBusy(
	ctx context.Context,
) (uint64, <-chan struct{}, error) {
	select {
	case c.busyMutex <- struct{}{}:
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}

	c.busyStateMutex.Lock()
	c.busyToken++
	c.busyLocked = true
	c.busyDoneChan = make(chan struct{})
	token, done := c.busyToken, c.busyDoneChan
	c.busyStateMutex.Unlock()
	if c.afterAcquireBusy != nil {
		c.afterAcquireBusy()
	}
	return token, done, nil
}

func (c *Client) releaseBusy(token uint64) {
	var doneChan chan struct{}
	c.busyStateMutex.Lock()
	if c.busyLocked && c.busyToken == token {
		c.busyLocked = false
		doneChan = c.busyDoneChan
		c.busyDoneChan = nil
	}
	c.busyStateMutex.Unlock()

	if doneChan != nil {
		close(doneChan)
		c.busyMutex.Unlock()
	}
}

func (c *Client) releaseBusyOnProtocolDone(
	token uint64,
	busyDone <-chan struct{},
	protocolDone <-chan struct{},
) {
	select {
	case <-protocolDone:
		c.releaseBusy(token)
	case <-busyDone:
	}
}

// Start begins the Block Fetch client protocol. Safe to call multiple times.
// After a Stop that gave up on the connection (see Stop), Start does nothing:
// the server may still answer the abandoned ranges.
//
// Starting again after Stop waits until the previous protocol instance and
// every goroutine the client started for it have returned, and until every
// range of that instance has been resolved, whether by Stop, by the
// RequestRange call that sent it, or by Start itself. No callback of that
// instance runs once Start returns, so Start must not be called from one of
// the client's callbacks.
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
			if c.stoppedWithoutDone {
				c.lifecycleMutex.Unlock()
				return
			}
			// We will be the goroutine that performs initialization/start.
			prevState := c.lifecycleState
			c.lifecycleState = clientStateStarting
			ch := make(chan struct{})
			c.startingDone = ch

			oldProto := c.Protocol
			var oldGroup *goroutineGroup
			if prevState == clientStateStopped {
				oldGroup = c.goroutines
			}
			replacing := prevState == clientStateStopped && oldProto != nil
			c.lifecycleMutex.Unlock()

			// If we were stopped, ensure the old instance is fully stopped
			// before re-registering. Stop joins the loops of a never-started
			// instance too, which may be running range deadline callbacks.
			if replacing {
				_ = oldProto.Stop(context.Background())
			}
			// A Stop whose context ended, or one still joining on another
			// goroutine, can leave a range deadline watcher of the old
			// instance in RangeDoneFunc, and a concurrent Stop or a
			// RequestRange caller can still be resolving its ranges. No
			// callback of the old instance may run once the new one is
			// started, so the ranges no Stop has taken yet are resolved here.
			if oldGroup != nil {
				_ = oldGroup.closeAndWait(context.Background())
				c.failOutstandingAfterDelivery(
					oldProto,
					protocol.ErrProtocolShuttingDown,
				)
				c.waitShutdownResolved()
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
			proto, group := c.protocolAndGoroutines()
			proto.Start()
			c.startPipelineStopWatcher(proto, group)
			c.protoStarted = true
			c.lifecycleState = clientStateRunning
			// Resolve any request left outstanding when the protocol shuts
			// down, so no caller and no callback consumer is left waiting.
			c.startShutdownWatcher(proto)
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

func (c *Client) startShutdownWatcher(
	proto *protocol.Protocol,
) <-chan struct{} {
	done := make(chan struct{})
	watch := func() {
		defer close(done)
		c.failOutstandingOnProtocolDone(proto)
	}
	if !proto.RunLoop("shutdown watcher", watch) {
		// The connection is already closing and refuses new loops; the
		// outstanding ranges must still be resolved.
		go watch()
	}
	return done
}

// abandonIfOwed handles a MsgClientDone that was not delivered in time. It
// must be called with lifecycleMutex held. MsgClientDone is legal only in
// StIdle, so if a range is outstanding or the state is not StIdle, it is
// still queued behind the server's answer and never will be sent: the server
// keeps that range's state and may yet answer it, which a protocol instance
// started on this connection would receive in StIdle. The connection is then
// closed, as the reference does when a mini-protocol does not terminate in
// time. A MsgClientDone that was sendable but slow to write may still reach
// the peer, which then owes nothing, so it is left alone.
func (c *Client) abandonIfOwed(ctx context.Context, sendErr error) {
	c.queueMutex.Lock()
	outstanding := len(c.queue)
	c.queueMutex.Unlock()
	if outstanding == 0 && c.IsInTerminalOrIdleState() {
		return
	}
	// The connection closes on its own goroutine, so Start refuses to
	// restart in the meantime.
	c.stoppedWithoutDone = true
	// Report the error before stopping, while SendError still reaches the
	// error channel. SendError drops it if nothing receives, so the muxer is
	// stopped as well: no answer can then reach this connection.
	c.SendError(fmt.Errorf("%w: %w", ErrStoppedWithoutDone, sendErr))
	if c.protoOptions.Muxer != nil {
		// Only signal, with a done context: the connection's shutdown
		// joins the muxer.
		signal, cancel := context.WithCancel(ctx)
		cancel()
		_ = c.protoOptions.Muxer.Stop(signal)
	}
}

// Stop stops the Block Fetch client protocol and sends a ClientDone message.
// It waits up to 250ms for message delivery before shutting down the protocol,
// returning delivery errors, including context.DeadlineExceeded. An already
// shutting-down protocol is treated as successfully stopped.
//
// MsgClientDone is legal only in StIdle. If a range is still outstanding, or
// the protocol is not in StIdle, when the 250ms run out, the server may still
// answer, so Stop gives up on the connection: it reports
// ErrStoppedWithoutDone on the protocol's error channel, stops the muxer,
// which closes the connection, and leaves the client so that Start does not
// start it again. The return value is then the delivery error, not
// ErrStoppedWithoutDone.
//
// Stop signals shutdown at once. When ctx is the Context of a
// CallbackContext this client passed to a callback for its current protocol
// instance, Stop returns without waiting, since the goroutine running the
// callback may be the receive loop or a watcher it would wait for; the
// outstanding ranges are then resolved once the callback has returned.
// Otherwise it waits until the protocol has finished, every outstanding range
// has been resolved and every goroutine the client started for the protocol
// has returned, so no callback of the stopped protocol is still running, or
// until ctx is done, in which case it returns ctx.Err() and shutdown still
// proceeds. The callbacks Stop itself runs are called with no client lock
// held.
func (c *Client) Stop(ctx context.Context) error {
	return c.stop(ctx)
}

// joinProtocol waits until proto's goroutines and the client's goroutines
// for it have returned, or until ctx is done.
func (c *Client) joinProtocol(
	ctx context.Context,
	proto *protocol.Protocol,
	group *goroutineGroup,
) error {
	if err := proto.Stop(ctx); err != nil {
		return fmt.Errorf("Client.joinProtocol: stop protocol: %w", err)
	}
	return group.closeAndWait(ctx)
}

// stop is Stop. A ctx carrying the marker of the client's current protocol
// instance comes from one of the client's own callbacks, which must not wait
// for its own goroutine.
func (c *Client) stop(ctx context.Context) error {
	c.lifecycleMutex.Lock()
	inCallback := protocol.CallbackOwner(ctx) == c.ProtocolInstance()
	if c.lifecycleState != clientStateRunning {
		if c.lifecycleState == clientStateStarting && c.startingDone != nil {
			// Unblock Start(), which aborts when it re-checks the state
			close(c.startingDone)
			c.startingDone = nil
		}
		c.lifecycleState = clientStateStopped
		c.pipelineCancel()
		proto, group := c.Protocol, c.goroutines
		started := c.protoStarted
		if !started {
			// A fetch may already hold the busy lock and send on this
			// instance. Never started, it would neither refuse the send nor
			// finish, so the fetch would wait forever with the lock held;
			// stopped, it refuses. Signalled under lifecycleMutex because
			// the stop unregisters the role, which must not remove the
			// registration of an instance a concurrent Start installs.
			//nolint:contextcheck // the callback marker makes this Stop only signal
			_ = proto.Stop(proto.CallbackContext())
		}
		// The callbacks below must not run under lifecycleMutex: one that
		// calls Stop or Start would wait for it forever. Once it is released
		// a concurrent Start may install a new protocol, so only proto's
		// requests are failed here.
		c.lifecycleMutex.Unlock()
		if inCallback {
			// A callback's goroutine may hold a range's deliveryMu or be the
			// watcher that is resolving the ranges.
			return nil
		}
		if err := c.joinProtocol(ctx, proto, group); err != nil {
			return fmt.Errorf("client.stop: join protocol: %w", err)
		}
		c.failOutstandingAfterDelivery(proto, protocol.ErrProtocolShuttingDown)
		return nil
	}
	defer c.lifecycleMutex.Unlock()
	c.pipelineCancel()

	c.Protocol.Logger().
		Debug("stopping client protocol",
			"component", "network",
			"protocol", ProtocolName,
			"connection_id", c.callbackContext.ConnectionId.String(),
		)

	var sendErr error
	// Check if protocol is already done before sending ClientDone message
	if !c.IsDone() {
		msg := NewMsgClientDone()
		sendCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		sendErr = c.SendMessageContextAndWait(sendCtx, msg)
		cancel()
		if errors.Is(sendErr, protocol.ErrProtocolShuttingDown) {
			sendErr = nil
		}
		if sendErr != nil {
			c.abandonIfOwed(ctx, sendErr)
		}
	}

	// Stop/unregister the underlying protocol instance first, then wait for
	// message handlers to finish before resolving outstanding requests.
	// The callback marker makes this Stop only signal; the wait follows
	// once lifecycleMutex is released.
	proto, group := c.Protocol, c.goroutines
	//nolint:contextcheck // the callback marker makes this Stop only signal
	_ = proto.Stop(proto.CallbackContext())
	c.lifecycleState = clientStateStopped

	// Release lock while waiting for protocol shutdown to avoid deadlock.
	c.lifecycleMutex.Unlock()
	if c.stopUnlockedHook != nil {
		c.stopUnlockedHook()
	}
	var joinErr error
	if !inCallback {
		joinErr = c.joinProtocol(ctx, proto, group)
	}
	if !inCallback && joinErr == nil {
		// Every request of proto is resolved with a terminal error. Each
		// request owns its own buffered channels, so a handler that is still
		// running cannot send on a closed channel and no waiter is stranded.
		// With lifecycleMutex released, a Start may have installed a new
		// instance and queued requests on it, so only proto's are failed.
		c.failOutstandingAfterDelivery(proto, protocol.ErrProtocolShuttingDown)
	}

	c.lifecycleMutex.Lock()
	// Unblock any goroutine waiting for an in-progress start.
	if c.startingDone != nil {
		close(c.startingDone)
		c.startingDone = nil
	}
	if joinErr != nil {
		return joinErr
	}
	return sendErr
}

func (c *Client) pipelineContext() context.Context {
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()
	return c.pipelineCtx
}

func (c *Client) pipelineError(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return protocol.ErrProtocolShuttingDown
	}
	return err
}

// GetBlockRange starts an async process to fetch all blocks in the specified range (inclusive).
// The provided callbacks are used for each block and when the batch is done.
//
// Only one GetBlockRange or GetBlock call is in progress at a time; a second
// call blocks until the first batch completes. Use RequestRange to keep
// multiple requests outstanding.
func (c *Client) GetBlockRange(start pcommon.Point, end pcommon.Point) error {
	return c.GetBlockRangeContext(context.Background(), start, end)
}

// GetBlockRangeContext is GetBlockRange bounded by ctx, which covers the call
// up to the server starting the batch. When ctx ends it returns ctx's error.
// A range already requested is not withdrawn: its blocks still reach the
// callbacks, and the next call waits for it to finish.
func (c *Client) GetBlockRangeContext(
	ctx context.Context,
	start pcommon.Point,
	end pcommon.Point,
) error {
	c.ProtocolInstance().Logger().
		Debug(
			fmt.Sprintf("calling GetBlockRange(start: {Slot: %d, Hash: %x}, end: {Slot: %d, Hash: %x})",
				start.Slot,
				start.Hash,
				end.Slot,
				end.Hash,
			),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	token, busyDone, err := c.acquireBusy(ctx)
	if err != nil {
		return fmt.Errorf("Client.GetBlockRange: acquire busy: %w", err)
	}
	req, err := c.sendRequestRange(
		ctx,
		start,
		end,
		deliveryCallback,
		false,
		0,
		false,
		token,
		0,
	)
	if err != nil {
		c.releaseBusy(token)
		return fmt.Errorf("Client.GetBlockRange: send request range: %w", err)
	}
	// Watch the instance the request went out on: a concurrent Start may
	// already have installed a newer one.
	protocolDone := req.protocol.DoneChan()
	_, err = awaitContext(ctx, req.goroutines, func() (struct{}, error) {
		// Wait for batch start
		if err := c.waitForBatchStart(req, protocolDone); err != nil {
			c.releaseBusy(token)
			return struct{}{}, fmt.Errorf(
				"Client.GetBlockRange: wait for batch start: %w", err,
			)
		}
		if !req.goroutines.Go(func() {
			c.releaseBusyOnProtocolDone(token, busyDone, protocolDone)
		}) {
			// Stop is past waiting for the protocol, so it is done.
			c.releaseBusy(token)
		}
		return struct{}{}, nil
	})
	return err
}

// awaitContext returns the result of wait, or ctx's error if ctx ends first.
// wait then runs on to completion on a goroutine of group, so that it still
// consumes the server's reply and releases what the request holds.
func awaitContext[T any](
	ctx context.Context,
	group *goroutineGroup,
	wait func() (T, error),
) (T, error) {
	if ctx.Done() == nil {
		return wait()
	}
	type outcome struct {
		value T
		err   error
	}
	result := make(chan outcome, 1)
	if !group.Go(func() {
		value, err := wait()
		result <- outcome{value, err}
	}) {
		// Stop is past waiting for the protocol, so wait cannot block.
		return wait()
	}
	select {
	case r := <-result:
		return r.value, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// GetBlock requests and returns a single block specified by the provided point.
// This is a synchronous call that returns the block or an error.
func (c *Client) GetBlock(point pcommon.Point) (ledger.Block, error) {
	return c.GetBlockContext(context.Background(), point)
}

// GetBlockContext is GetBlock bounded by ctx. When ctx ends it returns ctx's
// error. A block already requested is not withdrawn: it is received and
// discarded, and the next call waits for that to finish.
func (c *Client) GetBlockContext(
	ctx context.Context,
	point pcommon.Point,
) (ledger.Block, error) {
	c.ProtocolInstance().Logger().
		Debug(
			fmt.Sprintf("calling GetBlock(point: {Slot: %d, Hash: %x})", point.Slot, point.Hash),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	token, _, err := c.acquireBusy(ctx)
	if err != nil {
		return nil, fmt.Errorf("Client.GetBlock: acquire busy: %w", err)
	}
	req, err := c.sendRequestRange(
		ctx,
		point,
		point,
		deliveryChannel,
		false,
		0,
		false,
		token,
		0,
	)
	if err != nil {
		c.releaseBusy(token)
		return nil, fmt.Errorf("Client.GetBlock: send request range: %w", err)
	}
	// Watch the instance the request went out on: a concurrent Start may
	// already have installed a newer one.
	protocolDone := req.protocol.DoneChan()
	return awaitContext(ctx, req.goroutines, func() (ledger.Block, error) {
		// Wait for batch start
		if err := c.waitForBatchStart(req, protocolDone); err != nil {
			c.releaseBusy(token)
			return nil, fmt.Errorf(
				"Client.GetBlock: wait for batch start: %w", err,
			)
		}
		return c.awaitBlock(req, protocolDone, token)
	})
}

// awaitBlock resolves a deliveryChannel request once its batch has started.
// The block, the request completion, and the protocol shutdown can all be
// ready by the time this runs, and a select over ready cases picks at random,
// so every branch reports the outcome the request already has: a completed
// batch is only believed after checking for a delivered block, and a shutdown
// branch does not discard a result the handler already reported.
func (c *Client) awaitBlock(
	req *rangeRequest,
	protocolDone <-chan struct{},
	token uint64,
) (ledger.Block, error) {
	var block ledger.Block
	var batchDone error
	var batchIsDone bool
	select {
	case b := <-req.blockChan:
		block = b
	case err := <-req.doneChan:
		batchDone, batchIsDone = err, true
		select {
		case b := <-req.blockChan:
			block = b
		default:
		}
	case <-protocolDone:
		c.releaseBusy(token)
		return completedBlockOrShutdown(req, nil)
	}
	if batchIsDone {
		c.releaseBusy(token)
		if batchDone != nil {
			return nil, batchDone
		}
		if block == nil {
			// The peer completed the batch without sending a block
			return nil, ErrNoBlocks
		}
		return block, nil
	}
	return c.waitForBatchDone(req, protocolDone, token, block)
}

// waitForBatchDone waits for MsgBatchDone after the block has been delivered,
// so the protocol state machine completes the batch and returns to Idle. The
// completion and the protocol shutdown can be ready at once, so the shutdown
// branch reports the completion the request already has.
func (c *Client) waitForBatchDone(
	req *rangeRequest,
	protocolDone <-chan struct{},
	token uint64,
	block ledger.Block,
) (ledger.Block, error) {
	select {
	case err := <-req.doneChan:
		c.releaseBusy(token)
		if err != nil {
			return nil, err
		}
		return block, nil
	case <-protocolDone:
		c.releaseBusy(token)
		return completedBlockOrShutdown(req, block)
	}
}

// completedBlockOrShutdown resolves a GetBlock shutdown branch. A request can
// finish successfully just before protocol shutdown becomes observable, so a
// nil completion must preserve the block already delivered by the handler.
func completedBlockOrShutdown(
	req *rangeRequest,
	block ledger.Block,
) (ledger.Block, error) {
	if err := requestResultOrShutdown(req.doneChan); err != nil {
		return nil, fmt.Errorf(
			"completedBlockOrShutdown: request result or shutdown: %w",
			err,
		)
	}
	if block == nil {
		select {
		case block = <-req.blockChan:
		default:
		}
	}
	if block == nil {
		return nil, ErrNoBlocks
	}
	return block, nil
}

// RequestRange queues a request for the given block range without waiting for
// previously queued requests to complete, so the peer always has work in hand
// at a batch boundary. It returns the request ID, which the client reports in
// CallbackContext.RequestId for every block of the range and in the
// RangeDoneFunc call that completes it. Blocks are delivered through the same
// callbacks GetBlockRange uses.
//
// A fast peer's blocks or completion can reach the callbacks before
// RequestRange returns the ID. To match them without it, set req.Token: the
// client reports it in CallbackContext.RequestToken for the same callbacks,
// from before anything is sent. The token is opaque to the client, is not sent
// on the wire and is not checked for uniqueness; zero means no token.
//
// It blocks while the expected size of the outstanding requests would exceed
// the configured MaxInFlightBytes, and returns the context's error if the
// caller gives up first. A request larger than the whole bound is admitted
// once the queue is empty, so it cannot stall forever. With ExpectedBytes
// set, the protocol's ingress allowance is raised to cover the request
// before it is sent, so a peer answering promptly while the block consumer
// lags does not overflow the connection's ingress limit for block-fetch;
// without it, see RangeRequest.ExpectedBytes.
//
// The client must be configured with RequestPipelining and a RangeDoneFunc.
func (c *Client) RequestRange(
	ctx context.Context,
	req RangeRequest,
) (uint64, error) {
	if !c.config.RequestPipelining {
		return 0, ErrRequestPipeliningDisabled
	}
	if c.config.RangeDoneFunc == nil {
		return 0, errors.New(
			"block-fetch RequestRange requires a RangeDoneFunc callback",
		)
	}
	c.ProtocolInstance().Logger().
		Debug(
			fmt.Sprintf("calling RequestRange(start: {Slot: %d, Hash: %x}, end: {Slot: %d, Hash: %x})",
				req.Start.Slot,
				req.Start.Hash,
				req.End.Slot,
				req.End.Hash,
			),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	expectedBytes := req.ExpectedBytes
	if expectedBytes == 0 {
		expectedBytes = DefaultRequestExpectedBytes
	}
	if c.beforeRequestAdmission != nil {
		c.beforeRequestAdmission()
	}
	sent, err := c.sendRequestRange(
		ctx,
		req.Start,
		req.End,
		deliveryCallback,
		true,
		expectedBytes,
		req.ExpectedBytes != 0,
		0,
		req.Token,
	)
	if err != nil {
		return 0, fmt.Errorf("Client.RequestRange: send request range: %w", err)
	}
	return sent.id, nil
}

// maxInFlightBytes returns the configured in-flight byte bound, treating an
// unset value as the default. Config is built directly by some consumers, so
// the default cannot only be applied in NewConfig.
func (c *Client) maxInFlightBytes() uint64 {
	if c.config.MaxInFlightBytes == 0 {
		return DefaultMaxInFlightBytes
	}
	return c.config.MaxInFlightBytes
}

func (c *Client) maxBlocksPerRange() uint64 {
	if c.config.MaxBlocksPerRange == 0 {
		return DefaultMaxBlocksPerRange
	}
	return c.config.MaxBlocksPerRange
}

func (c *Client) maxRangeBytes() uint64 {
	if c.config.MaxRangeBytes == 0 {
		return DefaultMaxRangeBytes
	}
	return c.config.MaxRangeBytes
}

func (c *Client) rangeTimeout() time.Duration {
	if c.config.RangeTimeout == 0 {
		return DefaultRangeTimeout
	}
	return c.config.RangeTimeout
}

// hasInFlightCapacityLocked reports whether a pipelined request can reserve
// expectedBytes. Subtraction avoids wrapping at the top of the uint64 range.
// The caller must hold queueMutex.
func (c *Client) hasInFlightCapacityLocked(expectedBytes uint64) bool {
	lockcheck.Held(&c.queueMutex)
	if len(c.queue) == 0 {
		// An empty queue always admits, so a range larger than the whole
		// bound still makes progress instead of deadlocking.
		return true
	}
	limit := c.maxInFlightBytes()
	return c.inFlightBytes <= limit &&
		expectedBytes <= limit-c.inFlightBytes
}

func saturatingAdd(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}

func (req *rangeRequest) chargeBlock(
	now time.Time,
	encodedBytes uint64,
	maxBlocks uint64,
	maxBytes uint64,
) error {
	if err := req.deadlineError(now); err != nil {
		return fmt.Errorf("rangeRequest.chargeBlock: deadline error: %w", err)
	}
	if req.blocksReceived >= maxBlocks {
		return fmt.Errorf(
			"%w for request %d (limit %d)",
			ErrRangeBlockLimit,
			req.id,
			maxBlocks,
		)
	}
	if req.bytesReceived > maxBytes ||
		encodedBytes > maxBytes-req.bytesReceived {
		return fmt.Errorf(
			"%w for request %d (limit %d bytes)",
			ErrRangeByteLimit,
			req.id,
			maxBytes,
		)
	}
	req.blocksReceived++
	req.bytesReceived += encodedBytes
	return nil
}

func (req *rangeRequest) deadlineError(now time.Time) error {
	if req.deadline.IsZero() || now.Before(req.deadline) {
		return nil
	}
	return fmt.Errorf("%w for request %d", ErrRangeTimeout, req.id)
}

// updateIngressAllowanceLocked sets proto's ingress allowance to what its
// estimated outstanding requests may still draw from the peer, plus one
// maximum-size message for the batch framing around them. The allowance is
// raised before a request is sent and lowered only when it is resolved, by
// which point its whole reply has passed through the muxer, so every byte of
// a well-behaved reply is covered while it can be queued.
//
// An unestimated request has no bound that is both safe and never refuses an
// honest peer: block-fetch replies are bounded per block, not per range. So
// it adds nothing to the allowance, and while one is outstanding the
// protocol's ingress backpressure is on, which holds the peer back at the
// limit instead of failing the connection. The caller must hold queueMutex,
// which orders the updates.
func (c *Client) updateIngressAllowanceLocked(proto *protocol.Protocol) {
	lockcheck.Held(&c.queueMutex)
	if proto == nil {
		return
	}
	var outstanding uint64
	unestimated := false
	for _, req := range c.queue {
		if req.protocol == proto {
			outstanding = saturatingAdd(outstanding, req.ingressBytes)
			unestimated = unestimated || !req.estimated
		}
	}
	allowance := 0
	if outstanding > 0 {
		outstanding = saturatingAdd(
			outstanding,
			StreamingMaxPendingMessageBytes,
		)
		allowance = math.MaxInt
		if outstanding < uint64(math.MaxInt) {
			allowance = int(outstanding)
		}
	}
	// Adding or resolving one request changes only one of these: an
	// estimated request the allowance, an unestimated one the
	// backpressure. So the two calls need no particular order.
	proto.SetIngressBackpressure(unestimated)
	proto.SetIngressAllowance(allowance)
}

// waitForInFlightCapacity blocks until the in-flight byte budget can admit
// expectedBytes. It is called without rangeSendToken held, so a caller parked
// on the byte bound never delays another caller's queue append and send.
func (c *Client) waitForInFlightCapacity(
	ctx context.Context,
	protocolDone <-chan struct{},
	expectedBytes uint64,
) error {
	for {
		c.queueMutex.Lock()
		if c.hasInFlightCapacityLocked(expectedBytes) {
			c.queueMutex.Unlock()
			return nil
		}
		waitChan := c.bytesFreed
		c.queueMutex.Unlock()
		if c.beforeInFlightWait != nil {
			c.beforeInFlightWait()
		}
		select {
		case <-waitChan:
		case <-ctx.Done():
			return ctx.Err()
		case <-protocolDone:
			return protocol.ErrProtocolShuttingDown
		}
	}
}

func (c *Client) observeRange(start, end pcommon.Point) *muxer.WriteTrace {
	if c.writeRecorder == nil {
		return nil
	}
	point := func(p pcommon.Point) muxer.WritePoint {
		ret := muxer.WritePoint{Slot: p.Slot}
		switch len(p.Hash) {
		case 0:
		case 32:
			ret.HashLength = 32
			copy(ret.Hash[:], p.Hash)
		default:
			// Reject only the observation; protocol validation remains
			// responsible for the request's wire semantics.
			ret.HashLength = 1
		}
		return ret
	}
	return c.writeRecorder.Begin(muxer.WriteMetadata{
		Connection: c.writeConnection,
		Session:    c.writeSession,
		ProtocolID: ProtocolId,
		Start:      point(start), End: point(end),
	})
}

// sendRequestRange appends a request to the outstanding queue and sends its
// MsgRequestRange. A context-aware send token covers only the queue append and
// the MsgRequestRange enqueue, so FIFO queue order always matches wire order
// without holding queueMutex while a full protocol send queue blocks. Waiting
// for in-flight capacity happens outside the token; the reservation is
// rechecked under it, and the token is handed back before parking again.
func (c *Client) sendRequestRange(
	ctx context.Context,
	start pcommon.Point,
	end pcommon.Point,
	delivery requestDelivery,
	pipelined bool,
	expectedBytes uint64,
	estimated bool,
	busyToken uint64,
	requestToken uint64,
) (_ *rangeRequest, retErr error) {
	// The request can outlive its caller's wait, and replies are checked
	// against these hashes, so it must not share the caller's buffers.
	start.Hash = bytes.Clone(start.Hash)
	end.Hash = bytes.Clone(end.Hash)
	trace := c.observeRange(start, end)
	defer func() {
		if retErr != nil {
			reason := muxer.WriteFailureEnqueue
			if errors.Is(retErr, context.Canceled) ||
				errors.Is(retErr, context.DeadlineExceeded) ||
				errors.Is(retErr, ErrRangeTimeout) {
				reason = muxer.WriteFailureCanceled
			}
			trace.Fail(reason)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rangeDeadline := time.Now().Add(c.rangeTimeout())
	rangeCtx, cancelRange := context.WithDeadline(ctx, rangeDeadline)
	defer cancelRange()
	proto, group := c.protocolAndGoroutines()
	protocolDone := proto.DoneChan()
	var req *rangeRequest
	for {
		if pipelined {
			if err := c.waitForInFlightCapacity(
				rangeCtx,
				protocolDone,
				expectedBytes,
			); err != nil {
				return nil, c.rangeAdmissionError(ctx, err)
			}
		}
		select {
		case <-c.rangeSendToken:
		case <-rangeCtx.Done():
			return nil, c.rangeAdmissionError(ctx, rangeCtx.Err())
		case <-protocolDone:
			return nil, protocol.ErrProtocolShuttingDown
		}
		c.queueMutex.Lock()
		if pipelined && !c.hasInFlightCapacityLocked(expectedBytes) {
			// Another caller took the capacity between the wait and the
			// token. Hand the token back before parking again so no other
			// caller is held behind this one.
			c.queueMutex.Unlock()
			c.rangeSendToken <- struct{}{}
			continue
		}
		c.nextRequestId++
		var ingressBytes uint64
		if estimated {
			ingressBytes = saturatingAdd(expectedBytes, expectedBytes/10)
		}
		req = &rangeRequest{
			writeTrace:    trace,
			id:            c.nextRequestId,
			token:         requestToken,
			start:         start,
			end:           end,
			protocol:      proto,
			goroutines:    group,
			delivery:      delivery,
			pipelined:     pipelined,
			reservedBytes: expectedBytes,
			ingressBytes:  ingressBytes,
			estimated:     estimated,
			busyToken:     busyToken,
			hasBusyToken:  busyToken != 0,
			startChan:     make(chan error, 1),
			blockChan:     make(chan ledger.Block, 1),
			doneChan:      make(chan error, 1),
			deadline:      rangeDeadline,
			retired:       make(chan struct{}),
			sending:       true,
		}
		trace.SetRequestID(req.id)
		c.queue = append(c.queue, req)
		c.inFlightBytes = saturatingAdd(c.inFlightBytes, expectedBytes)
		c.updateIngressAllowanceLocked(proto)
		c.queueMutex.Unlock()
		break
	}
	// The token is held from the queue append through the MsgRequestRange
	// enqueue, which is what keeps queue order equal to wire order, and, when
	// the send fails, until the unsent request has left the queue: a range
	// queued behind it would otherwise get its answers. It is handed back
	// before any RangeDoneFunc below, so a callback that requests another
	// range cannot deadlock on it.
	if c.beforeRangeSend != nil {
		c.beforeRangeSend()
	}
	err := proto.SendMessageContextObserved(
		rangeCtx, NewMsgRequestRange(start, end), trace,
	)
	if err == nil && c.afterRangeSend != nil {
		c.afterRangeSend()
	}
	c.queueMutex.Lock()
	req.sending = false
	drainErr := req.drainErr
	if err != nil {
		// The request never reached the wire, so it can be removed without
		// disturbing the position of any other entry. A drain that already
		// took it out left it unresolved, so its caller gets only this error.
		c.removeLocked(req)
		if drainErr != nil {
			c.shutdownResolvedLocked()
		}
		c.queueMutex.Unlock()
		c.rangeSendToken <- struct{}{}
		return nil, c.rangeAdmissionError(ctx, err)
	}
	c.queueMutex.Unlock()
	c.rangeSendToken <- struct{}{}
	if drainErr != nil {
		// A drain took the request out of the queue before the send
		// succeeded and left it to be resolved here, now that its caller
		// will get the id.
		c.logShutdownCallbackError(proto, c.resolve(req, drainErr))
		c.shutdownResolvedDone()
		return req, nil
	}
	// A loop of the protocol instance, so that Stop and Connection.Close
	// join the deadline callbacks it runs. A refusal means the protocol is
	// stopping and the shutdown watcher retires the request.
	req.protocol.RunLoop("range deadline watcher", func() {
		c.watchRangeDeadline(req)
	})
	return req, nil
}

// deferIfSendingLocked reports whether a shutdown drain must leave req to its
// sender rather than resolve it, recording the drain's error for the sender
// to use if the send succeeds. The caller must hold queueMutex.
func (c *Client) deferIfSendingLocked(req *rangeRequest, err error) bool {
	lockcheck.Held(&c.queueMutex)
	if !req.sending {
		return false
	}
	if req.drainErr == nil {
		req.drainErr = err
		c.shutdownResolvingLocked()
	}
	return true
}

// resolvableLocked returns the drained requests a drain resolves itself,
// leaving those whose send is still in progress to their senders. The caller
// must hold queueMutex.
func (c *Client) resolvableLocked(
	drained []*rangeRequest,
	err error,
) []*rangeRequest {
	lockcheck.Held(&c.queueMutex)
	return slices.DeleteFunc(drained, func(req *rangeRequest) bool {
		return c.deferIfSendingLocked(req, err)
	})
}

// shutdownResolvingLocked records a shutdown resolution that has not run
// yet. The caller must hold queueMutex.
func (c *Client) shutdownResolvingLocked() {
	lockcheck.Held(&c.queueMutex)
	if c.shutdownResolving == 0 {
		c.shutdownResolved = make(chan struct{})
	}
	c.shutdownResolving++
}

// shutdownResolvedLocked records that a shutdown resolution has run. The
// caller must hold queueMutex.
func (c *Client) shutdownResolvedLocked() {
	lockcheck.Held(&c.queueMutex)
	c.shutdownResolving--
	if c.shutdownResolving == 0 {
		close(c.shutdownResolved)
	}
}

func (c *Client) shutdownResolvedDone() {
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	c.shutdownResolvedLocked()
}

// waitShutdownResolved waits until every shutdown resolution recorded so far
// has run.
func (c *Client) waitShutdownResolved() {
	c.queueMutex.Lock()
	if c.shutdownResolving == 0 {
		c.queueMutex.Unlock()
		return
	}
	resolved := c.shutdownResolved
	c.queueMutex.Unlock()
	<-resolved
}

// logShutdownCallbackError logs an error returned by a RangeDoneFunc that ran
// while resolving a request at shutdown, where there is no caller to return
// it to.
func (c *Client) logShutdownCallbackError(
	proto *protocol.Protocol,
	err error,
) {
	if err == nil {
		return
	}
	proto.Logger().
		Warn("range done callback failed during shutdown",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
			"error", err.Error(),
		)
}

func (c *Client) rangeAdmissionError(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return fmt.Errorf(
			"%w after %s",
			ErrRangeTimeout,
			c.rangeTimeout(),
		)
	}
	return err
}

func (c *Client) watchRangeDeadline(req *rangeRequest) {
	timer := time.NewTimer(time.Until(req.deadline))
	defer timer.Stop()
	select {
	case <-timer.C:
		err := fmt.Errorf(
			"%w for request %d after %s",
			ErrRangeTimeout,
			req.id,
			c.rangeTimeout(),
		)
		c.queueMutex.Lock()
		pending := make([]*rangeRequest, 0)
		found := false
		for _, queued := range c.queue {
			if queued.protocol == req.protocol {
				pending = append(pending, queued)
			}
			found = found || queued == req
		}
		if !found {
			c.queueMutex.Unlock()
			return
		}
		for _, queued := range pending {
			c.removeLocked(queued)
		}
		pending = c.resolvableLocked(pending, err)
		c.queueMutex.Unlock()
		// Remove the requests before stopping the protocol so its shutdown
		// watcher cannot replace the specific deadline failure with a generic
		// shutdown error.
		req.protocol.SendError(err)
		// Protocol shutdown interrupts a handler blocked on pipeline admission.
		// Serialize each terminal callback behind a handler that already claimed
		// that request. Only one request lock is held at a time, so callbacks for
		// an older protocol generation cannot block delivery on a restarted one.
		for _, queued := range pending {
			queued.deliveryMu.Lock()
			_ = c.resolve(queued, err)
			queued.deliveryMu.Unlock()
		}
	case <-req.retired:
	case <-req.protocol.DoneChan():
	}
}

// waitForBatchStart waits for the peer to accept a request, for the
// synchronous GetBlockRange and GetBlock paths.
func (c *Client) waitForBatchStart(
	req *rangeRequest,
	protocolDone <-chan struct{},
) error {
	select {
	case err := <-req.startChan:
		return err
	case <-protocolDone:
		return requestResultOrShutdown(req.startChan)
	}
}

// requestResultOrShutdown preserves a request result that was reported before
// its corresponding protocol shutdown became observable.
func requestResultOrShutdown(resultChan <-chan error) error {
	select {
	case err := <-resultChan:
		return err
	default:
		return protocol.ErrProtocolShuttingDown
	}
}

// removeLocked removes a request from the queue and releases its reserved
// bytes. The caller must hold queueMutex.
func (c *Client) removeLocked(req *rangeRequest) {
	lockcheck.Held(&c.queueMutex)
	for i, queued := range c.queue {
		if queued == req {
			c.queue = slices.Delete(c.queue, i, i+1)
			c.releaseBytesLocked(req.reservedBytes)
			c.updateIngressAllowanceLocked(req.protocol)
			return
		}
	}
}

// releaseBytesLocked returns reserved bytes to the in-flight budget and wakes
// every caller waiting for admission. The caller must hold queueMutex.
func (c *Client) releaseBytesLocked(reserved uint64) {
	lockcheck.Held(&c.queueMutex)
	if reserved > c.inFlightBytes {
		c.inFlightBytes = 0
	} else {
		c.inFlightBytes -= reserved
	}
	if c.bytesFreed != nil {
		close(c.bytesFreed)
	}
	c.bytesFreed = make(chan struct{})
}

// headForResponse returns the queue entry a response belongs to. Block-fetch
// responses are ordered, so that is always the head entry, and it must be in
// the state the response implies: streaming for MsgBlock and MsgBatchDone,
// not yet started for MsgStartBatch and MsgNoBlocks. Anything else is a peer
// that is talking out of turn, and is reported rather than applied to the
// following entry. The caller must hold queueMutex.
func (c *Client) headForResponse(
	msgName string,
	wantStarted bool,
) (*rangeRequest, error) {
	if len(c.queue) == 0 {
		return nil, fmt.Errorf(
			"%s: received %s with no outstanding range request",
			ProtocolName,
			msgName,
		)
	}
	req := c.queue[0]
	if req.started != wantStarted {
		return nil, fmt.Errorf(
			"%s: received %s for range request %d in the wrong order",
			ProtocolName,
			msgName,
			req.id,
		)
	}
	return req, nil
}

// resolve delivers a request's terminal outcome. It must be called without
// queueMutex held, because it can invoke a user callback.
func (c *Client) resolve(req *rangeRequest, err error) error {
	var callbackErr error
	req.resolveOnce.Do(func() {
		if err != nil && !errors.Is(err, ErrNoBlocks) {
			req.writeTrace.Abandon()
		}
		if req.retired != nil {
			close(req.retired)
		}
		if err != nil {
			// Release a caller that is still waiting for the batch to start.
			select {
			case req.startChan <- err:
			default:
			}
		}
		select {
		case req.doneChan <- err:
		default:
		}
		if req.hasBusyToken {
			c.releaseBusy(req.busyToken)
		}
		if req.pipelined && c.config.RangeDoneFunc != nil {
			callbackErr = c.config.RangeDoneFunc(
				c.callbackContextFor(req),
				err,
			)
		} else if !req.pipelined && err != nil &&
			req.started &&
			req.delivery == deliveryCallback &&
			c.config.BatchDoneFunc != nil &&
			!req.batchDoneReported.Load() {
			// GetBlockRange returns after MsgStartBatch, so an error that
			// resolves the request later cannot reach its caller. Report the
			// terminal outcome through the existing batch callback instead.
			callbackErr = c.config.BatchDoneFunc(
				c.callbackContextFor(req),
			)
		}
	})
	return callbackErr
}

// failOutstandingForProtocol takes proto's requests out of the queue and
// resolves them with err, except a request whose send is still in progress,
// which its sender resolves if the send succeeds (see rangeRequest.sending).
// A delayed shutdown watcher from an earlier client start must not resolve
// requests queued after the client has restarted with a new protocol
// instance.
func (c *Client) failOutstandingForProtocol(
	proto *protocol.Protocol,
	err error,
) {
	c.resolveOutstanding(
		proto,
		c.takeOutstandingForProtocol(proto, err),
		err,
		false,
	)
}

// failOutstandingAfterDelivery is failOutstandingForProtocol for a caller
// that can run while proto's receive loop is still delivering a block: each
// request is resolved only after a block handler that has claimed it
// returns, so its completion is never reported ahead of its blocks.
func (c *Client) failOutstandingAfterDelivery(
	proto *protocol.Protocol,
	err error,
) {
	c.resolveOutstanding(
		proto,
		c.takeOutstandingForProtocol(proto, err),
		err,
		true,
	)
}

// takeOutstandingForProtocol removes proto's requests from the queue and
// returns them for the caller to resolve.
func (c *Client) takeOutstandingForProtocol(
	proto *protocol.Protocol,
	err error,
) []*rangeRequest {
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	pending := make([]*rangeRequest, 0)
	remaining := make([]*rangeRequest, 0, len(c.queue))
	for _, req := range c.queue {
		if req.protocol == proto {
			pending = append(pending, req)
			c.releaseBytesLocked(req.reservedBytes)
			continue
		}
		remaining = append(remaining, req)
	}
	c.queue = remaining
	c.updateIngressAllowanceLocked(proto)
	pending = c.resolvableLocked(pending, err)
	if len(pending) > 0 {
		c.shutdownResolvingLocked()
	}
	return pending
}

// resolveOutstanding resolves requests taken out of the queue at shutdown,
// behind each request's deliveryMu when afterDelivery is set.
func (c *Client) resolveOutstanding(
	proto *protocol.Protocol,
	pending []*rangeRequest,
	err error,
	afterDelivery bool,
) {
	if len(pending) == 0 {
		return
	}
	defer c.shutdownResolvedDone()
	for _, req := range pending {
		if afterDelivery {
			req.deliveryMu.Lock()
		}
		resolveErr := c.resolve(req, err)
		if afterDelivery {
			req.deliveryMu.Unlock()
		}
		c.logShutdownCallbackError(proto, resolveErr)
	}
}

// failOutstandingOnProtocolDone resolves outstanding requests once the
// protocol shuts down.
func (c *Client) failOutstandingOnProtocolDone(proto *protocol.Protocol) {
	<-proto.DoneChan()
	c.failOutstandingForProtocol(proto, protocol.ErrProtocolShuttingDown)
}

// callbackContextFor returns the callback context for a request, carrying its
// FIFO identity and the marker of the protocol instance it went out on.
func (c *Client) callbackContextFor(req *rangeRequest) CallbackContext {
	ctx := c.callbackContext.withOwner(req.protocol)
	ctx.RequestId = req.id
	ctx.RequestToken = req.token
	return ctx
}

// messageHandler handles incoming protocol messages for the client.
func (c *Client) messageHandler(msg protocol.Message) error {
	var err error
	switch msg.Type() {
	case MessageTypeStartBatch:
		err = c.handleStartBatch()
	case MessageTypeNoBlocks:
		err = c.handleNoBlocks()
	case MessageTypeBlock:
		err = c.handleBlock(msg)
	case MessageTypeCompressedBlocks:
		err = c.handleCompressedBlocks(msg)
	case MessageTypeBatchDone:
		err = c.handleBatchDone()
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

// handleStartBatch handles the StartBatch message from the server.
func (c *Client) handleStartBatch() error {
	c.Protocol.Logger().
		Debug("starting batch",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.queueMutex.Lock()
	req, err := c.headForResponse("StartBatch", false)
	if err != nil {
		c.queueMutex.Unlock()
		return fmt.Errorf("Client.handleStartBatch: head for response: %w", err)
	}
	req.started = true
	c.queueMutex.Unlock()
	select {
	case req.startChan <- nil:
	default:
	}
	return nil
}

// handleNoBlocks handles the NoBlocks message from the server.
func (c *Client) handleNoBlocks() error {
	c.Protocol.Logger().
		Debug("no blocks returned",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.queueMutex.Lock()
	req, err := c.headForResponse("NoBlocks", false)
	if err != nil {
		c.queueMutex.Unlock()
		return fmt.Errorf("Client.handleNoBlocks: head for response: %w", err)
	}
	if err := req.deadlineError(time.Now()); err != nil {
		c.queueMutex.Unlock()
		return c.failRequest(req, err)
	}
	c.removeLocked(req)
	c.queueMutex.Unlock()
	return c.resolve(req, ErrNoBlocks)
}

// handleBlock handles the Block message from the server.
func (c *Client) handleBlock(msgGeneric protocol.Message) (retErr error) {
	msgGeneric, observation := unwrapReceived(msgGeneric)
	if observation != nil {
		at := time.Now()
		observation.update(func(r *ReceiveRecord) { r.HandlingStartedAt = at })
		defer func() { observation.finish(retErr) }()
	}
	if c.config != nil && c.config.Pipeline != nil &&
		!c.config.Pipeline.ValidatesPeerBlocks() {
		return ErrPipelineValidationRequired
	}
	c.Protocol.Logger().
		Debug("block returned",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	msg, ok := msgGeneric.(*MsgBlock)
	if !ok {
		return fmt.Errorf("%s: unexpected message type", ProtocolName)
	}
	c.queueMutex.Lock()
	req, err := c.headForResponse("Block", true)
	if err != nil {
		c.queueMutex.Unlock()
		return fmt.Errorf("Client.handleBlock: head for response: %w", err)
	}
	observation.setRange(req.id, req.blocksReceived, req.start, req.end)
	if err := req.chargeBlock(
		time.Now(),
		uint64(len(msg.Cbor())),
		c.maxBlocksPerRange(),
		c.maxRangeBytes(),
	); err != nil {
		c.queueMutex.Unlock()
		return c.failRequest(req, err)
	}
	if req.delivery == deliveryChannel {
		if req.blockDelivered {
			c.queueMutex.Unlock()
			return fmt.Errorf(
				"%s: received more than one block for single-block request %d",
				ProtocolName,
				req.id,
			)
		}
		req.blockDelivered = true
	}
	req.deliveryMu.Lock()
	c.queueMutex.Unlock()
	defer req.deliveryMu.Unlock()
	// Decode the wrapper and block header before delivering anything. The
	// response point must be correlated with the requested range; otherwise a
	// peer can inject an unrelated block into a valid batch.
	var wrappedBlock WrappedBlock
	if observation != nil {
		at := time.Now()
		observation.update(func(r *ReceiveRecord) { r.WrapperStartedAt = at })
	}
	if _, err := cbor.Decode(msg.WrappedBlock, &wrappedBlock); err != nil {
		if observation != nil {
			at := time.Now()
			observation.update(func(r *ReceiveRecord) {
				r.Failure, r.WrapperCompletedAt = ReceiveFailureWrapper, at
			})
		}
		return c.failRequest(
			req,
			fmt.Errorf("%s: decode error: %w", ProtocolName, err),
		)
	}
	pipelineDelivery := c.config.Pipeline != nil &&
		req.delivery == deliveryCallback
	observation.update(func(r *ReceiveRecord) {
		r.BlockType, r.HasBlockType = wrappedBlock.Type, true
		r.BlockBytes, r.Pipeline = len(wrappedBlock.RawBlock), pipelineDelivery
		r.WrapperCompletedAt = time.Now()
	})
	if c.config.BlockPreDecodeFunc != nil {
		cbCtx := c.callbackContextFor(req)
		if observation != nil {
			cbCtx.ReceiveObservationID, cbCtx.ReceivedAt = observation.id, observation.received
		}
		if err := c.config.BlockPreDecodeFunc(
			cbCtx,
			wrappedBlock.Type,
			wrappedBlock.RawBlock,
		); err != nil {
			observation.update(
				func(r *ReceiveRecord) { r.Failure = ReceiveFailureConsumer },
			)
			return c.failRequest(req, err)
		}
	}
	var block ledger.Block
	var decodeErr error
	if !pipelineDelivery {
		if observation != nil {
			at := time.Now()
			observation.update(
				func(r *ReceiveRecord) { r.DecodeStartedAt = at },
			)
		}
		block, decodeErr = ledger.NewBlockFromCbor(
			wrappedBlock.Type,
			wrappedBlock.RawBlock,
			lcommon.VerifyConfig{
				SkipBodyHashValidation: c.config.SkipBlockValidation,
			},
		)
		if observation != nil {
			at := time.Now()
			observation.update(func(r *ReceiveRecord) {
				r.DecodeCompletedAt, r.DecodeSucceeded = at, decodeErr == nil &&
					block != nil
			})
		}
	}
	if !pipelineDelivery && decodeErr != nil {
		// The era decoders return a typed nil pointer alongside their error
		// (see conway.NewConwayBlockFromCbor), and an interface holding one
		// is not itself nil, so a `block != nil` check would pass and every
		// method call on it would panic. Normalize to an untyped nil so a
		// failed decode cannot be mistaken for a usable block below.
		block = nil
	}
	// A raw callback decodes the payload itself, so a generic type decoder
	// that cannot represent the full wire layout must not fail the request
	// before the callback ever runs. This is how a block whose era tag
	// understates its actual shape -- a Dijkstra-shaped block tagged Conway,
	// say -- reaches a consumer that does understand it.
	//
	// A block the decoder rejected on validation is excluded: it was
	// representable, so the verdict stands and must not be routed around
	// (see blockLayoutRepresentable). What remains is the layout it could
	// not read at all.
	//
	// The rest of the condition is exactly "the raw callback is the consumer
	// that would receive this block", matching the delivery decisions made
	// below. Every other consumer wants a decoded block and keeps failing
	// here: GetBlock, which hands its caller a ledger.Block; BlockFunc; and
	// the block pipeline, which takes precedence over BlockRawFunc and does
	// its own typed decode (pipeline.decodeStage).
	rawFallback := decodeErr != nil &&
		req.delivery == deliveryCallback &&
		c.config.Pipeline == nil &&
		c.config.BlockRawFunc != nil &&
		!blockLayoutRepresentable(wrappedBlock.Type, wrappedBlock.RawBlock)
	observation.update(func(r *ReceiveRecord) { r.RawFallback = rawFallback })
	if decodeErr != nil && !rawFallback {
		observation.update(
			func(r *ReceiveRecord) { r.Failure = ReceiveFailureDecode },
		)
		return c.failRequest(req, decodeErr)
	}
	if !pipelineDelivery && decodeErr == nil && block == nil {
		// Not reachable through any current decoder, but the rest of this
		// function hands the block to a consumer, so state the contract
		// rather than relying on it.
		return c.failRequest(req, fmt.Errorf(
			"%s: block decoder returned no block and no error",
			ProtocolName,
		))
	}
	// Range correlation applies either way. Without a decoded block its
	// inputs are read straight from the block header CBOR, so a peer still
	// cannot inject an unrelated block into a valid batch by sending one the
	// type decoder rejects.
	var blockPoint pcommon.Point
	var prevHash []byte
	if !pipelineDelivery && block != nil {
		slot, err := ledgerbyron.SlotNumberFromBlockHeader(
			block.Header(),
			c.config.ByronSlotsPerEpoch,
		)
		if err != nil {
			return c.failRequest(req, fmt.Errorf("convert block slot: %w", err))
		}
		blockPoint = pcommon.NewPoint(
			slot,
			block.Hash().Bytes(),
		)
		blockPrevHash := block.PrevHash()
		prevHash = blockPrevHash.Bytes()
	} else {
		info, err := rawBlockHeaderInfoFromCbor(
			wrappedBlock.RawBlock,
			c.config.ByronSlotsPerEpoch,
		)
		if err != nil {
			observation.update(func(r *ReceiveRecord) { r.Failure = ReceiveFailureHeader })
			return c.failRequest(req, errors.Join(decodeErr, err))
		}
		blockPoint = info.point
		prevHash = info.prevHash
	}
	observation.update(func(r *ReceiveRecord) {
		r.Point, r.HasPoint = receivePoint(blockPoint), true
		copy(r.ParentHash[:], prevHash)
	})
	c.queueMutex.Lock()
	err = req.recordBlock(blockPoint, prevHash)
	c.queueMutex.Unlock()
	if err != nil {
		observation.update(
			func(r *ReceiveRecord) { r.Failure = ReceiveFailureRange },
		)
		return c.failRequest(req, err)
	}
	if observation != nil {
		at := time.Now()
		observation.update(func(r *ReceiveRecord) { r.CorrelatedAt = at })
	}
	// If pipeline is configured, submit to pipeline
	// Only use pipeline if we are in callback mode (GetBlockRange, RequestRange),
	// preserving GetBlock functionality.
	if pipelineDelivery {
		tip := pcommon.Tip{} // BlockFetch doesn't provide tip
		ctx := c.pipelineContext()
		err := c.config.Pipeline.Submit(
			ctx,
			wrappedBlock.Type,
			wrappedBlock.RawBlock,
			tip,
		)
		if err != nil {
			return c.failRequest(req, c.pipelineError(ctx, err))
		}
		return nil
	}
	// Check for shutdown
	select {
	case <-req.protocol.StopChan():
		observation.update(
			func(r *ReceiveRecord) { r.Failure = ReceiveFailureShutdown },
		)
		return c.failRequest(req, protocol.ErrProtocolShuttingDown)
	default:
	}
	// We use the callbacks when requesting ranges and the request's own
	// channel for a single block
	if req.delivery == deliveryCallback {
		cbCtx := c.callbackContextFor(req)
		if observation != nil {
			cbCtx.ReceiveObservationID, cbCtx.ReceivedAt = observation.id, observation.received
		}
		switch {
		case c.config.BlockRawFunc != nil:
			if observation != nil {
				at := time.Now()
				observation.update(
					func(r *ReceiveRecord) { r.CallbackStartedAt = at },
				)
			}
			err := c.config.BlockRawFunc(
				cbCtx,
				wrappedBlock.Type,
				wrappedBlock.RawBlock,
			)
			if observation != nil {
				at := time.Now()
				observation.update(
					func(r *ReceiveRecord) { r.CallbackCompletedAt = at },
				)
			}
			if err != nil {
				observation.update(
					func(r *ReceiveRecord) { r.Failure = ReceiveFailureConsumer },
				)
				return c.failRequest(req, err)
			}
		case c.config.BlockFunc != nil:
			if observation != nil {
				at := time.Now()
				observation.update(
					func(r *ReceiveRecord) { r.CallbackStartedAt = at },
				)
			}
			err := c.config.BlockFunc(cbCtx, wrappedBlock.Type, block)
			if observation != nil {
				at := time.Now()
				observation.update(
					func(r *ReceiveRecord) { r.CallbackCompletedAt = at },
				)
			}
			if err != nil {
				observation.update(
					func(r *ReceiveRecord) { r.Failure = ReceiveFailureConsumer },
				)
				return c.failRequest(req, err)
			}
		default:
			return c.failRequest(
				req,
				errors.New(
					"received block-fetch Block message but no callback function is defined",
				),
			)
		}
		return nil
	}
	select {
	case req.blockChan <- block:
	default:
	}
	return nil
}

// pointInRange reports whether a block's slot lies within the requested slot
// bounds. It deliberately ignores hashes: Byron places an epoch boundary block
// and the first main block of the epoch in the same slot, so a block sharing an
// endpoint's slot need not be that endpoint. Identity of the endpoints and the
// blocks between them is established by recordBlock.
func pointInRange(block, start, end pcommon.Point) bool {
	if start.Hash != nil && block.Slot < start.Slot {
		return false
	}
	if end.Hash != nil && block.Slot > end.Slot {
		return false
	}
	return true
}

func pointsEqual(a, b pcommon.Point) bool {
	return a.Slot == b.Slot && bytes.Equal(a.Hash, b.Hash)
}

// recordBlock validates and records the next block in a requested inclusive
// range. BlockFetch does not carry the expected interior points on the wire,
// so continuity is established from each block's previous hash. It takes the
// point and previous hash rather than a block so it applies equally to a
// block delivered raw, whose typed decode is the consumer's job. The caller
// must hold queueMutex.
func (req *rangeRequest) recordBlock(
	blockPoint pcommon.Point,
	prevHash []byte,
) error {
	if !pointInRange(blockPoint, req.start, req.end) {
		return fmt.Errorf(
			"%s: received block outside requested range: slot=%d hash=%x",
			ProtocolName,
			blockPoint.Slot,
			blockPoint.Hash,
		)
	}
	if req.hasLastPoint && req.end.Hash != nil &&
		pointsEqual(req.lastPoint, req.end) {
		return fmt.Errorf(
			"%s: received block beyond requested range end: slot=%d hash=%x",
			ProtocolName,
			blockPoint.Slot,
			blockPoint.Hash,
		)
	}
	if !req.hasLastPoint {
		if req.start.Hash != nil && !pointsEqual(blockPoint, req.start) {
			return fmt.Errorf(
				"%s: first received block does not match requested range start: slot=%d hash=%x",
				ProtocolName,
				blockPoint.Slot,
				blockPoint.Hash,
			)
		}
	} else {
		if pointsEqual(blockPoint, req.lastPoint) {
			return fmt.Errorf(
				"%s: received duplicate block in requested range: slot=%d hash=%x",
				ProtocolName,
				blockPoint.Slot,
				blockPoint.Hash,
			)
		}
		if blockPoint.Slot < req.lastPoint.Slot {
			return fmt.Errorf(
				"%s: received block before previous range point: slot=%d previous_slot=%d",
				ProtocolName,
				blockPoint.Slot,
				req.lastPoint.Slot,
			)
		}
		if !bytes.Equal(prevHash, req.lastPoint.Hash) {
			return fmt.Errorf(
				"%s: received block does not follow previous range point: slot=%d hash=%x previous_hash=%x",
				ProtocolName,
				blockPoint.Slot,
				blockPoint.Hash,
				req.lastPoint.Hash,
			)
		}
	}
	req.lastPoint = blockPoint
	req.hasLastPoint = true
	return nil
}

// failRequest retires a request that cannot be completed and returns the
// error so the protocol is torn down, matching the previous behavior of
// releasing the busy lock before returning a handler error.
func (c *Client) failRequest(req *rangeRequest, err error) error {
	c.queueMutex.Lock()
	retired := len(c.queue) > 0 && c.queue[0] == req
	if retired {
		c.removeLocked(req)
	}
	c.queueMutex.Unlock()
	if retired {
		if resolveErr := c.resolve(req, err); resolveErr != nil {
			return errors.Join(err, resolveErr)
		}
	}
	return err
}

// handleBatchDone handles the BatchDone message from the server.
func (c *Client) handleBatchDone() error {
	c.Protocol.Logger().
		Debug("batch done",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.queueMutex.Lock()
	req, err := c.headForResponse("BatchDone", true)
	if err != nil {
		c.queueMutex.Unlock()
		return fmt.Errorf("Client.handleBatchDone: head for response: %w", err)
	}
	if err := req.deadlineError(time.Now()); err != nil {
		c.queueMutex.Unlock()
		return c.failRequest(req, err)
	}
	if !req.hasLastPoint || !pointsEqual(req.lastPoint, req.end) {
		c.queueMutex.Unlock()
		return c.failRequest(
			req,
			fmt.Errorf(
				"%s: batch completed before requested range end: slot=%d hash=%x",
				ProtocolName,
				req.end.Slot,
				req.end.Hash,
			),
		)
	}
	c.queueMutex.Unlock()
	if c.config.Pipeline != nil && req.delivery == deliveryCallback {
		ctx := c.pipelineContext()
		if c.testBatchFence != nil {
			c.testBatchFence()
		}
		if err := c.config.Pipeline.Fence(ctx); err != nil {
			return c.failRequest(req, c.pipelineError(ctx, err))
		}
	}
	c.queueMutex.Lock()
	if !req.pipelined && req.delivery == deliveryCallback &&
		c.config.BatchDoneFunc != nil {
		req.batchDoneReported.Store(true)
	}
	c.removeLocked(req)
	c.queueMutex.Unlock()
	// Notify the user if requested. A pipelined request reports completion
	// through RangeDoneFunc in resolve() instead, so it gets exactly one
	// completion callback.
	if !req.pipelined && req.delivery == deliveryCallback &&
		c.config.BatchDoneFunc != nil {
		if err := c.config.BatchDoneFunc(c.callbackContextFor(req)); err != nil {
			// The request is already retired; still resolve it so no caller
			// is left waiting for a batch that will not be reported.
			if resolveErr := c.resolve(req, err); resolveErr != nil {
				return errors.Join(err, resolveErr)
			}
			return fmt.Errorf(
				"Client.handleBatchDone: run batch done callback: %w",
				err,
			)
		}
	}
	return c.resolve(req, nil)
}
