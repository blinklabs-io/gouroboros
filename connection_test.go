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
	"fmt"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	ouroboros "github.com/blinklabs-io/gouroboros"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	"github.com/blinklabs-io/gouroboros/protocol/chainsync"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/blinklabs-io/gouroboros/protocol/handshake"
	"github.com/blinklabs-io/gouroboros/protocol/keepalive"
	"github.com/blinklabs-io/gouroboros/protocol/leiosfetch"
	"github.com/blinklabs-io/gouroboros/protocol/leiosnotify"
	"github.com/blinklabs-io/gouroboros/protocol/leiosvotes"
	"github.com/blinklabs-io/gouroboros/protocol/localstatequery"
	"github.com/blinklabs-io/gouroboros/protocol/localtxmonitor"
	"github.com/blinklabs-io/gouroboros/protocol/localtxsubmission"
	"github.com/blinklabs-io/gouroboros/protocol/peersharing"
	"github.com/blinklabs-io/gouroboros/protocol/perasvotes"
	"github.com/blinklabs-io/gouroboros/protocol/txsubmission"
	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

// TestWithDMQ verifies that constructing a Connection with WithDMQ does
// not panic and exposes the DMQ N2C accessors. Full handshake exercise
// against a real DMQ peer is covered by integration tests in downstream
// consumers (e.g. raven, dingo); here we just validate the option plumbing.
func TestWithDMQ(t *testing.T) {
	defer goleak.VerifyNone(t)
	oConn, err := ouroboros.New(ouroboros.WithDMQ(true))
	require.NoError(t, err)
	defer oConn.Close(context.Background())
	// Before setupConnection runs (no underlying conn supplied yet) the
	// DMQ protocol handles are nil. The accessors must still be callable.
	assert.Nil(
		t,
		oConn.LocalMessageSubmission(),
		"LocalMessageSubmission should be nil before handshake",
	)
	assert.Nil(
		t,
		oConn.LocalMessageNotification(),
		"LocalMessageNotification should be nil before handshake",
	)
}

// Ensure that we don't panic when closing the Connection object after a failed Dial() call
func TestDialFailClose(t *testing.T) {
	defer goleak.VerifyNone(t)
	oConn, err := ouroboros.New()
	if err != nil {
		t.Fatalf("unexpected error when creating Connection object: %s", err)
	}
	err = oConn.Dial("unix", "/path/does/not/exist")
	if err == nil {
		t.Fatalf("did not get expected failure on Dial()")
	}
	// Close connection
	oConn.Close(context.Background())
}

func TestDoubleClose(t *testing.T) {
	defer goleak.VerifyNone(t)
	mockConn := ouroboros_mock.NewConnection(
		ouroboros_mock.ProtocolRoleClient,
		[]ouroboros_mock.ConversationEntry{
			ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
			ouroboros_mock.ConversationEntryHandshakeNtCResponse,
		},
	)
	oConn, err := ouroboros.New(
		ouroboros.WithConnection(mockConn),
		ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
	)
	if err != nil {
		t.Fatalf("unexpected error when creating Connection object: %s", err)
	}
	// Async error handler
	go func() {
		err, ok := <-oConn.ErrorChan()
		if !ok {
			return
		}
		// We can't call t.Fatalf() from a different Goroutine, so we panic instead
		panic(fmt.Sprintf("unexpected Ouroboros connection error: %s", err))
	}()
	// Close connection
	if err := oConn.Close(context.Background()); err != nil {
		t.Fatalf("unexpected error when closing Connection object: %s", err)
	}
	// Close connection again
	if err := oConn.Close(context.Background()); err != nil {
		t.Fatalf(
			"unexpected error when closing Connection object again: %s",
			err,
		)
	}
	// Wait for connection shutdown
	select {
	case <-oConn.ErrorChan():
	case <-time.After(10 * time.Second):
		t.Errorf("did not shutdown within timeout")
	}
}

func TestConnectionOptions(t *testing.T) {
	defer goleak.VerifyNone(t)

	testCases := []struct {
		name   string
		option ouroboros.ConnectionOptionFunc
	}{
		{"WithNetworkMagic", ouroboros.WithNetworkMagic(12345)},
		{"WithServer", ouroboros.WithServer(true)},
		{"WithNodeToNode", ouroboros.WithNodeToNode(true)},
		{"WithKeepAlive", ouroboros.WithKeepAlive(true)},
		{"WithDelayMuxerStart", ouroboros.WithDelayMuxerStart(true)},
		{"WithDelayProtocolStart", ouroboros.WithDelayProtocolStart(true)},
		{"WithFullDuplex", ouroboros.WithFullDuplex(true)},
		{"WithPeerSharing", ouroboros.WithPeerSharing(true)},
		{"WithQueryMode", ouroboros.WithQueryMode(true)},
		{"WithHandshakeTimeout", ouroboros.WithHandshakeTimeout(time.Second)},
		{"WithLogger", ouroboros.WithLogger(slog.Default())},
		{"WithErrorChan", ouroboros.WithErrorChan(make(chan error, 10))},
		{"WithNetwork", ouroboros.WithNetwork(ouroboros.NetworkMainnet)},
		{
			"WithBlockFetchConfig",
			ouroboros.WithBlockFetchConfig(blockfetch.Config{}),
		},
		{
			"WithChainSyncConfig",
			ouroboros.WithChainSyncConfig(chainsync.Config{}),
		},
		{
			"WithKeepAliveConfig",
			ouroboros.WithKeepAliveConfig(keepalive.Config{}),
		},
		{
			"WithLocalStateQueryConfig",
			ouroboros.WithLocalStateQueryConfig(localstatequery.Config{}),
		},
		{
			"WithLocalTxMonitorConfig",
			ouroboros.WithLocalTxMonitorConfig(localtxmonitor.Config{}),
		},
		{
			"WithLocalTxSubmissionConfig",
			ouroboros.WithLocalTxSubmissionConfig(localtxsubmission.Config{}),
		},
		{
			"WithPeerSharingConfig",
			ouroboros.WithPeerSharingConfig(peersharing.Config{}),
		},
		{
			"WithTxSubmissionConfig",
			ouroboros.WithTxSubmissionConfig(txsubmission.Config{}),
		},
		{
			"WithLeiosFetchConfig",
			ouroboros.WithLeiosFetchConfig(leiosfetch.Config{}),
		},
		{
			"WithLeiosNotifyConfig",
			ouroboros.WithLeiosNotifyConfig(leiosnotify.Config{}),
		},
		{
			"WithLeiosVotesConfig",
			ouroboros.WithLeiosVotesConfig(leiosvotes.Config{}),
		},
		{
			"WithPerasVotesConfig",
			ouroboros.WithPerasVotesConfig(perasvotes.Config{}),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := ouroboros.New(tc.option)
			require.NoError(t, err)
			require.NotNil(t, conn)
		})
	}
}

