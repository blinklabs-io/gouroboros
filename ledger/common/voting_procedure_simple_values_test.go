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
	"encoding/hex"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// The anchor of a voting procedure may be null, but never the CBOR undefined
// value, which the decoder would otherwise read as null.
func TestVotingProcedureSimpleValues(t *testing.T) {
	t.Parallel()
	anchor := "82" + "6968747470733a2f2f78" + "5820" + strings.Repeat("00", 32)
	cases := []struct {
		name  string
		wire  string
		valid bool
	}{
		{"null anchor", "8201f6", true},
		{"anchor", "8201" + anchor, true},
		{"undefined anchor", "8200f7", false},
		{"undefined vote", "82f7f6", false},
		{"null vote", "82f6f6", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wire, err := hex.DecodeString(tc.wire)
			require.NoError(t, err)
			var procedure common.VotingProcedure
			_, err = cbor.Decode(wire, &procedure)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}

// The voter type and the governance action index that key a vote are
// integers; null and undefined are not read as zero.
func TestVotingProcedureKeySimpleValues(t *testing.T) {
	t.Parallel()
	txId := "5820" + strings.Repeat("11", 32)
	keyHash := "581c" + strings.Repeat("22", 28)
	for _, tc := range []struct {
		name  string
		wire  string
		value any
		valid bool
	}{
		{"action id", "82" + txId + "00", new(common.GovActionId), true},
		{"action id null index", "82" + txId + "f6", new(common.GovActionId), false},
		{"action id undefined index", "82" + txId + "f7", new(common.GovActionId), false},
		{"voter", "8200" + keyHash, new(common.Voter), true},
		{"voter null type", "82f6" + keyHash, new(common.Voter), false},
		{"voter undefined type", "82f7" + keyHash, new(common.Voter), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wire, err := hex.DecodeString(tc.wire)
			require.NoError(t, err)
			_, err = cbor.Decode(wire, tc.value)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}
