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
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/stretchr/testify/require"
)

func TestEnsureRegisteredRefusesAfterStop(t *testing.T) {
	localConn, remoteConn := net.Pipe()
	t.Cleanup(func() { _ = remoteConn.Close() })
	protocolMuxer := muxer.New(localConn)
	t.Cleanup(func() { _ = protocolMuxer.Stop(context.Background()) })
	proto := New(ProtocolConfig{Muxer: protocolMuxer})

	proto.Stop(context.Background())
	proto.EnsureRegistered()

	require.False(t, proto.registered)
	require.Nil(t, proto.muxerDoneChan)
}

func TestInitialStateTimeoutOptIn(t *testing.T) {
	for _, test := range []struct {
		name        string
		enabled     bool
		timeout     time.Duration
		wantTimeout bool
	}{
		{"disabled by default", false, 20 * time.Millisecond, false},
		{"enabled explicitly", true, 20 * time.Millisecond, true},
		{"enabled with zero timeout", true, 0, false},
		{"enabled with negative timeout", true, -time.Second, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			serverConn, peerConn := net.Pipe()
			defer serverConn.Close()
			defer peerConn.Close()
			m := muxer.New(serverConn)
			m.Start()
			defer m.Stop(context.Background())
			errorChan := make(chan error, 1)
			state := NewState(1, "Initial")
			p := New(ProtocolConfig{
				ErrorChan: errorChan,
				Muxer:     m,
				Role:      ProtocolRoleServer,
				StateMap: StateMap{state: {
					Agency:  AgencyClient,
					Timeout: test.timeout,
				}},
				InitialState:        state,
				InitialStateTimeout: test.enabled,
			})
			p.Start()
			defer p.Stop(context.Background())

			if test.wantTimeout {
				select {
				case err := <-errorChan:
					require.NotNil(t, err)
					require.Contains(
						t,
						err.Error(),
						"timeout waiting on transition",
					)
				case <-time.After(time.Second):
					t.Fatal("initial timeout was not enforced")
				}
				return
			}
			select {
			case err := <-errorChan:
				t.Fatalf("unexpected initial timeout: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

func TestSubsequentStateTimeoutRemainsActive(t *testing.T) {
	for _, initialStateTimeout := range []bool{false, true} {
		t.Run(
			fmt.Sprintf("initial timeout enabled=%t", initialStateTimeout),
			func(t *testing.T) {
				testSubsequentStateTimeoutRemainsActive(t, initialStateTimeout)
			},
		)
	}
}

func testSubsequentStateTimeoutRemainsActive(
	t *testing.T,
	initialStateTimeout bool,
) {
	serverConn, peerConn := net.Pipe()
	defer serverConn.Close()
	defer peerConn.Close()
	m := muxer.New(serverConn)
	m.Start()
	defer m.Stop(context.Background())
	errorChan := make(chan error, 1)
	initialState := NewState(1, "Initial")
	confirmState := NewState(2, "Confirm")
	p := New(ProtocolConfig{
		ErrorChan: errorChan,
		Muxer:     m,
		Role:      ProtocolRoleServer,
		StateMap: StateMap{
			initialState: {
				Agency: AgencyClient,
				Transitions: []StateTransition{{
					MsgType:  1,
					NewState: confirmState,
				}},
			},
			confirmState: {
				Agency:  AgencyClient,
				Timeout: 20 * time.Millisecond,
			},
		},
		InitialState:        initialState,
		InitialStateTimeout: initialStateTimeout,
	})
	p.Start()
	defer p.Stop(context.Background())

	msg := &MessageBase{MessageType: 1}
	require.NoError(t, p.transitionState(msg))

	select {
	case err := <-errorChan:
		require.NotNil(t, err)
		require.Contains(t, err.Error(), "timeout waiting on transition")
	case <-time.After(time.Second):
		t.Fatal("subsequent state timeout was not enforced")
	}
}

// TestStateTimeoutAppliesOnlyWhileAwaitingPeer enters a state with a timeout
// in each role. The reference driver applies a state's time limit only while
// receiving the peer's message, so the side holding agency is never timed out
// however long it takes to send; the side waiting for that message is.
func TestStateTimeoutAppliesOnlyWhileAwaitingPeer(t *testing.T) {
	const timeout = 20 * time.Millisecond
	for _, test := range []struct {
		name        string
		role        ProtocolRole
		wantTimeout bool
	}{
		{"server holding agency", ProtocolRoleServer, false},
		{"client awaiting server", ProtocolRoleClient, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			conn, peerConn := net.Pipe()
			defer conn.Close()
			defer peerConn.Close()
			m := muxer.New(conn)
			m.Start()
			defer m.Stop(context.Background())
			errorChan := make(chan error, 1)
			initialState := NewState(1, "Initial")
			busyState := NewState(2, "Busy")
			p := New(ProtocolConfig{
				ErrorChan: errorChan,
				Muxer:     m,
				Role:      test.role,
				StateMap: StateMap{
					initialState: {
						Agency: AgencyClient,
						Transitions: []StateTransition{{
							MsgType:  1,
							NewState: busyState,
						}},
					},
					busyState: {
						Agency:  AgencyServer,
						Timeout: timeout,
					},
				},
				InitialState: initialState,
			})
			p.Start()
			defer p.Stop(context.Background())

			require.NoError(t, p.transitionState(&MessageBase{MessageType: 1}))

			if test.wantTimeout {
				select {
				case err := <-errorChan:
					require.ErrorContains(
						t,
						err,
						"timeout waiting on transition",
					)
				case <-time.After(time.Second):
					t.Fatal("timeout awaiting the peer was not enforced")
				}
				return
			}
			select {
			case err := <-errorChan:
				t.Fatalf("agency holder timed itself out: %v", err)
			case <-time.After(10 * timeout):
			}
		})
	}
}

// TestStateTimeoutExcludesInboundHandler receives a message that leaves the
// peer with agency, as block-fetch MsgBlock does in Streaming, and handles it
// slowly. The reference times only the wait for the peer's message, so the
// handler's time must not count against the next state's timeout; the timer
// starts once the handler returns and then still times the peer.
func TestStateTimeoutExcludesInboundHandler(t *testing.T) {
	const (
		timeout     = 100 * time.Millisecond
		handlerTime = 500 * time.Millisecond
	)
	conn, peerConn := net.Pipe()
	defer conn.Close()
	defer peerConn.Close()
	m := muxer.New(conn)
	m.Start()
	defer m.Stop(context.Background())
	errorChan := make(chan error, 1)
	idleState := NewState(1, "Idle")
	streamingState := NewState(2, "Streaming")
	handlerReturned := make(chan time.Time, 1)
	p := New(ProtocolConfig{
		ErrorChan: errorChan,
		Muxer:     m,
		Role:      ProtocolRoleClient,
		StateMap: StateMap{
			idleState: {
				Agency: AgencyClient,
				Transitions: []StateTransition{{
					MsgType:  1,
					NewState: streamingState,
				}},
			},
			streamingState: {
				Agency:  AgencyServer,
				Timeout: timeout,
				Transitions: []StateTransition{{
					MsgType:  2,
					NewState: streamingState,
				}},
			},
		},
		InitialState: idleState,
		MessageHandlerFunc: func(Message) error {
			time.Sleep(handlerTime)
			handlerReturned <- time.Now()
			return nil
		},
	})
	p.Start()
	defer p.Stop(context.Background())

	require.NoError(t, p.transitionState(&MessageBase{MessageType: 1}))
	p.recvQueueChan <- inboundMessage{message: &MessageBase{MessageType: 2}}

	var returnedAt time.Time
	select {
	case err := <-errorChan:
		t.Fatalf("timed out while handling the peer's message: %v", err)
	case returnedAt = <-handlerReturned:
	}
	select {
	case err := <-errorChan:
		require.ErrorContains(t, err, "timeout waiting on transition")
		require.GreaterOrEqual(t, time.Since(returnedAt), timeout,
			"the timer did not start when the handler returned")
	case <-time.After(time.Second):
		t.Fatal("the wait for the peer after the handler was not timed")
	}
}

func TestEnqueueMessageReturnsWhenFullQueueShutsDown(t *testing.T) {
	tests := []struct {
		name     string
		shutdown func(*Protocol)
	}{
		{
			name: "protocol stop",
			shutdown: func(p *Protocol) {
				close(p.stopChan)
			},
		},
		{
			name: "protocol done",
			shutdown: func(p *Protocol) {
				close(p.doneChan)
			},
		},
		{
			name: "muxer done",
			shutdown: func(p *Protocol) {
				close(p.muxerDoneChan)
			},
		},
		{
			name: "receive loop done",
			shutdown: func(p *Protocol) {
				close(p.recvDoneChan)
			},
		},
		{
			name: "send loop done",
			shutdown: func(p *Protocol) {
				close(p.sendDoneChan)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p := &Protocol{
				stopChan:      make(chan struct{}),
				doneChan:      make(chan struct{}),
				muxerDoneChan: make(chan bool),
				recvDoneChan:  make(chan struct{}),
				sendDoneChan:  make(chan struct{}),
				sendQueueChan: make(chan outboundMessage, 1),
			}
			p.sendQueueChan <- outboundMessage{}

			msg := &MessageBase{}
			msg.SetCbor([]byte{0x80})
			resultChan := make(chan error, 1)
			go func() {
				resultChan <- p.enqueueMessage(
					context.Background(),
					msg,
					nil,
					nil,
				)
			}()

			require.Eventually(t, func() bool {
				p.pendingBytesMu.Lock()
				defer p.pendingBytesMu.Unlock()
				return p.pendingSendBytes == 1
			}, time.Second, time.Millisecond)

			test.shutdown(p)
			select {
			case err := <-resultChan:
				require.ErrorIs(t, err, ErrProtocolShuttingDown)
			case <-time.After(time.Second):
				t.Fatal("enqueueMessage remained blocked during shutdown")
			}

			p.pendingBytesMu.Lock()
			defer p.pendingBytesMu.Unlock()
			require.Zero(t, p.pendingSendBytes)
		})
	}
}

func TestEnqueueMessageKeepsEncodingOutOfCallerMessage(t *testing.T) {
	p := &Protocol{
		stopChan:      make(chan struct{}),
		doneChan:      make(chan struct{}),
		muxerDoneChan: make(chan bool),
		recvDoneChan:  make(chan struct{}),
		sendDoneChan:  make(chan struct{}),
		sendQueueChan: make(chan outboundMessage, 1),
		config:        ProtocolConfig{Name: "test"},
	}
	msg := &MessageBase{MessageType: 1}

	require.NoError(t, p.SendMessage(msg))
	require.Nil(t, msg.Cbor())
	queued := <-p.sendQueueChan
	require.NotEmpty(t, queued.data)
	require.Same(t, msg, queued.message)
}

func TestSendMessageContextReturnsWhenFullQueueContextEnds(t *testing.T) {
	p := &Protocol{
		stopChan:      make(chan struct{}),
		doneChan:      make(chan struct{}),
		muxerDoneChan: make(chan bool),
		recvDoneChan:  make(chan struct{}),
		sendDoneChan:  make(chan struct{}),
		sendQueueChan: make(chan outboundMessage, 1),
	}
	p.sendQueueChan <- outboundMessage{}

	msg := &MessageBase{}
	msg.SetCbor([]byte{0x80})
	ctx, cancel := context.WithCancel(context.Background())
	resultChan := make(chan error, 1)
	go func() {
		resultChan <- p.SendMessageContext(ctx, msg)
	}()

	require.Eventually(t, func() bool {
		p.pendingBytesMu.Lock()
		defer p.pendingBytesMu.Unlock()
		return p.pendingSendBytes == 1
	}, time.Second, time.Millisecond)
	cancel()

	select {
	case err := <-resultChan:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("SendMessageContext remained blocked after cancellation")
	}
	p.pendingBytesMu.Lock()
	defer p.pendingBytesMu.Unlock()
	require.Zero(t, p.pendingSendBytes)
}

func TestWaitForMessageDeliveryPrefersReportedResult(t *testing.T) {
	deliveryErr := errors.New("write failed")

	tests := []struct {
		name     string
		shutdown func(*Protocol)
	}{
		{
			name: "protocol stop",
			shutdown: func(p *Protocol) {
				close(p.stopChan)
			},
		},
		{
			name: "protocol done",
			shutdown: func(p *Protocol) {
				close(p.doneChan)
			},
		},
		{
			name: "muxer done",
			shutdown: func(p *Protocol) {
				close(p.muxerDoneChan)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for range 100 {
				deliveryChan := make(chan error, 1)
				deliveryChan <- deliveryErr
				p := &Protocol{
					stopChan:      make(chan struct{}),
					doneChan:      make(chan struct{}),
					muxerDoneChan: make(chan bool),
				}
				test.shutdown(p)

				require.ErrorIs(
					t,
					p.waitForMessageDeliveryContext(
						context.Background(), deliveryChan,
					),
					deliveryErr,
				)
			}
		})
	}
}

func TestWaitForMessageDeliveryReportsShutdownWithoutResult(t *testing.T) {
	p := &Protocol{
		stopChan:      make(chan struct{}),
		doneChan:      make(chan struct{}),
		muxerDoneChan: make(chan bool),
	}
	close(p.stopChan)

	require.ErrorIs(
		t,
		p.waitForMessageDeliveryContext(
			context.Background(), make(chan error, 1),
		),
		ErrProtocolShuttingDown,
	)
}

func TestProtocolStopChanSignalsStopRequest(t *testing.T) {
	p := New(ProtocolConfig{})
	stop := p.StopChan()

	p.Stop(context.Background())

	select {
	case <-stop:
	default:
		t.Fatal("StopChan remained open after Stop")
	}
}

func TestWaitForMessageDeliveryContextCancellation(t *testing.T) {
	p := &Protocol{
		stopChan:      make(chan struct{}),
		doneChan:      make(chan struct{}),
		muxerDoneChan: make(chan bool),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.ErrorIs(
		t,
		p.waitForMessageDeliveryContext(ctx, make(chan error, 1)),
		context.Canceled,
	)
}

func TestWaitForMessageDeliveryContextResults(t *testing.T) {
	for name, want := range map[string]error{
		"nil delivery":   nil,
		"error delivery": errors.New("write failed"),
	} {
		t.Run(name, func(t *testing.T) {
			p := &Protocol{
				stopChan:      make(chan struct{}),
				doneChan:      make(chan struct{}),
				muxerDoneChan: make(chan bool),
			}
			deliveryChan := make(chan error, 1)
			deliveryChan <- want
			require.Equal(t, want, p.waitForMessageDeliveryContext(
				context.Background(), deliveryChan,
			))
		})
	}
}

func TestWaitForMessageDeliveryContextReportsShutdown(t *testing.T) {
	for name, shutdown := range map[string]func(*Protocol){
		"stop":       func(p *Protocol) { close(p.stopChan) },
		"done":       func(p *Protocol) { close(p.doneChan) },
		"muxer done": func(p *Protocol) { close(p.muxerDoneChan) },
	} {
		t.Run(name, func(t *testing.T) {
			p := &Protocol{
				stopChan:      make(chan struct{}),
				doneChan:      make(chan struct{}),
				muxerDoneChan: make(chan bool),
			}
			shutdown(p)
			require.ErrorIs(
				t,
				p.waitForMessageDeliveryContext(
					context.Background(), make(chan error, 1),
				),
				ErrProtocolShuttingDown,
			)
		})
	}
}

func TestIsDone(t *testing.T) {
	stateIdle := NewState(1, "Idle")
	stateDone := NewState(2, "Done")
	stateWorking := NewState(3, "Working")

	stateMap := StateMap{
		stateIdle: StateMapEntry{
			Agency: AgencyClient,
		},
		stateDone: StateMapEntry{
			Agency: AgencyNone,
		},
		stateWorking: StateMapEntry{
			Agency: AgencyServer,
		},
	}

	t.Run(
		"returns false when protocol is active and in working state",
		func(t *testing.T) {
			doneChan := make(chan struct{})
			p := &Protocol{
				doneChan:     doneChan,
				currentState: stateWorking,
				config: ProtocolConfig{
					InitialState: stateIdle,
					StateMap:     stateMap,
				},
			}

			require.False(
				t,
				p.IsDone(),
				"IsDone() should return false when in a non-terminal working state",
			)
		},
	)

	t.Run(
		"returns false when in initial state (for client Stop behavior)",
		func(t *testing.T) {
			doneChan := make(chan struct{})
			p := &Protocol{
				doneChan:     doneChan,
				currentState: stateIdle,
				config: ProtocolConfig{
					InitialState: stateIdle,
					StateMap:     stateMap,
				},
			}

			// IsDone should return false for initial state - client Stop() should still send Done
			require.False(
				t,
				p.IsDone(),
				"IsDone() should return false when in initial state (client needs to send Done)",
			)
		},
	)

	t.Run("returns true when done channel is closed", func(t *testing.T) {
		doneChan := make(chan struct{})
		p := &Protocol{
			doneChan:     doneChan,
			currentState: stateWorking,
			config: ProtocolConfig{
				InitialState: stateIdle,
				StateMap:     stateMap,
			},
		}

		close(doneChan)

		require.True(
			t,
			p.IsDone(),
			"IsDone() should return true when doneChan is closed",
		)
	})

	t.Run(
		"returns true when in AgencyNone state (Done state)",
		func(t *testing.T) {
			doneChan := make(chan struct{})
			p := &Protocol{
				doneChan:     doneChan,
				currentState: stateDone,
				config: ProtocolConfig{
					InitialState: stateIdle,
					StateMap:     stateMap,
				},
			}

			require.True(
				t,
				p.IsDone(),
				"IsDone() should return true when in AgencyNone (Done) state",
			)
		},
	)

	t.Run(
		"returns true consistently after done channel closed",
		func(t *testing.T) {
			doneChan := make(chan struct{})
			p := &Protocol{
				doneChan:     doneChan,
				currentState: stateWorking,
				config: ProtocolConfig{
					InitialState: stateIdle,
					StateMap:     stateMap,
				},
			}

			close(doneChan)

			for i := range 3 {
				require.True(
					t,
					p.IsDone(),
					"IsDone() call %d should return true",
					i+1,
				)
			}
		},
	)
}

func TestIsInTerminalOrIdleState(t *testing.T) {
	stateIdle := NewState(1, "Idle")
	stateDone := NewState(2, "Done")
	stateWorking := NewState(3, "Working")

	stateMap := StateMap{
		stateIdle: StateMapEntry{
			Agency: AgencyClient,
		},
		stateDone: StateMapEntry{
			Agency: AgencyNone,
		},
		stateWorking: StateMapEntry{
			Agency: AgencyServer,
		},
	}

	t.Run(
		"returns false when protocol is active and in working state",
		func(t *testing.T) {
			doneChan := make(chan struct{})
			p := &Protocol{
				doneChan:     doneChan,
				currentState: stateWorking,
				config: ProtocolConfig{
					InitialState: stateIdle,
					StateMap:     stateMap,
				},
			}

			require.False(
				t,
				p.IsInTerminalOrIdleState(),
				"IsInTerminalOrIdleState() should return false when in a non-terminal working state",
			)
		},
	)

	t.Run("returns true when done channel is closed", func(t *testing.T) {
		doneChan := make(chan struct{})
		p := &Protocol{
			doneChan:     doneChan,
			currentState: stateWorking,
			config: ProtocolConfig{
				InitialState: stateIdle,
				StateMap:     stateMap,
			},
		}

		close(doneChan)

		require.True(
			t,
			p.IsInTerminalOrIdleState(),
			"IsInTerminalOrIdleState() should return true when doneChan is closed",
		)
	})

	t.Run(
		"returns true when in AgencyNone state (Done state)",
		func(t *testing.T) {
			doneChan := make(chan struct{})
			p := &Protocol{
				doneChan:     doneChan,
				currentState: stateDone,
				config: ProtocolConfig{
					InitialState: stateIdle,
					StateMap:     stateMap,
				},
			}

			require.True(
				t,
				p.IsInTerminalOrIdleState(),
				"IsInTerminalOrIdleState() should return true when in AgencyNone (Done) state",
			)
		},
	)

	t.Run(
		"returns true when in initial state (no messages exchanged)",
		func(t *testing.T) {
			doneChan := make(chan struct{})
			p := &Protocol{
				doneChan:     doneChan,
				currentState: stateIdle,
				config: ProtocolConfig{
					InitialState: stateIdle,
					StateMap:     stateMap,
				},
			}

			require.True(
				t,
				p.IsInTerminalOrIdleState(),
				"IsInTerminalOrIdleState() should return true when in initial state (no messages exchanged)",
			)
		},
	)
}

// TestReadLoopDrainRespectsMaxBufferSize is the regression test for a real
// bug caught in review on the gouroboros#2291 pull request: readLoop's
// opportunistic same-cycle segment drain (added to reduce repeated
// full-buffer CBOR decode attempts on a fast, multi-segment reply) wrote
// every drained segment straight into readBuffer with no size check at all,
// unlike the check that already runs just after cbor.Decode fails. A peer
// that kept the muxer's receive channel non-empty by sending segments as
// fast as this loop could drain them would let readBuffer grow past
// MaxReadBufferSize indefinitely, never returning control to the
// post-decode check that would otherwise catch it -- an unbounded
// memory-growth DoS from an untrusted peer (CWE-400).
//
// Feeds muxerRecvChan directly (bypassing a real muxer/net.Pipe) with a
// buffered channel pre-loaded with far more segments than could ever fit
// under the configured limit, then runs readLoop against it directly.
// This is deterministic on purpose: driving the same scenario over a real
// connection depends on which of the muxer's own goroutine and readLoop's
// happens to win each scheduling quantum, which reproduces the bug often
// but not reliably (confirmed while writing this test: a net.Pipe-based
// version caught the bug in roughly a third of runs and passed the rest,
// entirely by scheduling luck) -- exactly the kind of flakiness a
// regression test must not have. Pre-loading every segment before readLoop
// ever starts removes that variable: with the bug, the drain loop finds a
// full channel and keeps draining it in one pass regardless of scheduling;
// with the fix, it always stops within one segment of the configured
// limit, also regardless of scheduling.
func TestReadLoopDrainRespectsMaxBufferSize(t *testing.T) {
	const (
		maxBufferSize      = 256
		segmentPayloadSize = 200
		numSegments        = 5000 // 5000 * 200 = 1MB, far more than fits under maxBufferSize
	)

	muxerRecvChan := make(chan *muxer.Segment, numSegments)
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
	})
	m.RaiseReadBufferBudget(maxBufferSize)
	// A byte-string header declaring a 100MB length -- comfortably more
	// than this test's ~1MB flood could ever supply, but safely under
	// math.MaxInt32 so it doesn't itself overflow int on a 32-bit build
	// (0xFFFFFFFF did, tripping cbor's own integer-overflow guard instead
	// of the io.ErrUnexpectedEOF this test means to exercise). Either way
	// cbor.Decode never completes this message (not the unrelated
	// max-nested-level guard a repeated indefinite-array-start would
	// trip), so readLoop keeps draining forever -- exactly the "peer
	// never finishes" case the buffer-size guard exists for.
	header := muxer.NewSegment(0, []byte{0x5A, 0x05, 0xF5, 0xE1, 0x00}, false)
	require.NotNil(t, header)
	muxerRecvChan <- header
	filler := bytes.Repeat([]byte{0x00}, segmentPayloadSize)
	for range numSegments - 1 {
		segment := muxer.NewSegment(0, filler, false)
		require.NotNil(t, segment)
		muxerRecvChan <- segment
	}

	errorChan := make(chan error, 1)
	p := &Protocol{
		config: ProtocolConfig{
			Name:              "test",
			ErrorChan:         errorChan,
			Muxer:             m,
			MaxReadBufferSize: maxBufferSize,
		},
		doneChan:      make(chan struct{}),
		stopChan:      make(chan struct{}),
		sendDoneChan:  make(chan struct{}),
		muxerDoneChan: make(chan bool),
		muxerRecvChan: muxerRecvChan,
	}
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	go p.readLoop()

	select {
	case err := <-errorChan:
		require.ErrorContains(t, err, "read buffer exceeded maximum size")
		matches := regexp.MustCompile(`\((\d+) bytes\)`).
			FindStringSubmatch(err.Error())
		require.Len(
			t,
			matches,
			2,
			"expected the error to report a byte count: %v",
			err,
		)
		reportedSize, parseErr := strconv.Atoi(matches[1])
		require.NoError(t, parseErr)
		// The fix checks after every single write inside the drain loop,
		// so growth is always bounded to at most one segment past the
		// configured limit. The bug checked only after the whole drain
		// finished, so with every segment pre-loaded it drains the full
		// channel -- all ~1MB of it -- in one pass before ever checking.
		require.Less(
			t, reportedSize, maxBufferSize+segmentPayloadSize,
			"read buffer grew to %d bytes before being rejected, far more "+
				"than the %d-byte configured limit -- the drain loop is "+
				"not bounding growth against a channel already full of "+
				"queued segments",
			reportedSize, maxBufferSize,
		)
	case <-time.After(5 * time.Second):
		t.Fatal(
			"expected the oversized read buffer to be rejected within 5s, " +
				"got nothing -- the drain loop may be growing readBuffer " +
				"past MaxReadBufferSize without checking it",
		)
	}
}

// budgetTestProtocol is a Protocol wired to a real Muxer for its
// connection-wide reassembly allowance, but fed from a pre-loaded receive
// channel rather than through the muxer's own read loop. Pre-loading removes
// the scheduling variable the same way TestReadLoopDrainRespectsMaxBufferSize
// does: every segment is queued before readLoop starts, so the buffer growth
// under test does not depend on which goroutine wins a quantum.
type budgetTestProtocol struct {
	proto     *Protocol
	errorChan chan error
}

// incompleteMessageSegments returns segments totalling exactly size bytes
// that begin a protocol message whose byte-string payload declares far more
// data than follows, so readLoop holds every byte while reassembling it.
func incompleteMessageSegments(t *testing.T, size int) []*muxer.Segment {
	t.Helper()
	header := []byte{0x82, 0x01, 0x5A, 0x05, 0xF5, 0xE1, 0x00}
	require.Greater(t, size, len(header))
	segments := []*muxer.Segment{muxer.NewSegment(0, header, false)}
	require.NotNil(t, segments[0])
	filler := muxer.NewSegment(
		0,
		bytes.Repeat([]byte{0x00}, size-len(header)),
		false,
	)
	require.NotNil(t, filler)
	return append(segments, filler)
}

func newBudgetTestProtocol(
	t *testing.T,
	m *muxer.Muxer,
	name string,
	maxBufferSize int,
	segments []*muxer.Segment,
) *budgetTestProtocol {
	t.Helper()
	state := NewState(1, "Reading")
	recvChan := make(chan *muxer.Segment, len(segments))
	for _, segment := range segments {
		recvChan <- segment
	}
	errorChan := make(chan error, 1)
	return &budgetTestProtocol{
		errorChan: errorChan,
		proto: &Protocol{
			config: ProtocolConfig{
				Name:              name,
				ErrorChan:         errorChan,
				Muxer:             m,
				Role:              ProtocolRoleClient,
				StateMap:          StateMap{state: {Agency: AgencyServer}},
				InitialState:      state,
				MaxReadBufferSize: maxBufferSize,
			},
			doneChan:      make(chan struct{}),
			stopChan:      make(chan struct{}),
			sendDoneChan:  make(chan struct{}),
			muxerDoneChan: make(chan bool),
			muxerRecvChan: recvChan,
			currentState:  state,
		},
	}
}

// TestReadLoopBoundsConnectionWideReadBuffers proves the read-buffer cap is
// enforced across a connection and not only within one mini-protocol. The
// per-protocol cap is applied per ProtocolConfig, so a node-to-node
// connection running eight mini-protocols in both roles has sixteen
// independent read loops, each free to hold the full cap, with nothing
// accounting for the total.
//
// Both protocols reassemble a message of exactly the per-protocol cap, so
// neither trips its own limit and together they demand twice the
// connection's allowance. Which of the two is refused depends on how their
// read loops interleave, and that does not matter: the property is that they
// cannot both hold the allowance.
func TestReadLoopBoundsConnectionWideReadBuffers(t *testing.T) {
	t.Parallel()
	const maxBufferSize = 4096
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
	})
	// Two mini-protocols sharing one connection, each with the same
	// per-protocol cap, as two registrations on a real connection would be.
	m.RaiseReadBufferBudget(maxBufferSize)
	m.RaiseReadBufferBudget(maxBufferSize)

	// Watching both error channels from the one select below keeps the
	// refusal and the test's own cleanup off the same select: SendError
	// stops the protocol right after reporting, so a watcher goroutine
	// selecting on the error and on stopChan can take the stop case and
	// lose an error that has already been delivered.
	errorChans := make([]chan error, 0, 2)
	for _, name := range []string{"first", "second"} {
		p := newBudgetTestProtocol(
			t, m, name, maxBufferSize,
			incompleteMessageSegments(t, maxBufferSize),
		)
		// These protocols hold a private muxerDoneChan, so m.Stop() cannot
		// wake them: whichever read loop is not refused stays blocked on
		// its receive channel until its own stopChan closes. Stop is
		// once-guarded, so it is also safe for the protocol that already
		// stopped itself by reporting the budget error.
		t.Cleanup(func() { _ = p.proto.Stop(context.Background()) })
		errorChans = append(errorChans, p.errorChan)
		go p.proto.readLoop()
	}

	select {
	case err := <-errorChans[0]:
		require.ErrorContains(
			t,
			err,
			"connection read buffer budget exhausted",
		)
	case err := <-errorChans[1]:
		require.ErrorContains(
			t,
			err,
			"connection read buffer budget exhausted",
		)
	case <-time.After(5 * time.Second):
		t.Fatal(
			"two mini-protocols on one connection each reassembled a full" +
				" per-protocol read buffer, so neither was refused and the" +
				" connection held twice its allowance",
		)
	}
	require.LessOrEqual(t, m.ReadBufferInUse(), maxBufferSize)
}

func TestConsumeReadBufferRightSizesRetainedStorage(t *testing.T) {
	large := bytes.Repeat([]byte{0xaa}, 2*1024*1024)
	large = append(large, 0x01, 0x02, 0x03)
	buf := bytes.NewBuffer(large)

	buf, leftover, compacted := consumeReadBuffer(buf, len(large)-3)
	require.True(t, leftover)
	require.True(t, compacted)
	require.Equal(t, []byte{0x01, 0x02, 0x03}, buf.Bytes())
	require.Equal(t, buf.Len(), cap(buf.Bytes()))

	buf, leftover, compacted = consumeReadBuffer(buf, buf.Len())
	require.False(t, leftover)
	require.False(t, compacted)
	require.Zero(t, buf.Len())
	require.Zero(t, cap(buf.Bytes()))
}

func TestConsumeReadBufferCompactionIsGeometric(t *testing.T) {
	const messageCount = 4096
	buf := bytes.NewBuffer(make([]byte, messageCount))
	totalCopied := 0
	for buf.Len() > 1 {
		var compacted bool
		buf, _, compacted = consumeReadBuffer(buf, 1)
		if compacted {
			totalCopied += buf.Len()
		}
		require.LessOrEqual(t, buf.Cap(), 2*buf.Len())
	}
	require.Less(t, totalCopied, messageCount)
}

// TestReadLoopReturnsConnectionBudgetOnExit is the paired release case: a
// mini-protocol that stops must hand its share back, or a connection that
// restarts a protocol slowly starves itself.
func TestReadLoopReturnsConnectionBudgetOnExit(t *testing.T) {
	t.Parallel()
	const maxBufferSize = 4096
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
	})
	m.RaiseReadBufferBudget(maxBufferSize)

	p := newBudgetTestProtocol(
		t, m, "first", maxBufferSize,
		incompleteMessageSegments(t, maxBufferSize),
	)
	done := make(chan struct{})
	go func() {
		p.proto.readLoop()
		close(done)
	}()
	require.Eventually(
		t,
		func() bool { return m.ReadBufferInUse() == maxBufferSize },
		5*time.Second,
		time.Millisecond,
		"the mini-protocol never took the connection allowance",
	)
	close(p.proto.stopChan)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("readLoop did not return after stopChan closed")
	}
	require.Zero(t, m.ReadBufferInUse())
}

