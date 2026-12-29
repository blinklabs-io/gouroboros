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

package chainsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/blinklabs-io/gouroboros/internal/chanlock"
	"github.com/blinklabs-io/gouroboros/ledger"
	ledgerbyron "github.com/blinklabs-io/gouroboros/ledger/byron"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/pipeline"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

type clientLifecycleState uint8

const (
	clientStateNew clientLifecycleState = iota
	clientStateStarting
	clientStateRunning
	clientStateStopping
	clientStateStopped
)

// Client implements the ChainSync client
type Client struct {
	*protocol.Protocol
	// protocolMu guards the replacement of Protocol. It is replaced only with
	// lifecycleMutex also held, so a holder of that lock, and the instance's
	// own handlers, read it without protocolMu.
	protocolMu      sync.RWMutex
	config          *Config
	callbackContext CallbackContext
	// busyMutex is a busy gate serializing request operations: while it is
	// held no sync loop is started and no other holder sends a request. It
	// can be handed to a callee to unlock, as quiesceSync and StopAfterDrain
	// do. A Stop that cannot get it proceeds without it.
	busyMutex chanlock.Mutex
	// lifecycleMutex guards lifecycleState, startingDone, stoppingDone,
	// activeOperations, operationsDrained, protocolStarted,
	// readyForNextBlockChan and sends on it, outstandingRequestNext,
	// requestNextDrained, stoppedWithoutDone, syncLoopStop, syncLoopDone,
	// syncStopRequests, the window* fields, awaitReplyCtx, awaitReplyCancel,
	// lastTip and haveLastTip. It also orders syncLoopWaitGroup.Add before
	// the Wait of a stop. It is taken after busyMutex.
	lifecycleMutex         sync.Mutex
	lifecycleState         clientLifecycleState
	startingDone           chan struct{}
	stoppingDone           chan struct{}
	activeOperations       int
	operationsDrained      chan struct{}
	protocolStarted        bool
	readyForNextBlockChan  chan bool
	syncLoopWaitGroup      sync.WaitGroup
	outstandingRequestNext int
	requestNextDrained     chan struct{}
	// stoppedWithoutDone is set, under lifecycleMutex, when a stop reported
	// ErrStoppedWithoutDone. The server may still reply to the abandoned
	// requests, so Start must not register a new instance on this connection.
	stoppedWithoutDone bool
	// syncLoopStop and syncLoopDone belong to the most recently started sync
	// loop. Closing syncLoopStop makes that loop exit; the loop closes
	// syncLoopDone on its way out.
	syncLoopStop chan struct{}
	syncLoopDone chan struct{}
	// syncStopRequests counts callbacks that returned ErrStopSyncProcess.
	syncStopRequests int
	// The client's position for the sync window, from the last reply
	// delivered; see windowTarget. Guarded by lifecycleMutex.
	windowPlacement  windowPlacement
	windowPosBlock   uint64
	windowTipBlock   uint64
	awaitReplyCtx    context.Context
	awaitReplyCancel context.CancelFunc
	protoOptions     protocol.ProtocolOptions
	// The test hooks make lifecycle interleavings deterministic without changing
	// production behavior.
	testStopInitiated          func()
	testStopWaitingForComplete func()
	// testPipelineStopWatcherExit, when set, runs as the pipeline stop
	// watcher returns.
	testPipelineStopWatcherExit     func()
	testStopBusyLockTimeout         time.Duration
	testStartBeforeProtocolStart    func()
	testIntersectRequestSent        func()
	testInitialRequestBeforeEnqueue func()
	testInitialRequestAfterEnqueue  func()
	testSyncLoopBeforeBusyLock      func()
	testSyncLoopBeforeRequestNext   func()
	testSyncLoopAfterRequestNext    func()
	testAwaitReplyBeforeFence       func()
	testQuiesceBeforeLoopStopClose  func()
	testRollForwardBeforeAnswered   func()
	testTipAfterSyncCheck           func()

	// want* only processes one request per message reply received from the server. If the message
	// request fails, it is the responsibility of the caller to clear the channel.
	wantCurrentTipChan     chan chan<- Tip
	wantFirstBlockChan     chan chan<- clientPointResult
	wantIntersectFoundChan chan intersectRequest

	// lastTip is the server's tip from the last reply handled on the
	// current protocol instance; haveLastTip is false until one arrives.
	// Guarded by lifecycleMutex.
	lastTip     Tip
	haveLastTip bool
}

type clientPointResult struct {
	tip   Tip
	point pcommon.Point
	error error
}

type intersectRequest struct {
	points     []pcommon.Point
	resultChan chan<- clientPointResult
}

// NewClient returns a new ChainSync client object
func NewClient(
	protoOptions protocol.ProtocolOptions,
	cfg *Config,
) *Client {
	if cfg == nil {
		tmpCfg := defaultConfig()
		cfg = &tmpCfg
	}
	// Apply defaults for zero values to handle Config{} created without NewConfig()
	config := *cfg
	if config.PipelineLimit == 0 {
		config.PipelineLimit = DefaultPipelineLimit
	}
	if config.RecvQueueSize == 0 {
		config.RecvQueueSize = DefaultRecvQueueSize
	}
	c := &Client{
		config:                &config,
		protoOptions:          protoOptions,
		lifecycleState:        clientStateNew,
		readyForNextBlockChan: nil,
		busyMutex:             chanlock.New(),
	}
	c.callbackContext = CallbackContext{
		Client:             c,
		ConnectionId:       protoOptions.ConnectionId,
		ConnectionDoneChan: protoOptions.ConnectionDoneChan,
	}
	c.initProtocol()
	return c
}

func (c *Client) initProtocol() {
	if c.awaitReplyCancel != nil {
		c.awaitReplyCancel()
	}
	c.awaitReplyCtx, c.awaitReplyCancel = context.WithCancel(
		context.Background(),
	)

	// Use node-to-client protocol ID
	ProtocolId := ProtocolIdNtC
	msgFromCborFunc := NewMsgFromCborNtC
	if c.protoOptions.Mode == protocol.ProtocolModeNodeToNode {
		// Use node-to-node protocol ID
		ProtocolId = ProtocolIdNtN
		msgFromCborFunc = NewMsgFromCborNtN
	}

	// Recreate channels
	// Use buffered channel with size equal to PipelineLimit to ensure all pipelined
	// block signals can be queued without blocking. With pipelining, up to PipelineLimit
	// blocks can be in-flight, each generating one signal. A smaller buffer would cause
	// signals to be dropped (with non-blocking sends) or deadlock (with blocking sends
	// while holding lifecycleMutex).
	c.readyForNextBlockChan = make(chan bool, c.config.PipelineLimit)
	c.wantCurrentTipChan = make(chan chan<- Tip, 1)
	c.wantFirstBlockChan = make(chan chan<- clientPointResult, 1)
	c.wantIntersectFoundChan = make(chan intersectRequest, 1)

	// Select base state map based on protocol mode.
	// Default to NtC (matching ProtocolId/CBOR defaults above) so that
	// callers who omit Mode get consistent NtC behaviour throughout.
	stateMap := StateMapNtC.Copy()
	if c.protoOptions.Mode == protocol.ProtocolModeNodeToNode {
		stateMap = stateMapNtN(c.config != nil && c.config.PostQuantum)
	}
	// Override timeouts from config only for NtN mode.
	// NtC mode intentionally has no timeouts per Ouroboros spec (Table 3.9).
	if c.protoOptions.Mode == protocol.ProtocolModeNodeToNode {
		if entry, ok := stateMap[stateIntersect]; ok {
			entry.Timeout = c.config.IntersectTimeout
			stateMap[stateIntersect] = entry
		}
		if entry, ok := stateMap[stateIdle]; ok && c.config.IdleTimeout != 0 {
			entry.Timeout = c.config.IdleTimeout
			stateMap[stateIdle] = entry
		}
		for _, state := range []protocol.State{stateCanAwait, stateMustReply} {
			if entry, ok := stateMap[state]; ok {
				if entry.TimeoutFunc != nil {
					// Dynamic timeout (e.g. MustReplyTimeoutFunc) takes precedence; skip override.
					continue
				}
				entry.Timeout = c.config.BlockTimeout
				stateMap[state] = entry
			}
		}
	}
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
		MessageFromCborFunc: msgFromCborFunc,
		StateMap:            stateMap,
		InitialState:        stateIdle,
	}
	if c.config != nil {
		protoConfig.RecvQueueSize = c.config.RecvQueueSize
	}
	p := protocol.New(protoConfig)
	c.protocolMu.Lock()
	c.Protocol = p
	c.protocolStarted = false
	c.protocolMu.Unlock()
}

// startPipelineStopWatcher cancels the pipeline fence once p begins to stop.
// It runs as one of p's loops, so p's Stop waits for it.
func (c *Client) startPipelineStopWatcher(p *protocol.Protocol) {
	if c.config.Pipeline == nil {
		return
	}
	fenceCtx := c.awaitReplyCtx
	fenceCancel := c.awaitReplyCancel
	exitHook := c.testPipelineStopWatcherExit
	started := p.RunLoop("chainsync pipeline stop watcher", func() {
		select {
		case <-p.StopChan():
			fenceCancel()
		case <-fenceCtx.Done():
		}
		if exitHook != nil {
			exitHook()
		}
	})
	if !started {
		// p's goroutines are already joined, so it has stopped.
		fenceCancel()
	}
}

func (c *Client) ProtocolInstance() *protocol.Protocol {
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	return c.Protocol
}

