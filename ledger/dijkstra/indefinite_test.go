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
	"os"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func TestDefiniteLengthForm(t *testing.T) {
	t.Parallel()
	var manyItems []byte
	manyItems = append(manyItems, 0x9f)
	for i := 0; i < 30; i++ {
		manyItems = append(manyItems, byte(i%20))
	}
	manyItems = append(manyItems, 0xff)
	var manyWant []byte
	manyWant = append(manyWant, 0x98, 30)
	for i := 0; i < 30; i++ {
		manyWant = append(manyWant, byte(i%20))
	}
	cases := []struct {
		name string
		in   []byte
		want []byte
	}{
		{"definite unchanged", mustHex(t, "8201a0"), mustHex(t, "8201a0")},
		{"indefinite array", mustHex(t, "9f0102ff"), mustHex(t, "820102")},
		{"empty indefinite array", mustHex(t, "9fff"), mustHex(t, "80")},
		{"indefinite map", mustHex(t, "bf0102ff"), mustHex(t, "a10102")},
		{
			"indefinite byte string stays",
			mustHex(t, "5f4201024103ff"),
			mustHex(t, "5f4201024103ff"),
		},
		{
			"indefinite text string stays",
			mustHex(t, "7f61616162ff"),
			mustHex(t, "7f61616162ff"),
		},
		{
			"container around an indefinite string",
			mustHex(t, "9f5f4101ff7f6161ffff"),
			mustHex(t, "825f4101ff7f6161ff"),
		},
		{
			"nested",
			mustHex(t, "9f9f4101ffbfffff"),
			mustHex(t, "82814101a0"),
		},
		{
			"tag content",
			mustHex(t, "d8189f01ff"),
			mustHex(t, "d8188101"),
		},
		{
			"array of 30 needs a wider header",
			manyItems,
			manyWant,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := definiteLengthForm(tc.in)
			require.NoError(t, err)
			assert.Equal(
				t,
				hex.EncodeToString(tc.want),
				hex.EncodeToString(got),
			)
		})
	}
}

// indefinitize rewrites every definite-length array and map in raw as an
// indefinite-length item. Strings are copied as written.
func indefinitize(t *testing.T, raw []byte) []byte {
	t.Helper()
	out, end := indefinitizeItem(t, raw, 0)
	require.Equal(t, len(raw), end)
	return out
}

func indefinitizeItem(t *testing.T, raw []byte, off int) ([]byte, int) {
	t.Helper()
	major, info, arg, headLen, err := readCBORHead(raw, off)
	require.NoError(t, err)
	if info == 31 {
		end, err := skipCBORItem(raw, off)
		require.NoError(t, err)
		return raw[off:end], end
	}
	pos := off + headLen
	switch major {
	case 2, 3:
		end, err := skipCBORItem(raw, off)
		require.NoError(t, err)
		return raw[off:end], end
	case 4, 5:
		items := int(arg)
		if major == 5 {
			items *= 2
		}
		out := []byte{major<<5 | 31}
		for range items {
			var item []byte
			item, pos = indefinitizeItem(t, raw, pos)
			out = append(out, item...)
		}
		return append(out, 0xff), pos
	case 6:
		item, end := indefinitizeItem(t, raw, pos)
		return append(append([]byte{}, raw[off:pos]...), item...), end
	default:
		return raw[off:pos], pos
	}
}

func TestIndefinitizeRoundTrip(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"testdata/cardano_ledger_dijkstra_current_tx.hex",
		"testdata/cardano_ledger_dijkstra_w30_tx.hex",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Fixtures may already hold indefinite items, so start from
			// their definite form.
			definite, err := definiteLengthForm(readHexFixture(t, name))
			require.NoError(t, err)
			indefinite := indefinitize(t, definite)
			require.NotEqual(t, definite, indefinite)
			got, err := definiteLengthForm(indefinite)
			require.NoError(t, err)
			assert.Equal(
				t,
				hex.EncodeToString(definite),
				hex.EncodeToString(got),
			)
		})
	}
}

func readHexFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	raw, err := hex.DecodeString(strings.Join(strings.Fields(string(data)), ""))
	require.NoError(t, err)
	return raw
}

