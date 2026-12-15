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

package chainsync

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pqHeaderBytes is the size of a post-quantum Dijkstra header, including the
// era tag and chain-sync wrapper.
const pqHeaderBytes = 27_600

func TestStateMapNtNPostQuantumIngressBudget(t *testing.T) {
	t.Parallel()

	classical := stateMapNtN(false)
	for state, entry := range classical {
		require.Equal(t, StateMapNtN[state].PendingReceiveByteBudget,
			entry.PendingReceiveByteBudget)
	}
	require.Less(t, MaxPendingMessageBytes, MaxPipelineLimit*pqHeaderBytes,
		"the specification budget cannot hold a full pipeline of PQ headers")

	pq := stateMapNtN(true)
	require.Len(t, pq, len(StateMapNtN))
	for state, entry := range pq {
		orig := StateMapNtN[state]
		require.Equal(
			t,
			orig.PendingMessageByteLimit,
			entry.PendingMessageByteLimit,
		)
		if orig.PendingReceiveByteBudget > 0 {
			require.GreaterOrEqual(
				t,
				entry.PendingReceiveByteBudget,
				MaxPipelineLimit*pqHeaderBytes,
			)
		}
		// One header must fit the per-message limit unchanged.
		if orig.PendingMessageByteLimit > 0 {
			require.Greater(t, entry.PendingMessageByteLimit, pqHeaderBytes)
		}
	}
	// The shared map is not modified.
	require.Equal(t, MaxPendingMessageBytes,
		StateMapNtN[stateIdle].PendingReceiveByteBudget)
}
