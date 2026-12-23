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

package ledger_test

import (
	"bytes"
	"fmt"
	"runtime"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/stretchr/testify/require"
)

func nullArray(count int) []byte {
	out := []byte{
		0x9a,
		byte(count >> 24),
		byte(count >> 16),
		byte(count >> 8),
		byte(count),
	}
	return append(out, bytes.Repeat([]byte{0xf6}, count)...)
}

// nullBlock builds a segwit-layout block whose header, transaction bodies,
// and witness sets are all CBOR null.
func nullBlock(header byte, bodies, witnesses []byte, tail ...byte) []byte {
	out := []byte{0x80 + byte(3+len(tail)), header}
	out = append(out, bodies...)
	out = append(out, witnesses...)
	return append(out, tail...)
}

func TestBlockDecodeRejectsNullComponents(t *testing.T) {
	t.Parallel()
	eras := []struct {
		name      string
		blockType uint
		tail      []byte
	}{
		{"shelley", ledger.BlockTypeShelley, []byte{0xa0}},
		{"allegra", ledger.BlockTypeAllegra, []byte{0xa0}},
		{"mary", ledger.BlockTypeMary, []byte{0xa0}},
		{"alonzo", ledger.BlockTypeAlonzo, []byte{0xa0, 0x80}},
		{"babbage", ledger.BlockTypeBabbage, []byte{0xa0, 0x80}},
		{"conway", ledger.BlockTypeConway, []byte{0xa0, 0x80}},
	}
	const nullCount = 4096
	cases := []struct {
		name      string
		header    byte
		bodies    []byte
		witnesses []byte
		wantErr   string
	}{
		{"null bodies", 0xf6, nullArray(nullCount), []byte{0x80}, "null"},
		{"undefined body", 0xf6, []byte{0x81, 0xf7}, []byte{0x80}, "null"},
		{"null witnesses", 0xf6, []byte{0x80}, nullArray(nullCount), "do not match"},
		{
			"null bodies and witnesses",
			0xf6,
			nullArray(nullCount),
			nullArray(nullCount),
			"null",
		},
	}
	for _, era := range eras {
		for _, tc := range cases {
			t.Run(era.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				data := nullBlock(
					tc.header,
					tc.bodies,
					tc.witnesses,
					era.tail...)
				_, err := ledger.NewBlockFromCbor(era.blockType, data)
				require.Error(t, err)
				require.ErrorContains(t, err, tc.wantErr)
			})
		}
	}
}

func repeatedArray(count int, member byte) []byte {
	out := []byte{
		0x9a,
		byte(count >> 24),
		byte(count >> 16),
		byte(count >> 8),
		byte(count),
	}
	return append(out, bytes.Repeat([]byte{member}, count)...)
}

// TestBlockDecodeBoundsAllocationForMalformedMembers asserts that one-byte
// members that are not valid transaction bodies or witness sets are rejected
// without sizing slices from the declared count.
func TestBlockDecodeBoundsAllocationForMalformedMembers(t *testing.T) {
	// Not t.Parallel: measures process-wide allocation (runtime.MemStats).
	eras := []struct {
		name      string
		blockType uint
		tail      []byte
	}{
		{"shelley", ledger.BlockTypeShelley, []byte{0xa0}},
		{"allegra", ledger.BlockTypeAllegra, []byte{0xa0}},
		{"mary", ledger.BlockTypeMary, []byte{0xa0}},
		{"alonzo", ledger.BlockTypeAlonzo, []byte{0xa0, 0x80}},
		{"babbage", ledger.BlockTypeBabbage, []byte{0xa0, 0x80}},
		{"conway", ledger.BlockTypeConway, []byte{0xa0, 0x80}},
	}
	const count = 100000
	const maxAlloc = 8 << 20
	for _, era := range eras {
		for _, member := range []byte{0x00, 0x80, 0xa0} {
			cases := map[string][2][]byte{
				"bodies":    {repeatedArray(count, member), {0x80}},
				"witnesses": {{0x80}, repeatedArray(count, member)},
				"both": {
					repeatedArray(count, member),
					repeatedArray(count, member),
				},
			}
			for name, arrays := range cases {
				for _, header := range []byte{0xf6, 0xa0} {
					t.Run(
						fmt.Sprintf("%s/%s/%02x/header%02x", era.name, name, member, header),
						func(t *testing.T) {
							// A null header is accepted at decode, so the arrays
							// are reached; a map header must fail before them.
							data := nullBlock(
								header,
								arrays[0],
								arrays[1],
								era.tail...)
							var before, after runtime.MemStats
							runtime.GC()
							runtime.ReadMemStats(&before)
							_, err := ledger.NewBlockFromCbor(era.blockType, data)
							runtime.ReadMemStats(&after)
							require.Error(t, err)
							require.Less(
								t,
								after.TotalAlloc-before.TotalAlloc,
								uint64(maxAlloc),
								"decoding %d bytes allocated too much",
								len(data),
							)
						},
					)
				}
			}
		}
	}
}
