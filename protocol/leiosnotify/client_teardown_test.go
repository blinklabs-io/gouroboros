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

package leiosnotify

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
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// handlerBlockedInDelivery reports whether a receive-loop handler is parked
// handing a notification to the notification loop.
func handlerBlockedInDelivery() bool {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	return strings.Contains(
		string(buf[:n]),
		"leiosnotify.(*Client).handleBlockAnnouncement",
	)
}

// A notification callback that fails stops the protocol and ends the
// notification loop while a later pipelined notification may already be in
// the receive loop's handler. The handler must not wait for a loop that is
// gone: the receive loop, and so Stop and DoneChan, depend on it returning.
// The reference client runs the callback on the protocol's own thread and
// collects each pipelined reply there (ouroboros-consensus LeiosNotify
// client), so a failing callback ends the whole mini-protocol at once.
func TestClientStopsAfterCallbackErrorWithPipelinedNotification(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	cfg := NewConfig(
		WithPipelineLimit(2),
		WithNotificationFunc(func(CallbackContext, protocol.Message) error {
			if calls.Add(1) == 1 {
				return nil
			}
			<-release
			return errors.New("notification callback failed")
		}),
	)
	conn, peer := net.Pipe()
	t.Cleanup(func() {
		_ = conn.Close()
		_ = peer.Close()
	})
	m := muxer.New(conn)
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	client := NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
			RemoteAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
		},
		Muxer:     m,
		ErrorChan: make(chan error, 4),
	}, &cfg)
	client.Start()
	m.Start()

	requestData, err := cbor.Encode(NewMsgNotificationRequestNext())
	require.NoError(t, err)
	requests := make(chan int, 16)
	go func() {
		for {
			segment, err := readLeiosNotifyTestSegment(t, peer)
			if err != nil {
				close(requests)
				return
			}
			if segment.ProtocolId == ProtocolId {
				requests <- len(segment.Payload) / len(requestData)
			}
		}
	}()
	awaitRequests := func(want int) {
		t.Helper()
		got := 0
		for got < want {
			select {
			case n, ok := <-requests:
				require.True(t, ok, "connection closed before the requests")
				got += n
			case <-time.After(2 * time.Second):
				t.Fatalf("client sent %d of %d requests", got, want)
			}
		}
	}
	announce := func(b byte) {
		t.Helper()
		data, err := cbor.Encode(
			NewMsgBlockAnnouncement(testAnnouncementEra, []byte{b}),
		)
		require.NoError(t, err)
		writeLeiosNotifyTestSegment(
			t,
			peer,
			muxer.NewSegment(ProtocolId, data, true),
		)
	}

	require.NoError(t, client.Sync())
	awaitRequests(1)
	announce(0x01)
	// The first callback succeeds and the loop pipelines two requests.
	awaitRequests(2)
	announce(0x02)
	require.Eventually(t, func() bool { return calls.Load() == 2 },
		2*time.Second, time.Millisecond, "second callback did not start")
	// The third notification reaches the handler while the second callback
	// runs, so the handler waits for the loop.
	announce(0x03)
	require.Eventually(t, handlerBlockedInDelivery,
		2*time.Second, time.Millisecond, "handler did not reach delivery")
	close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// The failing callback already stopped the protocol, so Stop's MsgQuit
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