// TestEnsureRegisteredRaisesConnectionBudget covers the wiring: a protocol's
// own cap becomes the connection's allowance when it registers, so the
// allowance is the largest registered cap rather than their sum.
func TestEnsureRegisteredRaisesConnectionBudget(t *testing.T) {
	t.Parallel()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
	})
	state := NewState(1, "Idle")
	newProto := func(protocolId uint16, maxBufferSize int) *Protocol {
		return New(ProtocolConfig{
			Name:              "test",
			ProtocolId:        protocolId,
			Muxer:             m,
			MaxReadBufferSize: maxBufferSize,
			StateMap:          StateMap{state: {Agency: AgencyClient}},
			InitialState:      state,
		})
	}
	newProto(1, 4096).EnsureRegistered()
	require.Equal(t, 4096, m.ReadBufferBudget())
	newProto(2, 8192).EnsureRegistered()
	require.Equal(t, 8192, m.ReadBufferBudget())
	newProto(3, 1024).EnsureRegistered()
	require.Equal(
		t,
		8192,
		m.ReadBufferBudget(),
		"a smaller per-protocol cap must not lower the connection allowance",
	)
}

// TestReadLoopRejectsAnOversizedMessageOnTheProtocolCap covers the receive
// path a protocol takes for a segment the muxer has not already queued
// behind another, with a real Muxer attached as production wires one. The
// connection allowance is the largest registered cap, so a mini-protocol
// holding that cap reaches both bounds at the same byte count: reserving
// before checking the cap reports connection contention for a message that
// only ever exceeded this protocol's own limit, and no other mini-protocol
// held anything.
func TestReadLoopRejectsAnOversizedMessageOnTheProtocolCap(t *testing.T) {
	t.Parallel()
	const (
		maxBufferSize = 4096
		overBy        = 200
	)
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	t.Cleanup(func() {
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
	})
	m.RaiseReadBufferBudget(maxBufferSize)

	segment := muxer.NewSegment(
		0,
		bytes.Repeat([]byte{0x00}, maxBufferSize+overBy),
		false,
	)
	require.NotNil(t, segment)
	p := newBudgetTestProtocol(
		t, m, "first", maxBufferSize, []*muxer.Segment{segment},
	)
	t.Cleanup(func() { _ = p.proto.Stop(context.Background()) })
	go p.proto.readLoop()

	select {
	case err := <-p.errorChan:
		require.ErrorContains(t, err, "read buffer exceeded maximum size")
		require.NotContains(
			t,
			err.Error(),
			"connection read buffer budget exhausted",
			"a lone mini-protocol was refused for connection contention "+
				"that cannot exist: the message exceeded its own "+
				"per-protocol cap",
		)
		require.ErrorContains(
			t,
			err,
			fmt.Sprintf("(%d bytes)", maxBufferSize+overBy),
		)
	case <-time.After(5 * time.Second):
		t.Fatal(
			"a message larger than the per-protocol read buffer cap was " +
				"not rejected",
		)
	}
	require.Zero(
		t,
		m.ReadBufferInUse(),
		"the refused mini-protocol kept part of the connection allowance",
	)
}

