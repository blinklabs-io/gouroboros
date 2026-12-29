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

package leiosnotify

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// Not t.Parallel: the allocation bound reads process-wide allocation counters.
func TestBlockAnnouncementRejectsNonBytesBeforeDecode(t *testing.T) {
	// Tag 24 around a definite array of 60000 (0xea60) nulls, under the
	// announcement size limit.
	wire := []byte{0x82, 0x04, 0x82, 0x06, 0xd8, 0x18, 0x99, 0xea, 0x60}
	wire = append(wire, bytes.Repeat([]byte{0xf6}, 60000)...)
	const runs = 20
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		var m MsgBlockAnnouncement
		_ = m.UnmarshalCBOR(wire)
	}
	runtime.ReadMemStats(&after)
	perOp := (after.TotalAlloc - before.TotalAlloc) / runs
	// A generic decode of the tag content costs about sixteen times the wire
	// size.
	require.LessOrEqual(t, perOp, uint64(2*len(wire)))
	var m MsgBlockAnnouncement
	require.ErrorContains(t, m.UnmarshalCBOR(wire), "byte string")
}
