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

package ledger_test

import (
	"bytes"
	"io/fs"
	"math/big"
	"slices"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/stretchr/testify/require"
)

// shadowFixtureBlocks returns the real blocks in internal/testdata and the
// ouroboros-consensus golden blocks shipped by ouroboros-mock.
func shadowFixtureBlocks(t *testing.T) []ledger.Block {
	t.Helper()
	var ret []ledger.Block
	for _, tb := range testdata.GetTestBlocks() {
		block, err := ledger.NewBlockFromCbor(tb.BlockType, tb.Cbor)
		require.NoError(t, err, tb.Name)
		ret = append(ret, block)
	}
	const dir = "upstream/ouroboros-consensus/ouroboros-consensus-cardano/" +
		"golden/cardano/CardanoNodeToNodeVersion2/"
	for name, blockType := range map[string]uint{
		"Block_Shelley": ledger.BlockTypeShelley,
		"Block_Allegra": ledger.BlockTypeAllegra,
		"Block_Mary":    ledger.BlockTypeMary,
		"Block_Alonzo":  ledger.BlockTypeAlonzo,
		"Block_Babbage": ledger.BlockTypeBabbage,
		"Block_Conway":  ledger.BlockTypeConway,
	} {
		data, err := fs.ReadFile(fixtures.EmbeddedFixtures(), dir+name)
		require.NoError(t, err)
		var wrapped cbor.Tag
		_, err = cbor.Decode(data, &wrapped)
		require.NoError(t, err, name)
		inner, ok := wrapped.Content.([]byte)
		require.True(t, ok, name)
		var parts []cbor.RawMessage
		_, err = cbor.Decode(inner, &parts)
		require.NoError(t, err, name)
		require.Len(t, parts, 2, name)
		block, err := ledger.NewBlockFromCbor(
			blockType,
			parts[1],
			common.VerifyConfig{SkipBodyHashValidation: true},
		)
		require.NoError(t, err, name)
		ret = append(ret, block)
	}
	return ret
}

// requireGenericBytes checks an encoding against cbor.EncodeGeneric, which
// builds the shadow type reflectively.
func requireGenericBytes(t *testing.T, value any, got []byte) {
	t.Helper()
	want, err := cbor.EncodeGeneric(value)
	require.NoError(t, err)
	require.Equal(t, want, got, "%T", value)
}

func TestShadowEncodingMatchesEncodeGenericOnFixtures(t *testing.T) {
	t.Parallel()
	var outputs, values, witnessSets, pools int
	checkValue := func(value mary.MaryTransactionOutputValue) {
		if value.Assets == nil || value.Assets.PolicyCount() == 0 {
			return
		}
		got, err := value.MarshalCBOR()
		require.NoError(t, err)
		requireGenericBytes(t, &value, got)
		values++
	}
	for _, block := range shadowFixtureBlocks(t) {
		for _, tx := range block.Transactions() {
			for _, output := range tx.Outputs() {
				switch o := output.(type) {
				case *babbage.BabbageTransactionOutput:
					checkValue(o.OutputAmount)
					// Legacy array outputs take a different encoder.
					if o.Cbor()[0]>>5 != 5 {
						continue
					}
					got, err := o.MarshalCBOR()
					require.NoError(t, err)
					requireGenericBytes(t, o, got)
					outputs++
				case *mary.MaryTransactionOutput:
					checkValue(o.OutputAmount)
				}
			}
			for _, cert := range tx.Certificates() {
				pool, ok := cert.(*common.PoolRegistrationCertificate)
				if !ok {
					continue
				}
				sorted := *pool
				sorted.PoolOwners = slices.Clone(pool.PoolOwners)
				slices.SortFunc(
					sorted.PoolOwners,
					func(a, b common.AddrKeyHash) int {
						return bytes.Compare(a[:], b[:])
					},
				)
				sorted.PoolOwners = slices.Compact(sorted.PoolOwners)
				want, err := cbor.EncodeGeneric(&sorted)
				require.NoError(t, err)
				key, err := common.CertificateLogicalKey(pool)
				require.NoError(t, err)
				require.Contains(t, key, string(want))
				pools++
			}
		}
		var witnesses []shelley.ShelleyTransactionWitnessSet
		switch b := block.(type) {
		case *ledger.ShelleyBlock:
			witnesses = b.TransactionWitnessSets
		case *ledger.AllegraBlock:
			witnesses = b.TransactionWitnessSets
		case *ledger.MaryBlock:
			witnesses = b.TransactionWitnessSets
		}
		for _, w := range witnesses {
			wire := slices.Clone(w.Cbor())
			w.SetCbor(nil)
			got, err := w.MarshalCBOR()
			require.NoError(t, err)
			requireGenericBytes(t, &w, got)
			require.Equal(t, wire, got, "witness set round trip")
			witnessSets++
		}
	}
	require.Positive(t, outputs, "Babbage map outputs")
	require.Positive(t, values, "multi-asset values")
	require.Positive(t, witnessSets, "Shelley witness sets")
	require.Positive(t, pools, "pool registration certificates")
}