func (c *Client) beginOperation() (
	*protocol.Protocol,
	chan bool,
	<-chan struct{},
	func(),
	error,
) {
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()
	if c.lifecycleState != clientStateRunning ||
		c.readyForNextBlockChan == nil {
		return nil, nil, nil, nil, protocol.ErrProtocolShuttingDown
	}
	proto := c.ProtocolInstance()
	c.activeOperations++
	return proto, c.readyForNextBlockChan, proto.DoneChan(), c.endOperation, nil
}

func (c *Client) endOperation() {
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()
	c.activeOperations--
	if c.lifecycleState == clientStateStopping &&
		c.activeOperations == 0 && c.operationsDrained != nil {
		close(c.operationsDrained)
		c.operationsDrained = nil
	}
}

// Start starts the client, or restarts it after Stop or StopAfterDrain with a
// new protocol instance on the same connection. After a Stop that gave up on
// the connection (see Stop), Start does nothing: the server may still answer
// the abandoned requests, and the connection is being closed.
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

		case clientStateStopping:
			// Wait until the running sync loop has stopped before replacing the
			// protocol and its channels.
			ch := c.stoppingDone
			c.lifecycleMutex.Unlock()
			if ch != nil {
				<-ch
			}
			continue

		case clientStateStopped, clientStateNew:
			if c.stoppedWithoutDone {
				c.lifecycleMutex.Unlock()
				return
			}
			// We will be the goroutine that performs initialization/start.
			// Save previous state before transitioning to prevent other goroutines from also starting.
			prevState := c.lifecycleState
			c.lifecycleState = clientStateStarting
			ch := make(chan struct{})
			c.startingDone = ch

			oldProto := c.Protocol
			oldProtoStarted := c.protocolStarted
			var oldDone <-chan struct{}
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
			if c.lifecycleState != clientStateStarting || c.startingDone != ch {
				if c.startingDone == ch {
					close(ch)
					c.startingDone = nil
				}
				c.lifecycleMutex.Unlock()
				return
			}

			// Reinitialize protocol when transitioning from stopped->start (or if nil).
			// This recreates internal channels that may have been closed on Stop().
			if c.Protocol == nil || prevState == clientStateStopped {
				c.initProtocol()
				// The stopped instance delivered MsgDone, so the server
				// owes it nothing: a stop that could not deliver it leaves
				// the client stopped (stoppedWithoutDone).
				c.outstandingRequestNext = 0
				c.requestNextDrained = nil
				c.haveLastTip = false
			}

			proto := c.ProtocolInstance()
			proto.Logger().
				Debug("starting client protocol",
					"component", "network",
					"protocol", ProtocolName,
					"connection_id", c.callbackContext.ConnectionId.String(),
				)
			c.lifecycleMutex.Unlock()
			if c.testStartBeforeProtocolStart != nil {
				c.testStartBeforeProtocolStart()
			}
			c.lifecycleMutex.Lock()
			if c.lifecycleState != clientStateStarting || c.startingDone != ch {
				c.lifecycleMutex.Unlock()
				return
			}
			proto.Start()
			c.startPipelineStopWatcher(proto)
			c.protocolStarted = true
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

// Stop sends a Done message and transitions the client to the Stopped state.
// After waiting for any busy operation, it allows up to 250ms for delivery.
// Delivery errors are returned after shutdown; an already shutting-down
// protocol is treated as successfully stopped.
//
// MsgDone is legal only once every request has been answered. If a reply is
// still owed when the 250ms run out, as at the chain tip after
// MsgAwaitReply, the server may still send it, so Stop gives up on the
// connection: it reports ErrStoppedWithoutDone on the protocol's error
// channel, stops the muxer, which closes the connection, and leaves the
// client so that Start does not start it again. The return value is then
// the delivery error, such as context.DeadlineExceeded, not
// ErrStoppedWithoutDone. Use StopAfterDrain to stop and later restart on the
// same connection.
//
// Stop signals shutdown at once. When ctx is the Context of a
// CallbackContext this client passed to a callback, Stop returns without
// waiting for the protocol and the sync loop, since the goroutine running
// the callback may be one of them; the stop completes once the callback
// returns. Otherwise it waits until they have finished, or until ctx is
// done, in which case it returns ctx.Err() and shutdown still proceeds.
func (c *Client) Stop(ctx context.Context) error {
	c.lifecycleMutex.Lock()
	switch c.lifecycleState {
	case clientStateNew, clientStateStopped:
		c.lifecycleMutex.Unlock()
		return nil
	case clientStateStarting:
		// Protocol.Start has not been called yet. Mark this start generation as
		// stopped and unblock its waiters without waiting on DoneChan, which an
		// unstarted protocol never closes.
		c.lifecycleState = clientStateStopped
		c.awaitReplyCancel()
		if c.startingDone != nil {
			close(c.startingDone)
			c.startingDone = nil
		}
		c.lifecycleMutex.Unlock()
		return nil
	case clientStateStopping:
		ch := c.stoppingDone
		proto := c.ProtocolInstance()
		c.lifecycleMutex.Unlock()
		if c.testStopWaitingForComplete != nil {
			c.testStopWaitingForComplete()
		}
		if ch != nil {
			if err := c.waitStopped(ctx, proto, ch); err != nil {
				return fmt.Errorf("Client.Stop: wait stopped: %w", err)
			}
		}
		// Join the protocol's goroutines too, unless ctx marks proto.
		return proto.Stop(ctx)
	case clientStateRunning:
		c.lifecycleState = clientStateStopping
		// AwaitReply runs on the protocol receive loop. Cancel its pipeline fence
		// before Stop waits for DoneChan, otherwise each waits for the other.
		c.awaitReplyCancel()
		stoppingDone := make(chan struct{})
		c.stoppingDone = stoppingDone
		operationsDrained := make(chan struct{})
		c.operationsDrained = operationsDrained
		if c.activeOperations == 0 {
			close(operationsDrained)
			c.operationsDrained = nil
		}
		proto := c.ProtocolInstance()
		if c.testStopInitiated != nil {
			c.testStopInitiated()
		}
		c.lifecycleMutex.Unlock()

		return c.stopRunning(
			ctx, proto, stoppingDone, operationsDrained, nil,
		)
	default:
		c.lifecycleState = clientStateStopped
		c.lifecycleMutex.Unlock()
		return nil
	}
}

// stopOptions adjusts stopRunning for StopAfterDrain, which already holds
// busyMutex and an operation slot and bounds the Done send by its own context.
type stopOptions struct {
	busyHeld     bool
	ownOperation func()
}

func (c *Client) stopRunning(
	ctx context.Context,
	proto *protocol.Protocol,
	stoppingDone chan struct{},
	operationsDrained <-chan struct{},
	opts *stopOptions,
) error {
	if opts != nil && opts.busyHeld {
		return c.finishStop(
			ctx, proto, stoppingDone, operationsDrained, true, opts,
		)
	}
	busyLockTimeout := 5 * time.Second
	if c.testStopBusyLockTimeout > 0 {
		busyLockTimeout = c.testStopBusyLockTimeout
	}
	// The holder may be waiting for a reply that only this callback's
	// goroutine can deliver, so a Stop from a callback does not wait for
	// it; nor does a Stop whose ctx is done.
	busyLocked := c.busyMutex.TryLock()
	if !busyLocked && protocol.CallbackOwner(ctx) != proto {
		deadline := time.NewTimer(busyLockTimeout)
		defer deadline.Stop()
		select {
		case <-ctx.Done():
		case <-deadline.C:
		case c.busyMutex <- struct{}{}:
			busyLocked = true
		}
	}

	return c.finishStop(
		ctx, proto, stoppingDone, operationsDrained, busyLocked, opts,
	)
}

// abandonIfOwed handles a MsgDone that was not delivered in time. MsgDone is
// legal only in StIdle, so if a request is unanswered or the state is not
// StIdle, it is still queued behind the server's reply and never will be
// sent: the server keeps that request's state and may yet reply, which a
// protocol instance started on this connection would receive in StIdle. The
// connection is then closed, as the reference does when a mini-protocol does
// not terminate in time. A MsgDone that was sendable but slow to write may
// still reach the peer, which then owes nothing, so it is left alone.
func (c *Client) abandonIfOwed(
	ctx context.Context,
	proto *protocol.Protocol,
	sendErr error,
) {
	c.lifecycleMutex.Lock()
	owed := c.outstandingRequestNext > 0 || !proto.IsInTerminalOrIdleState()
	if owed {
		// The connection closes on its own goroutine, so Start refuses to
		// restart in the meantime.
		c.stoppedWithoutDone = true
	}
	c.lifecycleMutex.Unlock()
	if !owed {
		return
	}
	// Report the error before stopping, while SendError still reaches the
	// error channel. SendError drops it if nothing receives, so the muxer is
	// stopped as well: no reply can then reach this connection.
	proto.SendError(fmt.Errorf("%w: %w", ErrStoppedWithoutDone, sendErr))
	if c.protoOptions.Muxer != nil {
		// Only signal, with a done context: the connection's shutdown
		// joins the muxer.
		signal, cancel := context.WithCancel(ctx)
		cancel()
		_ = c.protoOptions.Muxer.Stop(signal)
	}
}

