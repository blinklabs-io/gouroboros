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

// Encoders (cardano-ledger tags cardano-ledger-shelley-1.20.0.1,
// cardano-ledger-alonzo-1.18.0.0, cardano-ledger-conway-1.24.0.2 and
// cardano-ledger-dijkstra-0.5.0.0):
//
//   - Shelley/Rules/Utxo.hs:238 ExpiredUTxO m = `Sum ExpiredUTxO 1 !> To m`
//     with m = Mismatch {supplied = ttl, expected = slot}, nested
//     [supplied, expected]. Older nodes sent [1, ttl, slot].
//   - Alonzo/Rules/Utxo.hs:685 ExUnitsTooBigUTxO m = `Sum _ 15 !> To m`,
//     Mismatch of ExUnits, nested [supplied, expected]; nodes before the
//     Mismatch change sent [15, max, supplied].
//   - Conway/Rules/Utxo.hs:340 `Sum _ 14 !> ToGroup (swapMismatch mm)`,
//     flat [14, expected, supplied].
//   - Dijkstra/Rules/Utxo.hs:510 `Sum _ 13 !> To mm`, nested.
//   - Shelley/Rules/Utxow.hs:186-219 UTXOW tags 5..10.
//   - Dijkstra/Rules/Utxo.hs:520 ValueNotConservedInLegacyMode mm =
//     `Sum _ 23 !> To mm`; no constructor at tag 24.

func exUnitsWire(mem, steps uint64) []any {
	return []any{mem, steps}
}

// shelleyUtxowWire wraps a Shelley-level UTXOW failure ([tag, ...]) in the
// era's ApplyTxError envelope.
func shelleyUtxowWire(t *testing.T, era uint8, inner []any) []byte {
	t.Helper()
	var failure any
	switch era {
	case EraIdAlonzo:
		failure = []any{
			ApplyTxErrorUtxowFailure,
			[]any{AlonzoUtxowShelleyInAlonzo, inner},
		}
	case EraIdBabbage:
		failure = []any{
			ApplyTxErrorUtxowFailure,
			[]any{
				BabbageUtxowAlonzoInBabbage,
				[]any{AlonzoUtxowShelleyInAlonzo, inner},
			},
		}
	default:
		failure = []any{ApplyTxErrorUtxowFailure, inner}
	}
	wire, err := cbor.Encode([]any{[]any{era, []any{failure}}})
	require.NoError(t, err)
	return wire
}

func decodeShelleyUtxowWireLeaf(t *testing.T, era uint8, inner []any) error {
	t.Helper()
	decoded, err := NewTxSubmitErrorFromCbor(shelleyUtxowWire(t, era, inner))
	require.NoError(t, err)
	return utxoLeaf(decoded)
}

func TestExUnitsTooBigUtxoNestedMismatch(t *testing.T) {
	t.Parallel()
	for _, era := range []struct {
		name string
		era  uint8
		tag  int
	}{
		{"Alonzo", EraIdAlonzo, UtxoFailureExUnitsTooBigUtxoAlonzo},
		{"Babbage", EraIdBabbage, UtxoFailureExUnitsTooBigUtxoBabbage},
	} {
		t.Run(era.name, func(t *testing.T) {
			t.Parallel()
			// Current nodes: [15, [[supplied], [expected]]]
			leaf := decodeUtxoLeaf(t, era.era, []any{
				era.tag,
				[]any{
					exUnitsWire(15_000_000, 9_000),
					exUnitsWire(14_000_000, 8_000),
				},
			})
			ex, ok := leaf.(*ExUnitsTooBigUtxo)
			require.True(t, ok, "nested form decoded as %T: %v", leaf, leaf)
			assert.Equal(t, uint8(era.tag), ex.Type)
			assert.Equal(
				t,
				common.ExUnits{Memory: 15_000_000, Steps: 9_000},
				ex.Supplied,
			)
			assert.Equal(
				t,
				common.ExUnits{Memory: 14_000_000, Steps: 8_000},
				ex.MaxAllowed,
			)

			// Older nodes: [15, max, supplied]
			leaf = decodeUtxoLeaf(t, era.era, []any{
				era.tag,
				exUnitsWire(14_000_000, 8_000),
				exUnitsWire(15_000_000, 9_000),
			})
			ex, ok = leaf.(*ExUnitsTooBigUtxo)
			require.True(t, ok, "flat form decoded as %T: %v", leaf, leaf)
			assert.Equal(
				t,
				common.ExUnits{Memory: 15_000_000, Steps: 9_000},
				ex.Supplied,
			)
			assert.Equal(
				t,
				common.ExUnits{Memory: 14_000_000, Steps: 8_000},
				ex.MaxAllowed,
			)
		})
	}
}

