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

package conformance

import (
	"math/bits"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEligibilityReplaySelection(t *testing.T) {
	t.Parallel()
	const first = uint64(1000)
	assigned := map[uint64]struct{}{first + 7: {}}
	cases := []struct {
		name          string
		offset, count uint64
		want          bool
	}{
		{"short range remains exhaustive", 6, eligibilityEpochReplaySlots, true},
		{"assigned slot remains checked", 7, eligibilityEpochReplaySlots + 1, true},
		{"negative sample remains checked", eligibilityEpochReplayStride, eligibilityEpochReplaySlots + 1, true},
		{"long range honors instrumentation budget", 6, eligibilityEpochReplaySlots + 1, bits.UintSize != 32 && !eligibilityRaceEnabled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, eligibilityReplaySlot(tc.offset, tc.count, assigned, first))
		})
	}
}
