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

package connection

import (
	"net"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestConnectionIdString(t *testing.T) {
	t.Parallel()
	local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3000}
	remote := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3001}
	for _, tc := range []struct {
		name string
		id   ConnectionId
		want string
	}{
		{name: "zero value", want: "<nil><-><nil>"},
		{
			name: "missing local", id: ConnectionId{RemoteAddr: remote},
			want: "<nil><->127.0.0.1:3001",
		},
		{
			name: "missing remote", id: ConnectionId{LocalAddr: local},
			want: "127.0.0.1:3000<-><nil>",
		},
		{
			name: "TCP", id: ConnectionId{local, remote},
			want: "127.0.0.1:3000<->127.0.0.1:3001",
		},
		{
			name: "Unix",
			id: ConnectionId{
				LocalAddr:  &net.UnixAddr{Name: "node.socket", Net: "unix"},
				RemoteAddr: &net.UnixAddr{Net: "unix"},
			},
			want: "node.socket<->",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got string
			require.NotPanics(t, func() { got = tc.id.String() })
			require.Equal(t, tc.want, got)
		})
	}
}

// Not t.Parallel: testing.AllocsPerRun measures process-wide allocation.
func TestConnectionIdStringAllocations(t *testing.T) {
	id := ConnectionId{
		LocalAddr:  &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3000},
		RemoteAddr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 2), Port: 3001},
	}
	allocs := testing.AllocsPerRun(100, func() {
		benchmarkConnectionIdString = id.String()
	})
	if allocs > 7 {
		t.Fatalf("connection ID formatting allocated %.0f objects", allocs)
	}
}

func TestNewConnectionIdSharesEqualTCPAddrs(t *testing.T) {
	t.Parallel()
	tcp := func(port int) *net.TCPAddr {
		return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
	}
	first := NewConnectionId(tcp(4001), tcp(4002))
	second := NewConnectionId(tcp(4001), tcp(4002))
	require.True(t, first == second)
	require.NotEqual(t, first, NewConnectionId(tcp(4001), tcp(4003)))
	require.IsType(t, &net.TCPAddr{}, second.LocalAddr)
}

// Every node-to-client connection on a socket has the same address pair, so
// sharing Unix addresses would give distinct live connections equal ids.
func TestNewConnectionIdKeepsUnixAddrsDistinct(t *testing.T) {
	t.Parallel()
	unix := func(name string) *net.UnixAddr {
		return &net.UnixAddr{Name: name, Net: "unix"}
	}
	first := NewConnectionId(unix("node.socket"), unix(""))
	second := NewConnectionId(unix("node.socket"), unix(""))
	require.False(t, first == second)
}

// Not t.Parallel: it forces garbage collection and reads the process-wide
// address table.
func TestNewConnectionIdReleasesUnreferencedTCPAddrs(t *testing.T) {
	const key = "127.0.0.1:4100"
	tabled := func() bool {
		tcpAddrsMu.Lock()
		defer tcpAddrsMu.Unlock()
		entry, ok := tcpAddrs[key]
		return ok && entry.Value() != nil
	}
	func() {
		id := NewConnectionId(
			&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4100},
			nil,
		)
		require.NotNil(t, id.LocalAddr)
		// Without this the release below would also pass if the address
		// had never been tabled.
		require.True(t, tabled(), "a live id's address is missing from the table")
		runtime.KeepAlive(id)
	}()
	// runtime.AddCleanup runs asynchronously after a collection, so collect
	// until the cleanup has removed the entry. The deadline only bounds a
	// failure; a correct table releases the entry as soon as it runs.
	require.Eventually(t, func() bool {
		runtime.GC()
		tcpAddrsMu.Lock()
		defer tcpAddrsMu.Unlock()
		_, ok := tcpAddrs[key]
		return !ok
	}, 30*time.Second, time.Millisecond,
		"an address no id references stayed in the table")
}
