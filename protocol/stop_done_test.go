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
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMuxerLoopJoinClosesDoneChan follows the connection's shutdown: a
// signal-only Stop, then the muxer's join of every protocol loop. That join
// returns only once every goroutine of the instance has returned, so DoneChan
// is closed by then. With one P, the last loop to exit wakes the joiner ahead
// of a goroutine woken earlier, which is the ordering that leaves a DoneChan
// closer outside the join still running.
func TestMuxerLoopJoinClosesDoneChan(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	signalOnly, cancel := context.WithCancel(context.Background())
	cancel()
	for i := range 200 {
		p, _, _ := startPanicTestProtocol(t, ProtocolConfig{})
		m := p.config.Muxer
		_ = p.Stop(signalOnly)
		require.NoError(t, m.Stop(context.Background()))
		m.CloseProtocolLoops()
		require.NoError(t, m.WaitProtocolLoops(context.Background()))
		select {
		case <-p.DoneChan():
		default:
			t.Fatalf("iteration %d: loops joined with DoneChan open", i)
		}
		require.True(t, p.IsDone(), "iteration %d: IsDone after join", i)
	}
}
