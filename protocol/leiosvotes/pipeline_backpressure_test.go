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
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// TestSyncPipelineLargerThanSendQueue checks that a request pipeline larger
// than the send queue does not deadlock against a server that answers one
// request at a time: the client must take votes while it is still queueing
// requests.
func TestSyncPipelineLargerThanSendQueue(t *testing.T) {
	t.Parallel()
	const wantVotes = 3 * MaxPipelineLimit
	connA, connB := net.Pipe()
	m := muxer.New(connA)
	votes := make(chan struct{}, wantVotes)
	cfg := mustNewConfig(
		WithPipelineLimit(MaxPipelineLimit),
		WithRequestNextCount(1),
		WithVoteFunc(func(CallbackContext, Vote) error {
			select {
			case votes <- struct{}{}:
			default:
			}
			return nil
		}),
	)
	client := mustNewClient(
		protocol.ProtocolOptions{
			ConnectionId: testConnectionId(),
			Muxer:        m,
		},
		&cfg,
	)
	client.Start()
	m.Start()
	t.Cleanup(func() {
		_ = connA.Close()
		_ = connB.Close()
		signalOnly, cancel := context.WithCancel(context.Background())
		cancel()
		_ = client.Protocol.Stop(signalOnly)
		_ = m.Stop(context.Background())
	})

	voteData, err := cbor.Encode(NewMsgVote(testVote()))
	require.NoError(t, err)
	var reply bytes.Buffer
	segment := muxer.NewSegment(ProtocolId, voteData, true)
	require.NotNil(t, segment)
	require.NoError(
		t,
		binary.Write(&reply, binary.BigEndian, segment.SegmentHeader),
	)
	reply.Write(segment.Payload)
	// Answer each request, one vote at a time, until the pipe closes.
	go func() {
		for {
			segment, err := readTestSegment(t, connB)
			if err != nil {
				return
			}
			for range decodeTestMessageTypes(t, segment.Payload) {
				if _, err := connB.Write(reply.Bytes()); err != nil {
					return
				}
			}
		}
	}()

	syncErr := make(chan error, 1)
	go func() { syncErr <- client.Sync() }()
	timeout := time.After(10 * time.Second)
	select {
	case err := <-syncErr:
		require.NoError(t, err)
	case <-timeout:
		t.Fatal("Sync deadlocked queueing its request pipeline")
	}
	for i := range wantVotes {
		select {
		case <-votes:
		case <-timeout:
			t.Fatalf("deadlock: received %d of %d votes", i, wantVotes)
		}
	}
}
