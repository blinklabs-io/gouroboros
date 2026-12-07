// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package babbage_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/stretchr/testify/require"
)

// costModelItems encodes 0..n-1 as CBOR integers, without a list head.
func costModelItems(t *testing.T, n int) []byte {
	t.Helper()
	var ret []byte
	for i := range n {
		item, err := cbor.Encode(int64(i))
		require.NoError(t, err)
		ret = append(ret, item...)
	}
	return ret
}

func costModelValues(n int) []int64 {
	ret := make([]int64, n)
	for i := range ret {
		ret[i] = int64(i)
	}
	return ret
}

// expectedCostModelsCbor is the cardano-ledger encoding of
// {0: [0..331], 1: [0..22]}: lists longer than 23 items are indefinite-length,
// shorter ones definite, and the two-entry map is definite.
func expectedCostModelsCbor(t *testing.T) []byte {
	t.Helper()
	ret := []byte{0xa2, 0x00, 0x9f}
	ret = append(ret, costModelItems(t, 332)...)
	ret = append(ret, 0xff, 0x01, 0x97)
	return append(ret, costModelItems(t, 23)...)
}

func ledgerLengthCostModels() map[uint][]int64 {
	return map[uint][]int64{
		0: costModelValues(332),
		1: costModelValues(23),
	}
}

func TestBabbageProtocolParametersCostModelsUseLedgerListLengths(t *testing.T) {
	params := babbage.BabbageProtocolParameters{CostModels: ledgerLengthCostModels()}
	encoded, err := cbor.Encode(params)
	require.NoError(t, err)
	fields := []cbor.RawMessage{}
	_, err = cbor.Decode(encoded, &fields)
	require.NoError(t, err)
	require.Equal(t, expectedCostModelsCbor(t), []byte(fields[16]))

	var decoded map[uint][]int64
	_, err = cbor.Decode(fields[16], &decoded)
	require.NoError(t, err)
	require.Equal(t, params.CostModels, decoded)
}

func TestBabbageProtocolParameterUpdateCostModelsUseLedgerListLengths(t *testing.T) {
	update := babbage.BabbageProtocolParameterUpdate{CostModels: ledgerLengthCostModels()}
	encoded, err := cbor.Encode(update)
	require.NoError(t, err)
	var fields map[uint]cbor.RawMessage
	_, err = cbor.Decode(encoded, &fields)
	require.NoError(t, err)
	require.Equal(t, expectedCostModelsCbor(t), []byte(fields[18]))

	var decoded map[uint][]int64
	_, err = cbor.Decode(fields[18], &decoded)
	require.NoError(t, err)
	require.Equal(t, update.CostModels, decoded)
}

func TestBabbageProtocolParameterUpdateMarshalReturnsDecodedCbor(t *testing.T) {
	// {18: {0: [0..165]}} with a definite-length list, which the ledger
	// accepts on decode but would not write itself.
	raw := []byte{0xa1, 0x12, 0xa1, 0x00, 0x98, 0xa6}
	raw = append(raw, costModelItems(t, 166)...)
	var update babbage.BabbageProtocolParameterUpdate
	_, err := cbor.Decode(raw, &update)
	require.NoError(t, err)

	encoded, err := cbor.Encode(update)
	require.NoError(t, err)
	require.Equal(t, raw, encoded)
}