func TestNodeToClientHandshakeSetupTimeout(t *testing.T) {
	defer goleak.VerifyNone(t)
	local, remote := net.Pipe()
	t.Cleanup(func() { require.NoError(t, remote.Close()) })

	result := make(chan error, 1)
	go func() {
		_, err := ouroboros.NewConnection(
			ouroboros.WithConnection(local),
			ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
			ouroboros.WithServer(true),
			ouroboros.WithHandshakeTimeout(500*time.Millisecond),
		)
		result <- err
	}()

	_, err := remote.Write([]byte{0})
	require.NoError(t, err)
	select {
	case err := <-result:
		require.ErrorContains(t, err, "handshake did not complete")
	case <-time.After(3 * time.Second):
		t.Fatal("incomplete node-to-client handshake retained the connection")
	}
}

func TestNonPositiveHandshakeTimeoutUsesDefault(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			defer goleak.VerifyNone(t)
			mockConn := ouroboros_mock.NewConnection(
				ouroboros_mock.ProtocolRoleClient,
				[]ouroboros_mock.ConversationEntry{
					ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
					ouroboros_mock.ConversationEntryHandshakeNtCResponse,
				},
			)
			conn, err := ouroboros.NewConnection(
				ouroboros.WithConnection(mockConn),
				ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
				ouroboros.WithHandshakeTimeout(timeout),
			)
			require.NoError(t, err)
			require.NoError(t, conn.Close(context.Background()))
		})
	}
}

func TestPerasVotesHandshakeNegotiation(t *testing.T) {
	defer goleak.VerifyNone(t)
	for _, test := range []struct {
		name        string
		clientOn    bool
		serverOn    bool
		wantEnabled bool
		legacy      bool
	}{
		{
			name: "both peers opt in", clientOn: true, serverOn: true,
			wantEnabled: true,
		},
		{name: "client only", clientOn: true},
		{name: "server only", serverOn: true},
		{name: "neither"},
		{name: "legacy five fields", clientOn: true, serverOn: true, legacy: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			clientPipe, serverPipe := net.Pipe()
			t.Cleanup(func() {
				_ = clientPipe.Close()
				_ = serverPipe.Close()
			})
			type result struct {
				conn *ouroboros.Connection
				err  error
			}
			results := make(chan result, 2)
			clientOptions := []ouroboros.ConnectionOptionFunc{
				ouroboros.WithConnection(
					clientPipe,
				), ouroboros.WithNodeToNode(true),
				ouroboros.WithNetworkMagic(
					42,
				), ouroboros.WithDelayProtocolStart(true),
			}
			serverOptions := []ouroboros.ConnectionOptionFunc{
				ouroboros.WithConnection(
					serverPipe,
				), ouroboros.WithServer(true),
				ouroboros.WithNodeToNode(true), ouroboros.WithNetworkMagic(42),
				ouroboros.WithDelayProtocolStart(true),
			}
			if test.clientOn {
				clientOptions = append(
					clientOptions,
					ouroboros.WithPerasVotesConfig(perasvotes.Config{}),
				)
			}
			if test.serverOn {
				serverOptions = append(
					serverOptions,
					ouroboros.WithPerasVotesConfig(perasvotes.Config{}),
				)
			}
			if test.legacy {
				versions := protocol.ProtocolVersionMap{16: protocol.VersionDataNtN16andUp{
					CborNetworkMagic:                       42,
					CborInitiatorAndResponderDiffusionMode: protocol.DiffusionModeInitiatorOnly,
				}}
				clientOptions = append(clientOptions, ouroboros.WithProtocolVersionMap(versions))
				serverOptions = append(serverOptions, ouroboros.WithProtocolVersionMap(versions))
			}

			go func() {
				conn, err := ouroboros.NewConnection(clientOptions...)
				results <- result{conn: conn, err: err}
			}()
			go func() {
				conn, err := ouroboros.NewConnection(serverOptions...)
				results <- result{conn: conn, err: err}
			}()
			connections := make([]*ouroboros.Connection, 0, 2)
			for range 2 {
				select {
				case got := <-results:
					require.NoError(t, got.err)
					connections = append(connections, got.conn)
				case <-time.After(5 * time.Second):
					t.Fatal("node-to-node handshake did not finish")
				}
			}
			t.Cleanup(func() {
				for _, conn := range connections {
					_ = conn.Close(context.Background())
				}
			})
			for _, conn := range connections {
				version, _ := conn.ProtocolVersion()
				wantVersion := uint16(17)
				if test.legacy {
					wantVersion = 16
				}
				require.Equal(t, wantVersion, version)
				if test.wantEnabled {
					require.NotNil(t, conn.PerasVotes())
				} else {
					require.Nil(t, conn.PerasVotes())
				}
			}
		})
	}
}

