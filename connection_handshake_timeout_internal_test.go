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

package ouroboros

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

// silentPeer is the far end of a connection whose peer reads the
// handshake proposal and never answers.
type silentPeer struct {
	conn net.Conn
	// proposed is closed once the first bytes of the proposal arrive,
	// which happens only after setup has started the handshake protocol.
	proposed chan struct{}
}

// dialSilentPeer runs setupConnection against a silentPeer. It returns
// the connection when setup is about to create its handshake protocol,
// the peer, and a channel that receives setup's result.
func dialSilentPeer(
	t *testing.T,
	timeout time.Duration,
	hook func(c *Connection),
) (*Connection, *silentPeer, <-chan error) {
	t.Helper()
	local, peerConn := net.Pipe()
	peer := &silentPeer{conn: peerConn, proposed: make(chan struct{})}
	go func() {
		buf := make([]byte, 1)
		if _, err := io.ReadFull(peerConn, buf); err != nil {
			return
		}
		close(peer.proposed)
		_, _ = io.Copy(io.Discard, peerConn)
	}()
	created := make(chan *Connection, 1)
	result := make(chan error, 1)
	go func() {
		_, err := New(
			WithConnection(local),
			WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
			WithHandshakeTimeout(timeout),
			func(c *Connection) {
				c.beforeHandshakeHook = func() {
					if hook != nil {
						hook(c)
					}
					created <- c
				}
			},
		)
		result <- err
	}()
	select {
	case c := <-created:
		return c, peer, result
	case err := <-result:
		// The hook runs on the goroutine that later sends result, so a
		// connection the hook sent is already in created. When the hook
		// ends setup, both channels are ready and select picks either.
		select {
		case c := <-created:
			// Hand the result back for the caller to read.
			result <- err
			return c, peer, result
		default:
		}
		t.Fatalf("setup returned before creating the handshake: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("setup did not reach the handshake")
	}
	return nil, nil, nil
}

// TestHandshakeTimeoutTearsDownOnce checks the handshake timer case: it
// closes the connection, Dial returns only after the teardown has finished,
// and no mini-protocol was created.
func TestHandshakeTimeoutTearsDownOnce(t *testing.T) {
	defer goleak.VerifyNone(t)
	c, peer, result := dialSilentPeer(t, 50*time.Millisecond, nil)
	defer func() { _ = peer.conn.Close() }()
	var err error
	select {
	case err = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("handshake timeout did not end setup")
	}
	require.ErrorContains(t, err, "handshake did not complete within")
	select {
	case <-c.connClosedChan:
	default:
		t.Fatal("Dial returned before the teardown finished")
	}
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	require.False(t, c.protocolsReady, "mini-protocols set up after a handshake timeout")
	require.Nil(t, c.keepAlive)
	require.Nil(t, c.chainSync)
	// A second Close finds everything torn down and returns at once.
	require.NoError(t, c.Close(context.Background()))
}

// TestCloseBeforeHandshakeCreatesNone checks that a Close landing after the
// muxer is created and before the handshake protocol is tears the
// connection down without it, and setup does not create and start one
// afterwards. Shutdown reads c.handshake under protocolMu; a handshake
// published without it, after shutdown has read none, is a data race and
// an instance nothing stops.
func TestCloseBeforeHandshakeCreatesNone(t *testing.T) {
	defer goleak.VerifyNone(t)
	c, peer, result := dialSilentPeer(t, time.Minute, func(c *Connection) {
		require.NoError(t, c.Close(context.Background()))
	})
	defer func() { _ = peer.conn.Close() }()
	var err error
	select {
	case err = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("setup did not return after Close")
	}
	require.ErrorIs(t, err, io.EOF, "setup did not report the shutdown: %v", err)
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	require.Nil(t, c.handshake, "setup created a handshake protocol after the teardown")
}

// TestDialReturnsAfterTeardownOnClose checks that when a Close from another
// goroutine ends the handshake wait, Dial returns only once the teardown has joined the
// handshake protocol's loops, so its FinishedFunc does not write
// handshakeVersion after Dial has returned. The test holds the teardown at
// its last step and checks that Dial is still waiting.
func TestDialReturnsAfterTeardownOnClose(t *testing.T) {
	defer goleak.VerifyNone(t)
	c, peer, result := dialSilentPeer(t, time.Minute, func(c *Connection) {
		// shutdown takes trackMu after it has joined the protocol loops
		// and before it closes connClosedChan.
		c.trackMu.Lock()
	})
	defer func() { _ = peer.conn.Close() }()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			c.trackMu.Unlock()
		}
	}
	defer unlock()
	select {
	case <-peer.proposed:
	case <-time.After(5 * time.Second):
		t.Fatal("setup did not send the handshake proposal")
	}
	c.requestClose()
	select {
	case err := <-result:
		t.Fatalf("Dial returned before the teardown finished: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	var err error
	select {
	case err = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("setup did not return after the teardown")
	}
	require.True(t, errors.Is(err, io.EOF), "setup did not report the shutdown: %v", err)
	select {
	case <-c.connClosedChan:
	default:
		t.Fatal("Dial returned before the teardown finished")
	}
}

// TestHandshakeStateTimeoutOption checks that WithHandshakeStateTimeout
// sets the node-to-node Propose state timeout: a listener whose peer never
// proposes fails on the state timeout, long before the setup limit.
func TestHandshakeStateTimeoutOption(t *testing.T) {
	defer goleak.VerifyNone(t)
	local, peerConn := net.Pipe()
	defer func() { _ = peerConn.Close() }()
	go func() { _, _ = io.Copy(io.Discard, peerConn) }()
	start := time.Now()
	result := make(chan error, 1)
	go func() {
		_, err := New(
			WithConnection(local),
			WithServer(true),
			WithNodeToNode(true),
			WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
			WithHandshakeTimeout(time.Minute),
			WithHandshakeStateTimeout(100*time.Millisecond),
		)
		result <- err
	}()
	select {
	case err := <-result:
		require.Error(t, err)
		require.NotContains(t, err.Error(), "handshake did not complete")
		require.Less(t, time.Since(start), 5*time.Second)
	case <-time.After(10 * time.Second):
		t.Fatal("state timeout did not end setup")
	}
}

// TestCloseEndsPendingHandshakeBeforeStateTimeout checks that closing a
// connection whose handshake is pending ends setup at once. The state
// timeout is set far beyond the test, so a prompt end can only come from
// the close.
func TestCloseEndsPendingHandshakeBeforeStateTimeout(t *testing.T) {
	defer goleak.VerifyNone(t)
	local, peerConn := net.Pipe()
	defer func() { _ = peerConn.Close() }()
	go func() { _, _ = io.Copy(io.Discard, peerConn) }()
	created := make(chan *Connection, 1)
	result := make(chan error, 1)
	go func() {
		_, err := New(
			WithConnection(local),
			WithServer(true),
			WithNodeToNode(true),
			WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
			WithHandshakeTimeout(time.Hour),
			WithHandshakeStateTimeout(time.Hour),
			func(c *Connection) {
				c.beforeHandshakeHook = func() { created <- c }
			},
		)
		result <- err
	}()
	var c *Connection
	select {
	case c = <-created:
	case <-time.After(5 * time.Second):
		t.Fatal("setup did not reach the handshake")
	}
	require.Eventually(t, func() bool {
		c.protocolMu.RLock()
		defer c.protocolMu.RUnlock()
		return c.handshake != nil
	}, 5*time.Second, 5*time.Millisecond, "handshake never started")
	closeCtx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()
	require.NoError(t, c.Close(closeCtx))
	select {
	case err := <-result:
		require.Error(t, err)
		require.NotContains(t, err.Error(), "handshake did not complete")
	case <-time.After(5 * time.Second):
		t.Fatal("close did not end the pending handshake")
	}
}
