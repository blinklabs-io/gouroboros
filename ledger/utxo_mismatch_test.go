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

package ledger

import (
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Encoders (cardano-ledger tag cardano-ledger-conway-1.24.0.2):
// Shelley/Rules/Utxo.hs:239-242 and Alonzo/Rules/Utxo.hs:661-694 encode
// MaxTxSizeUTxO, FeeTooSmallUTxO, ValueNotConservedUTxO,
// WrongNetworkInTxBody and TooManyCollateralInputs as
// `Sum Con tag !> To m` where m is a Mismatch, which
// BaseTypes.hs:861-866 encodes as the list [supplied, expected].
// Dijkstra/Rules/Utxo.hs:501-514 does the same. Older nodes and Conway
// (Conway/Rules/Utxo.hs:329-332, `ToGroup`) send the flat [tag, a, b] form.

// utxoPayloadWire wraps a bare UTXO failure payload in the era's
// ApplyTxError envelope, following the nesting used by the node.
func utxoPayloadWire(
	t *testing.T,
	era uint8,
	payload []any,
) []byte {
	t.Helper()
	var failure any
	switch era {
	case EraIdAlonzo:
		failure = []any{
			ApplyTxErrorUtxowFailure,
			[]any{
				AlonzoUtxowShelleyInAlonzo,
				[]any{ShelleyUtxowUtxoFailure, payload},
			},
		}
	case EraIdBabbage:
		failure = []any{
			ApplyTxErrorUtxowFailure,
			[]any{
				BabbageUtxowUtxoFailure,
				[]any{BabbageUtxoAlonzoInBabbage, payload},
			},
		}
	case EraIdConway:
		failure = []any{
			ConwayLedgerUtxowFailure,
			[]any{ConwayUtxowUtxoFailure, payload},
		}
	default:
		failure = []any{
			ApplyTxErrorUtxowFailure,
			[]any{ShelleyUtxowUtxoFailure, payload},
		}
	}
	wire, err := cbor.Encode([]any{[]any{era, []any{failure}}})
	require.NoError(t, err)
	return wire
}

// utxoLeaf returns the UTXO predicate failure leaf of a decoded error.
func utxoLeaf(err error) error {
	if err == nil {
		return nil
	}
	switch e := err.(type) {
	case *ShelleyTxValidationError:
		return utxoLeaf(&e.Err)
	case *ApplyTxError:
		if len(e.Failures) == 1 {
			return utxoLeaf(e.Failures[0])
		}
	case *UtxowFailure:
		return utxoLeaf(e.Err)
	case *ShelleyUtxowFailure:
		return utxoLeaf(e.Err)
	case *AlonzoUtxowFailure:
		return utxoLeaf(e.Err)
	case *BabbageUtxoFailure:
		return utxoLeaf(e.Err)
	case *UtxoFailure:
		return utxoLeaf(e.Err)
	}
	return err
}

func decodeUtxoLeaf(t *testing.T, era uint8, payload []any) error {
	t.Helper()
	decoded, err := NewTxSubmitErrorFromCbor(utxoPayloadWire(t, era, payload))
	require.NoError(t, err)
	return utxoLeaf(decoded)
}

var utxoMismatchEras = []struct {
	name string
	era  uint8
}{
	{"Shelley", EraIdShelley},
	{"Allegra", EraIdAllegra},
	{"Mary", EraIdMary},
	{"Alonzo", EraIdAlonzo},
	{"Babbage", EraIdBabbage},
}

func TestUtxoMismatchFeeTooSmall(t *testing.T) {
	t.Parallel()
	for _, era := range utxoMismatchEras {
		t.Run(era.name, func(t *testing.T) {
			t.Parallel()
			// Current nodes: [4, [supplied, expected]]
			leaf := decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureFeeTooSmallUtxo,
				[]any{uint64(150000), uint64(170000)},
			})
			fee, ok := leaf.(*FeeTooSmallUtxo)
			require.True(t, ok, "nested form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint8(UtxoFailureFeeTooSmallUtxo), fee.Type)
			assert.Equal(t, uint64(150000), fee.SuppliedFee)
			assert.Equal(t, uint64(170000), fee.MinimumFee)

			// Legacy nodes: [4, minimum, supplied]
			leaf = decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureFeeTooSmallUtxo,
				uint64(170000),
				uint64(150000),
			})
			fee, ok = leaf.(*FeeTooSmallUtxo)
			require.True(t, ok, "flat form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint64(150000), fee.SuppliedFee)
			assert.Equal(t, uint64(170000), fee.MinimumFee)
		})
	}
}

