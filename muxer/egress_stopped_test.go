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
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A waiter whose sender stops before the writer grants it the turn must not
// write, even when the grant and the stop are both ready when it selects.
// The window between enqueueing and selecting is a few instructions wide, so
// the scenario is repeated; a correct acquire never fails an iteration.
func TestEgressStoppedBeforeGrantDoesNotWrite(t *testing.T) {
	t.Parallel()
	const iterations = 50000
	e := &egress{}
	for i := range iterations {
		// The writer holds the turn.
		_, err := e.acquire(newTestSegment(testPraosId), nil, nil)
		require.NoError(t, err)
		stopped := make(chan struct{})
		result := make(chan error, 1)
		go func() {
			_, err := e.acquire(
				newTestSegment(testPraosId),
				nil,
				stopped,
			)
			result <- err
		}()
		deadline := time.Now().Add(10 * time.Second)
		for e.waiting() != 1 {
			if time.Now().After(deadline) {
				t.Fatalf("iteration %d: waiter never queued", i)
			}
			runtime.Gosched()
		}
		// Stop the sender and pass the turn on back to back, so both may
		// be ready by the time the waiter selects.
		close(stopped)
		e.release()
		err = <-result
		if err == nil {
			// Free the turn so later iterations proceed.
			e.release()
		}
		require.ErrorIs(
			t,
			err,
			errSenderStopped,
			"iteration %d: stopped sender was granted the turn",
			i,
		)
	}
}
