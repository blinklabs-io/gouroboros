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

package cbor

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

// maxNestedErrorLen bounds an error built from deeply nested input. A wrap
// at every recursion level would grow the message with the nesting depth.
const maxNestedErrorLen = 1024

func TestValueUnmarshalNestedErrorIsBounded(t *testing.T) {
	const depth = 16000
	// Nested single-item arrays around a map with a duplicate key.
	data := append(
		bytes.Repeat([]byte{0x81}, depth),
		0xa2, 0x01, 0x01, 0x01, 0x02,
	)
	var v Value
	err := v.UnmarshalCBOR(data)
	require.Error(t, err)
	require.Less(t, len(err.Error()), maxNestedErrorLen)
}

func TestConstructorMarshalJSONNestedErrorIsBounded(t *testing.T) {
	const depth = 4000
	// Nested constructor 0 values around a float, which has no AST JSON form.
	data := append(
		bytes.Repeat([]byte{0xd8, 0x79, 0x81}, depth),
		0xf9, 0x3c, 0x00,
	)
	var cd ConstructorDecoder
	_, err := Decode(data, &cd)
	require.NoError(t, err)
	_, err = cd.MarshalJSON()
	require.Error(t, err)
	require.Less(t, len(err.Error()), maxNestedErrorLen)
}
