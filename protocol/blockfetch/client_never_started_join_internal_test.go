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
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

// neverStartedClient builds a client that is never started, over a muxer
// whose peer discards everything. It must run inside a synctest bubble.
// RangeDoneFunc blocks on the returned channel and signals entered.
func neverStartedClient(
	t *testing.T,
) (c *Client, entered <-chan struct{}, release func()) {
	t.Helper()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	m.Start()
	peerDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, peerConn)
		close(peerDone)
	}()
	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	release = func() { releaseOnce.Do(func() { close(releaseCh) }) }
	c = NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  localConn.LocalAddr(),
			RemoteAddr: localConn.RemoteAddr(),
		},
		Muxer:     m,
		ErrorChan: make(chan error, 10),
		Mode:      protocol.ProtocolModeNodeToNode,
	}, &Config{
		RequestPipelining: true,
		RangeTimeout:      time.Minute,
		RangeDoneFunc: func(CallbackContext, error) error {
			enteredOnce.Do(func() { close(enteredCh) })
			<-releaseCh
			return nil
		},
	})
	// Registered first so it runs after the release below.
	t.Cleanup(func() {
		_ = c.Stop(context.Background())
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
		<-peerDone
	})
	t.Cleanup(release)
	return c, enteredCh, release
}

// requestRangeUntilDeadline requests a range and waits for the deadline
// watcher to be inside RangeDoneFunc. The bubble's clock reaches the deadline
// once every goroutine is blocked.
func requestRangeUntilDeadline(
	t *testing.T,
	c *Client,
	entered <-chan struct{},
) {
	t.Helper()
	point := pcommon.NewPoint(100, make([]byte, 32))
	_, err := c.RequestRange(
		context.Background(),
		RangeRequest{Start: point, End: point},
	)
	require.NoError(t, err)
	<-entered
}

// requireBlockedThenReturns asserts that done has not closed while the
// callback is held, and closes once it is released.
func requireBlockedThenReturns(
	t *testing.T,
	done <-chan struct{},
	release func(),
	what string,
) {
	t.Helper()
	synctest.Wait()
	select {
	case <-done:
		t.Fatalf("%s returned while the deadline callback was running", what)
	default:
	}
	release()
	<-done
}

// Stop on a client that was never started returns only once the range
// deadline callback of its protocol has returned.
func TestStopNeverStartedWaitsForDeadlineCallback(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c, entered, release := neverStartedClient(t)
		requestRangeUntilDeadline(t, c, entered)
		stopped := make(chan struct{})
		go func() {
			_ = c.Stop(context.Background())
			close(stopped)
		}()
		requireBlockedThenReturns(t, stopped, release, "Stop")
	})
}

// Start replacing a never-started protocol returns only once the range
// deadline callback of the replaced instance has returned.
func TestStartReplacingNeverStartedWaitsForDeadlineCallback(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c, entered, release := neverStartedClient(t)
		requestRangeUntilDeadline(t, c, entered)
		// Stopped without waiting, so Start is the one that must join.
		//nolint:contextcheck // the callback marker makes this Stop only signal
		require.NoError(t, c.Stop(c.ProtocolInstance().CallbackContext()))
		started := make(chan struct{})
		go func() {
			c.Start()
			close(started)
		}()
		requireBlockedThenReturns(t, started, release, "Start")
	})
}

// Stop on a client that was never started and has no pending request
// returns without waiting for anything.
func TestStopNeverStartedWithoutRequestReturns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := neverStartedClient(t)
		stopped := make(chan error, 1)
		go func() { stopped <- c.Stop(context.Background()) }()
		require.NoError(t, <-stopped)
	})
}

// Start after a never-started RequestRange and Stop completes and leaves a
// running client.
func TestStartAfterNeverStartedStopRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c, entered, release := neverStartedClient(t)
		requestRangeUntilDeadline(t, c, entered)
		stopped := make(chan struct{})
		go func() {
			_ = c.Stop(context.Background())
			close(stopped)
		}()
		requireBlockedThenReturns(t, stopped, release, "Stop")
		started := make(chan struct{})
		go func() {
			c.Start()
			close(started)
		}()
		<-started
		c.lifecycleMutex.Lock()
		state := c.lifecycleState
		c.lifecycleMutex.Unlock()
		require.Equal(t, clientStateRunning, state)
	})
}
