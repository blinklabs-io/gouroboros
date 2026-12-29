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
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// payloadConn paces writes with tokens and records the first payload byte of
// each segment written.
type payloadConn struct {
	net.Conn
	tokens  chan struct{}
	closed  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	written []byte
}

// A segment header is eight bytes.
func (c *payloadConn) Write(b []byte) (int, error) {
	select {
	case <-c.tokens:
	case <-c.closed:
		return 0, net.ErrClosed
	}
	c.mu.Lock()
	c.written = append(c.written, b[8])
	c.mu.Unlock()
	return len(b), nil
}

func (c *payloadConn) SetWriteDeadline(time.Time) error { return nil }
func (c *payloadConn) SetReadDeadline(time.Time) error  { return nil }
func (c *payloadConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (c *payloadConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *payloadConn) payloads() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.written...)
}

// A role registered again while its previous sender is still writing a
// started message must not put its own segments on the wire before the rest
// of that message.
func TestRestartedRoleWaitsForStartedMessage(t *testing.T) {
	t.Parallel()
	const protocolId = uint16(8)
	for _, tc := range []struct {
		name string
		stop func(*Muxer)
	}{
		{"unregister", func(m *Muxer) {
			m.UnregisterProtocol(protocolId, ProtocolRoleResponder)
		}},
		{"suspend", func(m *Muxer) {
			m.SuspendProtocol(protocolId, ProtocolRoleResponder, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				conn := &payloadConn{
					tokens: make(chan struct{}, 3),
					closed: make(chan struct{}),
				}
				m := newTestMuxer(t, conn)
				t.Cleanup(func() { _ = conn.Close() })
				segment := func(payload byte, continuation bool) *Segment {
					seg := NewSegment(protocolId, []byte{payload}, true)
					if continuation {
						seg.SetContinuation()
					}
					return seg
				}

				oldCh, _, _ := m.RegisterProtocol(
					protocolId, ProtocolRoleResponder,
				)
				oldCh <- segment(1, false)
				// The first fragment has the turn and waits for the transport.
				synctest.Wait()
				oldCh <- segment(2, true)
				tc.stop(m)
				newCh, _, _ := m.RegisterProtocol(
					protocolId, ProtocolRoleResponder,
				)
				newCh <- segment(3, false)
				synctest.Wait()
				require.Empty(t, conn.payloads())

				for range 3 {
					conn.tokens <- struct{}{}
				}
				synctest.Wait()
				require.Equal(
					t,
					[]byte{1, 2, 3},
					conn.payloads(),
					"the restarted role wrote before the old message ended",
				)
			})
		})
	}
}
