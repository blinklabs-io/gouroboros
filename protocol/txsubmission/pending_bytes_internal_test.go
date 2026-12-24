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
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// pendingBytesWindow bounds how long the at-limit case waits for a rejection
// that must not arrive. The over-limit case below uses the same window and
// does get its rejection inside it, which is what keeps this long enough to
// be meaningful.
const pendingBytesWindow = time.Second

// rawPeer drives a TxSubmission server over a real muxer on an in-memory
// connection, writing raw muxer segments as an initiating peer would. The
// ouroboros-mock conversation harness cannot express these cases: it puts
// each message in a single muxer segment, and a segment payload is capped at
// muxer.SegmentMaxPayloadLength, so it cannot deliver a message anywhere near
// the pending-message byte limit.
type rawPeer struct {
	server       *Server
	conn         net.Conn
	errorChan    chan error
	outboundRead *outboundByteCounter
}

func newRawPeer(t *testing.T) *rawPeer {
	t.Helper()
	return newRawPeerWithConfig(t, &Config{})
}

func newRawPeerWithConfig(t *testing.T, cfg *Config) *rawPeer {
	t.Helper()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	m.Start()
	peerDone := make(chan struct{})
	outboundRead := &outboundByteCounter{wakeup: make(chan struct{}, 1)}
	go func() {
		_, _ = io.Copy(outboundRead, peerConn)
		close(peerDone)
	}()
	errorChan := make(chan error, 10)
	s := NewServer(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  localConn.LocalAddr(),
			RemoteAddr: localConn.RemoteAddr(),
		},
		Muxer:     m,
		ErrorChan: errorChan,
		Mode:      protocol.ProtocolModeNodeToNode,
	}, cfg)
	s.Start()
	t.Cleanup(func() {
		proto := s.ProtocolInstance()
		proto.Stop(context.Background())
		select {
		case <-proto.DoneChan():
		case <-time.After(5 * time.Second):
			t.Error("protocol did not stop")
		}
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
		select {
		case <-peerDone:
		case <-time.After(5 * time.Second):
			t.Error("peer drain did not stop")
		}
	})
	return &rawPeer{
		server:       s,
		conn:         peerConn,
		errorChan:    errorChan,
		outboundRead: outboundRead,
	}
}

// sendAsSegments writes msg to conn as raw muxer segments, split the way
// Protocol.sendLoop splits an oversized payload. net.Pipe is unbuffered, so
// this returns only once the reader's muxer has read every byte. isResponse
// selects which side the muxer routes the segment to: a responder's segment
// reaches the local initiator (client) and an initiator's reaches the local
// responder (server).
func sendAsSegments(
	t *testing.T,
	conn net.Conn,
	msg protocol.Message,
	isResponse bool,
) {
	t.Helper()
	data, err := cbor.Encode(msg)
	require.NoError(t, err)
	require.NotEmpty(t, data)
	for len(data) > 0 {
		chunkLen := min(len(data), muxer.SegmentMaxPayloadLength)
		segment := muxer.NewSegment(ProtocolId, data[:chunkLen], isResponse)
		require.NotNil(t, segment)
		require.NoError(
			t,
			binary.Write(conn, binary.BigEndian, segment.SegmentHeader),
		)
		_, err := conn.Write(segment.Payload)
		require.NoError(t, err)
		data = data[chunkLen:]
	}
}

func (p *rawPeer) send(t *testing.T, msg protocol.Message) {
	t.Helper()
	sendAsSegments(t, p.conn, msg, false)
}

// replyTxsOfSize returns a MsgReplyTxs whose CBOR encoding is exactly size
// bytes, carried in a single transaction body.
func replyTxsOfSize(t *testing.T, size int) protocol.Message {
	t.Helper()
	bodyLen := 0
	for range 8 {
		msg := NewMsgReplyTxs(
			[]TxBody{{EraId: 6, TxBody: make([]byte, bodyLen)}},
		)
		encoded, err := cbor.Encode(msg)
		require.NoError(t, err)
		if len(encoded) == size {
			return msg
		}
		bodyLen += size - len(encoded)
		require.Positive(
			t,
			bodyLen,
			"cannot shrink a MsgReplyTxs to %d bytes",
			size,
		)
	}
	t.Fatalf("could not build a MsgReplyTxs of exactly %d bytes", size)
	return nil
}