func TestUtxoMismatchMaxTxSize(t *testing.T) {
	t.Parallel()
	for _, era := range utxoMismatchEras {
		t.Run(era.name, func(t *testing.T) {
			t.Parallel()
			leaf := decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureMaxTxSizeUtxo,
				[]any{uint64(20000), uint64(16384)},
			})
			size, ok := leaf.(*MaxTxSizeUtxo)
			require.True(t, ok, "nested form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint8(UtxoFailureMaxTxSizeUtxo), size.Type)
			assert.Equal(t, 20000, size.ActualSize)
			assert.Equal(t, 16384, size.MaxSize)

			leaf = decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureMaxTxSizeUtxo,
				uint64(20000),
				uint64(16384),
			})
			size, ok = leaf.(*MaxTxSizeUtxo)
			require.True(t, ok, "flat form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, 20000, size.ActualSize)
			assert.Equal(t, 16384, size.MaxSize)
		})
	}
}

func TestUtxoMismatchValueNotConservedCoin(t *testing.T) {
	t.Parallel()
	for _, era := range utxoMismatchEras {
		t.Run(era.name, func(t *testing.T) {
			t.Parallel()
			leaf := decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureValueNotConservedUtxo,
				[]any{uint64(5000000), uint64(4000000)},
			})
			v, ok := leaf.(*ValueNotConservedUtxo)
			require.True(t, ok, "nested form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint8(UtxoFailureValueNotConservedUtxo), v.Type)
			assert.Equal(t, uint64(5000000), v.Consumed)
			assert.Equal(t, uint64(4000000), v.Produced)
			assert.Nil(t, v.ConsumedAssets)
			assert.Nil(t, v.ProducedAssets)

			leaf = decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureValueNotConservedUtxo,
				uint64(5000000),
				uint64(4000000),
			})
			v, ok = leaf.(*ValueNotConservedUtxo)
			require.True(t, ok, "flat form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint64(5000000), v.Consumed)
			assert.Equal(t, uint64(4000000), v.Produced)
		})
	}
}

// Mary..Babbage carry a full MaryValue (Mary/Value.hs:354-365): a bare
// coin, or [coin, multiasset] when assets are present.
func TestUtxoMismatchValueNotConservedMultiAsset(t *testing.T) {
	t.Parallel()
	policy := make([]byte, 28)
	policy[0] = 0xab
	name := []byte("tok")
	value := func(coin, qty uint64) []any {
		return []any{
			coin,
			map[cbor.ByteString]map[cbor.ByteString]uint64{
				cbor.NewByteString(policy): {cbor.NewByteString(name): qty},
			},
		}
	}
	for _, era := range utxoMismatchEras[2:] {
		t.Run(era.name, func(t *testing.T) {
			t.Parallel()
			check := func(t *testing.T, leaf error) {
				v, ok := leaf.(*ValueNotConservedUtxo)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint64(5000000), v.Consumed)
				assert.Equal(t, uint64(4000000), v.Produced)
				require.NotNil(t, v.ConsumedAssets)
				require.NotNil(t, v.ProducedAssets)
				pid := common.NewBlake2b224(policy)
				assert.Equal(
					t, big.NewInt(7), v.ConsumedAssets.Asset(pid, name),
				)
				assert.Equal(
					t, big.NewInt(3), v.ProducedAssets.Asset(pid, name),
				)
			}
			check(t, decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureValueNotConservedUtxo,
				[]any{value(5000000, 7), value(4000000, 3)},
			}))
			check(t, decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureValueNotConservedUtxo,
				value(5000000, 7),
				value(4000000, 3),
			}))
		})
	}
}

