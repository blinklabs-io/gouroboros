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

package muxer

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A sender waiting for its turn to write returns once its protocol role stops,
// so restarted protocols do not accumulate workers behind a slow transport. A
// write that already has the turn still completes.
func TestStoppedSenderStopsWaitingForTransport(t *testing.T) {
	t.Parallel()
	const holderId, waiterId = uint16(2), uint16(8)
	for _, tc := range []struct {
		name string
		stop func(*Muxer, uint16)
	}{
		{"unregister", func(m *Muxer, id uint16) {
			m.UnregisterProtocol(id, ProtocolRoleResponder)
		}},
		{"suspend", func(m *Muxer, id uint16) {
			m.SuspendProtocol(id, ProtocolRoleResponder, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conn := newGateConn(0)
			m := newTestMuxer(t, conn)
			// Unblocks a pending write so the muxer can stop on failure.
			t.Cleanup(func() { _ = conn.Close() })
			send := func(ch chan *Segment, id uint16) <-chan error {
				res := make(chan error, 1)
				seg := NewSegment(id, []byte{1}, true)
				seg.SetDeliveryChan(res)
				ch <- seg
				return res
			}
			result := func(res <-chan error) error {
				t.Helper()
				select {
				case err := <-res:
					return err
				case <-time.After(5 * time.Second):
					t.Fatal("sender is still waiting for the transport")
					return nil
				}
			}
			holder, _, _ := m.RegisterProtocol(holderId, ProtocolRoleResponder)
			waiter, _, _ := m.RegisterProtocol(waiterId, ProtocolRoleResponder)

			held := send(holder, holderId)
			require.Eventually(t, func() bool {
				m.egress.mu.Lock()
				defer m.egress.mu.Unlock()
				return m.egress.busy
			}, 5*time.Second, time.Millisecond)
			waiting := send(waiter, waiterId)
			require.Eventually(t, func() bool {
				return m.egress.waiting() == 1
			}, 5*time.Second, time.Millisecond)

			tc.stop(m, waiterId)
			require.Error(t, result(waiting))
			require.Zero(t, m.egress.waiting())

			// The role holding the turn stops mid-write.
			tc.stop(m, holderId)
			conn.tokens <- struct{}{}
			require.NoError(t, result(held))

			// The muxer survives, and the next generation can send.
			next, _, _ := m.RegisterProtocol(waiterId, ProtocolRoleResponder)
			sent := send(next, waiterId)
			conn.tokens <- struct{}{}
			require.NoError(t, result(sent))
			require.Equal(t, []uint16{holderId, waiterId}, conn.order())
		})
	}
}