func shadowPparamUpdate() *mary.MaryProtocolParameterUpdate {
	n := uint(7)
	cost := uint64(340)
	rat := &cbor.Rat{Rat: big.NewRat(1, 3)}
	return &mary.MaryProtocolParameterUpdate{
		MinFeeA: &n, MinFeeB: &n, MaxBlockBodySize: &n, MaxTxSize: &n,
		MaxBlockHeaderSize: &n, KeyDeposit: &n, PoolDeposit: &n,
		MaxEpoch: &n, NOpt: &n, A0: rat, Rho: rat, Tau: rat,
		Decentralization: rat,
		ExtraEntropy:     &common.Nonce{},
		ProtocolVersion: &common.ProtocolParametersProtocolVersion{
			Major: 4,
		},
		MinUtxoValue: &n, MinPoolCost: &cost,
	}
}

func shadowEraMismatch() *ledger.EraMismatch {
	return &ledger.EraMismatch{
		OtherEra:  ledger.EraInfo{Index: 1, Name: "Shelley"},
		LedgerEra: ledger.EraInfo{Index: 6, Name: "Conway"},
	}
}

func shadowMirCertificate(
	t *testing.T,
) *common.MoveInstantaneousRewardsCertificate {
	t.Helper()
	data, err := cbor.Encode([]any{
		uint(common.CertificateTypeMoveInstantaneousRewards),
		[]any{
			uint(0),
			map[any]any{
				&common.Credential{CredType: 0}: uint64(5),
			},
		},
	})
	require.NoError(t, err)
	cert := &common.MoveInstantaneousRewardsCertificate{}
	_, err = cbor.Decode(data, cert)
	require.NoError(t, err)
	return cert
}

func TestShadowEncodingMatchesEncodeGenericConstructed(t *testing.T) {
	t.Parallel()
	update := shadowPparamUpdate()
	got, err := update.MarshalCBOR()
	require.NoError(t, err)
	requireGenericBytes(t, update, got)

	mismatch := shadowEraMismatch()
	got, err = mismatch.MarshalCBOR()
	require.NoError(t, err)
	requireGenericBytes(t, mismatch, got)

	cert := shadowMirCertificate(t)
	want, err := cbor.EncodeGeneric(cert)
	require.NoError(t, err)
	key, err := common.CertificateLogicalKey(cert)
	require.NoError(t, err)
	require.Contains(t, key, string(want))
}

func TestEraMismatchMarshalCBORRejectsNil(t *testing.T) {
	t.Parallel()
	var mismatch *ledger.EraMismatch
	_, err := mismatch.MarshalCBOR()
	require.ErrorContains(t, err, "nil EraMismatch")
}

// An encoder using a declared shadow type allocates no more than encoding a
// shadow declared here. Building the type reflectively costs several more.
//
// Not t.Parallel: testing.AllocsPerRun counts allocations process-wide.
func TestShadowEncodingAllocations(t *testing.T) {
	// slack absorbs sync.Pool misses under the race detector.
	const slack = 2
	allocs := func(f func() ([]byte, error)) float64 {
		return testing.AllocsPerRun(100, func() {
			if _, err := f(); err != nil {
				t.Fatal(err)
			}
		})
	}
	check := func(name string, got, control func() ([]byte, error)) {
		gotAllocs, controlAllocs := allocs(got), allocs(control)
		t.Logf("%s: %.0f allocs, control %.0f", name, gotAllocs, controlAllocs)
		require.LessOrEqual(t, gotAllocs, controlAllocs+slack, name)
	}

	output := &babbage.BabbageTransactionOutput{}
	type tOutput babbage.BabbageTransactionOutput
	check(
		"BabbageTransactionOutput",
		output.MarshalCBOR,
		func() ([]byte, error) {
			return cbor.Encode((*tOutput)(output))
		},
	)

	policy := common.NewBlake2b224(make([]byte, 28))
	assets := common.NewMultiAsset(
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeOutput{
			policy: {cbor.NewByteString([]byte("a")): nil},
		},
	)
	value := &mary.MaryTransactionOutputValue{Amount: 1, Assets: &assets}
	type tValue mary.MaryTransactionOutputValue
	check(
		"MaryTransactionOutputValue",
		value.MarshalCBOR,
		func() ([]byte, error) {
			return cbor.Encode((*tValue)(value))
		},
	)

	witnesses := &shelley.ShelleyTransactionWitnessSet{}
	type tWitnesses shelley.ShelleyTransactionWitnessSet
	check(
		"ShelleyTransactionWitnessSet",
		witnesses.MarshalCBOR,
		func() ([]byte, error) {
			return cbor.Encode((*tWitnesses)(witnesses))
		},
	)

	update := shadowPparamUpdate()
	type tUpdate mary.MaryProtocolParameterUpdate
	check(
		"MaryProtocolParameterUpdate",
		update.MarshalCBOR,
		func() ([]byte, error) {
			return cbor.Encode((*tUpdate)(update))
		},
	)

	mismatch := shadowEraMismatch()
	type tMismatch ledger.EraMismatch
	check("EraMismatch", mismatch.MarshalCBOR, func() ([]byte, error) {
		return cbor.Encode((*tMismatch)(mismatch))
	})

	// CertificateLogicalKey also allocates the key and, for pools, the
	// normalized copy, so its controls repeat those steps.
	pool := &common.PoolRegistrationCertificate{
		Margin:     common.NewGenesisRat(1, 3),
		PoolOwners: []common.AddrKeyHash{{}},
	}
	type tPool common.PoolRegistrationCertificate
	logicalKey := func(cert common.Certificate) func() ([]byte, error) {
		return func() ([]byte, error) {
			key, err := common.CertificateLogicalKey(cert)
			return []byte(key), err
		}
	}
	keyControl := func(encode func() ([]byte, error)) func() ([]byte, error) {
		return func() ([]byte, error) {
			encoded, err := encode()
			key := make([]byte, 0, 64)
			key = append(key, encoded...)
			return []byte(string(key)), err
		}
	}
	check("PoolRegistrationCertificate", logicalKey(pool), keyControl(
		func() ([]byte, error) {
			normalized := *pool
			normalized.PoolOwners = slices.Clone(pool.PoolOwners)
			return cbor.Encode((*tPool)(&normalized))
		},
	))

	mir := shadowMirCertificate(t)
	type tMir common.MoveInstantaneousRewardsCertificate
	check("MoveInstantaneousRewardsCertificate", logicalKey(mir), keyControl(
		func() ([]byte, error) { return cbor.Encode((*tMir)(mir)) },
	))

	checkTransactionBodyAllocations(check)
}

