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

// Package ouroboros implements support for interacting with Cardano nodes using
// the Ouroboros network protocol.
//
// The Ouroboros network protocol consists of a muxer and multiple mini-protocols
// that provide various functions. A handshake and protocol versioning are used to
// ensure peer compatibility.
//
// This package is the main entry point into this library. The other packages can
// be used outside of this one, but it's not a primary design goal.
package ouroboros

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	"github.com/blinklabs-io/gouroboros/protocol/chainsync"
	"github.com/blinklabs-io/gouroboros/protocol/handshake"
	"github.com/blinklabs-io/gouroboros/protocol/keepalive"
	"github.com/blinklabs-io/gouroboros/protocol/leiosfetch"
	"github.com/blinklabs-io/gouroboros/protocol/leiosnotify"
	"github.com/blinklabs-io/gouroboros/protocol/leiosvotes"
	"github.com/blinklabs-io/gouroboros/protocol/localmessagenotification"
	"github.com/blinklabs-io/gouroboros/protocol/localmessagesubmission"
	"github.com/blinklabs-io/gouroboros/protocol/localstatequery"
	"github.com/blinklabs-io/gouroboros/protocol/localtxmonitor"
	"github.com/blinklabs-io/gouroboros/protocol/localtxsubmission"
	"github.com/blinklabs-io/gouroboros/protocol/peersharing"
	"github.com/blinklabs-io/gouroboros/protocol/perasvotes"
	"github.com/blinklabs-io/gouroboros/protocol/txsubmission"
)

const (
	// Default connection timeout
	DefaultConnectTimeout = 30 * time.Second
	// DefaultHandshakeTimeout bounds the initial handshake during connection
	// setup. It does not alter the protocol state timeouts.
	DefaultHandshakeTimeout = 30 * time.Second
)

type ConnectionId = connection.ConnectionId

// The Connection type is a wrapper around a net.Conn object that handles communication using the Ouroboros network protocol over that connection
type Connection struct {
	id                    ConnectionId
	conn                  net.Conn
	networkMagic          uint32
	server                bool
	useNodeToNodeProto    bool
	useDMQProtocol        bool
	logger                *slog.Logger
	muxer                 *muxer.Muxer
	errorChan             chan error
	ownsErrorChan         bool
	protoErrorChan        chan error
	handshakeFinishedChan chan any
	handshakeVersion      uint16
	handshakeVersionData  protocol.VersionData
	doneChan              chan any
	connClosedChan        chan struct{}
	waitGroup             sync.WaitGroup
	onceClose             sync.Once
	onceShutdown          sync.Once
	sendKeepAlives        bool
	delayMuxerStart       bool
	delayProtocolStart    bool
	fullDuplex            bool
	peerSharingEnabled    bool
	queryMode             bool
	handshakeTimeout      time.Duration
	handshakeStateTimeout time.Duration
	queryReplyVersionMap  protocol.ProtocolVersionMap
	customVersionMap      map[uint16][]byte
	customVersionMapErr   error
	// protocolMu guards protocolsReady and the mini-protocol handler fields
	// below (not their configs) as setupConnection publishes them to shutdown
	// and allProtocolsIdle. setupConnection, their only writer, and the
	// exported accessors read the handlers without it.
	protocolMu     sync.RWMutex
	protocolsReady bool
	// Mini-protocols
	blockFetch              *blockfetch.BlockFetch
	blockFetchConfig        *blockfetch.Config
	chainSync               *chainsync.ChainSync
	chainSyncConfig         *chainsync.Config
	handshake               *handshake.Handshake
	keepAlive               *keepalive.KeepAlive
	keepAliveConfig         *keepalive.Config
	leiosFetch              *leiosfetch.LeiosFetch
	leiosFetchConfig        *leiosfetch.Config
	leiosNotify             *leiosnotify.LeiosNotify
	leiosNotifyConfig       *leiosnotify.Config
	leiosVotes              *leiosvotes.LeiosVotes
	leiosVotesConfig        *leiosvotes.Config
	perasVotes              *perasvotes.PerasVotes
	perasVotesConfig        *perasvotes.Config
	localStateQuery         *localstatequery.LocalStateQuery
	localStateQueryConfig   *localstatequery.Config
	localTxMonitor          *localtxmonitor.LocalTxMonitor
	localTxMonitorConfig    *localtxmonitor.Config
	localTxSubmission       *localtxsubmission.LocalTxSubmission
	localTxSubmissionConfig *localtxsubmission.Config
	peerSharing             *peersharing.PeerSharing
	peerSharingConfig       *peersharing.Config
	txSubmission            *txsubmission.TxSubmission
	txSubmissionConfig      *txsubmission.Config
	// DMQ N2C mini-protocols (CIP-0137); only constructed when WithDMQ is set
	localMessageSubmission         *localmessagesubmission.LocalMessageSubmission
	localMessageSubmissionConfig   *localmessagesubmission.Config
	localMessageNotification       *localmessagenotification.LocalMessageNotification
	localMessageNotificationConfig *localmessagenotification.Config
	// muxerSegmentReadTimeout overrides the muxer's default segment-read
	// timeout when non-nil; see WithMuxerSegmentReadTimeout.
	muxerSegmentReadTimeout *time.Duration

	// setupMu orders setupConnection's writes of doneChan and muxer against
	// Close and shutdown, which can run on another goroutine while Dial is
	// still setting up: shutdown either finds the muxer and stops it, or
	// setup finds doneChan closed and creates none. It guards conn, doneChan,
	// muxer and closeRequested across those goroutines; setupConnection, the
	// goroutines it starts and Muxer read them without it.
	setupMu sync.Mutex
	// closeRequested is set by Close, under setupMu, so that a Dial or
	// setup that has not yet published doneChan gives up.
	closeRequested bool
	// beforeMuxerHook, when set by a test, runs in setupConnection after
	// doneChan is published and before the muxer is created.
	beforeMuxerHook func()
	// trackMu orders goTracked's waitGroup.Go against shutdown's
	// waitGroup.Wait; see goTracked.
	trackMu sync.Mutex
	// beforeProtocolErrorForwarderHook, when set by a test, runs in
	// setupConnection after the handshake and before the protocol-error
	// forwarder is started.
	beforeProtocolErrorForwarderHook func()
	// beforeHandshakeHook, when set by a test, runs in setupConnection after
	// the muxer is created and before the handshake protocol is.
	beforeHandshakeHook func()
}

