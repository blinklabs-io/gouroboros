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

package cborwalk

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArrayElement(t *testing.T) {
	t.Parallel()
	got, err := ArrayElement([]byte{0x83, 0x01, 0x82, 0x01, 0x02, 0x03}, 1)
	require.NoError(t, err)
	require.Equal(t, []byte{0x82, 0x01, 0x02, 0x03}, got)
	got, err = ArrayElement([]byte{0x9f, 0x01, 0x02, 0xff}, 1)
	require.NoError(t, err)
	require.Equal(t, []byte{0x02, 0xff}, got)
	for name, data := range map[string][]byte{
		"not array":        {0x01},
		"definite missing": {0x81, 0x01},
		"indef missing":    {0x9f, 0x01, 0xff},
		"truncated":        {0x82, 0x82, 0x01},
		"empty":            nil,
	} {
		_, err := ArrayElement(data, 1)
		require.Error(t, err, name)
	}
}

func TestRequireTaggedByteString(t *testing.T) {
	t.Parallel()
	require.NoError(t, RequireTaggedByteString([]byte{0xd8, 0x18, 0x41, 0x01}))
	require.NoError(t, RequireTaggedByteString([]byte{0xd8, 0x18, 0x5f, 0xff}))
	for name, data := range map[string][]byte{
		"untagged":   {0x41, 0x01},
		"array":      {0xd8, 0x18, 0x80},
		"nested tag": {0xd8, 0x18, 0xd8, 0x18, 0x41, 0x01},
		"text":       {0xd8, 0x18, 0x61, 0x61},
		"no content": {0xd8, 0x18},
		"empty":      nil,
		"bad header": {0xd8},
	} {
		require.Error(t, RequireTaggedByteString(data), name)
	}
}

func TestArrayElementSkipsLeadingTags(t *testing.T) {
	t.Parallel()
	// Tag 100 and tag 55799 before the array head are skipped, as the CBOR
	// decoder skips them.
	got, err := ArrayElement(
		[]byte{0xd8, 0x64, 0xd9, 0xd9, 0xf7, 0x82, 0x01, 0x02},
		1,
	)
	require.NoError(t, err)
	require.Equal(t, []byte{0x02}, got)
	// A tag with nothing after it is not an array.
	_, err = ArrayElement([]byte{0xd8, 0x64}, 0)
	require.Error(t, err)
	// A tag around a non-array is still rejected.
	_, err = ArrayElement([]byte{0xd8, 0x64, 0x01}, 0)
	require.Error(t, err)
}

func TestRequireTaggedByteStringSkipsSelfDescribe(t *testing.T) {
	t.Parallel()
	selfDescribe := []byte{0xd9, 0xd9, 0xf7}
	valid := []byte{0xd8, 0x18, 0x41, 0x01}
	require.NoError(t, RequireTaggedByteString(append(selfDescribe, valid...)))
	require.NoError(t, RequireTaggedByteString(
		append(append(append([]byte{}, selfDescribe...), selfDescribe...), valid...),
	))
	for name, data := range map[string][]byte{
		"array content":      append(append([]byte{}, selfDescribe...), 0xd8, 0x18, 0x80),
		"only self-describe": selfDescribe,
		"untagged":           append(append([]byte{}, selfDescribe...), 0x41, 0x01),
		"other tag first":    append([]byte{0xd8, 0x64}, valid...),
	} {
		require.Error(t, RequireTaggedByteString(data), name)
	}
}
