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
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/pipeline"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

func TestConcurrentStopReleasesBusyMutexDuringActiveSync(t *testing.T) {
	clientConn, peerConn := net.Pipe()
	m := muxer.New(clientConn)
	m.Start()
	defer m.Stop(context.Background())
	defer clientConn.Close()

	peerDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, peerConn)
		close(peerDone)
	}()
	defer func() {
		_ = peerConn.Close()
		<-peerDone
	}()

	client := NewClient(
		protocol.ProtocolOptions{
			ConnectionId: connection.ConnectionId{
				LocalAddr:  &net.TCPAddr{},
				RemoteAddr: &net.TCPAddr{},
			},
			Muxer: m,
			Mode:  protocol.ProtocolModeNodeToClient,
		},
		nil,
	)
	client.Start()

	firstStopInitiated := make(chan struct{})
	secondStopWaiting := make(chan struct{})
	syncLoopBeforeBusyLock := make(chan struct{})
	releaseSyncLoop := make(chan struct{})
	var releaseSyncLoopOnce sync.Once
	release := func() {
		releaseSyncLoopOnce.Do(func() { close(releaseSyncLoop) })
	}
	defer release()

	client.testStopInitiated = func() { close(firstStopInitiated) }
	client.testStopWaitingForComplete = func() { close(secondStopWaiting) }
	client.testSyncLoopBeforeBusyLock = func() {
		close(syncLoopBeforeBusyLock)
		<-releaseSyncLoop
	}

	// Start an active sync loop and stop it immediately before it would acquire
	// busyMutex. This leaves the lock available for the second Stop call.
	readyForNextBlockChan := client.readyForNextBlockChan
	doneChan := client.DoneChan()
	client.syncLoopWaitGroup.Add(1)
	go func() {
		defer client.syncLoopWaitGroup.Done()
		client.syncLoop(readyForNextBlockChan, doneChan)
	}()
	readyForNextBlockChan <- true
	<-syncLoopBeforeBusyLock

	// Give the first Stop call exclusive access to busyMutex, then wait until it
	// has transitioned to stopping and released that mutex.
	client.busyMutex.Lock()
	firstStopDone := make(chan error, 1)
	go func() { firstStopDone <- client.Stop(context.Background()) }()
	client.busyMutex.Unlock()
	<-firstStopInitiated
	client.busyMutex.Lock()

	// The active sync loop is still blocked at its test hook, so the second Stop
	// is the only waiter that can acquire busyMutex.
	secondStopDone := make(chan error, 1)
	go func() { secondStopDone <- client.Stop(context.Background()) }()
	client.busyMutex.Unlock()
	<-secondStopWaiting

	// The first Stop waits for the sync loop. It can complete only if the second
	// Stop released busyMutex before waiting for stoppingDone.
	release()
	select {
	case err := <-firstStopDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal(
			"first Stop did not complete after the active sync loop was released",
		)
	}
	select {
	case err := <-secondStopDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal(
			"second Stop did not complete after the active sync loop was released",
		)
	}
}

func TestStopWaitsForActiveOperationBeforeRestart(t *testing.T) {
	client, cleanup := newStartedTestClient(t, nil)
	defer cleanup()

	oldProto, ready, done, endOperation, err := client.beginOperation()
	require.NoError(t, err)
	var endOnce sync.Once
	finishOperation := func() { endOnce.Do(endOperation) }
	defer finishOperation()
	ready <- true
	stopDone := make(chan error, 1)
	go func() { stopDone <- client.Stop(context.Background()) }()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not shut down the active protocol")
	}
	select {
	case err := <-stopDone:
		t.Fatalf("Stop returned before the active operation ended: %v", err)
	default:
	}
	value, ok := <-ready
	require.True(t, ok)
	require.True(t, value, "pending readiness signal was lost during shutdown")
	_, ok = <-ready
	require.False(t, ok, "Stop did not close the range readiness channel")

	startDone := make(chan struct{})
	go func() {
		client.Start()
		close(startDone)
	}()
	select {
	case <-startDone:
		t.Fatal(
			"Start replaced protocol state before the active operation ended",
		)
	default:
	}

	finishOperation()
	select {
	case err := <-stopDone:
		if err != nil {
			require.ErrorIs(t, err, context.DeadlineExceeded)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not finish after the active operation ended")
	}
	select {
	case <-startDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not proceed after Stop joined the active operation")
	}
	require.NotSame(t, oldProto, client.ProtocolInstance())
}

