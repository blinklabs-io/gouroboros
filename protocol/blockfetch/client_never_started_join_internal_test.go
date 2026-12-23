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
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

// neverStartedDeadlineClient requests a range on a client that was never
// started, and returns once the range deadline watcher is inside
// RangeDoneFunc, held until the returned release is called.
func neverStartedDeadlineClient(
	t *testing.T,
) (c *Client, release func()) {
	t.Helper()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	m.Start()
	peerDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, peerConn)
		close(peerDone)
	}()
	entered := make(chan struct{})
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
		RangeTimeout:      20 * time.Millisecond,
		RangeDoneFunc: func(CallbackContext, error) error {
			enteredOnce.Do(func() { close(entered) })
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
	point := pcommon.NewPoint(100, make([]byte, 32))
	_, err := c.RequestRange(
		context.Background(),
		RangeRequest{Start: point, End: point},
	)
	require.NoError(t, err)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the range deadline callback did not run")
	}
	return c, release
}

// Stop on a client that was never started returns only once the range
// deadline callback of its protocol has returned.
func TestStopNeverStartedWaitsForDeadlineCallback(t *testing.T) {
	t.Parallel()
	c, release := neverStartedDeadlineClient(t)
	stopped := make(chan error, 1)
	go func() { stopped <- c.Stop(context.Background()) }()
	select {
	case <-stopped:
		t.Fatal("Stop returned while the deadline callback was running")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return after the callback finished")
	}
}

// Start replacing a never-started protocol returns only once the range
// deadline callback of the replaced instance has returned.
func TestStartReplacingNeverStartedWaitsForDeadlineCallback(t *testing.T) {
	t.Parallel()
	c, release := neverStartedDeadlineClient(t)
	// Stopped without waiting, so Start is the one that must join.
	//nolint:contextcheck // the callback marker makes this Stop only signal
	require.NoError(t, c.Stop(c.ProtocolInstance().CallbackContext()))
	started := make(chan struct{})
	go func() {
		c.Start()
		close(started)
	}()
	select {
	case <-started:
		t.Fatal("Start returned while the deadline callback was running")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after the callback finished")
	}
}
