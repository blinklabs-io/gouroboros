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
	"encoding/binary"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/stretchr/testify/require"
)

const startedMessageProtocolID = uint16(3)

// newStartedMessageProtocol returns a started client protocol whose single
// queued message spans segments fragments, the muxer behind it, and the
// peer end of the connection. Nothing reads the peer, so the muxer's queue
// fills and the send loop blocks while it hands over the last fragments.
func newStartedMessageProtocol(
	t *testing.T,
	segments int,
) (*Protocol, *muxer.Muxer, net.Conn, []byte) {
	t.Helper()
	local, remote := net.Pipe()
	m := muxer.New(local)
	state := NewState(1, "send")
	p := New(ProtocolConfig{
		Muxer: m, ProtocolId: startedMessageProtocolID,
		Role:         ProtocolRoleClient,
		InitialState: state,
		StateMap: StateMap{state: {
			Agency:      AgencyClient,
			Transitions: []StateTransition{{MsgType: 0, NewState: state}},
		}},
	})
	data := make([]byte, segments*muxer.SegmentMaxPayloadLength)
	for i := range data {
		data[i] = byte(i/muxer.SegmentMaxPayloadLength*31 + i%251)
	}
	msg := &MessageBase{}
	msg.SetCbor(data)
	require.NoError(t, p.SendMessage(msg))
	p.Start()
	return p, m, remote, data
}

// readFragments reads segments from the peer until the stream stalls for the
// given (virtual) time, and returns what arrived in order.
func readFragments(t *testing.T, remote net.Conn, stall time.Duration) []byte {
	t.Helper()
	var got []byte
	for {
		require.NoError(t, remote.SetReadDeadline(time.Now().Add(stall)))
		var h muxer.SegmentHeader
		if err := binary.Read(remote, binary.BigEndian, &h); err != nil {
			return got
		}
		require.Equal(t, startedMessageProtocolID, h.GetProtocolId())
		payload := make([]byte, int(h.PayloadLength))
		if _, err := io.ReadFull(remote, payload); err != nil {
			return got
		}
		got = append(got, payload...)
	}
}

// Stopping a protocol while its send loop is still handing a multi-segment
// message to the muxer must deliver every fragment, in order, and nothing
// after them.
func TestStopMidWriteDeliversWholeMessage(t *testing.T) {
	t.Parallel()
	// More fragments than the muxer's sender queue holds, so the send loop is
	// blocked handing over the last of them when the protocol is stopped.
	const segments = 12
	synctest.Test(t, func(t *testing.T) {
		p, m, remote, data := newStartedMessageProtocol(t, segments)
		defer func() {
			_ = remote.Close()
			_ = m.Stop(context.Background())
		}()
		// The first fragment waits for the transport, the next fill the
		// muxer's queue, and the send loop waits to hand over the rest.
		synctest.Wait()

		stopped := make(chan error, 1)
		go func() { stopped <- p.Stop(context.Background()) }()
		synctest.Wait()

		got := readFragments(t, remote, time.Minute)
		require.Len(t, got, len(data), "message was cut short")
		require.Equal(t, data, got)
		require.NoError(t, <-stopped)
	})
}

// A connection that dies while the tail of a started message is still being
// handed over must release the send loop, and so Stop.
func TestStopMidWriteReleasedByDeadConnection(t *testing.T) {
	t.Parallel()
	const segments = 12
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
		select {
		case <-stopped:
			t.Fatal("Stop returned before the started message was handed over")
		default:
		}

		_ = remote.Close()
		require.NoError(t, <-stopped)
	})
}