// TestServerPeerSharingClientRefusesWhenLocallyDisabled covers an inbound
// duplex connection where this node advertised NoPeerSharing and the remote
// advertised PeerSharingEnabled. The negotiated mode is NoPeerSharing, so the
// remote does not run the protocol; GetPeers on the server-side connection
// must refuse instead of sending a ShareRequest the remote would answer by
// resetting the connection.
func TestServerPeerSharingClientRefusesWhenLocallyDisabled(t *testing.T) {
	defer goleak.VerifyNone(t)
	clientPipe, serverPipe := net.Pipe()
	t.Cleanup(func() {
		_ = clientPipe.Close()
		_ = serverPipe.Close()
	})
	shareRequests := make(chan int, 1)
	remoteCfg := peersharing.NewConfig(
		peersharing.WithShareRequestFunc(
			func(_ peersharing.CallbackContext, amount int) ([]peersharing.PeerAddress, error) {
				select {
				case shareRequests <- amount:
				default:
				}
				return nil, nil
			},
		),
	)
	type result struct {
		conn *ouroboros.Connection
		err  error
	}
	remoteResult := make(chan result, 1)
	localResult := make(chan result, 1)
	go func() {
		conn, err := ouroboros.NewConnection(
			ouroboros.WithConnection(clientPipe),
			ouroboros.WithNodeToNode(true),
			ouroboros.WithNetworkMagic(42),
			ouroboros.WithFullDuplex(true),
			ouroboros.WithPeerSharing(true),
			ouroboros.WithPeerSharingConfig(remoteCfg),
		)
		remoteResult <- result{conn: conn, err: err}
	}()
	go func() {
		conn, err := ouroboros.NewConnection(
			ouroboros.WithConnection(serverPipe),
			ouroboros.WithServer(true),
			ouroboros.WithNodeToNode(true),
			ouroboros.WithNetworkMagic(42),
			ouroboros.WithFullDuplex(true),
			ouroboros.WithPeerSharing(false),
		)
		localResult <- result{conn: conn, err: err}
	}()
	var remote, local *ouroboros.Connection
	for remote == nil || local == nil {
		select {
		case got := <-remoteResult:
			require.NoError(t, got.err)
			remote = got.conn
		case got := <-localResult:
			require.NoError(t, got.err)
			local = got.conn
		case <-time.After(5 * time.Second):
			t.Fatal("node-to-node handshake did not finish")
		}
	}
	// Deferred so the connections close before goleak.VerifyNone runs.
	defer func() {
		_ = local.Close(context.Background())
		_ = remote.Close(context.Background())
	}()

	ps := local.PeerSharing()
	require.NotNil(t, ps)
	peers, err := ps.Client.GetPeers(5)
	require.ErrorIs(t, err, peersharing.ErrPeerSharingDisabledLocally)
	require.Nil(t, peers)
	select {
	case amount := <-shareRequests:
		t.Fatalf("remote received a ShareRequest for %d peers", amount)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestLeiosProtocolsRequireExplicitConfig(t *testing.T) {
	defer goleak.VerifyNone(t)
	for _, test := range []struct {
		name       string
		option     ouroboros.ConnectionOptionFunc
		wantFetch  bool
		wantNotify bool
		wantVotes  bool
	}{
		{name: "without config"},
		{
			name:      "fetch config enables only fetch",
			option:    ouroboros.WithLeiosFetchConfig(leiosfetch.Config{}),
			wantFetch: true,
		},
		{
			name:       "notify config enables only notify",
			option:     ouroboros.WithLeiosNotifyConfig(leiosnotify.Config{}),
			wantNotify: true,
		},
		{
			name:      "votes config enables only votes",
			option:    ouroboros.WithLeiosVotesConfig(leiosvotes.Config{}),
			wantVotes: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			mockConn := ouroboros_mock.NewConnection(
				ouroboros_mock.ProtocolRoleClient,
				[]ouroboros_mock.ConversationEntry{
					ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
					ouroboros_mock.ConversationEntryHandshakeNtNResponse,
				},
			)
			options := []ouroboros.ConnectionOptionFunc{
				ouroboros.WithConnection(mockConn),
				ouroboros.WithNodeToNode(true),
				ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
				ouroboros.WithDelayProtocolStart(true),
			}
			if test.option != nil {
				options = append(options, test.option)
			}
			conn, err := ouroboros.NewConnection(options...)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, conn.Close(context.Background())) })

			version, _ := conn.ProtocolVersion()
			require.Equal(t, ouroboros_mock.MockProtocolVersionNtN, version)
			assert.Equal(t, test.wantNotify, conn.LeiosNotify() != nil)
			assert.Equal(t, test.wantFetch, conn.LeiosFetch() != nil)
			assert.Equal(t, test.wantVotes, conn.LeiosVotes() != nil)
		})
	}
}