// requireOversizedRejection asserts the peer's message was refused as larger
// than limit.
func requireOversizedRejection(t *testing.T, errChan <-chan error, limit int) {
	t.Helper()
	select {
	case err := <-errChan:
		require.ErrorContains(t, err, "received oversized message")
		require.ErrorContains(
			t,
			err,
			fmt.Sprintf("exceeding limit (%d bytes)", limit),
		)
	case <-time.After(pendingBytesWindow):
		t.Fatalf("a message over the %d byte limit was not rejected", limit)
	}
}

// requireNoOversizedRejection asserts nothing refused the message as
// oversized. The state machine may still refuse it on its own terms.
func requireNoOversizedRejection(t *testing.T, errChan <-chan error) {
	t.Helper()
	select {
	case err := <-errChan:
		require.NotContains(t, err.Error(), "received oversized message")
	case <-time.After(pendingBytesWindow):
	}
}

// requestTxIdsIntoBlocking moves the server into TxIdsBlocking and returns
// once the request has been written to the peer.
func requestTxIdsIntoBlocking(t *testing.T, p *rawPeer) {
	t.Helper()
	p.send(t, NewMsgInit())
	go func() {
		_, _ = p.server.RequestTxIds(true, 1)
	}()
	data, err := cbor.Encode(NewMsgRequestTxIds(true, 0, 1))
	require.NoError(t, err)
	total := int64(binary.Size(muxer.SegmentHeader{}) + len(data))
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for p.outboundRead.count.Load() < total {
		select {
		case <-p.outboundRead.wakeup:
		case <-deadline.C:
			t.Fatal("server request was not written to the peer")
		}
	}
}

// TestInitStateRejectsMessageOverSmallLimit proves the Init state is bounded
// by the small limit, not by the window-derived limit of the larger states.
func TestInitStateRejectsMessageOverSmallLimit(t *testing.T) {
	t.Parallel()
	p := newRawPeer(t)
	p.send(t, replyTxsOfSize(t, SmallMaxPendingMessageBytes+1))
	requireOversizedRejection(t, p.errorChan, SmallMaxPendingMessageBytes)
}

// TestInitStateAdmitsMessageAtSmallLimit is the paired boundary case.
func TestInitStateAdmitsMessageAtSmallLimit(t *testing.T) {
	t.Parallel()
	p := newRawPeer(t)
	p.send(t, replyTxsOfSize(t, SmallMaxPendingMessageBytes))
	requireNoOversizedRejection(t, p.errorChan)
}

// TestTxIdsStateRejectsMessageOverLargeLimit proves the TxIds states take the
// large limit as their ceiling. The protocol's ingress limit is the smaller
// MaxPendingMessageBytes, so ingress backpressure is enabled to reach the
// per-state check instead of an ingress overflow.
func TestTxIdsStateRejectsMessageOverLargeLimit(t *testing.T) {
	t.Parallel()
	p := newRawPeerWithConfig(
		t,
		&Config{InitFunc: func(CallbackContext) error { return nil }},
	)
	requestTxIdsIntoBlocking(t, p)
	p.server.ProtocolInstance().SetIngressBackpressure(true)
	p.send(t, replyTxsOfSize(t, LargeMaxPendingMessageBytes+1))
	requireOversizedRejection(t, p.errorChan, LargeMaxPendingMessageBytes)
}

// TestTxIdsStateAdmitsMessageAtLargeLimit is the paired boundary case; a
// state limit tied to the unacknowledged window would refuse it. Ingress
// backpressure is enabled for the same reason as in the rejection case.
func TestTxIdsStateAdmitsMessageAtLargeLimit(t *testing.T) {
	t.Parallel()
	p := newRawPeerWithConfig(
		t,
		&Config{InitFunc: func(CallbackContext) error { return nil }},
	)
	requestTxIdsIntoBlocking(t, p)
	p.server.ProtocolInstance().SetIngressBackpressure(true)
	p.send(t, replyTxsOfSize(t, LargeMaxPendingMessageBytes))
	requireNoOversizedRejection(t, p.errorChan)
}

