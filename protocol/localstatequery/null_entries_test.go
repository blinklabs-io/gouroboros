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

package localstatequery

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

func TestGrowingArrayRejectsNullEntries(t *testing.T) {
	t.Parallel()
	for name, data := range map[string][]byte{
		"null":              {0x81, 0xf6},
		"undefined":         {0x81, 0xf7},
		"tagged null":       {0x81, 0xd8, 0x18, 0xf6},
		"after valid entry": {0x82, 0x00, 0xf6},
		"indefinite":        {0x9f, 0xf6, 0xff},
		"set tagged null":   {0xd9, 0x01, 0x02, 0x81, 0xf6},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out growingArray[uint64]
			_, err := cbor.Decode(data, &out)
			require.Error(t, err)
			require.ErrorContains(t, err, "null")
		})
	}
}

func TestGrowingArrayAcceptsNullArray(t *testing.T) {
	t.Parallel()
	var out growingArray[uint64]
	_, err := cbor.Decode([]byte{0xf6}, &out)
	require.NoError(t, err)
	require.Nil(t, out)
	_, err = cbor.Decode([]byte{0x82, 0x01, 0x02}, &out)
	require.NoError(t, err)
	require.Equal(t, growingArray[uint64]{1, 2}, out)
}

func TestGovProposalsRejectNullEntries(t *testing.T) {
	t.Parallel()
	var out struct {
		cbor.StructAsArray
		Proposals growingArray[GovActionState]
	}
	data := []byte{0x81, 0x82, 0xf6, 0xf7}
	_, err := cbor.Decode(data, &out)
	require.Error(t, err)
	require.ErrorContains(t, err, "null")
}