func TestConnectionRejectsUnconfiguredLeiosProtocolFromPeer(t *testing.T) {
	defer goleak.VerifyNone(t)
	unknownMessage := &protocol.MessageBase{}
	unknownMessage.SetCbor([]byte{0x80})
	mockConn := ouroboros_mock.NewConnection(
		ouroboros_mock.ProtocolRoleServer,
		[]ouroboros_mock.ConversationEntry{
			ouroboros_mock.ConversationEntryHandshakeRequestOutput,
			ouroboros_mock.ConversationEntryHandshakeNtNResponseInput,
			ouroboros_mock.ConversationEntryOutput{
				ProtocolId: leiosfetch.ProtocolId,
				Messages:   []protocol.Message{unknownMessage},
			},
		},
	)
	conn, err := ouroboros.NewConnection(
		ouroboros.WithConnection(mockConn),
		ouroboros.WithNodeToNode(true),
		ouroboros.WithServer(true),
		ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
		ouroboros.WithDelayProtocolStart(true),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close(context.Background())) })
	require.Nil(t, conn.LeiosFetch())

	select {
	case err := <-conn.ErrorChan():
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal(
			"unconfigured Leios protocol segment did not fail the connection",
		)
	}
}

func TestConnectionOptionCombinations(t *testing.T) {
	defer goleak.VerifyNone(t)

	// Test applying multiple options in sequence
	options := []ouroboros.ConnectionOptionFunc{
		ouroboros.WithNetworkMagic(12345),
		ouroboros.WithServer(false),
		ouroboros.WithNodeToNode(true),
		ouroboros.WithKeepAlive(true),
		ouroboros.WithDelayMuxerStart(false),
		ouroboros.WithFullDuplex(true),
		ouroboros.WithPeerSharing(true),
		ouroboros.WithLogger(slog.Default()),
	}

	conn, err := ouroboros.New(options...)
	require.NoError(t, err, "should create connection with multiple options")
	require.NotNil(t, conn, "connection should not be nil")
}

func TestConnectionErrorChan(t *testing.T) {
	defer goleak.VerifyNone(t)

	// Test with provided error channel
	customErrChan := make(chan error, 10)
	conn, err := ouroboros.New(ouroboros.WithErrorChan(customErrChan))
	require.NoError(t, err)
	require.NotNil(t, conn)

	// ErrorChan should return the provided channel
	errChan := conn.ErrorChan()
	assert.NotNil(t, errChan, "ErrorChan should not be nil")
}

func TestConnectionErrorChanDefault(t *testing.T) {
	defer goleak.VerifyNone(t)

	// Test without providing error channel - should create default
	conn, err := ouroboros.New()
	require.NoError(t, err)
	require.NotNil(t, conn)

	errChan := conn.ErrorChan()
	assert.NotNil(
		t,
		errChan,
		"ErrorChan should not be nil even without explicit config",
	)
}

func TestConnectionMuxerBeforeSetup(t *testing.T) {
	defer goleak.VerifyNone(t)

	// Connection without actual network connection should have nil muxer
	conn, err := ouroboros.New()
	require.NoError(t, err)
	require.NotNil(t, conn)

	muxer := conn.Muxer()
	assert.Nil(t, muxer, "Muxer should be nil before connection setup")
}

func TestConnectionIdBeforeSetup(t *testing.T) {
	defer goleak.VerifyNone(t)

	// Connection without actual network connection should have zero ID
	conn, err := ouroboros.New()
	require.NoError(t, err)
	require.NotNil(t, conn)

	id := conn.Id()
	assert.Nil(
		t,
		id.LocalAddr,
		"LocalAddr should be nil before connection setup",
	)
	assert.Nil(
		t,
		id.RemoteAddr,
		"RemoteAddr should be nil before connection setup",
	)
}

func TestConnectionProtocolGettersBeforeSetup(t *testing.T) {
	defer goleak.VerifyNone(t)

	// Protocol getters should return nil before connection setup
	conn, err := ouroboros.New()
	require.NoError(t, err)
	require.NotNil(t, conn)

	assert.Nil(t, conn.BlockFetch(), "BlockFetch should be nil before setup")
	assert.Nil(t, conn.ChainSync(), "ChainSync should be nil before setup")
	assert.Nil(t, conn.Handshake(), "Handshake should be nil before setup")
	assert.Nil(t, conn.KeepAlive(), "KeepAlive should be nil before setup")
	assert.Nil(t, conn.LeiosFetch(), "LeiosFetch should be nil before setup")
	assert.Nil(t, conn.LeiosNotify(), "LeiosNotify should be nil before setup")
	assert.Nil(t, conn.LeiosVotes(), "LeiosVotes should be nil before setup")
	assert.Nil(
		t,
		conn.LocalStateQuery(),
		"LocalStateQuery should be nil before setup",
	)
	assert.Nil(
		t,
		conn.LocalTxMonitor(),
		"LocalTxMonitor should be nil before setup",
	)
	assert.Nil(
		t,
		conn.LocalTxSubmission(),
		"LocalTxSubmission should be nil before setup",
	)
	assert.Nil(t, conn.PeerSharing(), "PeerSharing should be nil before setup")
	assert.Nil(
		t,
		conn.TxSubmission(),
		"TxSubmission should be nil before setup",
	)
}