// TestStateMapPendingMessageByteLimits pins each state's limit to the
// reference implementation's byteLimitsTxSubmission2: small for the states
// that carry only a few bytes, large for the states that carry a reply. A
// zero limit would also disable the accounting in Protocol.readLoop and
// Protocol.SendMessage on an untrusted node-to-node path.
func TestStateMapPendingMessageByteLimits(t *testing.T) {
	t.Parallel()
	want := map[protocol.State]int{
		stateInit:             SmallMaxPendingMessageBytes,
		stateIdle:             SmallMaxPendingMessageBytes,
		stateTxIdsBlocking:    LargeMaxPendingMessageBytes,
		stateTxIdsNonblocking: LargeMaxPendingMessageBytes,
		stateTxs:              LargeMaxPendingMessageBytes,
		stateDone:             SmallMaxPendingMessageBytes,
	}
	require.Len(t, StateMap, len(want))
	for state, entry := range StateMap {
		limit, ok := want[state]
		require.True(t, ok, "unexpected state %s", state)
		require.Equal(
			t,
			limit,
			entry.PendingMessageByteLimit,
			"state %s",
			state,
		)
	}
}

// windowTxIds returns n distinct transaction IDs, as a peer's MsgRequestTxs
// carries them.
func windowTxIds(n int) []TxId {
	txIds := make([]TxId, 0, n)
	for i := range n {
		txId := TxId{EraId: 6}
		txId.TxId[0] = byte(i)
		txIds = append(txIds, txId)
	}
	return txIds
}

// TestRequestTxsOverUnackedWindowIsRefused proves the client refuses a
// request for more transactions than the unacknowledged window before the
// callback assembles any body. MaxPendingMessageBytes is derived from that
// window, so without this refusal a peer can make the client materialize and
// encode an unbounded reply that SendMessage then rejects as a violation of
// our own.
func TestRequestTxsOverUnackedWindowIsRefused(t *testing.T) {
	t.Parallel()
	var called atomic.Bool
	c := NewClient(
		protocol.ProtocolOptions{Mode: protocol.ProtocolModeNodeToNode},
		&Config{
			RequestTxsFunc: func(CallbackContext, []TxId) ([]TxBody, error) {
				called.Store(true)
				return []TxBody{{EraId: 6}}, nil
			},
		},
	)
	errChan := make(chan error, 1)
	go func() {
		errChan <- c.handleRequestTxs(
			NewMsgRequestTxs(windowTxIds(MaxUnackedTxIds + 1)),
		)
	}()
	select {
	case err := <-errChan:
		require.ErrorIs(t, err, protocol.ErrProtocolViolationRequestExceeded)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"the client began replying to a request beyond the" +
				" unacknowledged window instead of refusing it",
		)
	}
	require.False(
		t,
		called.Load(),
		"the client assembled a reply for a request beyond the window",
	)
}

// TestRequestTxsAtUnackedWindowReachesCallback is the paired boundary case:
// a full window must still be served, so the refusal above cannot be the
// reason this request fails.
func TestRequestTxsAtUnackedWindowReachesCallback(t *testing.T) {
	t.Parallel()
	errCallbackReached := errors.New("callback reached")
	c := NewClient(
		protocol.ProtocolOptions{Mode: protocol.ProtocolModeNodeToNode},
		&Config{
			RequestTxsFunc: func(CallbackContext, []TxId) ([]TxBody, error) {
				return nil, errCallbackReached
			},
		},
	)
	setClientOutstanding(c, windowTxIdAndSizes(MaxUnackedTxIds))
	err := c.handleRequestTxs(
		NewMsgRequestTxs(windowTxIds(MaxUnackedTxIds)),
	)
	require.ErrorIs(t, err, errCallbackReached)
}

