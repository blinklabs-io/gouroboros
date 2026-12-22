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
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
)

var decodedConwayTransaction *conway.ConwayTransaction

func BenchmarkConwayTransactionDecode(b *testing.B) {
	poolRegistration, err := hex.DecodeString(
		conwayPoolRegistrationExampleTxCborHex,
	)
	if err != nil {
		b.Fatal(err)
	}
	address := append([]byte{0x61}, make([]byte, 28)...)
	simple, err := cbor.Encode([]any{
		map[uint]any{
			0: []any{[]any{make([]byte, 32), uint64(0)}},
			1: []any{[]any{address, uint64(2_000_000)}},
			2: uint64(170_000),
		},
		map[uint]any{},
		true, nil,
	})
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"simple", simple},
		{"pool_registration", poolRegistration},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				decodedConwayTransaction, err = conway.NewConwayTransactionFromCbor(
					tc.data,
				)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
