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
	"context"
	"net"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/stretchr/testify/require"
)

// An empty message received in the initial state is not an error, but it ends
// the read loop, so the protocol must stop and release its muxer registration.
func TestEmptyInitialStateMessageStopsProtocol(t *testing.T) {
	t.Parallel()
	const protocolId = uint16(99)
	for _, tc := range []struct {
		name    string
		payload []byte
	}{
		{"empty payload", nil},
		{"empty array", []byte{0x80}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conn, peer := net.Pipe()
			m := muxer.New(conn)
			t.Cleanup(func() {
				_ = m.Stop(context.Background())
				_ = conn.Close()
				_ = peer.Close()
			})
			state := NewState(1, "idle")
			errorChan := make(chan error, 1)
			p := New(ProtocolConfig{
				Name:       "test",
				ProtocolId: protocolId,
				Muxer:      m,
				ErrorChan:  errorChan,
				Role:       ProtocolRoleServer,
				StateMap: StateMap{
					state: StateMapEntry{Agency: AgencyClient},
				},
				InitialState: state,
			})
			p.EnsureRegistered()
			// The muxer refuses a zero-length segment, so both cases are
			// handed to the read loop directly.
			recv := make(chan *muxer.Segment, 1)
			p.muxerRecvChan = recv
			p.Start()
			t.Cleanup(func() { _ = p.Stop(context.Background()) })

			recv <- muxer.NewSegment(protocolId, tc.payload, false)
			select {
			case <-p.DoneChan():
			case <-time.After(5 * time.Second):
				t.Fatal("protocol kept running without a read loop")
			}
			// DoneChan can close before stop unregisters the role; Stop
			// joins that work.
			stopCtx, cancel := context.WithTimeout(
				context.Background(),
				5*time.Second,
			)
			defer cancel()
			require.NoError(t, p.Stop(stopCtx))
			require.Zero(
				t,
				m.IngressLimit(protocolId, muxer.ProtocolRoleResponder),
				"muxer receiver is still registered",
			)
			require.Empty(t, errorChan)
		})
	}
}