func TestDefiniteLengthFormKeepsOpaqueItems(t *testing.T) {
	t.Parallel()
	// {1: (_ 1), 2: (_ 2), (_ 3): (_ 4)}
	in := mustHex(t, "bf019f01ff029f02ff9f03ff9f04ffff")
	got, err := definiteLengthForm(in, []int{1}, []int{anyPathElement, 0})
	require.NoError(t, err)
	// Only the value at key 1 stays as written; the array key is a key,
	// never opaque, and its value matches no path.
	assert.Equal(t, "a3019f01ff028102"+"8103"+"8104", hex.EncodeToString(got))

	got, err = definiteLengthForm(in)
	require.NoError(t, err)
	assert.Equal(t, "a301810102810281038104", hex.EncodeToString(got))
}

func TestDefiniteLengthFormLeavesDefiniteInputUntouched(t *testing.T) {
	t.Parallel()
	in := mustHex(t, "a1008142aabb")
	got, err := definiteLengthForm(in)
	require.NoError(t, err)
	require.Len(t, got, len(in))
	assert.Same(t, &in[0], &got[0])
}

func TestDefiniteLengthFormRejectsMalformedIndefiniteInput(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]string{
		"unterminated array":  "9f01",
		"unterminated string": "9f5f4101",
		"unterminated chunks": "9f5f4201ffff",
		"truncated chunk":     "9f5f43ff",
		"break outside item":  "9fffff",
		"odd map items":       "bf01ff",
		"trailing data":       "9f01ff00",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := definiteLengthForm(mustHex(t, in))
			require.Error(t, err)
		})
	}
}

func TestSkipCBORItem(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in   string
		want int
	}{
		"integer":             {"1818", 2},
		"definite array":      {"820102", 3},
		"indefinite array":    {"9f01ff", 3},
		"tagged map":          {"d90102a10102", 6},
		"nested indefinite":   {"9f9fbf01ffff5f4101ffff", 11},
		"definite string":     {"43aabbcc", 4},
		"empty indefinite":    {"9fff", 2},
		"stops after first":   {"0102", 1},
		"map of indefinites":  {"a15f4101ff7f6161ff", 9},
		"tag of indefinite":   {"c25f4101ff", 5},
		"tag of tag of break": {"c1c29fff", 4},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			end, err := skipCBORItem(mustHex(t, tc.in), 0)
			require.NoError(t, err)
			assert.Equal(t, tc.want, end)
		})
	}
	for name, in := range map[string]string{
		"truncated array": "8201",
		"truncated head":  "19ff",
		"stray break":     "ff",
		"huge count":      "9bffffffffffffffff",
		// Doubling 2^63 pairs wraps to zero items.
		"huge map count": "bb8000000000000000",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := skipCBORItem(mustHex(t, in), 0)
			require.Error(t, err)
		})
	}
}

func TestHasIndefiniteContainer(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in   string
		want bool
	}{
		"definite":                    {"8201a0", false},
		"indefinite array":            {"9f01ff", true},
		"indefinite map":              {"bf0102ff", true},
		"nested":                      {"8281a1019f01ff", true},
		"inside a tag":                {"d8189f01ff", true},
		"indefinite string only":      {"5f4101ff", false},
		"bytes that look like a head": {"439f01ff", false},
		"text that looks like a head": {"62bf00", false},
		"empty":                       {"", false},
		"truncated head":              {"1a0000", false},
		"truncated string":            {"5820aa", false},
		"reserved additional info":    {"1c", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, hasIndefiniteContainer(mustHex(t, tc.in)))
		})
	}
}

// A standalone value decoded by a shared type, which accepts only definite
// lengths, decodes once its containers are normalized, and still refuses an
// indefinite string.
func TestDefiniteLengthContainersForSharedTypes(t *testing.T) {
	t.Parallel()
	// [(_ h'00'*32), 0]: a governance action id with an indefinite array.
	id := "9f5820" + strings.Repeat("00", 32) + "00ff"
	var decoded common.GovActionId
	_, err := cbor.Decode(mustHex(t, id), &decoded)
	require.Error(t, err)

	normalized, err := DefiniteLengthContainers(mustHex(t, id))
	require.NoError(t, err)
	_, err = cbor.Decode(normalized, &decoded)
	require.NoError(t, err)
	assert.Equal(t, uint32(0), decoded.GovActionIdx)

	// The same id with an indefinite transaction id string stays refused.
	chunk := "5820" + strings.Repeat("00", 32)
	withString := "825f" + chunk + "ff00"
	normalized, err = DefiniteLengthContainers(mustHex(t, withString))
	require.NoError(t, err)
	_, err = cbor.Decode(normalized, &decoded)
	require.Error(t, err)
}
