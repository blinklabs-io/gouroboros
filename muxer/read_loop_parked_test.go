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
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

// TestReadLoopParkedBeforeStart checks that the read loop reports that it is
// parked before the muxer starts, and that nothing is read from the wire
// until Start: the peer's write cannot complete while the loop is parked.
func TestReadLoopParkedBeforeStart(t *testing.T) {
	defer goleak.VerifyNone(t)
	local, peer := net.Pipe()
	defer peer.Close()
	m := muxer.New(local)
	defer m.Stop(t.Context())
	select {
	case <-m.ReadLoopParked():
	case <-time.After(5 * time.Second):
		t.Fatal("read loop did not report that it is parked")
	}
	written := make(chan error, 1)
	go func() {
		segment := muxer.NewSegment(0, []byte{1}, false)
		_, err := peer.Write(createSegmentData(segment))
		written <- err
	}()
	select {
	case <-written:
		t.Fatal("read loop read from the wire before Start")
	case <-time.After(100 * time.Millisecond):
	}
	m.Start()
	select {
	case err := <-written:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("read loop did not read after Start")
	}
}
