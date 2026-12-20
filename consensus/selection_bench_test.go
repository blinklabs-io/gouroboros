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

package consensus

import "testing"

var chainSelectionBenchmarkResult int

func BenchmarkPraosChainSelectorVRFTiebreak(b *testing.B) {
	var low, high [64]byte
	low[63] = 1
	high[0] = 1
	a := NewSimpleChainTip(100, 10, low[:])
	c := NewSimpleChainTip(100, 10, high[:])
	selector := NewPraosChainSelector(2160)
	b.ReportAllocs()
	b.ResetTimer()
	var result int
	for b.Loop() {
		result = selector.Compare(a, c)
	}
	chainSelectionBenchmarkResult = result
}
