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
	"encoding/json"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExUnitsDecodeRejectsNegativeValues(t *testing.T) {
	t.Parallel()
	for _, value := range [][2]int64{{-1, 0}, {0, -1}} {
		encoded, err := cbor.Encode(value)
		require.NoError(t, err)
		var decoded ExUnits
		_, err = cbor.Decode(encoded, &decoded)
		require.Error(t, err)
	}
}

// A uint64 destination reads null and undefined as zero, which the
// reference refuses for an execution unit.
func TestExUnitsDecodeRejectsSimpleValues(t *testing.T) {
	t.Parallel()
	for _, wire := range [][]byte{
		{0x82, 0xf6, 0x00},
		{0x82, 0x00, 0xf6},
		{0x82, 0xf7, 0x00},
		{0x82, 0x00, 0xf7},
	} {
		var decoded ExUnits
		_, err := cbor.Decode(wire, &decoded)
		require.Error(t, err, "%x", wire)
	}
}

func TestExUnitsDecodePreservesZero(t *testing.T) {
	t.Parallel()
	encoded, err := cbor.Encode([2]uint64{0, 0})
	require.NoError(t, err)
	var decoded ExUnits
	_, err = cbor.Decode(encoded, &decoded)
	require.NoError(t, err)
	require.Equal(t, ExUnits{}, decoded)
}

func TestRedeemerTagMarshalJSON(t *testing.T) {
	tests := []struct {
		tag      RedeemerTag
		expected string
	}{
		{RedeemerTagSpend, `"spend"`},
		{RedeemerTagMint, `"mint"`},
		{RedeemerTagCert, `"cert"`},
		{RedeemerTagReward, `"reward"`},
		{RedeemerTagVoting, `"voting"`},
		{RedeemerTagProposing, `"proposing"`},
		{RedeemerTagGuarding, `"guarding"`},
	}
	for _, tc := range tests {
		data, err := json.Marshal(tc.tag)
		require.NoError(t, err)
		assert.Equal(t, tc.expected, string(data))
	}
}

func TestRedeemerTagUnmarshalJSON(t *testing.T) {
	tests := []struct {
		input    string
		expected RedeemerTag
	}{
		{`"spend"`, RedeemerTagSpend},
		{`"mint"`, RedeemerTagMint},
		{`"cert"`, RedeemerTagCert},
		{`"reward"`, RedeemerTagReward},
		{`"voting"`, RedeemerTagVoting},
		{`"proposing"`, RedeemerTagProposing},
		{`"guarding"`, RedeemerTagGuarding},
		{`"observe"`, RedeemerTagObserve},
	}
	for _, tc := range tests {
		var tag RedeemerTag
		err := json.Unmarshal([]byte(tc.input), &tag)
		require.NoError(t, err)
		assert.Equal(t, tc.expected, tag)
	}
}

func TestRedeemerTagMarshalJSONUnknown(t *testing.T) {
	tag := RedeemerTag(99)
	_, err := json.Marshal(tag)
	assert.Error(t, err)
}

func TestRedeemerTagUnmarshalJSONUnknown(t *testing.T) {
	var tag RedeemerTag
	err := json.Unmarshal([]byte(`"unknown"`), &tag)
	assert.Error(t, err)
}

func TestRedeemerTagRoundTrip(t *testing.T) {
	for tag := RedeemerTagSpend; tag <= RedeemerTagGuarding; tag++ {
		data, err := json.Marshal(tag)
		require.NoError(t, err)

		var decoded RedeemerTag
		err = json.Unmarshal(data, &decoded)
		require.NoError(t, err)
		assert.Equal(t, tag, decoded)
	}
}

func TestExUnitsMarshalJSON(t *testing.T) {
	eu := ExUnits{Memory: 1000, Steps: 2000}
	data, err := json.Marshal(eu)
	require.NoError(t, err)
	assert.JSONEq(t, `{"memory":1000,"steps":2000}`, string(data))
}