func TestConnectionProtocolGettersAfterSetup(t *testing.T) {
	defer goleak.VerifyNone(t)

	mockConn := ouroboros_mock.NewConnection(
		ouroboros_mock.ProtocolRoleClient,
		[]ouroboros_mock.ConversationEntry{
			ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
			ouroboros_mock.ConversationEntryHandshakeNtCResponse,
		},
	)
	conn, err := ouroboros.New(
		ouroboros.WithConnection(mockConn),
		ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
	)
	require.NoError(t, err)
	require.NotNil(t, conn)

	go func() {
		for range conn.ErrorChan() {
			// drain errors
		}
	}()

	// NtC protocols should be initialized after handshake
	assert.NotNil(t, conn.ChainSync())
	assert.NotNil(t, conn.Handshake())
	assert.NotNil(t, conn.LocalTxSubmission())

	// NtN protocols should be nil in NtC mode
	assert.Nil(t, conn.BlockFetch())
	assert.Nil(t, conn.TxSubmission())

	// Muxer and ID should be valid after setup
	assert.NotNil(t, conn.Muxer())
	id := conn.Id()
	assert.NotNil(t, id.LocalAddr)
	assert.NotNil(t, id.RemoteAddr)

	err = conn.Close(context.Background())
	assert.NoError(t, err)
}

func TestConnectionProtocolVersion(t *testing.T) {
	defer goleak.VerifyNone(t)

	mockConn := ouroboros_mock.NewConnection(
		ouroboros_mock.ProtocolRoleClient,
		[]ouroboros_mock.ConversationEntry{
			ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
			ouroboros_mock.ConversationEntryHandshakeNtCResponse,
		},
	)
	conn, err := ouroboros.New(
		ouroboros.WithConnection(mockConn),
		ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
	)
	require.NoError(t, err)
	require.NotNil(t, conn)

	go func() {
		for range conn.ErrorChan() {
			// drain errors
		}
	}()

	version, _ := conn.ProtocolVersion()
	assert.NotZero(
		t,
		version,
		"Protocol version should be non-zero after handshake",
	)

	err = conn.Close(context.Background())
	assert.NoError(t, err)
}

func TestConnectionQueryMode(t *testing.T) {
	defer goleak.VerifyNone(t)

	queryVersionMap := protocol.GetProtocolVersionMap(
		protocol.ProtocolModeNodeToClient,
		ouroboros_mock.MockNetworkMagic,
		protocol.DiffusionModeInitiatorOnly,
		false,
		false,
	)
	proposalVersionMap := protocol.GetProtocolVersionMap(
		protocol.ProtocolModeNodeToClient, ouroboros_mock.MockNetworkMagic,
		protocol.DiffusionModeInitiatorOnly, false, true,
	)
	for version, data := range proposalVersionMap {
		if !data.Query() {
			delete(proposalVersionMap, version)
		}
	}

	mockConn := ouroboros_mock.NewConnection(
		ouroboros_mock.ProtocolRoleClient,
		[]ouroboros_mock.ConversationEntry{
			ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
			ouroboros_mock.ConversationEntryOutput{
				ProtocolId: handshake.ProtocolId,
				IsResponse: true,
				Messages: []protocol.Message{
					handshake.NewMsgQueryReply(queryVersionMap),
				},
			},
		},
	)
	conn, err := ouroboros.New(
		ouroboros.WithConnection(mockConn),
		ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
		ouroboros.WithQueryMode(true),
		ouroboros.WithProtocolVersionMap(proposalVersionMap),
	)
	require.NoError(
		t,
		err,
		"unexpected error when creating Connection object in query mode",
	)
	require.NotNil(t, conn)

	// In query mode, no protocols are set up
	assert.Nil(t, conn.ChainSync(), "ChainSync should be nil in query mode")
	assert.Nil(t, conn.BlockFetch(), "BlockFetch should be nil in query mode")
	assert.Nil(
		t,
		conn.TxSubmission(),
		"TxSubmission should be nil in query mode",
	)
	assert.Nil(
		t,
		conn.LocalStateQuery(),
		"LocalStateQuery should be nil in query mode",
	)
	assert.Nil(
		t,
		conn.LocalTxMonitor(),
		"LocalTxMonitor should be nil in query mode",
	)
	assert.Nil(
		t,
		conn.LocalTxSubmission(),
		"LocalTxSubmission should be nil in query mode",
	)

	// QueryReplyVersionMap should return the version map
	versionMap := conn.QueryReplyVersionMap()
	require.NotNil(
		t,
		versionMap,
		"QueryReplyVersionMap should not be nil after query mode",
	)
	assert.NotEmpty(t, versionMap, "QueryReplyVersionMap should not be empty")

	err = conn.Close(context.Background())
	assert.NoError(t, err)

	// Wait for connection shutdown
	select {
	case <-conn.ErrorChan():
	case <-time.After(10 * time.Second):
		t.Errorf("did not shutdown within timeout")
	}
}

