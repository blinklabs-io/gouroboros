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

// Package muxer implements the muxer/demuxer that allows multiple mini-protocols to run
// over a single connection.
//
// It's not generally intended for this package to be used outside of this library, but it's
// possible to use it to do more advanced things than the library interface allows for.
package muxer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
)

// Magic number chosen to represent unknown protocols
const ProtocolUnknown uint16 = 0xabcd

// defaultSegmentReadTimeout is the default maximum time to wait for the next
// segment before closing the connection. This is meant to prevent
// slowloris-style DoS attacks against an untrusted remote peer.
//
// This is a gouroboros-specific implementation choice, not a requirement of
// the Ouroboros Network Specification: the spec's Multiplexing chapter
// defines no timeout at the mux/transport layer at all, and per-protocol
// timeouts are instead specified individually, per state, in each
// mini-protocol's own chapter. LocalStateQuery's own timeout table
// (section 3.13.4) reads "No timeouts" -- a large query is expected to be
// able to take an arbitrarily long time. The real ouroboros-network
// (Haskell) implementation matches this: its own mux-level SDU timeout (30s)
// only bounds an already-in-progress segment read (a minimum-bandwidth
// guard), never how long a peer may take before replying at all, and it is
// not applied at all on local Unix-domain-socket connections -- exactly the
// transport LocalStateQuery normally uses. Applying a fixed, unconditional
// deadline to every connection (as this constant did on its own, with no
// way to disable it) killed legitimate, still-computing LocalStateQuery
// replies that the spec says must not be timed out. See
// WithMuxerSegmentReadTimeout to override or disable this for a connection
// known to be a trusted NtC channel.
const defaultSegmentReadTimeout = 120 * time.Second

// segmentWriteTimeout is the maximum time to wait for a complete segment
// write. The deadline is refreshed for every segment so long-lived healthy
// connections are not killed by one absolute connection deadline.
const segmentWriteTimeout = 2 * time.Minute

// DefaultIngressLimit is the ingress limit a receiver gets when it is
// registered with RegisterProtocol and no limit is set for it with
// SetIngressLimit. It is not a specification value: it matches the default
// size of the largest message a mini-protocol will reassemble, so a receiver
// registered directly on the muxer is bounded somewhere. The protocol
// package sets each mini-protocol's own limit as it registers.
const DefaultIngressLimit = 16 * 1024 * 1024 // 16MB

// DefaultIngressBudget is the connection-wide ingress budget a muxer starts
// with: the retained cost of segments received and not yet delivered to their
// protocols. The cost includes each payload allocation, Segment, and queue
// entry. The Ouroboros Network Specification does not mandate an aggregate
// figure, so this is an implementation bound. It stops many individually
// bounded queues, including queues of tiny segments, from adding up to an
// unbounded total. A protocol that solicits more than its ordinary limit
// extends the budget by the excess for as long as it has asked for it (see
// SetIngressBudgetExtension).
const DefaultIngressBudget = 64 * 1024 * 1024 // 64MB

// ErrIngressOverflow is reported when the segment payload queued for one
// protocol role would exceed its ingress limit, or when the retained cost of
// queued segments across every protocol role would exceed the connection's
// ingress budget. The muxer stops with this error rather than waiting, because
// its read loop is shared by every protocol on the connection, unless
// backpressure is enabled for that protocol role (see SetIngressBackpressure).
var ErrIngressOverflow = errors.New(
	"muxer: protocol ingress exceeded an ingress limit",
)

// errSegmentChannelClosed marks ingress arriving for a receiver that has
// already been unregistered; the muxer read loop drops it silently rather
// than treating it as a protocol violation.
var errSegmentChannelClosed = errors.New("segment channel closed")

// errSenderStopped marks a segment abandoned because its protocol role was
// unregistered or suspended while it waited for its turn to write.
var errSenderStopped = errors.New("protocol sender stopped")

// errMuxerStopping marks ingress abandoned because the muxer is stopping
// while the read loop waited for room under backpressure.
var errMuxerStopping = errors.New("muxer stopping")

// DiffusionMode is an enum for the valid muxer diffusion modes
type DiffusionMode int

// Diffusion modes
const (
	DiffusionModeNone                  DiffusionMode = 0 // Default (invalid) diffusion mode
	DiffusionModeInitiator             DiffusionMode = 1 // Initiator-only (client) diffusion mode
	DiffusionModeResponder             DiffusionMode = 2 // Responder-only (server) diffusion mode
	DiffusionModeInitiatorAndResponder DiffusionMode = 3 // Initiator and responder (full duplex) mode
)

// handshakeProtocolId is the handshake mini-protocol, which runs before the
// muxer is started.
const handshakeProtocolId = 0

// otherRole returns the role at the other end of a mini-protocol.
func otherRole(role ProtocolRole) ProtocolRole {
	if role == ProtocolRoleInitiator {
		return ProtocolRoleResponder
	}
	return ProtocolRoleInitiator
}

// ProtocolRole is an enum of the protocol roles
type ProtocolRole uint

// Protocol roles
const (
	ProtocolRoleNone      ProtocolRole = 0 // Default (invalid) protocol role
	ProtocolRoleInitiator ProtocolRole = 1 // Initiator (client) protocol role
	ProtocolRoleResponder ProtocolRole = 2 // Responder (server) protocol role
)

// Muxer wraps a connection to allow running multiple mini-protocols over a single connection
type Muxer struct {
	errorChan   chan error
	conn        net.Conn
	egress      egress
	startChan   chan struct{}
	startedChan chan struct{}
	onceStart   sync.Once
	parkedChan  chan struct{}
	onceParked  sync.Once
	// parkMutex orders closing parkedChan against closing doneChan and
	// against Start and StartOnce, so parkedChan is never closed once the
	// muxer has begun to stop or a start has been issued.
	parkMutex sync.Mutex
	doneChan  chan bool
	waitGroup sync.WaitGroup
	// waitGroupMutex serializes RegisterProtocol, which adds to waitGroup,
	// with fenceRegistrations, which precedes waitGroup.Wait.
	waitGroupMutex  sync.Mutex
	protocolSenders map[uint16]map[ProtocolRole]*segmentSender
	// protocolSenderTails holds the latest sender of each role until its
	// goroutine ends, whether or not the role is still registered, so the
	// next registration can wait for it.
	protocolSenderTails map[uint16]map[ProtocolRole]*segmentSender
	protocolReceivers   map[uint16]map[ProtocolRole]*segmentChannel
	protocolTombstones  map[uint16]map[ProtocolRole]struct{}
	// protocolReceiversMutex guards protocolSenders, protocolSenderTails,
	// protocolReceivers and protocolTombstones.
	protocolReceiversMutex sync.Mutex
	diffusionMode          atomic.Int64
	onceStop               sync.Once
	// cleanupDone is closed by the cleanup goroutine once the read loop,
	// the forwarders and the senders have returned and errorChan is
	// closed; Stop waits for it.
	cleanupDone chan struct{}
	// callbackCtx is the context returned by CallbackContext. Its value
	// under callbackOwnerKey is this muxer.
	callbackCtx context.Context
	// segmentReadTimeout bounds how long the read loop waits for the next
	// segment before closing the connection. <= 0 disables the deadline
	// entirely (no timeout, matching real cardano-node's own behavior on a
	// trusted local/NtC connection). See defaultSegmentReadTimeout's doc
	// comment for the full rationale.
	segmentReadTimeout time.Duration
	// readBufferMu guards readBufferBudget and readBufferUsed.
	readBufferMu sync.Mutex
	// readBufferBudget is the total bytes every mini-protocol on this
	// connection may hold in an incomplete-message reassembly buffer at
	// once. Each mini-protocol caps its own buffer independently, so
	// without this the connection's exposure is that cap times the number
	// of registered protocol roles -- 16 on a full-duplex node-to-node
	// connection. Zero means unmetered, which is what a Muxer with no
	// registered protocol has.
	readBufferBudget int
	// readBufferUsed is the portion of readBufferBudget currently reserved.
	readBufferUsed int
	// ingress accounts the payload and retained cost queued across every
	// protocol role on this connection.
	ingress *ingressAccount
	metrics atomic.Pointer[Metrics]
	// protocolLoops tracks the mini-protocol goroutines; see
	// StartProtocolLoops.
	protocolLoops protocolLoops
	// registerHook, when non-nil, runs in RegisterProtocol between its
	// first shutdown check and the insertion of the new receiver. It exists
	// only so a test can run a complete Stop inside that window, which is
	// otherwise a few statements wide. Production code never sets it.
	registerHook func()
}