func TestStopJoinsGetAvailableBlockRange(t *testing.T) {
	client, cleanup := newStartedTestClient(t, nil)
	defer cleanup()
	client.testStopBusyLockTimeout = 10 * time.Millisecond
	requestSent := make(chan struct{})
	client.testIntersectRequestSent = func() { close(requestSent) }
	rangeDone := make(chan error, 1)
	go func() {
		_, _, err := client.GetAvailableBlockRange(nil)
		rangeDone <- err
	}()
	select {
	case <-requestSent:
	case <-time.After(time.Second):
		t.Fatal("range query did not send its intersection request")
	}

	stopDone := make(chan error, 1)
	go func() { stopDone <- client.Stop(context.Background()) }()
	select {
	case err := <-rangeDone:
		require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not unblock the in-flight range query")
	}
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not finish after the range query returned")
	}
}

func TestStopJoinsGetCurrentTipWorkerWaitingForBusyLock(t *testing.T) {
	client, cleanup := newStartedTestClient(t, nil)
	defer cleanup()
	client.testStopBusyLockTimeout = 10 * time.Millisecond
	stopInitiated := make(chan struct{})
	client.testStopInitiated = func() { close(stopInitiated) }
	client.busyMutex.Lock()
	busyLocked := true
	defer func() {
		if busyLocked {
			client.busyMutex.Unlock()
		}
	}()
	tipDone := make(chan error, 1)
	go func() {
		_, err := client.GetCurrentTip()
		tipDone <- err
	}()
	require.Eventually(t, func() bool {
		client.lifecycleMutex.Lock()
		defer client.lifecycleMutex.Unlock()
		return client.activeOperations == 1
	}, time.Second, time.Millisecond)

	stopDone := make(chan error, 1)
	go func() { stopDone <- client.Stop(context.Background()) }()
	select {
	case <-stopInitiated:
	case <-time.After(time.Second):
		t.Fatal("Stop did not begin while GetCurrentTip was waiting")
	}
	client.busyMutex.Unlock()
	busyLocked = false
	select {
	case err := <-tipDone:
		require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
	case <-time.After(2 * time.Second):
		t.Fatal("GetCurrentTip worker did not exit during shutdown")
	}
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not join the GetCurrentTip worker")
	}
}