// TestNoErrorOnGracefulProtocolDone tests that when a remote client sends a Done
// message on a protocol (e.g. ChainSync) before the connection is closed, the
// connection does not surface an error to the consumer.
func TestNoErrorOnGracefulProtocolDone(t *testing.T) {
	defer goleak.VerifyNone(t)

	mockConn := ouroboros_mock.NewConnection(
		ouroboros_mock.ProtocolRoleServer,
		[]ouroboros_mock.ConversationEntry{
			// Mock client sends ProposeVersions to gouroboros server
			ouroboros_mock.ConversationEntryOutput{
				ProtocolId: handshake.ProtocolId,
				Messages: []protocol.Message{
					handshake.NewMsgProposeVersions(
						protocol.ProtocolVersionMap{
							(10 + protocol.ProtocolVersionNtCOffset): protocol.VersionDataNtC9to14(
								ouroboros_mock.MockNetworkMagic,
							),
						},
					),
				},
			},
			// Mock client reads AcceptVersion from gouroboros server
			ouroboros_mock.ConversationEntryInput{
				ProtocolId:      handshake.ProtocolId,
				IsResponse:      true,
				MsgFromCborFunc: handshake.NewMsgFromCbor,
				Message: handshake.NewMsgAcceptVersion(
					(10 + protocol.ProtocolVersionNtCOffset),
					protocol.VersionDataNtC9to14(
						ouroboros_mock.MockNetworkMagic,
					),
				),
			},
			// Mock client sends ChainSync Done to gracefully stop the protocol
			ouroboros_mock.ConversationEntryOutput{
				ProtocolId: chainsync.ProtocolIdNtC,
				Messages:   []protocol.Message{chainsync.NewMsgDone()},
			},
			// Give the server time to process the Done message and restart
			ouroboros_mock.ConversationEntrySleep{
				Duration: 500 * time.Millisecond,
			},
			// Close the connection from within the mock conversation loop
			ouroboros_mock.ConversationEntryClose{},
		},
	)

	oConn, err := ouroboros.New(
		ouroboros.WithConnection(mockConn),
		ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
		ouroboros.WithServer(true),
	)
	require.NoError(t, err, "unexpected error when creating Connection object")

	// Drain the error channel and collect any errors
	var connErrors []error
	done := make(chan struct{})
	go func() {
		defer close(done)
		for err := range oConn.ErrorChan() {
			connErrors = append(connErrors, err)
		}
	}()

	// Wait for the error channel to close (connection fully shut down)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out waiting for connection shutdown")
	}

	// No errors should have been surfaced: the remote peer sent Done before closing
	require.Empty(
		t,
		connErrors,
		"expected no errors after graceful protocol Done",
	)
}

// TestErrorOnUngracefulClose tests that when a connection is closed while
// a protocol is actively in use (not in idle/initial state), the connection
// correctly surfaces an error.
func TestErrorOnUngracefulClose(t *testing.T) {
	defer goleak.VerifyNone(t)

	// Use a long-running FindIntersect callback so the protocol stays in a
	// non-idle (Intersect) state when the connection is closed.
	callbackDone := make(chan struct{})
	callbackEntered := make(chan (<-chan any), 1)
	var releaseCallback sync.Once
	release := func() { releaseCallback.Do(func() { close(callbackDone) }) }
	defer release()
	chainSyncCfg := mustChainSyncConfig(
		chainsync.WithFindIntersectFunc(
			func(ctx chainsync.CallbackContext, _ []pcommon.Point) (pcommon.Point, chainsync.Tip, error) {
				callbackEntered <- ctx.ConnectionDoneChan
				// Block until test cleanup – the connection will be closed before this returns
				<-callbackDone
				return pcommon.Point{}, chainsync.Tip{}, fmt.Errorf("test done")
			},
		),
	)

	mockConn := ouroboros_mock.NewConnection(
		ouroboros_mock.ProtocolRoleServer,
		[]ouroboros_mock.ConversationEntry{
			// Mock client sends ProposeVersions to gouroboros server
			ouroboros_mock.ConversationEntryOutput{
				ProtocolId: handshake.ProtocolId,
				Messages: []protocol.Message{
					handshake.NewMsgProposeVersions(
						protocol.ProtocolVersionMap{
							(10 + protocol.ProtocolVersionNtCOffset): protocol.VersionDataNtC9to14(
								ouroboros_mock.MockNetworkMagic,
							),
						},
					),
				},
			},
			// Mock client reads AcceptVersion from gouroboros server
			ouroboros_mock.ConversationEntryInput{
				ProtocolId:      handshake.ProtocolId,
				IsResponse:      true,
				MsgFromCborFunc: handshake.NewMsgFromCbor,
				Message: handshake.NewMsgAcceptVersion(
					(10 + protocol.ProtocolVersionNtCOffset),
					protocol.VersionDataNtC9to14(
						ouroboros_mock.MockNetworkMagic,
					),
				),
			},
			// Mock client sends ChainSync FindIntersect to move the
			// protocol out of its idle/initial state
			ouroboros_mock.ConversationEntryOutput{
				ProtocolId: chainsync.ProtocolIdNtC,
				Messages: []protocol.Message{
					chainsync.NewMsgFindIntersect(nil),
				},
			},
			// Give the server time to receive the message and transition state
			ouroboros_mock.ConversationEntrySleep{
				Duration: 200 * time.Millisecond,
			},
			// Close without sending Done - protocol is in Intersect state
			ouroboros_mock.ConversationEntryClose{},
		},
	)

	oConn, err := ouroboros.New(
		ouroboros.WithConnection(mockConn),
		ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
		ouroboros.WithServer(true),
		ouroboros.WithChainSyncConfig(chainSyncCfg),
	)
	require.NoError(t, err, "unexpected error when creating Connection object")

	// We should receive a connection error since the protocol was in a non-idle state
	var connectionDone <-chan any
	select {
	case connectionDone = <-callbackEntered:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for FindIntersect callback")
	}
	select {
	case err, ok := <-oConn.ErrorChan():
		require.True(t, ok, "error channel closed without receiving an error")
		require.NotNil(t, err, "received nil error")
		t.Logf("received expected error on ungraceful close: %s", err)
	case <-time.After(5 * time.Second):
		require.Fail(t, "timed out waiting for connection error")
	}
	select {
	case <-connectionDone:
	case <-time.After(5 * time.Second):
		require.Fail(t, "connection lifecycle channel did not close")
	}

	release()
	require.NoError(t, oConn.Close(context.Background()))
}