// Metrics is an optional set of callbacks for observing per-protocol
// ingress, for a consumer to wire to a metrics library of its own choosing.
// The muxer's read loop never waits on a protocol's consumer, so these
// report where waiting happens instead: in each protocol role's own ingress
// queue and delivery. A panic in a callback is recovered and that
// observation is discarded; it does not stop the muxer.
//
// Metrics callbacks may call other muxer methods, including RegisterProtocol
// and UnregisterProtocol. If a callback unregisters a role whose callback is
// already running, receiver shutdown finishes after those callbacks return.
// RegisterProtocol returns nil channels once the muxer is stopping. A
// callback that stops the muxer passes CallbackContext to Stop; any other
// context makes Stop wait for the goroutine running the callback.
type Metrics interface {
	// IngressQueueDepth reports the segment payload bytes received for a
	// protocol role and not yet delivered to its receive channel. It is
	// called with the new depth after every enqueue and every dequeue, one
	// call at a time per protocol role, so the values arrive in order. It
	// runs after that queue's lock is released, but the next enqueue or
	// dequeue waits for it, so an implementation must return promptly. A
	// depth that stays near the protocol's IngressLimit means its consumer is
	// not keeping up.
	IngressQueueDepth(protocolId uint16, protocolRole ProtocolRole, bytes int)
	// IngressDeliveryBlocked reports how long delivery of one segment to a
	// protocol role waited for that protocol to make room in its receive
	// channel. It is called only for deliveries that had to wait. This is
	// the time a slow consumer holds up its own protocol, and only that
	// protocol. It runs on the delivery goroutine.
	IngressDeliveryBlocked(
		protocolId uint16,
		protocolRole ProtocolRole,
		d time.Duration,
	)
	// IngressBackpressure reports how long the read loop stopped reading
	// the connection because a protocol role with backpressure enabled
	// (see Muxer.SetIngressBackpressure) had reached its ingress limit. It
	// is called only for reads that had to wait. Unlike
	// IngressDeliveryBlocked, this wait holds up every protocol on the
	// connection, keep-alive included.
	IngressBackpressure(
		protocolId uint16,
		protocolRole ProtocolRole,
		d time.Duration,
	)
}

// SetMetrics registers optional hooks for observing muxer ingress. It may be
// called at any time, and applies to every event after it returns. A nil
// value removes the hooks.
func (m *Muxer) SetMetrics(metrics Metrics) {
	if metrics == nil {
		m.metrics.Store(nil)
		return
	}
	m.metrics.Store(&metrics)
}

func (m *Muxer) getMetrics() Metrics {
	p := m.metrics.Load()
	if p == nil {
		return nil
	}
	return *p
}

// SetIngressBudget sets the greatest retained cost, in bytes, the muxer will
// hold across every protocol role between reading segments from the connection
// and delivering them to the protocols. The cost includes each payload's
// capacity, Segment object, and queue entry. It bounds the sum of the per-role
// ingress queues, which each have their own payload limit under SetIngressLimit.
// Ingress past the budget stops the muxer with
// ErrIngressOverflow, except for a protocol role with backpressure enabled
// (see SetIngressBackpressure), which pauses the read loop instead. A budget
// of zero or less restores DefaultIngressBudget. It applies from the next
// segment received.
func (m *Muxer) SetIngressBudget(budget int) {
	m.ingress.setBudget(budget)
}

// IngressBudget returns the connection-wide retained-cost budget in bytes: the
// budget set with SetIngressBudget plus every protocol role's extension.
func (m *Muxer) IngressBudget() int {
	return m.ingress.getBudget()
}

// IngressInUse returns the segment payload currently queued across every
// protocol role on the connection.
func (m *Muxer) IngressInUse() int {
	return m.ingress.inUse()
}

// SetIngressBudgetExtension raises the connection's retained-cost budget by
// extra bytes for as long as it is set, on behalf of a registered protocol
// role whose ingress limit is above its ordinary limit. A protocol that
// solicits a large amount of data raises its limit with SetIngressLimit and
// extends the budget by the same excess, leaving the base budget to cover the
// segment overhead of normally framed replies while bounding excessive
// fragmentation. The extension is replaced by each call, a value of zero or
// less clears it, and it ends when the role is unregistered. It reports false
// when the protocol role is not registered.
func (m *Muxer) SetIngressBudgetExtension(
	protocolId uint16,
	protocolRole ProtocolRole,
	extra int,
) bool {
	m.protocolReceiversMutex.Lock()
	defer m.protocolReceiversMutex.Unlock()
	recvChan, ok := m.protocolReceivers[protocolId][protocolRole]
	if !ok {
		return false
	}
	recvChan.setBudgetExtension(extra)
	return true
}

// SetIngressLimit sets the most segment payload, in bytes, the muxer will
// hold for a registered protocol role between reading it from the
// connection and delivering it to the protocol. Ingress past the limit stops
// the muxer with ErrIngressOverflow. It applies from the next segment
// received, and may be changed at any time; a mini-protocol that solicits a
// variable amount of data raises it before soliciting and lowers it once the
// data has been consumed. A limit of zero or less restores
// DefaultIngressLimit. It reports false when the protocol role is not
// registered.
func (m *Muxer) SetIngressLimit(
	protocolId uint16,
	protocolRole ProtocolRole,
	limit int,
) bool {
	m.protocolReceiversMutex.Lock()
	defer m.protocolReceiversMutex.Unlock()
	recvChan, ok := m.protocolReceivers[protocolId][protocolRole]
	if !ok {
		return false
	}
	if limit <= 0 {
		limit = DefaultIngressLimit
	}
	recvChan.setLimit(limit)
	return true
}

// SetIngressBackpressure sets what happens to ingress for a registered
// protocol role past its ingress limit. Disabled, the default, it stops the
// muxer with ErrIngressOverflow. Enabled, the read loop stops reading the
// connection until the protocol has taken enough queued ingress for the next
// segment to fit, so the queue stays within the limit and the peer is slowed
// rather than dropped. The read loop serves every protocol on the
// connection, so while it waits no protocol receives anything; enable it
// only while a protocol has solicited more than it can bound. It reports
// false when the protocol role is not registered.
func (m *Muxer) SetIngressBackpressure(
	protocolId uint16,
	protocolRole ProtocolRole,
	enabled bool,
) bool {
	m.protocolReceiversMutex.Lock()
	defer m.protocolReceiversMutex.Unlock()
	recvChan, ok := m.protocolReceivers[protocolId][protocolRole]
	if !ok {
		return false
	}
	recvChan.setBackpressure(enabled)
	return true
}

// IngressBackpressure reports whether backpressure is enabled for a
// registered protocol role. It reports false when the role is not
// registered.
func (m *Muxer) IngressBackpressure(
	protocolId uint16,
	protocolRole ProtocolRole,
) bool {
	m.protocolReceiversMutex.Lock()
	defer m.protocolReceiversMutex.Unlock()
	recvChan, ok := m.protocolReceivers[protocolId][protocolRole]
	if !ok {
		return false
	}
	recvChan.mu.Lock()
	defer recvChan.mu.Unlock()
	return recvChan.backpressure
}

