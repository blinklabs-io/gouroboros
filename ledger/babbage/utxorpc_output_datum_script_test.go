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

package babbage

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/stretchr/testify/require"
)

func TestBabbageTransactionOutputUtxorpcInlineDatumAndScriptRef(t *testing.T) {
	t.Parallel()
	addr, err := common.NewAddress(
		"addr_test1vqg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zygxrcya6",
	)
	require.NoError(t, err)
	addrBytes, err := addr.Bytes()
	require.NoError(t, err)
	// Indefinite-length list: the original CBOR must be the on-chain bytes,
	// which a re-encode of the parsed datum would not reproduce.
	datumCbor := []byte{0xd8, 0x79, 0x9f, 0x18, 0x2a, 0xff}
	plutusScript := []byte{0x01, 0x02, 0x03, 0x04}
	scriptRefInner, err := cbor.Encode(
		[]any{common.ScriptRefTypePlutusV3, plutusScript},
	)
	require.NoError(t, err)
	outputCbor, err := cbor.Encode(map[uint]any{
		0: addrBytes,
		1: uint64(2_000_000),
		2: []any{
			DatumOptionTypeData,
			cbor.Tag{Number: cbor.CborTagCbor, Content: datumCbor},
		},
		3: cbor.Tag{Number: cbor.CborTagCbor, Content: scriptRefInner},
	})
	require.NoError(t, err)

	var output BabbageTransactionOutput
	_, err = cbor.Decode(outputCbor, &output)
	require.NoError(t, err)

	txOutput, err := output.Utxorpc()
	require.NoError(t, err)
	require.NotNil(t, txOutput.Datum)
	require.Equal(t, output.DatumHash().Bytes(), txOutput.Datum.Hash)
	require.Equal(t, datumCbor, txOutput.Datum.OriginalCbor)
	constr := txOutput.Datum.GetPayload().GetConstr()
	require.NotNil(t, constr, "inline datum payload must be set")
	require.Equal(t, uint32(121), constr.GetTag())
	require.Len(t, constr.GetFields(), 1)
	require.Equal(
		t,
		int64(42),
		constr.GetFields()[0].GetBigInt().GetInt(),
	)
	require.NotNil(t, txOutput.Script, "reference script must be set")
	require.Equal(t, plutusScript, txOutput.Script.GetPlutusV3())
}

func TestBabbageTransactionOutputUtxorpcDatumHashOnly(t *testing.T) {
	t.Parallel()
	hash := common.NewBlake2b256([]byte{1, 2, 3, 4})
	output := BabbageTransactionOutput{
		OutputAmount: mary.MaryTransactionOutputValue{Amount: 1000},
		DatumOption:  &BabbageTransactionOutputDatumOption{hash: &hash},
	}
	txOutput, err := output.Utxorpc()
	require.NoError(t, err)
	require.Equal(t, hash.Bytes(), txOutput.Datum.Hash)
	require.Nil(t, txOutput.Datum.Payload)
	require.Nil(t, txOutput.Datum.OriginalCbor)
	require.Nil(t, txOutput.Script)
}

func TestBabbageTransactionOutputUtxorpcGuardScriptRefOmitted(t *testing.T) {
	t.Parallel()
	addr, err := common.NewAddress(
		"addr_test1vqg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zygxrcya6",
	)
	require.NoError(t, err)
	addrBytes, err := addr.Bytes()
	require.NoError(t, err)
	// A require-guard native script, [6, [0, keyhash]], has no UTxO RPC
	// variant; the output must still convert, without the script.
	guardScript := []any{6, []any{0, make([]byte, 28)}}
	scriptRefInner, err := cbor.Encode(
		[]any{common.ScriptRefTypeNativeScript, guardScript},
	)
	require.NoError(t, err)
	outputCbor, err := cbor.Encode(map[uint]any{
		0: addrBytes,
		1: uint64(2_000_000),
		3: cbor.Tag{Number: cbor.CborTagCbor, Content: scriptRefInner},
	})
	require.NoError(t, err)
	var output BabbageTransactionOutput
	_, err = cbor.Decode(outputCbor, &output)
	require.NoError(t, err)
	require.NotNil(t, output.ScriptRef())

	txOutput, err := output.Utxorpc()
	require.NoError(t, err)
	require.Nil(t, txOutput.Script)
}

func TestBabbageTransactionOutputUtxorpcPointerScriptRef(t *testing.T) {
	t.Parallel()
	plutusScript := common.PlutusV2Script{0x01, 0x02}
	output := BabbageTransactionOutput{
		OutputAmount: mary.MaryTransactionOutputValue{Amount: 1000},
		TxOutScriptRef: &common.ScriptRef{
			Type:   common.ScriptRefTypePlutusV2,
			Script: &plutusScript,
		},
	}
	txOutput, err := output.Utxorpc()
	require.NoError(t, err)
	require.Equal(t, []byte(plutusScript), txOutput.Script.GetPlutusV2())
}