// TestServerRequestTxsOverUnackedWindowIsRefused is the sending half: our
// own server must not put a request beyond the window on the wire, where a
// conforming peer is entitled to refuse it.
func TestServerRequestTxsOverUnackedWindowIsRefused(t *testing.T) {
	t.Parallel()
	s := NewServer(
		protocol.ProtocolOptions{Mode: protocol.ProtocolModeNodeToNode},
		&Config{},
	)
	type requestTxsResult struct {
		txs []TxBody
		err error
	}
	resultChan := make(chan requestTxsResult, 1)
	go func() {
		txs, err := s.RequestTxs(windowTxIds(MaxUnackedTxIds + 1))
		resultChan <- requestTxsResult{txs: txs, err: err}
	}()
	select {
	case result := <-resultChan:
		require.ErrorIs(
			t,
			result.err,
			protocol.ErrProtocolViolationRequestExceeded,
		)
		require.Nil(t, result.txs)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"the server queued a request beyond the unacknowledged" +
				" window instead of refusing it",
		)
	}
}

// rawRequestingPeer drives a TxSubmission client over a real muxer on an
// in-memory connection, writing raw muxer segments as the requesting peer
// would. The client is the side that holds a mempool and answers
// MsgRequestTxIds, so this is the path an untrusted peer's request reaches.
type rawRequestingPeer struct {
	client       *Client
	conn         net.Conn
	errorChan    chan error
	outboundRead *outboundByteCounter
}

type outboundByteCounter struct {
	count  atomic.Int64
	wakeup chan struct{}
}

func (c *outboundByteCounter) Write(data []byte) (int, error) {
	c.count.Add(int64(len(data)))
	select {
	case c.wakeup <- struct{}{}:
	default:
	}
	return len(data), nil
}

func (p *rawRequestingPeer) waitForOutboundBytes(t *testing.T, total int64) {
	t.Helper()
	deadline := time.NewTimer(pendingBytesWindow)
	defer deadline.Stop()
	for p.outboundRead.count.Load() < total {
		select {
		case <-p.outboundRead.wakeup:
		case <-deadline.C:
			t.Fatalf(
				"peer read %d outbound bytes, want %d",
				p.outboundRead.count.Load(),
				total,
			)
		}
	}
}

func (p *rawRequestingPeer) waitForOutboundMessage(
	t *testing.T,
	start int64,
	msg protocol.Message,
) {
	t.Helper()
	data, err := cbor.Encode(msg)
	require.NoError(t, err)
	p.waitForOutboundBytes(
		t,
		start+int64(binary.Size(muxer.SegmentHeader{})+len(data)),
	)
}

func newRawRequestingPeer(t *testing.T, cfg *Config) *rawRequestingPeer {
	t.Helper()
	return newRawRequestingPeerAtVersion(t, cfg, 0)
}

// newRawRequestingPeerAtVersion is newRawRequestingPeer on a connection that
// negotiated the given node-to-node version.
func newRawRequestingPeerAtVersion(
	t *testing.T,
	cfg *Config,
	version uint16,
) *rawRequestingPeer {
	t.Helper()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	m.Start()
	peerDone := make(chan struct{})
	outboundRead := &outboundByteCounter{wakeup: make(chan struct{}, 1)}
	go func() {
		_, _ = io.Copy(outboundRead, peerConn)
		close(peerDone)
	}()
	errorChan := make(chan error, 10)
	c := NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  localConn.LocalAddr(),
			RemoteAddr: localConn.RemoteAddr(),
		},
		Muxer:     m,
		ErrorChan: errorChan,
		Mode:      protocol.ProtocolModeNodeToNode,
		Version:   version,
	}, cfg)
	c.Start()
	// Init leaves the Init state for Idle, which is where a peer's
	// MsgRequestTxIds is accepted.
	c.Init()
	p := &rawRequestingPeer{
		client:       c,
		conn:         peerConn,
		errorChan:    errorChan,
		outboundRead: outboundRead,
	}
	t.Cleanup(func() {
		proto := c.ProtocolInstance()
		proto.Stop(context.Background())
		select {
		case <-proto.DoneChan():
		case <-time.After(5 * time.Second):
			t.Error("protocol did not stop")
		}
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
		select {
		case <-peerDone:
		case <-time.After(5 * time.Second):
			t.Error("peer drain did not stop")
		}
	})
	initData, err := cbor.Encode(NewMsgInit())
	require.NoError(t, err)
	p.waitForOutboundBytes(
		t,
		int64(binary.Size(muxer.SegmentHeader{})+len(initData)),
	)
	return p
}

