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

package chainsync_test

import (
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/protocol/chainsync"
	"github.com/stretchr/testify/require"
)

func TestWithByronSlotsPerEpoch(t *testing.T) {
	config := mustNewConfig(chainsync.WithByronSlotsPerEpoch(600))
	require.Equal(t, uint64(600), config.ByronSlotsPerEpoch)
}

func TestNewConfigReturnsErrorOnInvalidOptions(t *testing.T) {
	tests := map[string]chainsync.ChainSyncOptionFunc{
		"negative pipeline limit": chainsync.WithPipelineLimit(-1),
		"pipeline limit too large": chainsync.WithPipelineLimit(
			chainsync.MaxPipelineLimit + 1,
		),
		"negative recv queue size": chainsync.WithRecvQueueSize(-1),
		"recv queue size too large": chainsync.WithRecvQueueSize(
			chainsync.MaxRecvQueueSize + 1,
		),
		"negative pipeline buffer size": chainsync.WithPipelineBufferSize(-1),
		"negative pipeline drain timeout": chainsync.WithPipelineDrainTimeout(
			-time.Second,
		),
	}
	for name, opt := range tests {
		t.Run(name, func(t *testing.T) {
			require.NotPanics(t, func() {
				_, err := chainsync.NewConfig(opt)
				require.Error(t, err)
			})
		})
	}
}