func (c *Client) finishStop(
	ctx context.Context,
	proto *protocol.Protocol,
	stoppingDone chan struct{},
	operationsDrained <-chan struct{},
	busyLocked bool,
	opts *stopOptions,
) error {
	proto.Logger().
		Debug("stopping client protocol",
			"component", "network",
			"protocol", ProtocolName,
			"connection_id", c.callbackContext.ConnectionId.String(),
		)

	var sendErr error
	// Check if protocol is already done before sending Done message
	if !proto.IsDone() {
		msg := NewMsgDone()
		timeout := 250 * time.Millisecond
		if opts != nil {
			timeout = 5 * time.Second
		}
		sendCtx, cancel := context.WithTimeout(ctx, timeout)
		sendErr = proto.SendMessageContextAndWait(sendCtx, msg)
		cancel()
		if errors.Is(sendErr, protocol.ErrProtocolShuttingDown) {
			sendErr = nil
		}
		if sendErr != nil {
			c.abandonIfOwed(ctx, proto, sendErr)
		}
	}
	if busyLocked {
		c.busyMutex.Unlock()
	}
	if opts != nil && opts.ownOperation != nil {
		// finishStop waits for operations below, so release this one first.
		opts.ownOperation()
	}

	// Close readyForNextBlockChan to signal syncLoop to exit
	c.lifecycleMutex.Lock()
	if c.readyForNextBlockChan != nil {
		close(c.readyForNextBlockChan)
		c.readyForNextBlockChan = nil
	}
	c.lifecycleMutex.Unlock()

	// Stop/unregister the underlying protocol instance, then wait for it and
	// the sync loop to finish before allowing a restart to replace their
	// state. The wait runs on its own goroutine so that a Stop called from
	// one of proto's callbacks, which must not wait for its own goroutine,
	// still completes the stop once the callback returns.
	_ = proto.Stop(proto.CallbackContext()) //nolint:contextcheck // the callback marker makes this Stop only signal
	go func() {
		<-proto.DoneChan()
		c.syncLoopWaitGroup.Wait()
		<-operationsDrained

		c.lifecycleMutex.Lock()
		c.lifecycleState = clientStateStopped
		if c.stoppingDone == stoppingDone {
			close(stoppingDone)
			c.stoppingDone = nil
		}
		c.lifecycleMutex.Unlock()
	}()
	if err := c.waitStopped(ctx, proto, stoppingDone); err != nil {
		return fmt.Errorf("Client.finishStop: wait stopped: %w", err)
	}
	if protocol.CallbackOwner(ctx) != proto {
		if err := proto.Stop(ctx); err != nil {
			return fmt.Errorf("Client.finishStop: stop protocol: %w", err)
		}
	}
	return sendErr
}