func TestReadLoopAccountsRetainedCapacityAfterDelivery(t *testing.T) {
	t.Parallel()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	t.Cleanup(func() { _ = m.Stop(context.Background()); _ = peerConn.Close() })
	m.RaiseReadBufferBudget(8192)
	// A complete 1000-byte message precedes a 3000-byte prefix of a
	// second message, leaving the original 4000-byte allocation retained.
	first := append(
		[]byte{0x82, 0, 0x59, 0x03, 0xe3},
		bytes.Repeat([]byte{1}, 995)...)
	tail := append(
		[]byte{0x82, 0, 0x59, 0x0f, 0xa0},
		bytes.Repeat([]byte{2}, 2995)...)
	payload := append(first, tail...)
	p := newBudgetTestProtocol(
		t,
		m,
		"retained",
		8192,
		[]*muxer.Segment{muxer.NewSegment(0, payload, false)},
	)
	p.proto.recvQueueChan = make(chan inboundMessage, 1)
	p.proto.config.MessageFromCborFunc = func(uint, []byte) (Message, error) { return &MessageBase{}, nil }
	done := make(chan struct{})
	go func() { defer close(done); p.proto.readLoop() }()
	t.Cleanup(func() { close(p.proto.stopChan); <-done })
	select {
	case <-p.proto.recvQueueChan:
	case err := <-p.errorChan:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("first message was not delivered")
	}
	require.Eventually(
		t,
		func() bool { return m.ReadBufferInUse() == 4000 },
		time.Second,
		time.Millisecond,
	)
	require.Equal(t, 4000, m.ReadBufferInUse())
}

