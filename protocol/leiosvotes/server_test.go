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
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/peersharing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnconfiguredRequestRemainsBusyAndPreservesSharedBearer(t *testing.T) {
	connA, connB := net.Pipe()
	m := muxer.New(connA)
	errs := make(chan error, 1)
	connId := connection.ConnectionId{
		LocalAddr:  &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
		RemoteAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
	}
	server := mustNewServer(
		protocol.ProtocolOptions{
			ConnectionId: connId,
			ErrorChan:    errs,
			Muxer:        m,
		},
		&Config{Timeout: time.Millisecond},
	)
	peerSharingCfg := peersharing.NewConfig(
		peersharing.WithShareRequestFunc(
			func(
				peersharing.CallbackContext,
				int,
			) ([]peersharing.PeerAddress, error) {
				return []peersharing.PeerAddress{}, nil
			},
		),
	)
	peerSharingServer := peersharing.NewServer(
		protocol.ProtocolOptions{
			ConnectionId: connId,
			ErrorChan:    errs,
			Muxer:        m,
		},
		&peerSharingCfg,
	)
	server.Start()
	peerSharingServer.Start()
	m.Start()
	t.Cleanup(func() {
		server.Stop(context.Background())
		peerSharingServer.Stop(context.Background())
		_ = m.Stop(context.Background())
		_ = connA.Close()
		_ = connB.Close()
	})

	data, err := cbor.Encode(NewMsgVotesRequestNext(1))
	require.NoError(t, err)
	writeTestSegment(t, connB, muxer.NewSegment(ProtocolId, data, false))
	require.Never(t, func() bool {
		select {
		case <-errs:
			return true
		default:
			return false
		}
	}, 20*time.Millisecond, time.Millisecond,
		"unconfigured responder timed out or reported an error",
	)
	require.Eventually(t, func() bool {
		return !server.ProtocolInstance().IsInTerminalOrIdleState()
	}, time.Second, time.Millisecond,
		"unconfigured request did not enter Busy",
	)

	peerData, err := cbor.Encode(peersharing.NewMsgShareRequest(1))
	require.NoError(t, err)
	writeTestSegment(
		t,
		connB,
		muxer.NewSegment(peersharing.ProtocolId, peerData, false),
	)
	require.NoError(t, connB.SetReadDeadline(time.Now().Add(time.Second)))
	segment := requireReadTestSegment(t, connB)
	require.Equal(t, uint16(peersharing.ProtocolId), segment.GetProtocolId())
	require.Equal(
		t,
		[]byte{0x82, peersharing.MessageTypeSharePeers, 0x80},
		segment.Payload,
	)
}

func TestUnconfiguredInvalidRequestReportsStateError(t *testing.T) {
	connA, connB := net.Pipe()
	m := muxer.New(connA)
	errs := make(chan error, 1)
	server := mustNewServer(
		protocol.ProtocolOptions{
			ConnectionId: testConnectionId(),
			ErrorChan:    errs,
			Muxer:        m,
		},
		nil,
	)
	server.Start()
	m.Start()
	t.Cleanup(func() {
		server.Stop(context.Background())
		_ = m.Stop(context.Background())
		_ = connA.Close()
		_ = connB.Close()
	})

	data, err := cbor.Encode(NewMsgVotesRequestNext(0))
	require.NoError(t, err)
	writeTestSegment(t, connB, muxer.NewSegment(ProtocolId, data, false))
	var protocolErr error
	require.Eventually(t, func() bool {
		select {
		case protocolErr = <-errs:
			return true
		default:
			return false
		}
	}, time.Second, time.Millisecond)
	assert.ErrorContains(t, protocolErr, "state transition")
}

func TestNewServer(t *testing.T) {
	cfg := mustNewConfig()
	server := mustNewServer(
		protocol.ProtocolOptions{ConnectionId: testConnectionId()},
		&cfg,
	)

	require.NotNil(t, server)
	assert.NotNil(t, server.ProtocolInstance())
	assert.NotNil(t, server.config)
}

func TestNewServerPropagatesConnectionDoneChan(t *testing.T) {
	done := make(chan any)
	server := mustNewServer(protocol.ProtocolOptions{
		ConnectionId:       testConnectionId(),
		ConnectionDoneChan: done,
	}, nil)
	close(done)
	select {
	case <-server.callbackContext.ConnectionDoneChan:
	default:
		t.Fatal("connection lifecycle channel did not close")
	}
}

func TestStartedServerCallbackObservesConnectionShutdown(t *testing.T) {
	connA, connB := net.Pipe()
	defer connA.Close()
	defer connB.Close()
	m := muxer.New(connA)
	defer m.Stop(context.Background())

	connectionDone := make(chan any)
	callbackEntered := make(chan struct{})
	callbackReturned := make(chan struct{})
	cfg := mustNewConfig(WithRequestNextFunc(
		func(ctx CallbackContext, _ uint64) ([]Vote, error) {
			close(callbackEntered)
			<-ctx.ConnectionDoneChan
			close(callbackReturned)
			return nil, errors.New("test: connection shutdown")
		},
	))
	server := mustNewServer(protocol.ProtocolOptions{
		ConnectionId:       testConnectionId(),
		ConnectionDoneChan: connectionDone,
		Muxer:              m,
	}, &cfg)
	server.Start()
	defer server.ProtocolInstance().Stop(context.Background())
	defer func() {
		select {
		case <-connectionDone:
		default:
			close(connectionDone)
		}
	}()
	m.Start()

	requestData, err := cbor.Encode(NewMsgVotesRequestNext(1))
	require.NoError(t, err)
	require.NoError(t, connB.SetWriteDeadline(time.Now().Add(time.Second)))
	writeTestSegment(t, connB, muxer.NewSegment(ProtocolId, requestData, false))
	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for LeiosVotes request callback")
	}
	close(connectionDone)
	select {
	case <-callbackReturned:
	case <-time.After(time.Second):
		t.Fatal("request callback did not observe connection shutdown")
	}
	select {
	case <-server.DoneChan():
	case <-time.After(time.Second):
		t.Fatal("protocol did not stop after request callback returned")
	}
}