func TestStopUnblocksInitialRequestEnqueue(t *testing.T) {
	client, cleanup := newStartedTestClient(t, nil)
	defer cleanup()

	beforeEnqueue := make(chan struct{})
	allowEnqueue := make(chan struct{})
	stopInitiated := make(chan struct{})
	client.testInitialRequestBeforeEnqueue = func() {
		close(beforeEnqueue)
		<-allowEnqueue
	}
	client.testStopInitiated = func() {
		close(stopInitiated)
	}

	syncDone := make(chan error, 1)
	go func() { syncDone <- client.sendInitialRequestAndStartSyncLoop() }()
	select {
	case <-beforeEnqueue:
	case <-time.After(time.Second):
		t.Fatal("Sync did not reach the initial request fence")
	}
	stopDone := make(chan error, 1)
	go func() { stopDone <- client.Stop(context.Background()) }()
	select {
	case <-stopInitiated:
	case <-time.After(time.Second):
		t.Fatal("Stop could not begin while Sync was waiting to enqueue")
	}

	close(allowEnqueue)
	select {
	case err := <-syncDone:
		require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
	case <-time.After(time.Second):
		t.Fatal("Sync did not unblock after Stop began")
	}
	select {
	case err := <-stopDone:
		// Stop's MsgDone races the MsgRequestNext released above, and the
		// client may only send MsgDone while it holds agency. If Done wins it
		// goes out from stateIdle and Stop returns nil; if RequestNext wins,
		// agency has moved to the peer, the fixture peer never replies, and
		// Stop's bounded send can only expire. Both outcomes are specified --
		// TestStopCancelsAwaitReplyPipelineFence asserts the second one -- so
		// require the expiry to be the only error this can produce rather
		// than asserting one side of a race the test does not sequence.
		if err != nil {
			require.ErrorIs(t, err, context.DeadlineExceeded)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop did not finish")
	}
}

func TestStopUnblocksPipelineRequestBurstEnqueue(t *testing.T) {
	cfg := mustNewConfig(WithPipelineLimit(3))
	client, cleanup := newStartedTestClient(t, &cfg)
	defer cleanup()

	beforeEnqueue := make(chan struct{})
	allowEnqueue := make(chan struct{})
	stopInitiated := make(chan struct{})
	var releaseEnqueueOnce sync.Once
	releaseEnqueue := func() {
		releaseEnqueueOnce.Do(func() { close(allowEnqueue) })
	}
	defer releaseEnqueue()
	client.testSyncLoopBeforeRequestNext = func() {
		close(beforeEnqueue)
		<-allowEnqueue
	}
	client.testStopInitiated = func() { close(stopInitiated) }

	readyForNextBlockChan := make(chan bool, 1)
	client.syncLoopWaitGroup.Add(1)
	go func() {
		defer client.syncLoopWaitGroup.Done()
		client.syncLoop(readyForNextBlockChan, client.DoneChan())
	}()
	readyForNextBlockChan <- true
	select {
	case <-beforeEnqueue:
	case <-time.After(time.Second):
		t.Fatal("sync loop did not reach the pipeline request fence")
	}
	stopDone := make(chan error, 1)
	go func() { stopDone <- client.Stop(context.Background()) }()
	select {
	case <-stopInitiated:
	case <-time.After(time.Second):
		t.Fatal(
			"Stop could not begin while the sync loop was waiting to enqueue",
		)
	}

	releaseEnqueue()
	select {
	case err := <-stopDone:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(time.Second):
		t.Fatal("Stop did not finish")
	}
}

func TestStopDuringStartAbortsUnstartedProtocol(t *testing.T) {
	client, cleanup := newStartedTestClient(t, nil)
	defer cleanup()
	require.NoError(t, client.Stop(context.Background()))

	beforeProtocolStart := make(chan struct{})
	allowProtocolStart := make(chan struct{})
	client.testStartBeforeProtocolStart = func() {
		close(beforeProtocolStart)
		<-allowProtocolStart
	}
	startDone := make(chan struct{})
	go func() {
		client.Start()
		close(startDone)
	}()
	select {
	case <-beforeProtocolStart:
	case <-time.After(time.Second):
		t.Fatal("Start did not reach the protocol-start fence")
	}

	require.NoError(t, client.Stop(context.Background()))
	client.lifecycleMutex.Lock()
	require.Equal(t, clientStateStopped, client.lifecycleState)
	require.Nil(t, client.startingDone)
	require.False(t, client.protocolStarted)
	client.lifecycleMutex.Unlock()

	close(allowProtocolStart)
	select {
	case <-startDone:
	case <-time.After(time.Second):
		t.Fatal("Start did not abort after Stop returned")
	}
	client.lifecycleMutex.Lock()
	require.Equal(t, clientStateStopped, client.lifecycleState)
	require.False(t, client.protocolStarted)
	client.lifecycleMutex.Unlock()
}

func TestStopCancelsAwaitReplyPipelineFence(t *testing.T) {
	applyStarted := make(chan struct{})
	releaseApply := make(chan struct{})
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() { close(releaseApply) })
	}
	p := pipeline.NewBlockPipeline(validatedPipelineOptions(t,
		func(*pipeline.BlockItem) error {
			close(applyStarted)
			<-releaseApply
			return nil
		},
	)...)
	require.NoError(t, p.Start(context.Background()))
	defer func() {
		release()
		require.NoError(t, p.Stop(context.Background()))
	}()

	clientConn, peerConn := net.Pipe()
	clientMuxer := muxer.New(clientConn)
	peerMuxer := muxer.New(peerConn)
	clientMuxer.Start()
	peerMuxer.Start()
	defer func() {
		_ = clientConn.Close()
		_ = peerConn.Close()
		_ = clientMuxer.Stop(context.Background())
		_ = peerMuxer.Stop(context.Background())
	}()
	peerSendChan, peerRecvChan, _ := peerMuxer.RegisterProtocol(
		ProtocolIdNtC,
		muxer.ProtocolRoleResponder,
	)

	client := NewClient(
		protocol.ProtocolOptions{
			ConnectionId: testConnectionId(),
			Muxer:        clientMuxer,
			Mode:         protocol.ProtocolModeNodeToClient,
		},
		&Config{Pipeline: p},
	)
	client.Start()
	defer func() { require.NoError(t, client.Stop(context.Background())) }()

	shelley := chainSyncShelleyBlock(t)
	require.NoError(
		t,
		p.Submit(
			context.Background(),
			shelley.BlockType,
			shelley.Cbor,
			Tip{},
		),
	)
	select {
	case <-applyStarted:
	case <-time.After(time.Second):
		t.Fatal("pipeline apply did not start")
	}

	fenceStarted := make(chan struct{})
	client.testAwaitReplyBeforeFence = func() { close(fenceStarted) }
	require.NoError(t, client.SendMessage(NewMsgRequestNext()))
	select {
	case <-peerRecvChan:
	case <-time.After(time.Second):
		t.Fatal("client did not send RequestNext")
	}
	awaitReplyCbor, err := cbor.Encode(NewMsgAwaitReply())
	require.NoError(t, err)
	peerSendChan <- muxer.NewSegment(ProtocolIdNtC, awaitReplyCbor, true)
	select {
	case <-fenceStarted:
	case <-time.After(time.Second):
		t.Fatal("AwaitReply did not enter the pipeline fence")
	}

	stopDone := make(chan error, 1)
	go func() { stopDone <- client.Stop(context.Background()) }()
	select {
	case err := <-stopDone:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(time.Second):
		t.Fatal("Stop waited for the blocked AwaitReply pipeline fence")
	}

	release()
}