// IngressLimit returns the ingress limit of a registered protocol role, or
// zero when it is not registered.
func (m *Muxer) IngressLimit(protocolId uint16, protocolRole ProtocolRole) int {
	m.protocolReceiversMutex.Lock()
	defer m.protocolReceiversMutex.Unlock()
	recvChan, ok := m.protocolReceivers[protocolId][protocolRole]
	if !ok {
		return 0
	}
	recvChan.mu.Lock()
	defer recvChan.mu.Unlock()
	return recvChan.limit
}

// RaiseReadBufferBudget raises this connection's message reassembly
// allowance to at least n bytes. Protocols call it as they register, with
// their own read-buffer cap, which makes the connection allowance the
// largest single protocol's cap rather than the sum of all of them. The
// largest message any node-to-node mini-protocol admits is bounded by its
// own pending-message byte limit -- block-fetch's 2,500,000 bytes is the
// largest of those -- so one protocol's default 16MB cap covers every
// legitimate reassembly on the connection with room to spare. A caller that
// needs more headroom raises the cap of the protocol that needs it, which
// raises this allowance with it.
func (m *Muxer) RaiseReadBufferBudget(n int) {
	if n <= 0 {
		return
	}
	m.readBufferMu.Lock()
	defer m.readBufferMu.Unlock()
	if n > m.readBufferBudget {
		m.readBufferBudget = n
	}
}

// ReserveReadBuffer claims n more bytes of this connection's reassembly
// allowance, reporting whether the claim fit. A refused claim means another
// mini-protocol on the same connection is already holding the allowance;
// the caller must fail its protocol rather than retry, since nothing
// guarantees the holder ever completes its message.
func (m *Muxer) ReserveReadBuffer(n int) bool {
	if n <= 0 {
		return true
	}
	m.readBufferMu.Lock()
	defer m.readBufferMu.Unlock()
	if m.readBufferBudget <= 0 {
		return true
	}
	if m.readBufferUsed+n > m.readBufferBudget {
		return false
	}
	m.readBufferUsed += n
	return true
}

// ReleaseReadBuffer returns n bytes of previously reserved allowance.
func (m *Muxer) ReleaseReadBuffer(n int) {
	if n <= 0 {
		return
	}
	m.readBufferMu.Lock()
	defer m.readBufferMu.Unlock()
	m.readBufferUsed -= n
	if m.readBufferUsed < 0 {
		m.readBufferUsed = 0
	}
}

// ReadBufferBudget returns this connection's total message reassembly
// allowance in bytes. Zero means unmetered.
func (m *Muxer) ReadBufferBudget() int {
	m.readBufferMu.Lock()
	defer m.readBufferMu.Unlock()
	return m.readBufferBudget
}

// ReadBufferInUse returns how much of this connection's message reassembly
// allowance is currently reserved by its mini-protocols.
func (m *Muxer) ReadBufferInUse() int {
	m.readBufferMu.Lock()
	defer m.readBufferMu.Unlock()
	return m.readBufferUsed
}

// ingressAccount tracks the payload and retained cost queued across every
// protocol role of one connection. It never calls back into a segmentChannel,
// so a channel may use it while holding its own lock.
type ingressAccount struct {
	// mu guards every field below.
	mu     sync.Mutex
	budget int
	room   chan struct{}
	// extended is the sum of the budget extensions of every protocol role.
	extended big.Int
	limit    int
	used     int
	payload  int
}

// limitLocked returns the budget with every extension added, saturating
// rather than overflowing. The caller must hold a.mu.
func (a *ingressAccount) limitLocked() int {
	lockcheck.Held(&a.mu)
	return a.limit
}

// updateLimitLocked recomputes limit from budget and extended. The caller
// must hold a.mu.
func (a *ingressAccount) updateLimitLocked() {
	lockcheck.Held(&a.mu)
	maxExtension := big.NewInt(int64(math.MaxInt - a.budget))
	if a.extended.Cmp(maxExtension) > 0 {
		a.limit = math.MaxInt
	} else {
		a.limit = a.budget + int(a.extended.Int64())
	}
}

func (a *ingressAccount) extend(delta int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.extended.Add(&a.extended, big.NewInt(int64(delta)))
	if a.extended.Sign() < 0 {
		a.extended.SetInt64(0)
	}
	a.updateLimitLocked()
	a.wakeLocked()
}

// maxBudgetExtension is the most one protocol role extends the budget by.
const maxBudgetExtension = math.MaxInt / 64

// wakeLocked wakes every reservation waiting for room. The caller must hold
// a.mu.
func (a *ingressAccount) wakeLocked() {
	lockcheck.Held(&a.mu)
	if a.room != nil {
		close(a.room)
		a.room = nil
	}
}

func newIngressAccount() *ingressAccount {
	return &ingressAccount{
		budget: DefaultIngressBudget,
		limit:  DefaultIngressBudget,
	}
}

func (a *ingressAccount) setBudget(budget int) {
	if budget <= 0 {
		budget = DefaultIngressBudget
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.budget = budget
	a.updateLimitLocked()
	a.wakeLocked()
}

func (a *ingressAccount) getBudget() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.limitLocked()
}

func (a *ingressAccount) inUse() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.payload
}

func (a *ingressAccount) retainedInUse() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used
}

// reserve claims cost bytes of the budget and records payloadBytes for the
// public payload accounting. It reports false, claiming nothing, when the cost
// does not fit and force is false. force claims it regardless, for a caller
// that must make progress.
func (a *ingressAccount) reserve(
	cost int,
	payloadBytes int,
	force bool,
) (bool, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !force && cost > a.limitLocked()-a.used {
		if a.room == nil {
			a.room = make(chan struct{})
		}
		return false, a.room
	}
	a.used += cost
	a.payload += payloadBytes
	return true, nil
}

func (a *ingressAccount) release(cost int, payloadBytes int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.used = max(a.used-cost, 0)
	a.payload = max(a.payload-payloadBytes, 0)
	a.wakeLocked()
}

// segmentRetainedOverhead is the target-specific size of the queued Segment
// object and its pointer in the queue. The payload allocation is accounted by
// capacity in segmentRetainedCost.
const segmentRetainedOverhead = int(unsafe.Sizeof(Segment{})) +
	int(unsafe.Sizeof((*Segment)(nil)))

func segmentRetainedCost(segment *Segment) int {
	return cap(segment.Payload) + segmentRetainedOverhead
}

// segmentChannel holds one protocol role's inbound segments. The muxer read
// loop, shared by every protocol on the connection, appends to queue without
// waiting unless backpressure is enabled; forward drains queue into ch, and
// is the only goroutine that waits on the protocol's consumer.
type segmentChannel struct {
	protocolId   uint16
	protocolRole ProtocolRole
	metrics      func() Metrics
	// muxerDone is the muxer's doneChan, which a read loop waiting under
	// backpressure also watches.
	muxerDone <-chan bool
	// account is the connection-wide ingress budget this queue draws on.
	account *ingressAccount
	// mu guards limit, extension, backpressure, room, queue, pendingBytes,
	// pendingCost, depthReports, closed, suspended, carry and carryPending,
	// and is cond's lock. forward, the only sender on ch, also holds it to
	// close and clear ch.
	mu    sync.Mutex
	limit int
	// extension is this role's share of the connection budget's extension.
	extension    int
	backpressure bool
	// room, when non-nil, is closed and cleared whenever a waiting enqueue
	// might now succeed: a dequeue, or a change of limit or backpressure.
	room         chan struct{}
	cond         *sync.Cond
	queue        []*Segment
	pendingBytes int
	pendingCost  int
	// depthReports holds the queue depths recorded since the last report,
	// in order.
	depthReports []int
	closed       bool
	// suspended is set while the role's protocol is being restarted: the
	// queue stays registered and keeps accepting ingress for the next
	// instance. carry holds bytes the previous instance had already read but
	// not processed, which precede everything still queued. carryPending is
	// set while that instance may still be reading, until it hands its carry
	// over.
	suspended    bool
	carry        []byte
	carryPending bool
	// reportMu serializes reporting depthReports, which happens outside mu.
	reportMu sync.Mutex
	// callbackMu guards callbacks, callbacksDone and stopping, serializing
	// callback admission with shutdown. Once stopping is set, no new callback
	// begins. A stop called from a callback signals the forwarder and returns;
	// the forwarder closes ch after all callbacks have returned.
	callbackMu    sync.Mutex
	callbacks     int
	callbacksDone chan struct{}
	stopping      bool
	ch            chan *Segment
	done          chan struct{}
	forwarderDone chan struct{}
}