func TestConnectionProtocolVersionMap(t *testing.T) {
	t.Parallel()
	const magic = 42
	defaults := protocol.GetProtocolVersionMap(protocol.ProtocolModeNodeToNode,
		magic, protocol.DiffusionModeInitiatorOnly, false, false)
	legacyData := &protocol.VersionDataNtN16andUp{
		CborNetworkMagic:                       magic,
		CborInitiatorAndResponderDiffusionMode: protocol.DiffusionModeInitiatorOnly,
	}
	legacy := protocol.ProtocolVersionMap{16: legacyData}
	option := ouroboros.WithProtocolVersionMap(legacy)
	delete(legacy, 16)
	legacyData.CborNetworkMagic = 99
	for _, tc := range []struct {
		name     string
		versions protocol.ProtocolVersionMap
		options  []ouroboros.ConnectionOptionFunc
	}{
		{name: "default-four-fields", versions: defaults},
		{name: "legacy-five-fields", versions: protocol.ProtocolVersionMap{16: protocol.VersionDataNtN16andUp{
			CborNetworkMagic:                       magic,
			CborInitiatorAndResponderDiffusionMode: protocol.DiffusionModeInitiatorOnly,
		}}, options: []ouroboros.ConnectionOptionFunc{option}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, server := range []bool{false, true} {
				for range 2 {
					role := ouroboros_mock.ProtocolRoleClient
					if server {
						role = ouroboros_mock.ProtocolRoleServer
					}
					conversation := []ouroboros_mock.ConversationEntry{
						ouroboros_mock.ConversationEntryInput{
							ProtocolId:      handshake.ProtocolId,
							MsgFromCborFunc: handshake.NewMsgFromCbor,
							Message: handshake.NewMsgProposeVersions(
								tc.versions,
							),
						},
						ouroboros_mock.ConversationEntryOutput{
							ProtocolId: handshake.ProtocolId,
							IsResponse: true,
							Messages: []protocol.Message{
								handshake.NewMsgAcceptVersion(
									16,
									tc.versions[16],
								),
							},
						},
					}
					if server {
						conversation = []ouroboros_mock.ConversationEntry{
							ouroboros_mock.ConversationEntryOutput{
								ProtocolId: handshake.ProtocolId,
								Messages: []protocol.Message{
									handshake.NewMsgProposeVersions(
										protocol.ProtocolVersionMap{
											16: tc.versions[16],
										},
									),
								},
							},
							ouroboros_mock.ConversationEntryInput{
								ProtocolId:      handshake.ProtocolId,
								IsResponse:      true,
								MsgFromCborFunc: handshake.NewMsgFromCbor,
								Message: handshake.NewMsgAcceptVersion(
									16,
									tc.versions[16],
								),
							},
						}
					}
					mockConn := ouroboros_mock.NewConnection(role, conversation)

					options := []ouroboros.ConnectionOptionFunc{
						ouroboros.WithConnection(mockConn),
						ouroboros.WithNetworkMagic(magic),
						ouroboros.WithNodeToNode(true),
						ouroboros.WithDelayProtocolStart(true),
						ouroboros.WithServer(server),
					}
					options = append(options, tc.options...)
					conn, err := ouroboros.NewConnection(options...)
					require.NoError(t, err)
					version, data := conn.ProtocolVersion()
					require.EqualValues(t, 16, version)
					require.Equal(t, tc.versions[16], data)
					require.NoError(t, conn.Close(t.Context()))
				}
			}
		})
	}
}

