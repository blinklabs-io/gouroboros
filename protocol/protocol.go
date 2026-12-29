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

// Package protocol provides the common functionality for mini-protocols
package protocol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
	"github.com/blinklabs-io/gouroboros/internal/panics"
	"github.com/blinklabs-io/gouroboros/muxer"
)

// This is completely arbitrary, but the line had to be drawn somewhere
const maxMessagesPerSegment = 20

// maxSegmentsPerBatch bounds how many queued segments readLoop takes before
// scanning: the capacity of the muxer's per-protocol receive channel.
const maxSegmentsPerBatch = 10

// minIngressLimit is the smallest ingress limit derived for a protocol: one
// batch of maximum-size segments. The muxer's ingress queue sits in front of
// this package's own reassembly and pending-message buffers, which apply the
// per-state limits themselves, so the queue briefly holds segments a
// protocol that is keeping up has not taken yet. Deriving a limit below this
// would make that scheduling delay alone fail a healthy peer, and would
// refuse a single segment before readLoop could report the oversized
// message it carries.
const minIngressLimit = maxSegmentsPerBatch * muxer.SegmentMaxPayloadLength

// maxReadBufferSize is the default upper bound on the read buffer in
// readLoop, used whenever a ProtocolConfig doesn't override it via
// MaxReadBufferSize. This prevents a malicious peer from sending incomplete
// CBOR indefinitely to cause unbounded memory growth (OOM). 16MB
// accommodates most legitimate messages, but not every one: a
// LocalStateQuery reply is bounded only by the size of whatever the query
// asks for, and a whole-UTxO-set dump against a large enough chain can
// exceed 16MB by a wide margin (confirmed live against a real ~3.17M-UTxO
// Preview node, blinklabs-io/dingo#1900's node-parity tool). A caller
// talking to a peer it trusts with that kind of query (a local socket, or a
// bridge it controls) should override this via MaxReadBufferSize rather
// than have a legitimate reply rejected as if it were the DoS this constant
// guards against.
//
// This bound is per ProtocolConfig, so it bounds one mini-protocol in one
// role. The connection-wide total is bounded separately by the muxer's
// reassembly allowance (muxer.Muxer.RaiseReadBufferBudget), which every
// protocol raises to its own cap as it registers; raising MaxReadBufferSize
// therefore raises the connection allowance with it.
const maxReadBufferSize = 16 * 1024 * 1024 // 16MB

// DefaultRecvQueueSize is the default capacity for the recv queue channel
const DefaultRecvQueueSize = 55

// SendQueueSize is how many messages a protocol holds queued for sending.
// SendMessage blocks once it is full, so a client that queues a burst of
// requests from the goroutine that consumes the replies must keep the burst no
// larger than this.
const SendQueueSize = 80

// Protocol implements the base functionality of an Ouroboros mini-protocol
type Protocol struct {
	config   ProtocolConfig
	doneChan chan struct{}
	stopChan chan struct{}
	// loopsMu guards loopsRunning, loopsEnding, loopsClosed and the close of
	// loopsDoneChan. The count covers the four engine loops, the goroutine
	// that closes doneChan, and every RunLoop goroutine. loopsDoneChan closes
	// once shutdown has begun and the count is zero; Stop and StopForRestart
	// wait on it. No loop starts after that. The channel itself is set only
	// by New, so it is read without the lock.
	loopsMu       sync.Mutex
	loopsRunning  int
	loopsEnding   bool
	loopsClosed   bool
	loopsDoneChan chan struct{}
	// callbackCtx is the context returned by CallbackContext. It is built
	// once so that a callback on a hot path does not allocate one.
	callbackCtx   context.Context
	muxerSendChan chan *muxer.Segment
	muxerRecvChan chan *muxer.Segment
	muxerDoneChan chan bool
	// muxerSenderDone is closed once the muxer's sender for this protocol has
	// returned, after which nothing handed to muxerSendChan is written.
	muxerSenderDone      <-chan struct{}
	sendQueueChan        chan outboundMessage
	recvDoneChan         chan struct{}
	recvQueueChan        chan inboundMessage
	recvStateChangedChan chan struct{}
	handlerDoneChan      chan struct{}
	sendDoneChan         chan struct{}
	sendReadyChan        chan bool
	stateTransitionChan  chan<- protocolStateTransition
	onceRegister         sync.Once
	// ingressMu guards registered, muxerRole, ingressAllowance and
	// ingressBackpressure, and orders the pushes of the resulting limits to
	// the muxer. See SetIngressAllowance.
	ingressMu           sync.Mutex
	registered          bool
	muxerRole           muxer.ProtocolRole
	ingressAllowance    int
	ingressBackpressure bool
	onceStart           sync.Once
	onceStop            sync.Once
	doneOnce            sync.Once
	// lifecycleMu guards started and stopped, and serializes muxer
	// registration and Start against stop. The muxer channels are set under
	// it; the protocol loops, which start afterwards, read them without it.
	lifecycleMu sync.Mutex
	started     bool
	stopped     bool
	// pendingBytesMu guards pendingSendBytes, unwrittenSendBytes,
	// pendingRecvBytes, pendingPipelinedRequests and
	// pendingPipelinedReplies. When both are needed, currentStateMu is taken
	// first.
	pendingBytesMu sync.Mutex
	// sendDrainedChan, guarded by pendingBytesMu, is closed once no queued or
	// unwritten send bytes remain; it is nil while nobody waits for that.
	// recvConsumedChan, set by New, receives a token when received bytes are
	// consumed.
	sendDrainedChan          chan struct{}
	recvConsumedChan         chan struct{}
	pendingSendBytes         int
	unwrittenSendBytes       int // taken off the queue, not yet written
	pendingRecvBytes         int
	pendingPipelinedRequests int
	pendingPipelinedReplies  int
	// admissionChangedChan, guarded by pendingBytesMu, is closed when the
	// state or a pipelined count changes. It is nil until readLoop asks for it.
	admissionChangedChan chan struct{}
	// currentStateMu guards currentState, currentStateGeneration,
	// stateChangedChan, peerAgencyReserved and pipelinedTypeGenerations. It
	// also makes a state change and its sendReadyChan token one step.
	currentStateMu         sync.RWMutex
	currentState           State
	currentStateGeneration uint64
	// stateChangedChan is closed and replaced, under currentStateMu, each
	// time the state is set, waking every WaitForStateExit caller at once.
	stateChangedChan   chan struct{}
	peerAgencyReserved bool
	// pipelinedTypeGenerations maps each peer message type that a local-agency
	// state accepts as peer-pipelined to the last generation at which such a
	// state was entered. A message that waited out a whole round trip uses it
	// to prove that it was pipelined legally, since the admission poll can
	// miss the short local-agency state entirely.
	pipelinedTypeGenerations map[uint]uint64
	// pipelinedDequeueHook, when non-nil, is invoked by sendLoop immediately
	// after dequeuing a message through the pipelined-send path, before the
	// state re-check that decides eligibility or promotion (see
	// resolvePipelinedDequeue). It exists only to let a test deterministically
	// land a concurrent stateLoop transition inside that window, which is
	// otherwise a genuine data race and cannot be forced without it.
	// Production code never sets this.
	pipelinedDequeueHook func()
	// resolvePipelinedDequeuePostFlushHook, when non-nil, is invoked by
	// resolvePipelinedDequeue immediately before its post-flush drain of
	// sendReadyChan and the state read that decides this call's outcome
	// (see observeStateAndDrainSendReady). It exists only to let a test
	// position a concurrent stateLoop transition -- one independent of this
	// call's own flush, e.g. standing in for recvLoop handling a real peer
	// reply -- as close as possible to that decision point; the window is a
	// few adjacent statements wide and a real reproduction only lands it
	// probabilistically. Production code never sets this.
	resolvePipelinedDequeuePostFlushHook func()
	// batchRecheckHook, when non-nil, is invoked by sendLoop's readSendQueueLoop
	// immediately before it re-reads the current state to decide whether a
	// message batched behind an earlier pipelined-dequeue message (one fetched
	// directly from sendQueueChan rather than through resolvePipelinedDequeue)
	// may have its transition applied immediately. It exists only to let a
	// test deterministically land a concurrent stateLoop transition inside
	// that window -- otherwise a genuine data race -- so the batch's own
	// currentState read observes a state that legitimately grants this role
	// agency while earlier messages in the same batch still have their
	// transitions deferred in queuedStateTransitions. Production code never
	// sets this.
	batchRecheckHook func()

	// restarting is set before stopChan closes when the protocol is being
	// replaced by a new instance of the same role, see StopForRestart.
	restarting atomic.Bool
	// handoverIngress is data the previous instance of this role had read
	// from the muxer but not processed. It is set before the protocol starts.
	handoverIngress []byte
	// carriedIngress is the same kind of data this instance leaves for its
	// successor. readLoop writes it before it sets readExited.
	carriedIngress []byte
	// restartMu guards readExited and finishCarry, which settle whether
	// StopForRestart or readLoop's exit hands carriedIngress to the muxer.
	restartMu   sync.Mutex
	readExited  bool
	finishCarry func([]byte)
}

type inboundMessage struct {
	message                Message
	size                   int
	reservedPipelinedReply bool
}

// ProtocolConfig provides the configuration for Protocol
type ProtocolConfig struct {
	Name                string
	ProtocolId          uint16
	ErrorChan           chan error
	Muxer               *muxer.Muxer
	Logger              *slog.Logger
	Mode                ProtocolMode
	Role                ProtocolRole
	MessageHandlerFunc  MessageHandlerFunc
	MessageFromCborFunc MessageFromCborFunc
	// MessageReceivedFunc, when set, is called with each decoded message as
	// the read loop admits it, before the message waits in the receive queue
	// for its turn. A message the peer pipelined waits behind the handlers of
	// the messages before it, so this is the only place a protocol can react
	// to one while an earlier request is still unanswered. It runs on the read
	// loop and must not block.
	MessageReceivedFunc func(Message)
	// MessageIncompleteFunc is called when reassembly needs another segment.
	// A startup protocol can use it to resume a muxer paused by StartOnce.
	// It runs on the read loop and must not block.
	MessageIncompleteFunc func()
	StateMap              StateMap
	StateContext          any
	InitialState          State
	// InitialStateTimeout enables the initial state's configured timeout.
	// It is disabled by default because most protocols begin timing out only
	// after their first state transition.
	InitialStateTimeout bool
	RecvQueueSize       int
	// MaxReadBufferSize overrides maxReadBufferSize's default 16MB cap on
	// how large an incomplete, still-reassembling multi-segment message may
	// grow before readLoop gives up and errors out. Zero means "use the
	// default" -- there is no sensible "unbounded" spelling here (unlike a
	// timeout, where 0 means "wait forever"), since a literal zero-byte
	// buffer could never hold even the smallest message.
	MaxReadBufferSize int
	// IngressLimit overrides the most segment payload, in bytes, the muxer
	// holds for this protocol between reading it from the connection and
	// this protocol taking it. Zero derives it from StateMap: the largest
	// PendingMessageByteLimit of any state, which for the node-to-node
	// protocols is the reference implementation's per-protocol ingress
	// queue limit, or MaxReadBufferSize's effective value when no state
	// declares one, and never less than one batch of maximum-size segments
	// (minIngressLimit). See Protocol.SetIngressAllowance for a protocol that
	// solicits more than that.
	IngressLimit int
}

// ingressLimit returns the effective base ingress limit for this config.
func (c ProtocolConfig) ingressLimit() int {
	if c.IngressLimit > 0 {
		return c.IngressLimit
	}
	limit := 0
	for _, entry := range c.StateMap {
		limit = max(limit, entry.PendingMessageByteLimit)
	}
	if limit == 0 {
		limit = c.maxReadBufferSize()
	}
	return max(limit, minIngressLimit)
}

// maxReadBufferSize returns the effective read-buffer cap for this config:
// its own MaxReadBufferSize when set, otherwise the package default.
func (c ProtocolConfig) maxReadBufferSize() int {
	if c.MaxReadBufferSize > 0 {
		return c.MaxReadBufferSize
	}
	return maxReadBufferSize
}

func (c ProtocolConfig) hasPendingReceiveBudget() bool {
	for _, entry := range c.StateMap {
		if entry.PendingReceiveByteBudget > 0 {
			return true
		}
	}
	return false
}