func TestExUnitsTooBigUtxoConwayFlatSwapped(t *testing.T) {
	t.Parallel()
	// Conway: [14, expected, supplied]
	leaf := decodeUtxoLeaf(t, EraIdConway, []any{
		ConwayUtxoExUnitsTooBigUTxO,
		exUnitsWire(14_000_000, 8_000),
		exUnitsWire(15_000_000, 9_000),
	})
	ex, ok := leaf.(*ExUnitsTooBigUtxo)
	require.True(t, ok, "decoded as %T: %v", leaf, leaf)
	assert.Equal(t, uint8(ConwayUtxoExUnitsTooBigUTxO), ex.Type)
	assert.Equal(
		t,
		common.ExUnits{Memory: 14_000_000, Steps: 8_000},
		ex.MaxAllowed,
	)
	assert.Equal(
		t,
		common.ExUnits{Memory: 15_000_000, Steps: 9_000},
		ex.Supplied,
	)
	assert.Contains(t, ex.Error(), "15000000")
}

func TestExUnitsTooBigUtxoDijkstraNested(t *testing.T) {
	t.Parallel()
	ex, ok := decodeDijkstraUtxo(t, []any{
		DijkstraUtxoExUnitsTooBigUTxO,
		[]any{exUnitsWire(15_000_000, 9_000), exUnitsWire(14_000_000, 8_000)},
	}).(*ExUnitsTooBigUtxo)
	require.True(t, ok)
	assert.Equal(t, uint8(DijkstraUtxoExUnitsTooBigUTxO), ex.Type)
	assert.Equal(
		t,
		common.ExUnits{Memory: 14_000_000, Steps: 8_000},
		ex.MaxAllowed,
	)
	assert.Equal(
		t,
		common.ExUnits{Memory: 15_000_000, Steps: 9_000},
		ex.Supplied,
	)
}

func TestShelleyExpiredUtxo(t *testing.T) {
	t.Parallel()
	// Current nodes: [1, [ttl, slot]]
	leaf := decodeUtxoLeaf(t, EraIdShelley, []any{
		UtxoFailureOutsideValidityIntervalUtxo,
		[]any{uint64(1000), uint64(1500)},
	})
	exp, ok := leaf.(*ExpiredUtxo)
	require.True(t, ok, "nested form decoded as %T: %v", leaf, leaf)
	assert.Equal(t, uint8(UtxoFailureOutsideValidityIntervalUtxo), exp.Type)
	assert.Equal(t, uint64(1000), exp.Ttl)
	assert.Equal(t, uint64(1500), exp.Slot)
	assert.Contains(t, exp.Error(), "ExpiredUtxo")

	// Older nodes: [1, ttl, slot]
	leaf = decodeUtxoLeaf(t, EraIdShelley, []any{
		UtxoFailureOutsideValidityIntervalUtxo,
		uint64(1000),
		uint64(1500),
	})
	exp, ok = leaf.(*ExpiredUtxo)
	require.True(t, ok, "flat form decoded as %T: %v", leaf, leaf)
	assert.Equal(t, uint64(1000), exp.Ttl)
	assert.Equal(t, uint64(1500), exp.Slot)
}