// Conway keeps the flat form; its field order is not remapped.
func TestUtxoMismatchConwayUnchanged(t *testing.T) {
	t.Parallel()
	leaf := decodeUtxoLeaf(t, EraIdConway, []any{
		ConwayUtxoFeeTooSmallUTxO, uint64(10), uint64(20),
	})
	fee, ok := leaf.(*FeeTooSmallUtxo)
	require.True(t, ok, "decoded as %T: %v", leaf, leaf)
	assert.Equal(t, uint64(10), fee.MinimumFee)
	assert.Equal(t, uint64(20), fee.SuppliedFee)

	// The nested form is not a Conway encoding and must not be typed.
	decoded, err := NewTxSubmitErrorFromCbor(utxoPayloadWire(
		t, EraIdConway, []any{
			ConwayUtxoFeeTooSmallUTxO, []any{uint64(10), uint64(20)},
		}))
	require.NoError(t, err)
	_, typed := utxoLeaf(decoded).(*FeeTooSmallUtxo)
	assert.False(t, typed)
}

// Malformed shapes still fall back instead of decoding as typed errors.
func TestUtxoMismatchMalformedNotTyped(t *testing.T) {
	t.Parallel()
	for _, payload := range [][]any{
		{UtxoFailureFeeTooSmallUtxo, []any{uint64(1)}},
		{UtxoFailureFeeTooSmallUtxo, []any{uint64(1), uint64(2), uint64(3)}},
		{UtxoFailureFeeTooSmallUtxo, uint64(1)},
		{UtxoFailureMaxTxSizeUtxo, []any{"a", "b"}},
	} {
		decoded, err := NewTxSubmitErrorFromCbor(
			utxoPayloadWire(t, EraIdBabbage, payload),
		)
		require.NoError(t, err)
		switch utxoLeaf(decoded).(type) {
		case *FeeTooSmallUtxo, *MaxTxSizeUtxo:
			t.Fatalf("malformed %v decoded as typed %T", payload, decoded)
		}
	}
}

// Alonzo/Rules/Utxo.hs:457-459,486-488 build WrongNetworkInTxBody and
// TooManyCollateralInputs as Mismatch {supplied, expected}.
func TestUtxoMismatchCollateralAndNetwork(t *testing.T) {
	t.Parallel()
	for _, era := range utxoMismatchEras[3:] {
		t.Run(era.name, func(t *testing.T) {
			t.Parallel()
			// [17, [tx network, ledger network]]
			leaf := decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureWrongNetworkInTxBody,
				[]any{uint64(0), uint64(1)},
			})
			nw, ok := leaf.(*WrongNetworkInTxBody)
			require.True(t, ok, "nested form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint8(UtxoFailureWrongNetworkInTxBody), nw.Type)
			assert.Equal(t, 1, nw.ActualNetworkId)
			assert.Equal(t, 0, nw.TransactionNetworkId)

			leaf = decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureWrongNetworkInTxBody, uint64(1), uint64(0),
			})
			nw, ok = leaf.(*WrongNetworkInTxBody)
			require.True(t, ok, "flat form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, 1, nw.ActualNetworkId)
			assert.Equal(t, 0, nw.TransactionNetworkId)

			// [19, [supplied, maximum]]
			leaf = decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureTooManyCollateralInputs,
				[]any{uint64(5), uint64(3)},
			})
			coll, ok := leaf.(*TooManyCollateralInputs)
			require.True(t, ok, "nested form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint8(UtxoFailureTooManyCollateralInputs), coll.Type)
			assert.Equal(t, 3, coll.MaxAllowed)
			assert.Equal(t, 5, coll.Supplied)

			leaf = decodeUtxoLeaf(t, era.era, []any{
				UtxoFailureTooManyCollateralInputs, uint64(3), uint64(5),
			})
			coll, ok = leaf.(*TooManyCollateralInputs)
			require.True(t, ok, "flat form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, 3, coll.MaxAllowed)
			assert.Equal(t, 5, coll.Supplied)
		})
	}
}

func testMultiAssetValue(policy, name []byte, coin, qty uint64) []any {
	return []any{
		coin,
		map[cbor.ByteString]map[cbor.ByteString]uint64{
			cbor.NewByteString(policy): {cbor.NewByteString(name): qty},
		},
	}
}