func newSegmentChannel(
	protocolId uint16,
	protocolRole ProtocolRole,
	metrics func() Metrics,
	muxerDone <-chan bool,
	account *ingressAccount,
) *segmentChannel {
	sc := &segmentChannel{
		protocolId:    protocolId,
		protocolRole:  protocolRole,
		metrics:       metrics,
		muxerDone:     muxerDone,
		account:       account,
		limit:         DefaultIngressLimit,
		ch:            make(chan *Segment, 10),
		done:          make(chan struct{}),
		forwarderDone: make(chan struct{}),
	}
	sc.cond = sync.NewCond(&sc.mu)
	return sc
}

func (sc *segmentChannel) setLimit(limit int) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.limit = limit
	sc.wakeEnqueueLocked()
}

func (sc *segmentChannel) setBudgetExtension(extra int) {
	// Clamped so the sum over every role cannot overflow an int.
	extra = min(max(extra, 0), maxBudgetExtension)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if extra == sc.extension {
		return
	}
	sc.account.extend(extra - sc.extension)
	sc.extension = extra
	sc.wakeEnqueueLocked()
}

func (sc *segmentChannel) setBackpressure(enabled bool) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.backpressure = enabled
	sc.wakeEnqueueLocked()
}

// wakeEnqueueLocked wakes an enqueue waiting for room. The caller must hold
// sc.mu.
func (sc *segmentChannel) wakeEnqueueLocked() {
	lockcheck.Held(&sc.mu)
	if sc.room != nil {
		close(sc.room)
		sc.room = nil
	}
}

// recordDepthLocked records the queue depth for reportDepths. The caller
// must hold sc.mu, which keeps the records in the order the queue changed.
func (sc *segmentChannel) recordDepthLocked() {
	lockcheck.Held(&sc.mu)
	if sc.metrics() != nil {
		sc.depthReports = append(sc.depthReports, sc.pendingBytes)
	}
}

// reportDepths reports the recorded queue depths in order. It runs without
// mu, so a callback can neither hold up the queue's lock nor leave it held,
// and reportMu keeps the read loop and forward from interleaving reports.
// Every caller first records a depth and then reports, so at most one record
// per caller is outstanding.
func (sc *segmentChannel) reportDepths() {
	sc.reportMu.Lock()
	defer sc.reportMu.Unlock()
	for {
		sc.mu.Lock()
		if len(sc.depthReports) == 0 {
			sc.depthReports = nil
			sc.mu.Unlock()
			return
		}
		depth := sc.depthReports[0]
		sc.depthReports = sc.depthReports[1:]
		sc.mu.Unlock()
		if metrics := sc.metrics(); metrics != nil {
			sc.callMetrics(func() {
				metrics.IngressQueueDepth(sc.protocolId, sc.protocolRole, depth)
			})
		}
	}
}

// callMetrics runs one application metrics callback, recovering a panic so
// that it cannot escape the library goroutine that made the call. The
// observation is discarded.
func callMetrics(report func()) {
	defer func() {
		_ = recover()
	}()
	report()
}

func (sc *segmentChannel) callMetrics(report func()) {
	sc.callbackMu.Lock()
	if sc.stopping {
		sc.callbackMu.Unlock()
		return
	}
	sc.callbacks++
	sc.callbackMu.Unlock()
	defer func() {
		sc.callbackMu.Lock()
		defer sc.callbackMu.Unlock()
		sc.callbacks--
		if sc.stopping && sc.callbacks == 0 {
			close(sc.callbacksDone)
		}
	}()
	callMetrics(report)
}

// enqueue appends msg to the queue. Payload past the ingress limit, or past
// the connection's ingress budget, is refused with ErrIngressOverflow: the
// caller is the read loop every protocol on the connection depends on, so it
// does not wait for this protocol's consumer to make room. The exception is a
// protocol role with backpressure enabled, for which enqueue waits for room
// instead, holding up the whole read loop, until the segment fits,
// backpressure is disabled, or the receiver or muxer stops.
func (sc *segmentChannel) enqueue(msg *Segment) error {
	retainedCost := segmentRetainedCost(msg)
	var waitStart time.Time
	defer func() {
		if waitStart.IsZero() {
			return
		}
		if metrics := sc.metrics(); metrics != nil {
			waited := time.Since(waitStart)
			sc.callMetrics(func() {
				metrics.IngressBackpressure(
					sc.protocolId,
					sc.protocolRole,
					waited,
				)
			})
		}
	}()
	for {
		sc.mu.Lock()
		if sc.closed {
			sc.mu.Unlock()
			return errSegmentChannelClosed
		}
		newPending := sc.pendingBytes + len(msg.Payload)
		// Under backpressure an empty queue always admits, so a limit set
		// below one segment cannot wedge the read loop, and neither can a
		// connection budget held entirely by other protocols: no dequeue of
		// this queue would ever make room for it.
		fitsQueue := newPending <= sc.limit ||
			(sc.backpressure && len(sc.queue) == 0)
		var accountRoom <-chan struct{}
		if fitsQueue {
			reserved, wait := sc.account.reserve(
				retainedCost,
				len(msg.Payload),
				sc.backpressure && len(sc.queue) == 0,
			)
			accountRoom = wait
			if reserved {
				sc.queue = append(sc.queue, msg)
				sc.pendingBytes = newPending
				sc.pendingCost += retainedCost
				sc.recordDepthLocked()
				sc.cond.Broadcast()
				sc.mu.Unlock()
				sc.reportDepths()
				return nil
			}
		}
		if !sc.backpressure {
			limit := sc.limit
			sc.mu.Unlock()
			if newPending > limit {
				return fmt.Errorf(
					"%w: %d bytes queued exceeds %d byte limit",
					ErrIngressOverflow,
					newPending,
					limit,
				)
			}
			return fmt.Errorf(
				"%w: connection holds %d retained bytes across all protocols, "+
					"%d more exceeds the %d byte connection budget",
				ErrIngressOverflow,
				sc.account.retainedInUse(),
				retainedCost,
				sc.account.getBudget(),
			)
		}
		if sc.room == nil {
			sc.room = make(chan struct{})
		}
		room := sc.room
		sc.mu.Unlock()
		if waitStart.IsZero() {
			waitStart = time.Now()
		}
		select {
		case <-room:
		case <-accountRoom:
		case <-sc.done:
			return errSegmentChannelClosed
		case <-sc.muxerDone:
			return errMuxerStopping
		}
	}
}

