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
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

// A fragment marked as followed by more commits its sender to handing over the
// rest. The muxer takes them even when the role stops and its queue is empty
// before they arrive.
func TestStoppedSenderTakesFragmentsStillOwed(t *testing.T) {
	t.Parallel()
	const protocolId = uint16(8)
	t.Run("started message is finished", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			conn := &payloadConn{
				tokens: make(chan struct{}, 2),
				closed: make(chan struct{}),
			}
			conn.tokens <- struct{}{}
			conn.tokens <- struct{}{}
			m := newTestMuxer(t, conn)
			t.Cleanup(func() { _ = conn.Close() })
			ch, _, _ := m.RegisterProtocol(protocolId, ProtocolRoleResponder)
			first := NewSegment(protocolId, []byte{1}, true)
			first.SetMoreFollows()
			ch <- first
			synctest.Wait()
			require.Equal(t, []byte{1}, conn.payloads())

			m.UnregisterProtocol(protocolId, ProtocolRoleResponder)
			synctest.Wait()
			last := NewSegment(protocolId, []byte{2}, true)
			last.SetContinuation()
			ch <- last
			synctest.Wait()
			require.Equal(
				t,
				[]byte{1, 2},
				conn.payloads(),
				"the last fragment was not written after the role stopped",
			)
		})
	})
	t.Run("abandoned message is drained", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			const holderId = uint16(2)
			// No token: the holder keeps the turn, so the first fragment is
			// abandoned before it is written.
			conn := &payloadConn{
				tokens: make(chan struct{}, 1),
				closed: make(chan struct{}),
			}
			m := newTestMuxer(t, conn)
			t.Cleanup(func() { _ = conn.Close() })
			holder, _, _ := m.RegisterProtocol(holderId, ProtocolRoleResponder)
			ch, _, _ := m.RegisterProtocol(protocolId, ProtocolRoleResponder)
			holder <- NewSegment(holderId, []byte{9}, true)
			synctest.Wait()
			first := NewSegment(protocolId, []byte{1}, true)
			first.SetMoreFollows()
			ch <- first
			synctest.Wait()

			m.UnregisterProtocol(protocolId, ProtocolRoleResponder)
			synctest.Wait()
			delivered := make(chan error, 1)
			last := NewSegment(protocolId, []byte{2}, true)
			last.SetContinuation()
			last.SetDeliveryChan(delivered)
			ch <- last
			synctest.Wait()
			select {
			case err := <-delivered:
				require.Error(t, err)
			default:
				t.Fatal("the last fragment was left unreported in the queue")
			}
			require.Empty(t, conn.payloads())
		})
	})
}
