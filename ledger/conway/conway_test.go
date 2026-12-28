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

package conway

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/test"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedeemerMapHeadWidths(t *testing.T) {
	t.Parallel()
	canonical, err := hex.DecodeString("a18200008200820000")
	require.NoError(t, err)
	for _, test := range []struct {
		name  string
		head  []byte
		valid bool
	}{
		{"minimal", []byte{0xa1}, true},
		{"32-bit", []byte{0xba, 0, 0, 0, 1}, true},
		{"64-bit", []byte{0xbb, 0, 0, 0, 0, 0, 0, 0, 1}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			wire := append(append([]byte(nil), test.head...), canonical[1:]...)
			var redeemers ConwayRedeemers
			_, err := cbor.Decode(wire, &redeemers)
			if (err == nil) != test.valid {
				t.Fatalf("valid=%t, error=%v", test.valid, err)
			}
		})
	}
}

func TestConwayRedeemersIter(t *testing.T) {
	testRedeemers := ConwayRedeemers{
		Redeemers: map[common.RedeemerKey]common.RedeemerValue{
			{
				Tag:   common.RedeemerTagMint,
				Index: 2,
			}: {
				ExUnits: common.ExUnits{
					Memory: 1111,
					Steps:  2222,
				},
			},
			{
				Tag:   common.RedeemerTagMint,
				Index: 0,
			}: {
				ExUnits: common.ExUnits{
					Memory: 1111,
					Steps:  0,
				},
			},
			{
				Tag:   common.RedeemerTagSpend,
				Index: 4,
			}: {
				ExUnits: common.ExUnits{
					Memory: 0,
					Steps:  4444,
				},
			},
		},
	}
	expectedOrder := []struct {
		Key   common.RedeemerKey
		Value common.RedeemerValue
	}{
		{
			Key: common.RedeemerKey{
				Tag:   common.RedeemerTagSpend,
				Index: 4,
			},
			Value: common.RedeemerValue{
				ExUnits: common.ExUnits{
					Memory: 0,
					Steps:  4444,
				},
			},
		},
		{
			Key: common.RedeemerKey{
				Tag:   common.RedeemerTagMint,
				Index: 0,
			},
			Value: common.RedeemerValue{
				ExUnits: common.ExUnits{
					Memory: 1111,
					Steps:  0,
				},
			},
		},
		{
			Key: common.RedeemerKey{
				Tag:   common.RedeemerTagMint,
				Index: 2,
			},
			Value: common.RedeemerValue{
				ExUnits: common.ExUnits{
					Memory: 1111,
					Steps:  2222,
				},
			},
		},
	}
	iterIdx := 0
	for key, val := range testRedeemers.Iter() {
		expected := expectedOrder[iterIdx]
		if !reflect.DeepEqual(key, expected.Key) {
			t.Fatalf(
				"did not get expected key: got %#v, wanted %#v",
				key,
				expected.Key,
			)
		}
		if !reflect.DeepEqual(val, expected.Value) {
			t.Fatalf(
				"did not get expected value: got %#v, wanted %#v",
				val,
				expected.Value,
			)
		}
		iterIdx++
	}
}

func TestConwayRedeemersIterSingletonMutation(t *testing.T) {
	for attempt := 0; attempt < 100; attempt++ {
		redeemers := ConwayRedeemers{
			Redeemers: map[common.RedeemerKey]common.RedeemerValue{
				{Tag: common.RedeemerTagSpend, Index: 0}: {},
			},
		}
		count := 0
		for range redeemers.Iter() {
			count++
			if count == 1 {
				for index := uint32(1); index <= 64; index++ {
					redeemers.Redeemers[common.RedeemerKey{
						Tag: common.RedeemerTagSpend, Index: index,
					}] = common.RedeemerValue{}
				}
			}
		}
		require.Equal(t, 1, count)
	}
}

