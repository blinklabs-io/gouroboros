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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
)

func nativeScriptChildren12Fixture(tb testing.TB) []byte {
	tb.Helper()
	leaf, err := cbor.Encode([]any{uint(0), make([]byte, 28)})
	if err != nil {
		tb.Fatal(err)
	}
	data := make([]byte, 1, 1+12*len(leaf))
	data[0] = 0x8c
	for range 12 {
		data = append(data, leaf...)
	}
	return data
}

func BenchmarkNativeScriptChildren12(b *testing.B) {
	data := nativeScriptChildren12Fixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		children, consumed, err := parseNativeScriptChildren(data, 0)
		if err != nil || len(children) != 12 || consumed != len(data) {
			b.Fatalf("decode native script children: %v", err)
		}
	}
}

// Not t.Parallel: testing.AllocsPerRun measures process-wide allocation.
func TestNativeScriptChildren12Allocations(t *testing.T) {
	data := nativeScriptChildren12Fixture(t)
	allocs := testing.AllocsPerRun(100, func() {
		children, consumed, err := parseNativeScriptChildren(data, 0)
		if err != nil || len(children) != 12 || consumed != len(data) {
			t.Fatalf("decode native script children: %v", err)
		}
	})
	if allocs > 110 {
		t.Fatalf("native-script child decode allocated %.0f objects", allocs)
	}
}
