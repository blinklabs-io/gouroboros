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

package common_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func BenchmarkBlockBodyChecks(b *testing.B) {
	for _, tc := range []struct{ name, hex string }{
		{"Babbage", testdata.BabbageBlockHex},
		{"Conway", testdata.ConwayBlockHex},
	} {
		data := testdata.MustDecodeHex(tc.hex)
		parts := []cbor.RawMessage{}
		if _, err := cbor.Decode(data, &parts); err != nil {
			b.Fatal(err)
		}
		if len(parts) < 5 {
			b.Fatalf("%s block has %d parts, want at least 5", tc.name, len(parts))
		}
		var hashes []byte
		for _, part := range parts[1:5] {
			hashes = append(hashes, common.Blake2b256Hash(part).Bytes()...)
		}
		expected := common.Blake2b256Hash(hashes)
		b.Run(tc.name+"/hash", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := common.ValidateBlockBodyHash(
					data, expected, tc.name, 5,
				); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(tc.name+"/size", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := common.BlockBodySizeFromCbor(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