// ProtocolMode is an enum of the protocol modes
type ProtocolMode uint

const (
	ProtocolModeNone         ProtocolMode = 0 // Default (invalid) protocol mode
	ProtocolModeNodeToClient ProtocolMode = 1 // Node-to-client protocol mode
	ProtocolModeNodeToNode   ProtocolMode = 2 // Node-to-node protocol mode
)

// ProtocolRole is an enum of the protocol roles
type ProtocolRole uint

// Protocol roles
const (
	ProtocolRoleNone   ProtocolRole = 0 // Default (invalid) protocol role
	ProtocolRoleClient ProtocolRole = 1 // Client protocol role
	ProtocolRoleServer ProtocolRole = 2 // Server protocol role
)

// ProtocolOptions provides common arguments for all mini-protocols
type ProtocolOptions struct {
	ConnectionId connection.ConnectionId
	// ConnectionDoneChan is closed when the owning connection begins
	// shutdown, before protocol goroutines have necessarily returned.
	ConnectionDoneChan <-chan any
	Muxer              *muxer.Muxer
	Logger             *slog.Logger
	ErrorChan          chan error
	Mode               ProtocolMode
	// TODO(cleanup): Role field may be redundant with Mode - evaluate removal
	Role    ProtocolRole
	Version uint16
}

type protocolStateTransition struct {
	msg                      Message
	consumesPipelinedReply   bool
	consumesPipelinedRequest bool
	// startsHandler marks a received message whose MessageHandlerFunc runs
	// next; no state timer is armed until recvLoop reports it returned.
	startsHandler bool
	errorChan     chan<- error
}

type outboundMessage struct {
	message       Message
	data          []byte
	deliveryChan  chan error
	waitForAgency bool
	writeTrace    *muxer.WriteTrace
}

// MessageHandlerFunc represents a function that handles an incoming message
type MessageHandlerFunc func(Message) error

// MessageFromCborFunc represents a function that parses a mini-protocol message
type MessageFromCborFunc func(uint, []byte) (Message, error)

// New returns a new Protocol object
func New(config ProtocolConfig) *Protocol {
	if config.RecvQueueSize == 0 {
		config.RecvQueueSize = DefaultRecvQueueSize
	}
	p := &Protocol{
		config:           config,
		currentState:     config.InitialState,
		stateChangedChan: make(chan struct{}),
		doneChan:         make(chan struct{}),
		stopChan:         make(chan struct{}),
		recvDoneChan:     make(chan struct{}),
		sendDoneChan:     make(chan struct{}),
		recvConsumedChan: make(chan struct{}, 1),
		// The send queue exists from the start, so a message sent before
		// Start is queued for sendLoop instead of blocking on a nil
		// channel, and the field is never written after New.
		sendQueueChan: make(chan outboundMessage, SendQueueSize),
		loopsDoneChan: make(chan struct{}),
	}
	p.callbackCtx = context.WithValue(
		context.Background(), callbackOwnerKey{}, p,
	)
	return p
}

// EnsureRegistered registers the protocol with the muxer if not already registered.
func (p *Protocol) EnsureRegistered() {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	if p.stopped {
		return
	}
	p.ensureRegistered()
}

func (p *Protocol) ensureRegistered() {
	p.onceRegister.Do(func() {
		muxerProtocolRole := muxer.ProtocolRoleInitiator
		if p.config.Role == ProtocolRoleServer {
			muxerProtocolRole = muxer.ProtocolRoleResponder
		}
		// Contribute this protocol's own read-buffer cap to the
		// connection-wide reassembly allowance before any segment can
		// arrive for it.
		p.config.Muxer.RaiseReadBufferBudget(p.config.maxReadBufferSize())
		p.muxerSendChan, p.muxerRecvChan, p.muxerDoneChan, p.muxerSenderDone = p.config.Muxer.RegisterProtocolWithSenderDone(
			p.config.ProtocolId,
			muxerProtocolRole,
		)
		if p.muxerRecvChan == nil {
			return
		}
		p.ingressMu.Lock()
		defer p.ingressMu.Unlock()
		p.registered = true
		p.muxerRole = muxerProtocolRole
		p.applyIngressLimitLocked()
		if p.config.Role == ProtocolRoleServer {
			p.handoverIngress = p.config.Muxer.TakeCarriedIngress(
				p.config.ProtocolId,
				muxerProtocolRole,
			)
		}
	})
}

// SetIngressAllowance tells the muxer how many bytes of peer data this
// protocol has solicited and not yet consumed. The protocol's ingress limit
// becomes the larger of that and its base limit (ProtocolConfig.IngressLimit
// or the value derived from its state map), so a protocol that asks its
// peer for more than the base limit, such as a block-fetch client
// requesting a large range, can hold the reply while its consumer catches
// up instead of failing the connection with an ingress overflow. Raise it
// before soliciting the data and lower it once the data has been consumed.
// It may be called before the protocol is registered.
func (p *Protocol) SetIngressAllowance(bytes int) {
	p.ingressMu.Lock()
	defer p.ingressMu.Unlock()
	p.ingressAllowance = bytes
	p.applyIngressLimitLocked()
}

// SetIngressBackpressure sets whether ingress for this protocol past its
// ingress limit pauses the muxer's read loop instead of failing the
// connection; see muxer.Muxer.SetIngressBackpressure. Pausing the read loop
// stops every protocol on the connection, keep-alive included, so a protocol
// enables it only while it has solicited data it cannot bound, and disables
// it once that data has been consumed. It may be called before the protocol
// is registered. A state map with an explicit pending receive budget keeps
// ingress backpressure enabled so the muxer cannot overflow while readLoop
// waits for that budget.
func (p *Protocol) SetIngressBackpressure(enabled bool) {
	p.ingressMu.Lock()
	defer p.ingressMu.Unlock()
	p.ingressBackpressure = enabled
	p.applyIngressLimitLocked()
}

// applyIngressLimitLocked pushes the effective ingress limit and
// backpressure setting to the muxer. The caller must hold ingressMu, which
// orders concurrent updates.
func (p *Protocol) applyIngressLimitLocked() {
	lockcheck.Held(&p.ingressMu)
	if !p.registered || p.config.Muxer == nil {
		return
	}
	base := p.config.ingressLimit()
	p.config.Muxer.SetIngressLimit(
		p.config.ProtocolId,
		p.muxerRole,
		max(base, p.ingressAllowance),
	)
	// What the protocol has solicited above its ordinary limit is data it
	// has agreed to hold, so it extends the connection's ingress budget
	// rather than competing with other protocols for it.
	p.config.Muxer.SetIngressBudgetExtension(
		p.config.ProtocolId,
		p.muxerRole,
		max(p.ingressAllowance-base, 0),
	)
	p.config.Muxer.SetIngressBackpressure(
		p.config.ProtocolId,
		p.muxerRole,
		p.ingressBackpressure || p.config.hasPendingReceiveBudget(),
	)
}

// Start initializes the mini-protocol
func (p *Protocol) Start() {
	p.onceStart.Do(func() {
		p.lifecycleMu.Lock()
		if p.stopped {
			p.lifecycleMu.Unlock()
			return
		}

		p.ensureRegistered()

		if p.muxerDoneChan == nil {
			p.lifecycleMu.Unlock()
			p.SendError(errors.New("could not register protocol with muxer"))
			p.closeDone()
			p.endLoops()
			return
		}

		// Create channels
		p.recvQueueChan = make(chan inboundMessage, p.config.RecvQueueSize)
		p.recvStateChangedChan = make(chan struct{}, 1)
		p.handlerDoneChan = make(chan struct{})
		p.sendReadyChan = make(chan bool, 1)

		stateTransitionChan := make(chan protocolStateTransition)
		p.stateTransitionChan = stateTransitionChan

		// The loops run user callbacks, so the connection waits for them
		// when it closes. It refuses new ones once it has begun to.
		// The goroutine that closes doneChan is joined with the loops, so
		// Stop, StopForRestart and the connection's Close return only
		// once DoneChan is closed.
		loops := []func(){
			func() { p.stateLoop(stateTransitionChan) },
			p.readLoop,
			p.recvLoop,
			p.sendLoop,
			func() {
				<-p.recvDoneChan
				<-p.sendDoneChan
				p.closeDone()
			},
		}
		for i, loop := range loops {
			p.addLoop()
			loops[i] = func() {
				defer p.loopDone()
				loop()
			}
		}
		if !p.config.Muxer.StartProtocolLoops(p, loops...) {
			for range loops {
				p.loopDone()
			}
			p.lifecycleMu.Unlock()
			p.closeDone()
			p.endLoops()
			return
		}
		p.started = true
		p.lifecycleMu.Unlock()
	})
}

// Stop shuts down the mini-protocol and waits for its goroutines to return.
//
// Stop signals shutdown at once. When ctx is the context of a callback this
// instance is running (see CallbackContext), Stop returns without waiting,
// since the goroutine running the callback is one of those it would wait
// for. Otherwise it waits until every goroutine of this instance has
// returned, or until ctx is done, in which case it returns ctx.Err() and
// shutdown still proceeds. A ctx that is already done makes Stop only
// signal.
func (p *Protocol) Stop(ctx context.Context) error {
	p.stop(false)
	return p.join(ctx)
}

// StopForRestart shuts down the mini-protocol like Stop, for a server that
// replaces it with a new instance after the client sent MsgDone. Stop
// unregisters the role from the muxer, so a message the client sends before
// the new instance registers is dropped. StopForRestart instead keeps the
// role registered with its queued ingress, and passes the data this instance
// had read but not processed to the next instance of the role, so the
// client's first message of the new run is delivered to it. It waits for
// this instance's goroutines as Stop does, and with the same ctx rules, so
// a callback of this instance, MessageReceivedFunc included, may call it
// with its CallbackContext. The read loop hands its unread data over as it
// exits, and the next instance's registration waits for it.
func (p *Protocol) StopForRestart(ctx context.Context) error {
	p.stop(true)
	return p.join(ctx)
}

