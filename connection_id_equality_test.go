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
	"net"
	"testing"

	ouroboros "github.com/blinklabs-io/gouroboros"
	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/stretchr/testify/require"
)

// freshTCPAddrConn reports its addresses the way a TCP socket does: a newly
// allocated *net.TCPAddr on every connection, equal in value to the last.
type freshTCPAddrConn struct {
	net.Conn
}

func (freshTCPAddrConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3001}
}

func (freshTCPAddrConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3002}
}

// Two nodes that dial from their listening ports reconnect on the same
// 4-tuple. The replacement's ConnectionId must be the same map key as the
// one it replaces, or every ConnectionId-keyed map holds the two apart.
func TestConnectionIdsFromEqualTCPAddrsAreEqual(t *testing.T) {
	t.Parallel()
	newConn := func() *ouroboros.Connection {
		mockConn := ouroboros_mock.NewConnection(
			ouroboros_mock.ProtocolRoleClient,
			[]ouroboros_mock.ConversationEntry{
				ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
				ouroboros_mock.ConversationEntryHandshakeNtCResponse,
			},
		)
		t.Cleanup(func() { _ = mockConn.Close() })
		conn, err := ouroboros.New(
			ouroboros.WithConnection(freshTCPAddrConn{Conn: mockConn}),
			ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
		)
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close(context.Background()) })
		return conn
	}
	first, second := newConn(), newConn()
	require.Equal(t, first.Id().String(), second.Id().String())
	require.True(t, first.Id() == second.Id(), "equal 4-tuples must give equal ids")
	byId := map[ouroboros.ConnectionId]*ouroboros.Connection{first.Id(): first}
	require.Same(t, first, byId[second.Id()])
	require.IsType(t, &net.TCPAddr{}, second.Id().LocalAddr)
	require.IsType(t, &net.TCPAddr{}, second.Id().RemoteAddr)
}