func (p *rawRequestingPeer) send(t *testing.T, msg protocol.Message) {
	t.Helper()
	sendAsSegments(t, p.conn, msg, true)
}

func setClientOutstanding(c *Client, txIds []TxIdAndSize) {
	c.unackedMu.Lock()
	c.unackedTxIds = append([]TxIdAndSize(nil), txIds...)
	c.unackedMu.Unlock()
}

// windowTxIdAndSizes returns n distinct advertised transaction IDs, each
// declaring the largest body a peer may send, as a MsgReplyTxIds carries them.
func windowTxIdAndSizes(n int) []TxIdAndSize {
	txIds := make([]TxIdAndSize, 0, n)
	for i, txId := range windowTxIds(n) {
		txIds = append(txIds, TxIdAndSize{
			TxId: txId,
			Size: uint32(MaxTxWireSizeBytes - i%2),
		})
	}
	return txIds
}

// TestRequestTxIdsOverWindowIsRefusedBeforeTheReply proves a peer cannot use
// the uint16 request field to make the client build a reply larger than its
// own outbound queue limit. MsgRequestTxIds carries a 65,535 request count,
// and a MsgReplyTxIds answering it encodes to roughly 2.6 MB against a
// LargeMaxPendingMessageBytes of 2,500,000: Protocol.enqueueMessage then
// returns ErrProtocolViolationQueueExceeded and calls SendError, tearing the
// connection down over our own limit. The request is refused on the peer's
// terms instead, before the callback assembles anything.
func TestRequestTxIdsOverWindowIsRefusedBeforeTheReply(t *testing.T) {
	t.Parallel()
	var called atomic.Bool
	p := newRawRequestingPeer(t, &Config{
		RequestTxIdsFunc: func(
			_ CallbackContext,
			_ bool,
			_ uint16,
			req uint16,
		) ([]TxIdAndSize, error) {
			called.Store(true)
			return windowTxIdAndSizes(int(req)), nil
		},
	})
	p.send(t, NewMsgRequestTxIds(false, 0, MaxRequestCount))
	select {
	case err := <-p.errorChan:
		require.ErrorIs(
			t,
			err,
			protocol.ErrProtocolViolationRequestExceeded,
		)
		require.NotErrorIs(
			t,
			err,
			protocol.ErrProtocolViolationQueueExceeded,
		)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"a request beyond the unacknowledged window was not refused",
		)
	}
	require.False(
		t,
		called.Load(),
		"the client assembled a reply for a request beyond the window",
	)
}

// TestRequestTxIdsAtWindowReachesCallback is the paired boundary case: a
// request for a full window must still be served, so the refusal above
// cannot be the reason this request fails.
func TestRequestTxIdsAtWindowReachesCallback(t *testing.T) {
	t.Parallel()
	requested := make(chan uint16, 1)
	p := newRawRequestingPeer(t, &Config{
		RequestTxIdsFunc: func(
			_ CallbackContext,
			_ bool,
			_ uint16,
			req uint16,
		) ([]TxIdAndSize, error) {
			requested <- req
			return windowTxIdAndSizes(int(req)), nil
		},
	})
	p.send(t, NewMsgRequestTxIds(true, 0, MaxUnackedTxIds))
	select {
	case req := <-requested:
		require.Equal(t, uint16(MaxUnackedTxIds), req)
	case err := <-p.errorChan:
		t.Fatalf("a request inside the window was refused: %v", err)
	case <-time.After(pendingBytesWindow):
		t.Fatal("a request inside the window never reached the callback")
	}
}

