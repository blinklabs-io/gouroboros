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

package muxer_test

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

// gatedConn records any read-side call made before the test starts the
// muxer. The read loop calls SetReadDeadline and then Read only after the
// start gate, so a violation means the gate was passed early.
type gatedConn struct {
	net.Conn
	started    atomic.Bool
	violations atomic.Int32
	passed     chan struct{}
}

func (c *gatedConn) SetReadDeadline(d time.Time) error {
	if !c.started.Load() {
		c.violations.Add(1)
	}
	select {
	case c.passed <- struct{}{}:
	default:
	}
	return c.Conn.SetReadDeadline(d)
}

func (c *gatedConn) Read(b []byte) (int, error) {
	if !c.started.Load() {
		c.violations.Add(1)
	}
	return c.Conn.Read(b)
}

// TestReadLoopParkedBeforeStart checks that the read loop reports that it is
// parked before the muxer starts and makes no read-side call until Start.
func TestReadLoopParkedBeforeStart(t *testing.T) {
	defer goleak.VerifyNone(t)
	local, peer := net.Pipe()
	defer peer.Close()
	conn := &gatedConn{Conn: local, passed: make(chan struct{}, 1)}
	m := muxer.New(conn)
	defer m.Stop(t.Context())
	select {
	case <-m.ReadLoopParked():
	case <-time.After(5 * time.Second):
		t.Fatal("read loop did not report that it is parked")
	}
	require.Zero(t, conn.violations.Load(), "read before Start")
	conn.started.Store(true)
	m.Start()
	select {
	case <-conn.passed:
	case <-time.After(5 * time.Second):
		t.Fatal("read loop did not pass the gate after Start")
	}
	require.Zero(t, conn.violations.Load(), "read before Start")
}