func TestExUnitsRoundTrip(t *testing.T) {
	eu := ExUnits{Memory: 500000, Steps: 1000000}
	data, err := json.Marshal(eu)
	require.NoError(t, err)

	var decoded ExUnits
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, eu.Memory, decoded.Memory)
	assert.Equal(t, eu.Steps, decoded.Steps)
}

func TestRedeemerKeyMarshalJSON(t *testing.T) {
	key := RedeemerKey{Tag: RedeemerTagSpend, Index: 0}
	data, err := json.Marshal(key)
	require.NoError(t, err)
	assert.JSONEq(t, `{"tag":"spend","index":0}`, string(data))
}

func TestRedeemerKeyRoundTrip(t *testing.T) {
	key := RedeemerKey{Tag: RedeemerTagMint, Index: 5}
	data, err := json.Marshal(key)
	require.NoError(t, err)

	var decoded RedeemerKey
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, key.Tag, decoded.Tag)
	assert.Equal(t, key.Index, decoded.Index)
}

func TestRedeemerKeyUnmarshalCBORRejectsExtraFields(t *testing.T) {
	encoded, err := cbor.Encode([]any{RedeemerTagSpend, uint32(0), uint8(1)})
	require.NoError(t, err)
	var decoded RedeemerKey
	require.Error(t, decoded.UnmarshalCBOR(encoded))
}

func TestRedeemerKeyUnmarshalCBORDefiniteArray(t *testing.T) {
	encoded, err := cbor.Encode([]any{RedeemerTagSpend, uint32(0)})
	require.NoError(t, err)
	var decoded RedeemerKey
	require.NoError(t, decoded.UnmarshalCBOR(encoded))
	assert.Equal(t, RedeemerTagSpend, decoded.Tag)
	assert.Zero(t, decoded.Index)
}

func TestRedeemerKeyUnmarshalCBORAcceptsIndefiniteArray(t *testing.T) {
	encoded, err := cbor.Encode([]any{RedeemerTagSpend, uint32(0)})
	require.NoError(t, err)
	var decoded RedeemerKey
	require.NoError(t, decoded.UnmarshalCBOR(indefiniteArray(t, encoded)))
	require.Equal(t, RedeemerTagSpend, decoded.Tag)
	require.Zero(t, decoded.Index)
}

func TestRedeemerValueMarshalJSON(t *testing.T) {
	val := RedeemerValue{
		ExUnits: ExUnits{Memory: 100, Steps: 200},
	}
	data, err := json.Marshal(val)
	require.NoError(t, err)

	var parsed map[string]json.RawMessage
	err = json.Unmarshal(data, &parsed)
	require.NoError(t, err)
	assert.Contains(t, parsed, "data")
	assert.Contains(t, parsed, "exUnits")
}

func TestRedeemerValueUnmarshalCBORRejectsExtraFields(t *testing.T) {
	encoded, err := cbor.Encode(
		[]any{cbor.RawMessage{0x00}, [2]uint64{0, 0}, uint8(1)},
	)
	require.NoError(t, err)
	var decoded RedeemerValue
	require.Error(t, decoded.UnmarshalCBOR(encoded))
}

func TestRedeemerValueUnmarshalCBORDefiniteArray(t *testing.T) {
	var decoded RedeemerValue
	require.NoError(
		t,
		decoded.UnmarshalCBOR([]byte{0x82, 0x00, 0x82, 0x01, 0x02}),
	)
	assert.Equal(t, int64(1), decoded.ExUnits.Memory)
	assert.Equal(t, int64(2), decoded.ExUnits.Steps)
}

func TestRedeemerValueUnmarshalCBORRejectsIndefiniteArrays(t *testing.T) {
	var decoded RedeemerValue
	require.Error(t, decoded.UnmarshalCBOR(
		[]byte{0x9f, 0x00, 0x82, 0x01, 0x02, 0xff},
	))

	var indefiniteExUnits RedeemerValue
	require.Error(t, indefiniteExUnits.UnmarshalCBOR([]byte{
		0x82, 0x00, 0x9f, 0x01, 0x02, 0xff,
	}))
}
