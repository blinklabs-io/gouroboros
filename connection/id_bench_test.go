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
	"testing"
)

var benchmarkConnectionIdString string

func BenchmarkConnectionIdString(b *testing.B) {
	for _, tc := range []struct {
		name string
		id   ConnectionId
	}{
		{name: "zero"},
		{
			name: "IPv4",
			id: ConnectionId{
				LocalAddr:  &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3000},
				RemoteAddr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 2), Port: 3001},
			},
		},
		{
			name: "IPv6Zone",
			id: ConnectionId{
				LocalAddr:  &net.TCPAddr{IP: net.ParseIP("fe80::1"), Port: 3000, Zone: "eth0"},
				RemoteAddr: &net.TCPAddr{IP: net.ParseIP("2001:db8::2"), Port: 3001},
			},
		},
		{
			name: "Unix",
			id: ConnectionId{
				LocalAddr:  &net.UnixAddr{Name: "node.socket", Net: "unix"},
				RemoteAddr: &net.UnixAddr{Net: "unix"},
			},
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				benchmarkConnectionIdString = tc.id.String()
			}
		})
	}
}
