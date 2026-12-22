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

package common

import (
	"fmt"
	"testing"
)

var benchmarkHash Blake2b256

func BenchmarkBlake2b256Hash(b *testing.B) {
	for _, size := range []int{32, 256, 4096} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			data := make([]byte, size)
			for i := range data {
				data[i] = byte(i)
			}
			b.ReportAllocs()
			for b.Loop() {
				benchmarkHash = Blake2b256Hash(data)
			}
		})
	}
}