// forward drains queue into ch, waiting on the protocol's consumer when ch
// is full.
func (sc *segmentChannel) forward() {
	defer func() {
		sc.callbackMu.Lock()
		callbacksDone := sc.callbacksDone
		sc.callbackMu.Unlock()
		if callbacksDone != nil {
			<-callbacksDone
		}
		sc.mu.Lock()
		// Segments still queued are never delivered, so their share of the
		// connection budget is returned here.
		sc.account.release(sc.pendingCost, sc.pendingBytes)
		sc.pendingBytes = 0
		sc.pendingCost = 0
		sc.account.extend(-sc.extension)
		sc.extension = 0
		sc.queue = nil
		if sc.ch != nil {
			close(sc.ch)
			sc.ch = nil
		}
		sc.mu.Unlock()
		close(sc.forwarderDone)
	}()
	for {
		sc.mu.Lock()
		for len(sc.queue) == 0 && !sc.closed {
			sc.cond.Wait()
		}
		if len(sc.queue) == 0 {
			sc.mu.Unlock()
			return
		}
		seg := sc.queue[0]
		retainedCost := segmentRetainedCost(seg)
		sc.pendingBytes -= len(seg.Payload)
		sc.pendingCost -= retainedCost
		sc.account.release(retainedCost, len(seg.Payload))
		clear(sc.queue[:1])
		sc.queue = sc.queue[1:]
		if len(sc.queue) == 0 {
			// Release the queue's backing array once it is empty.
			sc.queue = nil
		}
		sc.recordDepthLocked()
		sc.wakeEnqueueLocked()
		sc.mu.Unlock()
		sc.reportDepths()

		select {
		case sc.ch <- seg:
			continue
		case <-sc.done:
			return
		default:
		}
		waitStart := time.Now()
		select {
		case sc.ch <- seg:
		case <-sc.done:
			return
		}
		if metrics := sc.metrics(); metrics != nil {
			waited := time.Since(waitStart)
			sc.callMetrics(func() {
				metrics.IngressDeliveryBlocked(
					sc.protocolId,
					sc.protocolRole,
					waited,
				)
			})
		}
	}
}

type segmentSender struct {
	ch   chan *Segment
	done chan struct{}
	// finished is closed when the sender's goroutine has returned, after
	// writing the rest of a message it had started.
	finished chan struct{}
	onceStop sync.Once
	// mu orders stop's closing of done against the sender goroutine's check of
	// done for a segment it has just received. It guards no fields.
	mu sync.Mutex
}

func (s *segmentSender) stop() {
	s.onceStop.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		close(s.done)
	})
}

// suspend marks the channel as awaiting a new protocol instance. With
// pending set, the carry is not known yet: it arrives through finishCarry.
func (sc *segmentChannel) suspend(carry []byte, pending bool) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.suspended = true
	sc.carry = carry
	sc.carryPending = pending
}

// finishCarry hands over the carry a suspend left pending.
func (sc *segmentChannel) finishCarry(carry []byte) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if !sc.carryPending {
		return
	}
	sc.carry = carry
	sc.carryPending = false
	sc.cond.Broadcast()
}

// resume reports whether the channel was suspended and is still open, and
// clears the suspension.
func (sc *segmentChannel) resume() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if !sc.suspended || sc.closed {
		return false
	}
	sc.suspended = false
	return true
}

func (sc *segmentChannel) takeCarry() []byte {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	// The previous instance's unread data precedes everything in the
	// queue, so the next instance must not read before it has it.
	for sc.carryPending && !sc.closed {
		sc.cond.Wait()
	}
	carry := sc.carry
	sc.carry = nil
	return carry
}

func (s *segmentChannel) stop() {
	// Wake forward() out of both a blocked send on ch and a Wait() for more
	// queue, then let it exit before closing ch - it is the only other
	// goroutine that touches ch, and closing from under a pending send
	// would panic. Unlock before waiting: forward() takes mu itself to
	// observe closed.
	s.callbackMu.Lock()
	if s.stopping {
		callbackActive := s.callbacks > 0
		s.callbackMu.Unlock()
		if !callbackActive {
			<-s.forwarderDone
		}
		return
	}
	s.stopping = true
	callbackActive := s.callbacks > 0
	if callbackActive {
		s.callbacksDone = make(chan struct{})
	}
	s.callbackMu.Unlock()
	close(s.done)
	s.mu.Lock()
	s.closed = true
	s.cond.Broadcast()
	s.mu.Unlock()
	if !callbackActive {
		<-s.forwarderDone
	}
}

type ConnectionClosedError struct {
	Context string
	Err     error
}

func (e *ConnectionClosedError) Error() string {
	return fmt.Sprintf(
		"peer closed the connection while %s: %v",
		e.Context,
		e.Err,
	)
}

func (e *ConnectionClosedError) Unwrap() error {
	return e.Err
}

// readLoopError reports io.EOF and io.ErrClosedPipe met while context as a
// ConnectionClosedError, and returns any other error unchanged. That includes
// net.ErrClosed, which a net.Conn closed on this side returns from both Read
// and SetReadDeadline; it is not a close by the peer.
func readLoopError(context string, err error) error {
	if errors.Is(err, io.ErrClosedPipe) {
		err = io.EOF
	}
	if errors.Is(err, io.EOF) {
		return &ConnectionClosedError{Context: context, Err: err}
	}
	return err
}

// New creates a new Muxer object and starts the read loop, using
// defaultSegmentReadTimeout. Use NewWithSegmentReadTimeout to override or
// disable that timeout for a connection known to be a trusted NtC channel.
func New(conn net.Conn) *Muxer {
	return NewWithSegmentReadTimeout(conn, defaultSegmentReadTimeout)
}

// NewWithSegmentReadTimeout is like New, but lets the caller override how
// long the read loop waits for the next segment before closing the
// connection. segmentReadTimeout <= 0 disables the deadline entirely --
// see defaultSegmentReadTimeout's doc comment for why a caller might want
// that (e.g. a local/NtC LocalStateQuery connection, which the Ouroboros
// Network Specification says must not be timed out at all).
func NewWithSegmentReadTimeout(
	conn net.Conn,
	segmentReadTimeout time.Duration,
) *Muxer {
	m := &Muxer{
		conn:            conn,
		startChan:       make(chan struct{}, 1),
		startedChan:     make(chan struct{}),
		parkedChan:      make(chan struct{}),
		doneChan:        make(chan bool),
		errorChan:       make(chan error, 10),
		protocolSenders: make(map[uint16]map[ProtocolRole]*segmentSender),
		protocolSenderTails: make(
			map[uint16]map[ProtocolRole]*segmentSender,
		),
		protocolReceivers:  make(map[uint16]map[ProtocolRole]*segmentChannel),
		protocolTombstones: make(map[uint16]map[ProtocolRole]struct{}),
		segmentReadTimeout: segmentReadTimeout,
		ingress:            newIngressAccount(),
		cleanupDone:        make(chan struct{}),
	}
	m.callbackCtx = context.WithValue(
		context.Background(), callbackOwnerKey{}, m,
	)
	// Start read goroutine
	m.waitGroup.Add(1)
	go m.readLoop()
	// Start cleanup routine
	go func() {
		// Wait for done signal
		<-m.doneChan
		// Close underlying connection
		// We must do this to break out of pending Read() calls to shut down cleanly
		_ = m.conn.Close()
		// Wait for other goroutines to shutdown. No registration may add to
		// waitGroup once the wait begins, but the registration mutex must not
		// be held across it: see fenceRegistrations.
		m.fenceRegistrations()
		m.waitGroup.Wait()
		// Close ErrorChan to signify to consumer that we're shutting down
		close(m.errorChan)
		close(m.cleanupDone)
	}()
	return m
}

func (m *Muxer) ErrorChan() chan error {
	return m.errorChan
}

// Start unblocks the read loop after the initial handshake to allow it to start processing messages
func (m *Muxer) Start() {
	m.parkMutex.Lock()
	defer m.parkMutex.Unlock()
	m.onceStart.Do(func() { close(m.startedChan) })
}

// ReadLoopParked returns a channel that is closed once the read loop has
// reached the start gate with no start pending, so that it reads nothing
// from the connection until Start or StartOnce is called afterwards. It
// stays open if Start or StartOnce was called before the read loop reached
// the gate, since the loop then passes the gate without waiting, and if the
// muxer began to stop first. A caller that relies on the loop being blocked
// must not call Start or StartOnce until it has observed the channel closed.
func (m *Muxer) ReadLoopParked() <-chan struct{} {
	return m.parkedChan
}

// StartOnce unblocks the read loop for one segment.
func (m *Muxer) StartOnce() {
	m.parkMutex.Lock()
	defer m.parkMutex.Unlock()
	select {
	case m.startChan <- struct{}{}:
	default:
	}
}

// callbackOwnerKey is the context key under which CallbackContext carries
// its muxer.
type callbackOwnerKey struct{}

