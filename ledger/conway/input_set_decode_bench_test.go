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

package conway_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
)

var (
	benchmarkConwayInputSet  conway.ConwayTransactionInputSet
	benchmarkShelleyInputSet shelley.ShelleyTransactionInputSet
	benchmarkGenericInputSet cbor.SetType[shelley.ShelleyTransactionInput]
)

func BenchmarkInputSetDecode(b *testing.B) {
	data, err := cbor.Encode([]any{
		[]any{make([]byte, 32), uint64(0)},
	})
	if err != nil {
		b.Fatal(err)
	}
	b.Run("conway", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := benchmarkConwayInputSet.UnmarshalCBOR(data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("shelley", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := benchmarkShelleyInputSet.UnmarshalCBOR(data); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("generic", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := benchmarkGenericInputSet.UnmarshalCBOR(data); err != nil {
				b.Fatal(err)
			}
		}
	})
}