func TestConwayBlockHeaderRejectsProtocolMajorAboveEraMaximum(t *testing.T) {
	for _, major := range []uint64{12, 13} {
		t.Run(fmt.Sprint(major), func(t *testing.T) {
			header := babbage.BabbageBlockHeader{
				Body: babbage.BabbageBlockHeaderBody{
					IssuerVkey: common.IssuerVkey{},
					VrfKey:     make([]byte, 32),
					VrfResult: common.VrfResult{
						Output: make([]byte, 64),
						Proof:  make([]byte, 80),
					},
					BlockBodyHash: common.Blake2b256{},
					OpCert: babbage.BabbageOpCert{
						HotVkey:   make([]byte, 32),
						Signature: make([]byte, 64),
					},
					ProtoVersion: babbage.BabbageProtoVersion{Major: major},
				},
				Signature: make([]byte, 448),
			}
			wire, err := cbor.Encode(header)
			require.NoError(t, err)
			_, err = NewConwayBlockHeaderFromCbor(wire)
			if major == 12 {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestConwayRedeemersRejectsEmptyForms(t *testing.T) {
	for _, wire := range [][]byte{{0xa0}, {0x80}} {
		var redeemers ConwayRedeemers
		_, err := cbor.Decode(wire, &redeemers)
		require.Error(t, err)
	}
}

func TestConwayTransactionInputSetConditionalDuplicateCheck(t *testing.T) {
	input := shelley.MustNewShelleyTransactionInput(
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		0,
	)
	encoded, err := cbor.Encode([]shelley.ShelleyTransactionInput{input, input})
	require.NoError(t, err)

	var inputSet ConwayTransactionInputSet
	_, err = cbor.Decode(encoded, &inputSet)
	require.NoError(t, err)
	require.NoError(t, inputSet.CheckForDuplicates())
}

func TestConwayTransactionBodyUnmarshalCBORCertificateTypes(t *testing.T) {
	testCases := []struct {
		name            string
		certificate     []any
		wantErr         bool
		wantCertificate common.CertificateType
	}{
		{
			name: "pool retirement",
			certificate: []any{
				uint(common.CertificateTypePoolRetirement),
				make([]byte, common.Blake2b224Size),
				uint64(0),
			},
			wantCertificate: common.CertificateTypePoolRetirement,
		},
		{
			name: "registration",
			certificate: []any{
				uint(common.CertificateTypeRegistration),
				[]any{
					uint(common.CredentialTypeAddrKeyHash),
					make([]byte, common.Blake2b224Size),
				},
				int64(0),
			},
			wantCertificate: common.CertificateTypeRegistration,
		},
		{
			name: "genesis key delegation",
			certificate: []any{
				uint(common.CertificateTypeGenesisKeyDelegation),
				make([]byte, common.Blake2b224Size),
				make([]byte, common.Blake2b224Size),
				make([]byte, common.Blake2b256Size),
			},
			wantErr: true,
		},
		{
			name: "move instantaneous rewards",
			certificate: []any{
				uint(common.CertificateTypeMoveInstantaneousRewards),
				[]any{uint(0), uint64(0)},
			},
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode(map[uint]any{
				0: []any{}, 1: []any{}, 2: uint64(0),
				4: []any{tc.certificate},
			})
			require.NoError(t, err)
			var body ConwayTransactionBody
			err = body.UnmarshalCBOR(encoded)
			if tc.wantErr {
				require.ErrorContains(
					t,
					err,
					"certificate type is not valid in Conway",
				)
				return
			}
			require.NoError(t, err)
			require.Len(t, body.TxCertificates, 1)
			assert.Equal(
				t,
				uint(tc.wantCertificate),
				body.TxCertificates[0].Type,
			)
		})
	}
}

func TestConwayTransactionBodyRejectsIndefiniteVotingProcedure(t *testing.T) {
	votingProcedures := []byte{0xa1, 0x82, 0x00, 0x58, 0x1c}
	votingProcedures = append(
		votingProcedures,
		bytes.Repeat([]byte{0x11}, common.Blake2b224Size)...,
	)
	votingProcedures = append(votingProcedures, 0xa1, 0x82, 0x58, 0x20)
	votingProcedures = append(
		votingProcedures,
		bytes.Repeat([]byte{0x22}, common.Blake2b256Size)...,
	)
	votingProcedures = append(votingProcedures, 0x00, 0x9f, 0x01, 0xf6, 0xff)

	encoded, err := cbor.Encode(map[uint]any{
		0:  []any{},
		1:  []any{},
		2:  uint64(0),
		19: cbor.RawMessage(votingProcedures),
	})
	require.NoError(t, err)

	_, err = NewConwayTransactionBodyFromCbor(encoded)
	require.ErrorContains(
		t,
		err,
		"voting procedure must be a definite-length CBOR array",
	)
}

func TestConwayTransactionBodyRequiresFieldsAndRejectsEmptyCollections(
	t *testing.T,
) {
	base := map[uint]any{0: []any{}, 1: []any{}, 2: uint64(0)}
	for _, key := range []uint{0, 1, 2} {
		t.Run(fmt.Sprintf("missing_%d", key), func(t *testing.T) {
			fields := maps.Clone(base)
			delete(fields, key)
			encoded, err := cbor.Encode(fields)
			require.NoError(t, err)
			var body ConwayTransactionBody
			require.Error(t, body.UnmarshalCBOR(encoded))
		})
		if key == 0 {
			continue // Conway's input-set decoder already rejects null.
		}
		t.Run(fmt.Sprintf("null_%d", key), func(t *testing.T) {
			fields := maps.Clone(base)
			fields[key] = nil
			encoded, err := cbor.Encode(fields)
			require.NoError(t, err)
			var body ConwayTransactionBody
			require.ErrorContains(
				t,
				body.UnmarshalCBOR(encoded),
				"must not be null",
			)
		})
	}
	for _, key := range []uint{4, 5, 9, 13, 14, 18, 20} {
		t.Run(fmt.Sprintf("empty_%d", key), func(t *testing.T) {
			fields := maps.Clone(base)
			if key == 9 || key == 5 {
				fields[key] = map[uint]any{}
			} else {
				fields[key] = []any{}
			}
			encoded, err := cbor.Encode(fields)
			require.NoError(t, err)
			var body ConwayTransactionBody
			require.Error(t, body.UnmarshalCBOR(encoded))
		})
	}
	for _, key := range []uint{13, 14, 18} {
		t.Run(fmt.Sprintf("tagged_empty_%d", key), func(t *testing.T) {
			fields := maps.Clone(base)
			fields[key] = cbor.Set([]any{})
			encoded, err := cbor.Encode(fields)
			require.NoError(t, err)
			var body ConwayTransactionBody
			require.Error(t, body.UnmarshalCBOR(encoded))
		})
	}
	encoded, err := cbor.Encode(base)
	require.NoError(t, err)
	var body ConwayTransactionBody
	require.NoError(
		t,
		body.UnmarshalCBOR(encoded),
		"present empty outputs are legal",
	)
}

func TestConwayTransactionBodyRequiresPositiveTreasuryDonation(t *testing.T) {
	for _, donation := range []uint64{0, 1, math.MaxUint64} {
		t.Run(fmt.Sprintf("donation_%d", donation), func(t *testing.T) {
			fields := map[uint]any{
				0:  []any{},
				1:  []any{},
				2:  uint64(0),
				22: donation,
			}
			encoded, err := cbor.Encode(fields)
			require.NoError(t, err)
			var body ConwayTransactionBody
			err = body.UnmarshalCBOR(encoded)
			if donation == 0 {
				require.ErrorContains(t, err, "field 22 must be positive")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestConwayTransactionBodyRejectsTaggedOptionalWireType(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		key  uint
		data cbor.RawMessage
		err  string
	}{
		{
			name: "upper bound", key: 3,
			data: cbor.RawMessage{0xd9, 0xd9, 0xf7, 0x01},
			err:  "field 3 must be an unsigned integer",
		},
		{
			name: "validity start", key: 8,
			data: cbor.RawMessage{0xda, 0x00, 0x00, 0xd9, 0xf7, 0x01},
			err:  "field 8 must be an unsigned integer",
		},
		{
			name: "treasury value", key: 21,
			data: cbor.RawMessage{
				0xdb, 0, 0, 0, 0, 0, 0, 0xd9, 0xf7, 0x01,
			},
			err: "field 21 must be an unsigned integer",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			encoded, err := cbor.Encode(map[uint]any{
				0: []any{}, 1: []any{}, 2: uint64(0), tc.key: tc.data,
			})
			require.NoError(t, err)
			var body ConwayTransactionBody
			require.ErrorContains(t, body.UnmarshalCBOR(encoded), tc.err)
		})
	}
}

func TestConwayTransactionBodyRejectsRemovedField(t *testing.T) {
	encoded, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0), 6: []any{},
	})
	require.NoError(t, err)
	var body ConwayTransactionBody
	require.ErrorAs(t, body.UnmarshalCBOR(encoded),
		new(ConwayTransactionBodyFieldError))
}

func TestConwayWitnessSetRejectsPresentEmptyFields(t *testing.T) {
	for _, key := range []uint{0, 1, 2, 3, 4, 5, 6, 7} {
		for _, tagged := range []bool{false, true} {
			name := "untagged"
			var value any = []any{}
			if tagged {
				name = "tagged"
				value = cbor.Set([]any{})
			}
			t.Run(fmt.Sprintf("field_%d/%s", key, name), func(t *testing.T) {
				encoded, err := cbor.Encode(map[uint]any{key: value})
				require.NoError(t, err)
				var witnesses ConwayTransactionWitnessSet
				require.Error(t, witnesses.UnmarshalCBOR(encoded))
			})
		}
	}
}

func TestConwayTransactionBodyUnmarshalCBORCertificateTagRange(t *testing.T) {
	certificates := conwayCertificateFixturesByType(t)
	for certType := common.CertificateTypeStakeRegistration; certType <= common.CertificateTypeUpdateDrep; certType++ {
		certType := certType
		t.Run(fmt.Sprintf("type %d", certType), func(t *testing.T) {
			encoded, err := cbor.Encode(map[uint]any{
				0: []any{}, 1: []any{}, 2: uint64(0),
				4: []any{certificates[certType]},
			})
			require.NoError(t, err)
			var body ConwayTransactionBody
			err = body.UnmarshalCBOR(encoded)
			if certType == common.CertificateTypeGenesisKeyDelegation ||
				certType == common.CertificateTypeMoveInstantaneousRewards {
				require.ErrorContains(
					t,
					err,
					"certificate type is not valid in Conway",
				)
				return
			}
			require.NoError(t, err)
			require.Len(t, body.TxCertificates, 1)
			assert.Equal(t, uint(certType), body.TxCertificates[0].Type)
		})
	}
}

func conwayCertificateFixturesByType(
	t *testing.T,
) map[common.CertificateType]any {
	t.Helper()
	credential := common.Credential{
		CredType: common.CredentialTypeAddrKeyHash,
	}
	poolRegistration := &common.PoolRegistrationCertificate{
		CertType: uint(common.CertificateTypePoolRegistration),
		Margin:   cbor.Rat{Rat: big.NewRat(0, 1)},
	}
	require.NoError(t, poolRegistration.SetRewardAccountCredential(
		credential,
		common.AddressNetworkTestnet,
	))
	return map[common.CertificateType]any{
		common.CertificateTypeStakeRegistration: &common.StakeRegistrationCertificate{
			CertType: uint(common.CertificateTypeStakeRegistration),
		},
		common.CertificateTypeStakeDeregistration: &common.StakeDeregistrationCertificate{
			CertType: uint(common.CertificateTypeStakeDeregistration),
		},
		common.CertificateTypeStakeDelegation: &common.StakeDelegationCertificate{
			CertType:        uint(common.CertificateTypeStakeDelegation),
			StakeCredential: &credential,
		},
		common.CertificateTypePoolRegistration: poolRegistration,
		common.CertificateTypePoolRetirement: &common.PoolRetirementCertificate{
			CertType: uint(common.CertificateTypePoolRetirement),
		},
		common.CertificateTypeGenesisKeyDelegation: &common.GenesisKeyDelegationCertificate{
			CertType: uint(common.CertificateTypeGenesisKeyDelegation),
		},
		common.CertificateTypeMoveInstantaneousRewards: []any{
			uint(common.CertificateTypeMoveInstantaneousRewards),
			[]any{uint(0), uint64(0)},
		},
		common.CertificateTypeRegistration: &common.RegistrationCertificate{
			CertType: uint(common.CertificateTypeRegistration),
		},
		common.CertificateTypeDeregistration: &common.DeregistrationCertificate{
			CertType: uint(common.CertificateTypeDeregistration),
		},
		common.CertificateTypeVoteDelegation: &common.VoteDelegationCertificate{
			CertType: uint(common.CertificateTypeVoteDelegation),
			Drep:     common.Drep{Type: common.DrepTypeAbstain},
		},
		common.CertificateTypeStakeVoteDelegation: &common.StakeVoteDelegationCertificate{
			CertType: uint(common.CertificateTypeStakeVoteDelegation),
			Drep:     common.Drep{Type: common.DrepTypeAbstain},
		},
		common.CertificateTypeStakeRegistrationDelegation: &common.StakeRegistrationDelegationCertificate{
			CertType: uint(common.CertificateTypeStakeRegistrationDelegation),
		},
		common.CertificateTypeVoteRegistrationDelegation: &common.VoteRegistrationDelegationCertificate{
			CertType: uint(common.CertificateTypeVoteRegistrationDelegation),
			Drep:     common.Drep{Type: common.DrepTypeAbstain},
		},
		common.CertificateTypeStakeVoteRegistrationDelegation: &common.StakeVoteRegistrationDelegationCertificate{
			CertType: uint(
				common.CertificateTypeStakeVoteRegistrationDelegation,
			),
			Drep: common.Drep{Type: common.DrepTypeAbstain},
		},
		common.CertificateTypeAuthCommitteeHot: &common.AuthCommitteeHotCertificate{
			CertType: uint(common.CertificateTypeAuthCommitteeHot),
		},
		common.CertificateTypeResignCommitteeCold: &common.ResignCommitteeColdCertificate{
			CertType: uint(common.CertificateTypeResignCommitteeCold),
		},
		common.CertificateTypeRegistrationDrep: &common.RegistrationDrepCertificate{
			CertType: uint(common.CertificateTypeRegistrationDrep),
		},
		common.CertificateTypeDeregistrationDrep: &common.DeregistrationDrepCertificate{
			CertType: uint(common.CertificateTypeDeregistrationDrep),
		},
		common.CertificateTypeUpdateDrep: &common.UpdateDrepCertificate{
			CertType: uint(common.CertificateTypeUpdateDrep),
		},
	}
}

// Transaction taken from https://cexplorer.io/tx/6e6e15e39da0b8283b6c6d10b88b29adcac12e67edcf502c84cd2adb38a68880
// HASH: 6e6e15e39da0b8283b6c6d10b88b29adcac12e67edcf502c84cd2adb38a68880

const conwayTxHex = `84a40081825820b267f34cbf10a995565482742f328537ba4ccc767ea3ec99d4a443b5c71ae70101018182584c82d818584283581c4473be071285b7c1ac840cfaef878d95e078bf67fb859d587d488128a101581e581c5981b261ab5ccd11065b4b22cb3d6ba5938430480014d42742714dfb001a103e5cad1a0afcf06d021a00028ab9031a0b532b80a10081825820ca3554458c006d1ef04f33c13688b06c032d7c80adaf2967a01f1159c8058c65584016ce288ac2aca9ec373f3f84fd3a37c762e0ab244f68b2fd1c59525f24bbd5afc82ccbc67fa3eeeaaa7df2e212eae795b48e7803e6c7ec49b6b14bde6b84550af5f6`

func TestConwayTx_CborRoundTrip_UsingCborEncode(t *testing.T) {
	txHex := strings.TrimSpace(conwayTxHex)
	orig, err := hex.DecodeString(txHex)
	if err != nil {
		t.Fatalf("failed to decode Conway tx hex into CBOR bytes: %v", err)
	}

	var tx ConwayTransaction
	if err := tx.UnmarshalCBOR(orig); err != nil {
		t.Fatalf("failed to unmarshal CBOR into ConwayTransaction: %v", err)
	}

	enc, err := cbor.Encode(tx)
	if err != nil {
		t.Fatalf("failed to encode ConwayTransaction via cbor.Encode: %v", err)
	}
	if len(enc) == 0 {
		t.Fatal("encoded tx CBOR is empty")
	}

	if !bytes.Equal(orig, enc) {
		t.Errorf(
			"CBOR round-trip mismatch\noriginal: %x\nencoded : %x",
			orig,
			enc,
		)

		i := -1
		for j := 0; j < len(orig) && j < len(enc); j++ {
			if orig[j] != enc[j] {
				i = j
				break
			}
		}
		if i != -1 {
			t.Logf(
				"first diff at byte %d: orig=0x%02x enc=0x%02x",
				i,
				orig[i],
				enc[i],
			)
		} else {
			t.Logf("length mismatch: orig=%d enc=%d", len(orig), len(enc))
		}
	}
}

func TestConwayTx_Utxorpc(t *testing.T) {
	txHex := strings.TrimSpace(conwayTxHex)
	txBytes, err := hex.DecodeString(txHex)
	if err != nil {
		t.Fatalf("failed to decode Conway tx hex: %v", err)
	}

	tx, err := NewConwayTransactionFromCbor(txBytes)
	if err != nil {
		t.Fatalf("failed to parse Conway tx: %v", err)
	}

	utxoTx, err := tx.Utxorpc()
	if err != nil {
		t.Fatalf("failed to convert Conway tx to utxorpc: %v", err)
	}

	expHash := tx.Id().Bytes()
	if !bytes.Equal(utxoTx.Hash, expHash) {
		t.Errorf(
			"tx hash mismatch\nexpected: %x\nactual  : %x",
			expHash,
			utxoTx.Hash,
		)
	}

	if got, want := len(utxoTx.Inputs), len(tx.Inputs()); got != want {
		t.Errorf("inputs count mismatch: got %d want %d", got, want)
	}
	if got, want := len(utxoTx.Outputs), len(tx.Outputs()); got != want {
		t.Errorf("outputs count mismatch: got %d want %d", got, want)
	}
}

func TestConwayTransactionBodyRejectsDuplicateTaggedInputs(t *testing.T) {
	input := testConwayShelleyInput()
	bodyCbor, err := cbor.Encode(map[uint]any{
		0: cbor.NewSetType(
			[]shelley.ShelleyTransactionInput{input, input},
			true,
		),
		1: []any{}, 2: uint64(0),
	})
	assert.NoError(t, err)

	var body ConwayTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	assert.ErrorContains(t, err, "duplicate member in set")
}

func TestConwayTransactionBodyRejectsNegativeCurrentTreasuryValue(
	t *testing.T,
) {
	encoded, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0), 21: int64(-1),
	})
	require.NoError(t, err)

	var body ConwayTransactionBody
	require.ErrorContains(
		t,
		body.UnmarshalCBOR(encoded),
		"current treasury value must not be negative",
	)
}

func TestConwayTransactionBodyAcceptsFullWidthCurrentTreasuryValue(
	t *testing.T,
) {
	want := uint64(math.MaxUint64)
	encoded, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0), 21: want,
	})
	require.NoError(t, err)

	var body ConwayTransactionBody
	require.NoError(t, body.UnmarshalCBOR(encoded))
	assert.Equal(t, want, body.TxCurrentTreasuryValue)
	assert.Equal(t, new(big.Int).SetUint64(want), body.CurrentTreasuryValue())

	body.SetCborReference(nil)
	reencoded, err := body.MarshalCBOR()
	require.NoError(t, err)
	var roundTripped ConwayTransactionBody
	require.NoError(t, roundTripped.UnmarshalCBOR(reencoded))
	assert.Equal(t, want, roundTripped.TxCurrentTreasuryValue)
}

