// Copyright 2024 Blink Labs Software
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
	"fmt"
	"net"
	"runtime"
	"sync"
	"weak"
)

// ConnectionId identifies a connection by its local and remote addresses.
// Build one with NewConnectionId so that equal TCP addresses compare equal.
type ConnectionId struct {
	LocalAddr  net.Addr
	RemoteAddr net.Addr
}

func (c ConnectionId) String() string {
	local, remote := "<nil>", "<nil>"
	if c.LocalAddr != nil {
		local = c.LocalAddr.String()
	}
	if c.RemoteAddr != nil {
		remote = c.RemoteAddr.String()
	}
	return fmt.Sprintf(
		"%s<->%s",
		local,
		remote,
	)
}

// NewConnectionId returns the ConnectionId for a connection between local and
// remote. Equal TCP addresses are replaced by one shared *net.TCPAddr, so two
// connections on the same 4-tuple, such as a reconnect between nodes that
// dial from their listening ports, have equal ids and the same map key. Go
// compares interface values holding pointers by identity, so ids built from
// the separately allocated addresses a socket returns would never be equal.
//
// Callers must not modify the addresses of a returned id: they are shared by
// every id built from an equal address.
func NewConnectionId(local, remote net.Addr) ConnectionId {
	return ConnectionId{
		LocalAddr:  canonicalAddr(local),
		RemoteAddr: canonicalAddr(remote),
	}
}

// tcpAddrs maps a TCP address to the one *net.TCPAddr that ids built from it
// share. The pointers are weak: an address leaves the table once no id
// references it, and a later id gets a new shared address. While any id
// holding it remains, for example in a map awaiting a late close event, a new
// connection on the same address gets that same pointer. tcpAddrsMu guards
// tcpAddrs.
var (
	tcpAddrsMu sync.Mutex
	tcpAddrs   = map[string]weak.Pointer[net.TCPAddr]{}
)

// canonicalAddr returns the shared address for addr. Only TCP addresses are
// shared: a live TCP 4-tuple names one connection, while every node-to-client
// connection on a Unix socket has the same address pair, and sharing those
// would give distinct live connections equal ids.
func canonicalAddr(addr net.Addr) net.Addr {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp == nil {
		return addr
	}
	key := tcp.String()
	tcpAddrsMu.Lock()
	defer tcpAddrsMu.Unlock()
	if shared := tcpAddrs[key].Value(); shared != nil {
		return shared
	}
	ptr := weak.Make(tcp)
	tcpAddrs[key] = ptr
	runtime.AddCleanup(tcp, releaseTCPAddr, tcpAddrEntry{key: key, ptr: ptr})
	return tcp
}

type tcpAddrEntry struct {
	key string
	ptr weak.Pointer[net.TCPAddr]
}

// releaseTCPAddr removes a collected address from tcpAddrs, unless the key
// was already given a newer address.
func releaseTCPAddr(e tcpAddrEntry) {
	tcpAddrsMu.Lock()
	defer tcpAddrsMu.Unlock()
	if tcpAddrs[e.key] == e.ptr {
		delete(tcpAddrs, e.key)
	}
}