// Conway/Rules/Utxo.hs:332 sends [6, consumed, produced] where each value
// is a MaryValue: a bare coin, or [coin, multiasset].
func TestUtxoMismatchConwayValueNotConservedMultiAsset(t *testing.T) {
	t.Parallel()
	policy := make([]byte, 28)
	policy[0] = 0xcd
	name := []byte("tok")
	leaf := decodeUtxoLeaf(t, EraIdConway, []any{
		ConwayUtxoValueNotConservedUTxO,
		testMultiAssetValue(policy, name, 5000000, 7),
		testMultiAssetValue(policy, name, 4000000, 3),
	})
	v, ok := leaf.(*ValueNotConservedUtxo)
	require.True(t, ok, "decoded as %T: %v", leaf, leaf)
	assert.Equal(t, uint8(ConwayUtxoValueNotConservedUTxO), v.Type)
	assert.Equal(t, uint64(5000000), v.Consumed)
	assert.Equal(t, uint64(4000000), v.Produced)
	require.NotNil(t, v.ConsumedAssets)
	require.NotNil(t, v.ProducedAssets)
	pid := common.NewBlake2b224(policy)
	assert.Equal(t, big.NewInt(7), v.ConsumedAssets.Asset(pid, name))
	assert.Equal(t, big.NewInt(3), v.ProducedAssets.Asset(pid, name))

	// Coin-only values keep decoding, with no assets.
	leaf = decodeUtxoLeaf(t, EraIdConway, []any{
		ConwayUtxoValueNotConservedUTxO, uint64(10), uint64(12),
	})
	v, ok = leaf.(*ValueNotConservedUtxo)
	require.True(t, ok, "decoded as %T: %v", leaf, leaf)
	assert.Equal(t, uint64(10), v.Consumed)
	assert.Equal(t, uint64(12), v.Produced)
	assert.Nil(t, v.ConsumedAssets)
	assert.Nil(t, v.ProducedAssets)

	// The nested form is not a Conway encoding and must not be typed.
	decoded, err := NewTxSubmitErrorFromCbor(utxoPayloadWire(
		t, EraIdConway, []any{
			ConwayUtxoValueNotConservedUTxO,
			[]any{uint64(10), uint64(12)},
		}))
	require.NoError(t, err)
	_, typed := utxoLeaf(decoded).(*ValueNotConservedUtxo)
	assert.False(t, typed)
}

func decodeDijkstraUtxo(t *testing.T, payload []any) error {
	t.Helper()
	inner, err := cbor.Encode(payload)
	require.NoError(t, err)
	data, err := cbor.Encode(
		[]any{uint8(EraIdDijkstra), cbor.RawMessage(inner)},
	)
	require.NoError(t, err)
	var utxoErr UtxoFailure
	require.NoError(t, utxoErr.UnmarshalCBOR(data))
	return utxoErr.Err
}