func TestReadLoopAccountsGrownCapacityAfterDelivery(t *testing.T) {
	t.Parallel()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	t.Cleanup(func() { _ = m.Stop(context.Background()); _ = peerConn.Close() })
	m.RaiseReadBufferBudget(8192)
	first := append(
		[]byte{0x82, 0, 0x59, 0x03, 0xe3},
		bytes.Repeat([]byte{1}, 995)...)
	secondPrefix := append(
		[]byte{0x82, 0, 0x59, 0x13, 0x83},
		bytes.Repeat([]byte{2}, 2995)...)
	initial := append(first, secondPrefix...)
	segment := muxer.NewSegment(0, initial, false)
	require.NotNil(t, segment)
	p := newBudgetTestProtocol(
		t,
		m,
		"grown-retained",
		8192,
		[]*muxer.Segment{segment},
	)
	p.proto.recvQueueChan = make(chan inboundMessage, 1)
	decodeStarted := make(chan struct{})
	finishDecode := make(chan struct{})
	decodeCount := 0
	p.proto.config.MessageFromCborFunc = func(uint, []byte) (Message, error) {
		decodeCount++
		if decodeCount == 2 {
			close(decodeStarted)
			<-finishDecode
		}
		return &MessageBase{}, nil
	}
	done := make(chan struct{})
	go func() { defer close(done); p.proto.readLoop() }()
	t.Cleanup(func() {
		close(p.proto.stopChan)
		close(finishDecode)
		<-done
	})
	select {
	case <-p.proto.recvQueueChan:
	case err := <-p.errorChan:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("first message was not delivered")
	}
	// No receive loop runs here, so release the peer agency the first
	// message reserved, as its transition would.
	p.proto.currentStateMu.Lock()
	p.proto.peerAgencyReserved = false
	p.proto.currentStateMu.Unlock()
	p.proto.pendingBytesMu.Lock()
	p.proto.signalAdmissionChangedLocked()
	p.proto.pendingBytesMu.Unlock()
	// The second message now retains 3000 bytes in a 4000-byte allocation.
	// Appending its remaining 2000 bytes grows the backing allocation to 8000.
	tail := muxer.NewSegment(0, bytes.Repeat([]byte{3}, 2000), false)
	require.NotNil(t, tail)
	p.proto.muxerRecvChan <- tail
	select {
	case <-decodeStarted:
	case err := <-p.errorChan:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("completed second message was not decoded")
	}
	require.Equal(
		t,
		8000,
		m.ReadBufferInUse(),
		"reservation must include grown backing capacity",
	)
}
