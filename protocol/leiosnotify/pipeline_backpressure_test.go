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
	"net"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

// TestRefillLargerThanSendQueueDoesNotStallNotifications checks that queueing
// a refill cannot stop the notification loop from taking the next reply, even
// while nothing is taking requests off the send queue.
func TestRefillLargerThanSendQueueDoesNotStallNotifications(t *testing.T) {
	t.Parallel()
	connA, connB := net.Pipe()
	m := muxer.New(connA)
	notifications := make(chan struct{}, 2)
	cfg := NewConfig(
		WithPipelineLimit(MaxPipelineLimit),
		WithNotificationFunc(func(CallbackContext, protocol.Message) error {
			notifications <- struct{}{}
			return nil
		}),
	)
	// The protocol is not started, so the send queue is never drained.
	client := NewClient(
		protocol.ProtocolOptions{
			ConnectionId: connection.ConnectionId{
				LocalAddr:  &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
				RemoteAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
			},
			Muxer: m,
		},
		&cfg,
	)
	t.Cleanup(func() {
		signalOnly, cancel := context.WithCancel(context.Background())
		cancel()
		_ = client.Protocol.Stop(signalOnly)
		_ = m.Stop(context.Background())
		_ = connA.Close()
		_ = connB.Close()
	})
	require.True(t, client.startNotificationLoop())

	// With no requests counted as outstanding, the first reply makes the loop
	// queue a full refill before it takes the second.
	offer := NewMsgBlockOffer(pcommon.NewPoint(1, make([]byte, 32)), 1)
	go func() {
		for range 2 {
			client.deliverNotification(offer)
		}
	}()
	timeout := time.After(10 * time.Second)
	for i := range 2 {
		select {
		case <-notifications:
		case <-timeout:
			t.Fatalf("refill stalled the loop after %d of 2 notifications", i)
		}
	}
}

// TestStopReleasesReplyDeliveryDuringRefill checks that once Stop has begun,
// a reply no consumer is taking does not block the receive loop. Stop waits
// for a refill that may need the receive loop to make progress.
func TestStopReleasesReplyDeliveryDuringRefill(t *testing.T) {
	t.Parallel()
	connA, connB := net.Pipe()
	m := muxer.New(connA)
	cfg := NewConfig()
	client := NewClient(protocol.ProtocolOptions{Muxer: m}, &cfg)
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = connA.Close()
		_ = connB.Close()
	})
	// Stands in for a refill blocked on a full send queue.
	client.sendMutex.Lock()
	stopped := make(chan struct{})
	t.Cleanup(func() {
		client.sendMutex.Unlock()
		<-stopped
	})
	go func() {
		defer close(stopped)
		signalOnly, cancel := context.WithCancel(context.Background())
		cancel()
		_ = client.Stop(signalOnly)
	}()

	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		client.deliverNotification(
			NewMsgBlockOffer(pcommon.NewPoint(1, make([]byte, 32)), 1),
		)
	}()
	select {
	case <-delivered:
	case <-time.After(10 * time.Second):
		t.Fatal("reply delivery blocked while Stop waited for the refill")
	}
}
