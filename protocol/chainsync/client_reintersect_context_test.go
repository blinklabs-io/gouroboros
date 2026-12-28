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
	"sync/atomic"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/internal/chanlock"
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
	requested := make(chan struct{}, 64)
	reply := make(chan struct{})
	serverCfg, err := NewConfig(
		WithFindIntersectFunc(func(
			_ CallbackContext, points []pcommon.Point,
		) (pcommon.Point, Tip, error) {
			return points[0], Tip{BlockNumber: 9}, nil
		}),
		WithRequestNextFunc(func(ctx CallbackContext) error {
			requested <- struct{}{}
			select {
			case <-reply:
				return ctx.Server.RollBackward(
					pcommon.NewPointOrigin(), Tip{},
				)
			case <-quit:
				return nil
			}
		}),
	)
	require.NoError(t, err)
	clientCfg, err := NewConfig(
		WithRollForwardFunc(
			func(CallbackContext, uint, any, Tip) error { return nil },
		),
		WithRollBackwardFunc(
			func(CallbackContext, pcommon.Point, Tip) error { return nil },
		),
	)
	require.NoError(t, err)

	t.Run("already expired", func(t *testing.T) {
		client, _ := newTipWorkerPair(t, serverCfg, clientCfg)
		require.NoError(t, client.Sync(nil))
		recv(t, requested, "the first MsgRequestNext")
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
		reply <- struct{}{}
		recv(t, requested, "a MsgRequestNext after the expired call")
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

// expiringContext expires without closing Done, so that only Err reports it.
type expiringContext struct {
	context.Context
	expired atomic.Bool
}

func (c *expiringContext) Err() error {
	if c.expired.Load() {
		return context.Canceled
	}
	return nil
}

// A caller that expired while its sync loop was replaced leaves the newer loop
// running.
func TestQuiesceSyncExpiredKeepsSuccessorLoop(t *testing.T) {
	t.Parallel()
	first := make(chan struct{})
	successor := make(chan struct{})
	loopDone := make(chan struct{})
	close(loopDone)
	c := &Client{
		busyMutex:    chanlock.New(),
		syncLoopStop: first,
		syncLoopDone: loopDone,
	}
	// Hold the lock so the loop can be replaced before quiesceSync gets it.
	c.busyMutex.Lock()
	ctx := &expiringContext{Context: context.Background()}
	result := make(chan error, 1)
	go func() {
		result <- c.quiesceSync(ctx, nil, context.Background())
	}()
	recv(t, first, "the first loop to be stopped")
	c.lifecycleMutex.Lock()
	c.syncLoopStop = successor
	c.lifecycleMutex.Unlock()
	ctx.expired.Store(true)
	c.busyMutex.Unlock()

	require.ErrorIs(t, recv(t, result, "quiesceSync"), context.Canceled)
	select {
	case <-successor:
		t.Fatal("the expired call stopped the newer loop")
	default:
	}
	require.True(t, c.busyMutex.TryLock(), "busyMutex was left held")
}