func TestConwayRejectsDuplicateUntaggedInputSets(t *testing.T) {
	input := testConwayShelleyInput()
	tests := []struct {
		name  string
		field uint
	}{
		{name: "regular", field: 0},
		{name: "collateral", field: 13},
		{name: "reference", field: 18},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bodyCbor, err := cbor.Encode(map[uint]any{
				0: []any{}, 1: []any{}, 2: uint64(0),
				tt.field: cbor.NewSetType(
					[]shelley.ShelleyTransactionInput{input, input},
					false,
				),
			})
			require.NoError(t, err)

			var body ConwayTransactionBody
			require.ErrorContains(
				t,
				body.UnmarshalCBOR(bodyCbor),
				"duplicate member in set",
			)
		})
	}
}

func TestConwayProposalProceduresSetSemantics(t *testing.T) {
	rewardAccount, err := common.NewAddress(
		"stake_test1uqehkck0lajq8gr28t9uxnuvgcqrc6070x3k9r8048z8y5gssrtvn",
	)
	require.NoError(t, err)
	action := common.InfoGovAction{Type: uint(common.GovActionTypeInfo)}
	procedure := ConwayProposalProcedure{
		PPDeposit:       1_000_000,
		PPRewardAccount: rewardAccount,
		PPGovAction:     ConwayGovAction{Action: &action},
	}

	for _, useTag := range []bool{false, true} {
		t.Run(fmt.Sprintf("duplicate useTag=%t", useTag), func(t *testing.T) {
			bodyCbor, err := cbor.Encode(map[uint]any{
				0: []any{}, 1: []any{}, 2: uint64(0),
				20: cbor.NewSetType(
					[]ConwayProposalProcedure{procedure, procedure},
					useTag,
				),
			})
			require.NoError(t, err)

			var body ConwayTransactionBody
			require.ErrorContains(
				t,
				body.UnmarshalCBOR(bodyCbor),
				"duplicate member in set",
			)
		})
	}

	distinct := procedure
	distinct.PPDeposit++
	bodyCbor, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0),
		20: []ConwayProposalProcedure{procedure, distinct},
	})
	require.NoError(t, err)
	var body ConwayTransactionBody
	require.NoError(t, body.UnmarshalCBOR(bodyCbor))
	require.Len(t, body.TxProposalProcedures, 2)
}

