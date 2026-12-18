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
	"bytes"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// TestDijkstraBodyFieldsV4KeyHashGuards proves a guards field (body key 14)
// written as a set of bare key hashes reaches the Plutus V4 txInfoGuards as
// PubKeyCredentials. The Haskell decoder (decodeGuards in
// eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/TxBody.hs) reads bare hashes
// as KeyHashObj, and transTxBodyGuards puts every guard into txInfoGuards.
func TestDijkstraBodyFieldsV4KeyHashGuards(t *testing.T) {
	hashA := common.NewBlake2b224(bytes.Repeat([]byte{0x04}, 28))
	hashB := common.NewBlake2b224(bytes.Repeat([]byte{0x4f}, 28))
	wire, err := cbor.Encode(
		cbor.NewSetType([]common.Blake2b224{hashA, hashB}, true),
	)
	require.NoError(t, err)
	var guardSet DijkstraGuards
	require.NoError(t, guardSet.UnmarshalCBOR(wire))
	require.Len(t, guardSet.KeyHashes, 2)

	bodies := map[string]common.TransactionBody{
		"transaction body":     &DijkstraTransactionBody{TxGuards: &guardSet},
		"sub-transaction body": &DijkstraSubTransactionBody{TxGuards: &guardSet},
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			_, _, guards, _, err := dijkstraBodyFieldsV4(body)
			require.NoError(t, err)
			list := requireDijkstraV4List(t, guards, 2)
			for idx, hash := range []common.Blake2b224{hashA, hashB} {
				cred := common.Credential{
					CredType:   common.CredentialTypeAddrKeyHash,
					Credential: hash,
				}
				want := cred.ToPlutusData()
				require.Equal(t, want, list.Items()[idx])
			}
		})
	}
}