// Allegra and Mary have a validity interval, so tag 1 stays
// OutsideValidityIntervalUTxO there (Allegra/Rules/Utxo.hs).
func TestAllegraMaryTag1StaysOutsideValidityInterval(t *testing.T) {
	t.Parallel()
	for _, era := range []uint8{EraIdAllegra, EraIdMary} {
		leaf := decodeUtxoLeaf(t, era, []any{
			UtxoFailureOutsideValidityIntervalUtxo,
			[]any{[]any{uint64(10)}, []any{uint64(20)}},
			uint64(30),
		})
		v, ok := leaf.(*OutsideValidityIntervalUtxo)
		require.True(t, ok, "era %d decoded as %T: %v", era, leaf, leaf)
		assert.Equal(t, uint32(30), v.Slot)
	}
}

func TestShelleyUtxowMetadataTags(t *testing.T) {
	t.Parallel()
	genKey := make([]byte, 28)
	genKey[0] = 0x11
	hashA := make([]byte, 32)
	hashA[0] = 0xaa
	hashB := make([]byte, 32)
	hashB[0] = 0xbb
	script := make([]byte, 28)
	script[0] = 0x22
	cases := []struct {
		name  string
		inner []any
		check func(t *testing.T, leaf error)
	}{
		{
			"MIRInsufficientGenesisSigsUTXOW",
			[]any{uint(5), []any{genKey}},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*MIRInsufficientGenesisSigsUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(5), v.Type)
				require.Len(t, v.KeyHashes, 1)
				assert.Equal(t, common.NewBlake2b224(genKey), v.KeyHashes[0])
			},
		},
		{
			"MissingTxBodyMetadataHash",
			[]any{uint(6), hashA},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*MissingTxBodyMetadataHash)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(6), v.Type)
				assert.Equal(t, common.NewBlake2b256(hashA), v.Hash)
			},
		},
		{
			"MissingTxMetadata",
			[]any{uint(7), hashA},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*MissingTxMetadata)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(7), v.Type)
				assert.Equal(t, common.NewBlake2b256(hashA), v.Hash)
			},
		},
		{
			// Mismatch [supplied, expected]
			"ConflictingMetadataHash",
			[]any{uint(8), []any{hashA, hashB}},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*ConflictingMetadataHash)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(8), v.Type)
				assert.Equal(t, common.NewBlake2b256(hashA), v.Found)
				assert.Equal(t, common.NewBlake2b256(hashB), v.Expected)
			},
		},
		{
			// Shelley before the Mismatch change: [8, body hash, hash]
			"ConflictingMetadataHashFlat",
			[]any{uint(8), hashA, hashB},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*ConflictingMetadataHash)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, common.NewBlake2b256(hashA), v.Found)
				assert.Equal(t, common.NewBlake2b256(hashB), v.Expected)
			},
		},
		{
			"InvalidMetadata",
			[]any{uint(9)},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*InvalidMetadata)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(9), v.Type)
			},
		},
		{
			"ExtraneousScriptWitnessesUTXOW",
			[]any{uint(10), []any{script}},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*ExtraneousScriptWitnessesUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(10), v.Type)
				require.Len(t, v.ScriptHashes, 1)
				assert.Equal(t, common.NewBlake2b224(script), v.ScriptHashes[0])
			},
		},
		{
			"NoConstructorAtTag11",
			[]any{uint(11), []any{script}},
			func(t *testing.T, leaf error) {
				_, ok := leaf.(*UnknownUtxowFailureError)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
			},
		},
	}
	for _, era := range []struct {
		name string
		era  uint8
	}{
		{"Shelley", EraIdShelley},
		{"Allegra", EraIdAllegra},
		{"Mary", EraIdMary},
		{"Alonzo", EraIdAlonzo},
		{"Babbage", EraIdBabbage},
	} {
		for _, tc := range cases {
			t.Run(era.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				tc.check(t, decodeShelleyUtxowWireLeaf(t, era.era, tc.inner))
			})
		}
	}
}

