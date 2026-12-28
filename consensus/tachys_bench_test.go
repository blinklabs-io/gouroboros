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

import (
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

var tachysBenchmarkLeader common.PoolKeyHash

func tachysBenchmarkSelector(b *testing.B, count int) *TachysLeaderSelector {
	b.Helper()
	pools := make([]TachysPool, count)
	for i := range pools {
		binary.BigEndian.PutUint64(pools[i].ID[20:], uint64(i+1))
		pools[i].Stake = 1000
	}
	selector, err := NewTachysLeaderSelector(pools, uint64(count)*1000)
	if err != nil {
		b.Fatal(err)
	}
	return selector
}

func BenchmarkTachysLeaderForSample(b *testing.B) {
	for _, count := range []int{3, 100, 1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			selector := tachysBenchmarkSelector(b, count)
			var nonce [32]byte
			var samples [256][32]byte
			for i := range samples {
				var err error
				samples[i], err = TachysSample(nonce[:], uint64(i))
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			var leader common.PoolKeyHash
			for i := range b.N {
				var err error
				leader, err = selector.LeaderForSample(
					samples[i%len(samples)][:],
				)
				if err != nil {
					b.Fatal(err)
				}
			}
			tachysBenchmarkLeader = leader
		})
	}
}

func BenchmarkTachysLeader(b *testing.B) {
	for _, count := range []int{3, 100, 1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			selector := tachysBenchmarkSelector(b, count)
			var nonce [32]byte
			b.ReportAllocs()
			b.ResetTimer()
			var leader common.PoolKeyHash
			for i := range b.N {
				var err error
				leader, err = selector.Leader(nonce[:], uint64(i))
				if err != nil {
					b.Fatal(err)
				}
			}
			tachysBenchmarkLeader = leader
		})
	}
}