// NewConnection returns a new Connection object with the specified options. If a connection is provided, the
// handshake will be started. An error will be returned if the handshake fails
func NewConnection(options ...ConnectionOptionFunc) (*Connection, error) {
	c := &Connection{
		protoErrorChan:        make(chan error, 10),
		handshakeFinishedChan: make(chan any),
		handshakeTimeout:      DefaultHandshakeTimeout,
		connClosedChan:        make(chan struct{}),
		// Create a discard logger to throw away logs. We do this so
		// we don't have to add guards around every log operation if
		// a logger is not configured by the user.
		logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
	// Apply provided options functions
	for _, option := range options {
		option(c)
	}
	if c.customVersionMap != nil {
		if _, err := c.protocolVersionMap(); err != nil {
			return nil, err
		}
	}
	if err := c.synchronizeByronSlotsPerEpoch(); err != nil {
		return nil, err
	}
	if c.errorChan == nil {
		c.errorChan = make(chan error, 10)
		c.ownsErrorChan = true
	}
	if c.conn != nil {
		if err := c.setupConnection(); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (c *Connection) protocolVersionMap() (protocol.ProtocolVersionMap, error) {
	mode := protocol.ProtocolModeNodeToClient
	if c.useNodeToNodeProto {
		mode = protocol.ProtocolModeNodeToNode
	}
	handshakeDiffusionMode := protocol.DiffusionModeInitiatorOnly
	if c.fullDuplex {
		handshakeDiffusionMode = protocol.DiffusionModeInitiatorAndResponder
	}
	var protoVersions protocol.ProtocolVersionMap
	if c.useDMQProtocol {
		// DMQ uses a separate version-encoding namespace (bit 12) and a
		// topic-specific network magic distinct from any Cardano network.
		protoVersions = protocol.GetProtocolVersionMapDMQNtC(
			c.networkMagic,
			c.queryMode,
		)
	} else {
		protoVersions = protocol.GetProtocolVersionMapWithPerasSupport(
			mode,
			c.networkMagic,
			handshakeDiffusionMode,
			c.peerSharingEnabled,
			c.queryMode,
			c.perasVotesConfig != nil,
		)
	}

	if c.customVersionMap == nil {
		return protoVersions, nil
	}
	if c.customVersionMapErr != nil {
		return nil, fmt.Errorf(
			"encode protocol version map: %w",
			c.customVersionMapErr,
		)
	}
	if len(c.customVersionMap) == 0 {
		return nil, errors.New("protocol version map is empty")
	}
	selected := make(protocol.ProtocolVersionMap, len(c.customVersionMap))
	for version, raw := range c.customVersionMap {
		if len(raw) == 1 && raw[0] == 0xf6 {
			return nil, fmt.Errorf("protocol version %d data is nil", version)
		}
		expected, ok := protoVersions[version]
		if !ok {
			return nil, fmt.Errorf(
				"protocol version %d is unsupported in this connection mode",
				version,
			)
		}
		decoder := protocol.GetProtocolVersion(
			version,
		).NewVersionDataFromCborFunc
		if decoder == nil {
			return nil, fmt.Errorf(
				"protocol version %d has no decoder",
				version,
			)
		}
		data, err := decoder(raw)
		if err != nil {
			return nil, fmt.Errorf(
				"decode protocol version %d data: %w",
				version,
				err,
			)
		}
		if entry, ok := data.(protocol.VersionDataNtN11to12); ok &&
			entry.CborPeerSharing > protocol.PeerSharingModeV11PeerSharingPublic {
			return nil, fmt.Errorf(
				"protocol version %d has invalid peer-sharing mode %d",
				version,
				entry.CborPeerSharing,
			)
		}
		if c.queryMode && !data.Query() {
			return nil, fmt.Errorf(
				"protocol version %d does not support handshake queries",
				version,
			)
		}
		if data.NetworkMagic() != expected.NetworkMagic() ||
			data.Query() != expected.Query() ||
			data.DiffusionMode() != expected.DiffusionMode() ||
			data.PeerSharing() != expected.PeerSharing() {
			return nil, fmt.Errorf(
				"protocol version %d data conflicts with connection settings",
				version,
			)
		}
		if peras, ok := data.(protocol.VersionDataNtN16andUp); ok &&
			peras.CborPerasSupport {
			if version < 17 {
				return nil, fmt.Errorf(
					"protocol version %d cannot advertise Peras support",
					version,
				)
			}
			if c.perasVotesConfig == nil {
				return nil, fmt.Errorf(
					"protocol version %d advertises Peras without a configuration",
					version,
				)
			}
		}

		selected[version] = data
	}
	return selected, nil
}

func (c *Connection) synchronizeByronSlotsPerEpoch() error {
	var blockFetchSlots, chainSyncSlots uint64
	if c.blockFetchConfig != nil {
		blockFetchSlots = c.blockFetchConfig.ByronSlotsPerEpoch
	}
	if c.chainSyncConfig != nil {
		chainSyncSlots = c.chainSyncConfig.ByronSlotsPerEpoch
	}
	if blockFetchSlots != 0 && chainSyncSlots != 0 &&
		blockFetchSlots != chainSyncSlots {
		return fmt.Errorf(
			"conflicting Byron slots per epoch: BlockFetch=%d ChainSync=%d",
			blockFetchSlots,
			chainSyncSlots,
		)
	}
	slotsPerEpoch := blockFetchSlots
	if slotsPerEpoch == 0 {
		slotsPerEpoch = chainSyncSlots
	}
	if slotsPerEpoch == 0 {
		return nil
	}
	if c.blockFetchConfig == nil {
		config, err := blockfetch.NewConfig()
		if err != nil {
			return fmt.Errorf("create BlockFetch config: %w", err)
		}
		c.blockFetchConfig = &config
	}
	if c.chainSyncConfig == nil {
		config, err := chainsync.NewConfig()
		if err != nil {
			return fmt.Errorf("create ChainSync config: %w", err)
		}
		c.chainSyncConfig = &config
	}
	c.blockFetchConfig.ByronSlotsPerEpoch = slotsPerEpoch
	c.chainSyncConfig.ByronSlotsPerEpoch = slotsPerEpoch
	return nil
}

// New is an alias to NewConnection for backward compatibility
func New(options ...ConnectionOptionFunc) (*Connection, error) {
	return NewConnection(options...)
}

// Id returns the connection ID
func (c *Connection) Id() ConnectionId {
	return c.id
}

// Muxer returns the muxer object for the Ouroboros connection
func (c *Connection) Muxer() *muxer.Muxer {
	return c.muxer
}

// ErrorChan returns the channel for asynchronous errors. A channel created by
// the Connection is closed during shutdown; a channel supplied with
// WithErrorChan remains open and caller-owned. A connection delivers at most
// one error: the muxer or mini-protocol error that began its shutdown, sent
// once that shutdown has begun (the ConnectionDoneChan of every callback
// context is closed by then). A shutdown begun by Close, by a failed Dial or
// New (which return their error instead), or by the peer closing while every
// mini-protocol is idle delivers none, even if another error races it.
// Delivery is non-blocking. A supplied channel should have capacity of at
// least one for reliable delivery while the connection is active; the error
// is dropped when the channel is full or has no receiver ready.
func (c *Connection) ErrorChan() chan error {
	return c.errorChan
}

// Dial will establish a connection using the specified protocol and address. It works the same as [DialTimeout],
// except that it provides a default connect timeout
func (c *Connection) Dial(proto string, address string) error {
	return c.DialTimeout(proto, address, DefaultConnectTimeout)
}

// DialTimeout will establish a connection using the specified protocol, address, and timeout. These parameters are
// passed to the [net.DialTimeout] func. The handshake will be started when a connection is established.
// An error will be returned if the connection fails, a connection was already established, or the
// handshake fails
func (c *Connection) DialTimeout(
	proto string,
	address string,
	timeout time.Duration,
) error {
	c.setupMu.Lock()
	established, closed := c.conn != nil, c.closeRequested
	c.setupMu.Unlock()
	if established {
		return errors.New("a connection was already established")
	}
	if closed {
		return errConnectionClosed
	}
	conn, err := net.DialTimeout(proto, address, timeout)
	if err != nil {
		return err
	}
	c.setupMu.Lock()
	closed = c.closeRequested
	if !closed {
		c.conn = conn
	}
	c.setupMu.Unlock()
	if closed {
		_ = conn.Close()
		return errConnectionClosed
	}
	if err := c.setupConnection(); err != nil {
		return err
	}
	return nil
}

// Close shuts down the Ouroboros connection and waits for it to finish. It
// tears down whatever has been set up, even while Dial or New is still
// setting the connection up, and a later Dial fails.
//
// Close signals shutdown at once. It then waits until every mini-protocol
// goroutine and every muxer goroutine has returned, so that no callback runs
// after it returns: a callback that does not return when its protocol's
// StopChan closes holds Close until it does. When ctx is the Context of a
// mini-protocol CallbackContext of this connection, Close does not wait for
// the goroutines of the protocol instance that made the callback, one of
// which is running it, nor for those of another instance whose callback is
// also in Close, which would wait for it in turn; it still waits for every
// other one. Any number of callbacks may close at once: the connection is
// torn down once and every one of them returns. If ctx is done first, Close
// returns ctx.Err() and shutdown still proceeds.
//
// When ctx is the muxer's CallbackContext, which a muxer Metrics callback
// passes, Close signals shutdown and returns without waiting for it: the
// shutdown waits for the muxer's goroutines, one of which runs the callback.
func (c *Connection) Close(ctx context.Context) error {
	owner := protocol.CallbackOwner(ctx)
	c.setupMu.Lock()
	c.closeRequested = true
	doneChan, conn, m := c.doneChan, c.conn, c.muxer
	c.setupMu.Unlock()
	if doneChan == nil {
		// Setup has not begun; it sees closeRequested and gives up.
		if conn != nil {
			_ = conn.Close()
		}
		return nil
	}
	if m != nil && muxer.CallbackOwner(ctx) == m {
		c.requestClose()
		return nil
	}
	excused := false
	if m != nil && owner != nil {
		// A callback closing its own connection must not be waited for by
		// the shutdown it is waiting for. An owner with no loop on this
		// muxer, such as another connection's callback, excuses nothing.
		excused = m.ExcuseProtocolLoops(owner)
	}
	c.requestClose()
	// Wait until all connection-owned goroutines have stopped. After this
	// returns, a caller may safely close a channel supplied with WithErrorChan.
	select {
	case <-c.connClosedChan:
	case <-ctx.Done():
		return ctx.Err()
	}
	if m != nil {
		if !excused {
			// Shutdown did not wait for loops whose callback is in
			// Close; a Close from outside a callback waits for them too.
			return m.WaitProtocolLoopsExcept(ctx, nil)
		}
		// Not the excused loops: each runs a callback in Close, and two
		// such callbacks waiting for each other never return.
		return m.WaitProtocolLoops(ctx)
	}
	return nil
}

// requestClose initiates shutdown without waiting for it to complete. Tracked
// connection goroutines use this method so shutdown can wait for them without
// deadlocking.
func (c *Connection) requestClose() {
	c.onceClose.Do(func() {
		close(c.doneChan)
	})
}

// BlockFetch returns the block-fetch protocol handler
func (c *Connection) BlockFetch() *blockfetch.BlockFetch {
	return c.blockFetch
}

// ChainSync returns the chain-sync protocol handler
func (c *Connection) ChainSync() *chainsync.ChainSync {
	return c.chainSync
}

// Handshake returns the handshake protocol handler
func (c *Connection) Handshake() *handshake.Handshake {
	return c.handshake
}

// KeepAlive returns the keep-alive protocol handler
func (c *Connection) KeepAlive() *keepalive.KeepAlive {
	return c.keepAlive
}

// LeiosFetch returns the configured LeiosFetch protocol handler, or nil when
// LeiosFetch was not enabled with WithLeiosFetchConfig.
func (c *Connection) LeiosFetch() *leiosfetch.LeiosFetch {
	return c.leiosFetch
}

// LeiosNotify returns the configured LeiosNotify protocol handler, or nil when
// LeiosNotify was not enabled with WithLeiosNotifyConfig.
func (c *Connection) LeiosNotify() *leiosnotify.LeiosNotify {
	return c.leiosNotify
}

// LeiosVotes returns the configured LeiosVotes protocol handler, or nil when
// LeiosVotes was not enabled with WithLeiosVotesConfig.
func (c *Connection) LeiosVotes() *leiosvotes.LeiosVotes {
	return c.leiosVotes
}

// PerasVotes returns the Peras vote-diffusion protocol handler, when enabled.
func (c *Connection) PerasVotes() *perasvotes.PerasVotes {
	return c.perasVotes
}

// LocalStateQuery returns the local-state-query protocol handler
func (c *Connection) LocalStateQuery() *localstatequery.LocalStateQuery {
	return c.localStateQuery
}

// LocalTxMonitor returns the local-tx-monitor protocol handler
func (c *Connection) LocalTxMonitor() *localtxmonitor.LocalTxMonitor {
	return c.localTxMonitor
}

// LocalTxSubmission returns the local-tx-submission protocol handler
func (c *Connection) LocalTxSubmission() *localtxsubmission.LocalTxSubmission {
	return c.localTxSubmission
}

// PeerSharing returns the peer-sharing protocol handler
func (c *Connection) PeerSharing() *peersharing.PeerSharing {
	return c.peerSharing
}

// TxSubmission returns the tx-submission protocol handler
func (c *Connection) TxSubmission() *txsubmission.TxSubmission {
	return c.txSubmission
}

// LocalMessageSubmission returns the DMQ local-message-submission protocol
// handler. Only non-nil on a Connection constructed with WithDMQ(true).
func (c *Connection) LocalMessageSubmission() *localmessagesubmission.LocalMessageSubmission {
	return c.localMessageSubmission
}

// LocalMessageNotification returns the DMQ local-message-notification
// protocol handler. Only non-nil on a Connection constructed with
// WithDMQ(true).
func (c *Connection) LocalMessageNotification() *localmessagenotification.LocalMessageNotification {
	return c.localMessageNotification
}

// ProtocolVersion returns the negotiated protocol version and the version data from the remote peer
func (c *Connection) ProtocolVersion() (uint16, protocol.VersionData) {
	return c.handshakeVersion, c.handshakeVersionData
}

// QueryReplyVersionMap returns the version map received in response to a handshake query, or nil if
// a query was not performed
func (c *Connection) QueryReplyVersionMap() protocol.ProtocolVersionMap {
	return c.queryReplyVersionMap
}

// shutdown performs cleanup operations when the connection is shutdown, either due to explicit Close() or an error.
// It is safe to call more than once; the cleanup steps run exactly once.
func (c *Connection) shutdown() {
	// Races in setupConnection (e.g. a failure path that also trips the
	// muxer-error goroutine, or a test that closes the underlying conn
	// before Close() gets a chance to gate) have driven shutdown here
	// more than once and panicked on `close of closed channel` at the
	// connClosedChan/errorChan closes (txtop#287). Guard with sync.Once so
	// the cleanup remains idempotent regardless of who races whom.
	c.onceShutdown.Do(func() {
		c.stopProtocols()
		// Gracefully stop the muxer
		c.setupMu.Lock()
		m, conn := c.muxer, c.conn
		c.setupMu.Unlock()
		if m != nil {
			// Stop returns once the muxer's goroutines, which run the
			// Metrics callbacks, have returned and its error channel is
			// closed.
			_ = m.Stop(context.Background())
			// Every protocol is stopped and the muxer is closed, so the
			// loops leave once their callbacks return.
			m.CloseProtocolLoops()
			_ = m.WaitProtocolLoops(context.Background())
		} else if conn != nil {
			// Close came after doneChan and before the muxer; setup's guard
			// also closes conn, but only once setup resumes.
			_ = conn.Close()
		}
		// Wait for other goroutines to finish
		c.fenceTracked()
		c.waitGroup.Wait()
		// Signal shutdown only on the channel created by this connection.
		// A channel supplied with WithErrorChan remains caller-owned.
		if c.ownsErrorChan {
			close(c.errorChan)
		}
		// Signal completion only after all connection-owned goroutines and
		// channels have finished shutting down.
		close(c.connClosedChan)
	})
}

// goTracked runs f on a goroutine that shutdown waits for, unless shutdown
// has begun. A WaitGroup.Add from zero must happen before the Wait it is
// meant to delay (sync.WaitGroup), and doneChan can close at any point of
// setupConnection: a forwarder started after shutdown's Wait is joined by
// nothing, and once errorChan is closed, forwarding a queued error would
// send on it. Checking doneChan and calling Go under trackMu, which
// shutdown takes after doneChan is closed and before Wait, starts every
// tracked goroutine either before the Wait or not at all.
func (c *Connection) goTracked(f func()) {
	c.trackMu.Lock()
	defer c.trackMu.Unlock()
	select {
	case <-c.doneChan:
		return
	default:
	}
	c.waitGroup.Go(f)
}

// fenceTracked returns once every goTracked call that began before doneChan
// was closed has finished; any later call sees doneChan closed and starts
// nothing. shutdown calls it before waitGroup.Wait.
func (c *Connection) fenceTracked() {
	c.trackMu.Lock()
	defer c.trackMu.Unlock()
}

var errConnectionClosed = errors.New("connection closed")

// signalOnly is an already-cancelled context. A Stop given it signals
// shutdown and returns without waiting.
var signalOnly = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

// closeWithError begins shutdown with err as its cause. Only the call that
// closes doneChan delivers its error: once shutdown has begun, for any
// reason, a later error is a consequence of it and is dropped. doneChan
// closes first, so a consumer woken by the error finds every callback's
// ConnectionDoneChan already closed. The send is non-blocking, so a full or
// undrained consumer channel cannot hold up shutdown. Only the tracked
// forwarders call this: shutdown closes an owned errorChan after waiting for
// them, so the send cannot meet a closed channel.
func (c *Connection) closeWithError(err error) {
	c.onceClose.Do(func() {
		close(c.doneChan)
		select {
		case c.errorChan <- err:
		default:
		}
	})
}

// allProtocolsIdle returns true if every active protocol is in a terminal or
// idle state (done, AgencyNone, or still in its initial state). This is used
// to decide whether a connection-close error should be suppressed: when the
// remote peer has gracefully stopped all protocols before closing, we do not
// want to surface a spurious error to the consumer.
func (c *Connection) allProtocolsIdle() bool {
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	// If protocols have not been initialised yet, we must not suppress
	// connection-close errors.
	if !c.protocolsReady {
		return false
	}
	protocols := c.protocolInstancesLocked()
	for _, p := range protocols {
		if p != nil && !p.IsInTerminalOrIdleState() {
			return false
		}
	}
	return true
}

func (c *Connection) stopProtocols() {
	c.protocolMu.RLock()
	protocols := c.protocolInstancesLocked()
	restarting := c.restartingServersLocked()
	var notificationServer *localmessagenotification.Server
	if c.localMessageNotification != nil {
		notificationServer = c.localMessageNotification.Server
	}
	c.protocolMu.RUnlock()

	// Every Stop here only signals: the loops are waited for once the muxer
	// is stopped too, and a protocol's callback may need another protocol
	// to stop before it returns.
	if notificationServer != nil {
		_ = notificationServer.Stop(signalOnly)
	}
	// A server that restarts after MsgDone replaces its protocol instance,
	// so stopping the instance read above does not stop a restart already
	// in progress. Only the server's own Stop does.
	for _, s := range restarting {
		_ = s.Stop(signalOnly)
	}
	for _, p := range protocols {
		if p != nil {
			_ = p.Stop(signalOnly)
		}
	}
}

// restartingServersLocked returns the constructed servers that replace their
// protocol instance after MsgDone. The caller must hold c.protocolMu for
// reading.
func (c *Connection) restartingServersLocked() []interface {
	Stop(context.Context) error
} {
	lockcheck.Held(&c.protocolMu)
	servers := make([]interface {
		Stop(context.Context) error
	}, 0, 8)
	if c.chainSync != nil && c.chainSync.Server != nil {
		servers = append(servers, c.chainSync.Server)
	}
	if c.keepAlive != nil && c.keepAlive.Server != nil {
		servers = append(servers, c.keepAlive.Server)
	}
	if c.blockFetch != nil && c.blockFetch.Server != nil {
		servers = append(servers, c.blockFetch.Server)
	}
	if c.txSubmission != nil && c.txSubmission.Server != nil {
		servers = append(servers, c.txSubmission.Server)
	}
	if c.peerSharing != nil && c.peerSharing.Server != nil {
		servers = append(servers, c.peerSharing.Server)
	}
	if c.localStateQuery != nil && c.localStateQuery.Server != nil {
		servers = append(servers, c.localStateQuery.Server)
	}
	if c.leiosNotify != nil && c.leiosNotify.Server != nil {
		servers = append(servers, c.leiosNotify.Server)
	}
	if c.leiosFetch != nil && c.leiosFetch.Server != nil {
		servers = append(servers, c.leiosFetch.Server)
	}
	if c.leiosVotes != nil && c.leiosVotes.Server != nil {
		servers = append(servers, c.leiosVotes.Server)
	}
	if c.localTxMonitor != nil && c.localTxMonitor.Server != nil {
		servers = append(servers, c.localTxMonitor.Server)
	}
	if c.localTxSubmission != nil && c.localTxSubmission.Server != nil {
		servers = append(servers, c.localTxSubmission.Server)
	}
	if c.perasVotes != nil && c.perasVotes.Server != nil {
		servers = append(servers, c.perasVotes.Server)
	}
	if c.localMessageSubmission != nil &&
		c.localMessageSubmission.Server != nil {
		servers = append(servers, c.localMessageSubmission.Server)
	}
	return servers
}

func (c *Connection) lockProtocolSetup() error {
	c.protocolMu.Lock()
	select {
	case <-c.doneChan:
		c.protocolMu.Unlock()
		return errors.New("connection shutting down")
	default:
		return nil
	}
}

// protocolInstancesLocked returns the protocols constructed for this
// connection. The caller must hold c.protocolMu for reading.
func (c *Connection) protocolInstancesLocked() []*protocol.Protocol {
	lockcheck.Held(&c.protocolMu)
	protocols := make([]*protocol.Protocol, 0)
	if c.handshake != nil {
		if c.handshake.Client != nil {
			protocols = append(protocols, c.handshake.Client.Protocol)
		}
		if c.handshake.Server != nil {
			protocols = append(protocols, c.handshake.Server.Protocol)
		}
	}
	if c.chainSync != nil {
		if c.chainSync.Client != nil {
			protocols = append(protocols, c.chainSync.Client.ProtocolInstance())
		}
		if c.chainSync.Server != nil {
			protocols = append(protocols, c.chainSync.Server.ProtocolInstance())
		}
	}
	if c.blockFetch != nil {
		if c.blockFetch.Client != nil {
			protocols = append(
				protocols,
				c.blockFetch.Client.ProtocolInstance(),
			)
		}
		if c.blockFetch.Server != nil {
			protocols = append(
				protocols,
				c.blockFetch.Server.ProtocolInstance(),
			)
		}
	}
	if c.txSubmission != nil {
		if c.txSubmission.Client != nil {
			protocols = append(
				protocols,
				c.txSubmission.Client.ProtocolInstance(),
			)
		}
		if c.txSubmission.Server != nil {
			protocols = append(
				protocols,
				c.txSubmission.Server.ProtocolInstance(),
			)
		}
	}
	if c.keepAlive != nil {
		if c.keepAlive.Client != nil {
			protocols = append(protocols, c.keepAlive.Client.Protocol)
		}
		if c.keepAlive.Server != nil {
			protocols = append(protocols, c.keepAlive.Server.ProtocolInstance())
		}
	}
	if c.localStateQuery != nil {
		if c.localStateQuery.Client != nil {
			protocols = append(protocols, c.localStateQuery.Client.Protocol)
		}
		if c.localStateQuery.Server != nil {
			protocols = append(
				protocols,
				c.localStateQuery.Server.ProtocolInstance(),
			)
		}
	}
	if c.localTxSubmission != nil {
		if c.localTxSubmission.Client != nil {
			protocols = append(protocols, c.localTxSubmission.Client.Protocol)
		}
		if c.localTxSubmission.Server != nil {
			protocols = append(
				protocols,
				c.localTxSubmission.Server.ProtocolInstance(),
			)
		}
	}
	if c.localTxMonitor != nil {
		if c.localTxMonitor.Client != nil {
			protocols = append(protocols, c.localTxMonitor.Client.Protocol)
		}
		if c.localTxMonitor.Server != nil {
			protocols = append(
				protocols,
				c.localTxMonitor.Server.ProtocolInstance(),
			)
		}
	}
	if c.peerSharing != nil {
		if c.peerSharing.Client != nil {
			protocols = append(protocols, c.peerSharing.Client.Protocol)
		}
		if c.peerSharing.Server != nil {
			protocols = append(
				protocols,
				c.peerSharing.Server.ProtocolInstance(),
			)
		}
	}
	if c.leiosNotify != nil {
		if c.leiosNotify.Client != nil {
			protocols = append(protocols, c.leiosNotify.Client.Protocol)
		}
		if c.leiosNotify.Server != nil {
			protocols = append(
				protocols,
				c.leiosNotify.Server.ProtocolInstance(),
			)
		}
	}
	if c.leiosFetch != nil {
		if c.leiosFetch.Client != nil {
			protocols = append(protocols, c.leiosFetch.Client.Protocol)
		}
		if c.leiosFetch.Server != nil {
			protocols = append(
				protocols,
				c.leiosFetch.Server.ProtocolInstance(),
			)
		}
	}
	if c.leiosVotes != nil {
		if c.leiosVotes.Client != nil {
			protocols = append(protocols, c.leiosVotes.Client.Protocol)
		}
		if c.leiosVotes.Server != nil {
			protocols = append(
				protocols,
				c.leiosVotes.Server.ProtocolInstance(),
			)
		}
	}
	if c.perasVotes != nil {
		if c.perasVotes.Client != nil {
			protocols = append(protocols, c.perasVotes.Client.Protocol)
		}
		if c.perasVotes.Server != nil {
			protocols = append(
				protocols,
				c.perasVotes.Server.ProtocolInstance(),
			)
		}
	}
	if c.localMessageSubmission != nil {
		if c.localMessageSubmission.Client != nil {
			protocols = append(
				protocols,
				c.localMessageSubmission.Client.Protocol,
			)
		}
		if c.localMessageSubmission.Server != nil {
			protocols = append(
				protocols,
				c.localMessageSubmission.Server.ProtocolInstance(),
			)
		}
	}
	if c.localMessageNotification != nil {
		if c.localMessageNotification.Client != nil {
			protocols = append(
				protocols,
				c.localMessageNotification.Client.Protocol,
			)
		}
		if c.localMessageNotification.Server != nil {
			protocols = append(
				protocols,
				c.localMessageNotification.Server.ProtocolInstance(),
			)
		}
	}
	return protocols
}

// setupConnection establishes the muxer, configures and starts the handshake process, and initializes
// the appropriate mini-protocols
func (c *Connection) setupConnection() error {
	// Check network magic value
	if c.networkMagic == 0 {
		return fmt.Errorf(
			"invalid network magic value provided: %d",
			c.networkMagic,
		)
	}
	// DMQ mode is a node-to-client variant; it cannot be combined with
	// node-to-node mode on the same connection.
	if c.useDMQProtocol && c.useNodeToNodeProto {
		return errors.New("WithDMQ and WithNodeToNode are mutually exclusive")
	}
	protoVersions, err := c.protocolVersionMap()
	if err != nil {
		return err
	}

	// Start Goroutine to shutdown when doneChan is closed
	doneChan := make(chan any)
	c.setupMu.Lock()
	c.doneChan = doneChan
	closeRequested := c.closeRequested
	c.setupMu.Unlock()
	go func() {
		<-doneChan
		c.shutdown()
	}()
	if closeRequested {
		c.requestClose()
	}
	if c.beforeMuxerHook != nil {
		c.beforeMuxerHook()
	}
	// Populate connection ID
	c.id = connection.NewConnectionId(c.conn.LocalAddr(), c.conn.RemoteAddr())
	// Create muxer instance, unless a Close has already begun shutdown,
	// which would not see a muxer created after it read c.muxer.
	c.setupMu.Lock()
	select {
	case <-doneChan:
		c.setupMu.Unlock()
		_ = c.conn.Close()
		return fmt.Errorf("connection shutdown initiated: %w", io.EOF)
	default:
	}
	if c.muxerSegmentReadTimeout != nil {
		c.muxer = muxer.NewWithSegmentReadTimeout(
			c.conn,
			*c.muxerSegmentReadTimeout,
		)
	} else {
		c.muxer = muxer.New(c.conn)
	}
	c.setupMu.Unlock()
	// Start Goroutine to pass along errors from the muxer
	c.goTracked(func() {
		select {
		case <-c.doneChan:
			return
		case err, ok := <-c.muxer.ErrorChan():
			// Break out of goroutine if muxer's error channel is closed
			if !ok {
				return
			}
			// When the connection is closed after all protocols have been
			// gracefully stopped (e.g. the remote peer sent Done messages
			// for chain-sync, block-fetch, and tx-submission before closing),
			// we suppress the error so the consumer does not see a spurious
			// connection-closed error.
			var connErr *muxer.ConnectionClosedError
			if errors.As(err, &connErr) && c.allProtocolsIdle() {
				// All protocols finished gracefully; suppress the error
				c.requestClose()
				return
			}
			if errors.As(err, &connErr) {
				// Pass through ConnectionClosedError from muxer
				c.closeWithError(err)
			} else {
				// Wrap error message to denote it comes from the muxer
				c.closeWithError(fmt.Errorf("muxer error: %w", err))
			}
		}
	})
	protoOptions := protocol.ProtocolOptions{
		ConnectionId:       c.id,
		ConnectionDoneChan: c.doneChan,
		Muxer:              c.muxer,
		Logger:             c.logger,
		ErrorChan:          c.protoErrorChan,
	}
	if c.useNodeToNodeProto {
		protoOptions.Mode = protocol.ProtocolModeNodeToNode
	} else {
		protoOptions.Mode = protocol.ProtocolModeNodeToClient
	}
	if c.server {
		protoOptions.Role = protocol.ProtocolRoleServer
	} else {
		protoOptions.Role = protocol.ProtocolRoleClient
	}
	// Perform handshake
	var handshakeFullDuplex bool
	handshakeOptions := []handshake.HandshakeOptionFunc{}
	if c.handshakeStateTimeout > 0 {
		handshakeOptions = append(
			handshakeOptions,
			handshake.WithTimeout(c.handshakeStateTimeout),
		)
	}
	handshakeOptions = append(handshakeOptions,
		handshake.WithProtocolVersionMap(protoVersions),
		handshake.WithFinishedFunc(
			func(ctx handshake.CallbackContext, version uint16, versionData protocol.VersionData) error {
				// Only a query reply finishes without a negotiated version,
				// and mini-protocols are not started in query mode.
				if c.queryMode &&
					(version != 0 || c.queryReplyVersionMap == nil) {
					return errors.New(
						"handshake query finished without a query reply",
					)
				}
				knownVersion := protocol.GetProtocolVersion(version).
					NewVersionDataFromCborFunc != nil
				if !c.queryMode && (!knownVersion || versionData == nil) {
					return fmt.Errorf(
						"handshake finished without an accepted version: %d",
						version,
					)
				}
				c.handshakeVersion = version
				c.handshakeVersionData = versionData
				if c.useNodeToNodeProto && versionData != nil {
					if versionData.DiffusionMode() == protocol.DiffusionModeInitiatorAndResponder {
						handshakeFullDuplex = true
					}
				}
				close(c.handshakeFinishedChan)
				return nil
			},
		),
		handshake.WithQueryReplyFunc(
			func(ctx handshake.CallbackContext, versionMap protocol.ProtocolVersionMap) error {
				c.queryReplyVersionMap = versionMap
				return nil
			},
		),
	)
	handshakeConfig := handshake.NewConfig(handshakeOptions...)
	if c.beforeHandshakeHook != nil {
		c.beforeHandshakeHook()
	}
	// shutdown reads c.handshake under protocolMu. Publishing it there,
	// after checking doneChan, orders the two: shutdown either finds the
	// handshake and stops it, or setup finds doneChan closed and creates
	// none, instead of starting one that nothing stops.
	if err := c.lockProtocolSetup(); err != nil {
		return fmt.Errorf("connection shutdown initiated: %w", io.EOF)
	}
	c.handshake = handshake.New(protoOptions, &handshakeConfig)
	c.protocolMu.Unlock()
	if c.server {
		c.handshake.Server.Start()
	} else {
		c.handshake.Client.Start()
	}
	c.muxer.StartOnce()
	// Wait for handshake completion or error
	handshakeTimer := time.NewTimer(c.handshakeTimeout)
	defer handshakeTimer.Stop()
	select {
	case <-c.doneChan:
		// Wait for the teardown, as the other cases do: it joins the
		// handshake's loops, so FinishedFunc cannot write handshakeVersion
		// after Dial has returned.
		_ = c.Close(context.Background())
		return fmt.Errorf("connection shutdown initiated: %w", io.EOF)
	case err := <-c.protoErrorChan:
		// Shutdown the connection and return the error
		_ = c.Close(context.Background())
		return err
	case <-c.handshakeFinishedChan:
		// This is purposely empty, but we need this case to break out when this channel is closed
	case <-handshakeTimer.C:
		_ = c.Close(context.Background())
		return fmt.Errorf(
			"handshake did not complete within %s",
			c.handshakeTimeout,
		)
	}
	// In query mode, the connection is terminated after the query reply. Return without
	// setting up any mini-protocols.
	if c.queryMode {
		return nil
	}
	// Provide the negotiated protocol version to the various mini-protocols
	protoOptions.Version = c.handshakeVersion
	if c.beforeProtocolErrorForwarderHook != nil {
		c.beforeProtocolErrorForwarderHook()
	}
	// Start Goroutine to pass along errors from the mini-protocols
	c.goTracked(func() {
		select {
		case <-c.doneChan:
			// Return if we're shutting down
			return
		case err, ok := <-c.protoErrorChan:
			// The channel is closed, which means we're already shutting down
			if !ok {
				return
			}
			c.closeWithError(fmt.Errorf("protocol error: %w", err))
		}
	})
	// Configure the relevant mini-protocols
	if c.useNodeToNodeProto {
		versionNtN := protocol.GetProtocolVersion(c.handshakeVersion)
		protoOptions.Mode = protocol.ProtocolModeNodeToNode
		if err := c.lockProtocolSetup(); err != nil {
			return err
		}
		c.chainSync = chainsync.New(protoOptions, c.chainSyncConfig)
		blockFetchConfig := c.blockFetchConfig
		if blockFetchConfig != nil {
			cfg := *blockFetchConfig
			cfg.CompressionEnabled = cfg.CompressionEnabled &&
				versionNtN.EnableDijkstraEra
			blockFetchConfig = &cfg
		}
		c.blockFetch = blockfetch.New(protoOptions, blockFetchConfig)
		c.txSubmission = txsubmission.New(protoOptions, c.txSubmissionConfig)
		if versionNtN.EnableKeepAliveProtocol {
			c.keepAlive = keepalive.New(protoOptions, c.keepAliveConfig)
		}
		if versionNtN.EnablePeerSharingProtocol {
			// Snapshot the operator-supplied config (if any) and overlay the
			// handshake's PeerSharing-mode outcome so client/server guards
			// can refuse traffic when either side advertised NoPeerSharing.
			// When no operator config was supplied, fall back to NewConfig()
			// rather than a zero-value Config — the latter would silently
			// drop the default BusyTimeout and allow unbounded waits in the
			// client's stateBusy phase.
			// Disabled flags are positive signals: zero value preserves the
			// permissive legacy behaviour for direct callers of New that do
			// not perform a handshake.
			var psCfg peersharing.Config
			if c.peerSharingConfig != nil {
				psCfg = *c.peerSharingConfig
			} else {
				psCfg = peersharing.NewConfig()
			}
			psCfg.LocalDisabled = !c.peerSharingEnabled
			psCfg.RemoteDisabled = c.handshakeVersionData != nil &&
				!c.handshakeVersionData.PeerSharing()
			c.peerSharing = peersharing.New(protoOptions, &psCfg)
		}
		if c.leiosNotifyConfig != nil {
			c.leiosNotify = leiosnotify.New(protoOptions, c.leiosNotifyConfig)
		}
		if c.leiosFetchConfig != nil {
			c.leiosFetch = leiosfetch.New(protoOptions, c.leiosFetchConfig)
		}
		if c.leiosVotesConfig != nil {
			leiosVotes, err := leiosvotes.New(
				protoOptions,
				c.leiosVotesConfig,
			)
			if err != nil {
				// Release the setup lock first: Close takes it to stop
				// the protocols.
				c.protocolMu.Unlock()
				_ = c.Close(context.Background())
				return fmt.Errorf("create LeiosVotes protocol: %w", err)
			}
			c.leiosVotes = leiosVotes
		}
		if c.perasVotesConfig != nil && c.handshakeVersion >= 17 {
			if versionData, ok := c.handshakeVersionData.(interface {
				PerasSupported() bool
			}); ok && versionData.PerasSupported() {
				c.perasVotes = perasvotes.New(protoOptions, c.perasVotesConfig)
			}
		}
		c.protocolsReady = true
		c.protocolMu.Unlock()
		// Register server protocols early to avoid race conditions where messages arrive
		if (c.fullDuplex && handshakeFullDuplex) || c.server {
			c.blockFetch.Server.EnsureRegistered()
			c.chainSync.Server.EnsureRegistered()
			c.txSubmission.Server.EnsureRegistered()
			if c.keepAlive != nil {
				c.keepAlive.Server.EnsureRegistered()
			}
			if c.peerSharing != nil {
				c.peerSharing.Server.EnsureRegistered()
			}
			if c.leiosNotify != nil {
				c.leiosNotify.Server.EnsureRegistered()
			}
			if c.leiosFetch != nil {
				c.leiosFetch.Server.EnsureRegistered()
			}
			if c.leiosVotes != nil {
				c.leiosVotes.Server.EnsureRegistered()
			}
			if c.perasVotes != nil {
				c.perasVotes.Server.ProtocolInstance().EnsureRegistered()
			}
		}
		// Start protocols
		if !c.delayProtocolStart {
			if (c.fullDuplex && handshakeFullDuplex) || !c.server {
				c.blockFetch.Client.Start()
				c.chainSync.Client.Start()
				c.txSubmission.Client.Start()
				if c.keepAlive != nil && c.sendKeepAlives {
					c.keepAlive.Client.Start()
				}
				if c.peerSharing != nil {
					c.peerSharing.Client.Start()
				}
				if c.leiosNotify != nil {
					c.leiosNotify.Client.Start()
				}
				if c.leiosFetch != nil {
					c.leiosFetch.Client.Start()
				}
				if c.leiosVotes != nil {
					c.leiosVotes.Client.Start()
				}
				if c.perasVotes != nil {
					c.perasVotes.Client.Start()
				}
			}
			if (c.fullDuplex && handshakeFullDuplex) || c.server {
				c.blockFetch.Server.Start()
				c.chainSync.Server.Start()
				c.txSubmission.Server.Start()
				if c.keepAlive != nil {
					c.keepAlive.Server.Start()
				}
				if c.peerSharing != nil {
					c.peerSharing.Server.Start()
				}
				if c.leiosNotify != nil {
					c.leiosNotify.Server.Start()
				}
				if c.leiosFetch != nil {
					c.leiosFetch.Server.Start()
				}
				if c.leiosVotes != nil {
					c.leiosVotes.Server.Start()
				}
				if c.perasVotes != nil {
					c.perasVotes.Server.Start()
				}
			}
		}
	} else if c.useDMQProtocol {
		// DMQ N2C: only LocalMessageSubmission (proto 14) and
		// LocalMessageNotification (proto 15) are valid on this
		// connection. No chain-sync, no localTxSubmission, etc.
		protoOptions.Mode = protocol.ProtocolModeNodeToClient
		if err := c.lockProtocolSetup(); err != nil {
			return err
		}
		c.localMessageSubmission = localmessagesubmission.New(
			protoOptions,
			c.localMessageSubmissionConfig,
		)
		c.localMessageNotification = localmessagenotification.New(
			protoOptions,
			c.localMessageNotificationConfig,
		)
		c.protocolsReady = true
		c.protocolMu.Unlock()
		// Register server protocols early to avoid race conditions
		if (c.fullDuplex && handshakeFullDuplex) || c.server {
			c.localMessageSubmission.Server.EnsureRegistered()
			c.localMessageNotification.Server.EnsureRegistered()
		}
		// Start protocols
		if !c.delayProtocolStart {
			if (c.fullDuplex && handshakeFullDuplex) || !c.server {
				c.localMessageSubmission.Client.Start()
				c.localMessageNotification.Client.Start()
			}
			if (c.fullDuplex && handshakeFullDuplex) || c.server {
				c.localMessageSubmission.Server.Start()
				c.localMessageNotification.Server.Start()
			}
		}
	} else {
		versionNtC := protocol.GetProtocolVersion(c.handshakeVersion)
		protoOptions.Mode = protocol.ProtocolModeNodeToClient
		if err := c.lockProtocolSetup(); err != nil {
			return err
		}
		c.chainSync = chainsync.New(protoOptions, c.chainSyncConfig)
		c.localTxSubmission = localtxsubmission.New(protoOptions, c.localTxSubmissionConfig)
		if versionNtC.EnableLocalQueryProtocol {
			c.localStateQuery = localstatequery.New(protoOptions, c.localStateQueryConfig)
		}
		if versionNtC.EnableLocalTxMonitorProtocol {
			c.localTxMonitor = localtxmonitor.New(protoOptions, c.localTxMonitorConfig)
		}
		c.protocolsReady = true
		c.protocolMu.Unlock()
		// Register server protocols early to avoid race conditions where messages arrive
		if (c.fullDuplex && handshakeFullDuplex) || c.server {
			c.chainSync.Server.EnsureRegistered()
			c.localTxSubmission.Server.EnsureRegistered()
			if c.localStateQuery != nil {
				c.localStateQuery.Server.EnsureRegistered()
			}
			if c.localTxMonitor != nil {
				c.localTxMonitor.Server.EnsureRegistered()
			}
		}
		// Start protocols
		if !c.delayProtocolStart {
			if (c.fullDuplex && handshakeFullDuplex) || !c.server {
				c.chainSync.Client.Start()
				c.localTxSubmission.Client.Start()
				if c.localStateQuery != nil {
					c.localStateQuery.Client.Start()
				}
				if c.localTxMonitor != nil {
					c.localTxMonitor.Client.Start()
				}
			}
			if (c.fullDuplex && handshakeFullDuplex) || c.server {
				c.chainSync.Server.Start()
				c.localTxSubmission.Server.Start()
				if c.localStateQuery != nil {
					c.localStateQuery.Server.Start()
				}
				if c.localTxMonitor != nil {
					c.localTxMonitor.Server.Start()
				}
			}
		}
	}
	// Start muxer
	diffusionMode := muxer.DiffusionModeInitiator
	if handshakeFullDuplex {
		diffusionMode = muxer.DiffusionModeInitiatorAndResponder
	} else if c.server {
		diffusionMode = muxer.DiffusionModeResponder
	}
	c.muxer.SetDiffusionMode(diffusionMode)
	if !c.delayMuxerStart {
		c.muxer.Start()
	}
	return nil
}
