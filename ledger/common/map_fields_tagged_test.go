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

package common

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateMapFieldsSelfDescribedValues(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		input    string
		required []uint
		wantErr  string
	}{
		"tagged null required field": {
			input:    "a101d9d9f7f6",
			required: []uint{1},
			wantErr:  "required CBOR map field 1 must not be null",
		},
		"tagged undefined required field": {
			input:    "a101d9d9f7f7",
			required: []uint{1},
			wantErr:  "required CBOR map field 1 must not be undefined",
		},
		"tagged empty collection": {
			input:   "a102d9d9f780",
			wantErr: "CBOR map field 2 must not be empty",
		},
		"tagged non-empty collection": {
			input: "a102d9d9f78100",
		},
		"4-byte tagged null required field": {
			input:    "a101da0000d9f7f6",
			required: []uint{1},
			wantErr:  "required CBOR map field 1 must not be null",
		},
		"8-byte tagged null required field": {
			input:    "a101db000000000000d9f7f6",
			required: []uint{1},
			wantErr:  "required CBOR map field 1 must not be null",
		},
		"mixed-width tagged undefined required field": {
			input:    "a101da0000d9f7db000000000000d9f7d9d9f7f7",
			required: []uint{1},
			wantErr:  "required CBOR map field 1 must not be undefined",
		},
		"4-byte tagged empty collection": {
			input:   "a102da0000d9f780",
			wantErr: "CBOR map field 2 must not be empty",
		},
		"8-byte tagged non-empty collection": {
			input: "a102db000000000000d9f78100",
		},
		"4-byte tagged zero positive field": {
			input:   "a103da0000d9f700",
			wantErr: "CBOR map field 3 must be positive",
		},
		"tagged zero positive field": {
			input:   "a103d9d9f700",
			wantErr: "CBOR map field 3 must be positive",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := hex.DecodeString(tc.input)
			require.NoError(t, err)
			err = ValidateMapFields(data, tc.required, []uint{2}, nil, 3)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tc.wantErr)
		})
	}
}
