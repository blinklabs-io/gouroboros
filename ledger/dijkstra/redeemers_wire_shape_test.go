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

package dijkstra

import (
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Redeemers refuse a purpose tag above the era's maximum, and a map head
// wider than 32 bits, on their own and not only inside a witness set.
func TestDijkstraRedeemersWireShape(t *testing.T) {
	t.Parallel()
	// {[tag, 0]: [0, [0, 0]]}
	for _, tc := range []struct {
		name  string
		wire  string
		valid bool
		err   string
	}{
		{"highest tag", "a18206008200820000", true, ""},
		{
			"tag above the maximum",
			"a18207008200820000",
			false,
			"unsupported redeemer tag 7",
		},
		{"32-bit map head", "ba000000018206008200820000", true, ""},
		{
			"64-bit map head",
			"bb00000000000000018206008200820000",
			false,
			"64-bit",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wire, err := hex.DecodeString(tc.wire)
			require.NoError(t, err)
			var redeemers DijkstraRedeemers
			_, err = cbor.Decode(wire, &redeemers)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.err)
		})
	}
}