// Dijkstra/Rules/Utxo.hs:501-514 encodes these with `To mm`, the nested
// [supplied, expected] form, without Conway's swap.
func TestUtxoMismatchDijkstraNested(t *testing.T) {
	t.Parallel()
	size, ok := decodeDijkstraUtxo(t, []any{
		ConwayUtxoMaxTxSizeUTxO, []any{uint64(20000), uint64(16384)},
	}).(*MaxTxSizeUtxo)
	require.True(t, ok)
	assert.Equal(t, uint8(ConwayUtxoMaxTxSizeUTxO), size.Type)
	assert.Equal(t, 20000, size.ActualSize)
	assert.Equal(t, 16384, size.MaxSize)

	fee, ok := decodeDijkstraUtxo(t, []any{
		ConwayUtxoFeeTooSmallUTxO, []any{uint64(150000), uint64(170000)},
	}).(*FeeTooSmallUtxo)
	require.True(t, ok)
	assert.Equal(t, uint8(ConwayUtxoFeeTooSmallUTxO), fee.Type)
	assert.Equal(t, uint64(150000), fee.SuppliedFee)
	assert.Equal(t, uint64(170000), fee.MinimumFee)

	policy := make([]byte, 28)
	policy[0] = 0xef
	name := []byte("tok")
	v, ok := decodeDijkstraUtxo(t, []any{
		ConwayUtxoValueNotConservedUTxO,
		[]any{
			testMultiAssetValue(policy, name, 5000000, 7),
			uint64(4000000),
		},
	}).(*ValueNotConservedUtxo)
	require.True(t, ok)
	assert.Equal(t, uint64(5000000), v.Consumed)
	assert.Equal(t, uint64(4000000), v.Produced)
	require.NotNil(t, v.ConsumedAssets)
	assert.Equal(
		t,
		big.NewInt(7),
		v.ConsumedAssets.Asset(common.NewBlake2b224(policy), name),
	)
	assert.Nil(t, v.ProducedAssets)

	nw, ok := decodeDijkstraUtxo(t, []any{
		DijkstraUtxoWrongNetworkInTxBody, []any{uint64(0), uint64(1)},
	}).(*WrongNetworkInTxBody)
	require.True(t, ok)
	assert.Equal(t, uint8(DijkstraUtxoWrongNetworkInTxBody), nw.Type)
	assert.Equal(t, 1, nw.ActualNetworkId)
	assert.Equal(t, 0, nw.TransactionNetworkId)

	coll, ok := decodeDijkstraUtxo(t, []any{
		DijkstraUtxoTooManyCollateralInputs, []any{uint64(5), uint64(3)},
	}).(*TooManyCollateralInputs)
	require.True(t, ok)
	assert.Equal(t, uint8(DijkstraUtxoTooManyCollateralInputs), coll.Type)
	assert.Equal(t, 3, coll.MaxAllowed)
	assert.Equal(t, 5, coll.Supplied)
}

// Shelley and Allegra values are a bare coin, so [coin, multiasset] there
// is malformed and must not decode as a typed error.
func TestUtxoMismatchPreMaryMultiAssetNotTyped(t *testing.T) {
	t.Parallel()
	policy := make([]byte, 28)
	name := []byte("tok")
	for _, era := range utxoMismatchEras[:2] {
		t.Run(era.name, func(t *testing.T) {
			t.Parallel()
			for _, payload := range [][]any{
				{
					UtxoFailureValueNotConservedUtxo,
					[]any{
						testMultiAssetValue(policy, name, 5000000, 7),
						uint64(4000000),
					},
				},
				{
					UtxoFailureValueNotConservedUtxo,
					uint64(5000000),
					testMultiAssetValue(policy, name, 4000000, 3),
				},
			} {
				decoded, err := NewTxSubmitErrorFromCbor(
					utxoPayloadWire(t, era.era, payload),
				)
				require.NoError(t, err)
				leaf := utxoLeaf(decoded)
				_, typed := leaf.(*ValueNotConservedUtxo)
				assert.False(t, typed, "%v decoded as %T", payload, leaf)
			}
		})
	}
}

// An imbalance in assets alone must show in the error text.
func TestUtxoMismatchValueNotConservedErrorText(t *testing.T) {
	t.Parallel()
	policy := make([]byte, 28)
	policy[0] = 0x12
	name := []byte("tok")
	leaf := decodeUtxoLeaf(t, EraIdConway, []any{
		ConwayUtxoValueNotConservedUTxO,
		testMultiAssetValue(policy, name, 5000000, 7),
		testMultiAssetValue(policy, name, 5000000, 3),
	})
	v, ok := leaf.(*ValueNotConservedUtxo)
	require.True(t, ok, "decoded as %T: %v", leaf, leaf)
	pid := common.NewBlake2b224(policy).String()
	assert.Equal(
		t,
		"ValueNotConservedUtxo (Consumed 5000000 ["+pid+".746f6b=7], "+
			"Produced 5000000 ["+pid+".746f6b=3])",
		v.Error(),
	)

	coinOnly := &ValueNotConservedUtxo{Consumed: 10, Produced: 12}
	assert.Equal(
		t,
		"ValueNotConservedUtxo (Consumed 10, Produced 12)",
		coinOnly.Error(),
	)
}
