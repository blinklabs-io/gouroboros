// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package leiosvotes_test

import (
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/protocol/leiosvotes"
	"github.com/stretchr/testify/require"
)

func TestNewConfigReturnsErrorOnInvalidOptions(t *testing.T) {
	tests := map[string]leiosvotes.LeiosVotesOptionFunc{
		"negative pipeline limit": leiosvotes.WithPipelineLimit(-1),
		"pipeline limit too large": leiosvotes.WithPipelineLimit(
			leiosvotes.MaxPipelineLimit + 1,
		),
		"zero request next count": leiosvotes.WithRequestNextCount(0),
		"request next count too large": leiosvotes.WithRequestNextCount(
			leiosvotes.MaxRequestNextCount + 1,
		),
		"zero timeout":     leiosvotes.WithTimeout(0),
		"negative timeout": leiosvotes.WithTimeout(-time.Second),
	}
	for name, opt := range tests {
		t.Run(name, func(t *testing.T) {
			require.NotPanics(t, func() {
				_, err := leiosvotes.NewConfig(opt)
				require.Error(t, err)
			})
		})
	}
}

func TestNewConfigDefaults(t *testing.T) {
	cfg, err := leiosvotes.NewConfig()
	require.NoError(t, err)
	require.Equal(t, leiosvotes.DefaultPipelineLimit, cfg.PipelineLimit)
}
