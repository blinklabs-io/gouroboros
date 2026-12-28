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
	"net"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

// newSilentServerClient connects a client to a server that holds each range
// request until the test sends on answer, then replies with no blocks.
func newSilentServerClient(
	t *testing.T,
) (client *Client, requested, answer chan struct{}) {
	t.Helper()
	requested = make(chan struct{}, 4)
	answer = make(chan struct{})
	quit := make(chan struct{})
	clientConn, serverConn := net.Pipe()
	clientMuxer := muxer.New(clientConn)
	serverMuxer := muxer.New(serverConn)
	serverCfg, err := NewConfig(WithRequestRangeFunc(
		func(ctx CallbackContext, _, _ pcommon.Point) error {
			requested <- struct{}{}
			select {
			case <-answer:
				return ctx.Server.NoBlocks()
			case <-quit:
				return nil
			}
		},
	))
	require.NoError(t, err)
	server := NewServer(protocol.ProtocolOptions{
		Muxer:     serverMuxer,
		ErrorChan: make(chan error, 8),
	}, &serverCfg)
	clientCfg, err := NewConfig()
	require.NoError(t, err)
	client = NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  &net.TCPAddr{},
			RemoteAddr: &net.TCPAddr{},
		},
		Muxer:     clientMuxer,
		ErrorChan: make(chan error, 8),
	}, &clientCfg)
	server.Start()
	client.Start()
	serverMuxer.Start()
	clientMuxer.Start()
	t.Cleanup(func() {
		close(quit)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = client.Stop(ctx)
		_ = server.Stop(ctx)
		_ = clientConn.Close()
		_ = serverConn.Close()
		_ = clientMuxer.Stop(ctx)
		_ = serverMuxer.Stop(ctx)
	})
	return client, requested, answer
}

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
		var zero T
		return zero
	}
}

// A canceled call returns while the server is silent, and the client accepts
// the next request once the abandoned one has been answered.
func TestGetBlockContextCancel(t *testing.T) {
	t.Parallel()
	calls := map[string]func(*Client, context.Context, pcommon.Point) error{
		"block": func(
			c *Client, ctx context.Context, point pcommon.Point,
		) error {
			_, err := c.GetBlockContext(ctx, point)
			return err
		},
		"range": func(
			c *Client, ctx context.Context, point pcommon.Point,
		) error {
			return c.GetBlockRangeContext(ctx, point, point)
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, requested, answer := newSilentServerClient(t)
			point := pcommon.NewPoint(1, make([]byte, 32))

			ctx, cancel := context.WithCancel(context.Background())
			first := make(chan error, 1)
			go func() { first <- call(client, ctx, point) }()
			await(t, requested)
			cancel()
			require.ErrorIs(t, await(t, first), context.Canceled)

			// The caller may reuse its hash buffer once the call returns.
			point.Hash[0] = 0xff
			client.queueMutex.Lock()
			queued := append([]*rangeRequest(nil), client.queue...)
			client.queueMutex.Unlock()
			require.Len(t, queued, 1)
			require.Equal(t, make([]byte, 32), queued[0].start.Hash)
			require.Equal(t, make([]byte, 32), queued[0].end.Hash)

			// The abandoned request still holds the client.
			short, cancelShort := context.WithTimeout(
				context.Background(), 20*time.Millisecond,
			)
			defer cancelShort()
			require.ErrorIs(
				t, call(client, short, point), context.DeadlineExceeded,
			)

			answer <- struct{}{}
			next := make(chan error, 1)
			go func() { next <- call(client, context.Background(), point) }()
			await(t, requested)
			answer <- struct{}{}
			require.ErrorIs(t, await(t, next), ErrNoBlocks)
		})
	}
}
