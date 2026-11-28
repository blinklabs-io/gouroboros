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

package keepalive

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// TestStopWaitsForRunningTimerCallback checks that Stop does not return
// while a keep-alive timer callback is still running: the callback is one
// of the client's goroutines, which Stop waits for. The reference client
// waits for its interval on the mini-protocol's own thread
// (ouroboros-network KeepAlive.hs, keepAliveClient), so nothing of it
// outlives the protocol.
func TestStopWaitsForRunningTimerCallback(t *testing.T) {
	conn, peer := net.Pipe()
	m := muxer.New(conn)
	m.Start()
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = peer.Close()
	})
	client := NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  conn.LocalAddr(),
			RemoteAddr: conn.RemoteAddr(),
		},
		Muxer: m,
	}, &Config{Period: 10 * time.Millisecond})
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	calls := 0
	client.scheduleHook = func() {
		calls++
		switch calls {
		case 1:
			// The first ping, sent by Start, gets no answer; clearing
			// inFlight makes the timer callback send again and reach
			// this hook.
			client.cookieMutex.Lock()
			client.inFlight = false
			client.cookieMutex.Unlock()
		case 2:
			close(entered)
			<-release
		}
	}
	client.Start()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the timer callback did not run")
	}
	stopErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopErr <- client.Stop(ctx)
	}()
	select {
	case err := <-stopErr:
		t.Fatalf("Stop returned (%v) while the timer callback was running", err)
	case <-time.After(300 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-stopErr:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return after the timer callback finished")
	}
}

// TestStopReleasesTimerCallbackParkedOnFullQueue checks that Stop, which
// waits for a running timer callback, cannot be held up by one: a callback
// blocked in SendMessage on a full send queue is released by shutdown, and
// the shutdown error it gets back is not reported on ErrorChan.
func TestStopReleasesTimerCallbackParkedOnFullQueue(t *testing.T) {
	conn, peer := net.Pipe()
	m := muxer.New(conn)
	m.Start()
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = peer.Close()
	})
	errs := make(chan error, 10)
	client := NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  conn.LocalAddr(),
			RemoteAddr: conn.RemoteAddr(),
		},
		Muxer:     m,
		ErrorChan: errs,
	}, &Config{Period: 10 * time.Millisecond})
	returned := make(chan struct{})
	var calls atomic.Int32
	client.scheduleHook = func() {
		switch calls.Add(1) {
		case 1:
			// Start's ping is unanswered, so the client lacks agency and
			// the send loop takes at most one more message: fill the queue
			// until a send can no longer be queued.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			require.NoError(t, client.WaitForStateExit(ctx, StateClient))
			full := false
			for range 1000 {
				sendCtx, sendCancel := context.WithTimeout(ctx, 50*time.Millisecond)
				err := client.SendMessageContext(sendCtx, NewMsgKeepAlive(0))
				sendCancel()
				if errors.Is(err, context.DeadlineExceeded) {
					full = true
					break
				}
				require.NoError(t, err)
			}
			require.True(t, full, "the send queue never filled")
			// Clearing inFlight makes the timer callback send again.
			client.cookieMutex.Lock()
			client.inFlight = false
			client.cookieMutex.Unlock()
		case 2:
			close(returned)
		}
	}
	client.Start()
	// The callback sets inFlight just before it calls SendMessage.
	require.Eventually(t, func() bool {
		client.cookieMutex.Lock()
		defer client.cookieMutex.Unlock()
		return client.inFlight
	}, 5*time.Second, time.Millisecond, "the timer callback did not run")
	select {
	case <-returned:
		t.Fatal("SendMessage returned although the send queue was full")
	case <-time.After(100 * time.Millisecond):
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, client.Stop(ctx))
	select {
	case <-returned:
	default:
		t.Fatal("Stop returned before the parked timer callback did")
	}
	select {
	case err := <-errs:
		t.Fatalf("shutdown reported an error: %v", err)
	default:
	}
}