func newStartedTestClient(t *testing.T, cfg *Config) (*Client, func()) {
	t.Helper()
	clientConn, peerConn := net.Pipe()
	m := muxer.New(clientConn)
	m.Start()
	peerDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, peerConn)
		close(peerDone)
	}()
	client := NewClient(
		protocol.ProtocolOptions{
			ConnectionId: testConnectionId(),
			Muxer:        m,
			Mode:         protocol.ProtocolModeNodeToClient,
		},
		cfg,
	)
	client.Start()
	return client, func() {
		_ = client.Stop(context.Background())
		_ = clientConn.Close()
		_ = peerConn.Close()
		_ = m.Stop(context.Background())
		<-peerDone
	}
}

// TestStopJoinsPipelineStopWatcher checks that Stop waits for the goroutine
// that cancels the pipeline fence when the protocol stops: it returns ctx's
// error while that goroutine is held, and nil once it has returned.
func TestStopJoinsPipelineStopWatcher(t *testing.T) {
	p := pipeline.NewBlockPipeline(validatedPipelineOptions(t,
		func(*pipeline.BlockItem) error { return nil },
	)...)
	require.NoError(t, p.Start(context.Background()))
	defer func() { require.NoError(t, p.Stop(context.Background())) }()

	clientConn, peerConn := net.Pipe()
	clientMuxer := muxer.New(clientConn)
	peerMuxer := muxer.New(peerConn)
	clientMuxer.Start()
	peerMuxer.Start()
	defer func() {
		_ = clientConn.Close()
		_ = peerConn.Close()
		_ = clientMuxer.Stop(context.Background())
		_ = peerMuxer.Stop(context.Background())
	}()
	_, peerRecvChan, _ := peerMuxer.RegisterProtocol(
		ProtocolIdNtC,
		muxer.ProtocolRoleResponder,
	)
	go func() {
		for range peerRecvChan {
		}
	}()

	client := NewClient(
		protocol.ProtocolOptions{
			ConnectionId: testConnectionId(),
			Muxer:        clientMuxer,
			Mode:         protocol.ProtocolModeNodeToClient,
		},
		&Config{Pipeline: p},
	)
	watcherHeld := make(chan struct{})
	releaseWatcher := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseWatcher) }) }
	defer release()
	var watcherExited sync.WaitGroup
	watcherExited.Add(1)
	client.testPipelineStopWatcherExit = func() {
		close(watcherHeld)
		<-releaseWatcher
		watcherExited.Done()
	}
	client.Start()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.ErrorIs(
		t,
		client.Stop(ctx),
		context.DeadlineExceeded,
		"Stop returned while the pipeline stop watcher was running",
	)
	select {
	case <-watcherHeld:
	default:
		t.Fatal("the pipeline stop watcher did not see the stop")
	}
	release()
	require.NoError(t, client.Stop(context.Background()))
	watcherExited.Wait()
}