func TestConwayTransactionBodyRejectsDuplicateMultiAssetKeys(t *testing.T) {
	tests := []struct {
		name string
		body []byte
	}{
		{
			name: "mint duplicate policy",
			body: append(
				[]byte{0xa1, 0x09},
				testDuplicatePolicyMultiAssetCbor(0x11)...,
			),
		},
		{
			name: "mint duplicate asset name",
			body: append(
				[]byte{0xa1, 0x09},
				testDuplicateAssetNameMultiAssetCbor(0x22)...,
			),
		},
		{
			name: "output duplicate asset name",
			body: append(
				[]byte{0xa1, 0x01, 0x81},
				testBabbageOutputWithAssetsCbor(
					t,
					testDuplicateAssetNameMultiAssetCbor(0x33),
				)...,
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body ConwayTransactionBody
			err := body.UnmarshalCBOR(withRequiredConwayBodyFields(t, tt.body))
			assert.ErrorContains(t, err, "duplicate map key")
		})
	}
}

func TestConwayTransactionBodyRejectsDuplicateTaggedSetFields(t *testing.T) {
	input := testConwayShelleyInput()
	var signer common.Blake2b224
	signer[0] = 1
	tests := []struct {
		name  string
		field uint
		value any
	}{
		{
			name:  "collateral",
			field: 13,
			value: cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{input, input},
				true,
			),
		},
		{
			name:  "required signers",
			field: 14,
			value: cbor.NewSetType([]common.Blake2b224{signer, signer}, true),
		},
		{
			name:  "reference inputs",
			field: 18,
			value: cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{input, input},
				true,
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bodyCbor, err := cbor.Encode(map[uint]any{
				tt.field: tt.value,
			})
			assert.NoError(t, err)
			bodyCbor = withRequiredConwayBodyFields(t, bodyCbor)

			var body ConwayTransactionBody
			err = body.UnmarshalCBOR(bodyCbor)
			assert.ErrorContains(t, err, "duplicate member in set")
		})
	}
}

