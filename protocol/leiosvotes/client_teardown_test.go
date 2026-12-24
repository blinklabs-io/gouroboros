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

package leiosvotes

import (
	"context"
	"errors"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// handlerBlockedInVoteDelivery reports whether a receive-loop handler is
// parked handing a vote to the vote loop.
func handlerBlockedInVoteDelivery() bool {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	return strings.Contains(
		string(buf[:n]),
		"leiosvotes.(*Client).handleVote",
	)
}

// A vote callback that fails stops the protocol and ends the vote loop
// while a later vote of the same request may already be in the receive
// loop's handler. The handler must not wait for a loop that is gone: the
// receive loop, and so Stop and DoneChan, depend on it returning. A
// reference-style client runs the callback on the protocol's own thread
// (CIP-0164 LeiosVotes; typed-protocols peers), so a failing callback ends
// the whole mini-protocol at once.
func TestClientStopsAfterVoteCallbackErrorWithVoteInFlight(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	cfg := mustNewConfig(
		WithPipelineLimit(1),
		WithRequestNextCount(2),
		WithVoteFunc(func(CallbackContext, Vote) error {
			calls.Add(1)
			<-release
			return errors.New("vote callback failed")
		}),
	)
	conn, peer := net.Pipe()
	t.Cleanup(func() {
		_ = conn.Close()
		_ = peer.Close()
	})
	m := muxer.New(conn)
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	client := mustNewClient(protocol.ProtocolOptions{
		ConnectionId: testConnectionId(),
		Muxer:        m,
		ErrorChan:    make(chan error, 4),
	}, &cfg)
	client.Start()
	m.Start()

	requested := make(chan struct{})
	go func() {
		closed := false
		for {
			if _, err := readTestSegment(t, peer); err != nil {
				return
			}
			if !closed {
				close(requested)
				closed = true
			}
		}
	}()
	vote := func() {
		t.Helper()
		data, err := cbor.Encode(NewMsgVote(testVote()))
		require.NoError(t, err)
		writeTestSegment(t, peer, muxer.NewSegment(ProtocolId, data, true))
	}

	require.NoError(t, client.Sync())
	select {
	case <-requested:
	case <-time.After(2 * time.Second):
		t.Fatal("client did not request votes")
	}
	vote()
	require.Eventually(t, func() bool { return calls.Load() == 1 },
		2*time.Second, time.Millisecond, "vote callback did not start")
	// The second vote of the request reaches the handler while the first
	// callback runs, so the handler waits for the loop.
	vote()
	require.Eventually(t, handlerBlockedInVoteDelivery,
		2*time.Second, time.Millisecond, "handler did not reach delivery")
	close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// The failing callback already stopped the protocol, so Stop's MsgDone
	// may be refused with a shutdown error; what matters is that Stop
	// joins the loops.
	stopErr := client.Stop(ctx)
	require.NotErrorIs(t, stopErr, context.DeadlineExceeded,
		"Stop did not join the protocol")
	select {
	case <-client.DoneChan():
	case <-time.After(2 * time.Second):
		t.Fatal("DoneChan did not close after the callback failed")
	}
}
