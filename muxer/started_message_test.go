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

// A role stopped while the last fragment of a message waits for its turn, after
// an earlier fragment was written, must not leave the peer with a truncated
// message.
func TestStoppedSenderFinishesStartedMessage(t *testing.T) {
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
			t.Cleanup(func() { _ = conn.Close() })
			send := func(
				ch chan *Segment, id uint16, continuation bool,
			) <-chan error {
				res := make(chan error, 1)
				seg := NewSegment(id, []byte{1}, true)
				if continuation {
					seg.SetContinuation()
				}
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
					t.Fatal("segment was neither written nor abandoned")
					return nil
				}
			}
			waitFor := func(cond func() bool) {
				t.Helper()
				require.Eventually(t, cond, 5*time.Second, time.Millisecond)
			}
			busy := func() bool {
				m.egress.mu.Lock()
				defer m.egress.mu.Unlock()
				return m.egress.busy
			}
			holder, _, _ := m.RegisterProtocol(holderId, ProtocolRoleResponder)
			waiter, _, _ := m.RegisterProtocol(waiterId, ProtocolRoleResponder)

			held := send(holder, holderId, false)
			waitFor(busy)
			first := send(waiter, waiterId, false)
			waitFor(func() bool { return m.egress.waiting() == 1 })
			conn.tokens <- struct{}{} // holder's segment written
			require.NoError(t, result(held))
			// The first fragment now has the turn.
			held2 := send(holder, holderId, false)
			waitFor(func() bool { return m.egress.waiting() == 1 })
			conn.tokens <- struct{}{} // first fragment written
			require.NoError(t, result(first))

			// The holder has the turn; the last fragment waits for it.
			last := send(waiter, waiterId, true)
			waitFor(func() bool { return m.egress.waiting() == 1 })
			tc.stop(m, waiterId)

			conn.tokens <- struct{}{} // holder's second segment written
			require.NoError(t, result(held2))
			// The last fragment is written, or abandoned, never left waiting.
			select {
			case conn.tokens <- struct{}{}:
			case err := <-last:
				t.Fatalf("last fragment was dropped: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("last fragment was neither written nor abandoned")
			}
			require.NoError(t, result(last), "last fragment was dropped")
			require.Equal(
				t,
				[]uint16{holderId, waiterId, holderId, waiterId},
				conn.order(),
			)
		})
	}
}

// A role stopped while a fragment of a message is being written, with the
// next fragment still queued, must finish the message. When the first
// fragment never had the turn, nothing of the message is written.
func TestStoppedSenderFinishesQueuedContinuation(t *testing.T) {
	t.Parallel()
	const holderId, waiterId = uint16(2), uint16(8)
	stops := []struct {
		name string
		stop func(*Muxer, uint16)
	}{
		{"unregister", func(m *Muxer, id uint16) {
			m.UnregisterProtocol(id, ProtocolRoleResponder)
		}},
		{"suspend", func(m *Muxer, id uint16) {
			m.SuspendProtocol(id, ProtocolRoleResponder, nil)
		}},
	}
	for _, tc := range stops {
		setup := func(t *testing.T) (
			*Muxer, *gateConn, func(chan *Segment, uint16, bool) <-chan error,
			func(<-chan error) error,
		) {
			conn := newGateConn(0)
			m := newTestMuxer(t, conn)
			t.Cleanup(func() { _ = conn.Close() })
			send := func(
				ch chan *Segment, id uint16, continuation bool,
			) <-chan error {
				res := make(chan error, 1)
				seg := NewSegment(id, []byte{1}, true)
				if continuation {
					seg.SetContinuation()
				}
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
					t.Fatal("segment was neither written nor abandoned")
					return nil
				}
			}
			return m, conn, send, result
		}
		t.Run(tc.name+"/first fragment mid-write", func(t *testing.T) {
			t.Parallel()
			m, conn, send, result := setup(t)
			waiter, _, _ := m.RegisterProtocol(waiterId, ProtocolRoleResponder)
			first := send(waiter, waiterId, false)
			require.Eventually(t, func() bool {
				m.egress.mu.Lock()
				defer m.egress.mu.Unlock()
				return m.egress.busy
			}, 5*time.Second, time.Millisecond)
			last := send(waiter, waiterId, true)
			tc.stop(m, waiterId)

			conn.tokens <- struct{}{} // first fragment written
			require.NoError(t, result(first))
			select {
			case conn.tokens <- struct{}{}:
			case err := <-last:
				t.Fatalf("queued last fragment was dropped: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("last fragment was neither written nor abandoned")
			}
			require.NoError(t, result(last), "last fragment was dropped")
			require.Equal(t, []uint16{waiterId, waiterId}, conn.order())
		})
		t.Run(tc.name+"/first fragment never started", func(t *testing.T) {
			t.Parallel()
			m, conn, send, result := setup(t)
			holder, _, _ := m.RegisterProtocol(holderId, ProtocolRoleResponder)
			waiter, _, _ := m.RegisterProtocol(waiterId, ProtocolRoleResponder)
			held := send(holder, holderId, false)
			require.Eventually(t, func() bool {
				m.egress.mu.Lock()
				defer m.egress.mu.Unlock()
				return m.egress.busy
			}, 5*time.Second, time.Millisecond)
			first := send(waiter, waiterId, false)
			require.Eventually(t, func() bool {
				return m.egress.waiting() == 1
			}, 5*time.Second, time.Millisecond)
			last := send(waiter, waiterId, true)
			tc.stop(m, waiterId)

			require.Error(t, result(first))
			require.Error(t, result(last))
			conn.tokens <- struct{}{} // holder's segment written
			require.NoError(t, result(held))
			require.Equal(t, []uint16{holderId}, conn.order())
		})
	}
}