// poolRegistrationCertificates returns one pool registration listing the
// given owners.
func poolRegistrationCertificates(
	t *testing.T,
	owners ...common.AddrKeyHash,
) []common.CertificateWrapper {
	t.Helper()
	certificate := &common.PoolRegistrationCertificate{
		CertType:   uint(common.CertificateTypePoolRegistration),
		Margin:     cbor.Rat{Rat: big.NewRat(0, 1)},
		PoolOwners: owners,
	}
	require.NoError(t, certificate.SetRewardAccountCredential(
		common.Credential{CredType: common.CredentialTypeAddrKeyHash},
		common.AddressNetworkTestnet,
	))
	return []common.CertificateWrapper{{
		Type:        uint(common.CertificateTypePoolRegistration),
		Certificate: certificate,
	}}
}

func TestConwayTransactionBodyRejectsDuplicatePoolOwners(t *testing.T) {
	t.Parallel()
	var first, second common.AddrKeyHash
	first[0] = 1
	second[0] = 2
	newBody := func(owners ...common.AddrKeyHash) ConwayTransactionBody {
		return ConwayTransactionBody{
			TxInputs:       NewConwayTransactionInputSet(nil),
			TxOutputs:      []babbage.BabbageTransactionOutput{},
			TxCertificates: poolRegistrationCertificates(t, owners...),
		}
	}
	// The encoder refuses a repeated owner, so build the wire bytes from a
	// body with distinct owners and overwrite the second owner.
	encoded, err := cbor.Encode(newBody(first, second))
	require.NoError(t, err)
	require.Equal(t, 1, bytes.Count(encoded, second[:]))
	encoded = bytes.Replace(encoded, second[:], first[:], 1)

	var decoded ConwayTransactionBody
	decodeErr := decoded.UnmarshalCBOR(encoded)
	require.ErrorContains(t, decodeErr, "duplicate owner")

	dupBody := newBody(first, first)
	_, encodeErr := dupBody.MarshalCBOR()
	require.ErrorContains(t, encodeErr, "contains duplicate owner "+first.String())
	require.ErrorContains(
		t,
		decodeErr,
		"pool registration certificate 0 contains duplicate owner "+first.String(),
	)
	require.ErrorContains(
		t,
		encodeErr,
		"pool registration certificate 0 contains duplicate owner "+first.String(),
	)

	valid := newBody(first, second)
	validCbor, err := valid.MarshalCBOR()
	require.NoError(t, err)
	var roundTrip ConwayTransactionBody
	require.NoError(t, roundTrip.UnmarshalCBOR(validCbor))
}

func TestConwayTransactionBodyEncodesOrderedSetsWithTag258(t *testing.T) {
	firstCredential := common.Credential{
		Credential: common.CredentialHash{0x01},
	}
	secondCredential := common.Credential{
		Credential: common.CredentialHash{0x02},
	}
	addressBytes := make([]byte, 29)
	addressBytes[0] = 0xe0
	rewardAccount, err := common.NewAddressFromBytes(addressBytes)
	require.NoError(t, err)
	body := ConwayTransactionBody{
		TxInputs:  NewConwayTransactionInputSet(nil),
		TxOutputs: []babbage.BabbageTransactionOutput{},
		TxCertificates: []common.CertificateWrapper{
			{
				Type: uint(common.CertificateTypeStakeRegistration),
				Certificate: &common.StakeRegistrationCertificate{
					CertType: uint(
						common.CertificateTypeStakeRegistration,
					),
					StakeCredential: firstCredential,
				},
			},
			{
				Type: uint(common.CertificateTypeStakeDeregistration),
				Certificate: &common.StakeDeregistrationCertificate{
					CertType: uint(
						common.CertificateTypeStakeDeregistration,
					),
					StakeCredential: secondCredential,
				},
			},
		},
		TxProposalProcedures: []ConwayProposalProcedure{
			{
				PPDeposit:       1,
				PPRewardAccount: rewardAccount,
				PPGovAction: ConwayGovAction{
					Type: uint(common.GovActionTypeInfo),
					Action: &common.InfoGovAction{
						Type: uint(common.GovActionTypeInfo),
					},
				},
				PPAnchor: common.GovAnchor{Url: "first"},
			},
			{
				PPDeposit:       2,
				PPRewardAccount: rewardAccount,
				PPGovAction: ConwayGovAction{
					Type: uint(common.GovActionTypeInfo),
					Action: &common.InfoGovAction{
						Type: uint(common.GovActionTypeInfo),
					},
				},
				PPAnchor: common.GovAnchor{Url: "second"},
			},
		},
	}

	encoded, err := cbor.Encode(body)
	require.NoError(t, err)
	var bodyFields map[uint]cbor.RawMessage
	_, err = cbor.DecodeLedgerMap(encoded, &bodyFields)
	require.NoError(t, err)

	wantCertificates := cbor.NewSetType(body.TxCertificates, true)
	wantCertificatesCBOR, err := cbor.Encode(&wantCertificates)
	require.NoError(t, err)
	assert.Equal(t, wantCertificatesCBOR, []byte(bodyFields[4]))
	wantProposals := cbor.NewSetType(body.TxProposalProcedures, true)
	wantProposalsCBOR, err := cbor.Encode(&wantProposals)
	require.NoError(t, err)
	assert.Equal(t, wantProposalsCBOR, []byte(bodyFields[20]))
	assert.NotContains(t, bodyFields, uint(19))
}