// TestRequestTxIdsWindowClosesAsIdsGoUnacknowledged proves the bound is the
// outstanding window and not a bare per-message cap: a request that would be
// admitted on its own is refused once an unacknowledged reply already fills
// the window. This is the reference implementation's
// unackedNo - ackNo + reqNo > maxUnacked condition
// (Ouroboros.Network.TxSubmission.Outbound).
func TestRequestTxIdsWindowClosesAsIdsGoUnacknowledged(t *testing.T) {
	t.Parallel()
	requested := make(chan uint16, 2)
	p := newRawRequestingPeer(t, &Config{
		RequestTxIdsFunc: func(
			_ CallbackContext,
			_ bool,
			_ uint16,
			req uint16,
		) ([]TxIdAndSize, error) {
			requested <- req
			return windowTxIdAndSizes(int(req)), nil
		},
	})
	outboundStart := p.outboundRead.count.Load()
	p.send(t, NewMsgRequestTxIds(true, 0, MaxUnackedTxIds))
	select {
	case req := <-requested:
		require.Equal(t, uint16(MaxUnackedTxIds), req)
	case <-time.After(pendingBytesWindow):
		t.Fatal("the first full-window request never reached the callback")
	}
	p.waitForOutboundMessage(
		t,
		outboundStart,
		NewMsgReplyTxIds(windowTxIdAndSizes(MaxUnackedTxIds)),
	)
	// Messages are handled in order on one receive loop, so the reply above
	// is already accounted for by the time this request is handled.
	p.send(t, NewMsgRequestTxIds(false, 0, 1))
	select {
	case err := <-p.errorChan:
		require.ErrorIs(
			t,
			err,
			protocol.ErrProtocolViolationRequestExceeded,
		)
	case req := <-requested:
		t.Fatalf(
			"a request for %d more IDs was served with a full window",
			req,
		)
	case <-time.After(pendingBytesWindow):
		t.Fatal("a request past a full window was not refused")
	}
}

// TestRequestTxIdsWindowReopensOnAcknowledgement is the paired case: the same
// request is served once the peer acknowledges what it was holding, so
// TestRequestTxIdsWindowClosesAsIdsGoUnacknowledged cannot be passing because
// a second request is refused unconditionally.
func TestRequestTxIdsWindowReopensOnAcknowledgement(t *testing.T) {
	t.Parallel()
	requested := make(chan uint16, 2)
	p := newRawRequestingPeer(t, &Config{
		RequestTxIdsFunc: func(
			_ CallbackContext,
			_ bool,
			_ uint16,
			req uint16,
		) ([]TxIdAndSize, error) {
			requested <- req
			return windowTxIdAndSizes(int(req)), nil
		},
	})
	outboundStart := p.outboundRead.count.Load()
	p.send(t, NewMsgRequestTxIds(true, 0, MaxUnackedTxIds))
	select {
	case req := <-requested:
		require.Equal(t, uint16(MaxUnackedTxIds), req)
	case <-time.After(pendingBytesWindow):
		t.Fatal("the first full-window request never reached the callback")
	}
	p.waitForOutboundMessage(
		t,
		outboundStart,
		NewMsgReplyTxIds(windowTxIdAndSizes(MaxUnackedTxIds)),
	)
	p.send(t, NewMsgRequestTxIds(true, MaxUnackedTxIds, MaxUnackedTxIds))
	select {
	case req := <-requested:
		require.Equal(t, uint16(MaxUnackedTxIds), req)
	case err := <-p.errorChan:
		t.Fatalf("a request inside the reopened window was refused: %v", err)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"a request inside the reopened window never reached the callback",
		)
	}
}

