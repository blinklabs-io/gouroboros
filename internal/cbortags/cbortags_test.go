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

package cbortags_test

import (
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/internal/cbortags"
	"github.com/stretchr/testify/require"
)

func TestRules(t *testing.T) {
	t.Parallel()
	set := cbortags.Set(cbortags.NoTags)
	fields := cbortags.Fields(map[uint64]cbortags.Rule{1: set})
	for _, tc := range []struct {
		name  string
		rule  cbortags.Rule
		input string
		ok    bool
	}{
		{"untagged values", cbortags.NoTags, "83014161a10102", true},
		{"nested tag", cbortags.NoTags, "8201c24101", false},
		{"tag in indefinite array", cbortags.NoTags, "9f01d9d9f701ff", false},
		{"tag in indefinite bytes", cbortags.NoTags, "5f4101ff", true},
		{"any keeps tags", cbortags.Any, "82d87980c24101", true},
		{"untagged refuses head tag", cbortags.Untagged, "d9d9f780", false},
		{"untagged ignores inner tag", cbortags.Untagged, "81c24101", true},
		{"set with tag", set, "d901028101", true},
		{"set without tag", set, "8101", true},
		{"set with other tag", set, "d901038101", false},
		{"set tag twice", set, "d90102d901028101", false},
		{"set member tag", set, "d9010281c101", false},
		{"rational with tag", cbortags.Rational, "d81e820102", true},
		{"rational without tag", cbortags.Rational, "820102", true},
		{"listed field", fields, "a201d90102800200", true},
		{"unlisted field", fields, "a202d9010280", false},
		{"tagged key", fields, "a1c10100", false},
		{"truncated", cbortags.NoTags, "8201", false},
		{"null", cbortags.Nullable(cbortags.Rational), "f6", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := hex.DecodeString(tc.input)
			require.NoError(t, err)
			err = cbortags.Check(tc.rule, data)
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