// waitStopped waits for a stop to complete, unless ctx is the context of a
// callback proto runs, or until ctx is done.
func (c *Client) waitStopped(
	ctx context.Context,
	proto *protocol.Protocol,
	stoppingDone <-chan struct{},
) error {
	if protocol.CallbackOwner(ctx) == proto {
		return nil
	}
	select {
	case <-stoppingDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// GetCurrentTip returns the server's current chain tip.
//
// While a MsgRequestNext is unanswered, as during a Sync, it returns the tip
// carried by the last reply the client handled, without a round trip: every
// MsgRollForward, MsgRollBackward and intersect answer carries the server's
// tip, and MsgFindIntersect could not be sent until every outstanding
// request is answered, which at the chain tip means until the chain grows.
// Otherwise it sends MsgFindIntersect with no points and returns the tip in
// the server's answer, after waiting for any operation that holds the
// client, such as Jump. A callback that runs with no MsgRequestNext
// unanswered, such as IntersectFoundFunc, must not call GetCurrentTip: the
// answer is delivered on the goroutine that runs the callbacks, so the call
// returns only when the client stops, with protocol.ErrProtocolShuttingDown.
func (c *Client) GetCurrentTip() (*Tip, error) {
	proto, _, doneChan, endOperation, err := c.beginOperation()
	if err != nil {
		return nil, fmt.Errorf("Client.GetCurrentTip: begin operation: %w", err)
	}
	defer endOperation()
	if tip, ok := c.tipDuringSync(); ok {
		return &tip, nil
	}
	if c.testTipAfterSyncCheck != nil {
		c.testTipAfterSyncCheck()
	}
	proto.Logger().
		Debug("calling GetCurrentTip()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	// DoneChan closes only after the receive loop returns. A call from a
	// callback blocks that loop, so StopChan is what releases it.
	stopChan := proto.StopChan()
	done := atomic.Bool{}
	requestResultChan := make(chan Tip, 1)
	requestErrorChan := make(chan error, 1)
	requestWorkerDone := make(chan struct{})

	go func() {
		defer close(requestWorkerDone)
		// The holder may be waiting for an answer that a callback calling
		// GetCurrentTip blocks, so the lock wait must end on StopChan too.
		if err := c.lockBusy(
			context.Background(), stopChan, context.Background(),
		); err != nil {
			requestErrorChan <- err
			return
		}
		defer c.busyMutex.Unlock()

		c.lifecycleMutex.Lock()
		stillRunning := c.lifecycleState == clientStateRunning
		c.lifecycleMutex.Unlock()
		if done.Load() || !stillRunning {
			select {
			case requestErrorChan <- protocol.ErrProtocolShuttingDown:
			default:
			}
			return
		}
		// A sync loop may have sent a MsgRequestNext since the check
		// above. With busyMutex held none can be sent until this returns,
		// so the protocol stays idle for MsgFindIntersect if none is
		// unanswered now.
		if tip, ok := c.tipDuringSync(); ok {
			requestResultChan <- tip
			return
		}

		// Wait for the answer to this MsgFindIntersect itself, not the first
		// tip any handler delivers: a roll answering an earlier
		// MsgRequestNext can bring a tip first, and an answer left
		// unclaimed would go to the next call waiting for an intersect
		// answer.
		resultChan, cancelResult := c.wantIntersectFound(nil)
		msg := NewMsgFindIntersect([]pcommon.Point{})
		if err := proto.SendMessage(msg); err != nil {
			cancelResult()
			requestErrorChan <- err
			return
		}
		select {
		case <-doneChan:
		case <-stopChan:
		case result := <-resultChan:
			if result.error != nil &&
				!errors.Is(result.error, ErrIntersectNotFound) {
				requestErrorChan <- result.error
				return
			}
			requestResultChan <- result.tip
		}
	}()
	defer func() {
		done.Store(true)
		<-requestWorkerDone
	}()

	// Only the answer to this call's own MsgFindIntersect is returned. A tip
	// another handler delivers, such as a roll answering an earlier
	// MsgRequestNext, may be older than the one the server answers with.
	select {
	case <-doneChan:
		done.Store(true)
		return nil, protocol.ErrProtocolShuttingDown
	case <-stopChan:
		done.Store(true)
		return nil, protocol.ErrProtocolShuttingDown
	case tip := <-requestResultChan:
		proto.Logger().
			Debug(
				fmt.Sprintf("received tip results {Slot: %d, Hash: %x, BlockNumber: %d}", tip.Point.Slot, tip.Point.Hash, tip.BlockNumber),
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
		return &tip, nil
	case err := <-requestErrorChan:
		if err != nil {
			err = fmt.Errorf("Client.GetCurrentTip: begin operation: %w", err)
		}
		return nil, err
	}
}

// tipDuringSync returns the last reply's tip if a MsgRequestNext is
// unanswered. Every MsgRequestNext follows an intersect answer on the same
// protocol instance, so a tip is then always known.
func (c *Client) tipDuringSync() (Tip, bool) {
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()
	if c.outstandingRequestNext == 0 || !c.haveLastTip {
		return Tip{}, false
	}
	return c.lastTip, true
}

// GetAvailableBlockRange returns the start and end of the range of available blocks given the provided intersect
// point(s). Empty start/end points will be returned if there are no additional blocks available.
//
// Like Sync, it returns ErrSyncInProgress, without sending anything, while a
// sync loop is running or a MsgRequestNext is still unanswered.
func (c *Client) GetAvailableBlockRange(
	intersectPoints []pcommon.Point,
) (pcommon.Point, pcommon.Point, error) {
	c.busyMutex.Lock()
	proto, readyForNextBlockChan, doneChan, endOperation, err := c.beginOperation()
	if err != nil {
		c.busyMutex.Unlock()
		return pcommon.Point{}, pcommon.Point{}, fmt.Errorf(
			"Client.GetAvailableBlockRange: begin operation: %w",
			err,
		)
	}
	defer func() {
		c.busyMutex.Unlock()
		endOperation()
	}()

	// This call reads the ready channel itself, so a running loop would
	// compete for its signals and a stale one would end the call early.
	if err := c.prepareIdleProtocol(readyForNextBlockChan); err != nil {
		return pcommon.Point{}, pcommon.Point{}, fmt.Errorf(
			"Client.GetAvailableBlockRange: prepare idle protocol: %w",
			err,
		)
	}

	// Use origin if no intersect points were specified
	if len(intersectPoints) == 0 {
		intersectPoints = []pcommon.Point{pcommon.NewPointOrigin()}
	}

	// Debug logging
	switch len(intersectPoints) {
	case 1:
		proto.Logger().
			Debug(
				fmt.Sprintf(
					"calling GetAvailableBlockRange(intersectPoints: []{Slot: %d, Hash: %x})",
					intersectPoints[0].Slot,
					intersectPoints[0].Hash,
				),
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
	case 2:
		proto.Logger().
			Debug(
				fmt.Sprintf(
					"calling GetAvailableBlockRange(intersectPoints: []{Slot: %d, Hash: %x},{Slot: %d, Hash: %x})",
					intersectPoints[0].Slot,
					intersectPoints[0].Hash,
					intersectPoints[1].Slot,
					intersectPoints[1].Hash,
				),
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
	default:
		proto.Logger().
			Debug(
				fmt.Sprintf(
					"calling GetAvailableBlockRange(intersectPoints: %+v)",
					intersectPoints,
				),
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
	}

	// Find our chain intersection
	result := c.requestFindIntersect(intersectPoints)
	if result.error != nil {
		return pcommon.Point{}, pcommon.Point{}, result.error
	}
	start := result.point
	end := result.tip.Point

	// Nothing follows the intersect when it is the tip block itself, or when
	// the peer reports a tip behind it; RequestNext would then wait for a
	// block that may never come. Equal slots alone do not mean the tip: a
	// Byron EBB shares its slot with the first block of its epoch.
	if start.Slot > end.Slot ||
		(start.Slot == end.Slot && bytes.Equal(start.Hash, end.Hash)) {
		return pcommon.Point{}, pcommon.Point{}, nil
	}

	// Request the next block to get the first block after the intersect point. This should result in a rollback
	currentTipChan, cancelCurrentTip := c.wantCurrentTip()
	firstBlockChan, cancelFirstBlock := c.wantFirstBlock()
	defer func() {
		if currentTipChan != nil {
			cancelCurrentTip()
		}
		if firstBlockChan != nil {
			cancelFirstBlock()
		}
	}()

	if err := c.sendRequestNext(proto); err != nil {
		return start, end, fmt.Errorf(
			"Client.GetAvailableBlockRange: send request next: %w",
			err,
		)
	}
	for {
		select {
		case <-doneChan:
			return start, end, protocol.ErrProtocolShuttingDown
		case tip := <-currentTipChan:
			currentTipChan = nil
			end = tip.Point
		case firstBlock := <-firstBlockChan:
			firstBlockChan = nil
			if firstBlock.error != nil {
				return start, end, fmt.Errorf(
					"failed to get first block: %w",
					firstBlock.error,
				)
			}
			start = firstBlock.point
		case ready, ok := <-readyForNextBlockChan:
			if !ok {
				return start, end, protocol.ErrProtocolShuttingDown
			}
			if !ready {
				return start, end, ErrStopSyncProcess
			}
			// Request the next block
			if err := c.sendRequestNext(proto); err != nil {
				return start, end, fmt.Errorf(
					"Client.GetAvailableBlockRange: send request next: %w",
					err,
				)
			}
		}
		if currentTipChan == nil && firstBlockChan == nil {
			break
		}
	}
	if err := c.waitRequestNextRetired(doneChan); err != nil {
		return start, end, fmt.Errorf(
			"Client.GetAvailableBlockRange: wait request next retired: %w",
			err,
		)
	}
	// start is now the first block after the intersect, so start == end is a
	// valid one-block range. Only a start beyond the tip means nothing is
	// available.
	if start.Slot > end.Slot {
		return pcommon.Point{}, pcommon.Point{}, nil
	}
	return start, end, nil
}

// Sync begins a chain-sync operation using the provided intersect point(s). Incoming blocks will be delivered
// via the RollForward callback function specified in the protocol config.
//
// Sync returns ErrSyncInProgress, without sending anything, while a sync loop
// is running or a MsgRequestNext is still unanswered, since the protocol is
// then not in StIdle. This includes a sync stopped by a callback returning
// ErrStopSyncProcess until its loop has exited and the server has answered
// every request already sent. Use Reintersect to move a running sync, or to
// resume a stopped one without waiting for those replies: it lets them
// complete first. Once the protocol is idle, any ready signals left by the
// earlier sync are discarded so that the new sync's first request is not
// mistaken for a reply to an old one. Concurrent Sync and Jump calls are serialized. If the client
// is not running, or Stop or loss of the connection interrupts the wait, Sync
// returns protocol.ErrProtocolShuttingDown.
func (c *Client) Sync(intersectPoints []pcommon.Point) error {
	c.busyMutex.Lock()
	proto, readyChan, doneChan, endOperation, err := c.beginOperation()
	if err != nil {
		c.busyMutex.Unlock()
		return fmt.Errorf("Client.Sync: begin operation: %w", err)
	}
	defer func() {
		c.busyMutex.Unlock()
		endOperation()
	}()

	// Sending MsgFindIntersect is legal only in StIdle, and a loop left
	// running or a stale ready signal would corrupt the new sync.
	if err := c.prepareIdleProtocol(readyChan); err != nil {
		return fmt.Errorf("Client.Sync: prepare idle protocol: %w", err)
	}

	// Use origin if no intersect points were specified
	if len(intersectPoints) == 0 {
		intersectPoints = []pcommon.Point{pcommon.NewPointOrigin()}
	}

	// Debug logging
	switch len(intersectPoints) {
	case 1:
		proto.Logger().
			Debug(
				fmt.Sprintf(
					"calling Sync(intersectPoints: []{Slot: %d, Hash: %x})",
					intersectPoints[0].Slot,
					intersectPoints[0].Hash,
				),
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
	case 2:
		proto.Logger().
			Debug(
				fmt.Sprintf(
					"calling Sync(intersectPoints: []{Slot: %d, Hash: %x},{Slot: %d, Hash: %x})",
					intersectPoints[0].Slot,
					intersectPoints[0].Hash,
					intersectPoints[1].Slot,
					intersectPoints[1].Hash,
				),
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
	default:
		proto.Logger().
			Debug(
				fmt.Sprintf(
					"calling Sync(intersectPoints: %+v)",
					intersectPoints,
				),
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
	}

	if _, err := c.findIntersect(proto, doneChan, intersectPoints); err != nil {
		return fmt.Errorf("Client.Sync: find intersect: %w", err)
	}

	return c.sendInitialRequestAndStartSyncLoop()
}

// discardReadySignals empties the ready channel of signals left by replies to
// a sync loop that has exited, which would otherwise be read by the next loop.
// The caller must hold busyMutex with the loop gone and no MsgRequestNext
// unanswered: replies enqueue their signal before they are retired, so none
// can arrive after this returns.
func discardReadySignals(readyChan <-chan bool) error {
	for {
		select {
		case _, ok := <-readyChan:
			if !ok {
				return protocol.ErrProtocolShuttingDown
			}
		default:
			return nil
		}
	}
}

// prepareIdleProtocol checks that no sync loop is running and no
// MsgRequestNext is unanswered, then discards the ready signals a finished
// loop left behind. It returns ErrSyncInProgress when the protocol is not
// in StIdle. The caller must hold busyMutex.
func (c *Client) prepareIdleProtocol(readyChan <-chan bool) error {
	c.lifecycleMutex.Lock()
	loopRunning := false
	if c.syncLoopDone != nil {
		select {
		case <-c.syncLoopDone:
		default:
			loopRunning = true
		}
	}
	unanswered := c.outstandingRequestNext
	c.lifecycleMutex.Unlock()
	if loopRunning || unanswered > 0 {
		return ErrSyncInProgress
	}
	return discardReadySignals(readyChan)
}

// waitRequestNextRetired waits until every MsgRequestNext sent has been
// retired. messageHandler retires a request only after its handler has
// delivered the reply, so a caller that returns on the reply alone would
// release busyMutex with the request still counted and the next operation
// would find the protocol busy. The caller must hold busyMutex, and every
// outstanding request must already have its reply in hand, or this waits for
// the server.
func (c *Client) waitRequestNextRetired(doneChan <-chan struct{}) error {
	c.lifecycleMutex.Lock()
	var drained chan struct{}
	if c.outstandingRequestNext > 0 {
		drained = make(chan struct{})
		c.requestNextDrained = drained
	}
	c.lifecycleMutex.Unlock()
	if drained == nil {
		return nil
	}
	select {
	case <-drained:
		return nil
	case <-doneChan:
		return protocol.ErrProtocolShuttingDown
	}
}

// findIntersect sends MsgFindIntersect and waits for the server's answer. The
// caller must hold busyMutex and have the protocol in StIdle.
func (c *Client) findIntersect(
	proto *protocol.Protocol,
	doneChan <-chan struct{},
	points []pcommon.Point,
) (clientPointResult, error) {
	result, _, err := c.findIntersectContext(
		context.Background(), proto, doneChan, points,
	)
	return result, err
}

// findIntersectContext is findIntersect bounded by ctx. If ctx ends after the
// request is queued, the returned channel is not nil and delivers the answer
// still owed by the server.
func (c *Client) findIntersectContext(
	ctx context.Context,
	proto *protocol.Protocol,
	doneChan <-chan struct{},
	points []pcommon.Point,
) (clientPointResult, <-chan clientPointResult, error) {
	offeredPoints := clonePoints(points)
	resultChan, cancel := c.wantIntersectFound(offeredPoints)
	if err := proto.SendMessageContext(
		ctx, NewMsgFindIntersect(offeredPoints),
	); err != nil {
		cancel()
		return clientPointResult{}, nil, fmt.Errorf(
			"Client.findIntersect: send message: %w",
			err,
		)
	}
	select {
	case <-doneChan:
		return clientPointResult{}, nil, protocol.ErrProtocolShuttingDown
	case result := <-resultChan:
		return result, nil, result.error
	case <-ctx.Done():
		return clientPointResult{}, resultChan, ctx.Err()
	}
}

// Reintersect moves a running sync to a new intersection on the same
// connection and protocol instance. It does not send MsgDone and does not
// change the client's lifecycle state.
//
// The sync loop is stopped first so that no further MsgRequestNext is sent.
// Every MsgRequestNext already sent is then allowed to complete: its
// RollForward or RollBackward (after any MsgAwaitReply) is delivered to the
// configured callbacks as usual, so no blocks are lost. Only once the
// protocol is back in StIdle is MsgFindIntersect sent, and on success a new
// sync loop starts from the returned intersection point. Callbacks keep
// running during the drain, so a callback must not call Reintersect. A
// request answered with MsgAwaitReply completes only when the server sends
// the next block, so at the chain tip Reintersect blocks until then; in
// node-to-client mode nothing else bounds that wait.
//
// If a callback returns ErrStopSyncProcess while draining, Reintersect
// returns ErrStopSyncProcess without sending MsgFindIntersect. If the server
// does not find an intersection, Reintersect returns ErrIntersectNotFound
// with the protocol left in StIdle and no sync running. Stop or loss of the
// connection while waiting returns protocol.ErrProtocolShuttingDown.
//
// An empty points slice offers the origin, as Sync does. Reintersect may also
// be used when no sync loop is running, in which case it behaves like Sync
// and additionally returns the intersection point and tip.
func (c *Client) Reintersect(
	points []pcommon.Point,
) (pcommon.Point, Tip, error) {
	return c.ReintersectContext(context.Background(), points)
}

// ReintersectContext is Reintersect bounded by ctx. When ctx ends it returns
// ctx's error without starting a new sync. The previous sync loop may already
// be stopped. A MsgFindIntersect already sent is still answered, and the
// client admits no other operation until then.
func (c *Client) ReintersectContext(
	ctx context.Context,
	points []pcommon.Point,
) (pcommon.Point, Tip, error) {
	// A call that has already expired must leave a running sync alone.
	if err := ctx.Err(); err != nil {
		return pcommon.Point{}, Tip{}, fmt.Errorf(
			"Client.Reintersect: %w",
			err,
		)
	}
	proto, readyChan, doneChan, endOperation, err := c.beginOperation()
	if err != nil {
		return pcommon.Point{}, Tip{}, fmt.Errorf(
			"Client.Reintersect: begin operation: %w",
			err,
		)
	}
	// An abandoned exchange takes over the operation slot and busyMutex.
	handedOff := false
	defer func() {
		if !handedOff {
			endOperation()
		}
	}()
	c.lifecycleMutex.Lock()
	fenceCtx := c.awaitReplyCtx
	stopsBefore := c.syncStopRequests
	c.lifecycleMutex.Unlock()
	if err := c.quiesceSync(ctx, doneChan, fenceCtx); err != nil {
		return pcommon.Point{}, Tip{}, fmt.Errorf(
			"Client.Reintersect: quiesce sync: %w",
			err,
		)
	}
	defer func() {
		if !handedOff {
			c.busyMutex.Unlock()
		}
	}()

	if err := discardReadySignals(readyChan); err != nil {
		return pcommon.Point{}, Tip{}, fmt.Errorf(
			"Client.Reintersect: discard ready signals: %w",
			err,
		)
	}
	c.lifecycleMutex.Lock()
	stopped := c.syncStopRequests != stopsBefore
	c.lifecycleMutex.Unlock()
	if stopped {
		return pcommon.Point{}, Tip{}, ErrStopSyncProcess
	}

	if len(points) == 0 {
		points = []pcommon.Point{pcommon.NewPointOrigin()}
	}
	result, pending, err := c.findIntersectContext(ctx, proto, doneChan, points)
	if pending != nil {
		handedOff = true
		go func() {
			defer endOperation()
			defer c.busyMutex.Unlock()
			select {
			case <-doneChan:
			case <-pending:
			}
		}()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return pcommon.Point{}, result.tip, fmt.Errorf(
			"Client.Reintersect: find intersect: %w",
			err,
		)
	}
	if err := c.startSync(ctx); err != nil {
		return pcommon.Point{}, Tip{}, fmt.Errorf(
			"Client.Reintersect: send initial request and start sync loop: %w",
			err,
		)
	}
	return result.point, result.tip, nil
}

// Jump sends a single MsgFindIntersect and returns the server's answer
// without starting a sync. It is the operation ChainSync Jumping performs on
// a jumper: a peer whose client is started but not streaming, and which is
// periodically asked whether it agrees with a point on another peer's chain.
// Only MsgFindIntersect is sent, so the exchange is the one cardano-node
// already serves; no MsgRequestNext is sent and the protocol is left in
// StIdle, where further Jump calls, Sync or Reintersect are all legal. Sync
// with the returned point makes the jumper stream from there.
//
// found reports whether the server returned MsgIntersectFound. An absent
// intersection is not an error: Jump returns found false, the zero point and
// the server's tip. As with Sync, an empty points slice offers the origin.
// The IntersectFoundFunc callback runs for a found intersection, as it does
// for every MsgIntersectFound.
//
// Jump returns ErrSyncInProgress, without sending anything, while a sync loop
// is running or a MsgRequestNext is still unanswered, since the protocol is
// then not in StIdle; use Reintersect to move a running sync. Concurrent Jump
// calls are serialized with each other and with Sync. A callback must not
// call Jump, because the reply is delivered on the goroutine that runs the
// callbacks. If the client is not running, or Stop or loss of the connection
// interrupts the wait, Jump returns protocol.ErrProtocolShuttingDown.
func (c *Client) Jump(
	points []pcommon.Point,
) (pcommon.Point, Tip, bool, error) {
	c.busyMutex.Lock()
	proto, readyChan, doneChan, endOperation, err := c.beginOperation()
	if err != nil {
		c.busyMutex.Unlock()
		return pcommon.Point{}, Tip{}, false, fmt.Errorf(
			"Client.Jump: begin operation: %w",
			err,
		)
	}
	defer func() {
		c.busyMutex.Unlock()
		endOperation()
	}()

	// busyMutex is held, so no loop can start and no RequestNext can be sent
	// until this exchange completes.
	if err := c.prepareIdleProtocol(readyChan); err != nil {
		return pcommon.Point{}, Tip{}, false, fmt.Errorf(
			"Client.Jump: prepare idle protocol: %w",
			err,
		)
	}

	if len(points) == 0 {
		points = []pcommon.Point{pcommon.NewPointOrigin()}
	}
	result, err := c.findIntersect(proto, doneChan, points)
	if errors.Is(err, ErrIntersectNotFound) {
		return pcommon.Point{}, result.tip, false, nil
	}
	if err != nil {
		return pcommon.Point{}, Tip{}, false, fmt.Errorf(
			"Client.Jump: find intersect: %w",
			err,
		)
	}
	return result.point, result.tip, true, nil
}

// quiesceSync stops the sync loop, then waits until every MsgRequestNext
// already sent has been answered. On a nil return busyMutex is held, the
// protocol is in StIdle and the caller must unlock it; on error busyMutex is
// not held. ctx bounds the waits, and protocol.ErrProtocolShuttingDown is
// returned if the protocol stops or the client's fence is cancelled.
func (c *Client) quiesceSync(
	ctx context.Context,
	doneChan <-chan struct{},
	fenceCtx context.Context,
) error {
	// Wait for the loop to exit without holding busyMutex: a loop that has
	// taken a ready signal blocks on busyMutex before it rechecks its stop
	// channel. Another caller may start a new loop before busyMutex is
	// taken, so repeat until the loop seen under busyMutex has exited.
	for {
		// Concurrent callers can find the same loop running, so the
		// check-and-close must happen under lifecycleMutex or both close it.
		c.lifecycleMutex.Lock()
		loopStop, loopDone := c.syncLoopStop, c.syncLoopDone
		if loopStop != nil {
			select {
			case <-loopStop:
			default:
				if c.testQuiesceBeforeLoopStopClose != nil {
					c.testQuiesceBeforeLoopStopClose()
				}
				close(loopStop)
			}
		}
		c.lifecycleMutex.Unlock()
		if loopStop != nil {
			select {
			case <-loopDone:
			case <-doneChan:
				return protocol.ErrProtocolShuttingDown
			case <-fenceCtx.Done():
				return protocol.ErrProtocolShuttingDown
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := c.lockBusy(ctx, doneChan, fenceCtx); err != nil {
			return fmt.Errorf("Client.quiesceSync: lock busy: %w", err)
		}
		c.lifecycleMutex.Lock()
		current := c.syncLoopStop
		c.lifecycleMutex.Unlock()
		if current == loopStop {
			break
		}
		c.busyMutex.Unlock()
		// Do not stop the newer loop for a caller that has given up.
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	// Wait for every unanswered MsgRequestNext.
	c.lifecycleMutex.Lock()
	var drained chan struct{}
	if c.outstandingRequestNext > 0 {
		drained = make(chan struct{})
		c.requestNextDrained = drained
	}
	c.lifecycleMutex.Unlock()
	if drained != nil {
		select {
		case <-drained:
		case <-doneChan:
			c.busyMutex.Unlock()
			return protocol.ErrProtocolShuttingDown
		case <-fenceCtx.Done():
			c.busyMutex.Unlock()
			return protocol.ErrProtocolShuttingDown
		case <-ctx.Done():
			c.lifecycleMutex.Lock()
			if c.requestNextDrained == drained {
				c.requestNextDrained = nil
			}
			c.lifecycleMutex.Unlock()
			c.busyMutex.Unlock()
			return ctx.Err()
		}
	}
	return nil
}

// lockBusy acquires busyMutex unless ctx ends, the protocol stops or the
// client's fence is cancelled first. The holder may be a Reintersect drain
// that waits indefinitely at the chain tip, so the wait must keep the caller's
// bounds in force.
func (c *Client) lockBusy(
	ctx context.Context,
	doneChan <-chan struct{},
	fenceCtx context.Context,
) error {
	// A free lock is taken even if a bound has already passed.
	if c.busyMutex.TryLock() {
		return nil
	}
	select {
	case c.busyMutex <- struct{}{}:
		return nil
	case <-doneChan:
	case <-fenceCtx.Done():
	case <-ctx.Done():
		return ctx.Err()
	}
	return protocol.ErrProtocolShuttingDown
}

// StopAfterDrain stops the sync and sends MsgDone without abandoning the
// protocol in a state where the server still owes a reply. Stop can only send
// MsgDone while the client has agency (StIdle); StopAfterDrain first stops
// issuing MsgRequestNext and waits until every MsgRequestNext already sent
// has been answered, delivering each reply to the configured callbacks. A
// request answered with MsgAwaitReply completes only when the server sends
// the next block, so at the chain tip this can take until the next block;
// the wait is bounded only by ctx (and, in node-to-node mode, the protocol's
// MustReply timer). It then sends MsgDone from StIdle and performs the same
// local teardown as Stop, after which Start followed by Sync on the same
// muxer is a legal restart. Callbacks keep running during the drain, so a
// callback must not call StopAfterDrain. A callback returning
// ErrStopSyncProcess does not prevent the stop.
//
// If ctx expires or is cancelled while waiting, StopAfterDrain returns
// ctx.Err() without sending MsgDone. The client stays running with its sync
// loop stopped and the server still owing replies, so the protocol cannot be
// restarted on this connection: the caller should close the connection.
// Calling StopAfterDrain again resumes the wait. If Stop is called, or the
// connection is lost, while waiting, it returns protocol.ErrProtocolShuttingDown.
// A client that is not running returns nil. As with Stop, a failure to
// deliver MsgDone is returned after the local teardown has completed.
func (c *Client) StopAfterDrain(ctx context.Context) error {
	proto, _, doneChan, endOperation, err := c.beginOperation()
	if err != nil {
		if errors.Is(err, protocol.ErrProtocolShuttingDown) {
			c.lifecycleMutex.Lock()
			state := c.lifecycleState
			c.lifecycleMutex.Unlock()
			if state == clientStateNew || state == clientStateStopped {
				return nil
			}
		}
		return fmt.Errorf("Client.StopAfterDrain: begin operation: %w", err)
	}
	c.lifecycleMutex.Lock()
	fenceCtx := c.awaitReplyCtx
	c.lifecycleMutex.Unlock()
	if err := c.quiesceSync(ctx, doneChan, fenceCtx); err != nil {
		endOperation()
		return fmt.Errorf("Client.StopAfterDrain: quiesce sync: %w", err)
	}

	// busyMutex is held, so nothing can send until the Done message is out.
	c.lifecycleMutex.Lock()
	if c.lifecycleState != clientStateRunning ||
		c.ProtocolInstance() != proto {
		c.lifecycleMutex.Unlock()
		c.busyMutex.Unlock()
		endOperation()
		return protocol.ErrProtocolShuttingDown
	}
	c.lifecycleState = clientStateStopping
	c.awaitReplyCancel()
	stoppingDone := make(chan struct{})
	c.stoppingDone = stoppingDone
	operationsDrained := make(chan struct{})
	c.operationsDrained = operationsDrained
	c.lifecycleMutex.Unlock()

	return c.stopRunning(
		ctx, proto, stoppingDone, operationsDrained,
		&stopOptions{busyHeld: true, ownOperation: endOperation},
	)
}

func (c *Client) sendInitialRequestAndStartSyncLoop() error {
	return c.startSync(context.Background())
}

// startSync is sendInitialRequestAndStartSyncLoop bounded by ctx, which covers
// the enqueue of the first request.
func (c *Client) startSync(ctx context.Context) error {
	c.lifecycleMutex.Lock()
	if c.lifecycleState != clientStateRunning ||
		c.readyForNextBlockChan == nil {
		c.lifecycleMutex.Unlock()
		return protocol.ErrProtocolShuttingDown
	}
	proto := c.ProtocolInstance()
	readyForNextBlockChan := c.readyForNextBlockChan
	doneChan := proto.DoneChan()
	c.windowPlacement = windowUnplaced
	// Reserve the sync-loop wait-group slot before Stop can begin waiting. The
	// reservation is released below if the request cannot be queued.
	c.syncLoopWaitGroup.Add(1)
	c.lifecycleMutex.Unlock()
	if c.testInitialRequestBeforeEnqueue != nil {
		c.testInitialRequestBeforeEnqueue()
	}
	if err := c.sendRequestNextContext(ctx, proto); err != nil {
		c.syncLoopWaitGroup.Done()
		return fmt.Errorf(
			"Client.sendInitialRequestAndStartSyncLoop: send request next: %w",
			err,
		)
	}
	if c.testInitialRequestAfterEnqueue != nil {
		c.testInitialRequestAfterEnqueue()
	}
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()
	if c.lifecycleState != clientStateRunning ||
		c.readyForNextBlockChan != readyForNextBlockChan ||
		c.ProtocolInstance() != proto {
		c.syncLoopWaitGroup.Done()
		return protocol.ErrProtocolShuttingDown
	}
	// Start a sync loop bound to this protocol instance. Stop waits for every
	// active loop before Start can replace the protocol and its channels.
	loopDone := make(chan struct{})
	c.syncLoopStop = make(chan struct{})
	c.syncLoopDone = loopDone
	// The loop outlives this call, so ctx does not apply to it.
	//nolint:contextcheck
	go func() {
		defer c.syncLoopWaitGroup.Done()
		defer close(loopDone)
		c.syncLoop(readyForNextBlockChan, doneChan)
	}()
	return nil
}

// syncLoop issues RequestNext messages as replies arrive until the sync is
// cancelled, the protocol is done, or the loop's stop channel is closed.
func (c *Client) syncLoop(
	readyForNextBlockChan <-chan bool,
	doneChan <-chan struct{},
) {
	// The stop channel is published before the loop goroutine starts and
	// replaced only after this loop has exited. A nil channel never fires.
	c.lifecycleMutex.Lock()
	stopChan := c.syncLoopStop
	c.lifecycleMutex.Unlock()
	// inFlight counts the requests this loop has sent whose replies it has not
	// yet consumed. The request sent before the loop started is the first.
	inFlight := 1
	for {
		// Wait for a block to be received
		select {
		case <-stopChan:
			return
		case ready, ok := <-readyForNextBlockChan:
			if !ok {
				// Channel is closed, which means we're shutting down
				return
			} else if !ready {
				// Sync was cancelled
				return
			}
		case <-doneChan:
			// Protocol is shutting down
			return
		}
		if c.testSyncLoopBeforeBusyLock != nil {
			c.testSyncLoopBeforeBusyLock()
		}
		c.busyMutex.Lock()
		c.lifecycleMutex.Lock()
		select {
		case <-stopChan:
			c.lifecycleMutex.Unlock()
			c.busyMutex.Unlock()
			return
		default:
		}
		if c.lifecycleState != clientStateRunning {
			c.lifecycleMutex.Unlock()
			c.busyMutex.Unlock()
			return
		}
		// One reply was consumed: top the window back up. Sending only
		// after the window empties leaves the link idle for a round trip
		// per batch.
		inFlight--
		msgCount := c.windowTarget() - inFlight
		if msgCount <= 0 {
			c.lifecycleMutex.Unlock()
			c.busyMutex.Unlock()
			continue
		}
		proto := c.ProtocolInstance()
		c.lifecycleMutex.Unlock()
		if c.testSyncLoopBeforeRequestNext != nil {
			c.testSyncLoopBeforeRequestNext()
		}
		for range msgCount {
			if err := c.sendRequestNext(proto); err != nil {
				c.SendError(err)
				c.busyMutex.Unlock()
				return
			}
		}
		if c.testSyncLoopAfterRequestNext != nil {
			c.testSyncLoopAfterRequestNext()
		}
		c.lifecycleMutex.Lock()
		if c.lifecycleState != clientStateRunning ||
			c.ProtocolInstance() != proto {
			c.lifecycleMutex.Unlock()
			c.busyMutex.Unlock()
			return
		}
		inFlight += msgCount
		c.lifecycleMutex.Unlock()
		c.busyMutex.Unlock()
	}
}

// sendCurrentTip records the tip a reply carries, then hands it to a waiting
// GetAvailableBlockRange.
func (c *Client) sendCurrentTip(tip Tip) {
	c.lifecycleMutex.Lock()
	c.lastTip = tip
	c.haveLastTip = true
	c.lifecycleMutex.Unlock()
	select {
	case ch := <-c.wantCurrentTipChan:
		ch <- tip
	default:
	}
}

// wantCurrentTip returns a channel that will receive the current tip, and a function that can be
// used to clear the channel if sending the request message fails.
func (c *Client) wantCurrentTip() (<-chan Tip, func()) {
	ch := make(chan Tip, 1)

	select {
	case <-c.DoneChan():
		return nil, func() {}
	case c.wantCurrentTipChan <- ch:
		return ch, func() {
			select {
			case <-c.wantCurrentTipChan:
			default:
			}
		}
	}
}

// wantFirstBlock returns a channel that will receive the first block after the current tip, and a
// function that can be used to clear the channel if sending the request message fails.
func (c *Client) wantFirstBlock() (<-chan clientPointResult, func()) {
	ch := make(chan clientPointResult, 1)

	select {
	case <-c.DoneChan():
		return nil, func() {}
	case c.wantFirstBlockChan <- ch:
		return ch, func() {
			select {
			case <-c.wantFirstBlockChan:
			default:
			}
		}
	}
}

// wantIntersectFound returns a channel that will receive the result of the next intersect request,
// and a function that can be used to clear the channel if sending the request message fails.
func (c *Client) wantIntersectFound(
	points []pcommon.Point,
) (<-chan clientPointResult, func()) {
	ch := make(chan clientPointResult, 1)
	request := intersectRequest{
		points:     points,
		resultChan: ch,
	}

	select {
	case <-c.DoneChan():
		return nil, func() {}
	case c.wantIntersectFoundChan <- request:
		return ch, func() {
			select {
			case <-c.wantIntersectFoundChan:
			default:
			}
		}
	}
}

func clonePoints(points []pcommon.Point) []pcommon.Point {
	ret := make([]pcommon.Point, len(points))
	for i, point := range points {
		ret[i] = pcommon.NewPoint(point.Slot, bytes.Clone(point.Hash))
	}
	return ret
}

func pointWasOffered(points []pcommon.Point, point pcommon.Point) bool {
	for _, offered := range points {
		if offered.Slot == point.Slot && bytes.Equal(offered.Hash, point.Hash) {
			return true
		}
	}
	return false
}

func (c *Client) requestFindIntersect(
	intersectPoints []pcommon.Point,
) clientPointResult {
	offeredPoints := clonePoints(intersectPoints)
	resultChan, cancel := c.wantIntersectFound(offeredPoints)
	msg := NewMsgFindIntersect(offeredPoints)
	if err := c.SendMessage(msg); err != nil {
		cancel()
		return clientPointResult{error: err}
	}
	if c.testIntersectRequestSent != nil {
		c.testIntersectRequestSent()
	}

	select {
	case <-c.DoneChan():
		return clientPointResult{error: protocol.ErrProtocolShuttingDown}
	case result := <-resultChan:
		return result
	}
}

// sendRequestNext sends a MsgRequestNext and counts it as unanswered until
// its RollForward or RollBackward arrives. The count is raised before the send
// so that a reply can never be observed ahead of its request.
func (c *Client) sendRequestNext(proto *protocol.Protocol) error {
	return c.sendRequestNextContext(context.Background(), proto)
}

func (c *Client) sendRequestNextContext(
	ctx context.Context,
	proto *protocol.Protocol,
) error {
	c.lifecycleMutex.Lock()
	c.outstandingRequestNext++
	c.lifecycleMutex.Unlock()
	if err := proto.SendMessageContext(
		ctx, NewMsgRequestNext(),
	); err != nil {
		c.requestNextAnswered()
		return fmt.Errorf("Client.sendRequestNext: send message: %w", err)
	}
	return nil
}

// requestNextAnswered retires one outstanding MsgRequestNext and wakes a
// pending drain when none remain.
func (c *Client) requestNextAnswered() {
	c.lifecycleMutex.Lock()
	defer c.lifecycleMutex.Unlock()
	if c.outstandingRequestNext > 0 {
		c.outstandingRequestNext--
	}
	if c.outstandingRequestNext == 0 && c.requestNextDrained != nil {
		close(c.requestNextDrained)
		c.requestNextDrained = nil
	}
}

func (c *Client) messageHandler(msg protocol.Message) error {
	var err error
	switch msg.Type() {
	case MessageTypeAwaitReply:
		err = c.handleAwaitReply()
	case MessageTypeRollForward:
		err = c.handleRollForward(msg)
		if c.testRollForwardBeforeAnswered != nil {
			c.testRollForwardBeforeAnswered()
		}
		c.requestNextAnswered()
	case MessageTypeRollBackward:
		err = c.handleRollBackward(msg)
		c.requestNextAnswered()
	case MessageTypeIntersectFound:
		err = c.handleIntersectFound(msg)
	case MessageTypeIntersectNotFound:
		c.handleIntersectNotFound(msg)
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

func (c *Client) handleAwaitReply() error {
	c.Protocol.Logger().
		Debug("waiting for next reply",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if c.config != nil && c.config.Pipeline != nil {
		if c.testAwaitReplyBeforeFence != nil {
			c.testAwaitReplyBeforeFence()
		}
		c.lifecycleMutex.Lock()
		fenceCtx := c.awaitReplyCtx
		c.lifecycleMutex.Unlock()
		if err := c.config.Pipeline.Fence(fenceCtx); err != nil {
			return c.handlePipelineFenceError(fenceCtx, err)
		}
	}
	if c.config != nil && c.config.AwaitReplyFunc != nil {
		return c.config.AwaitReplyFunc(c.callbackContext.withOwner(c.ProtocolInstance()))
	}
	return nil
}

func (c *Client) handlePipelineFenceError(
	fenceCtx context.Context,
	err error,
) error {
	if errors.Is(err, context.Canceled) && fenceCtx.Err() != nil {
		//nolint:nilerr // A canceled fence is expected while the protocol is stopping.
		return nil
	}
	if errors.Is(err, pipeline.ErrPipelineStopped) ||
		errors.Is(err, pipeline.ErrPipelineNotStarted) {
		c.lifecycleMutex.Lock()
		stopping := c.lifecycleState == clientStateStopping ||
			c.lifecycleState == clientStateStopped
		c.lifecycleMutex.Unlock()
		if stopping {
			return nil
		}
	}
	return err
}

func (c *Client) handleRollForward(msgGeneric protocol.Message) error {
	if c.config != nil && c.config.Pipeline != nil &&
		!c.config.Pipeline.ValidatesPeerBlocks() {
		return ErrPipelineValidationRequired
	}
	c.Protocol.Logger().
		Debug("roll forward",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	firstBlockChan := func() chan<- clientPointResult {
		select {
		case ch := <-c.wantFirstBlockChan:
			return ch
		default:
			return nil
		}
	}()
	if firstBlockChan == nil &&
		(c.config == nil || (c.config.RollForwardFunc == nil && c.config.RollForwardRawFunc == nil)) {
		return errors.New(
			"received chain-sync RollForward message but no callback function is defined",
		)
	}
	var callbackErr error
	var tip Tip
	var blockNumber uint64
	var measured bool
	if c.Mode() == protocol.ProtocolModeNodeToNode {
		msg := msgGeneric.(*MsgRollForwardNtN)

		var blockHeader ledger.BlockHeader
		var blockHeaderBytes []byte
		var blockType uint
		blockEra := msg.WrappedHeader.Era

		switch blockEra {
		case ledger.BlockHeaderTypeByron:
			blockType = msg.WrappedHeader.ByronType()
			blockHeaderBytes = msg.WrappedHeader.HeaderCbor()
		default:
			// Map block header type to block type
			var ok bool
			blockType, ok = ledger.BlockHeaderToBlockTypeMap[blockEra]
			if !ok {
				return fmt.Errorf(
					"unknown block header era: %d",
					blockEra,
				)
			}
			blockHeaderBytes = msg.WrappedHeader.HeaderCbor()
		}
		c.sendCurrentTip(msg.Tip)
		tip = msg.Tip
		blockNumber, measured = headerBlockNumber(blockType, blockHeaderBytes)
		if firstBlockChan != nil || c.config.RollForwardFunc != nil {
			// Decode header
			var err error
			blockHeader, err = ledger.NewBlockHeaderFromCbor(
				blockType,
				msg.WrappedHeader.HeaderCbor(),
			)
			if err != nil {
				if firstBlockChan != nil {
					firstBlockChan <- clientPointResult{error: err}
				}
				return fmt.Errorf(
					"Client.handleRollForward: ledger new block header from cbor: %w",
					err,
				)
			}
		}
		if firstBlockChan != nil {
			if blockHeader == nil {
				err := errors.New("missing block header")
				firstBlockChan <- clientPointResult{error: err}
				return err
			}
			slot, err := ledgerbyron.SlotNumberFromBlockHeader(
				blockHeader,
				c.config.ByronSlotsPerEpoch,
			)
			if err != nil {
				firstBlockChan <- clientPointResult{error: err}
				return fmt.Errorf(
					"Client.handleRollForward: ledgerbyron slot number from block header: %w",
					err,
				)
			}
			point := pcommon.NewPoint(
				slot,
				blockHeader.Hash().Bytes(),
			)
			firstBlockChan <- clientPointResult{tip: msg.Tip, point: point}
			return nil
		}
		// Call the user callback function
		if c.config.RollForwardRawFunc != nil {
			callbackErr = c.config.RollForwardRawFunc(
				c.callbackContext.withOwner(c.ProtocolInstance()),
				blockType,
				blockHeaderBytes,
				msg.Tip,
			)
		} else {
			callbackErr = c.config.RollForwardFunc(
				c.callbackContext.withOwner(c.ProtocolInstance()),
				blockType,
				blockHeader,
				msg.Tip,
			)
		}
	} else {
		msg := msgGeneric.(*MsgRollForwardNtC)
		c.sendCurrentTip(msg.Tip)
		tip = msg.Tip
		blockNumber, measured = blockBlockNumber(msg.BlockType(), msg.BlockCbor())

		// Pipeline path. GetAvailableBlockRange (firstBlockChan set) takes the
		// normal path below instead, which reports the first block.
		// NOTE: RollBackward handling coordinates with the pipeline via WaitForDrain()
		// to ensure pending blocks are processed before the rollback callback runs.
		if c.config.Pipeline != nil && firstBlockChan == nil {
			c.lifecycleMutex.Lock()
			fenceCtx := c.awaitReplyCtx
			c.lifecycleMutex.Unlock()
			err := c.config.Pipeline.SubmitNodeToClient(
				fenceCtx,
				msg.BlockType(),
				msg.BlockCbor(),
				msg.Tip,
			)
			if err != nil {
				// Signal syncLoop to stop on pipeline error
				c.lifecycleMutex.Lock()
				if c.readyForNextBlockChan != nil {
					select {
					case c.readyForNextBlockChan <- false:
						c.syncStopRequests++
					case <-c.DoneChan():
					}
				}
				c.lifecycleMutex.Unlock()
				return c.handlePipelineFenceError(fenceCtx, err)
			}
			// Do not advance ChainSync until the ordered validation and apply
			// boundary accepts this block.
			err = c.config.Pipeline.Fence(fenceCtx)
			if err != nil {
				c.lifecycleMutex.Lock()
				if c.readyForNextBlockChan != nil {
					select {
					case c.readyForNextBlockChan <- false:
						c.syncStopRequests++
					case <-c.DoneChan():
					}
				}
				c.lifecycleMutex.Unlock()
				return c.handlePipelineFenceError(fenceCtx, err)
			}
			// Signal ready only after ordered acceptance.
			c.lifecycleMutex.Lock()
			c.placeWindow(blockNumber, measured, tip)
			if c.readyForNextBlockChan != nil {
				select {
				case c.readyForNextBlockChan <- true:
				case <-c.DoneChan():
				}
			}
			c.lifecycleMutex.Unlock()
			return nil
		}

		var block ledger.Block

		if firstBlockChan != nil || c.config.RollForwardFunc != nil {
			var err error
			block, err = ledger.NewBlockFromCbor(
				msg.BlockType(),
				msg.BlockCbor(),
				lcommon.VerifyConfig{
					SkipBodyHashValidation: c.config != nil &&
						c.config.SkipBlockValidation,
					// Node-to-client LocalChainSync inlines the certified
					// endorser block's transactions into each CertRB.
					AllowCertifiedBlockInlinedTransactions: true,
				},
			)
			if err != nil {
				if firstBlockChan != nil {
					firstBlockChan <- clientPointResult{error: err}
				}
				return fmt.Errorf(
					"Client.handleRollForward: ledger new block from cbor: %w",
					err,
				)
			}
		}
		if firstBlockChan != nil {
			if block == nil {
				err := errors.New("missing block")
				firstBlockChan <- clientPointResult{error: err}
				return err
			}
			slot, err := ledgerbyron.SlotNumberFromBlockHeader(
				block,
				c.config.ByronSlotsPerEpoch,
			)
			if err != nil {
				firstBlockChan <- clientPointResult{error: err}
				return fmt.Errorf(
					"Client.handleRollForward: ledgerbyron slot number from block header: %w",
					err,
				)
			}
			point := pcommon.NewPoint(slot, block.Hash().Bytes())
			firstBlockChan <- clientPointResult{tip: msg.Tip, point: point}
			return nil
		}
		// Call the user callback function
		if c.config.RollForwardRawFunc != nil {
			callbackErr = c.config.RollForwardRawFunc(
				c.callbackContext.withOwner(c.ProtocolInstance()),
				msg.BlockType(),
				msg.BlockCbor(),
				msg.Tip,
			)
		} else {
			callbackErr = c.config.RollForwardFunc(
				c.callbackContext.withOwner(c.ProtocolInstance()),
				msg.BlockType(),
				block,
				msg.Tip,
			)
		}
	}
	if callbackErr != nil {
		if errors.Is(callbackErr, ErrStopSyncProcess) {
			// Signal that we're cancelling the sync
			c.lifecycleMutex.Lock()
			if c.readyForNextBlockChan != nil {
				select {
				case c.readyForNextBlockChan <- false:
					c.syncStopRequests++
				case <-c.DoneChan():
				}
			}
			c.lifecycleMutex.Unlock()
			return nil
		} else {
			return callbackErr
		}
	}
	// Signal that we're ready for the next block
	c.lifecycleMutex.Lock()
	c.placeWindow(blockNumber, measured, tip)
	if c.readyForNextBlockChan != nil {
		select {
		case c.readyForNextBlockChan <- true:
		case <-c.DoneChan():
		}
	}
	c.lifecycleMutex.Unlock()
	return nil
}

func (c *Client) handleRollBackward(msgGeneric protocol.Message) error {
	c.Protocol.Logger().
		Debug("roll backward",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	msgRollBackward := msgGeneric.(*MsgRollBackward)
	c.sendCurrentTip(msgRollBackward.Tip)

	// If pipeline is configured, wait for pending blocks to be processed
	// before calling the rollback callback. This prevents blocks from being
	// applied after the ledger state has been rolled back.
	if c.config.Pipeline != nil {
		// Use a timeout context but also check for a protocol shutdown request.
		drainTimeout := c.config.PipelineDrainTimeout
		if drainTimeout == 0 {
			drainTimeout = DefaultPipelineDrainTimeout
		}
		drainCtx, drainCancel := context.WithTimeout(
			context.Background(),
			drainTimeout,
		)
		defer drainCancel()

		// Create a channel to signal drain completion
		drainDone := make(chan error, 1)
		go func() {
			drainDone <- c.config.Pipeline.WaitForDrain(drainCtx)
		}()

		// Wait for either drain completion or protocol shutdown
		select {
		case err := <-drainDone:
			if err != nil {
				c.Protocol.Logger().
					Warn("failed to drain pipeline before rollback",
						"error", err,
						"component", "network",
						"protocol", ProtocolName,
					)
				return fmt.Errorf(
					"%s: failed to drain pipeline before rollback: %w",
					ProtocolName,
					err,
				)
			}
		case <-c.StopChan():
			// Protocol is shutting down, skip waiting for drain
			c.Protocol.Logger().
				Debug("skipping pipeline drain due to shutdown",
					"component", "network",
					"protocol", ProtocolName,
				)
			return protocol.ErrProtocolShuttingDown
		}
	}

	if len(c.wantFirstBlockChan) == 0 {
		if c.config.RollBackwardFunc == nil {
			return errors.New(
				"received chain-sync RollBackward message but no callback function is defined",
			)
		}
		// Call the user callback function
		if callbackErr := c.config.RollBackwardFunc(c.callbackContext.withOwner(c.ProtocolInstance()), msgRollBackward.Point, msgRollBackward.Tip); callbackErr != nil {
			if errors.Is(callbackErr, ErrStopSyncProcess) {
				// Signal that we're cancelling the sync
				c.lifecycleMutex.Lock()
				if c.readyForNextBlockChan != nil {
					select {
					case c.readyForNextBlockChan <- false:
						c.syncStopRequests++
					case <-c.DoneChan():
					}
				}
				c.lifecycleMutex.Unlock()
				return nil
			} else {
				return callbackErr
			}
		}
	}
	// Signal that we're ready for the next block
	c.lifecycleMutex.Lock()
	c.unplaceWindow(msgRollBackward.Tip)
	if c.readyForNextBlockChan != nil {
		select {
		case c.readyForNextBlockChan <- true:
		case <-c.DoneChan():
		}
	}
	c.lifecycleMutex.Unlock()
	return nil
}

func (c *Client) handleIntersectFound(msg protocol.Message) error {
	c.Protocol.Logger().
		Debug("chain intersect found",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	msgIntersectFound := msg.(*MsgIntersectFound)
	var request intersectRequest
	select {
	case request = <-c.wantIntersectFoundChan:
	default:
		return fmt.Errorf(
			"%s: received IntersectFound without a pending FindIntersect request",
			ProtocolName,
		)
	}
	if !pointWasOffered(request.points, msgIntersectFound.Point) {
		err := fmt.Errorf(
			"%s: received IntersectFound point that was not offered",
			ProtocolName,
		)
		request.resultChan <- clientPointResult{error: err}
		return err
	}
	c.sendCurrentTip(msgIntersectFound.Tip)
	if c.config != nil && c.config.IntersectFoundFunc != nil {
		if err := c.config.IntersectFoundFunc(
			c.callbackContext.withOwner(c.ProtocolInstance()),
			msgIntersectFound.Point,
			msgIntersectFound.Tip,
		); err != nil {
			return fmt.Errorf(
				"Client.handleIntersectFound: run intersect found callback: %w",
				err,
			)
		}
	}

	request.resultChan <- clientPointResult{
		tip:   msgIntersectFound.Tip,
		point: msgIntersectFound.Point,
	}
	return nil
}

func (c *Client) handleIntersectNotFound(msgGeneric protocol.Message) {
	c.Protocol.Logger().
		Debug("chain intersect not found",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	msgIntersectNotFound := msgGeneric.(*MsgIntersectNotFound)
	c.sendCurrentTip(msgIntersectNotFound.Tip)

	select {
	case request := <-c.wantIntersectFoundChan:
		request.resultChan <- clientPointResult{
			tip:   msgIntersectNotFound.Tip,
			error: ErrIntersectNotFound,
		}
	default:
	}
}