// TestRequestTxIdsAckOverOutstandingIsRefused covers the other half of the
// reference condition: acknowledging more IDs than were ever sent
// (ProtocolErrorAckedTooManyTxids) would otherwise credit the window with
// capacity the peer never earned.
func TestRequestTxIdsAckOverOutstandingIsRefused(t *testing.T) {
	t.Parallel()
	var called atomic.Bool
	p := newRawRequestingPeer(t, &Config{
		RequestTxIdsFunc: func(
			_ CallbackContext,
			_ bool,
			_ uint16,
			req uint16,
		) ([]TxIdAndSize, error) {
			called.Store(true)
			return windowTxIdAndSizes(int(req)), nil
		},
	})
	p.send(t, NewMsgRequestTxIds(false, 1, 1))
	select {
	case err := <-p.errorChan:
		require.ErrorIs(
			t,
			err,
			protocol.ErrProtocolViolationRequestExceeded,
		)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"an acknowledgement of IDs that were never sent was accepted",
		)
	}
	require.False(
		t,
		called.Load(),
		"the client served a request carrying an unearned acknowledgement",
	)
}

// TestServerRequestTxIdsOverUnackedWindowIsRefused is the sending half: our
// own server must not put a txid request beyond the window on the wire, where
// a conforming peer is entitled to refuse it.
func TestServerRequestTxIdsOverUnackedWindowIsRefused(t *testing.T) {
	t.Parallel()
	s := NewServer(
		protocol.ProtocolOptions{Mode: protocol.ProtocolModeNodeToNode},
		&Config{},
	)
	type requestTxIdsOutcome struct {
		txIds []TxIdAndSize
		err   error
	}
	resultChan := make(chan requestTxIdsOutcome, 1)
	go func() {
		txIds, err := s.RequestTxIds(false, MaxUnackedTxIds+1)
		resultChan <- requestTxIdsOutcome{txIds: txIds, err: err}
	}()
	select {
	case result := <-resultChan:
		require.ErrorIs(
			t,
			result.err,
			protocol.ErrProtocolViolationRequestExceeded,
		)
		require.Nil(t, result.txIds)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"the server queued a txid request beyond the unacknowledged" +
				" window instead of refusing it",
		)
	}
}

// maxSizeTxBodies returns n transaction bodies of the largest size a peer may
// send, the shape a mempool holding full transactions produces.
func maxSizeTxBodies(n int) []TxBody {
	bodies := make([]TxBody, 0, n)
	for range n {
		bodies = append(
			bodies,
			TxBody{EraId: 6, TxBody: make([]byte, MaxTxWireSizeBytes)},
		)
	}
	return bodies
}

// TestRequestTxIdsRefusesAnOverReturningCallback bounds the reply as well as
// the request. A RequestTxIdsFunc returning more IDs than the peer asked for
// puts a MsgReplyTxIds on the wire that a conforming peer rejects, and leaves
// the client's own unacknowledged window over MaxUnackedTxIds, so the peer's
// next conforming request is refused. The reference implementation cannot
// reach this state: it reads its own mempool and clamps with
// take reqNo (Ouroboros.Network.TxSubmission.Outbound). Here the IDs come
// from a caller-supplied callback, and truncating them would announce a
// different set than the caller recorded, so the reply is refused instead.
func TestRequestTxIdsRefusesAnOverReturningCallback(t *testing.T) {
	t.Parallel()
	p := newRawRequestingPeer(t, &Config{
		RequestTxIdsFunc: func(
			_ CallbackContext,
			_ bool,
			_ uint16,
			_ uint16,
		) ([]TxIdAndSize, error) {
			return windowTxIdAndSizes(MaxUnackedTxIds), nil
		},
	})
	p.send(t, NewMsgRequestTxIds(true, 0, 1))
	select {
	case err := <-p.errorChan:
		require.ErrorIs(t, err, protocol.ErrProtocolViolationRequestExceeded)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"a reply announcing more transaction IDs than were requested" +
				" was put on the wire",
		)
	}
	p.client.unackedMu.Lock()
	defer p.client.unackedMu.Unlock()
	require.Empty(
		t,
		p.client.unackedTxIds,
		"a refused reply still counted against the unacknowledged window",
	)
}

