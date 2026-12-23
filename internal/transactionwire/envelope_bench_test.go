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

package transactionwire

import "testing"

var benchmarkAlonzoFamilyEnvelope AlonzoFamilyEnvelope

func BenchmarkDecodeAlonzoFamilyEnvelope(b *testing.B) {
	for _, tc := range []struct {
		name string
		wire []byte
	}{
		{"three_components", []byte{0x83, 0xa0, 0xa0, 0xf6}},
		{"four_components", []byte{0x84, 0xa0, 0xa0, 0xf5, 0xf6}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var err error
				benchmarkAlonzoFamilyEnvelope, err = DecodeAlonzoFamilyEnvelope(
					tc.wire,
				)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