func TestHandleRequestNextCallbackIsCalled(t *testing.T) {
	called := false
	cfg := mustNewConfig(
		WithRequestNextFunc(
			func(ctx CallbackContext, count uint64) ([]Vote, error) {
				called = true
				assert.Equal(t, uint64(2), count)
				return nil, errors.New("test: stopping before send")
			},
		),
	)
	server := &Server{
		config:          &cfg,
		callbackContext: CallbackContext{ConnectionId: testConnectionId()},
	}
	server.initProtocol()

	err := server.handleRequestNext(NewMsgVotesRequestNext(2))

	assert.Error(t, err)
	assert.True(t, called)
}

func TestHandleRequestNextNilCallback(t *testing.T) {
	cfg := mustNewConfig()
	server := &Server{
		config:          &cfg,
		callbackContext: CallbackContext{ConnectionId: testConnectionId()},
	}
	server.initProtocol()

	err := server.handleRequestNext(NewMsgVotesRequestNext(1))

	assert.NoError(t, err)
}

func TestHandleRequestNextNilConfig(t *testing.T) {
	server := &Server{
		config:          nil,
		callbackContext: CallbackContext{ConnectionId: testConnectionId()},
	}
	server.initProtocol()

	err := server.handleRequestNext(NewMsgVotesRequestNext(1))

	assert.NoError(t, err)
}

func TestHandleRequestNextInvalidCount(t *testing.T) {
	cfg := mustNewConfig()
	server := &Server{
		config:          &cfg,
		callbackContext: CallbackContext{ConnectionId: testConnectionId()},
	}
	server.initProtocol()

	err := server.handleRequestNext(NewMsgVotesRequestNext(0))

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid count")
}

func TestHandleRequestNextWrongVoteCount(t *testing.T) {
	cfg := mustNewConfig(
		WithRequestNextFunc(
			func(ctx CallbackContext, count uint64) ([]Vote, error) {
				return []Vote{testVote()}, nil
			},
		),
	)
	server := &Server{
		config:          &cfg,
		callbackContext: CallbackContext{ConnectionId: testConnectionId()},
	}
	server.initProtocol()

	err := server.handleRequestNext(NewMsgVotesRequestNext(2))

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "callback returned 1")
}

func TestServerMessageHandlerUnexpectedType(t *testing.T) {
	cfg := mustNewConfig()
	server := mustNewServer(
		protocol.ProtocolOptions{ConnectionId: testConnectionId()},
		&cfg,
	)

	err := server.messageHandler(NewMsgVote(testVote()))

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "unexpected message type")
}

func TestServerMessageHandlerRequestNext(t *testing.T) {
	called := false
	cfg := mustNewConfig(
		WithRequestNextFunc(
			func(ctx CallbackContext, count uint64) ([]Vote, error) {
				called = true
				return nil, errors.New("test: callback error")
			},
		),
	)
	server := mustNewServer(
		protocol.ProtocolOptions{ConnectionId: testConnectionId()},
		&cfg,
	)

	err := server.messageHandler(NewMsgVotesRequestNext(1))

	assert.Error(t, err)
	assert.True(t, called)
}

func TestNew(t *testing.T) {
	cfg := mustNewConfig()
	leiosVotes, err := New(
		protocol.ProtocolOptions{ConnectionId: testConnectionId()},
		&cfg,
	)

	require.NoError(t, err)
	require.NotNil(t, leiosVotes)
	assert.NotNil(t, leiosVotes.Client)
	assert.NotNil(t, leiosVotes.Server)
}

func TestNewNormalizesZeroValueConfig(t *testing.T) {
	cfg := Config{}
	leiosVotes, err := New(
		protocol.ProtocolOptions{ConnectionId: testConnectionId()},
		&cfg,
	)

	require.NoError(t, err)
	require.NotNil(t, leiosVotes)
	assert.Equal(
		t,
		DefaultRequestNextCount,
		leiosVotes.Client.config.RequestNextCount,
	)
	assert.Equal(
		t,
		DefaultRequestNextCount,
		leiosVotes.Server.config.RequestNextCount,
	)
}

func TestNewReturnsErrorOnInvalidConfig(t *testing.T) {
	cfg := Config{
		PipelineLimit:    MaxPipelineLimit + 1,
		RequestNextCount: DefaultRequestNextCount,
	}

	opts := protocol.ProtocolOptions{ConnectionId: testConnectionId()}
	require.NotPanics(t, func() {
		lv, err := New(opts, &cfg)
		require.Error(t, err)
		assert.Nil(t, lv)
		c, err := NewClient(opts, &cfg)
		require.Error(t, err)
		assert.Nil(t, c)
		s, err := NewServer(opts, &cfg)
		require.Error(t, err)
		assert.Nil(t, s)
	})
}

func TestServerCallbackContext(t *testing.T) {
	cfg := mustNewConfig()
	server := mustNewServer(
		protocol.ProtocolOptions{ConnectionId: testConnectionId()},
		&cfg,
	)

	assert.Equal(t, testConnectionId(), server.callbackContext.ConnectionId)
	assert.Equal(t, server, server.callbackContext.Server)
}
