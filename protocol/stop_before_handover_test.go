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

package protocol

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/stretchr/testify/require"
)

// A stop that lands before the first fragment of a message is handed over lets
// the muxer's sender drain an empty queue and exit while the send loop still
// hands that fragment over. With more fragments than the queue holds the send
// loop must notice the sender is gone instead of blocking on it, or Stop never
// returns.
//
// The message is sent pipelined, and pipelinedDequeueHook holds the send loop
// after it has dequeued the message and before it hands anything over, so the
// stop and the sender's exit are ordered ahead of the hand-over. The send
// loop's select then picks at random between the stop and the room in the
// queue, so the run is repeated until the hand-over has been reached many
// times over. Time is virtual, so a hang shows as a Stop that does not return
// within the bound rather than as a timeout.
func TestStopBeforeFirstHandOverDoesNotHang(t *testing.T) {
	t.Parallel()
	const (
		segments        = 12
		runs            = 64
		msgTypeRequest  = uint8(2)
		msgTypeBatchEnd = uint8(3)
	)
	for i := range runs {
		t.Run(fmt.Sprintf("run%d", i), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				busy := NewState(1, "Busy")
				idle := NewState(2, "Idle")
				local, remote := net.Pipe()
				m := muxer.New(local)
				p := New(ProtocolConfig{
					Muxer: m, ProtocolId: startedMessageProtocolID,
					Role:         ProtocolRoleClient,
					InitialState: busy,
					StateMap: StateMap{
						busy: {
							Agency:                AgencyServer,
							AllowPipelinedSend:    true,
							PipelinedMessageTypes: []uint8{msgTypeRequest},
							Transitions: []StateTransition{
								{MsgType: msgTypeBatchEnd, NewState: idle},
							},
						},
						idle: {
							Agency: AgencyClient,
							Transitions: []StateTransition{
								{MsgType: msgTypeRequest, NewState: busy},
							},
						},
					},
				})
				go func() { _, _ = io.Copy(io.Discard, remote) }()
				defer func() {
					_ = remote.Close()
					_ = m.Stop(context.Background())
				}()

				dequeued := make(chan struct{})
				proceed := make(chan struct{})
				p.pipelinedDequeueHook = func() {
					close(dequeued)
					<-proceed
				}
				msg := &MessageBase{MessageType: msgTypeRequest}
				msg.SetCbor(make([]byte, segments*muxer.SegmentMaxPayloadLength))
				require.NoError(t, p.SendMessage(msg))
				p.Start()
				<-dequeued

				stopped := make(chan error, 1)
				go func() { stopped <- p.Stop(context.Background()) }()
				// Stop has unregistered the role and the sender has
				// returned; the send loop is still held before its first
				// hand-over.
				synctest.Wait()
				close(proceed)

				select {
				case err := <-stopped:
					require.NoError(t, err)
				case <-time.After(time.Minute):
					t.Fatal(
						"Stop did not return: the send loop is blocked" +
							" handing fragments to a sender that has exited",
					)
				}
			})
		})
	}
}

// A connection that dies while the tail of a started message is still being
// handed over must release the send loop even when the message has more
// fragments than the muxer's queue holds after the sender has returned: the
// send loop must see the sender go, not wait for room that never comes.
func TestStopMidWriteLongMessageReleasedByDeadConnection(t *testing.T) {
	t.Parallel()
	const segments = 40
	synctest.Test(t, func(t *testing.T) {
		p, m, remote, _ := newStartedMessageProtocol(t, segments)
		defer func() {
			_ = remote.Close()
			_ = m.Stop(context.Background())
		}()
		synctest.Wait()

		stopped := make(chan error, 1)
		go func() { stopped <- p.Stop(context.Background()) }()
		synctest.Wait()

		_ = remote.Close()
		select {
		case err := <-stopped:
			require.NoError(t, err)
		case <-time.After(time.Minute):
			t.Fatal(
				"Stop did not return: the send loop is blocked handing" +
					" fragments to a sender that has exited",
			)
		}
	})
}