func TestConwayTransactionBodySetsUseIndefiniteArraysAbove23(t *testing.T) {
	rewardAccount, err := common.NewAddress(
		"stake_test1uqehkck0lajq8gr28t9uxnuvgcqrc6070x3k9r8048z8y5gssrtvn",
	)
	require.NoError(t, err)
	action := common.InfoGovAction{Type: uint(common.GovActionTypeInfo)}

	certificates := make([]common.CertificateWrapper, 24)
	proposals := make([]ConwayProposalProcedure, 24)
	for i := range 24 {
		credential := common.Credential{
			CredType: common.CredentialTypeAddrKeyHash,
		}
		credential.Credential[0] = byte(i + 1)
		certificates[i] = common.CertificateWrapper{
			Type: uint(common.CertificateTypeStakeRegistration),
			Certificate: &common.StakeRegistrationCertificate{
				CertType:        uint(common.CertificateTypeStakeRegistration),
				StakeCredential: credential,
			},
		}
		proposals[i] = ConwayProposalProcedure{
			PPDeposit:       uint64(i + 1),
			PPRewardAccount: rewardAccount,
			PPGovAction:     ConwayGovAction{Action: &action},
			PPAnchor: common.GovAnchor{
				Url: fmt.Sprintf("proposal-%d", i),
			},
		}
	}
	body := ConwayTransactionBody{
		TxInputs:             NewConwayTransactionInputSet(nil),
		TxOutputs:            []babbage.BabbageTransactionOutput{},
		TxFee:                0,
		TxCertificates:       certificates,
		TxProposalProcedures: proposals,
	}

	encoded, err := cbor.Encode(body)
	require.NoError(t, err)
	var bodyFields map[uint]cbor.RawMessage
	_, err = cbor.DecodeLedgerMap(encoded, &bodyFields)
	require.NoError(t, err)
	encodeOSet := func(members []any) []byte {
		t.Helper()
		set := []byte{0xd9, 0x01, 0x02, 0x9f}
		for _, member := range members {
			encodedMember, encodeErr := cbor.Encode(member)
			require.NoError(t, encodeErr)
			set = append(set, encodedMember...)
		}
		return append(set, 0xff)
	}
	certificateMembers := make([]any, len(certificates))
	for i := range certificates {
		certificateMembers[i] = certificates[i]
	}
	proposalMembers := make([]any, len(proposals))
	for i := range proposals {
		proposalMembers[i] = proposals[i]
	}
	require.Equal(t, encodeOSet(certificateMembers), []byte(bodyFields[4]))
	require.Equal(t, encodeOSet(proposalMembers), []byte(bodyFields[20]))
}

// Conway (protocol versions 9-11) tolerates duplicate vkey witnesses:
// cardano-ledger decodes them via Set.fromList and only begins rejecting
// duplicates at protocol version 12 (Dijkstra). Rejecting at decode in Conway
// wrongly rejects valid historical blocks (issue #1853).
func TestConwayWitnessSetToleratesDuplicateTaggedVkeyWitness(t *testing.T) {
	witness := []byte{0x82, 0x58, common.Blake2b256Size}
	witness = append(
		witness,
		bytes.Repeat([]byte{0x01}, common.Blake2b256Size)...)
	witness = append(witness, 0x58, 0x40)
	witness = append(witness, bytes.Repeat([]byte{0x02}, 64)...)
	dupCbor := []byte{0xa1, 0x00, 0xd9, 0x01, 0x02, 0x82}
	dupCbor = append(dupCbor, witness...)
	dupCbor = append(dupCbor, witness...)

	var ws ConwayTransactionWitnessSet
	err := ws.UnmarshalCBOR(dupCbor)
	assert.NoError(
		t,
		err,
		"Conway must tolerate duplicate vkey witnesses (dedup at decode, matching cardano-ledger pv 9-11)",
	)
}

func TestConwayWitnessSetToleratesDuplicateTaggedWitnessSetFields(
	t *testing.T,
) {
	tests := []struct {
		name   string
		field  byte
		member []byte
	}{
		{
			name:  "bootstrap witnesses",
			field: 0x02,
			member: func() []byte {
				encoded := []byte{0x84, 0x58, common.Blake2b256Size}
				encoded = append(
					encoded,
					bytes.Repeat([]byte{0x01}, common.Blake2b256Size)...)
				encoded = append(encoded, 0x58, 0x40)
				encoded = append(encoded, bytes.Repeat([]byte{0x02}, 64)...)
				encoded = append(encoded, 0x58, common.Blake2b256Size)
				encoded = append(
					encoded,
					bytes.Repeat([]byte{0x03}, common.Blake2b256Size)...)
				encoded = append(encoded, 0x40)
				return encoded
			}(),
		},
		{
			name:  "native scripts",
			field: 0x01,
			member: append(
				[]byte{0x82, 0x00, 0x58, common.Blake2b224Size},
				make([]byte, common.Blake2b224Size)...,
			), // pubkey script
		},
		{
			name:   "plutus data",
			field:  0x04,
			member: []byte{0x00}, // integer datum
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ws ConwayTransactionWitnessSet
			err := ws.UnmarshalCBOR(
				duplicateTaggedWitnessSetFieldCbor(tt.field, tt.member),
			)
			assert.NoError(t, err)
		})
	}
}

func TestConwayWitnessSetRejectsEveryPresentEmptyField(t *testing.T) {
	// The empty witness map remains valid, including one encoded from a
	// programmatically constructed zero-value witness set.
	var absent ConwayTransactionWitnessSet
	require.NoError(t, absent.UnmarshalCBOR([]byte{0xa0}))
	zeroValueCBOR, err := cbor.Encode(ConwayTransactionWitnessSet{})
	require.NoError(t, err)
	require.NoError(t, absent.UnmarshalCBOR(zeroValueCBOR))

	for key := uint(0); key <= 7; key++ {
		values := [][]byte{
			{0x80},                   // untagged empty array
			{0xd9, 0x01, 0x02, 0x80}, // tagged empty set
		}
		if key == 5 {
			values = append(values, []byte{0xa0}) // empty redeemer map
		}
		for _, value := range values {
			wire, encodeErr := cbor.Encode(map[uint]cbor.RawMessage{
				key: value,
			})
			require.NoError(t, encodeErr)
			var witnesses ConwayTransactionWitnessSet
			require.ErrorContains(
				t,
				witnesses.UnmarshalCBOR(wire),
				"must not be empty",
				"empty field %d with value %x", key, value,
			)
		}
	}

	// An explicitly present, non-empty datum set remains valid.
	valid, err := cbor.Encode(map[uint]cbor.RawMessage{
		4: {0x81, 0x01},
	})
	require.NoError(t, err)
	var witnesses ConwayTransactionWitnessSet
	require.NoError(t, witnesses.UnmarshalCBOR(valid))
}

