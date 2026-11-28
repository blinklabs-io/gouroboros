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

package pipeline

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestReserveRawCborBytesSeesReleaseBeforeItWaits releases the whole budget
// after a Submit has found it exhausted and decided to wait, but before it
// waits. The Submit must still be woken: it reads rawBytesFreed in the same
// rawBudgetMu critical section as its budget check, and the release closes
// that channel, so a release in this window is never lost.
func TestReserveRawCborBytesSeesReleaseBeforeItWaits(t *testing.T) {
	const limit = 100
	p := NewBlockPipeline(
		WithTrustedDecodeOnly(),
		WithMaxRawCborBytes(limit),
	)
	var once sync.Once
	waits := 0
	p.testRawBudgetWait = func() {
		waits++
		once.Do(func() { p.releaseRawCborBytes(limit) })
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, p.Start(ctx))
	t.Cleanup(func() { require.NoError(t, p.Stop(context.Background())) })

	require.NoError(t, p.reserveRawCborBytes(ctx, limit))

	waitCtx, waitCancel := context.WithTimeout(ctx, 2*time.Second)
	defer waitCancel()
	require.NoError(
		t,
		p.reserveRawCborBytes(waitCtx, 1),
		"a release between the budget check and the wait must wake the reservation",
	)
	require.Equal(t, 1, waits, "the reservation waited once, then took the freed budget")

	p.rawBudgetMu.Lock()
	inUse := p.rawBytesInUse
	p.rawBudgetMu.Unlock()
	require.Equal(t, uint64(1), inUse)
	p.releaseRawCborBytes(1)
}