func TestConnectionProtocolVersionMapRejectsConflicts(t *testing.T) {
	t.Parallel()
	valid := protocol.VersionDataNtN16andUp{
		CborNetworkMagic:                       42,
		CborInitiatorAndResponderDiffusionMode: protocol.DiffusionModeInitiatorOnly,
	}
	for _, tc := range []struct {
		name     string
		versions protocol.ProtocolVersionMap
		options  []ouroboros.ConnectionOptionFunc
	}{
		{name: "empty", versions: protocol.ProtocolVersionMap{}},
		{name: "nil", versions: nil},
		{name: "nil-entry", versions: protocol.ProtocolVersionMap{16: nil}},
		{name: "unknown-version", versions: protocol.ProtocolVersionMap{99: valid}},
		{name: "wrong-mode", versions: protocol.ProtocolVersionMap{32783: protocol.VersionDataNtC15andUp{CborNetworkMagic: 42}}},
		{name: "wrong-magic", versions: protocol.ProtocolVersionMap{16: protocol.VersionDataNtN16andUp{CborNetworkMagic: 99}}},
		{name: "wrong-diffusion", versions: protocol.ProtocolVersionMap{16: valid}, options: []ouroboros.ConnectionOptionFunc{ouroboros.WithFullDuplex(true)}},
		{name: "wrong-query", versions: protocol.ProtocolVersionMap{16: valid}, options: []ouroboros.ConnectionOptionFunc{ouroboros.WithQueryMode(true)}},
		{name: "wrong-peer-sharing", versions: protocol.ProtocolVersionMap{16: valid}, options: []ouroboros.ConnectionOptionFunc{ouroboros.WithPeerSharing(true)}},
		{name: "peras-without-config", versions: protocol.ProtocolVersionMap{16: protocol.VersionDataNtN16andUp{CborNetworkMagic: 42, CborInitiatorAndResponderDiffusionMode: true, CborPerasSupport: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := []ouroboros.ConnectionOptionFunc{
				ouroboros.WithNetworkMagic(42),
				ouroboros.WithNodeToNode(true),
				ouroboros.WithProtocolVersionMap(tc.versions),
			}
			opts = append(opts, tc.options...)
			conn, err := ouroboros.NewConnection(opts...)
			require.Error(t, err)
			require.Nil(t, conn)
		})
	}
}

func TestConnectionProtocolVersionMapLocalModes(t *testing.T) {
	t.Parallel()
	for _, dmq := range []bool{false, true} {
		t.Run(fmt.Sprintf("dmq=%t", dmq), func(t *testing.T) {
			versions := protocol.GetProtocolVersionMap(
				protocol.ProtocolModeNodeToClient, 42,
				protocol.DiffusionModeInitiatorOnly, false, false,
			)
			if dmq {
				versions = protocol.GetProtocolVersionMapDMQNtC(42, false)
			}
			conn, err := ouroboros.NewConnection(
				ouroboros.WithNetworkMagic(42), ouroboros.WithDMQ(dmq),
				ouroboros.WithProtocolVersionMap(versions),
			)
			require.NoError(t, err)
			require.NoError(t, conn.Close(t.Context()))
		})
	}
}

func TestConnectionProtocolVersionMapPeerSharing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		version uint16
		fields  int
		max     uint
	}{
		{"v11", 11, 4, protocol.PeerSharingModeV11PeerSharingPublic},
		{"v12", 12, 4, protocol.PeerSharingModeV11PeerSharingPublic},
		{"v13", 13, 4, protocol.PeerSharingModePeerSharingPublic},
		{"v16-four", 16, 4, protocol.PeerSharingModePeerSharingPublic},
		{"v16-five", 16, 5, protocol.PeerSharingModePeerSharingPublic},
		{"v17", 17, 5, protocol.PeerSharingModePeerSharingPublic},
	} {
		for mode := uint(0); mode <= 3; mode++ {
			t.Run(fmt.Sprintf("%s/mode=%d", tc.name, mode), func(t *testing.T) {
				four := protocol.VersionDataNtN11to12{
					CborNetworkMagic:                       42,
					CborInitiatorAndResponderDiffusionMode: protocol.DiffusionModeInitiatorOnly,
					CborPeerSharing:                        mode,
				}
				var value protocol.VersionData = four
				if tc.version >= 13 {
					value = protocol.VersionDataNtN13andUp{VersionDataNtN11to12: four}
				}
				if tc.fields == 5 {
					value = protocol.VersionDataNtN16andUp{
						CborNetworkMagic: 42, CborInitiatorAndResponderDiffusionMode: four.DiffusionMode(), CborPeerSharing: mode,
					}
				}
				connection, err := ouroboros.NewConnection(
					ouroboros.WithNodeToNode(true), ouroboros.WithNetworkMagic(42),
					ouroboros.WithPeerSharing(mode != 0),
					ouroboros.WithProtocolVersionMap(protocol.ProtocolVersionMap{tc.version: value}),
				)
				if mode > tc.max {
					require.Error(t, err)
					require.Nil(t, connection)
					return
				}
				require.NoError(t, err)
				require.NoError(t, connection.Close(t.Context()))
			})
		}
	}
}

func TestConnectionQueryModeRejectsAcceptance(t *testing.T) {
	t.Parallel()
	for _, version := range []uint16{9 + protocol.ProtocolVersionNtCOffset, 15 + protocol.ProtocolVersionNtCOffset} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			versions := protocol.GetProtocolVersionMap(protocol.ProtocolModeNodeToClient, 42,
				protocol.DiffusionModeInitiatorOnly, false, true)
			raw := ouroboros_mock.NewConnection(ouroboros_mock.ProtocolRoleClient,
				[]ouroboros_mock.ConversationEntry{
					ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
					ouroboros_mock.ConversationEntryOutput{
						ProtocolId: handshake.ProtocolId, IsResponse: true,
						Messages: []protocol.Message{handshake.NewMsgAcceptVersion(version, versions[version])},
					},
				})
			connection, err := ouroboros.NewConnection(ouroboros.WithConnection(raw),
				ouroboros.WithNetworkMagic(42), ouroboros.WithQueryMode(true))
			require.ErrorContains(t, err, "without a query reply")
			require.Nil(t, connection)
		})
	}
}

func TestConnectionProtocolVersionMapCapabilityFloors(t *testing.T) {
	t.Parallel()
	for _, mixed := range []bool{false, true} {
		versions := protocol.ProtocolVersionMap{9 + protocol.ProtocolVersionNtCOffset: protocol.VersionDataNtC9to14(42)}
		if mixed {
			versions[15+protocol.ProtocolVersionNtCOffset] = protocol.VersionDataNtC15andUp{CborNetworkMagic: 42, CborQuery: true}
		}
		connection, err := ouroboros.NewConnection(ouroboros.WithNetworkMagic(42),
			ouroboros.WithQueryMode(true), ouroboros.WithProtocolVersionMap(versions))
		require.ErrorContains(t, err, "does not support handshake queries")
		require.Nil(t, connection)
	}
	versions := protocol.ProtocolVersionMap{16: protocol.VersionDataNtN16andUp{
		CborNetworkMagic: 42, CborInitiatorAndResponderDiffusionMode: protocol.DiffusionModeInitiatorOnly, CborPerasSupport: true,
	}}
	connection, err := ouroboros.NewConnection(ouroboros.WithNetworkMagic(42),
		ouroboros.WithNodeToNode(true), ouroboros.WithPerasVotesConfig(perasvotes.Config{}),
		ouroboros.WithProtocolVersionMap(versions))
	require.ErrorContains(t, err, "cannot advertise Peras support")
	require.Nil(t, connection)
}