// Plutus script sets reject duplicates from protocol version 9 (cardano-ledger
// scriptDecoderV9), so Conway must still reject them at decode.
func TestConwayWitnessSetRejectsDuplicateTaggedPlutusV1Script(t *testing.T) {
	dupCbor := []byte{
		0xa1,             // map(1)
		0x03,             // key: 3  (WsPlutusV1Scripts field)
		0xd9, 0x01, 0x02, // tag(258) - CBOR set
		0x82,       // array(2)
		0x41, 0x01, // PlutusV1Script [0x01]
		0x41, 0x01, // duplicate
	}

	var ws ConwayTransactionWitnessSet
	err := ws.UnmarshalCBOR(dupCbor)
	assert.ErrorContains(t, err, "duplicate member in set")
}

func TestConwayWitnessSetRejectsDuplicateTaggedPlutusV2AndV3Scripts(
	t *testing.T,
) {
	tests := []struct {
		name  string
		field byte
	}{
		{name: "Plutus V2", field: 0x06},
		{name: "Plutus V3", field: 0x07},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ws ConwayTransactionWitnessSet
			err := ws.UnmarshalCBOR(
				duplicateTaggedWitnessSetFieldCbor(
					tt.field,
					[]byte{0x41, 0x01},
				),
			)
			assert.ErrorContains(t, err, "duplicate member in set")
		})
	}
}

func duplicateTaggedWitnessSetFieldCbor(field byte, member []byte) []byte {
	ret := []byte{
		0xa1,             // map(1)
		field,            // witness set field key
		0xd9, 0x01, 0x02, // tag(258) - CBOR set
		0x82, // array(2)
	}
	ret = append(ret, member...)
	ret = append(ret, member...)
	return ret
}

func testConwayShelleyInput() shelley.ShelleyTransactionInput {
	var txId common.Blake2b256
	txId[0] = 1
	return shelley.ShelleyTransactionInput{
		TxId:        txId,
		OutputIndex: 0,
	}
}

func withRequiredConwayBodyFields(t *testing.T, encoded []byte) []byte {
	t.Helper()
	fields := make(map[uint]cbor.RawMessage)
	_, err := cbor.Decode(encoded, &fields)
	require.NoError(t, err)
	for key, value := range map[uint]any{0: []any{}, 1: []any{}, 2: uint64(0)} {
		if _, ok := fields[key]; ok {
			continue
		}
		fields[key], err = cbor.Encode(value)
		require.NoError(t, err)
	}
	encoded, err = cbor.Encode(fields)
	require.NoError(t, err)
	return encoded
}

func testDuplicatePolicyMultiAssetCbor(policyByte byte) []byte {
	policy := bytes.Repeat([]byte{policyByte}, common.Blake2b224Size)
	ret := []byte{0xa2, 0x58, 0x1c}
	ret = append(ret, policy...)
	ret = append(ret, 0xa1, 0x41, 0xaa, 0x01, 0x58, 0x1c)
	ret = append(ret, policy...)
	ret = append(ret, 0xa1, 0x41, 0xbb, 0x02)
	return ret
}

func testDuplicateAssetNameMultiAssetCbor(policyByte byte) []byte {
	policy := bytes.Repeat([]byte{policyByte}, common.Blake2b224Size)
	ret := []byte{0xa1, 0x58, 0x1c}
	ret = append(ret, policy...)
	ret = append(ret, 0xa2, 0x41, 0xcc, 0x01, 0x41, 0xcc, 0x09)
	return ret
}

func testBabbageOutputWithAssetsCbor(t *testing.T, assets []byte) []byte {
	t.Helper()
	addr, err := common.NewAddressFromBytes(
		test.DecodeHexString(
			"40000000000000000000000000000000000000000000000000000000008198bd431b03",
		),
	)
	assert.NoError(t, err)
	addrCbor, err := cbor.Encode(addr)
	assert.NoError(t, err)

	ret := []byte{0xa2, 0x00}
	ret = append(ret, addrCbor...)
	ret = append(ret, 0x01, 0x82, 0x01)
	ret = append(ret, assets...)
	return ret
}

func TestConwayTx_WithReferenceInputs_CborRoundTrip(t *testing.T) {
	// Test CBOR round-trip for transactions with reference inputs (CIP-0031)

	// Create a transaction with reference inputs
	tx := &ConwayTransaction{}
	tx.Body.TxInputs = NewConwayTransactionInputSet(
		[]shelley.ShelleyTransactionInput{
			shelley.MustNewShelleyTransactionInput(
				"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				0,
			),
		},
	)
	tx.Body.TxReferenceInputs = cbor.NewSetType(
		[]shelley.ShelleyTransactionInput{
			shelley.MustNewShelleyTransactionInput(
				"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				1,
			),
		},
		false,
	)
	tx.Body.TxOutputs = []babbage.BabbageTransactionOutput{
		{
			OutputAddress: func() common.Address {
				addr, _ := common.NewAddressFromBytes(
					test.DecodeHexString(
						"40000000000000000000000000000000000000000000000000000000008198bd431b03",
					),
				)
				return addr
			}(),
			OutputAmount: mary.MaryTransactionOutputValue{
				Amount: 1000000,
			},
		},
	}
	tx.Body.TxFee = 1000
	tx.Body.Ttl = 1000000

	// Encode to CBOR
	cborData, err := cbor.Encode(tx)
	assert.NoError(t, err)
	assert.NotEmpty(t, cborData)

	// Decode back from CBOR
	var decoded ConwayTransaction
	_, err = cbor.Decode(cborData, &decoded)
	assert.NoError(t, err)

	// Verify reference inputs are preserved
	refInputs := decoded.Body.TxReferenceInputs.Items()
	assert.Len(t, refInputs, 1)
	refInput := refInputs[0]
	assert.Equal(
		t,
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		hex.EncodeToString(refInput.Id().Bytes()),
	)
	assert.Equal(t, uint32(1), refInput.Index())

	// Verify byte-identical round-trip
	reEncoded, err := cbor.Encode(&decoded)
	assert.NoError(t, err)
	assert.Equal(
		t,
		cborData,
		reEncoded,
		"CBOR round-trip should be byte-identical",
	)
}