// checkTransactionBodyAllocations compares each body encoder with the same
// steps written against a shadow type declared here.
func checkTransactionBodyAllocations(
	check func(name string, got, control func() ([]byte, error)),
) {
	finish := common.EncodeTransactionBodyFromFieldMap

	shelleyBody := &shelley.ShelleyTransactionBody{}
	type tShelley shelley.ShelleyTransactionBody
	check("ShelleyTransactionBody", shelleyBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *shelleyBody
			encoded, err := cbor.Encode((*tShelley)(&body))
			if err != nil {
				return nil, err
			}
			return finish(&body, encoded, 0, 1, 2)
		})

	allegraBody := &allegra.AllegraTransactionBody{}
	type tAllegra allegra.AllegraTransactionBody
	check("AllegraTransactionBody", allegraBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *allegraBody
			encoded, err := cbor.Encode((*tAllegra)(&body))
			if err != nil {
				return nil, err
			}
			return finish(&body, encoded, 0, 1, 2)
		})

	maryBody := &mary.MaryTransactionBody{}
	type tMary mary.MaryTransactionBody
	check("MaryTransactionBody", maryBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *maryBody
			encoded, err := cbor.Encode((*tMary)(&body))
			if err != nil {
				return nil, err
			}
			return finish(&body, encoded, 0, 1, 2)
		})

	alonzoBody := &alonzo.AlonzoTransactionBody{}
	type tAlonzo alonzo.AlonzoTransactionBody
	check("AlonzoTransactionBody", alonzoBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *alonzoBody
			encoded, err := cbor.Encode((*tAlonzo)(&body))
			if err != nil {
				return nil, err
			}
			return finish(&body, encoded, 0, 1, 2)
		})

	babbageBody := &babbage.BabbageTransactionBody{}
	type tBabbage babbage.BabbageTransactionBody
	check("BabbageTransactionBody", babbageBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *babbageBody
			encoded, err := cbor.Encode((*tBabbage)(&body))
			if err != nil {
				return nil, err
			}
			return finish(&body, encoded, 0, 1, 2)
		})

	conwayBody := &conway.ConwayTransactionBody{}
	type tConway conway.ConwayTransactionBody
	check("ConwayTransactionBody", conwayBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *conwayBody
			encoded, err := cbor.Encode((*tConway)(&body))
			if err != nil {
				return nil, err
			}
			encoded, err = finish(&body, encoded, 0, 1, 2)
			if err != nil {
				return nil, err
			}
			fields, _, err := cbor.DecodeRawMap[uint](encoded)
			if err != nil {
				return nil, err
			}
			return cbor.Encode(fields)
		})

	dijkstraBody := &dijkstra.DijkstraTransactionBody{}
	type tDijkstra dijkstra.DijkstraTransactionBody
	check("DijkstraTransactionBody", dijkstraBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *dijkstraBody
			encoded, err := cbor.Encode((*tDijkstra)(&body))
			if err != nil {
				return nil, err
			}
			return finish(&body, encoded, 0, 1, 2)
		})

	subBody := &dijkstra.DijkstraSubTransactionBody{}
	type tSub dijkstra.DijkstraSubTransactionBody
	check("DijkstraSubTransactionBody", subBody.MarshalCBOR,
		func() ([]byte, error) {
			body := *subBody
			encoded, err := cbor.Encode((*tSub)(&body))
			if err != nil {
				return nil, err
			}
			return finish(&body, encoded, 0, 1)
		})
}
