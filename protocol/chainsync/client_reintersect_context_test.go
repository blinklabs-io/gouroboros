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

package chainsync

import (
	"context"
	"testing"
	"time"

	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

// A canceled ReintersectContext returns while the server is silent, starts no
// sync, and leaves the client usable once the server answers.
func TestReintersectContextCancel(t *testing.T) {
	t.Parallel()
	requested := make(chan struct{}, 4)
	answer := make(chan struct{})
	quit := make(chan struct{})
	serverCfg, err := NewConfig(WithFindIntersectFunc(func(
		_ CallbackContext, points []pcommon.Point,
	) (pcommon.Point, Tip, error) {
		requested <- struct{}{}
		select {
		case <-answer:
		case <-quit:
		}
		return points[0], Tip{BlockNumber: 9}, nil
	}))
	require.NoError(t, err)
	clientCfg, err := NewConfig()
	require.NoError(t, err)
	client, _ := newTipWorkerPair(t, serverCfg, clientCfg)
	t.Cleanup(func() { close(quit) })

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, _, err := client.ReintersectContext(ctx, nil)
		first <- err
	}()
	recv(t, requested, "the first MsgFindIntersect")
	cancel()
	require.ErrorIs(t, recv(t, first, "the canceled call"), context.Canceled)

	// The unanswered exchange still holds the client.
	short, cancelShort := context.WithTimeout(
		context.Background(), 20*time.Millisecond,
	)
	defer cancelShort()
	_, _, err = client.ReintersectContext(short, nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	answer <- struct{}{}
	next := make(chan error, 1)
	go func() {
		_, _, _, err := client.Jump(nil)
		next <- err
	}()
	recv(t, requested, "the next MsgFindIntersect")
	answer <- struct{}{}
	require.NoError(t, recv(t, next, "the next call"))
}

// An expired call leaves a running sync alone, and a context that ends just
// before the new sync's first request starts no sync.
func TestReintersectContextExpiry(t *testing.T) {
	t.Parallel()
	quit := make(chan struct{})
	t.Cleanup(func() { close(quit) })
	serverCfg, err := NewConfig(
		WithFindIntersectFunc(func(
			_ CallbackContext, points []pcommon.Point,
		) (pcommon.Point, Tip, error) {
			return points[0], Tip{BlockNumber: 9}, nil
		}),
		WithRequestNextFunc(func(CallbackContext) error {
			<-quit
			return nil
		}),
	)
	require.NoError(t, err)
	clientCfg, err := NewConfig(WithRollForwardFunc(
		func(CallbackContext, uint, any, Tip) error { return nil },
	))
	require.NoError(t, err)

	t.Run("already expired", func(t *testing.T) {
		client, _ := newTipWorkerPair(t, serverCfg, clientCfg)
		require.NoError(t, client.Sync(nil))
		client.lifecycleMutex.Lock()
		loopStop := client.syncLoopStop
		client.lifecycleMutex.Unlock()
		require.NotNil(t, loopStop)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, err := client.ReintersectContext(ctx, nil)
		require.ErrorIs(t, err, context.Canceled)
		select {
		case <-loopStop:
			t.Fatal("the expired call stopped the running sync")
		default:
		}
	})

	t.Run("expires before the first request", func(t *testing.T) {
		client, _ := newTipWorkerPair(t, serverCfg, clientCfg)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client.testInitialRequestBeforeEnqueue = cancel

		_, _, err := client.ReintersectContext(ctx, nil)
		require.ErrorIs(t, err, context.Canceled)
		client.lifecycleMutex.Lock()
		defer client.lifecycleMutex.Unlock()
		require.Nil(t, client.syncLoopStop)
		require.Zero(t, client.outstandingRequestNext)
	})
}