func TestDijkstraValueNotConservedInLegacyMode(t *testing.T) {
	t.Parallel()
	policy := make([]byte, 28)
	policy[0] = 0xef
	name := []byte("tok")
	// 23: [supplied, expected], each a Value
	v, ok := decodeDijkstraUtxo(t, []any{
		DijkstraUtxoValueNotConservedInLegacyMode,
		[]any{
			testMultiAssetValue(policy, name, 5000000, 7),
			uint64(4000000),
		},
	}).(*ValueNotConservedInLegacyMode)
	require.True(t, ok)
	assert.Equal(t, uint8(DijkstraUtxoValueNotConservedInLegacyMode), v.Type)
	assert.Equal(t, uint64(5000000), v.Consumed)
	assert.Equal(t, uint64(4000000), v.Produced)
	require.NotNil(t, v.ConsumedAssets)
	assert.Equal(
		t,
		big.NewInt(7),
		v.ConsumedAssets.Asset(common.NewBlake2b224(policy), name),
	)
	assert.Nil(t, v.ProducedAssets)
	assert.Contains(t, v.Error(), "ValueNotConservedInLegacyMode")
}

// Shelley/Rules/Utxow.hs:188-199 encodes tags 0 to 3 as [tag, payload]: a
// list of vkeys for tag 0 and a set of hashes for tags 1 to 3. Sets are
// untagged before protocol version 9, tag 258 from version 9 on.
func TestShelleyUtxowWitnessTags(t *testing.T) {
	t.Parallel()
	vkey := make([]byte, 32)
	vkey[0] = 0x33
	keyHash := make([]byte, 28)
	keyHash[0] = 0x44
	scriptHash := make([]byte, 28)
	scriptHash[0] = 0x55
	tagged := func(items ...any) cbor.Tag {
		return cbor.Tag{Number: 258, Content: items}
	}
	cases := []struct {
		name  string
		inner []any
		check func(t *testing.T, leaf error)
	}{
		{
			"InvalidWitnessesUTXOW",
			[]any{uint(0), []any{vkey}},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*InvalidWitnessesUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(0), v.Type)
				require.Len(t, v.VKeys, 1)
				assert.Equal(t, vkey, v.VKeys[0].Bytes())
			},
		},
		{
			"MissingVKeyWitnessesUTXOW",
			[]any{uint(1), []any{keyHash}},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*MissingVKeyWitnessesUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(1), v.Type)
				require.Len(t, v.KeyHashes, 1)
				assert.Equal(t, common.NewBlake2b224(keyHash), v.KeyHashes[0])
			},
		},
		{
			"MissingVKeyWitnessesUTXOWTaggedSet",
			[]any{uint(1), tagged(keyHash)},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*MissingVKeyWitnessesUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				require.Len(t, v.KeyHashes, 1)
				assert.Equal(t, common.NewBlake2b224(keyHash), v.KeyHashes[0])
			},
		},
		{
			"MissingScriptWitnessesUTXOW",
			[]any{uint(2), []any{scriptHash}},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*MissingScriptWitnessesUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(2), v.Type)
				require.Len(t, v.ScriptHashes, 1)
				assert.Equal(
					t,
					common.NewBlake2b224(scriptHash),
					v.ScriptHashes[0],
				)
			},
		},
		{
			"ScriptWitnessNotValidatingUTXOW",
			[]any{uint(3), []any{scriptHash}},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*ScriptWitnessNotValidatingUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				assert.Equal(t, uint8(3), v.Type)
				require.Len(t, v.ScriptHashes, 1)
				assert.Equal(
					t,
					common.NewBlake2b224(scriptHash),
					v.ScriptHashes[0],
				)
			},
		},
		{
			"MIRInsufficientGenesisSigsUTXOWTaggedSet",
			[]any{uint(5), tagged(keyHash)},
			func(t *testing.T, leaf error) {
				v, ok := leaf.(*MIRInsufficientGenesisSigsUTXOW)
				require.True(t, ok, "decoded as %T: %v", leaf, leaf)
				require.Len(t, v.KeyHashes, 1)
				assert.Equal(t, common.NewBlake2b224(keyHash), v.KeyHashes[0])
			},
		},
	}
	for _, era := range []struct {
		name string
		era  uint8
	}{
		{"Shelley", EraIdShelley},
		{"Allegra", EraIdAllegra},
		{"Mary", EraIdMary},
		{"Alonzo", EraIdAlonzo},
		{"Babbage", EraIdBabbage},
	} {
		for _, tc := range cases {
			t.Run(era.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				tc.check(t, decodeShelleyUtxowWireLeaf(t, era.era, tc.inner))
			})
		}
	}
}
