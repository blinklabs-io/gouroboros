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

package utxorpcv1_test

import (
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/utxorpcv1"
	"github.com/stretchr/testify/require"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

// externalTx has the shape of an external Transaction implementation: it
// embeds common.TransactionBodyBase and implements only the members of the
// legacy Transaction interface, including a Utxorpc override.
type externalTx struct {
	common.TransactionBodyBase
	utxorpcCalls *int
}

var externalTxMarker = []byte{0xde, 0xad}

func (externalTx) Type() int { return 0 }

func (externalTx) Hash() common.Blake2b256 { return common.Blake2b256{1} }

func (externalTx) LeiosHash() common.Blake2b256 { return common.Blake2b256{2} }

func (externalTx) Id() common.Blake2b256 { return common.Blake2b256{1} }

func (externalTx) Fee() *big.Int { return big.NewInt(7) }

func (externalTx) Metadata() common.TransactionMetadatum { return nil }

func (externalTx) AuxiliaryData() common.AuxiliaryData { return nil }

func (externalTx) IsValid() bool { return true }

func (externalTx) Consumed() []common.TransactionInput { return nil }

func (externalTx) Produced() []common.Utxo { return nil }

func (externalTx) Witnesses() common.TransactionWitnessSet { return nil }

func (externalTx) ProtocolParameterUpdates() (
	uint64,
	map[common.Blake2b224]common.ProtocolParameterUpdate,
) {
	return 0, nil
}

func (t externalTx) Utxorpc() (*v1alpha.Tx, error) {
	*t.utxorpcCalls++
	return &v1alpha.Tx{Hash: externalTxMarker}, nil
}

func TestExternalTransactionEmbeddingBodyBase(t *testing.T) {
	t.Parallel()
	newTx := func() (common.Transaction, *int) {
		calls := new(int)
		return &externalTx{utxorpcCalls: calls}, calls
	}

	t.Run("v1alpha uses the Utxorpc override", func(t *testing.T) {
		t.Parallel()
		tx, calls := newTx()
		got, err := common.ConvertTransactionToUtxorpcV1Alpha(tx)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Equal(t, externalTxMarker, got.GetHash())
		require.Equal(t, 1, *calls)
	})
	t.Run("v1 builds with the generic builder", func(t *testing.T) {
		t.Parallel()
		tx, _ := newTx()
		got, err := common.ConvertTransactionToUtxorpcV1(tx)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Equal(t, int64(7), got.GetFee().GetInt())
		require.Equal(t, common.Blake2b256{1}.Bytes(), got.GetCommon().GetHash())
	})
	t.Run("v1beta builds with the generic builder", func(t *testing.T) {
		t.Parallel()
		tx, _ := newTx()
		got, err := common.ConvertTransactionToUtxorpcV1Beta(tx)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Equal(t, int64(7), got.GetFee().GetInt())
	})
	t.Run("TransactionToUtxorpc builds the message", func(t *testing.T) {
		t.Parallel()
		tx, _ := newTx()
		got, err := utxorpcv1.TransactionToUtxorpc(tx)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Equal(t, int64(7), got.GetFee().GetInt())
	})
}