// TestRequestTxIdsAcceptsACallbackReplyWithinTheRequest is the paired case: a
// callback answering a full-window request exactly is served, so the refusal
// above cannot be unconditional.
func TestRequestTxIdsAcceptsACallbackReplyWithinTheRequest(t *testing.T) {
	t.Parallel()
	p := newRawRequestingPeer(t, &Config{
		RequestTxIdsFunc: func(
			_ CallbackContext,
			_ bool,
			_ uint16,
			req uint16,
		) ([]TxIdAndSize, error) {
			return windowTxIdAndSizes(int(req)), nil
		},
	})
	p.send(t, NewMsgRequestTxIds(true, 0, MaxUnackedTxIds))
	select {
	case err := <-p.errorChan:
		t.Fatalf("a reply within the request was refused: %v", err)
	case <-time.After(pendingBytesWindow):
	}
	p.client.unackedMu.Lock()
	defer p.client.unackedMu.Unlock()
	require.Len(t, p.client.unackedTxIds, MaxUnackedTxIds)
}

// TestRequestTxsRefusesAnOverReturningCallback rejects callback output beyond
// the IDs the peer requested before any unrequested body is sent.
func TestRequestTxsRefusesAnOverReturningCallback(t *testing.T) {
	t.Parallel()
	p := newRawRequestingPeer(t, &Config{
		RequestTxsFunc: func(CallbackContext, []TxId) ([]TxBody, error) {
			return maxSizeTxBodies(2 * MaxUnackedTxIds), nil
		},
	})
	setClientOutstanding(p.client, windowTxIdAndSizes(MaxUnackedTxIds))
	p.send(t, NewMsgRequestTxs(windowTxIds(MaxUnackedTxIds)))
	select {
	case err := <-p.errorChan:
		require.ErrorIs(t, err, protocol.ErrProtocolViolationRequestExceeded)
		require.NotErrorIs(
			t,
			err,
			protocol.ErrProtocolViolationQueueExceeded,
		)
	case <-time.After(pendingBytesWindow):
		t.Fatal(
			"a reply carrying more transactions than were requested was" +
				" put on the wire",
		)
	}
}

// TestRequestTxsAcceptsACallbackReplyWithinTheRequest confirms the client
// accepts a full-window request when the callback has no bodies to return.
func TestRequestTxsAcceptsACallbackReplyWithinTheRequest(t *testing.T) {
	t.Parallel()
	var called atomic.Bool
	p := newRawRequestingPeer(t, &Config{
		RequestTxsFunc: func(_ CallbackContext, _ []TxId) ([]TxBody, error) {
			called.Store(true)
			return nil, nil
		},
	})
	setClientOutstanding(p.client, windowTxIdAndSizes(MaxUnackedTxIds))
	p.send(t, NewMsgRequestTxs(windowTxIds(MaxUnackedTxIds)))
	select {
	case err := <-p.errorChan:
		t.Fatalf("a full window of transaction bodies was refused: %v", err)
	case <-time.After(pendingBytesWindow):
	}
	require.True(t, called.Load())
}

// TestServerRequestTxIdsRejectsAnOverLongReplyFromThePeer keeps the receiving
// half under test on its own. Our client now refuses to send an over-long
// reply, so the paired client-and-server case can no longer reach the
// server's check, and an untrusted peer is under no such constraint. The
// reply is delivered through the peer connection for that reason.
func TestServerRequestTxIdsRejectsAnOverLongReplyFromThePeer(t *testing.T) {
	t.Parallel()
	peer := newReplyValidationPeer(t)
	errChan := make(chan error, 1)
	go func() {
		_, err := peer.server.RequestTxIds(true, 1)
		errChan <- err
	}()
	peer.waitForRequest(t)
	peer.send(t, NewMsgReplyTxIds(windowTxIdAndSizes(2)))
	select {
	case err := <-errChan:
		require.ErrorIs(t, err, protocol.ErrProtocolViolationRequestExceeded)
	case <-time.After(pendingBytesWindow):
		t.Fatal("a reply announcing more IDs than requested was accepted")
	}
}