// join waits for the loops and completion publication, unless ctx marks a
// callback of p.
func (p *Protocol) join(ctx context.Context) error {
	if CallbackOwner(ctx) == p || p.loopsDoneChan == nil {
		return nil
	}
	// A started instance closes doneChan from a counted loop, so it is
	// closed before loopsDoneChan. An instance whose loops ended without
	// that loop may not be, and a join succeeds only once both are closed.
	for _, done := range [...]<-chan struct{}{p.loopsDoneChan, p.doneChan} {
		// Published completion wins over a done context.
		select {
		case <-done:
			continue
		default:
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// CancelRestart releases what StopForRestart kept for this role's next
// instance, for a server that is stopped instead of restarted. StopForRestart
// leaves the role registered with the muxer, suspended and still buffering
// the peer's segments for the next instance; with none coming, they would be
// held against the connection's ingress budget until the connection closes.
func (p *Protocol) CancelRestart() {
	if p.config.Muxer == nil {
		return
	}
	muxerProtocolRole := muxer.ProtocolRoleInitiator
	if p.config.Role == ProtocolRoleServer {
		muxerProtocolRole = muxer.ProtocolRoleResponder
	}
	p.config.Muxer.UnregisterProtocol(p.config.ProtocolId, muxerProtocolRole)
}

func (p *Protocol) stop(restart bool) {
	p.onceStop.Do(func() {
		p.lifecycleMu.Lock()
		p.stopped = true
		started := p.started
		// The muxer keys ingress settings by protocol ID and role, not by
		// instance, so once a successor may register for the same role, an
		// update from this instance would overwrite the successor's.
		p.ingressMu.Lock()
		p.registered = false
		p.ingressMu.Unlock()
		p.lifecycleMu.Unlock()

		p.restarting.Store(restart)
		close(p.stopChan)
		if !started {
			p.closeDone()
		}
		p.endLoops()

		// Unregister protocol from muxer
		muxerProtocolRole := muxer.ProtocolRoleInitiator
		if p.config.Role == ProtocolRoleServer {
			muxerProtocolRole = muxer.ProtocolRoleResponder
		}
		if p.config.Muxer == nil {
			return
		}
		if restart && p.suspendForRestart(started, muxerProtocolRole) {
			return
		}
		p.config.Muxer.UnregisterProtocol(
			p.config.ProtocolId,
			muxerProtocolRole,
		)
	})
}

// suspendForRestart suspends the role in the muxer for the next instance,
// and reports false if the role is not registered. The data readLoop leaves
// behind is only complete once it has stopped reading, but readLoop may be
// the caller, from MessageReceivedFunc, so a running readLoop is not waited
// for: the role is suspended with its carry pending, and readLoop hands the
// carry over as it exits.
func (p *Protocol) suspendForRestart(
	started bool,
	role muxer.ProtocolRole,
) bool {
	p.restartMu.Lock()
	defer p.restartMu.Unlock()
	if !started || p.readExited {
		return p.config.Muxer.SuspendProtocol(
			p.config.ProtocolId,
			role,
			p.carriedIngress,
		)
	}
	finish := p.config.Muxer.SuspendProtocolPendingCarry(
		p.config.ProtocolId,
		role,
	)
	if finish == nil {
		return false
	}
	p.finishCarry = finish
	return true
}

func (p *Protocol) closeDone() {
	p.doneOnce.Do(func() {
		close(p.doneChan)
	})
}

// addLoop counts a loop about to start, unless the loops have already been
// joined, when it reports false.
func (p *Protocol) addLoop() bool {
	p.loopsMu.Lock()
	defer p.loopsMu.Unlock()
	if p.loopsClosed {
		return false
	}
	p.loopsRunning++
	return true
}

// loopDone counts a loop that has returned.
func (p *Protocol) loopDone() {
	p.loopsMu.Lock()
	defer p.loopsMu.Unlock()
	p.loopsRunning--
	p.closeLoopsLocked()
}

// endLoops records that shutdown has begun, so the loops are joined once
// none is running.
func (p *Protocol) endLoops() {
	p.loopsMu.Lock()
	defer p.loopsMu.Unlock()
	p.loopsEnding = true
	p.closeLoopsLocked()
}

// closeLoopsLocked closes loopsDoneChan once shutdown has begun and no loop
// is running. The caller must hold loopsMu.
func (p *Protocol) closeLoopsLocked() {
	lockcheck.Held(&p.loopsMu)
	if p.loopsClosed || !p.loopsEnding || p.loopsRunning > 0 {
		return
	}
	p.loopsClosed = true
	// A Protocol not built by New has no channel to close.
	if p.loopsDoneChan != nil {
		close(p.loopsDoneChan)
	}
}

// Logger returns the protocol logger
func (p *Protocol) Logger() *slog.Logger {
	if p.config.Logger == nil {
		return slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	return p.config.Logger
}

// Mode returns the protocol mode
func (p *Protocol) Mode() ProtocolMode {
	return p.config.Mode
}

// Role understands the protocol role
func (p *Protocol) Role() ProtocolRole {
	return p.config.Role
}

// DoneChan returns the channel used to signal protocol shutdown
func (p *Protocol) DoneChan() <-chan struct{} {
	return p.doneChan
}

// callbackOwnerKey is the context key under which CallbackContext stores
// the protocol instance whose loop runs a callback.
type callbackOwnerKey struct{}

// CallbackContext returns the context a mini-protocol passes to the user
// callbacks it runs for this protocol instance, through its own
// CallbackContext's Context method. It marks this instance as the
// callback's owner: a callback that passes it to Stop, StopForRestart, a
// mini-protocol client or server Stop, or the connection's Close is not
// waited for by that call, which would otherwise wait for its own
// goroutine. Owners are compared by identity, so it marks nothing for any
// other instance. It carries no deadline and is never cancelled.
func (p *Protocol) CallbackContext() context.Context {
	if p == nil {
		return context.Background()
	}
	if p.callbackCtx == nil {
		// A Protocol not made by New has no stored context.
		return context.WithValue(context.Background(), callbackOwnerKey{}, p)
	}
	return p.callbackCtx
}

// CallbackOwner returns the protocol instance that ctx, or a context derived
// from it, marks as the owner of a running callback (see CallbackContext),
// or nil when ctx carries none.
func CallbackOwner(ctx context.Context) *Protocol {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(callbackOwnerKey{}).(*Protocol)
	return p
}

// StopChan returns the channel closed when shutdown is requested. Unlike
// DoneChan, it can be observed by callbacks running on protocol loops, whose
// completion is required before DoneChan closes.
func (p *Protocol) StopChan() <-chan struct{} {
	return p.stopChan
}

// IsDone returns true if the protocol has finished (done channel is closed or in AgencyNone state).
// Use this to check if the protocol should avoid sending messages (e.g., Done message in Stop()).
func (p *Protocol) IsDone() bool {
	// Check if done channel is closed
	select {
	case <-p.doneChan:
		return true
	default:
	}
	// Check if current state has AgencyNone (terminal state)
	currentState := p.getCurrentState()
	if entry, exists := p.config.StateMap[currentState]; exists {
		if entry.Agency == AgencyNone {
			return true
		}
	}
	return false
}

// IsStopping reports whether shutdown has been requested, even if the
// protocol's worker goroutines have not finished closing DoneChan yet.
func (p *Protocol) IsStopping() bool {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	return p.stopped
}

// IsInTerminalOrIdleState returns true if the protocol is in a state where connection
// close should not be treated as an error. This includes:
// - Protocol stop/done channel is closed
// - Current state has AgencyNone (terminal Done state after receiving Done message)
// - Current state is the initial state and no pipelined request is still
// awaiting its reply
func (p *Protocol) IsInTerminalOrIdleState() bool {
	// Check if done channel is closed
	select {
	case <-p.doneChan:
		return true
	default:
	}
	currentState, _, unanswered, _ := p.currentInboundSnapshot()
	// Return true if current state has AgencyNone (terminal state)
	if entry, exists := p.config.StateMap[currentState]; exists {
		if entry.Agency == AgencyNone {
			return true
		}
	}
	// A pipelined request's transition is deferred until its turn, so the
	// current state can return to the initial one while the peer still owes
	// that request's reply.
	if unanswered {
		return false
	}
	return currentState == p.config.InitialState
}

// WaitSendQueueDrained blocks until every message queued before the call has
// been written to the connection, and reports true, or until the protocol
// begins shutting down or the timeout expires, and reports false.
func (p *Protocol) WaitSendQueueDrained(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	// Treat shutdown as "not drained"
	select {
	case <-p.stopChan:
		return false
	case <-p.doneChan:
		return false
	default:
	}
	p.pendingBytesMu.Lock()
	if p.pendingSendBytes+p.unwrittenSendBytes == 0 {
		p.pendingBytesMu.Unlock()
		return true
	}
	if p.sendDrainedChan == nil {
		p.sendDrainedChan = make(chan struct{})
	}
	drained := p.sendDrainedChan
	p.pendingBytesMu.Unlock()
	select {
	case <-drained:
		// The muxer can finish a write it owns after shutdown begins.
		select {
		case <-p.stopChan:
			return false
		case <-p.doneChan:
			return false
		default:
			return true
		}
	case <-p.stopChan:
	case <-p.doneChan:
	case <-timer.C:
	}
	return false
}

// signalSendDrainedLocked wakes WaitSendQueueDrained callers once no send
// bytes remain. The caller must hold pendingBytesMu.
func (p *Protocol) signalSendDrainedLocked() {
	lockcheck.Held(&p.pendingBytesMu)
	if p.sendDrainedChan != nil &&
		p.pendingSendBytes+p.unwrittenSendBytes == 0 {
		close(p.sendDrainedChan)
		p.sendDrainedChan = nil
	}
}

// WaitForStateExit blocks until the protocol is no longer in state, the
// context ends, or the protocol shuts down. A message passed to SendMessage
// changes the state before its bytes reach the muxer, so waiting for the
// state it leaves orders everything read afterwards behind that message, which
// waiting for delivery cannot do on a connection, such as net.Pipe, that only
// accepts a write once the peer reads.
func (p *Protocol) WaitForStateExit(ctx context.Context, state State) error {
	for {
		p.currentStateMu.RLock()
		current := p.currentState
		changed := p.stateChangedChan
		p.currentStateMu.RUnlock()
		if current != state {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		case <-p.stopChan:
			return ErrProtocolShuttingDown
		case <-p.doneChan:
			return ErrProtocolShuttingDown
		case <-p.muxerDone():
			return ErrProtocolShuttingDown
		}
	}
}

// getCurrentState returns the current protocol state in a thread-safe manner
func (p *Protocol) getCurrentState() State {
	p.currentStateMu.RLock()
	defer p.currentStateMu.RUnlock()
	return p.currentState
}

// observeStateAndDrainSendReady atomically drains any pending sendReadyChan
// token and reads the current state as a single critical section under
// currentStateMu -- the same lock stateLoop's setState now holds across its
// own state write and token write (see stateLoop). That pairing is what
// makes this call safe against a concurrent transition landing between a
// drain and a state read taken as two separate steps: this call's critical
// section can only run entirely before a given setState call or entirely
// after it, never interleaved with it, so it either sees the old state with
// nothing to drain, or the new state with that state's own token already in
// the channel (if the new state's agency produces one at all) ready to be
// drained here. Used by resolvePipelinedDequeue's post-flush decision,
// where the prior two-step version could leak a token produced by a
// concurrent recvLoop-driven transition -- not only this call's own flush
// -- into a later, unrelated sendLoop iteration (blinklabs-io/gouroboros#2494).
func (p *Protocol) observeStateAndDrainSendReady() State {
	p.currentStateMu.Lock()
	defer p.currentStateMu.Unlock()
	select {
	case <-p.sendReadyChan:
	default:
	}
	return p.currentState
}

// pipelinedSendAllowed reports whether the current state permits our role to
// write queued messages while the peer holds agency. Only the role without
// agency in the state pipelines; the role with agency uses the normal path.
func (p *Protocol) pipelinedSendAllowed() bool {
	return p.roleMayPipeline(p.config.StateMap[p.getCurrentState()])
}

// agencyHolder identifies which side may send in a state.
type agencyHolder int

const (
	agencyNeither agencyHolder = iota
	agencyLocal
	agencyPeer
)

// agencyHolderFor maps a state's agency onto this protocol's role. It is the
// single source of that mapping for stateLoop's ready signals, the pipelining
// check, and the agency checks in sendLoop, so they cannot disagree.
func (p *Protocol) agencyHolderFor(entry StateMapEntry) agencyHolder {
	var local ProtocolStateAgency
	switch p.config.Role {
	case ProtocolRoleClient:
		local = AgencyClient
	case ProtocolRoleServer:
		local = AgencyServer
	case ProtocolRoleNone:
		return agencyNeither
	default:
		return agencyNeither
	}
	switch entry.Agency {
	case AgencyClient, AgencyServer:
		if entry.Agency == local {
			return agencyLocal
		}
		return agencyPeer
	case AgencyNone:
		return agencyNeither
	default:
		return agencyNeither
	}
}

// roleMayPipeline reports whether this role may write while the peer holds
// agency in the state described by entry.
func (p *Protocol) roleMayPipeline(entry StateMapEntry) bool {
	return entry.AllowPipelinedSend && p.agencyHolderFor(entry) == agencyPeer
}

// roleHasAgency reports whether this role holds ordinary send agency in the
// state described by entry.
func (p *Protocol) roleHasAgency(entry StateMapEntry) bool {
	return p.agencyHolderFor(entry) == agencyLocal
}

// messageHasAgencyTransition reports whether msg is legal as an ordinary send
// from any state where this role holds agency. It is only reached when a
// message cannot be sent immediately, never on the steady-state send path.
func (p *Protocol) messageHasAgencyTransition(msg Message) bool {
	for _, entry := range p.config.StateMap {
		if !p.roleHasAgency(entry) {
			continue
		}
		for _, transition := range entry.Transitions {
			if transition.MsgType == msg.Type() {
				return true
			}
		}
	}
	return false
}

// takeAgencyToken reads the current state and, when this role holds agency
// there, consumes the sendReadyChan token setState deposited for it, as one
// critical section under currentStateMu. It is for a caller about to apply a
// transition from that state without waiting on sendReadyChan.
func (p *Protocol) takeAgencyToken() (State, StateMapEntry, bool) {
	p.currentStateMu.Lock()
	defer p.currentStateMu.Unlock()
	state := p.currentState
	entry := p.config.StateMap[state]
	if !p.roleHasAgency(entry) {
		return state, entry, false
	}
	select {
	case <-p.sendReadyChan:
	default:
	}
	return state, entry, true
}

// SendMessage appends a message to the send queue
func (p *Protocol) SendMessage(msg Message) error {
	return p.enqueueMessage(context.Background(), msg, nil, nil)
}

// SendMessageContext appends a message to the send queue, or returns the
// context's error if the message cannot be queued before the context ends.
func (p *Protocol) SendMessageContext(ctx context.Context, msg Message) error {
	return p.enqueueMessage(ctx, msg, nil, nil)
}

// SendMessageContextObserved queues a message with optional transport-write
// correlation. It has the same admission/cancellation contract as
// SendMessageContext. The caller owns trace retirement if shutdown abandons
// the message before the muxer can report a result.
func (p *Protocol) SendMessageContextObserved(
	ctx context.Context, msg Message, trace *muxer.WriteTrace,
) error {
	return p.enqueueMessage(ctx, msg, nil, trace)
}

// SendMessageAndWait queues a message and waits until its final muxer segment
// is written to the underlying connection. It returns an error if the write
// fails or the protocol shuts down before delivery completes.
func (p *Protocol) SendMessageAndWait(msg Message) error {
	return p.SendMessageContextAndWait(context.Background(), msg)
}

// SendMessageContextAndWait queues a message and waits until its final muxer
// segment is written, or the context is canceled. Cancellation stops waiting;
// an already queued message may still be delivered.
func (p *Protocol) SendMessageContextAndWait(
	ctx context.Context,
	msg Message,
) error {
	deliveryChan := make(chan error, 1)
	if err := p.enqueueMessage(
		ctx,
		msg,
		deliveryChan,
		nil,
	); err != nil {
		return fmt.Errorf(
			"Protocol.SendMessageContextAndWait: enqueue message: %w",
			err,
		)
	}
	return p.waitForMessageDeliveryContext(ctx, deliveryChan)
}

func (p *Protocol) waitForMessageDeliveryContext(
	ctx context.Context,
	deliveryChan <-chan error,
) error {
	select {
	case err := <-deliveryChan:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-p.stopChan:
		return deliveryResultOrShutdown(deliveryChan)
	case <-p.doneChan:
		return deliveryResultOrShutdown(deliveryChan)
	case <-p.muxerDone():
		return deliveryResultOrShutdown(deliveryChan)
	}
}

// muxerDone returns the muxer's done channel, or nil before the protocol is
// registered. ensureRegistered writes it under lifecycleMu, so a sender that
// is not on one of the protocol's loops reads it here.
func (p *Protocol) muxerDone() <-chan bool {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	return p.muxerDoneChan
}

// deliveryResultOrShutdown preserves a delivery result that was reported
// immediately before its corresponding shutdown signal became observable.
func deliveryResultOrShutdown(deliveryChan <-chan error) error {
	select {
	case err := <-deliveryChan:
		return err
	default:
		return ErrProtocolShuttingDown
	}
}

func (p *Protocol) enqueueMessage(
	ctx context.Context,
	msg Message,
	deliveryChan chan error,
	writeTrace *muxer.WriteTrace,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	muxerDone := p.muxerDone()
	// Immediately return if we're already shutting down
	select {
	case <-p.stopChan:
		return ErrProtocolShuttingDown
	case <-p.doneChan:
		return ErrProtocolShuttingDown
	case <-muxerDone:
		return ErrProtocolShuttingDown
	case <-p.recvDoneChan:
		return ErrProtocolShuttingDown
	case <-p.sendDoneChan:
		return ErrProtocolShuttingDown
	default:
	}

	// Encode once while queueing and keep the bytes in the queue entry. Do not
	// populate the message's DecodeStoreCbor cache: callers may reuse a message
	// instance, and that cache belongs to the caller's message lifecycle.
	var data []byte
	if msg.Cbor() != nil {
		data = msg.Cbor()
	} else {
		var err error
		data, err = cbor.Encode(msg)
		if err != nil {
			return fmt.Errorf("Protocol.enqueueMessage: cbor encode: %w", err)
		}
	}
	msgLen := len(data)
	// Check pending send bytes limit for current state
	currentState := p.getCurrentState()
	limit := 0
	if entry, ok := p.config.StateMap[currentState]; ok {
		limit = entry.PendingMessageByteLimit
	}
	p.pendingBytesMu.Lock()
	if limit > 0 && p.pendingSendBytes+msgLen > limit {
		p.pendingBytesMu.Unlock()
		p.SendError(ErrProtocolViolationQueueExceeded)
		return ErrProtocolViolationQueueExceeded
	}
	p.pendingSendBytes += msgLen
	p.pendingBytesMu.Unlock()
	outbound := outboundMessage{
		message:      msg,
		data:         data,
		deliveryChan: deliveryChan,
		writeTrace:   writeTrace,
	}
	writeTrace.Enqueue()
	var enqueueErr error
	select {
	case p.sendQueueChan <- outbound:
		return nil
	case <-ctx.Done():
		enqueueErr = ctx.Err()
	case <-p.stopChan:
	case <-p.doneChan:
	case <-muxerDone:
	case <-p.recvDoneChan:
	case <-p.sendDoneChan:
	}

	// The message was accounted for above but never reached the queue.
	p.pendingBytesMu.Lock()
	p.pendingSendBytes -= msgLen
	p.signalSendDrainedLocked()
	p.pendingBytesMu.Unlock()
	if enqueueErr != nil {
		return enqueueErr
	}
	return ErrProtocolShuttingDown
}

// SendError sends an error to the handler in the Ouroboros object and stops the protocol.
// This ensures that protocol errors immediately terminate the connection and prevent
// further errors from being generated.
func (p *Protocol) SendError(err error) {
	// Immediately return if we're already shutting down
	select {
	case <-p.stopChan:
		return
	case <-p.doneChan:
		return
	default:
	}
	// Send error to consumer
	select {
	case p.config.ErrorChan <- err:
	default:
		// Discard error if the buffer is full
		// The connection will get closed on the first error, so any
		// additional errors are unnecessary
	}
	// Stop the protocol on any error to prevent further errors from being generated
	// and to ensure the connection is properly terminated. This runs on
	// the protocol's own loops, so it must not wait for them.
	p.stop(false)
}

// flushQueuedStateTransitions applies each deferred pipelined-send state
// transition in send order, stopping at the first error, which names the
// deferred message whose transition failed. The messages were
// already written to the wire earlier (while the peer held agency), so their
// transitions must be applied before any later message's own transition.
func (p *Protocol) flushQueuedStateTransitions(
	queuedStateTransitions []Message,
) ([]Message, error) {
	var err error
	applied := 0
	for _, msg := range queuedStateTransitions {
		if err = p.transitionPipelinedRequestState(msg); err != nil {
			err = fmt.Errorf(
				"%s: error applying deferred transition for message type %d: %w",
				p.config.Name,
				msg.Type(),
				err,
			)
			break
		}
		applied++
	}
	return slices.Delete(queuedStateTransitions, 0, applied), err
}

// pipelinedMessageFits reports whether msg is still eligible for the
// pipelined-send path in the state described by entry.
func pipelinedMessageFits(entry StateMapEntry, msg Message) bool {
	return slices.Contains(entry.PipelinedMessageTypes, msg.Type())
}

// errPipelinedMessageNotAllowed reports that msg fits neither the pipelined
// path nor an ordinary transition in state.
func (p *Protocol) errPipelinedMessageNotAllowed(
	state State,
	msg Message,
) error {
	return fmt.Errorf(
		"%s: message type %d is not allowed while pipelined in state %s",
		p.config.Name,
		msg.Type(),
		state,
	)
}

// resolvePipelinedDequeue decides how to handle a message dequeued through
// the pipelined-send path once its type is checked against the *current*
// protocol state, which can legitimately have advanced since
// pipelinedSendAllowed() was last checked at the top of the loop -- e.g. the
// peer's own terminal event (a block-fetch BatchDone) moving
// Busy/Streaming to Idle while a message pipelined earlier is still queued.
//
// If the message is still valid for the pipelined path in the current
// state, it is returned unchanged for the pipelined send below. If this
// role has no ordinary send agency in the current state either, the
// message is a genuine caller ordering violation and is rejected.
//
// Otherwise a real stateLoop transition landed concurrently and granted
// this role ordinary send agency: setState put a token on sendReadyChan for
// it (see setState's AgencyClient/AgencyServer cases), and this dequeue --
// having taken the pipelined path instead of waking via that channel -- has
// not consumed it. The message is held here rather than promoted in place,
// so its fate is decided against the state the protocol actually settles in
// once any deferred work finishes, not the state this dequeue started in.
//
// Any transitions deferred by earlier pipelined sends are flushed as far as
// the current real state allows before that decision is made. Each
// deferred transition needs its own real round trip with the peer, so a
// backlog more than one message deep can only be partly flushed by the
// single concurrent transition that landed here -- flushQueuedStateTransitions
// stopping partway through and returning the remainder is an expected
// outcome, not a fatal error; only a shutdown signal from the flush is
// fatal here. The flush's own transition into a peer-agency state releases
// recvLoop, so the peer's reply to a just-flushed message can return this
// role to agency before the decision below; when that happens and the
// pass applied at least one entry, the flush is repeated rather than the
// message rejected. A backlog that makes no progress in a state where this
// role holds agency is a genuine ordering violation, reported against the
// deferred message whose transition failed.
//
// A flushed transition applies through the same setState this function's
// own entry token came from, so it can grant this role a fresh token of its
// own for any state the flush passes through, not only the one it finally
// settles in -- sendReadyChan holds at most one token regardless of how
// many transitions produce one, so a drain after the flush clears whichever
// is pending, if any. Left undrained, it would outlive this function and be
// misread as a grant for an unrelated state once the loop runs again.
//
// That drain and the state read that follows it are taken together via
// observeStateAndDrainSendReady, as a single critical section under
// currentStateMu, rather than as two independent steps. A concurrent
// transition is not only this function's own flush: recvLoop can process a
// genuine, independent peer reply at any point while this function runs,
// including in the gap between a drain and a state read taken separately.
// Reading the two under the same lock setState uses for its own state-and-token
// write means such a transition can never leave its token visible without
// its state also being visible here, or the reverse -- this call's critical
// section is entirely before that setState call or entirely after it, never
// interleaved with it.
//
// The message is then re-checked against the state the flush actually
// reached: pipelined again there, promoted to an ordinary transition there,
// held for agency when the peer holds it there and the message is legal from
// some state where this role holds agency (the same rule as before the
// flush), or otherwise rejected, naming the settled state rather than the
// stale one this dequeue started with. Promotion additionally requires the
// backlog to be fully drained: sendLoop applies any remaining queued
// transition before it ever sends a promoted message and loops without
// sending it, so promoting here while a remainder is still queued would
// silently drop the message.
func (p *Protocol) resolvePipelinedDequeue(
	outbound *outboundMessage,
	haveAgency bool,
	queuedStateTransitions *[]Message,
) (*outboundMessage, bool, error) {
	currentState := p.getCurrentState()
	currentEntry := p.config.StateMap[currentState]
	if pipelinedMessageFits(currentEntry, outbound.message) {
		return outbound, haveAgency, nil
	}
	if !p.roleHasAgency(currentEntry) {
		if p.messageHasAgencyTransition(outbound.message) {
			outbound.waitForAgency = true
			return outbound, haveAgency, nil
		}
		return nil, haveAgency, p.errPipelinedMessageNotAllowed(
			currentState,
			outbound.message,
		)
	}

	// Drain the agency token the concurrent transition produced before
	// doing anything else with this message.
	select {
	case <-p.stopChan:
		return nil, haveAgency, ErrProtocolShuttingDown
	case <-p.recvDoneChan:
		return nil, haveAgency, ErrProtocolShuttingDown
	case <-p.sendReadyChan:
	}

	// Each pass that ends with this role holding agency and a backlog still
	// queued must have applied at least one entry, so the loop is bounded by
	// the backlog length. Continuing is safe only because this role holds
	// agency in the observed state: the peer cannot move it before the next
	// pass's flush.
	for {
		before := len(*queuedStateTransitions)
		remaining, flushErr := p.flushQueuedStateTransitions(
			*queuedStateTransitions,
		)
		*queuedStateTransitions = remaining
		if errors.Is(flushErr, ErrProtocolShuttingDown) {
			return nil, haveAgency, flushErr
		}
		progressed := len(remaining) < before

		if p.resolvePipelinedDequeuePostFlushHook != nil {
			p.resolvePipelinedDequeuePostFlushHook()
		}
		// Drain any post-flush token and read the resulting state as a
		// single atomic step (see observeStateAndDrainSendReady above): a
		// token here could come from this function's own flush, or from an
		// entirely independent, concurrent stateLoop transition -- e.g.
		// recvLoop handling a real peer reply -- and either way it must not
		// be observable separately from the state it belongs to.
		postFlushState := p.observeStateAndDrainSendReady()
		postFlushEntry := p.config.StateMap[postFlushState]
		if pipelinedMessageFits(postFlushEntry, outbound.message) {
			return outbound, haveAgency, nil
		}
		if !p.roleHasAgency(postFlushEntry) {
			// Same outcome as the pre-flush check above: the flush can hand
			// agency back to the peer, and a message legal once agency
			// returns is held rather than rejected.
			if p.messageHasAgencyTransition(outbound.message) {
				outbound.waitForAgency = true
				return outbound, haveAgency, nil
			}
		} else if len(*queuedStateTransitions) == 0 {
			if _, err := p.nextState(
				postFlushState,
				outbound.message,
			); err == nil {
				return outbound, true, nil
			}
		} else if progressed {
			continue
		} else {
			// This role holds agency and the backlog head still cannot
			// apply: the deferred message is the one out of order.
			return nil, haveAgency, flushErr
		}
		return nil, haveAgency, p.errPipelinedMessageNotAllowed(
			postFlushState,
			outbound.message,
		)
	}
}

// recoverLoop is the panic backstop for the goroutines this protocol runs. It
// must be deferred directly so that recover sees the panic.
//
// Each of those goroutines is started by this package, so nothing above it on
// the stack belongs to the consumer and an escaping panic takes the process
// down -- every other connection with it -- over one peer's message. Reporting
// the panic with SendError gives it the disposition a decode error or a
// protocol violation already has: the consumer reads it from the protocol's
// error channel on a best-effort basis and the connection is torn down. If the
// channel is full, the panic is logged so its stack is not lost.
//
// Continuing is not on offer here. A panic can leave a half-applied state
// transition, an un-decremented byte count or a partly consumed read buffer
// behind it, and a mini-protocol that resumes from any of those has silently
// desynchronised from its peer rather than failed. Failing the one connection
// is the honest containment; the process surviving is the point.
//
// Panics raised by this library's own decoding and panics raised by a callback
// the consumer registered are treated identically, because both run in this
// goroutine and neither is distinguishable from here. The error carries the
// panic value and the stack, which does name the responsible frame, so a
// consumer's programming error stays diagnosable rather than being absorbed.
func (p *Protocol) recoverLoop(where string) {
	err := panics.New(ErrHandlerPanic, p.config.Name+": "+where, recover())
	if err != nil {
		// Report directly instead of using SendError: a protocol-owned
		// shutdown watcher can execute a consumer callback after DoneChan is
		// closed, and SendError deliberately ignores ordinary errors once
		// shutdown has begun. A panic still needs to remain diagnosable.
		select {
		case p.config.ErrorChan <- err:
		default:
			p.Logger().
				Error("contained panic with a full error channel", "error", err)
		}
		p.stop(false)
	}
}

// RunLoop starts a mini-protocol-owned loop on its own goroutine with the
// same panic containment as Protocol's common loops; where is a stable,
// diagnostic loop name. The loop is one of this instance's goroutines: Stop
// and StopForRestart wait for it, and so does the connection's Close, so it
// must return once StopChan closes. A callback it runs is given this
// instance's CallbackContext. RunLoop reports false, and starts nothing,
// once the instance's goroutines have been joined or the connection has
// begun to close.
func (p *Protocol) RunLoop(where string, loop func()) bool {
	if !p.addLoop() {
		return false
	}
	run := func() {
		defer p.loopDone()
		defer p.recoverLoop(where)
		loop()
	}
	if p.config.Muxer == nil {
		go run()
		return true
	}
	if !p.config.Muxer.StartProtocolLoops(p, run) {
		p.loopDone()
		return false
	}
	return true
}

func (p *Protocol) sendLoop() {
	defer func() {
		// Close muxer send channel
		// We are responsible for closing this channel as the sender, even through it
		// was created by the muxer
		close(p.muxerSendChan)
		close(p.sendDoneChan)
	}()
	// Registered after the cleanup above so that it runs first and the
	// cleanup still runs on the way out, leaving the muxer's accounting
	// correct whether this loop ends normally or in a panic.
	defer p.recoverLoop("send loop")

	var queuedStateTransitions []Message
	var pipelinedOutbound *outboundMessage
waitSendReadyChan:
	for {
		// haveAgency records that we were woken because the state map granted
		// our role agency, as opposed to being woken by a pipelined message
		// that may be written while the peer holds agency.
		haveAgency := false
		// pipelinedOutbound holds a message dequeued through the pipelined
		// send path. Its state transition, and those of any messages batched
		// behind it, are deferred until agency returns.
		//
		// A held message stays held on pipelinedOutbound != nil alone, not on
		// waitForAgency: once the select below consumes a sendReadyChan token
		// for it, waitForAgency is cleared, but a non-empty
		// queuedStateTransitions backlog below may still force this loop
		// around again (the "Check for queued state transitions" continue)
		// before the read-send-queue section ever reaches pipelinedOutbound
		// to send it. Gating on waitForAgency alone would let that next
		// iteration fall through to the pipelinedSendAllowed() branch instead,
		// which reads sendQueueChan and would silently overwrite
		// pipelinedOutbound with a newly dequeued message -- dropping the
		// held one (blinklabs-io/gouroboros#2494).
		if pipelinedOutbound != nil {
			select {
			case <-p.stopChan:
				return
			case <-p.recvDoneChan:
				return
			case <-p.sendReadyChan:
				haveAgency = true
				pipelinedOutbound.waitForAgency = false
			}
		} else if p.pipelinedSendAllowed() {
			select {
			case <-p.stopChan:
				return
			case <-p.recvDoneChan:
				// Break out of send loop if we're shutting down
				return
			case <-p.sendReadyChan:
				// We are ready to send based on state map
				haveAgency = true
			case outbound, ok := <-p.sendQueueChan:
				if !ok {
					// We're shutting down
					return
				}
				outbound.writeTrace.Dequeue()
				tmpOutbound := outbound
				if p.pipelinedDequeueHook != nil {
					p.pipelinedDequeueHook()
				}
				var err error
				pipelinedOutbound, haveAgency, err = p.resolvePipelinedDequeue(
					&tmpOutbound,
					haveAgency,
					&queuedStateTransitions,
				)
				if err != nil {
					if errors.Is(err, ErrProtocolShuttingDown) {
						return
					}
					p.SendError(err)
					return
				}
				if pipelinedOutbound != nil && pipelinedOutbound.waitForAgency {
					// resolvePipelinedDequeue decided this message must wait
					// for real agency: it neither fits the pipelined path nor
					// may be sent yet as an ordinary transition. Loop back to
					// the top immediately rather than falling through into
					// the read-send-queue section below, which treats any
					// non-nil pipelinedOutbound as ready to write regardless
					// of waitForAgency and would put it on the wire right now
					// while the peer still holds agency
					// (blinklabs-io/gouroboros#2494).
					continue waitSendReadyChan
				}
			}
		} else {
			select {
			case <-p.stopChan:
				return
			case <-p.recvDoneChan:
				// Break out of send loop if we're shutting down
				return
			case <-p.sendReadyChan:
				// We are ready to send based on state map
				haveAgency = true
			}
		}

		// Check for queued state transitions. A pipelined message is written
		// while the peer holds agency, so it can never satisfy a deferred
		// transition and must not delay the bytes we already have in hand.
		if haveAgency && len(queuedStateTransitions) > 0 {
			if err := p.transitionPipelinedRequestState(
				queuedStateTransitions[0],
			); err != nil {
				if errors.Is(err, ErrProtocolShuttingDown) {
					// Graceful shutdown in progress
					return
				}
				p.SendError(
					fmt.Errorf(
						"%s: error sending message: %w",
						p.config.Name,
						err,
					),
				)
				return
			}
			queuedStateTransitions = slices.Delete(queuedStateTransitions, 0, 1)
			// Don't read more messages from the send queue until all state transitions from
			// previously sent pipelined messages have been completed
			continue waitSendReadyChan
		}

		// Read queued messages and write into buffer
		payloadBuf := bytes.NewBuffer(nil)
		msgCount := 0
		// A message taken from the pipelined send path goes out while the peer
		// holds agency, so its transition is deferred along with those of any
		// messages batched behind it.
		queueTransition := !haveAgency
		var deliveryChan chan error
		type observedMessage struct {
			trace *muxer.WriteTrace
			start int
			end   int
		}
		var observed []observedMessage
	readSendQueueLoop:
		for {
			// Get next message from send queue
			var outbound outboundMessage
			fromPipelinedDequeue := pipelinedOutbound != nil
			if pipelinedOutbound != nil {
				outbound = *pipelinedOutbound
				pipelinedOutbound = nil
			} else {
				select {
				case <-p.stopChan:
					return
				case <-p.recvDoneChan:
					// Break out of send loop if we're shutting down
					return
				case queued, ok := <-p.sendQueueChan:
					if !ok {
						// We're shutting down
						return
					}
					queued.writeTrace.Dequeue()
					outbound = queued
				}
			}
			msg := outbound.message
			if queueTransition && !fromPipelinedDequeue {
				if p.batchRecheckHook != nil {
					p.batchRecheckHook()
				}
				// takeAgencyToken consumes the token setState deposited for
				// currentState only when the backlog is empty and this role
				// holds agency there, i.e. exactly when msg's transition is
				// applied below without waiting on sendReadyChan. Left in
				// the channel, that token would wake a later iteration in
				// whatever state msg's transition leads to.
				var currentState State
				var currentEntry StateMapEntry
				bypassDeferral := false
				if len(queuedStateTransitions) == 0 {
					currentState, currentEntry, bypassDeferral = p.takeAgencyToken()
				} else {
					currentState = p.getCurrentState()
					currentEntry = p.config.StateMap[currentState]
				}
				// Bypassing deferral here applies msg's transition
				// immediately via transitionState below instead of queueing
				// it. That is only safe when queuedStateTransitions is empty:
				// an earlier message in this same batch may already be
				// waiting there for its own deferred transition, and
				// currentState can reflect a real, concurrent transition
				// (e.g. a peer reply) that has nothing to do with that
				// backlog. Applying msg's transition ahead of it would run
				// transitions out of the order the messages were sent in and
				// leave the backlog's own agency token undrained -- the same
				// token/state pairing problem this whole fix exists to
				// prevent (blinklabs-io/gouroboros#2494). When the backlog is
				// non-empty this falls through to the ordinary
				// pipelined-or-wait-for-agency handling below instead.
				if bypassDeferral {
					queueTransition = false
				} else if !p.roleMayPipeline(currentEntry) ||
					!pipelinedMessageFits(currentEntry, msg) {
					if !p.messageHasAgencyTransition(msg) {
						p.SendError(p.errPipelinedMessageNotAllowed(currentState, msg))
						return
					}
					// Keep the message for the next agency window. Earlier
					// transitions in this batch may return agency before this
					// message becomes legal (for example, Done after RequestNext).
					tmpOutbound := outbound
					tmpOutbound.waitForAgency = true
					pipelinedOutbound = &tmpOutbound
					break readSendQueueLoop
				}
			}
			msgCount = msgCount + 1

			data := outbound.data
			if outbound.writeTrace != nil {
				observed = append(observed, observedMessage{
					trace: outbound.writeTrace,
					start: payloadBuf.Len(),
					end:   payloadBuf.Len() + len(data),
				})
			}
			payloadBuf.Write(data)
			// After sending, decrement pendingSendBytes
			p.pendingBytesMu.Lock()
			p.pendingSendBytes -= len(data)
			p.unwrittenSendBytes += len(data)
			if p.pendingSendBytes < 0 {
				p.Logger().Warn(
					"negative pendingSendBytes reset",
					"protocol", p.config.Name,
					"value", p.pendingSendBytes,
				)
				p.pendingSendBytes = 0
			}
			p.pendingBytesMu.Unlock()

			if queueTransition {
				queuedStateTransitions = append(queuedStateTransitions, msg)
				p.addPendingPipelinedRequest()
			} else {
				if err := p.transitionState(msg); err != nil {
					if errors.Is(err, ErrProtocolShuttingDown) {
						// Graceful shutdown in progress
						return
					}
					p.SendError(
						fmt.Errorf(
							"%s: error sending message: %w",
							p.config.Name,
							err,
						),
					)
					return
				}
				// Queue any state transitions after the initial one for this message batch
				queueTransition = true
			}
			if outbound.deliveryChan != nil {
				deliveryChan = outbound.deliveryChan
				break readSendQueueLoop
			}

			// We don't want more than maxMessagesPerSegment messages in a segment
			if msgCount >= maxMessagesPerSegment {
				break readSendQueueLoop
			}
			// We don't want to add more messages once we spill over into a second segment
			if payloadBuf.Len() > muxer.SegmentMaxPayloadLength {
				break readSendQueueLoop
			}
			// Check if there are any more queued messages
			if len(p.sendQueueChan) == 0 {
				break readSendQueueLoop
			}
		}

		// Send messages in multiple segments (if needed)
		segmentOffset := 0
		// handedOver is set once the message's first fragment is with the
		// muxer.
		handedOver := false
		for {
			// Determine segment payload length
			segmentPayloadLength := min(
				payloadBuf.Len(),
				muxer.SegmentMaxPayloadLength,
			)
			// Send current segment
			segmentPayload := payloadBuf.Bytes()[:segmentPayloadLength]
			isResponse := p.Role() == ProtocolRoleServer
			segment := muxer.NewSegment(
				p.config.ProtocolId,
				segmentPayload,
				isResponse,
			)
			if segment == nil {
				p.SendError(
					fmt.Errorf(
						"%s: failed to create muxer segment",
						p.config.Name,
					),
				)
				return
			}
			if segmentOffset > 0 {
				segment.SetContinuation()
			}
			segmentEnd := segmentOffset + segmentPayloadLength
			for _, observation := range observed {
				if observation.start < segmentEnd && observation.end > segmentOffset {
					segment.AddWriteSpan(
						observation.trace,
						observation.start >= segmentOffset,
						observation.end <= segmentEnd,
						max(0, observation.start-segmentOffset),
					)
				}
			}
			segmentOffset = segmentEnd
			if deliveryChan != nil && segmentPayloadLength == payloadBuf.Len() {
				segment.SetDeliveryChan(deliveryChan)
			}
			segment.SetWrittenFunc(func() {
				p.pendingBytesMu.Lock()
				p.unwrittenSendBytes -= segmentPayloadLength
				p.signalSendDrainedLocked()
				p.pendingBytesMu.Unlock()
			})
			if segmentPayloadLength < payloadBuf.Len() {
				segment.SetMoreFollows()
			}
			if handedOver {
				// The earlier fragments are with the muxer, which keeps
				// taking this message's fragments after the protocol
				// stops, so the peer never sees a truncated message. The
				// rest is abandoned only once the sender has returned: at
				// the end of the connection, or because the stop reached
				// it before it took the first fragment.
				select {
				case <-p.muxerSenderDone:
					return
				case p.muxerSendChan <- segment:
				}
			} else {
				select {
				case <-p.stopChan:
					return
				case <-p.recvDoneChan:
					return
				case p.muxerSendChan <- segment:
				}
			}
			handedOver = true
			// Remove current segment's data from buffer
			if payloadBuf.Len() > segmentPayloadLength {
				payloadBuf = bytes.NewBuffer(
					payloadBuf.Bytes()[segmentPayloadLength:],
				)
			} else {
				break
			}
		}
	}
}

// reserveReadBuffer aligns this protocol's share of the connection-wide
// reassembly allowance with readBuffer's current length, reporting whether
// the connection still had room. Shrinking always succeeds.
func (p *Protocol) reserveReadBuffer(current int, reserved *int) bool {
	if p.config.Muxer == nil {
		*reserved = current
		return true
	}
	switch {
	case current > *reserved:
		if !p.config.Muxer.ReserveReadBuffer(current - *reserved) {
			return false
		}
	case current < *reserved:
		p.config.Muxer.ReleaseReadBuffer(*reserved - current)
	}
	*reserved = current
	return true
}

// errReadBufferBudget reports that other mini-protocols on this connection
// already hold its reassembly allowance.
func (p *Protocol) errReadBufferBudget(size int) error {
	budget := 0
	if p.config.Muxer != nil {
		budget = p.config.Muxer.ReadBufferBudget()
	}
	return fmt.Errorf(
		"%s: connection read buffer budget exhausted reassembling"+
			" %d bytes (connection limit %d bytes)",
		p.config.Name,
		size,
		budget,
	)
}

func (p *Protocol) addPendingPipelinedRequest() {
	p.pendingBytesMu.Lock()
	p.pendingPipelinedRequests++
	p.signalAdmissionChangedLocked()
	p.pendingBytesMu.Unlock()
}

// signalAdmissionChangedLocked wakes an inbound snapshot wait. The caller
// must hold pendingBytesMu.
func (p *Protocol) signalAdmissionChangedLocked() {
	lockcheck.Held(&p.pendingBytesMu)
	if p.admissionChangedChan != nil {
		close(p.admissionChangedChan)
		p.admissionChangedChan = nil
	}
}

func (p *Protocol) admissionChanged() <-chan struct{} {
	p.pendingBytesMu.Lock()
	defer p.pendingBytesMu.Unlock()
	if p.admissionChangedChan == nil {
		p.admissionChangedChan = make(chan struct{})
	}
	return p.admissionChangedChan
}

// newInboundSnapshotWait returns a wait that blocks until the admission
// inputs change, and reports false if the protocol is stopping. Create it
// before the first check of those inputs, so that a change made between a
// check and the wait is not missed.
func (p *Protocol) newInboundSnapshotWait() func() bool {
	changed := p.admissionChanged()
	return func() bool {
		select {
		case <-p.stopChan:
			return false
		case <-p.sendDoneChan:
			return false
		case <-p.muxerDoneChan:
			return false
		case <-changed:
			changed = p.admissionChanged()
			return true
		}
	}
}

type inboundAdmission struct {
	reservedPipelinedReply bool
}

type inboundAdmissionResult int

const (
	inboundAdmissionDenied inboundAdmissionResult = iota
	inboundAdmissionGranted
	inboundAdmissionWait
)

func (p *Protocol) reserveInboundAdmission(
	messageType uint,
	initialState State,
	initialGeneration uint64,
	hadUnreservedPipelinedRequest bool,
) (State, inboundAdmission, inboundAdmissionResult) {
	p.currentStateMu.Lock()
	defer p.currentStateMu.Unlock()
	state := p.currentState
	generation := p.currentStateGeneration
	entry, ok := p.config.StateMap[state]
	if !ok {
		return state, inboundAdmission{}, inboundAdmissionDenied
	}
	switch p.agencyHolderFor(entry) {
	case agencyPeer:
		initialEntry, initialStateKnown := p.config.StateMap[initialState]
		continuesPeerAgency := initialStateKnown &&
			generation == initialGeneration+1 &&
			p.agencyHolderFor(initialEntry) == agencyPeer
		// A message that queued behind an earlier one while the peer held
		// agency may be pipelined behind it. Once that earlier message's
		// round trip passes through a local-agency state declaring the type,
		// the message would have been admitted there, so it carries over to
		// the peer-agency state the round trip ends in. The same holds when
		// the message started arriving in that local-agency state itself
		// (equal generations) and our reply ended it before admission.
		typeGeneration, declared := p.pipelinedTypeGenerations[messageType]
		pipelinedAcrossRoundTrip := declared &&
			typeGeneration >= initialGeneration
		if generation != initialGeneration &&
			!continuesPeerAgency &&
			!pipelinedAcrossRoundTrip &&
			!hadUnreservedPipelinedRequest {
			return state, inboundAdmission{}, inboundAdmissionDenied
		}
		if !p.peerAgencyReserved {
			p.peerAgencyReserved = true
			return state, inboundAdmission{}, inboundAdmissionGranted
		}
		// The admitted message can leave agency with the peer, as each Block
		// does while BlockFetch is streaming. Wait for that transition instead
		// of charging the continuation to a later pipelined request.
		return state, inboundAdmission{}, inboundAdmissionWait
	case agencyLocal:
		for _, pipelinedMessageType := range entry.PipelinedMessageTypes {
			if uint(pipelinedMessageType) == messageType {
				return state, inboundAdmission{}, inboundAdmissionGranted
			}
		}
		if !hadUnreservedPipelinedRequest {
			return state, inboundAdmission{}, inboundAdmissionDenied
		}
		if p.reservePipelinedReply() {
			return state, inboundAdmission{
				reservedPipelinedReply: true,
			}, inboundAdmissionGranted
		}
		return state, inboundAdmission{}, inboundAdmissionDenied
	case agencyNeither:
		return state, inboundAdmission{}, inboundAdmissionDenied
	default:
		return state, inboundAdmission{}, inboundAdmissionDenied
	}
}

func (p *Protocol) reservePipelinedReply() bool {
	p.pendingBytesMu.Lock()
	defer p.pendingBytesMu.Unlock()
	if p.pendingPipelinedReplies >= p.pendingPipelinedRequests {
		return false
	}
	p.pendingPipelinedReplies++
	return true
}

// currentInboundSnapshot reports the state, its generation, whether a
// pipelined request still lacks a reserved reply, and whether an admitted
// pipelined reply has yet to apply its transition and release its reservation.
func (p *Protocol) currentInboundSnapshot() (State, uint64, bool, bool) {
	p.currentStateMu.RLock()
	defer p.currentStateMu.RUnlock()
	p.pendingBytesMu.Lock()
	defer p.pendingBytesMu.Unlock()
	return p.currentState,
		p.currentStateGeneration,
		p.pendingPipelinedReplies < p.pendingPipelinedRequests,
		p.pendingPipelinedReplies > 0
}

// waitForInboundSnapshot snapshots the state a new message is admitted
// against. A message that follows an admitted pipelined reply can be that
// reply's own continuation, but the reply's deferred transition has not run
// yet, so a snapshot taken now would bind the message to the pre-transition
// generation and later deny it. Wait until no reply is unresolved while no
// unreserved request could claim the message. The read loop is the only
// reserver of replies, so the wait only ends by resolution, never by a new
// reservation.
func (p *Protocol) waitForInboundSnapshot(
	wait func() bool,
) (State, uint64, bool, bool) {
	for {
		state, generation, hadUnreserved, awaitingReply := p.currentInboundSnapshot()
		if hadUnreserved || !awaitingReply {
			return state, generation, hadUnreserved, true
		}
		if !wait() {
			return State{}, 0, false, false
		}
	}
}

func (p *Protocol) releasePipelinedReplyAdmission() {
	p.pendingBytesMu.Lock()
	if p.pendingPipelinedReplies > 0 {
		p.pendingPipelinedReplies--
		p.signalAdmissionChangedLocked()
	}
	p.pendingBytesMu.Unlock()
}

func (p *Protocol) waitForInboundAdmission(
	messageType uint,
	initialState State,
	generation uint64,
	hadUnreservedPipelinedRequest bool,
) (State, inboundAdmission, inboundAdmissionResult, bool) {
	// This wait polls rather than waking on the transition. Waking at once
	// lets replies reach their handlers faster than chain-sync's separate
	// request loop refills its pipeline window, which then drains mid-sync.
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	return p.waitForInboundAdmissionWithWait(
		messageType,
		initialState,
		generation,
		hadUnreservedPipelinedRequest,
		func() bool {
			select {
			case <-p.stopChan:
				return false
			case <-p.sendDoneChan:
				return false
			case <-p.muxerDoneChan:
				return false
			case <-poll.C:
				return true
			}
		},
	)
}

func (p *Protocol) waitForInboundAdmissionWithWait(
	messageType uint,
	initialState State,
	generation uint64,
	hadUnreservedPipelinedRequest bool,
	wait func() bool,
) (State, inboundAdmission, inboundAdmissionResult, bool) {
	state, admission, result := p.reserveInboundAdmission(
		messageType,
		initialState,
		generation,
		hadUnreservedPipelinedRequest,
	)
	if result != inboundAdmissionWait {
		return state, admission, result, false
	}
	for {
		if !wait() {
			return State{}, inboundAdmission{}, inboundAdmissionDenied, true
		}
		state, admission, result = p.reserveInboundAdmission(
			messageType,
			initialState,
			generation,
			hadUnreservedPipelinedRequest,
		)
		if result != inboundAdmissionWait {
			return state, admission, result, false
		}
	}
}

func (p *Protocol) pendingMessageByteLimit(state State) int {
	if entry, ok := p.config.StateMap[state]; ok {
		return entry.PendingMessageByteLimit
	}
	return 0
}

// pendingReceiveBudget returns the most received-but-unhandled message bytes
// the read loop admits while state is active: the state's
// PendingReceiveByteBudget, or its PendingMessageByteLimit when it declares
// no budget. Zero means unbounded.
func (p *Protocol) pendingReceiveBudget(state State) int {
	entry, ok := p.config.StateMap[state]
	if !ok {
		return 0
	}
	if entry.PendingReceiveByteBudget > 0 {
		return entry.PendingReceiveByteBudget
	}
	return entry.PendingMessageByteLimit
}

func (p *Protocol) stateHasNoAgency(state State) bool {
	entry, ok := p.config.StateMap[state]
	return ok && entry.Agency == AgencyNone
}

// messageEndsProtocol reports whether every transition a message of msgType
// can take from state leads to a state with no agency. It reads only the
// transition table: a transition's MatchFunc may have side effects and belongs
// to the state loop.
func (p *Protocol) messageEndsProtocol(state State, msgType uint8) bool {
	found := false
	for _, transition := range p.config.StateMap[state].Transitions {
		if transition.MsgType != msgType {
			continue
		}
		if !p.stateHasNoAgency(transition.NewState) {
			return false
		}
		found = true
	}
	return found
}

// appendSegment bounds readBuffer before it grows. The per-protocol cap
// decides "too big" and is therefore checked first: the connection-wide
// allowance is the largest registered cap, so reserving first would report
// contention against a message that simply exceeds this protocol's own
// limit. Both checks precede bytes.Buffer.Write, which grows and copies,
// so writing first would take the allocation the allowance exists to
// refuse.
func (p *Protocol) appendSegment(
	readBuffer *bytes.Buffer,
	payload []byte,
	reserved *int,
) error {
	pendingLen := readBuffer.Len() + len(payload)
	if pendingLen > p.config.maxReadBufferSize() {
		return fmt.Errorf(
			"%s: read buffer exceeded maximum size (%d bytes)",
			p.config.Name,
			pendingLen,
		)
	}
	targetCapacity := readBuffer.Cap()
	if len(payload) > readBuffer.Available() {
		targetCapacity *= 2
		if targetCapacity < pendingLen {
			targetCapacity = pendingLen
		}
		if targetCapacity > p.config.maxReadBufferSize() {
			targetCapacity = p.config.maxReadBufferSize()
		}
	}
	if !p.reserveReadBuffer(targetCapacity, reserved) {
		return p.errReadBufferBudget(targetCapacity)
	}
	if len(payload) > readBuffer.Available() {
		retained := make([]byte, pendingLen, targetCapacity)
		copy(retained, readBuffer.Bytes())
		copy(retained[readBuffer.Len():], payload)
		*readBuffer = *bytes.NewBuffer(retained)
		return nil
	}
	readBuffer.Write(payload)
	return nil
}

func consumeReadBuffer(
	readBuffer *bytes.Buffer,
	messageLength int,
) (*bytes.Buffer, bool, bool) {
	if messageLength >= readBuffer.Len() {
		return bytes.NewBuffer(nil), false, false
	}
	readBuffer.Next(messageLength)
	if readBuffer.Cap() <= 2*readBuffer.Len() {
		return readBuffer, true, false
	}
	retained := make([]byte, readBuffer.Len())
	copy(retained, readBuffer.Bytes())
	return bytes.NewBuffer(retained), true, true
}

func (p *Protocol) readLoop() {
	defer p.recoverLoop("read loop")
	leftoverData := false
	readBuffer := bytes.NewBuffer(nil)
	// carryOnExit is set when this loop stops reading because the role is
	// about to restart. Data it has read but not processed then belongs to
	// the next instance, see StopForRestart.
	carryOnExit := false
	defer func() {
		if (carryOnExit || p.restarting.Load()) && readBuffer.Len() > 0 {
			p.carriedIngress = bytes.Clone(readBuffer.Bytes())
		}
		p.restartMu.Lock()
		p.readExited = true
		finish := p.finishCarry
		p.restartMu.Unlock()
		if finish != nil {
			finish(p.carriedIngress)
		}
	}()
	scanner := messageScanner{}
	peerAgencyChecked := false
	var messageState State
	var messageGeneration uint64
	var messageHadUnreservedPipelinedRequest bool
	messageStateSet := false
	var admission inboundAdmission
	// Bytes this protocol holds against the connection-wide reassembly
	// allowance. The per-protocol cap below bounds one mini-protocol; this
	// is what keeps every mini-protocol on the connection bounded together.
	reserved := 0
	defer func() {
		if p.config.Muxer != nil && reserved > 0 {
			p.config.Muxer.ReleaseReadBuffer(reserved)
		}
	}()
	consumeMessage := func(messageLength int) {
		readBuffer, leftoverData, _ = consumeReadBuffer(
			readBuffer,
			messageLength,
		)
		scanner = messageScanner{}
		peerAgencyChecked = false
		messageStateSet = false
		messageGeneration = 0
		messageHadUnreservedPipelinedRequest = false
		admission = inboundAdmission{}
		_ = p.reserveReadBuffer(readBuffer.Cap(), &reserved)
	}
	waitForPendingBudget := func(budget, msgLen int, account bool) bool {
		for {
			p.pendingBytesMu.Lock()
			if p.pendingRecvBytes+msgLen <= budget ||
				p.pendingRecvBytes == 0 {
				if account {
					p.pendingRecvBytes += msgLen
				}
				p.pendingBytesMu.Unlock()
				return true
			}
			p.pendingBytesMu.Unlock()
			select {
			case <-p.stopChan:
				return false
			case <-p.muxerDoneChan:
				return false
			case <-p.recvConsumedChan:
			}
		}
	}
	if len(p.handoverIngress) > 0 {
		handover := p.handoverIngress
		p.handoverIngress = nil
		if err := p.appendSegment(readBuffer, handover, &reserved); err != nil {
			p.SendError(err)
			return
		}
		leftoverData = true
	}
	for {
		// Don't grab the next segment from the muxer if we still have data in the buffer
		if !leftoverData {
			// Wait for segment
			select {
			case <-p.stopChan:
				return
			case <-p.sendDoneChan:
				// Break out of receive loop if we're shutting down
				return
			case <-p.muxerDoneChan:
				return
			case segment, ok := <-p.muxerRecvChan:
				if !ok {
					return
				}
				if err := p.appendSegment(
					readBuffer, segment.Payload, &reserved,
				); err != nil {
					p.SendError(err)
					return
				}
			}
			// Batch segments already queued by the muxer before scanning,
			// at most maxSegmentsPerBatch of them. The muxer refills
			// muxerRecvChan from its own ingress queue as fast as this loop
			// drains it, so draining until the channel is empty can pull a
			// whole backlog of complete messages into readBuffer at once and
			// exceed the cap that bounds a single message.
		drainQueued:
			for range maxSegmentsPerBatch {
				select {
				case <-p.stopChan:
					return
				case <-p.sendDoneChan:
					return
				case <-p.muxerDoneChan:
					return
				case segment, ok := <-p.muxerRecvChan:
					if !ok {
						return
					}
					if err := p.appendSegment(
						readBuffer, segment.Payload, &reserved,
					); err != nil {
						p.SendError(err)
						return
					}
				default:
					break drainQueued
				}
			}
		}
		leftoverData = false
		// Check for zero-byte read before attempting to decode
		if readBuffer.Len() == 0 {
			// This can happen when the remote host closes the connection unexpectedly
			// or sends an empty segment payload.
			// Don't report an error if we're in the Done state (AgencyNone) or initial state,
			// as this is expected behavior when the remote client gracefully stopped the protocol.
			if !p.IsInTerminalOrIdleState() {
				p.SendError(
					fmt.Errorf(
						"%s: received zero-byte read, connection may have been closed",
						p.config.Name,
					),
				)
			}
			// Nothing reads the muxer receiver once this loop returns, so
			// stop the protocol to unregister it.
			p.stop(false)
			return
		}
		var scanResult messageScanResult
		incomplete := false
		terminalMessage := false
		for {
			var err error
			state := p.getCurrentState()
			if messageStateSet {
				state = messageState
			}
			limit := p.pendingMessageByteLimit(state)
			scanResult, err = scanner.scan(readBuffer.Bytes(), limit)
			if err != nil {
				p.SendError(
					fmt.Errorf("%s: decode error: %w", p.config.Name, err),
				)
				return
			}
			if scanResult.started && !messageStateSet {
				var snapshotted bool
				messageState,
					messageGeneration,
					messageHadUnreservedPipelinedRequest,
					snapshotted = p.waitForInboundSnapshot(
					p.newInboundSnapshotWait(),
				)
				if !snapshotted {
					return
				}
				messageStateSet = true
			}
			if scanResult.hasMessageType && !peerAgencyChecked {
				var result inboundAdmissionResult
				var stopped bool
				messageState, admission, result, stopped = p.waitForInboundAdmission(
					scanResult.messageType,
					messageState,
					messageGeneration,
					messageHadUnreservedPipelinedRequest,
				)
				if stopped {
					return
				}
				terminalMessage = p.stateHasNoAgency(messageState)
				if result != inboundAdmissionGranted && !terminalMessage {
					p.SendError(fmt.Errorf(
						"%s: received message type %d without peer agency, an "+
							"allowed pipelined message, or an outstanding pipelined request "+
							"in state %s",
						p.config.Name,
						scanResult.messageType,
						messageState,
					))
					return
				}
				peerAgencyChecked = true
				continue
			}
			if messageStateSet {
				terminalMessage = p.stateHasNoAgency(messageState)
			}
			if scanResult.oversized {
				size := scanResult.messageLength
				if size <= limit {
					size = limit + 1
				}
				p.SendError(fmt.Errorf(
					"%s: received oversized message (at least %d bytes) "+
						"exceeding limit (%d bytes)",
					p.config.Name,
					size,
					limit,
				))
				return
			}
			if !scanResult.complete {
				incomplete = true
			}
			break
		}
		if incomplete {
			if p.config.MessageIncompleteFunc != nil {
				p.config.MessageIncompleteFunc()
			}
			continue
		}
		if scanResult.messageLength == 0 || !scanResult.hasMessageType {
			// This can happen when the remote host closes the connection unexpectedly
			// and we receive a segment that decodes to an empty array.
			// Don't report an error if we're in the Done state (AgencyNone) or initial state,
			// as this is expected behavior when the remote client gracefully stopped the protocol.
			if !p.IsInTerminalOrIdleState() {
				p.SendError(
					fmt.Errorf(
						"%s: received empty message (zero bytes read or empty CBOR array), connection may have been closed",
						p.config.Name,
					),
				)
			}
			// As above, unregister the receiver this loop stops reading.
			p.stop(false)
			return
		}
		msgData := readBuffer.Bytes()[:scanResult.messageLength]
		msgLen := len(msgData)
		limit := p.pendingMessageByteLimit(messageState)
		if limit > 0 && msgLen > limit {
			p.SendError(fmt.Errorf(
				"%s: received oversized message (%d bytes) exceeding limit (%d bytes)",
				p.config.Name,
				msgLen,
				limit,
			))
			return
		}
		if terminalMessage {
			if p.config.Role == ProtocolRoleServer {
				// A server restarts after the client ends the protocol, and
				// what follows is the client's next run. Leave it, this
				// message included, for the next instance.
				carryOnExit = true
				return
			}
			// Drain trailing messages after termination without dispatching them.
			consumeMessage(scanResult.messageLength)
			continue
		}
		// Explicit receive budgets can wait for slow consumers. Wait before
		// decoding so the decoded message is not retained outside the budget.
		explicitBudget := p.config.StateMap[messageState].PendingReceiveByteBudget
		if explicitBudget > 0 &&
			!waitForPendingBudget(explicitBudget, msgLen, false) {
			return
		}
		msg, err := p.config.MessageFromCborFunc(
			scanResult.messageType,
			msgData,
		)
		if err != nil {
			p.SendError(err)
			return
		}
		if msg == nil {
			p.SendError(fmt.Errorf(
				"%s: received unknown message type: %d",
				p.config.Name,
				scanResult.messageType,
			))
			return
		}
		if explicitBudget == 0 {
			// Keep message-size-limit accounting after decoding, preserving
			// the ordering of protocols without an explicit receive budget.
			if budget := p.pendingReceiveBudget(messageState); budget > 0 {
				if !waitForPendingBudget(budget, msgLen, true) {
					return
				}
			} else {
				p.pendingBytesMu.Lock()
				p.pendingRecvBytes += msgLen
				p.pendingBytesMu.Unlock()
			}
		} else {
			// Only recvLoop can reduce pending bytes between the wait and
			// this accounting, so the admitted message still fits.
			p.pendingBytesMu.Lock()
			p.pendingRecvBytes += msgLen
			p.pendingBytesMu.Unlock()
		}
		if p.config.MessageReceivedFunc != nil {
			p.config.MessageReceivedFunc(msg)
		}
		// Prefer stopping over queueing, so a message read while the
		// protocol is being replaced stays in the buffer for the next
		// instance instead of reaching this one's receive queue.
		select {
		case <-p.stopChan:
			return
		default:
		}
		// Add message to receive queue (blocking with shutdown checks)
		select {
		case p.recvQueueChan <- inboundMessage{
			message:                msg,
			size:                   msgLen,
			reservedPipelinedReply: admission.reservedPipelinedReply,
		}:
		case <-p.stopChan:
			return
		case <-p.muxerDoneChan:
			return
		}
		consumeMessage(scanResult.messageLength)
		if p.config.Role == ProtocolRoleServer {
			// The message just queued ends the protocol for this instance.
			// The client may already have sent its next run behind it, so
			// stop reading and leave that for the next instance.
			if p.messageEndsProtocol(messageState, msg.Type()) {
				carryOnExit = true
				return
			}
		}
	}
}

func (p *Protocol) recvLoop() {
	defer func() {
		close(p.recvDoneChan)
	}()
	defer p.recoverLoop("receive loop")

	for {
		select {
		case <-p.stopChan:
			return
		case <-p.sendDoneChan:
			// Break out of receive loop if we're shutting down
			return
		case <-p.muxerDoneChan:
			return
		case inbound := <-p.recvQueueChan:
			// A message admitted while this role holds agency, whether a
			// reply to an outstanding pipelined request or a peer-pipelined
			// request, is handled only once the peer holds agency again. Its
			// transition is not valid before then, and handling a pipelined
			// request early would run its callback while the previous request
			// is still unanswered.
			for !p.peerHasAgency() {
				select {
				case <-p.stopChan:
					return
				case <-p.sendDoneChan:
					return
				case <-p.muxerDoneChan:
					return
				case <-p.recvStateChangedChan:
				}
			}
			transitionErr := p.transitionInboundState(
				inbound.message,
				inbound.reservedPipelinedReply,
			)
			// A successful transition returned the reply's reservation
			// itself; only a failed one leaves it to release here.
			if inbound.reservedPipelinedReply && transitionErr != nil {
				p.releasePipelinedReplyAdmission()
			}
			if transitionErr != nil {
				if errors.Is(transitionErr, ErrProtocolShuttingDown) {
					return
				}
				p.SendError(fmt.Errorf(
					"%s: error handling message: %w",
					p.config.Name,
					transitionErr,
				))
				return
			}
			err := p.config.MessageHandlerFunc(inbound.message)
			select {
			case p.handlerDoneChan <- struct{}{}:
			case <-p.stopChan:
				return
			case <-p.doneChan:
				return
			}
			if err != nil {
				if errors.Is(err, ErrProtocolShuttingDown) {
					// Graceful shutdown in progress
					return
				}
				p.SendError(err)
				return
			}
			// After handling, decrement pendingRecvBytes by the actual message size.
			p.pendingBytesMu.Lock()
			p.pendingRecvBytes -= inbound.size
			if p.pendingRecvBytes < 0 {
				p.pendingRecvBytes = 0
			}
			p.pendingBytesMu.Unlock()
			// readLoop is the only waiter, and it rechecks the budget after
			// each token, so one buffered token is enough.
			select {
			case p.recvConsumedChan <- struct{}{}:
			default:
			}
		}
	}
}

func (p *Protocol) stateLoop(ch <-chan protocolStateTransition) {
	defer p.recoverLoop("state loop")
	var transitionTimer *time.Timer
	var initialStateSet bool
	// handling is set while recvLoop runs MessageHandlerFunc for a received
	// message. A state's timeout bounds only the wait for the peer, as the
	// reference driver applies it around recvMessage alone, and recvLoop
	// cannot take the peer's next message until the handler returns. So no
	// timer is armed meanwhile, whether the state was entered by that
	// message or by one the handler sent; the current state's timer is
	// armed when the handler returns.
	var handling bool

	armTimeout := func(s State) {
		entry := p.config.StateMap[s]
		timeout := entry.Timeout
		if entry.TimeoutFunc != nil {
			timeout = entry.TimeoutFunc()
		}
		if timeout > 0 {
			transitionTimer = time.NewTimer(timeout)
		}
	}

	setState := func(
		s State,
		consumesPipelinedReply bool,
		consumesPipelinedRequest bool,
	) {
		// Disable any previous state transition timer
		if transitionTimer != nil && !transitionTimer.Stop() {
			<-transitionTimer.C
		}
		transitionTimer = nil

		// Publish the state and send readiness atomically for sendLoop. The
		// receive loop treats its state-change signal only as a wakeup and
		// rechecks the current state before handling each queued message.
		p.currentStateMu.Lock()
		p.currentState = s
		// Absent on a Protocol not built by New.
		if p.stateChangedChan != nil {
			close(p.stateChangedChan)
		}
		p.stateChangedChan = make(chan struct{})
		if initialStateSet {
			p.currentStateGeneration++
			p.peerAgencyReserved = false
			p.pendingBytesMu.Lock()
			// A consumed reply gives back its reservation here, in the same
			// critical section as its transition. Returning it afterwards
			// lets a transition of our own land in between, count the
			// consumed reply as still pending, and reserve peer agency for a
			// reply that never arrives, stalling every later reply.
			if consumesPipelinedReply && p.pendingPipelinedReplies > 0 {
				p.pendingPipelinedReplies--
			}
			if consumesPipelinedRequest ||
				p.agencyHolderFor(p.config.StateMap[s]) == agencyPeer {
				if consumesPipelinedRequest && p.pendingPipelinedRequests > 0 {
					p.pendingPipelinedRequests--
				}
				p.peerAgencyReserved = p.pendingPipelinedReplies > 0
			}
			p.pendingBytesMu.Unlock()
		}
		skipTimeout := false
		switch p.agencyHolderFor(p.config.StateMap[s]) {
		case agencyLocal:
			// A state's timeout bounds the wait for the peer's message, as
			// the reference driver applies it only when receiving. The side
			// holding agency is never timed: a slow local callback must not
			// make this side time itself out.
			skipTimeout = true
			for _, msgType := range p.config.StateMap[s].PipelinedMessageTypes {
				if p.pipelinedTypeGenerations == nil {
					p.pipelinedTypeGenerations = make(map[uint]uint64)
				}
				p.pipelinedTypeGenerations[uint(msgType)] = p.currentStateGeneration
			}
			select {
			case p.sendReadyChan <- true:
			default:
			}
		case agencyPeer:
		case agencyNeither:
			skipTimeout = true
		}
		p.pendingBytesMu.Lock()
		p.signalAdmissionChangedLocked()
		p.pendingBytesMu.Unlock()
		p.currentStateMu.Unlock()
		select {
		case p.recvStateChangedChan <- struct{}{}:
		default:
		}

		if skipTimeout || handling {
			return
		}

		// Don't activate timeouts on initial protocol state unless explicitly
		// enabled by the protocol owner.
		if !initialStateSet && !p.config.InitialStateTimeout {
			return
		}

		armTimeout(s)
	}
	getTimerChan := func() <-chan time.Time {
		if transitionTimer == nil {
			return nil
		}
		return transitionTimer.C
	}

	// Set initial state
	setState(p.config.InitialState, false, false)
	initialStateSet = true

	for {
		select {
		case <-p.stopChan:
			// Disable any previous state transition timer, as they are no longer needed
			if transitionTimer != nil && !transitionTimer.Stop() {
				<-transitionTimer.C
			}
			return
		case t := <-ch:
			nextState, err := p.nextState(p.getCurrentState(), t.msg)
			if err != nil {
				t.errorChan <- fmt.Errorf(
					"%s: error handling protocol state transition: %w",
					p.config.Name,
					err,
				)

				// It is the responsibility of the caller to initiate the shutdown of the protocol,
				// so the state handler should keep running to ensure other state transitions
				// requesters do not encounter a deadlock
				continue
			}

			if t.startsHandler {
				handling = true
			}
			setState(
				nextState,
				t.consumesPipelinedReply,
				t.consumesPipelinedRequest,
			)
			t.errorChan <- nil

		case <-p.handlerDoneChan:
			handling = false
			s := p.getCurrentState()
			if transitionTimer == nil &&
				p.agencyHolderFor(p.config.StateMap[s]) == agencyPeer {
				armTimeout(s)
			}

		case <-getTimerChan():
			transitionTimer = nil

			p.SendError(
				fmt.Errorf(
					"%s: timeout waiting on transition from protocol state %s",
					p.config.Name,
					p.getCurrentState(),
				),
			)

		case <-p.doneChan:
			// Disable any previous state transition timer, as they are no longer needed
			if transitionTimer != nil && !transitionTimer.Stop() {
				<-transitionTimer.C
			}
			return
		}
	}
}

func (p *Protocol) nextState(currentState State, msg Message) (State, error) {
	for _, transition := range p.config.StateMap[currentState].Transitions {
		if transition.MsgType == msg.Type() {
			if transition.MatchFunc != nil {
				// Skip item if match function returns false
				if !transition.MatchFunc(p.config.StateContext, msg) {
					continue
				}
			}
			return transition.NewState, nil
		}
	}

	return State{}, fmt.Errorf(
		"message %T not allowed in current protocol state %s",
		msg,
		currentState,
	)
}

func (p *Protocol) peerHasAgency() bool {
	entry, ok := p.config.StateMap[p.getCurrentState()]
	return ok && p.agencyHolderFor(entry) == agencyPeer
}

func (p *Protocol) transitionState(msg Message) error {
	return p.requestStateTransition(msg, false, false, false)
}

// transitionInboundState applies a received message's transition. Its
// MessageHandlerFunc runs next, so the state timer stays unarmed until the
// caller reports the handler's return on handlerDoneChan.
func (p *Protocol) transitionInboundState(
	msg Message,
	consumesPipelinedReply bool,
) error {
	return p.requestStateTransition(msg, consumesPipelinedReply, false, true)
}

func (p *Protocol) transitionPipelinedRequestState(msg Message) error {
	return p.requestStateTransition(msg, false, true, false)
}

func (p *Protocol) requestStateTransition(
	msg Message,
	consumesPipelinedReply bool,
	consumesPipelinedRequest bool,
	startsHandler bool,
) error {
	errorChan := make(chan error, 1)
	select {
	case <-p.stopChan:
		return ErrProtocolShuttingDown
	case <-p.doneChan:
		return ErrProtocolShuttingDown
	case p.stateTransitionChan <- protocolStateTransition{
		msg:                      msg,
		consumesPipelinedReply:   consumesPipelinedReply,
		consumesPipelinedRequest: consumesPipelinedRequest,
		startsHandler:            startsHandler,
		errorChan:                errorChan,
	}:
	}

	select {
	case err := <-errorChan:
		return err
	case <-p.stopChan:
		return ErrProtocolShuttingDown
	case <-p.doneChan:
		return ErrProtocolShuttingDown
	}
}
