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
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// The n of script_n_of_k is an integer. An integer destination reads null and
// undefined as zero, so the decoder must refuse them itself.
func TestNativeScriptNofKThresholdMustBeInteger(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		wire  string
		valid bool
	}{
		{"zero", "83" + "03" + "00" + "80", true},
		{"negative", "83" + "03" + "20" + "80", true},
		{"null", "83" + "03" + "f6" + "80", false},
		{"undefined", "83" + "03" + "f7" + "80", false},
		{"byte string", "83" + "03" + "40" + "80", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wire, err := hex.DecodeString(tc.wire)
			require.NoError(t, err)
			var script common.NativeScript
			err = script.UnmarshalCBOR(wire)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}
