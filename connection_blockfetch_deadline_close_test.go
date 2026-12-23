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

package ouroboros_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	ouroboros "github.com/blinklabs-io/gouroboros"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

// blockFetchDeadlinePair connects a pair whose server never answers a range,
// and whose client fires onTimeout from RangeDoneFunc when the range
// deadline expires.
func blockFetchDeadlinePair(
	t *testing.T,
	onTimeout func(blockfetch.CallbackContext),
) (*ouroboros.Connection, *ouroboros.Connection) {
	t.Helper()
	clientCfg, err := blockfetch.NewConfig(
		blockfetch.WithRequestPipelining(true),
		blockfetch.WithRangeTimeout(20*time.Millisecond),
		blockfetch.WithRangeDoneFunc(
			func(ctx blockfetch.CallbackContext, err error) error {
				if errors.Is(err, blockfetch.ErrRangeTimeout) {
					onTimeout(ctx)
				}
				return nil
			},
		),
	)
	require.NoError(t, err)
	serverCfg, err := blockfetch.NewConfig()
	require.NoError(t, err)
	serverCfg.RequestRangeFunc = func(
		blockfetch.CallbackContext, pcommon.Point, pcommon.Point,
	) error {
		return nil
	}
	return connectPair(t, nodeToNode(),
		[]ouroboros.ConnectionOptionFunc{
			ouroboros.WithBlockFetchConfig(clientCfg),
		},
		[]ouroboros.ConnectionOptionFunc{
			ouroboros.WithBlockFetchConfig(serverCfg),
		},
	)
}

// Connection.Close returns only once the range deadline callback has
// returned.
func TestConnectionCloseWaitsForBlockFetchDeadlineCallback(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	release := make(chan struct{})
	var finished atomic.Bool
	client, _ := blockFetchDeadlinePair(
		t,
		func(blockfetch.CallbackContext) {
			close(entered)
			<-release
			finished.Store(true)
		},
	)
	var releaseOnce = func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}
	defer releaseOnce()
	_, err := client.BlockFetch().Client.RequestRange(
		context.Background(),
		blockfetch.RangeRequest{
			Start: pcommon.NewPointOrigin(),
			End:   pcommon.NewPointOrigin(),
		},
	)
	require.NoError(t, err)
	select {
	case <-entered:
	case <-time.After(callbackCloseTimeout):
		t.Fatal("the range deadline did not fire")
	}
	closed := make(chan error, 1)
	go func() { closed <- client.Close(context.Background()) }()
	// The callback is held, so a Close that joins it cannot return yet.
	select {
	case <-closed:
		t.Fatal("Close returned while the deadline callback was running")
	case <-time.After(200 * time.Millisecond):
	}
	releaseOnce()
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(callbackCloseTimeout):
		t.Fatal("Close did not return after the callback finished")
	}
	require.True(t, finished.Load())
}

// A deadline callback may close its own connection.
func TestBlockFetchDeadlineCallbackClosesConnection(t *testing.T) {
	t.Parallel()
	cc := newCallbackCloser()
	client, server := blockFetchDeadlinePair(
		t,
		func(ctx blockfetch.CallbackContext) { cc.close(ctx.Context()) },
	)
	cc.conn.Store(client)
	_, err := client.BlockFetch().Client.RequestRange(
		context.Background(),
		blockfetch.RangeRequest{
			Start: pcommon.NewPointOrigin(),
			End:   pcommon.NewPointOrigin(),
		},
	)
	require.NoError(t, err)
	select {
	case err := <-cc.closed:
		require.NoError(t, err, "Close from the callback")
	case <-time.After(callbackCloseTimeout):
		t.Fatal("Close from the callback did not return")
	}
	ctx, cancel := context.WithTimeout(
		context.Background(), callbackCloseTimeout,
	)
	defer cancel()
	require.NoError(t, client.Close(ctx), "connection was not joined")
	// The deadline reports ErrRangeTimeout before the channel closes.
	for range client.ErrorChan() {
	}
	require.NoError(t, server.Close(ctx))
}