// CallbackContext returns the context a Metrics callback passes to Stop to
// stop its own muxer, or to the Close of the connection that owns the
// muxer. It carries no deadline and is never cancelled.
func (m *Muxer) CallbackContext() context.Context {
	if m.callbackCtx == nil {
		return context.Background()
	}
	return m.callbackCtx
}

// CallbackOwner returns the muxer whose CallbackContext ctx is or derives
// from, or nil when ctx carries none.
func CallbackOwner(ctx context.Context) *Muxer {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(callbackOwnerKey{}).(*Muxer)
	return m
}

// Stop shuts down the muxer and waits for its goroutines. It closes the
// connection, which ends a pending read or write on a standard net.Conn, and
// waits until the read loop, the protocol forwarders, which run the Metrics
// callbacks, and the segment senders have returned and ErrorChan is closed,
// or until ctx is done, in which case it returns ctx.Err() and shutdown
// continues. Loops started with StartProtocolLoops belong to their owners,
// which join them.
//
// When ctx is, or derives from, this muxer's CallbackContext, Stop signals
// shutdown and returns nil without waiting: the caller is a Metrics callback,
// running on one of the goroutines Stop would wait for. Shutdown completes
// once the callback returns.
func (m *Muxer) Stop(ctx context.Context) error {
	m.stop()
	if CallbackOwner(ctx) == m || m.cleanupDone == nil {
		return nil
	}
	// A join that has already happened wins over a done ctx.
	select {
	case <-m.cleanupDone:
		return nil
	default:
	}
	select {
	case <-m.cleanupDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stop closes doneChan once, which starts the shutdown, and returns.
func (m *Muxer) stop() {
	m.onceStop.Do(func() {
		m.parkMutex.Lock()
		defer m.parkMutex.Unlock()
		close(m.doneChan)
	})
}

// DoneChan returns a channel that closes when the muxer begins shutting down.
func (m *Muxer) DoneChan() <-chan bool {
	return m.doneChan
}

// SetDiffusionMode sets the muxer diffusion mode after the handshake completes
func (m *Muxer) SetDiffusionMode(diffusionMode DiffusionMode) {
	m.diffusionMode.Store(int64(diffusionMode))
}

// sendError sends the specified error to the error channel and stops the muxer.
// The send is non-blocking to prevent the read loop goroutine from being
// permanently blocked if the error channel buffer is full.
func (m *Muxer) sendError(err error) {
	// Immediately return if we're already shutting down
	select {
	case <-m.doneChan:
		return
	default:
	}
	// Send error to consumer (non-blocking to prevent goroutine leak)
	select {
	case m.errorChan <- err:
	default:
	}
	// Stop the muxer on any error. This runs on the muxer's own
	// goroutines, so it only signals.
	m.stop()
}

// RegisterProtocol registers the provided protocol ID with the muxer. It returns a channel for sending,
// a channel for receiving, and a channel to know when the muxer is shutting down. If the muxer is shutting
// down, this function will return nil values. When the role was registered before, its new sender
// writes nothing until the previous sender has finished writing a message it had started.
func (m *Muxer) RegisterProtocol(
	protocolId uint16,
	protocolRole ProtocolRole,
) (chan *Segment, chan *Segment, chan bool) {
	sendChan, recvChan, doneChan, _ := m.RegisterProtocolWithSenderDone(
		protocolId,
		protocolRole,
	)
	return sendChan, recvChan, doneChan
}

// RegisterProtocolWithSenderDone is RegisterProtocol that also returns a
// channel closed once the role's sender has returned. A protocol that hands
// the muxer a message in fragments watches it, because segments handed to a
// sender that has returned are never written.
func (m *Muxer) RegisterProtocolWithSenderDone(
	protocolId uint16,
	protocolRole ProtocolRole,
) (chan *Segment, chan *Segment, chan bool, <-chan struct{}) {
	m.waitGroupMutex.Lock()
	defer m.waitGroupMutex.Unlock()
	// Check for shutdown
	select {
	case <-m.doneChan:
		return nil, nil, nil, nil
	default:
	}
	if m.registerHook != nil {
		m.registerHook()
	}
	senderChan := make(chan *Segment, 10)
	sender := &segmentSender{
		ch:       senderChan,
		done:     make(chan struct{}),
		finished: make(chan struct{}),
	}
	m.protocolReceiversMutex.Lock()
	// Shutdown is checked again under the lock readLoop's exit sweep takes.
	// doneChan is always closed before that sweep runs, so a receiver
	// inserted after this check is one the sweep will stop, and a receiver
	// that would miss the sweep is never inserted. Checking only above
	// leaves a window where the receiver's forward goroutine is never
	// stopped and the muxer never finishes shutting down. The receiver is
	// created after this check for the same reason.
	select {
	case <-m.doneChan:
		m.protocolReceiversMutex.Unlock()
		return nil, nil, nil, nil
	default:
	}
	// A suspended role keeps its receiver, so ingress that arrived while
	// its protocol was restarting is delivered to the new instance.
	receiverChan := m.protocolReceivers[protocolId][protocolRole]
	// A role registered again while still registered replaces its receiver
	// and sender. Nothing else would stop them once they leave the maps: the
	// read loop's exit sweep finds only mapped receivers, and Stop would wait
	// for the replaced forwarder for ever.
	var replacedReceiver *segmentChannel
	replacedSender := m.protocolSenders[protocolId][protocolRole]
	if receiverChan == nil || !receiverChan.resume() {
		replacedReceiver = receiverChan
		receiverChan = newSegmentChannel(
			protocolId,
			protocolRole,
			m.getMetrics,
			m.doneChan,
			m.ingress,
		)
		m.waitGroup.Go(receiverChan.forward)
	}
	receiver := receiverChan.ch
	if _, ok := m.protocolSenders[protocolId]; !ok {
		m.protocolSenders[protocolId] = make(map[ProtocolRole]*segmentSender)
	}
	if _, ok := m.protocolReceivers[protocolId]; !ok {
		m.protocolReceivers[protocolId] = make(map[ProtocolRole]*segmentChannel)
	}
	m.protocolSenders[protocolId][protocolRole] = sender
	// A sender of the same role that stopped may still be writing the rest of
	// a started message; this one starts after it, or the two would
	// interleave on the wire.
	if _, ok := m.protocolSenderTails[protocolId]; !ok {
		m.protocolSenderTails[protocolId] = make(
			map[ProtocolRole]*segmentSender,
		)
	}
	predecessor := m.protocolSenderTails[protocolId][protocolRole]
	m.protocolSenderTails[protocolId][protocolRole] = sender
	m.protocolReceivers[protocolId][protocolRole] = receiverChan
	if _, ok := m.protocolTombstones[protocolId]; !ok {
		m.protocolTombstones[protocolId] = make(map[ProtocolRole]struct{})
	}
	delete(m.protocolTombstones[protocolId], protocolRole)
	m.protocolReceiversMutex.Unlock()
	if replacedSender != nil {
		replacedSender.stop()
	}
	if replacedReceiver != nil {
		replacedReceiver.stop()
	}
	// Start Goroutine to handle outbound messages
	m.waitGroup.Go(func() {
		defer m.senderFinished(protocolId, protocolRole, sender)
		if predecessor != nil {
			select {
			case <-predecessor.finished:
			case <-m.doneChan:
				return
			}
		}
		// Whatever is still queued when the goroutine ends is abandoned.
		defer func() {
			for {
				select {
				case msg, ok := <-senderChan:
					if !ok {
						return
					}
					msg.reportDelivery(errors.New("protocol unregistered"))
				default:
					return
				}
			}
		}()
		// written is true while the previous segment was written, so a
		// continuation that follows it finishes a message the peer has begun.
		written := false
		// owed is true while the protocol has committed to handing over more
		// fragments of the message whose last fragment was taken. They are
		// taken even after the role stops, written or abandoned like the
		// fragments before them.
		owed := false
		// handle returns false when the muxer must stop sending.
		handle := func(msg *Segment) bool {
			owed = msg.moreFollows
			sender.mu.Lock()
			stopped := sender.done
			isStopped := false
			select {
			case <-stopped:
				isStopped = true
			default:
			}
			sender.mu.Unlock()
			// A continuation is written even if the role stops: its
			// earlier fragments may already be with the peer.
			finishing := msg.continuation && written
			if finishing {
				stopped = nil
			} else if isStopped {
				written = false
				msg.reportDelivery(errors.New("protocol unregistered"))
				return true
			}
			err := m.send(msg, stopped)
			if errors.Is(err, errSenderStopped) {
				written = false
				msg.reportDelivery(errors.New("protocol unregistered"))
				return true
			}
			msg.reportDelivery(err)
			if err != nil {
				m.sendError(err)
				return false
			}
			written = true
			return true
		}
		for {
			select {
			case _, ok := <-m.doneChan:
				// doneChan has been closed, which means we're shutting down
				if !ok {
					return
				}
			case <-sender.done:
				// Segments already queued are abandoned, except the
				// continuations of a message that has been started.
				for {
					if owed {
						select {
						case msg, ok := <-senderChan:
							if !ok || !handle(msg) {
								return
							}
						case <-m.doneChan:
							return
						}
						continue
					}
					select {
					case msg, ok := <-senderChan:
						if !ok || !handle(msg) {
							return
						}
					default:
						return
					}
				}
			case msg, ok := <-senderChan:
				if !ok || !handle(msg) {
					return
				}
			}
		}
	})
	return senderChan, receiver, m.doneChan, sender.finished
}

// senderFinished marks a sender's goroutine as returned and forgets the
// sender unless a later registration has replaced it as the role's tail.
func (m *Muxer) senderFinished(
	protocolId uint16,
	protocolRole ProtocolRole,
	sender *segmentSender,
) {
	close(sender.finished)
	m.protocolReceiversMutex.Lock()
	defer m.protocolReceiversMutex.Unlock()
	roles := m.protocolSenderTails[protocolId]
	if roles[protocolRole] != sender {
		return
	}
	delete(roles, protocolRole)
	if len(roles) == 0 {
		delete(m.protocolSenderTails, protocolId)
	}
}

func (m *Muxer) UnregisterProtocol(
	protocolId uint16,
	protocolRole ProtocolRole,
) {
	m.protocolReceiversMutex.Lock()
	removed := false
	var recvChan *segmentChannel
	var sender *segmentSender
	// Remove both directions while holding the same lock. This prevents a
	// concurrent re-registration from observing only half of the old mapping.
	if protocolRoles, ok := m.protocolReceivers[protocolId]; ok {
		if registered, ok := protocolRoles[protocolRole]; ok {
			removed = true
			recvChan = registered
			delete(protocolRoles, protocolRole)
		}
		if len(protocolRoles) == 0 {
			delete(m.protocolReceivers, protocolId)
		}
	}
	if protocolRoles, ok := m.protocolSenders[protocolId]; ok {
		if registered, ok := protocolRoles[protocolRole]; ok {
			removed = true
			sender = registered
			delete(protocolRoles, protocolRole)
		}
		if len(protocolRoles) == 0 {
			delete(m.protocolSenders, protocolId)
		}
	}
	if removed {
		if _, ok := m.protocolTombstones[protocolId]; !ok {
			m.protocolTombstones[protocolId] = make(map[ProtocolRole]struct{})
		}
		m.protocolTombstones[protocolId][protocolRole] = struct{}{}
	}
	m.protocolReceiversMutex.Unlock()
	if sender != nil {
		sender.stop()
	}
	if recvChan != nil {
		recvChan.stop()
	}
}

// SuspendProtocol stops the sender of a protocol role that is about to be
// registered again, and keeps its receiver registered. Unlike
// UnregisterProtocol it leaves no tombstone and keeps the ingress queued for
// the role, so a message the peer sends while the protocol restarts reaches
// the next RegisterProtocol of the same role instead of being dropped.
//
// carry is data the stopped protocol had read from the receiver but not
// processed. It precedes the queued ingress and is returned to the next
// registration by TakeCarriedIngress. The caller must have stopped reading
// the receiver before calling. SuspendProtocol returns false, and does
// nothing, when the role is not registered.
func (m *Muxer) SuspendProtocol(
	protocolId uint16,
	protocolRole ProtocolRole,
	carry []byte,
) bool {
	return m.suspendProtocol(protocolId, protocolRole, carry, false) != nil
}

// SuspendProtocolPendingCarry suspends a protocol role as SuspendProtocol
// does, for a protocol that may still be reading the receiver and so cannot
// yet say what it read and did not process. It returns the function the
// protocol calls with that data once it has stopped reading;
// TakeCarriedIngress waits until then, or until the role is unregistered or
// the muxer stops. It returns nil, and does nothing, when the role is not
// registered.
func (m *Muxer) SuspendProtocolPendingCarry(
	protocolId uint16,
	protocolRole ProtocolRole,
) func(carry []byte) {
	receiver := m.suspendProtocol(protocolId, protocolRole, nil, true)
	if receiver == nil {
		return nil
	}
	return receiver.finishCarry
}

func (m *Muxer) suspendProtocol(
	protocolId uint16,
	protocolRole ProtocolRole,
	carry []byte,
	pending bool,
) *segmentChannel {
	m.protocolReceiversMutex.Lock()
	receiver := m.protocolReceivers[protocolId][protocolRole]
	if receiver == nil {
		m.protocolReceiversMutex.Unlock()
		return nil
	}
	receiver.suspend(carry, pending)
	var sender *segmentSender
	if protocolRoles, ok := m.protocolSenders[protocolId]; ok {
		sender = protocolRoles[protocolRole]
		delete(protocolRoles, protocolRole)
		if len(protocolRoles) == 0 {
			delete(m.protocolSenders, protocolId)
		}
	}
	m.protocolReceiversMutex.Unlock()
	if sender != nil {
		sender.stop()
	}
	return receiver
}

// TakeCarriedIngress returns, and clears, the data a previous protocol
// instance passed to SuspendProtocol for this role. It is nil when there is
// none. After SuspendProtocolPendingCarry, it waits until that instance has
// handed its data over.
func (m *Muxer) TakeCarriedIngress(
	protocolId uint16,
	protocolRole ProtocolRole,
) []byte {
	m.protocolReceiversMutex.Lock()
	receiver := m.protocolReceivers[protocolId][protocolRole]
	m.protocolReceiversMutex.Unlock()
	if receiver == nil {
		return nil
	}
	return receiver.takeCarry()
}

// fenceRegistrations returns once every RegisterProtocol that began before
// doneChan was closed has finished. RegisterProtocol adds to waitGroup under
// waitGroupMutex after checking doneChan under that same mutex, so once this
// has run, any later call sees doneChan closed and adds nothing. The mutex
// must not be held while waiting for waitGroup, because a metrics callback
// runs on a goroutine that wait covers and may be blocked in RegisterProtocol
// on it.
func (m *Muxer) fenceRegistrations() {
	m.waitGroupMutex.Lock()
	defer m.waitGroupMutex.Unlock()
}

// Send takes a populated Segment and writes it to the connection. Only one segment is written at a time:
// waiting Praos segments go before Leios ones, each class in arrival order, and a waiting Leios segment
// goes next after a bounded run of Praos segments. Leios segments are never dropped for waiting: segments
// carry no message boundary, so a dropped one would desynchronize the peer's stream.
func (m *Muxer) Send(msg *Segment) error {
	return m.send(msg, nil)
}

// send is Send for a protocol role's sender. A segment still waiting for its
// turn when stopped is closed is not written, and send returns an error
// wrapping errSenderStopped. A segment that has the turn is written in full.
func (m *Muxer) send(msg *Segment, stopped <-chan struct{}) (retErr error) {
	for span := msg.writeSpans; span != nil; span = span.next {
		span.trace.claim()
	}
	// Immediately return if we're already shutting down
	select {
	case <-m.doneChan:
		msg.failWrite(WriteFailureAbandoned)
		return errors.New("shutting down")
	default:
	}
	// Only one protocol can write at a time; egress picks whose turn is next.
	waitStart := time.Now()
	blocked, err := m.egress.acquire(msg, m.doneChan, stopped)
	em, _ := m.getMetrics().(EgressMetrics)
	if err != nil {
		msg.failWrite(WriteFailureAbandoned)
		return fmt.Errorf("Muxer.Send: acquire: %w", err)
	}
	waitDuration := time.Since(waitStart)
	defer func() {
		if retErr != nil {
			msg.failWrite(WriteFailureTransport)
		}
		m.egress.release()
		if blocked && em != nil {
			callMetrics(func() {
				em.EgressWait(
					msg.GetProtocolId(),
					EgressClassOf(msg.GetProtocolId()),
					waitDuration,
				)
			})
		}
	}()
	buf := &bytes.Buffer{}
	err = binary.Write(buf, binary.BigEndian, msg.SegmentHeader)
	if err != nil {
		return fmt.Errorf("Muxer.Send: binary write: %w", err)
	}
	buf.Write(msg.Payload)
	if err := m.conn.SetWriteDeadline(time.Now().Add(segmentWriteTimeout)); err != nil {
		return fmt.Errorf("Muxer.Send: set write deadline: %w", err)
	}
	if msg.writeSpans != nil {
		at := time.Now()
		for span := msg.writeSpans; span != nil; span = span.next {
			span.started(at)
		}
	}
	n, err := m.conn.Write(buf.Bytes())
	completedAt := time.Time{}
	if msg.writeSpans != nil {
		completedAt = time.Now()
	}
	if err != nil {
		return fmt.Errorf("Muxer.Send: write conn: %w", err)
	}
	if n != buf.Len() {
		return io.ErrShortWrite
	}
	for span := msg.writeSpans; span != nil; span = span.next {
		span.completed(completedAt)
	}
	return nil
}

// signalParked closes parkedChan if the read loop is about to wait at the
// start gate: the muxer is not stopping and no start is pending.
func (m *Muxer) signalParked() {
	m.parkMutex.Lock()
	defer m.parkMutex.Unlock()
	select {
	case <-m.doneChan:
		return
	case <-m.startedChan:
		return
	default:
	}
	if len(m.startChan) > 0 {
		return
	}
	m.onceParked.Do(func() { close(m.parkedChan) })
}

// readLoop waits for incoming data on the connection, parses the segment, and passes it to the appropriate
// protocol
func (m *Muxer) readLoop() {
	defer func() {
		// Close receiver channels
		m.protocolReceiversMutex.Lock()
		for _, protocolRoles := range m.protocolReceivers {
			for protocolRole, recvChan := range protocolRoles {
				// Signal shutdown to protocol
				recvChan.stop()

				// Remove mapping
				delete(protocolRoles, protocolRole)
			}
		}
		m.protocolReceiversMutex.Unlock()
		// Done comes last so that Stop, which waits on waitGroup, does not
		// return while this sweep still runs or holds the lock.
		m.waitGroup.Done()
	}()
	started := false
	for {
		// Break out of read loop if we're shutting down
		select {
		case <-m.doneChan:
			return
		default:
		}
		// Wait until the muxer is started to continue
		if !started {
			m.signalParked()
			select {
			case <-m.doneChan:
				// Break out of read loop if we're shutting down
				return
			case <-m.startedChan:
				started = true
			case <-m.startChan:
			}
		}
		// Set read deadline to prevent slowloris-style DoS attacks against an
		// untrusted remote peer. A non-positive segmentReadTimeout disables
		// this entirely (time.Time{} clears any previously set deadline) --
		// see its doc comment for why a caller may need that. A connection
		// that cannot install or clear the deadline would otherwise leave
		// the read below bounded by the wrong deadline or by none, so it
		// stops the muxer.
		var deadline time.Time
		if m.segmentReadTimeout > 0 {
			deadline = time.Now().Add(m.segmentReadTimeout)
		}
		if err := m.conn.SetReadDeadline(deadline); err != nil {
			m.sendError(readLoopError(
				"setting read deadline",
				fmt.Errorf("set read deadline: %w", err),
			))
			return
		}
		header := SegmentHeader{}
		if err := binary.Read(m.conn, binary.BigEndian, &header); err != nil {
			m.sendError(readLoopError("reading header", err))
			return
		}
		// Check for zero-byte payload
		// This prevents certain types of DoS attacks
		if header.PayloadLength == 0 {
			m.sendError(
				errors.New("received zero-byte segment payload"),
			)
			return
		}
		msg := &Segment{
			SegmentHeader: header,
			Payload:       make([]byte, header.PayloadLength),
		}
		// We use ReadFull because it guarantees to read the expected number of bytes or
		// return an error
		if _, err := io.ReadFull(m.conn, msg.Payload); err != nil {
			m.sendError(readLoopError("reading payload", err))
			return
		}

		// Check for message from initiator when we're not configured as a responder
		if DiffusionMode(m.diffusionMode.Load()) == DiffusionModeInitiator &&
			!msg.IsResponse() {
			m.sendError(
				errors.New(
					"received message from initiator when not configured as a responder",
				),
			)
			return
		}
		// Check for message from responder when we're not configured as an initiator
		if DiffusionMode(m.diffusionMode.Load()) == DiffusionModeResponder &&
			msg.IsResponse() {
			m.sendError(
				errors.New(
					"received message from responder when not configured as an initiator",
				),
			)
			return
		}
		// Send message payload to proper receiver
		protocolRole := ProtocolRoleResponder
		if msg.IsResponse() {
			protocolRole = ProtocolRoleInitiator
		}
		m.protocolReceiversMutex.Lock()
		protocolRoles, ok := m.protocolReceivers[msg.GetProtocolId()]
		if !ok {
			if _, tombstoned := m.protocolTombstones[msg.GetProtocolId()][protocolRole]; tombstoned {
				m.protocolReceiversMutex.Unlock()
				continue
			}
			// Try the "unknown protocol" receiver if we didn't find an explicit one
			protocolRoles, ok = m.protocolReceivers[ProtocolUnknown]
			if !ok {
				m.protocolReceiversMutex.Unlock()
				m.sendError(
					fmt.Errorf(
						"received message for unknown protocol ID %d",
						msg.GetProtocolId(),
					),
				)
				return
			}
		}
		recvChan := protocolRoles[protocolRole]
		if recvChan == nil && !started &&
			msg.GetProtocolId() == handshakeProtocolId {
			// Before Start, only the handshake runs, and it reads its
			// segments whatever their direction bit, as the reference
			// reads it straight off the bearer. Two nodes that dial each
			// other at once both run the handshake client, so each
			// peer's proposal is marked as coming from an initiator.
			recvChan = protocolRoles[otherRole(protocolRole)]
		}
		if recvChan == nil {
			if _, tombstoned := m.protocolTombstones[msg.GetProtocolId()][protocolRole]; tombstoned {
				m.protocolReceiversMutex.Unlock()
				continue
			}
		}
		m.protocolReceiversMutex.Unlock()
		if recvChan == nil {
			m.sendError(
				fmt.Errorf(
					"received message for unknown protocol ID %d",
					msg.GetProtocolId(),
				),
			)
			return
		}

		// Every protocol on the connection is read through this loop, so it
		// must not wait for one protocol's consumer: enqueue does not block,
		// and ingress past the protocol's limit ends the connection, unless
		// that protocol has enabled backpressure.
		if err := recvChan.enqueue(msg); err != nil {
			if errors.Is(err, errSegmentChannelClosed) {
				continue
			}
			if errors.Is(err, errMuxerStopping) {
				return
			}
			m.sendError(
				fmt.Errorf(
					"protocol %d: %w",
					msg.GetProtocolId(),
					err,
				),
			)
			return
		}
	}
}