func TestConwayTx_WithReferenceScripts_CborRoundTrip(t *testing.T) {
	// Test CBOR round-trip for transactions with reference scripts (CIP-0033)

	// Create a transaction with reference scripts in outputs
	tx := &ConwayTransaction{}
	tx.Body.TxInputs = NewConwayTransactionInputSet(
		[]shelley.ShelleyTransactionInput{
			shelley.MustNewShelleyTransactionInput(
				"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				0,
			),
		},
	)
	tx.Body.TxOutputs = []babbage.BabbageTransactionOutput{
		{
			OutputAddress: func() common.Address {
				addr, _ := common.NewAddressFromBytes(
					test.DecodeHexString(
						"40000000000000000000000000000000000000000000000000000000008198bd431b03",
					),
				)
				return addr
			}(),
			OutputAmount: mary.MaryTransactionOutputValue{
				Amount: 1000000,
			},
			// Include a reference script (CIP-0033)
			TxOutScriptRef: &common.ScriptRef{
				Type:   1, // PlutusV1
				Script: &common.PlutusV1Script{0x01, 0x02, 0x03, 0x04},
			},
		},
	}
	tx.Body.TxFee = 1000
	tx.Body.Ttl = 1000000

	// Encode to CBOR
	cborData, err := cbor.Encode(tx)
	assert.NoError(t, err)
	assert.NotEmpty(t, cborData)

	// Decode back from CBOR
	var decoded ConwayTransaction
	_, err = cbor.Decode(cborData, &decoded)
	assert.NoError(t, err)

	// Verify reference script is preserved
	assert.Len(t, decoded.Body.TxOutputs, 1)
	output := decoded.Body.TxOutputs[0]
	assert.NotNil(t, output.TxOutScriptRef)
	assert.Equal(t, uint(1), output.TxOutScriptRef.Type)
	if plutusScript, ok := output.TxOutScriptRef.Script.(common.PlutusV1Script); ok {
		expectedScript := common.PlutusV1Script{0x01, 0x02, 0x03, 0x04}
		assert.Equal(t, expectedScript, plutusScript)
	} else {
		t.Fatalf("expected PlutusV1Script, got %T", output.TxOutScriptRef.Script)
	}

	// Verify byte-identical round-trip
	reEncoded, err := cbor.Encode(&decoded)
	assert.NoError(t, err)
	assert.Equal(
		t,
		cborData,
		reEncoded,
		"CBOR round-trip should be byte-identical",
	)
}

// TestConwayRedeemersDuplicateKeyLenient verifies that a Redeemers map carrying
// a duplicate (tag, index) key — which cardano-node accepts and strict decoding
// rejects — is decoded leniently (last-wins) instead of failing the block.
// See gouroboros #1860.
func TestConwayRedeemersDuplicateKeyLenient(t *testing.T) {
	// Redeemers map with two entries under the same key [Spend(0), index 0]:
	//   { [0,0]: [0,[1,2]], [0,0]: [0,[3,4]] }
	// Plutus data is the bare integer 0; the value's second element is
	// ExUnits [mem, steps].
	dupCbor := []byte{
		0xA2,             // map(2)
		0x82, 0x00, 0x00, // key [Spend, 0]
		0x82, 0x00, 0x82, 0x01, 0x02, // value [datum=0, exUnits=[1,2]]
		0x82, 0x00, 0x00, // key [Spend, 0] (duplicate)
		0x82, 0x00, 0x82, 0x03, 0x04, // value [datum=0, exUnits=[3,4]]
	}
	// Strict decode rejects the duplicate key (the pre-fix behavior that
	// wedged preview sync).
	var strict map[common.RedeemerKey]common.RedeemerValue
	_, strictErr := cbor.Decode(dupCbor, &strict)
	assert.Error(t, strictErr)
	assert.True(
		t,
		cbor.IsDuplicateMapKeyError(strictErr),
		"expected a duplicate-map-key error, got %v",
		strictErr,
	)
	// ConwayRedeemers decodes it, keeping the last value for the duplicate key.
	var r ConwayRedeemers
	require.NoError(t, r.UnmarshalCBOR(dupCbor))
	key := common.RedeemerKey{Tag: common.RedeemerTagSpend, Index: 0}
	assert.Len(t, r.Redeemers, 1)
	assert.Equal(
		t,
		common.ExUnits{Memory: 3, Steps: 4},
		r.Redeemers[key].ExUnits,
		"duplicate key should resolve last-wins",
	)
}

func TestConwayTransactionBodyMarshalRejectsDuplicateWithdrawalAccounts(t *testing.T) {
	t.Parallel()
	newAccount := func(last byte) *common.Address {
		raw := make([]byte, 29)
		raw[0] = 0xe0
		raw[28] = last
		addr, err := common.NewAddressFromBytes(raw)
		require.NoError(t, err)
		return &addr
	}
	newBody := func(first, second byte) ConwayTransactionBody {
		return ConwayTransactionBody{
			TxInputs:  NewConwayTransactionInputSet(nil),
			TxOutputs: []babbage.BabbageTransactionOutput{},
			TxWithdrawals: map[*common.Address]uint64{
				newAccount(first):  1,
				newAccount(second): 2,
			},
		}
	}
	valid := newBody(1, 2)
	encoded, err := valid.MarshalCBOR()
	require.NoError(t, err)
	var decoded ConwayTransactionBody
	require.NoError(t, decoded.UnmarshalCBOR(encoded))

	dup := newBody(1, 1)
	_, err = dup.MarshalCBOR()
	require.ErrorContains(t, err, "duplicate withdrawal reward account")
}

func TestConwayTransactionBodyMarshalValueFormAndTypedNilCertificates(t *testing.T) {
	t.Parallel()
	valueCert := func(last byte) common.CertificateWrapper {
		return common.CertificateWrapper{
			Type: uint(common.CertificateTypeRegistration),
			Certificate: common.RegistrationCertificate{
				CertType: uint(common.CertificateTypeRegistration),
				StakeCredential: common.Credential{
					CredType: common.CredentialTypeAddrKeyHash,
					Credential: common.NewBlake2b224(
						append(make([]byte, 27), last),
					),
				},
				Amount: 2_000_000,
			},
		}
	}
	newBody := func(certs ...common.CertificateWrapper) ConwayTransactionBody {
		return ConwayTransactionBody{
			TxInputs:       NewConwayTransactionInputSet(nil),
			TxOutputs:      []babbage.BabbageTransactionOutput{},
			TxCertificates: certs,
		}
	}
	valid := newBody(valueCert(1), valueCert(2))
	_, err := valid.MarshalCBOR()
	require.NoError(t, err)

	bad := newBody(valueCert(1), common.CertificateWrapper{
		Type:        uint(common.CertificateTypeRegistration),
		Certificate: (*common.RegistrationCertificate)(nil),
	})
	_, err = bad.MarshalCBOR()
	require.Error(t, err)
}
