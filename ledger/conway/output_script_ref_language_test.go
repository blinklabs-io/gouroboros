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
	"fmt"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

func TestConwayOutputScriptRefLanguage(t *testing.T) {
	t.Parallel()
	output := func(language int) string {
		return "a300" + tagTestAddress + "011a000f4240" +
			fmt.Sprintf("03d8184482%02x4101", language)
	}
	for _, tc := range []struct {
		name     string
		language int
		ok       bool
	}{
		{name: "plutus v3", language: 3, ok: true},
		{name: "plutus v4", language: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, txHex := range []string{
				tagTestTx(tagTestBody(
					tagTestInputs, "0181"+output(tc.language), tagTestFee,
				), "a0", "f5"),
				tagTestTx(tagTestBody(
					tagTestInputs, tagTestOutputs, tagTestFee,
					"10"+output(tc.language),
				), "a0", "f5"),
			} {
				err := decodeTagTestTx(t, txHex)
				if tc.ok {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
				}
			}
		})
	}
}

func TestConwayOutputRejectsRewardAddress(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		address string
		ok      bool
	}{
		{name: "enterprise", address: tagTestAddress, ok: true},
		{name: "reward key", address: tagTestReward},
		{
			name:    "reward script",
			address: "581df0" + strings.Repeat("22", 28),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			arrayOutput := "82" + tc.address + "1a000f4240"
			mapOutput := "a200" + tc.address + "011a000f4240"
			for _, txHex := range []string{
				tagTestTx(tagTestBody(
					tagTestInputs, "0181"+arrayOutput, tagTestFee,
				), "a0", "f5"),
				tagTestTx(tagTestBody(
					tagTestInputs, "0181"+mapOutput, tagTestFee,
				), "a0", "f5"),
				tagTestTx(tagTestBody(
					tagTestInputs, tagTestOutputs, tagTestFee,
					"10"+arrayOutput,
				), "a0", "f5"),
				tagTestTx(tagTestBody(
					tagTestInputs, tagTestOutputs, tagTestFee,
					"10"+mapOutput,
				), "a0", "f5"),
			} {
				err := decodeTagTestTx(t, txHex)
				if tc.ok {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
				}
			}
		})
	}
}
