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
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/require"
)

func testPlutusInteger(v int64) data.PlutusData {
	return data.NewInteger(big.NewInt(v))
}

func TestDijkstraTransactionBodiesUnmarshalCBORCertificateTypes(t *testing.T) {
	decoders := []struct {
		name   string
		decode func([]byte) ([]common.CertificateWrapper, error)
	}{
		{
			name: "top level",
			decode: func(encoded []byte) ([]common.CertificateWrapper, error) {
				var body DijkstraTransactionBody
				err := body.UnmarshalCBOR(encoded)
				return body.TxCertificates, err
			},
		},
		{
			name: "sub transaction",
			decode: func(encoded []byte) ([]common.CertificateWrapper, error) {
				var body DijkstraSubTransactionBody
				err := body.UnmarshalCBOR(encoded)
				return body.TxCertificates, err
			},
		},
	}
	certificates := certificateFixturesByType(t)
	testCases := make([]struct {
		name     string
		certType common.CertificateType
		wantErr  bool
	}, 0, len(certificates))
	for certType := common.CertificateTypeStakeRegistration; certType <= common.CertificateTypeUpdateDrep; certType++ {
		testCases = append(testCases, struct {
			name     string
			certType common.CertificateType
			wantErr  bool
		}{
			name:     fmt.Sprintf("type %d", certType),
			certType: certType,
			wantErr: certType <= common.CertificateTypeStakeDeregistration ||
				certType == common.CertificateTypeGenesisKeyDelegation ||
				certType == common.CertificateTypeMoveInstantaneousRewards,
		})
	}

	for _, decoder := range decoders {
		t.Run(decoder.name, func(t *testing.T) {
			for _, tc := range testCases {
				t.Run(tc.name, func(t *testing.T) {
					encoded, err := cbor.Encode(map[uint]any{
						0: []any{}, 1: []any{},
						4: []any{certificates[tc.certType]},
					})
					if decoder.name == "top level" {
						var fields map[uint]any
						_, err = cbor.Decode(encoded, &fields)
						require.NoError(t, err)
						fields[2] = uint64(0)
						encoded, err = cbor.Encode(fields)
					}
					require.NoError(t, err)

					certificates, err := decoder.decode(encoded)
					if tc.wantErr {
						require.ErrorContains(
							t,
							err,
							"certificate type is not valid in Dijkstra",
						)
						return
					}
					require.NoError(t, err)
					require.Len(t, certificates, 1)
					require.Equal(
						t,
						uint(tc.certType),
						certificates[0].Type,
					)
				})
			}
		})
	}
}

func TestDijkstraObserveRedeemerRoundTrip(t *testing.T) {
	redeemerMap := map[common.RedeemerKey]any{
		{Tag: common.RedeemerTagObserve, Index: 2}: []any{
			uint64(0),
			[]uint64{0, 0},
		},
	}
	encoded, err := cbor.Encode(redeemerMap)
	require.NoError(t, err)

	var decoded DijkstraRedeemers
	err = decoded.UnmarshalCBOR(encoded)
	require.NoError(t, err)
	require.Contains(t, decoded.Redeemers, common.RedeemerKey{
		Tag:   common.RedeemerTagGuarding,
		Index: 2,
	})
	roundTrip, err := decoded.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, encoded, roundTrip)

	witnessSetCBOR, err := cbor.Encode(map[uint]cbor.RawMessage{
		5: cbor.RawMessage(encoded),
	})
	require.NoError(t, err)
	var witnessSet DijkstraTransactionWitnessSet
	err = witnessSet.UnmarshalCBOR(witnessSetCBOR)
	require.NoError(t, err)
	require.Contains(t, witnessSet.WsRedeemers.Redeemers, common.RedeemerKey{
		Tag:   common.RedeemerTagObserve,
		Index: 2,
	})

	unsupported, err := cbor.Encode(map[uint]any{
		5: map[common.RedeemerKey]any{
			{Tag: common.RedeemerTag(7)}: []any{uint64(0), []uint64{0, 0}},
		},
	})
	require.NoError(t, err)
	err = witnessSet.UnmarshalCBOR(unsupported)
	require.ErrorContains(t, err, "unsupported redeemer tag 7")
}

func TestDijkstraTransactionBodiesRequireFieldsAndRejectEmptyCollections(
	t *testing.T,
) {
	testCases := []struct {
		name     string
		required []uint
		empty    []uint
		decode   func([]byte) error
	}{
		{
			name:     "top-level",
			required: []uint{0, 1, 2},
			empty:    []uint{4, 5, 13, 18, 20},
			decode: func(encoded []byte) error {
				return new(DijkstraTransactionBody).UnmarshalCBOR(encoded)
			},
		},
		{
			name:     "sub-transaction",
			required: []uint{0, 1},
			empty:    []uint{4, 5, 18, 20},
			decode: func(encoded []byte) error {
				return new(DijkstraSubTransactionBody).UnmarshalCBOR(encoded)
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			base := map[uint]any{0: []any{}, 1: []any{}}
			if tc.name == "top-level" {
				base[2] = uint64(0)
			}
			for _, key := range tc.required {
				t.Run(fmt.Sprintf("missing_%d", key), func(t *testing.T) {
					fields := make(map[uint]any, len(base))
					for k, v := range base {
						fields[k] = v
					}
					delete(fields, key)
					encoded, err := cbor.Encode(fields)
					require.NoError(t, err)
					require.Error(t, tc.decode(encoded))
				})
				if key == 0 {
					continue // The input-set decoder already rejects null.
				}
				t.Run(fmt.Sprintf("null_%d", key), func(t *testing.T) {
					fields := make(map[uint]any, len(base))
					for k, v := range base {
						fields[k] = v
					}
					fields[key] = nil
					encoded, err := cbor.Encode(fields)
					require.NoError(t, err)
					require.ErrorContains(
						t,
						tc.decode(encoded),
						"must not be null",
					)
				})
			}
			for _, key := range tc.empty {
				t.Run(fmt.Sprintf("empty_%d", key), func(t *testing.T) {
					fields := make(map[uint]any, len(base)+1)
					for k, v := range base {
						fields[k] = v
					}
					if key == 5 {
						fields[key] = map[uint]any{}
					} else {
						fields[key] = []any{}
					}
					encoded, err := cbor.Encode(fields)
					require.NoError(t, err)
					require.Error(t, tc.decode(encoded))
				})
			}
			for _, key := range []uint{13, 18} {
				if tc.name != "top-level" && key == 13 {
					continue
				}
				t.Run(fmt.Sprintf("tagged_empty_%d", key), func(t *testing.T) {
					fields := make(map[uint]any, len(base)+1)
					for k, v := range base {
						fields[k] = v
					}
					fields[key] = cbor.Set([]any{})
					encoded, err := cbor.Encode(fields)
					require.NoError(t, err)
					require.Error(t, tc.decode(encoded))
				})
			}
			encoded, err := cbor.Encode(base)
			require.NoError(t, err)
			require.NoError(
				t,
				tc.decode(encoded),
				"present empty outputs are legal",
			)
		})
	}
}

func TestDijkstraTransactionBodiesRequirePositiveTreasuryDonation(
	t *testing.T,
) {
	for _, tc := range []struct {
		name   string
		fields map[uint]any
		decode func([]byte) error
	}{
		{
			name:   "top-level",
			fields: map[uint]any{0: []any{}, 1: []any{}, 2: uint64(0)},
			decode: func(encoded []byte) error {
				return new(DijkstraTransactionBody).UnmarshalCBOR(encoded)
			},
		},
		{
			name:   "subtransaction",
			fields: map[uint]any{0: []any{}, 1: []any{}},
			decode: func(encoded []byte) error {
				return new(DijkstraSubTransactionBody).UnmarshalCBOR(encoded)
			},
		},
	} {
		for _, donation := range []uint64{0, 1, math.MaxUint64} {
			t.Run(
				fmt.Sprintf("%s/donation_%d", tc.name, donation),
				func(t *testing.T) {
					fields := make(map[uint]any, len(tc.fields)+1)
					for key, value := range tc.fields {
						fields[key] = value
					}
					fields[22] = donation
					encoded, err := cbor.Encode(fields)
					require.NoError(t, err)
					err = tc.decode(encoded)
					if donation == 0 {
						require.ErrorContains(
							t,
							err,
							"field 22 must be positive",
						)
					} else {
						require.NoError(t, err)
					}
				},
			)
		}
	}
}

func TestDijkstraWitnessSetRejectsEmptyFields(t *testing.T) {
	t.Parallel()
	for _, key := range []uint{0, 1, 2, 3, 4, 6, 7, 8} {
		for _, tagged := range []bool{false, true} {
			value := any([]any{})
			if tagged {
				value = cbor.Set([]any{})
			}
			t.Run(
				fmt.Sprintf("empty_%d/tagged_%t", key, tagged),
				func(t *testing.T) {
					t.Parallel()
					encoded, err := cbor.Encode(map[uint]any{key: value})
					require.NoError(t, err)
					var witnesses DijkstraTransactionWitnessSet
					require.Error(t, witnesses.UnmarshalCBOR(encoded))
				},
			)
		}
	}
	encoded, err := cbor.Encode(map[uint]any{5: map[uint]any{}})
	require.NoError(t, err)
	var witnesses DijkstraTransactionWitnessSet
	require.ErrorContains(
		t,
		witnesses.UnmarshalCBOR(encoded),
		"must not be empty",
	)
}

func TestDijkstraWitnessSetDecodesPlutusV4ScriptsAtKey8(t *testing.T) {
	t.Parallel()
	script := common.PlutusV4Script{0x41, 0x00}
	for _, value := range []any{
		[]any{script},
		cbor.Set([]any{script}),
	} {
		encoded, err := cbor.Encode(map[uint]any{8: value})
		require.NoError(t, err)
		var witnesses DijkstraTransactionWitnessSet
		require.NoError(t, witnesses.UnmarshalCBOR(encoded))
		require.Equal(
			t,
			[]common.PlutusV4Script{script},
			witnesses.PlutusV4Scripts(),
		)
		require.Equal(t, encoded, witnesses.Cbor())
		reencoded, err := cbor.Encode(witnesses)
		require.NoError(t, err)
		require.Equal(t, encoded, reencoded)
	}
}

func TestDijkstraWitnessSetRejectsDuplicatePlutusV4Scripts(t *testing.T) {
	t.Parallel()
	script := common.PlutusV4Script{0x41, 0x00}
	for _, value := range []any{
		[]any{script, script},
		cbor.Set([]any{script, script}),
	} {
		encoded, err := cbor.Encode(map[uint]any{8: value})
		require.NoError(t, err)
		var witnesses DijkstraTransactionWitnessSet
		require.ErrorContains(
			t,
			witnesses.UnmarshalCBOR(encoded),
			"duplicate member in set",
		)
	}
}

func TestDijkstraWitnessSetEncodesPlutusV4ScriptsAtKey8(t *testing.T) {
	t.Parallel()
	script := common.PlutusV4Script{0x41, 0x00}
	for _, tagged := range []bool{false, true} {
		constructed := DijkstraTransactionWitnessSet{
			WsPlutusV4Scripts: cbor.NewSetType(
				[]common.PlutusV4Script{script},
				tagged,
			),
		}
		encoded, err := cbor.Encode(constructed)
		require.NoError(t, err)
		var fields map[uint]cbor.RawMessage
		_, err = cbor.Decode(encoded, &fields)
		require.NoError(t, err)
		require.Len(t, fields, 1)
		require.Contains(t, fields, uint(8))
		var decoded DijkstraTransactionWitnessSet
		require.NoError(t, decoded.UnmarshalCBOR(encoded))
		require.Equal(
			t,
			[]common.PlutusV4Script{script},
			decoded.PlutusV4Scripts(),
		)
	}
}

func TestDijkstraTransactionRoundTripsPlutusV4Witnesses(t *testing.T) {
	t.Parallel()
	script := common.PlutusV4Script{0x41, 0x00}
	bodyWire, err := cbor.Encode(map[uint]any{
		0: cbor.NewSetType([]any{}, false),
		1: []any{},
		2: uint64(0),
	})
	require.NoError(t, err)
	witnessWire, err := cbor.Encode(map[uint]any{8: cbor.Set([]any{script})})
	require.NoError(t, err)
	txWire, err := cbor.Encode([]any{
		cbor.RawMessage(bodyWire),
		cbor.RawMessage(witnessWire),
		true,
		nil,
	})
	require.NoError(t, err)
	tx, err := NewDijkstraTransactionFromCbor(txWire)
	require.NoError(t, err)
	require.Equal(
		t,
		[]common.PlutusV4Script{script},
		common.PlutusV4ScriptsFromWitnessSet(tx.Witnesses()),
	)
	got, err := tx.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, txWire, got)

	constructed := &DijkstraTransaction{
		WitnessSet: DijkstraTransactionWitnessSet{
			WsPlutusV4Scripts: cbor.NewSetType(
				[]common.PlutusV4Script{script},
				true,
			),
		},
	}
	_, err = constructed.MarshalCBOR()
	require.NoError(t, err)
}

func TestDijkstraTransactionBodiesRejectNegativeCurrentTreasuryValue(
	t *testing.T,
) {
	encoded, err := cbor.Encode(map[uint]any{21: int64(-1)})
	require.NoError(t, err)

	t.Run("top-level", func(t *testing.T) {
		var body DijkstraTransactionBody
		require.Error(t, body.UnmarshalCBOR(encoded))
	})
	t.Run("subtransaction", func(t *testing.T) {
		var body DijkstraSubTransactionBody
		require.Error(t, body.UnmarshalCBOR(encoded))
	})
}

func TestDijkstraTransactionBodiesRejectDuplicatePoolOwners(t *testing.T) {
	t.Parallel()
	var first, second common.AddrKeyHash
	first[0] = 1
	second[0] = 2
	certificates := func(owners ...common.AddrKeyHash) []common.CertificateWrapper {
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
	wantErr := "pool registration certificate 0 contains duplicate owner " +
		first.String()
	// The encoder refuses a repeated owner, so build the wire bytes from a
	// body with distinct owners and overwrite the second owner.
	overwriteSecond := func(encoded []byte) []byte {
		require.Equal(t, 1, bytes.Count(encoded, second[:]))
		return bytes.Replace(encoded, second[:], first[:], 1)
	}

	t.Run("top-level", func(t *testing.T) {
		t.Parallel()
		encoded, err := cbor.Encode(DijkstraTransactionBody{
			TxCertificates: certificates(first, second),
		})
		require.NoError(t, err)
		var decoded DijkstraTransactionBody
		decodeErr := decoded.UnmarshalCBOR(overwriteSecond(encoded))
		require.ErrorContains(t, decodeErr, wantErr)

		dup := DijkstraTransactionBody{
			TxCertificates: certificates(first, first),
		}
		_, encodeErr := dup.MarshalCBOR()
		require.ErrorContains(t, encodeErr, wantErr)

		valid := DijkstraTransactionBody{
			TxCertificates: certificates(first, second),
		}
		validCbor, err := valid.MarshalCBOR()
		require.NoError(t, err)
		var roundTrip DijkstraTransactionBody
		require.NoError(t, roundTrip.UnmarshalCBOR(validCbor))
	})
	t.Run("subtransaction", func(t *testing.T) {
		t.Parallel()
		encoded, err := cbor.Encode(DijkstraSubTransactionBody{
			TxCertificates: certificates(first, second),
		})
		require.NoError(t, err)
		var decoded DijkstraSubTransactionBody
		decodeErr := decoded.UnmarshalCBOR(overwriteSecond(encoded))
		require.ErrorContains(t, decodeErr, wantErr)

		dup := DijkstraSubTransactionBody{
			TxCertificates: certificates(first, first),
		}
		_, encodeErr := dup.MarshalCBOR()
		require.ErrorContains(t, encodeErr, wantErr)

		valid := DijkstraSubTransactionBody{
			TxCertificates: certificates(first, second),
		}
		validCbor, err := valid.MarshalCBOR()
		require.NoError(t, err)
		var roundTrip DijkstraSubTransactionBody
		require.NoError(t, roundTrip.UnmarshalCBOR(validCbor))
	})
}

func certificateFixturesByType(t *testing.T) map[common.CertificateType]any {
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

func minimalTxBody() map[uint]any {
	return map[uint]any{
		0: []any{},
		1: []any{},
		2: uint64(0),
	}
}

func minimalWitnessSet() map[uint]any {
	return map[uint]any{}
}

func minimalTxParts() []any {
	return []any{minimalTxBody(), minimalWitnessSet(), nil}
}

func votingProcedureCBOR(indefinite bool) []byte {
	ret := []byte{0xa1, 0x82, 0x00, 0x58, 0x1c}
	ret = append(ret, bytes.Repeat([]byte{0x11}, common.Blake2b224Size)...)
	ret = append(ret, 0xa1, 0x82, 0x58, 0x20)
	ret = append(ret, bytes.Repeat([]byte{0x22}, common.Blake2b256Size)...)
	ret = append(ret, 0x00)
	if indefinite {
		return append(ret, 0x9f, 0x01, 0xf6, 0xff)
	}
	return append(ret, 0x82, 0x01, 0xf6)
}

func TestDijkstraBodyAcceptsIndefiniteVotingProcedure(t *testing.T) {
	encodeBody := func(indefinite bool) []byte {
		body := minimalTxBody()
		body[19] = cbor.RawMessage(votingProcedureCBOR(indefinite))
		data, err := cbor.Encode(body)
		require.NoError(t, err)
		return data
	}

	_, err := NewDijkstraTransactionBodyFromCbor(encodeBody(false))
	require.NoError(t, err, "definite voting procedure must decode")
	_, err = NewDijkstraTransactionBodyFromCbor(encodeBody(true))
	require.NoError(
		t,
		err,
		"indefinite voting procedure must decode in Dijkstra",
	)
}

func encodeRaw(t *testing.T, value any) cbor.RawMessage {
	t.Helper()
	data, err := cbor.Encode(value)
	require.NoError(t, err)
	return data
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

func testDijkstraOutputWithAssetsCbor(t *testing.T, assets []byte) []byte {
	t.Helper()
	addrBytes, err := hex.DecodeString(
		"40000000000000000000000000000000000000000000000000000000008198bd431b03",
	)
	require.NoError(t, err)
	addr, err := common.NewAddressFromBytes(addrBytes)
	require.NoError(t, err)
	addrCbor, err := cbor.Encode(addr)
	require.NoError(t, err)

	ret := []byte{0xa2, 0x00}
	ret = append(ret, addrCbor...)
	ret = append(ret, 0x01, 0x82, 0x01)
	ret = append(ret, assets...)
	return ret
}

// minimalBlockBodyParts builds a Dijkstra 3-element block_body containing a
// single 4-field block transaction with the requested validity.
//
//	[ [transaction], leios_cert/nil, peras_cert/nil ]
func minimalBlockBodyParts(valid bool) []any {
	return []any{
		[]any{
			[]any{
				minimalTxParts()[0],
				minimalTxParts()[1],
				minimalTxParts()[2],
				valid,
			},
		},
		nil,
		nil,
	}
}

// minimalLegacyBlockBodyParts builds the pre-respin four-element block_body
// containing a legacy invalid_transactions set and a three-field transaction.
func minimalLegacyBlockBodyParts(invalidTxs []uint64) []any {
	return []any{
		invalidTxs,
		[]any{minimalTxParts()},
		nil,
		nil,
	}
}

func TestDijkstraEra(t *testing.T) {
	require.Equal(t, uint8(EraIdDijkstra), EraDijkstra.Id)
	require.Equal(t, EraNameDijkstra, EraDijkstra.Name)
	require.Equal(t, EraDijkstra, common.EraById(EraIdDijkstra))
}

func TestDijkstraTypeConstants(t *testing.T) {
	require.Equal(t, 8, BlockTypeDijkstra)
	require.Equal(t, 7, BlockHeaderTypeDijkstra)
	require.Equal(t, 7, TxTypeDijkstra)
}

func TestDijkstraTransactionDecodesThreePartTx(t *testing.T) {
	txCbor, err := cbor.Encode(minimalTxParts())
	require.NoError(t, err)

	tx, err := NewDijkstraTransactionFromCbor(txCbor)
	require.NoError(t, err)
	require.True(t, tx.IsValid())
	require.Equal(t, TxTypeDijkstra, tx.Type())
	require.Equal(t, txCbor, tx.Cbor())

	_, err = NewDijkstraTransactionFromCbor(
		append(append([]byte(nil), txCbor...), 0x00),
	)
	require.ErrorContains(t, err, "unexpected trailing CBOR data")
}

func TestDijkstraTransactionComponentsMatchCbor(t *testing.T) {
	txCbor, err := cbor.Encode(minimalTxParts())
	require.NoError(t, err)
	var components []cbor.RawMessage
	_, err = cbor.DecodeExact(txCbor, &components)
	require.NoError(t, err)

	_, err = NewDijkstraTransactionFromCborComponents(
		append(append([]byte(nil), txCbor...), 0x00),
		components,
	)
	require.ErrorContains(t, err, "unexpected trailing CBOR data")

	mismatched := slices.Clone(components)
	mismatched[0] = cbor.RawMessage{0xa0}
	_, err = NewDijkstraTransactionFromCborComponents(txCbor, mismatched)
	require.ErrorContains(t, err, "components do not match")
}

func TestDijkstraTransactionAllowsOnlyTrueIsValidForMempool(t *testing.T) {
	parts := minimalTxParts()
	withTrue := []any{parts[0], parts[1], true, parts[2]}
	txCbor, err := cbor.Encode(withTrue)
	require.NoError(t, err)

	tx, err := NewDijkstraTransactionFromCbor(txCbor)
	require.NoError(t, err)
	require.True(t, tx.IsValid())

	withFalse := []any{parts[0], parts[1], false, parts[2]}
	txCbor, err = cbor.Encode(withFalse)
	require.NoError(t, err)

	_, err = NewDijkstraTransactionFromCbor(txCbor)
	require.ErrorContains(t, err, "is_valid=false")
}

func TestDijkstraTransactionRejectsNullOrUndefinedIsValid(t *testing.T) {
	parts := minimalTxParts()
	for _, test := range []struct {
		name  string
		value cbor.RawMessage
	}{
		{name: "null", value: cbor.RawMessage{0xf6}},
		{name: "undefined", value: cbor.RawMessage{0xf7}},
	} {
		t.Run(test.name, func(t *testing.T) {
			txCbor, err := cbor.Encode([]cbor.RawMessage{
				encodeRaw(t, parts[0]),
				encodeRaw(t, parts[1]),
				test.value,
				encodeRaw(t, parts[2]),
			})
			require.NoError(t, err)

			_, err = NewDijkstraTransactionFromCbor(txCbor)
			require.ErrorContains(t, err, "TxIsValid")
		})
	}
}

// oversizedTxParts builds a well-formed Dijkstra transaction whose CBOR exceeds
// the current Cardano max_tx_size of 16384 bytes. The bulk is carried by
// direct_deposits (body key 25), a Dijkstra-only key, so the result is also a
// Dijkstra era candidate for DetermineTransactionType.
func oversizedTxParts(entries int) []any {
	deposits := make(map[cbor.ByteString]uint64, entries)
	for i := range entries {
		credential := bytes.Repeat([]byte{0x00}, common.Blake2b224Size)
		credential[0] = byte(i)
		credential[1] = byte(i >> 8)
		credential[2] = byte(i >> 16)
		address := append([]byte{0xe0}, credential...)
		deposits[cbor.NewByteString(address)] = uint64(i + 1)
	}
	body := minimalTxBody()
	body[25] = deposits
	return []any{body, minimalWitnessSet(), nil}
}

// TestDijkstraTransactionDecodesOversizedCbor pins that the decoder applies no
// transaction size limit. The reference decoder does not either
// (decodeDijkstraTopTx in eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/Tx.hs),
// and no transaction decoder in any era does; max_tx_size is a protocol
// parameter enforced by UtxoValidateMaxTxSizeUtxo. A decode failure would fail
// the containing block rather than the one transaction.
func TestDijkstraTransactionDecodesOversizedCbor(t *testing.T) {
	txCbor, err := cbor.Encode(oversizedTxParts(600))
	require.NoError(t, err)
	require.Greater(t, len(txCbor), 16*1024)

	tx, err := NewDijkstraTransactionFromCbor(txCbor)
	require.NoError(t, err)
	require.Equal(t, TxTypeDijkstra, tx.Type())
	require.Equal(t, txCbor, tx.Cbor())
	require.Len(t, tx.Body.TxDirectDeposits, 600)
}

// TestDijkstraTransactionRejectsOversizedMalformedCbor is the negative control
// for the removed size check: an oversized payload that is not a Dijkstra
// transaction is still rejected, on its shape rather than on its length.
func TestDijkstraTransactionRejectsOversizedMalformedCbor(t *testing.T) {
	txCbor, err := cbor.Encode(bytes.Repeat([]byte{0x00}, 32*1024))
	require.NoError(t, err)
	require.Greater(t, len(txCbor), 16*1024)

	_, err = NewDijkstraTransactionFromCbor(txCbor)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "MaxTxSize")
}

func TestDijkstraBlockBodyRejectsWrongComponentCount(t *testing.T) {
	// A Dijkstra block body must be a 3-element array.
	bodyCbor, err := cbor.Encode([]any{
		nil,
		nil,
	})
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	err = blockBody.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "expected 3 components")
}

func TestDijkstraBlockBodyAppliesInvalidTransactionIndices(t *testing.T) {
	bodyCbor, err := cbor.Encode(minimalLegacyBlockBodyParts([]uint64{0}))
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	require.ErrorContains(
		t,
		blockBody.UnmarshalCBOR(bodyCbor),
		"expected 3 components",
	)
}

func TestDijkstraBlockBodyRejectsLegacyInvalidTransactionIndexOutOfRange(
	t *testing.T,
) {
	bodyCbor, err := cbor.Encode(minimalLegacyBlockBodyParts([]uint64{1}))
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	require.ErrorContains(
		t,
		blockBody.UnmarshalCBOR(bodyCbor),
		"expected 3 components",
	)
}

func TestDijkstraBlockBodyRejectsDuplicateLegacyInvalidTransactionIndex(
	t *testing.T,
) {
	bodyCbor, err := cbor.Encode(minimalLegacyBlockBodyParts([]uint64{0, 0}))
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	require.ErrorContains(
		t,
		blockBody.UnmarshalCBOR(bodyCbor),
		"expected 3 components",
	)
}

func TestDijkstraBlockBodyPreservesRawBlockTransactionCbor(t *testing.T) {
	parts := minimalTxParts()
	body, err := cbor.Encode(parts[0])
	require.NoError(t, err)
	witnesses, err := cbor.Encode(parts[1])
	require.NoError(t, err)
	auxiliary, err := cbor.Encode(parts[2])
	require.NoError(t, err)
	rawTx := []byte{0x9f}
	rawTx = append(rawTx, body...)
	rawTx = append(rawTx, witnesses...)
	rawTx = append(rawTx, auxiliary...)
	rawTx = append(rawTx, 0xf5)
	rawTx = append(rawTx, 0xff)
	bodyCbor, err := cbor.Encode([]any{
		[]cbor.RawMessage{rawTx},
		nil,
		nil,
	})
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	require.NoError(t, blockBody.UnmarshalCBOR(bodyCbor))
	blockBody.SetCbor(nil)
	encoded, err := blockBody.MarshalCBOR()
	require.NoError(t, err)
	var encodedBody []cbor.RawMessage
	_, err = cbor.Decode(encoded, &encodedBody)
	require.NoError(t, err)
	if len(encodedBody) == 0 {
		t.Fatal("encoded block body is empty")
	}
	var encodedTxs []cbor.RawMessage
	_, err = cbor.Decode(encodedBody[0], &encodedTxs)
	require.NoError(t, err)
	if len(encodedTxs) == 0 {
		t.Fatal("encoded transaction list is empty")
	}
	require.Equal(t, rawTx, []byte(encodedTxs[0]))
}

func TestDijkstraBlockBodyEncodesMempoolTransactionValidityLast(t *testing.T) {
	parts := minimalTxParts()
	mempoolCbor, err := cbor.Encode([]any{
		parts[0],
		parts[1],
		true,
		parts[2],
	})
	require.NoError(t, err)

	tx, err := NewDijkstraTransactionFromCbor(mempoolCbor)
	require.NoError(t, err)
	body := DijkstraBlockBody{Transactions: []DijkstraTransaction{*tx}}
	blockBodyCbor, err := body.MarshalCBOR()
	require.NoError(t, err)

	var decoded DijkstraBlockBody
	require.NoError(t, decoded.UnmarshalCBOR(blockBodyCbor))
	require.Len(t, decoded.Transactions, 1)
	require.True(t, decoded.Transactions[0].IsValid())

	var bodyFields []cbor.RawMessage
	_, err = cbor.Decode(blockBodyCbor, &bodyFields)
	require.NoError(t, err)
	require.Len(t, bodyFields, 3)
	var transactions []cbor.RawMessage
	_, err = cbor.Decode(bodyFields[0], &transactions)
	require.NoError(t, err)
	require.Len(t, transactions, 1)
	var transactionFields []cbor.RawMessage
	_, err = cbor.Decode(transactions[0], &transactionFields)
	require.NoError(t, err)
	require.Equal(t, 4, len(transactionFields))
	require.Equal(t, []byte{0xf5}, []byte(transactionFields[3]))
}

func TestDijkstraBlockBodyOmitsLegacyInvalidTransactionIndices(t *testing.T) {
	bodyCbor, err := cbor.Encode(minimalBlockBodyParts(true))
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	require.NoError(t, blockBody.UnmarshalCBOR(bodyCbor))
	blockBody.Transactions[0].TxIsValid = true
	blockBody.InvalidTransactions = []uint{99}
	blockBody.SetCbor(nil)

	encoded, err := blockBody.MarshalCBOR()
	require.NoError(t, err)
	var decoded DijkstraBlockBody
	require.NoError(t, decoded.UnmarshalCBOR(encoded))
	require.Len(t, decoded.Transactions, 1)
	require.True(t, decoded.Transactions[0].IsValid())
	require.Empty(t, decoded.InvalidTransactions)
}

func TestDijkstraBlockBodyUsesPerTransactionValidity(t *testing.T) {
	bodyCbor, err := cbor.Encode(minimalBlockBodyParts(false))
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	require.NoError(t, blockBody.UnmarshalCBOR(bodyCbor))
	require.Empty(t, blockBody.InvalidTransactions)
	require.Len(t, blockBody.Transactions, 1)
	require.False(t, blockBody.Transactions[0].IsValid())
}

func TestDijkstraBlockBodyRequiresTrailingTransactionIsValidFlag(t *testing.T) {
	parts := minimalTxParts()
	withoutFlag := []any{parts[0], parts[1], parts[2]}
	bodyCbor, err := cbor.Encode([]any{
		[]any{withoutFlag}, nil, nil,
	})
	require.NoError(t, err)

	var blockBody DijkstraBlockBody
	err = blockBody.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "expected 4 components")
}

func TestDijkstraBlockBodyRejectsNullOrUndefinedIsValid(t *testing.T) {
	parts := minimalTxParts()
	for _, test := range []struct {
		name  string
		value cbor.RawMessage
	}{
		{name: "null", value: cbor.RawMessage{0xf6}},
		{name: "undefined", value: cbor.RawMessage{0xf7}},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx := []cbor.RawMessage{
				encodeRaw(t, parts[0]),
				encodeRaw(t, parts[1]),
				encodeRaw(t, parts[2]),
				test.value,
			}
			bodyCbor, err := cbor.Encode([]cbor.RawMessage{
				encodeRaw(t, []cbor.RawMessage{encodeRaw(t, tx)}),
				{0xf6},
				{0xf6},
			})
			require.NoError(t, err)

			var body DijkstraBlockBody
			require.ErrorContains(t, body.UnmarshalCBOR(bodyCbor), "TxIsValid")
		})
	}
}

func TestDijkstraBlockMarshalUsesTwoItemEnvelope(t *testing.T) {
	sig := make([]byte, common.LeiosBlsSignatureSize)
	leiosCert := &DijkstraLeiosCertificate{
		Signers:             []byte{0x01},
		AggregatedSignature: sig,
	}
	// Per CIP-0164 a block that carries a Leios certificate carries no
	// Dijkstra-era transactions.
	block := DijkstraBlock{
		BlockBody: DijkstraBlockBody{
			LeiosCertificate: leiosCert,
		},
	}

	blockCbor, err := block.MarshalCBOR()
	require.NoError(t, err)

	// block = [header, block_body]
	var raw []cbor.RawMessage
	_, err = cbor.Decode(blockCbor, &raw)
	require.NoError(t, err)
	require.Len(t, raw, 2)

	// block_body = [transactions, leios_cert/nil, peras_cert/nil]
	var body []cbor.RawMessage
	_, err = cbor.Decode(raw[1], &body)
	require.NoError(t, err)
	require.Len(t, body, 3)
	// No transactions.
	require.Equal(t, []byte{0x80}, []byte(body[0]))
	// Real Leios certificate [signers, aggregated_signature].
	expectedCert, err := cbor.Encode([]any{[]byte{0x01}, sig})
	require.NoError(t, err)
	require.Equal(t, expectedCert, []byte(body[1]))
	// No Peras certificate.
	require.Equal(t, []byte{0xf6}, []byte(body[2]))
}

// leiosExtendedHeaderHex is a real Dijkstra block header captured from the
// Leios prototype testnet (network magic 164) at slot 1309596, from when the
// header body carried an 11th element (a [hash, uint] pair) following
// protocol_version. The current header body has exactly 12 fields, so tests
// use it as a source of the ten Babbage fields and of that pair; the capture
// itself must be rejected.
const leiosExtendedHeaderHex = "828b19ff661a0013fb9c582017f18b18364e406fdf68a72845f9b005119425ddd344d171a7d5dd005df8b7f058200c058acd8105777ffee584b5bc3e7507fe1615179bb2d291f83b089e7733de5f582017658451b63aa1614b7a93c12533a9d73032a599a411533cf5e88f9fb98343c58258405231c2bde7d989ef9df5f31dd636ad8bb6773ef1d3b1e54f35e9c2ebac647aa525b6a9219763b3a9e285a5f7acd8d1cf8c5c3ed2fc780a9f4b9f1f063a7346a05850d58cc6245cad4d434f6b17fc5af1d9d56df46f7d483af40b134f817903f0061ce3cac58fda15cfe085fa42407d03b40d207dad9d2255791f1c000bfebd36a3017aa274cbb138e6768199574e0466f8091a000151c158206f351bafba4758062454b2125a57419c3599e62be312ed0677411d4ad05c0f6184582022cead0f99f08fb8002d88ce78ec2b8bc2657b0b9e4b96f68b01dcc249e71671000058403f56eec6cb0cb526154a6fd0dcc27fe1efcbeabac244bc49c2c1ac304db52bd5d40da6960c6331a808307340c285b1abc94ea69a947ef64980f0015f1f77a607820c00825820a2dcb7c0d77a9ab7396d734665d5b25f7ead1ee0595704a90f9825c6b533925019567f5901c0103d6a7191e176f98c0dd438ba9fb84f665d17728eb659e26096fee55f9493f8d3914ebd42204b6d1ca0c93d0edab06235e7e44b5458c3ab676763dd1306d60388573c0fd8f581c24f0bbeb91eae9379d175fd6c532120acd570e3b83db66b03dade4cdfa86f4fc857c3c3580eeb14d5eb7922b2c83531aea1c725d9a296ee51a24b6006c0c0b4f0842ed247536aafe86b983252566d869ae04a3bab013ff55a116b7a220285cce2e49355b2e9aa316f3e4f71c4e1ffc880462bc49e39e064c783ce40c166b39673407fea92ed55a9721fdf9d3c06d38ec0edd2278effc70b9c985ec7c776edc22234f7659e4c085821c27756713ad2243080e1e32d28a635ff9f45309b537c142f880ff07898aa4cf5b2f26356e267a2c8fb425b324653c991d0c9138a27891be8d5d8a427446cce884e3cb4b3d9d9b3a8d551a3e0471091a4dffb3ef2868c9982a9fafcc6ef22ba750bf9a38c821e1c496511b98ee90e43b01f088e3a96e2ddb0be9309b63ca34c317e708d0a739f69e979f9b9a97cd608e1a64266877574542014af4f55223c6ff56eaa98730bde2ad7bef8d164b5a4d0a729e746714501986f1d97c69e5645befd8771bf628a3fdf6011bf8e438aaadc35"

// TestDijkstraBlockHeaderDecodesLeiosExtension verifies that a 12-field
// Dijkstra block header decodes, exposes the standard Babbage fields, retains
// both Leios fields and round-trips byte-for-byte.
func TestDijkstraBlockHeaderDecodesLeiosExtension(t *testing.T) {
	full, err := hex.DecodeString(leiosExtendedHeaderHex)
	require.NoError(t, err)
	var fullTop []cbor.RawMessage
	_, err = cbor.Decode(full, &fullTop)
	require.NoError(t, err)
	require.Len(t, fullTop, 2)
	var fullBody []cbor.RawMessage
	_, err = cbor.Decode(fullTop[0], &fullBody)
	require.NoError(t, err)
	require.Len(t, fullBody, 11)
	// The captured 11th element is a [hash32, uint] pair; use it as the
	// announcement.
	announcement := fullBody[10]
	raw := dijkstraHeaderWithBodyFields(t, true, announcement)

	var header DijkstraBlockHeader
	_, err = cbor.Decode(raw, &header)
	require.NoError(t, err)

	// Standard Babbage header fields decode positionally.
	require.Equal(t, uint64(65382), header.BlockNumber())
	require.Equal(t, uint64(1309596), header.SlotNumber())

	require.Len(t, header.LeiosHeaderExtension, 2)
	certified, present := header.LeiosCertified()
	require.True(t, present)
	require.True(t, certified)
	_, size, ok := header.LeiosAnnouncement()
	require.True(t, ok)
	require.Equal(t, uint64(0x567f), size)

	// The body's stored CBOR must be the ORIGINAL body bytes, not a
	// re-encoding of the leading Babbage fields: KES signature verification
	// (ledger.extractOriginalBodyCbor) is computed over the original
	// header-body encoding.
	var top []cbor.RawMessage
	_, err = cbor.Decode(raw, &top)
	require.NoError(t, err)
	require.Len(t, top, 2)
	require.Equal(t, []byte(top[0]), header.Body.Cbor())

	// The wire bytes round-trip, while the current header identity excludes the
	// enclosing array. LegacyHash retains the prototype network's identity.
	out, err := header.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, raw, out)
	require.Equal(
		t,
		"ec3a3fbd003be34bb06c9010b70d29d0d7a35baa9a337f2c0817d1b2d978ff07",
		header.Hash().String(),
	)
	require.Equal(t, common.Blake2b256Hash(raw), header.LegacyHash())
}

// TestDijkstraBlockHeaderRejectsElevenFieldBody verifies that the superseded
// 11-field capture is not accepted as a Dijkstra header. The 10-field Praos
// body is accepted; TestDijkstraBlockHeaderRequiresTenOrTwelveBodyFields and
// TestDijkstraBlockHeaderDecodesDijkstraNetTenFieldBody cover it.
func TestDijkstraBlockHeaderRejectsElevenFieldBody(t *testing.T) {
	var header DijkstraBlockHeader
	full, err := hex.DecodeString(leiosExtendedHeaderHex)
	require.NoError(t, err)
	_, err = cbor.Decode(full, &header)
	require.ErrorContains(t, err, "expected 10 or 12 fields, got 11")
}

func TestDijkstraBlockBodyHashIncludesLeiosAndPerasCertSlots(t *testing.T) {
	withoutCerts := DijkstraBlockBody{}
	withCerts := DijkstraBlockBody{
		LeiosCertificate: &DijkstraLeiosCertificate{},
		PerasCertificate: []byte{0x01},
	}

	require.NotEqual(t, withoutCerts.Hash(), withCerts.Hash())
}

// prototype-2026w27 replaced the empty-list leios_cert placeholder with a real
// two-field certificate (IntersectMBO/cardano-ledger #5872); the old empty-list
// form is no longer valid. Full round-trip coverage is in
// dijkstra_leios_w27_test.go.
func TestDijkstraLeiosCertificateRejectsEmptyPlaceholder(t *testing.T) {
	empty, err := cbor.Encode([]any{})
	require.NoError(t, err)
	require.Equal(t, []byte{0x80}, empty)

	var cert DijkstraLeiosCertificate
	require.Error(t, cert.UnmarshalCBOR(empty))

	sig := make([]byte, common.LeiosBlsSignatureSize)
	realCert, err := cbor.Encode([]any{[]byte{0x03}, sig})
	require.NoError(t, err)
	require.NoError(t, cert.UnmarshalCBOR(realCert))
	require.Equal(t, []byte{0x03}, cert.Signers)
	require.Len(t, cert.AggregatedSignature, common.LeiosBlsSignatureSize)
}

func TestDijkstraLeiosCertificateValidatesCommitteeBitfield(t *testing.T) {
	t.Parallel()

	cert := DijkstraLeiosCertificate{
		Signers:             []byte{0x80, 0x80},
		AggregatedSignature: make([]byte, common.LeiosBlsSignatureSize),
	}
	require.NoError(t, cert.Validate(9))
	require.ErrorContains(
		t,
		cert.Validate(8),
		"must be 1 bytes for committee size 8",
	)

	cert.Signers[1] = 0x01
	require.NoError(t, cert.Validate(9))
}

func TestDijkstraBlockRoundTripWithBodyHash(t *testing.T) {
	blockBody := DijkstraBlockBody{
		Transactions:        []DijkstraTransaction{},
		InvalidTransactions: []uint{},
	}
	block := DijkstraBlock{
		BlockHeader: &DijkstraBlockHeader{
			BabbageBlockHeader: babbage.BabbageBlockHeader{
				Body: babbage.BabbageBlockHeaderBody{
					BlockBodyHash: blockBody.Hash(),
					VrfKey:        make([]byte, 32),
					VrfResult: common.VrfResult{
						Output: make([]byte, 64),
						Proof:  make([]byte, 80),
					},
					OpCert: babbage.BabbageOpCert{
						HotVkey:   make([]byte, 32),
						Signature: make([]byte, 64),
					},
					ProtoVersion: babbage.BabbageProtoVersion{
						Major: MinProtocolVersionDijkstra,
					},
				},
				Signature: make([]byte, 448),
			},
		},
		BlockBody: blockBody,
	}

	blockCbor, err := block.MarshalCBOR()
	require.NoError(t, err)

	decoded, err := NewDijkstraBlockFromCbor(blockCbor)
	require.NoError(t, err)
	require.Equal(t, blockBody.Hash(), decoded.BlockBodyHash())
	require.Empty(t, decoded.Transactions())

	var raw []cbor.RawMessage
	_, err = cbor.Decode(blockCbor, &raw)
	require.NoError(t, err)
	require.NotEmpty(t, raw)
	require.NotEmpty(t, decoded.BlockHeader.Cbor())
	require.Equal(t, []byte(raw[0]), decoded.BlockHeader.Cbor())
}

// TestDijkstraBlockNonEmptyTransactionsValidity exercises a synthetic block
// with two inline transactions and per-transaction validity flags. It confirms
// the block/body wire shape, body-hash validation, and validity propagation.
func TestDijkstraBlockNonEmptyTransactionsValidity(t *testing.T) {
	blockBody := DijkstraBlockBody{
		Transactions: []DijkstraTransaction{
			{Body: DijkstraTransactionBody{TxFee: 1}, TxIsValid: true},
			{Body: DijkstraTransactionBody{TxFee: 2}, TxIsValid: false},
		},
	}
	block := DijkstraBlock{
		BlockHeader: &DijkstraBlockHeader{
			BabbageBlockHeader: babbage.BabbageBlockHeader{
				Body: babbage.BabbageBlockHeaderBody{
					BlockBodyHash: blockBody.Hash(),
					VrfKey:        make([]byte, 32),
					VrfResult: common.VrfResult{
						Output: make([]byte, 64),
						Proof:  make([]byte, 80),
					},
					OpCert: babbage.BabbageOpCert{
						HotVkey:   make([]byte, 32),
						Signature: make([]byte, 64),
					},
					ProtoVersion: babbage.BabbageProtoVersion{
						Major: MinProtocolVersionDijkstra,
					},
				},
				Signature: make([]byte, 448),
			},
		},
		BlockBody: blockBody,
	}

	blockCbor, err := block.MarshalCBOR()
	require.NoError(t, err)

	// Wire shape: block = [header, block_body];
	// block_body = [[tx1, tx2], nil, nil]
	var raw []cbor.RawMessage
	_, err = cbor.Decode(blockCbor, &raw)
	require.NoError(t, err)
	require.Len(t, raw, 2)
	var body []cbor.RawMessage
	_, err = cbor.Decode(raw[1], &body)
	require.NoError(t, err)
	require.Len(t, body, 3)
	var wireTxs []cbor.RawMessage
	_, err = cbor.Decode(body[0], &wireTxs)
	require.NoError(t, err)
	require.Len(t, wireTxs, 2)
	// Each block transaction has a trailing is_valid flag.
	for _, wt := range wireTxs {
		var txFields []cbor.RawMessage
		_, err = cbor.Decode(wt, &txFields)
		require.NoError(t, err)
		require.Len(t, txFields, 4)
	}
	require.Equal(t, []byte{0xf6}, []byte(body[2])) // no peras cert

	// Body-hash validation is enabled by default and must pass.
	decoded, err := NewDijkstraBlockFromCbor(blockCbor)
	require.NoError(t, err)
	require.Equal(t, blockBody.Hash(), decoded.BlockBodyHash())
	txs := decoded.Transactions()
	require.Len(t, txs, 2)
	require.True(t, txs[0].IsValid())
	require.False(t, txs[1].IsValid())
	require.Equal(t, int64(1), txs[0].Fee().Int64())
	require.Equal(t, int64(2), txs[1].Fee().Int64())

	require.Nil(t, decoded.BlockBody.LeiosCertificate)
}

func TestDijkstraRedeemersRejectsDuplicateMapKey(t *testing.T) {
	// Craft a raw CBOR map with two identical RedeemerKey entries.
	// RedeemerKey{Tag:0, Index:0} encodes as StructAsArray [0,0] = 82 00 00.
	// RedeemerValue{Datum(int 1), ExUnits{1,1}} encodes as [1,[1,1]] = 82 01 82 01 01.
	// DupMapKeyEnforcedAPF on the shared decode mode must reject this before rule evaluation.
	dupCbor := []byte{
		0xa2,             // map(2)
		0x82, 0x00, 0x00, // key:   [0, 0]
		0x82, 0x01, 0x82, 0x01, 0x01, // value: [1, [1, 1]]
		0x82, 0x00, 0x00, // key:   [0, 0]  -- duplicate
		0x82, 0x02, 0x82, 0x02, 0x02, // value: [2, [2, 2]]
	}
	var r DijkstraRedeemers
	err := r.UnmarshalCBOR(dupCbor)
	require.Error(t, err)
}

func TestDijkstraRejectsDuplicateMultiAssetKeys(t *testing.T) {
	t.Run("body mint duplicate policy", func(t *testing.T) {
		bodyCbor := append(
			[]byte{0xa1, 0x09},
			testDuplicatePolicyMultiAssetCbor(0x44)...,
		)
		bodyCbor = withDijkstraRequiredFields(t, bodyCbor, false)
		var body DijkstraTransactionBody
		err := body.UnmarshalCBOR(bodyCbor)
		require.ErrorContains(t, err, "duplicate map key")
	})
	t.Run("body mint duplicate asset name", func(t *testing.T) {
		bodyCbor := append(
			[]byte{0xa1, 0x09},
			testDuplicateAssetNameMultiAssetCbor(0x55)...,
		)
		bodyCbor = withDijkstraRequiredFields(t, bodyCbor, false)
		var body DijkstraTransactionBody
		err := body.UnmarshalCBOR(bodyCbor)
		require.ErrorContains(t, err, "duplicate map key")
	})
	t.Run("output duplicate asset name", func(t *testing.T) {
		outputCbor := testDijkstraOutputWithAssetsCbor(
			t,
			testDuplicateAssetNameMultiAssetCbor(0x66),
		)
		var output DijkstraTransactionOutput
		err := output.UnmarshalCBOR(outputCbor)
		require.ErrorContains(t, err, "duplicate map key")
	})
	t.Run("subtransaction mint duplicate policy", func(t *testing.T) {
		bodyCbor := append(
			[]byte{0xa1, 0x09},
			testDuplicatePolicyMultiAssetCbor(0x77)...,
		)
		bodyCbor = withDijkstraRequiredFields(t, bodyCbor, true)
		var body DijkstraSubTransactionBody
		err := body.UnmarshalCBOR(bodyCbor)
		require.ErrorContains(t, err, "duplicate map key")
	})
}

func TestDijkstraWitnessSetRejectsDuplicateTaggedVkeyWitness(t *testing.T) {
	witness := common.VkeyWitness{
		Vkey:      make([]byte, 32),
		Signature: make([]byte, 64),
	}
	dupCbor, err := cbor.Encode(map[uint]any{
		0: cbor.NewSetType([]common.VkeyWitness{witness, witness}, true),
	})
	require.NoError(t, err)
	var ws DijkstraTransactionWitnessSet
	err = ws.UnmarshalCBOR(dupCbor)
	require.ErrorContains(t, err, "duplicate member in set")
}

func TestDijkstraTransactionBodyRejectsDuplicateSubTransaction(t *testing.T) {
	// Craft a transaction body where field 23 (TxSubTransactions) is a tag-258 set
	// containing two identical minimal sub-transactions.
	// Minimal sub-transaction = [empty-body, empty-witness, null] = 83 a0 a0 f6.
	dupCbor := []byte{
		0xa4,                         // map(4)
		0x00, 0xd9, 0x01, 0x02, 0x80, // empty transaction inputs
		0x01, 0x80, // empty outputs
		0x02, 0x00, // fee
		0x17,             // key: 23 (TxSubTransactions field)
		0xd9, 0x01, 0x02, // tag(258) — CBOR set
		0x82, // array(2)
		0x83, 0xa2, 0x00, 0xd9, 0x01, 0x02, 0x80, 0x01, 0x80,
		0xa0, 0xf6, // sub-tx: [required empty body, empty witness, null]
		0x83, 0xa2, 0x00, 0xd9, 0x01, 0x02, 0x80, 0x01, 0x80,
		0xa0, 0xf6, // duplicate
	}
	var body DijkstraTransactionBody
	err := body.UnmarshalCBOR(dupCbor)
	require.ErrorContains(t, err, "duplicate Dijkstra sub-transaction body")
}

func TestDijkstraTransactionBodyRejectsSubTransactionsWithDuplicateBodyID(
	t *testing.T,
) {
	key := make([]byte, 32)
	signature := make([]byte, 64)
	witnessesA := map[uint]any{
		0: cbor.NewSetType([]common.VkeyWitness{{
			Vkey: key, Signature: signature,
		}}, true),
	}
	witnessesB := map[uint]any{
		0: cbor.NewSetType([]common.VkeyWitness{{
			Vkey:      append([]byte(nil), key...),
			Signature: bytes.Repeat([]byte{1}, 64),
		}}, true),
	}
	body := map[uint]any{
		0: cbor.NewSetType([]shelley.ShelleyTransactionInput{}, true),
		1: []any{},
		3: uint64(10),
	}
	for _, tc := range []struct {
		name       string
		witnesses  map[uint]any
		auxiliaryA any
		auxiliaryB any
	}{
		{name: "witnesses differ", witnesses: witnessesB},
		{
			name:       "auxiliary data differs",
			witnesses:  witnessesA,
			auxiliaryB: map[uint]any{1: "metadata"},
		},
		{
			name:       "witnesses and auxiliary data differ",
			witnesses:  witnessesB,
			auxiliaryB: map[uint]any{1: "metadata"},
		},
	} {
		for _, tagged := range []bool{false, true} {
			name := tc.name + "/untagged"
			if tagged {
				name = tc.name + "/tagged"
			}
			t.Run(name, func(t *testing.T) {
				firstBytes, err := cbor.Encode(
					[]any{body, witnessesA, tc.auxiliaryA},
				)
				require.NoError(t, err)
				secondBytes, err := cbor.Encode(
					[]any{body, tc.witnesses, tc.auxiliaryB},
				)
				require.NoError(t, err)
				var first, second DijkstraSubTransaction
				require.NoError(t, first.UnmarshalCBOR(firstBytes))
				require.NoError(t, second.UnmarshalCBOR(secondBytes))
				require.Equal(t, first.Body.Id(), second.Body.Id())
				require.NotEqual(t, first.Cbor(), second.Cbor())

				subTransactions := []any{
					[]any{body, witnessesA, tc.auxiliaryA},
					[]any{body, tc.witnesses, tc.auxiliaryB},
				}
				bodyValue := map[uint]any{
					0: cbor.NewSetType(
						[]shelley.ShelleyTransactionInput{},
						true,
					),
					1:  []any{},
					2:  uint64(0),
					23: subTransactions,
				}
				if tagged {
					bodyValue[23] = cbor.NewSetType(subTransactions, true)
				}
				bodyCbor, err := cbor.Encode(bodyValue)
				require.NoError(t, err)
				var decoded DijkstraTransactionBody
				require.ErrorContains(
					t, decoded.UnmarshalCBOR(bodyCbor),
					"duplicate Dijkstra sub-transaction body",
				)
			})
		}
	}
}

func TestDijkstraTransactionBodyRejectsExplicitlyEmptySubTransactions(
	t *testing.T,
) {
	for _, value := range []any{[]any{}, cbor.NewSetType([]any{}, true)} {
		bodyCbor, err := cbor.Encode(map[uint]any{23: value})
		require.NoError(t, err)
		var body DijkstraTransactionBody
		require.ErrorContains(
			t,
			body.UnmarshalCBOR(bodyCbor),
			"must not be empty",
		)
	}
}

func TestDijkstraTransactionBodyAcceptsDistinctSubTransactionBodies(
	t *testing.T,
) {
	subBody := func(ttl uint64) map[uint]any {
		return map[uint]any{
			0: cbor.NewSetType([]shelley.ShelleyTransactionInput{}, true),
			1: []any{},
			3: ttl,
		}
	}
	bodyCbor, err := cbor.Encode(map[uint]any{
		0: cbor.NewSetType([]shelley.ShelleyTransactionInput{}, true),
		1: []any{},
		2: uint64(0),
		23: []any{
			[]any{subBody(10), map[uint]any{}, nil},
			[]any{subBody(11), map[uint]any{}, nil},
		},
	})
	require.NoError(t, err)
	var body DijkstraTransactionBody
	require.NoError(t, body.UnmarshalCBOR(bodyCbor))
	require.Len(t, body.TxSubTransactions.Items(), 2)
}

func TestDijkstraSubTransactionsDeduplicateByBodyID(t *testing.T) {
	bodyCBOR := func(donation uint64) cbor.RawMessage {
		encoded, err := cbor.Encode(map[uint]any{
			0:  []any{},
			1:  []any{},
			22: donation,
		})
		require.NoError(t, err)
		return encoded
	}
	witnessCBOR := func(key byte) cbor.RawMessage {
		witnesses := map[uint]any{}
		if key != 0 {
			vkey := bytes.Repeat([]byte{key}, 32)
			signature := bytes.Repeat([]byte{key}, 64)
			witnesses[0] = cbor.NewSetType([]common.VkeyWitness{{
				Vkey:      vkey,
				Signature: signature,
			}}, true)
		}
		encoded, err := cbor.Encode(witnesses)
		require.NoError(t, err)
		return encoded
	}
	metadataCBOR := func(value uint64) cbor.RawMessage {
		if value == 0 {
			return cbor.RawMessage{0xf6}
		}
		encoded, err := cbor.Encode(map[uint]any{1: value})
		require.NoError(t, err)
		return encoded
	}
	subTransactionCBOR := func(
		body, witnesses, metadata cbor.RawMessage,
	) cbor.RawMessage {
		encoded, err := cbor.Encode([]cbor.RawMessage{
			body,
			witnesses,
			metadata,
		})
		require.NoError(t, err)
		return encoded
	}
	transactionCBOR := func(
		tagged bool,
		subTransactions ...cbor.RawMessage,
	) []byte {
		encodedSet, err := cbor.Encode(subTransactions)
		require.NoError(t, err)
		if tagged {
			encodedSet = append([]byte{0xd9, 0x01, 0x02}, encodedSet...)
		}
		encoded, err := cbor.Encode(map[uint]any{
			0:  []any{},
			1:  []any{},
			2:  uint64(1),
			23: cbor.RawMessage(encodedSet),
		})
		require.NoError(t, err)
		return encoded
	}

	body := bodyCBOR(1)
	witnessA, witnessB := witnessCBOR(1), witnessCBOR(2)
	metadataA, metadataB := metadataCBOR(1), metadataCBOR(2)
	testCases := []struct {
		name      string
		first     cbor.RawMessage
		second    cbor.RawMessage
		wantErr   bool
		taggedSet bool
	}{
		{
			name:    "different witnesses, untagged",
			first:   subTransactionCBOR(body, witnessA, metadataCBOR(0)),
			second:  subTransactionCBOR(body, witnessB, metadataCBOR(0)),
			wantErr: true,
		},
		{
			name:      "different auxiliary data, tagged",
			first:     subTransactionCBOR(body, witnessCBOR(0), metadataA),
			second:    subTransactionCBOR(body, witnessCBOR(0), metadataB),
			wantErr:   true,
			taggedSet: true,
		},
		{
			name:    "different witnesses and auxiliary data",
			first:   subTransactionCBOR(body, witnessA, metadataA),
			second:  subTransactionCBOR(body, witnessB, metadataB),
			wantErr: true,
		},
		{
			name:   "distinct bodies preserve order",
			first:  subTransactionCBOR(body, witnessA, metadataA),
			second: subTransactionCBOR(bodyCBOR(2), witnessB, metadataB),
		},
	}
	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			firstBody := DijkstraSubTransaction{}
			_, err := cbor.Decode(test.first, &firstBody)
			require.NoError(t, err)
			secondBody := DijkstraSubTransaction{}
			_, err = cbor.Decode(test.second, &secondBody)
			require.NoError(t, err)
			if test.wantErr {
				require.Equal(t, firstBody.Body.Id(), secondBody.Body.Id())
			} else {
				require.NotEqual(t, firstBody.Body.Id(), secondBody.Body.Id())
			}

			var decoded DijkstraTransactionBody
			err = decoded.UnmarshalCBOR(transactionCBOR(
				test.taggedSet,
				test.first,
				test.second,
			))
			if test.wantErr {
				require.ErrorContains(
					t,
					err,
					"duplicate Dijkstra sub-transaction body",
				)
				return
			}
			require.NoError(t, err)
			items := decoded.TxSubTransactions.Items()
			require.Len(t, items, 2)
			require.Equal(t, uint64(1), items[0].Body.TxDonation)
			require.Equal(t, uint64(2), items[1].Body.TxDonation)
		})
	}
}

func TestDijkstraTransactionBodyRejectsDuplicateTaggedInputs(t *testing.T) {
	input := testShelleyInput()
	bodyCbor, err := cbor.Encode(map[uint]any{
		1: []any{}, 2: uint64(0),
		0: cbor.NewSetType(
			[]shelley.ShelleyTransactionInput{input, input},
			true,
		),
	})
	require.NoError(t, err)

	var body DijkstraTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "duplicate member in set")
}

func TestDijkstraTransactionBodyRejectsDuplicateTaggedInputSets(t *testing.T) {
	input := testShelleyInput()
	for _, tt := range []struct {
		name  string
		field uint
	}{
		{name: "collateral", field: 13},
		{name: "reference", field: 18},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bodyCbor, err := cbor.Encode(map[uint]any{
				0: []any{}, 1: []any{}, 2: uint64(0),
				tt.field: cbor.NewSetType(
					[]shelley.ShelleyTransactionInput{input, input},
					true,
				),
			})
			require.NoError(t, err)

			var body DijkstraTransactionBody
			err = body.UnmarshalCBOR(bodyCbor)
			require.ErrorContains(t, err, "duplicate member in set")
		})
	}
}

func TestDijkstraRejectsDuplicateUntaggedInputSets(t *testing.T) {
	input := testShelleyInput()
	for _, tt := range []struct {
		name  string
		field uint
	}{
		{name: "regular", field: 0},
		{name: "collateral", field: 13},
		{name: "reference", field: 18},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bodyCbor, err := cbor.Encode(map[uint]any{
				1: []any{}, 2: uint64(0),
				tt.field: cbor.NewSetType(
					[]shelley.ShelleyTransactionInput{input, input},
					false,
				),
			})
			require.NoError(t, err)
			bodyCbor = withDijkstraRequiredFields(t, bodyCbor, false)

			var body DijkstraTransactionBody
			require.ErrorContains(
				t,
				body.UnmarshalCBOR(bodyCbor),
				"duplicate member in set",
			)
		})
	}
}

func TestDijkstraTransactionBodyRejectsDuplicateSubTransactionInputs(
	t *testing.T,
) {
	input := testShelleyInput()
	subTx := []any{
		map[uint]any{
			0: cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{input, input},
				true,
			),
			1: []any{},
		},
		map[uint]any{},
		nil,
	}
	bodyCbor, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0),
		23: cbor.NewSetType([]any{subTx}, true),
	})
	require.NoError(t, err)

	var body DijkstraTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "duplicate member in set")
}

func TestDijkstraTransactionBodyRejectsDuplicateSubTransactionReferenceInputs(
	t *testing.T,
) {
	refInput := testShelleyInput()
	subTx := []any{
		map[uint]any{
			0: []any{},
			1: []any{},
			18: cbor.NewSetType(
				[]shelley.ShelleyTransactionInput{refInput, refInput},
				true,
			),
		},
		map[uint]any{},
		nil,
	}
	bodyCbor, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0),
		23: cbor.NewSetType([]any{subTx}, true),
	})
	require.NoError(t, err)

	var body DijkstraTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "duplicate member in set")
}

func TestDijkstraRejectsDuplicateProposalProcedures(t *testing.T) {
	rewardAccount, err := common.NewAddress(
		"stake_test1uqehkck0lajq8gr28t9uxnuvgcqrc6070x3k9r8048z8y5gssrtvn",
	)
	require.NoError(t, err)
	action, err := common.NewInfoGovAction()
	require.NoError(t, err)
	procedure := DijkstraProposalProcedure{
		PPRewardAccount: rewardAccount,
		PPGovAction: DijkstraGovAction{
			Action: action,
		},
	}
	for _, tt := range []struct {
		name  string
		field uint
	}{
		{name: "transaction body", field: 20},
		{name: "subtransaction body", field: 20},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bodyCbor, err := cbor.Encode(map[uint]any{
				0: []any{}, 1: []any{}, 2: uint64(0),
				tt.field: []DijkstraProposalProcedure{procedure, procedure},
			})
			require.NoError(t, err)
			if tt.name == "subtransaction body" {
				var fields map[uint]cbor.RawMessage
				_, err = cbor.Decode(bodyCbor, &fields)
				require.NoError(t, err)
				delete(fields, 2)
				bodyCbor, err = cbor.Encode(fields)
				require.NoError(t, err)
			}

			if tt.name == "transaction body" {
				var body DijkstraTransactionBody
				err = body.UnmarshalCBOR(bodyCbor)
			} else {
				var body DijkstraSubTransactionBody
				err = body.UnmarshalCBOR(bodyCbor)
			}
			require.ErrorContains(t, err, "duplicate member in set")
		})
	}
}

func testShelleyInput() shelley.ShelleyTransactionInput {
	var txId common.Blake2b256
	txId[0] = 1
	return shelley.ShelleyTransactionInput{
		TxId:        txId,
		OutputIndex: 0,
	}
}

func withDijkstraRequiredFields(
	t *testing.T,
	encoded []byte,
	subTransaction bool,
) []byte {
	t.Helper()
	fields := make(map[uint]cbor.RawMessage)
	_, err := cbor.Decode(encoded, &fields)
	require.NoError(t, err)
	values := map[uint]any{0: []any{}, 1: []any{}}
	if !subTransaction {
		values[2] = uint64(0)
	}
	for key, value := range values {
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

func TestDijkstraTransactionBodyRejectsDuplicateCredentialGuards(t *testing.T) {
	var hash common.Blake2b224
	hash[0] = 1
	guard := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: hash,
	}
	bodyCbor, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0),
		14: cbor.NewSetType([]common.Credential{guard, guard}, true),
	})
	require.NoError(t, err)

	var body DijkstraTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "duplicate member in set")
}

func TestDijkstraTransactionBodyRejectsDuplicateKeyHashGuards(t *testing.T) {
	var hash common.Blake2b224
	hash[0] = 1
	bodyCbor, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 2: uint64(0),
		14: cbor.NewSetType([]common.Blake2b224{hash, hash}, true),
	})
	require.NoError(t, err)

	var body DijkstraTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "duplicate member in set")
}

func TestDijkstraAccountBalanceIntervalCBOR(t *testing.T) {
	tests := []struct {
		name    string
		raw     []any
		wantErr string
		check   func(t *testing.T, interval DijkstraAccountBalanceInterval)
	}{
		{
			name: "both bounds",
			raw:  []any{uint64(10), uint64(20)},
			check: func(t *testing.T, interval DijkstraAccountBalanceInterval) {
				require.Equal(t, uint64(10), *interval.LowerBound)
				require.Equal(t, uint64(20), *interval.UpperBound)
				require.Nil(t, interval.Exact)
			},
		},
		{
			name: "lower only",
			raw:  []any{uint64(10), nil},
			check: func(t *testing.T, interval DijkstraAccountBalanceInterval) {
				require.Equal(t, uint64(10), *interval.LowerBound)
				require.Nil(t, interval.UpperBound)
			},
		},
		{
			name: "upper only",
			raw:  []any{nil, uint64(20)},
			check: func(t *testing.T, interval DijkstraAccountBalanceInterval) {
				require.Nil(t, interval.LowerBound)
				require.Equal(t, uint64(20), *interval.UpperBound)
			},
		},
		{
			name:    "both bounds nil is rejected",
			raw:     []any{nil, nil},
			wantErr: "requires a lower or upper bound",
		},
		{
			name:    "wrong array length is rejected",
			raw:     []any{uint64(10), uint64(20), uint64(30)},
			wantErr: "invalid Dijkstra account balance interval encoding",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw, err := cbor.Encode(test.raw)
			require.NoError(t, err)
			var interval DijkstraAccountBalanceInterval
			_, err = cbor.Decode(raw, &interval)
			if test.wantErr != "" {
				require.ErrorContains(t, err, test.wantErr)
				return
			}
			require.NoError(t, err)
			test.check(t, interval)
			reencoded, err := cbor.Encode(interval)
			require.NoError(t, err)
			require.Equal(t, raw, reencoded)
		})
	}
}

func TestDijkstraAccountBalanceIntervalExactCBOR(t *testing.T) {
	raw, err := cbor.Encode(uint64(42))
	require.NoError(t, err)
	var interval DijkstraAccountBalanceInterval
	_, err = cbor.Decode(raw, &interval)
	require.NoError(t, err)
	require.Equal(t, uint64(42), *interval.Exact)
	require.Nil(t, interval.LowerBound)
	require.Nil(t, interval.UpperBound)
	reencoded, err := cbor.Encode(interval)
	require.NoError(t, err)
	require.Equal(t, raw, reencoded)
}

func TestDijkstraTransactionBodyBalanceIntervalsRejectsEmptyMap(t *testing.T) {
	bodyCbor, err := cbor.Encode(map[uint]any{
		26: map[*common.Credential]*DijkstraAccountBalanceInterval{},
	})
	require.NoError(t, err)

	var body DijkstraTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "must not be empty")
}

func TestDijkstraAccountBalanceIntervalMarshalCBORRejectsAllNilBounds(
	t *testing.T,
) {
	_, err := DijkstraAccountBalanceInterval{}.MarshalCBOR()
	require.ErrorContains(t, err, "requires a lower or upper bound")
}

// TestDijkstraTransactionBodyOmitsNilAccountBalanceIntervalsField guards
// against a regression: giving DijkstraAccountBalanceIntervals (or
// DijkstraRequiredTopLevelGuards) a custom MarshalCBOR makes fxamacker treat
// it as always non-empty for omitempty purposes, so a nil (field-absent) map
// would stop being omitted and every Dijkstra body would gain a spurious
// empty key 26/24. Both types are documented as deliberately having no
// MarshalCBOR for exactly this reason; this test would fail if one were
// added back without also solving the omitempty problem.
func TestDijkstraTransactionBodyOmitsNilAccountBalanceIntervalsField(
	t *testing.T,
) {
	body := DijkstraTransactionBody{TxFee: 1}
	encoded, err := body.MarshalCBOR()
	require.NoError(t, err)
	var fields map[uint]cbor.RawMessage
	_, err = cbor.Decode(encoded, &fields)
	require.NoError(t, err)
	_, present := fields[26]
	require.False(t, present, "key 26 should be omitted when the field is nil")

	subBody := DijkstraSubTransactionBody{Ttl: 1}
	encodedSub, err := subBody.MarshalCBOR()
	require.NoError(t, err)
	var subFields map[uint]cbor.RawMessage
	_, err = cbor.Decode(encodedSub, &subFields)
	require.NoError(t, err)
	_, present = subFields[24]
	require.False(t, present, "key 24 should be omitted when the field is nil")
	_, present = subFields[26]
	require.False(t, present, "key 26 should be omitted when the field is nil")
}

// TestDijkstraBodyMarshalCBORRejectsMalformedDirectlyConstructedMaps proves
// the containing body's MarshalCBOR validates a directly constructed
// DijkstraAccountBalanceIntervals/DijkstraRequiredTopLevelGuards before wire
// encoding, without breaking omitempty for a nil (field-absent) map. Decoding
// from CBOR can never produce these malformed states (UnmarshalCBOR already
// rejects them); this covers a caller that builds one of these exported map
// types directly and encodes it without ever decoding first.
func TestDijkstraBodyMarshalCBORRejectsMalformedDirectlyConstructedMaps(
	t *testing.T,
) {
	t.Run("transaction body: all-nil-bounds interval", func(t *testing.T) {
		guard := testGuardCredential()
		address := dijkstraRewardAddressForCredential(t, guard)
		rawAddress, err := address.Bytes()
		require.NoError(t, err)
		body := DijkstraTransactionBody{
			TxBalanceIntervals: DijkstraAccountBalanceIntervals{
				cbor.NewByteString(rawAddress): {},
			},
		}
		_, err = body.MarshalCBOR()
		require.ErrorContains(t, err, "requires a lower or upper bound")
	})

	t.Run("sub-transaction body: nil interval", func(t *testing.T) {
		guard := testGuardCredential()
		address := dijkstraRewardAddressForCredential(t, guard)
		rawAddress, err := address.Bytes()
		require.NoError(t, err)
		body := DijkstraSubTransactionBody{
			TxAccountBalanceIntervals: DijkstraAccountBalanceIntervals{
				cbor.NewByteString(rawAddress): nil,
			},
		}
		_, err = body.MarshalCBOR()
		require.ErrorContains(t, err, "must not be nil")
	})

	t.Run(
		"sub-transaction body: required guard datum missing Plutus data",
		func(t *testing.T) {
			guard := testGuardCredential()
			body := DijkstraSubTransactionBody{
				TxRequiredTopLevelGuards: DijkstraRequiredTopLevelGuards{
					&guard: {},
				},
			}
			_, err := body.MarshalCBOR()
			require.ErrorContains(t, err, "missing Plutus data")
		},
	)
}

func TestDijkstraTransactionBodyBalanceIntervalsRejectsInvalidRewardAccount(
	t *testing.T,
) {
	bodyCbor, err := cbor.Encode(map[uint]any{
		26: map[cbor.ByteString]*DijkstraAccountBalanceInterval{
			cbor.NewByteString([]byte{0x01}): {Exact: new(uint64)},
		},
	})
	require.NoError(t, err)

	var body DijkstraTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "contains an invalid reward account")
}

func TestDijkstraSubTransactionBodyAccountBalanceIntervalsRejectsNilInterval(
	t *testing.T,
) {
	addr := dijkstraRewardAddressForCredential(t, testGuardCredential())
	rawAddress, err := addr.Bytes()
	require.NoError(t, err)
	bodyCbor, err := cbor.Encode(map[uint]any{
		26: map[cbor.ByteString]any{cbor.NewByteString(rawAddress): nil},
	})
	require.NoError(t, err)

	var body DijkstraSubTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "must not contain a nil interval")
}

func TestDijkstraSubTransactionBodyRequiredTopLevelGuardsRejectsEmptyMap(
	t *testing.T,
) {
	bodyCbor, err := cbor.Encode(map[uint]any{
		24: map[*common.Credential]*common.Datum{},
	})
	require.NoError(t, err)

	var body DijkstraSubTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "must not be empty")
}

func TestDijkstraSubTransactionBodyRequiredTopLevelGuardsRejectsDuplicateCredential(
	t *testing.T,
) {
	var hash common.Blake2b224
	hash[0] = 1
	cred1 := common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: hash,
	}
	cred2 := cred1
	bodyCbor, err := cbor.Encode(map[uint]any{
		24: map[*common.Credential]*common.Datum{
			&cred1: nil,
			&cred2: nil,
		},
	})
	require.NoError(t, err)

	var body DijkstraSubTransactionBody
	err = body.UnmarshalCBOR(bodyCbor)
	require.ErrorContains(t, err, "contains a duplicate credential")
}

func TestDijkstraWitnessSetRejectsDuplicateUntaggedVkeyWitness(t *testing.T) {
	witness := common.VkeyWitness{
		Vkey:      make([]byte, 32),
		Signature: make([]byte, 64),
	}
	witnesses, err := cbor.Encode([]common.VkeyWitness{witness, witness})
	require.NoError(t, err)
	dupCbor, err := cbor.Encode(map[uint]any{
		0: cbor.RawMessage(witnesses),
	})
	require.NoError(t, err)
	var ws DijkstraTransactionWitnessSet
	require.ErrorContains(
		t,
		ws.UnmarshalCBOR(dupCbor),
		"duplicate member in set",
	)
}

func TestDijkstraBlockDecodesRedeemerWitnessMap(t *testing.T) {
	expectedRedeemerData := data.NewInteger(big.NewInt(42))
	blockBody := DijkstraBlockBody{
		Transactions: []DijkstraTransaction{
			{
				Body:      DijkstraTransactionBody{TxFee: 1},
				TxIsValid: true,
				WitnessSet: DijkstraTransactionWitnessSet{
					WsRedeemers: DijkstraRedeemers{
						Redeemers: map[common.RedeemerKey]common.RedeemerValue{
							{Tag: common.RedeemerTagGuarding, Index: 0}: {
								Data: common.Datum{
									Data: expectedRedeemerData,
								},
								ExUnits: common.ExUnits{
									Memory: 11,
									Steps:  22,
								},
							},
						},
					},
				},
			},
		},
		InvalidTransactions: []uint{},
	}
	block := DijkstraBlock{
		BlockHeader: &DijkstraBlockHeader{
			BabbageBlockHeader: babbage.BabbageBlockHeader{
				Body: babbage.BabbageBlockHeaderBody{
					BlockBodyHash: blockBody.Hash(),
					VrfKey:        make([]byte, 32),
					VrfResult: common.VrfResult{
						Output: make([]byte, 64),
						Proof:  make([]byte, 80),
					},
					OpCert: babbage.BabbageOpCert{
						HotVkey:   make([]byte, 32),
						Signature: make([]byte, 64),
					},
					ProtoVersion: babbage.BabbageProtoVersion{
						Major: MinProtocolVersionDijkstra,
					},
				},
				Signature: make([]byte, 448),
			},
		},
		BlockBody: blockBody,
	}

	blockCbor, err := block.MarshalCBOR()
	require.NoError(t, err)

	decoded, err := NewDijkstraBlockFromCbor(blockCbor)
	require.NoError(t, err)
	require.Len(t, decoded.BlockBody.Transactions, 1)

	redeemers := decoded.BlockBody.Transactions[0].WitnessSet.WsRedeemers
	require.Equal(t, 1, redeemers.Len())
	redeemer := redeemers.Value(0, common.RedeemerTagGuarding)
	require.NotNil(t, redeemer.Data.Data)
	require.True(
		t,
		expectedRedeemerData.Equal(redeemer.Data.Data),
		"redeemer data mismatch: got %s, want %s",
		redeemer.Data.Data,
		expectedRedeemerData,
	)
	require.Equal(t, int64(11), redeemer.ExUnits.Memory)
	require.Equal(t, int64(22), redeemer.ExUnits.Steps)
	require.Equal(t, blockBody.Hash(), decoded.BlockBodyHash())
}

func TestIsCborNullOnlyAcceptsEncodedNull(t *testing.T) {
	require.True(t, isCborNull(cbor.RawMessage{0xf6}))
	require.False(t, isCborNull(nil))
	require.False(t, isCborNull(cbor.RawMessage{}))
}

func TestDijkstraProtocolParametersRoundTrip(t *testing.T) {
	rat := func(num, denom int64) *cbor.Rat {
		return &cbor.Rat{Rat: big.NewRat(num, denom)}
	}
	ratValue := func(num, denom int64) cbor.Rat {
		return cbor.Rat{Rat: big.NewRat(num, denom)}
	}
	bootstrapRound := uint32(104)
	pparams := DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			MinFeeA:    44,
			MaxTxSize:  16384,
			A0:         rat(1, 2),
			Rho:        rat(3, 1000),
			Tau:        rat(1, 5),
			CostModels: map[uint][]int64{3: {1, 2, 3}},
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: 12,
			},
			ExecutionCosts: common.ExUnitPrice{
				MemPrice:  rat(1, 10),
				StepPrice: rat(2, 10),
			},
			MaxTxExUnits:        common.ExUnits{Memory: 1, Steps: 2},
			MaxBlockExUnits:     common.ExUnits{Memory: 3, Steps: 4},
			MaxCollateralInputs: 3,
			PoolVotingThresholds: conway.PoolVotingThresholds{
				MotionNoConfidence:    ratValue(1, 2),
				CommitteeNormal:       ratValue(1, 2),
				CommitteeNoConfidence: ratValue(1, 2),
				HardForkInitiation:    ratValue(1, 2),
				PpSecurityGroup:       ratValue(1, 2),
			},
			DRepVotingThresholds: conway.DRepVotingThresholds{
				MotionNoConfidence:    ratValue(1, 2),
				CommitteeNormal:       ratValue(1, 2),
				CommitteeNoConfidence: ratValue(1, 2),
				UpdateToConstitution:  ratValue(1, 2),
				HardForkInitiation:    ratValue(1, 2),
				PpNetworkGroup:        ratValue(1, 2),
				PpEconomicGroup:       ratValue(1, 2),
				PpTechnicalGroup:      ratValue(1, 2),
				PpGovGroup:            ratValue(1, 2),
				TreasuryWithdrawal:    ratValue(1, 2),
			},
			MinFeeRefScriptCostPerByte: rat(15, 1000),
		},
		MaxRefScriptSizePerBlock:         1000,
		MaxRefScriptSizePerTx:            2000,
		RefScriptCostStride:              16,
		RefScriptCostMultiplier:          rat(2, 1),
		PerasMinCandidateBlockAge:        101,
		PerasHealingFactor:               rat(1, 100),
		PerasCertBoost:                   102,
		PerasTargetCommitteeSize:         103,
		PerasBootstrapRound:              &bootstrapRound,
		PerasQuorumThresholdSafetyMargin: rat(1, 4),
		RefInputsCostPerMultiAssetPolicy: 105,
		RefInputsCostPerDatumByte:        106,
	}

	pparamsCbor, err := cbor.Encode(pparams)
	require.NoError(t, err)

	var decoded DijkstraProtocolParameters
	_, err = cbor.Decode(pparamsCbor, &decoded)
	require.NoError(t, err)
	require.Equal(t, uint(44), decoded.MinFeeA)
	require.Equal(t, uint(16384), decoded.MaxTxSize)
	require.Equal(t, uint(3), decoded.MaxCollateralInputs)
	require.Equal(t, uint32(1000), decoded.MaxRefScriptSizePerBlock)
	require.Equal(t, uint32(2000), decoded.MaxRefScriptSizePerTx)
	require.Equal(t, uint32(16), decoded.RefScriptCostStride)
	require.Equal(t, 0, decoded.RefScriptCostMultiplier.Cmp(big.NewRat(2, 1)))
	require.Equal(t, uint32(101), decoded.PerasMinCandidateBlockAge)
	require.Equal(t, big.NewRat(1, 100), decoded.PerasHealingFactor.Rat)
	require.Equal(t, uint16(102), decoded.PerasCertBoost)
	require.Equal(t, uint16(103), decoded.PerasTargetCommitteeSize)
	require.Equal(t, uint32(104), *decoded.PerasBootstrapRound)
	require.Equal(
		t,
		big.NewRat(1, 4),
		decoded.PerasQuorumThresholdSafetyMargin.Rat,
	)
	require.Equal(t, uint64(105), decoded.RefInputsCostPerMultiAssetPolicy)
	require.Equal(t, uint64(105), decoded.RefInputsCostPerMultiAssetByte)
	require.Equal(t, uint64(106), decoded.RefInputsCostPerDatumByte)
}

func TestDijkstraProtocolParametersDecodesLegacyArray(t *testing.T) {
	rat := func(num, denom int64) *cbor.Rat {
		return &cbor.Rat{Rat: big.NewRat(num, denom)}
	}
	ratValue := func(num, denom int64) cbor.Rat {
		return cbor.Rat{Rat: big.NewRat(num, denom)}
	}
	params := DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{
			MinFeeA:   44,
			MaxTxSize: 16384,
			A0:        rat(1, 2),
			Rho:       rat(3, 1000),
			Tau:       rat(1, 5),
			ExecutionCosts: common.ExUnitPrice{
				MemPrice:  rat(1, 10),
				StepPrice: rat(2, 10),
			},
			MaxTxExUnits: common.ExUnits{Memory: 1, Steps: 2},
			MaxBlockExUnits: common.ExUnits{
				Memory: 100,
				Steps:  200,
			},
			PoolVotingThresholds: conway.PoolVotingThresholds{
				MotionNoConfidence:    ratValue(1, 2),
				CommitteeNormal:       ratValue(1, 2),
				CommitteeNoConfidence: ratValue(1, 2),
				HardForkInitiation:    ratValue(1, 2),
				PpSecurityGroup:       ratValue(1, 2),
			},
			DRepVotingThresholds: conway.DRepVotingThresholds{
				MotionNoConfidence:    ratValue(1, 2),
				CommitteeNormal:       ratValue(1, 2),
				CommitteeNoConfidence: ratValue(1, 2),
				UpdateToConstitution:  ratValue(1, 2),
				HardForkInitiation:    ratValue(1, 2),
				PpNetworkGroup:        ratValue(1, 2),
				PpEconomicGroup:       ratValue(1, 2),
				PpTechnicalGroup:      ratValue(1, 2),
				PpGovGroup:            ratValue(1, 2),
				TreasuryWithdrawal:    ratValue(1, 2),
			},
			MinFeeRefScriptCostPerByte: rat(15, 1000),
		},
		MaxRefScriptSizePerBlock: 1000,
		MaxRefScriptSizePerTx:    2000,
		RefScriptCostStride:      3000,
		RefScriptCostMultiplier:  rat(2, 1),
	}
	full, err := cbor.Encode(params.toCbor())
	require.NoError(t, err)
	var fields []cbor.RawMessage
	_, err = cbor.Decode(full, &fields)
	require.NoError(t, err)
	require.Len(t, fields, 54)
	leios, err := cbor.Encode(fields[:46])
	require.NoError(t, err)
	var leiosDecoded DijkstraProtocolParameters
	require.NoError(t, leiosDecoded.UnmarshalCBOR(leios))
	require.Equal(t, uint32(3000), leiosDecoded.RefScriptCostStride)
	require.Equal(
		t,
		expectedDefaultDijkstraPerasHealingFactor(),
		leiosDecoded.PerasHealingFactor.Rat,
	)
	require.Zero(t, leiosDecoded.PerasQuorumThresholdSafetyMargin.Rat.Sign())
	_, err = leiosDecoded.MarshalCBOR()
	require.NoError(t, err)
	legacy, err := cbor.Encode(fields[:35])
	require.NoError(t, err)

	var decoded DijkstraProtocolParameters
	require.NoError(t, decoded.UnmarshalCBOR(legacy))
	require.Equal(t, uint(44), decoded.MinFeeA)
	require.Equal(t, uint(16384), decoded.MaxTxSize)
	require.Equal(t, uint32(1000), decoded.MaxRefScriptSizePerBlock)
	require.Equal(t, uint32(2000), decoded.MaxRefScriptSizePerTx)
	require.Equal(t, uint32(3000), decoded.RefScriptCostStride)
	require.Zero(t, decoded.MaxPledgeLeverage)
	require.Zero(t, decoded.LeiosAnnouncementPeriodLength)
}

func TestDijkstraProtocolParametersDecodesCardanoLedgerVector(t *testing.T) {
	encoded, err := os.ReadFile(
		"testdata/cardano_ledger_dijkstra_current_pparams.cbor",
	)
	require.NoError(t, err)
	var response []cbor.RawMessage
	_, err = cbor.Decode(encoded, &response)
	require.NoError(t, err)
	require.Len(t, response, 2)

	var params DijkstraProtocolParameters
	require.NoError(t, params.UnmarshalCBOR(response[0]))
	wantHealingFactor := new(big.Rat).SetFrac(
		big.NewInt(1),
		new(big.Int).SetUint64(10_000_000_000_000_000_000),
	)
	require.Equal(t, wantHealingFactor, params.PerasHealingFactor.Rat)
	require.Nil(t, params.PerasBootstrapRound)
	require.Zero(t, params.PerasQuorumThresholdSafetyMargin.Num().Sign())
	roundTrip, err := params.MarshalCBOR()
	require.NoError(t, err)
	require.Equal(t, []byte(response[0]), roundTrip)
}

func TestDijkstraProtocolParametersRejectsNullCurrentPerasIntervals(
	t *testing.T,
) {
	encoded, err := os.ReadFile(
		"testdata/cardano_ledger_dijkstra_current_pparams.cbor",
	)
	require.NoError(t, err)
	var response []cbor.RawMessage
	_, err = cbor.Decode(encoded, &response)
	require.NoError(t, err)
	require.Len(t, response, 2)

	for _, test := range []struct {
		name  string
		index int
	}{
		{name: "healing factor", index: 47},
		{name: "quorum threshold safety margin", index: 51},
	} {
		t.Run(test.name, func(t *testing.T) {
			var fields []cbor.RawMessage
			_, err := cbor.Decode(response[0], &fields)
			require.NoError(t, err)
			fields[test.index] = cbor.RawMessage{0xf6}
			invalid, err := cbor.Encode(fields)
			require.NoError(t, err)

			var params DijkstraProtocolParameters
			require.Error(t, params.UnmarshalCBOR(invalid))
		})
	}
}

func TestDijkstraProtocolParametersMarshalDefaultsMissingPerasIntervals(
	t *testing.T,
) {
	encoded, err := os.ReadFile(
		"testdata/cardano_ledger_dijkstra_current_pparams.cbor",
	)
	require.NoError(t, err)
	var response []cbor.RawMessage
	_, err = cbor.Decode(encoded, &response)
	require.NoError(t, err)
	require.Len(t, response, 2)
	var valid DijkstraProtocolParameters
	require.NoError(t, valid.UnmarshalCBOR(response[0]))

	_, err = valid.MarshalCBOR()
	require.NoError(t, err)

	missingHealing := valid
	missingHealing.PerasHealingFactor = nil
	encoded, err = missingHealing.MarshalCBOR()
	require.NoError(t, err)
	var healingRoundTrip DijkstraProtocolParameters
	require.NoError(t, healingRoundTrip.UnmarshalCBOR(encoded))
	require.Equal(
		t,
		expectedDefaultDijkstraPerasHealingFactor(),
		healingRoundTrip.PerasHealingFactor.Rat,
	)

	missingSafetyMargin := valid
	missingSafetyMargin.PerasQuorumThresholdSafetyMargin = nil
	encoded, err = missingSafetyMargin.MarshalCBOR()
	require.NoError(t, err)
	var marginRoundTrip DijkstraProtocolParameters
	require.NoError(t, marginRoundTrip.UnmarshalCBOR(encoded))
	require.Zero(t, marginRoundTrip.PerasQuorumThresholdSafetyMargin.Rat.Sign())
}

func TestDijkstraGenesisDefaultsMissingPerasIntervals(t *testing.T) {
	genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(`{}`))
	require.NoError(t, err)
	var params DijkstraProtocolParameters
	require.NoError(t, params.UpdateFromGenesis(&genesis))
	require.Equal(
		t,
		expectedDefaultDijkstraPerasHealingFactor(),
		params.PerasHealingFactor.Rat,
	)
	require.Zero(t, params.PerasQuorumThresholdSafetyMargin.Rat.Sign())
}

func expectedDefaultDijkstraPerasHealingFactor() *big.Rat {
	return new(big.Rat).SetFrac(
		big.NewInt(1),
		new(big.Int).SetUint64(10_000_000_000_000_000_000),
	)
}

func TestDijkstraProtocolParametersRejectsUnsupportedArrayLength(t *testing.T) {
	data, err := cbor.Encode(make([]any, 34))
	require.NoError(t, err)
	var decoded DijkstraProtocolParameters
	require.Error(t, decoded.UnmarshalCBOR(data))
}

// Stored parameters carry any non-negative maxPledgeLeverage, including zero
// and values outside the pre-Dijkstra operator range.
func TestDijkstraProtocolParametersUnmarshalRewardLeverageDomain(t *testing.T) {
	rat := func(num, denom int64) *cbor.Rat {
		return &cbor.Rat{Rat: big.NewRat(num, denom)}
	}
	ratValue := func(num, denom int64) cbor.Rat {
		return cbor.Rat{Rat: big.NewRat(num, denom)}
	}
	encode := func(leverage *big.Rat) []byte {
		encoded, err := cbor.Encode(DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{
				A0:  rat(1, 2),
				Rho: rat(3, 1000),
				Tau: rat(1, 5),
				PoolVotingThresholds: conway.PoolVotingThresholds{
					MotionNoConfidence:    ratValue(1, 2),
					CommitteeNormal:       ratValue(1, 2),
					CommitteeNoConfidence: ratValue(1, 2),
					HardForkInitiation:    ratValue(1, 2),
					PpSecurityGroup:       ratValue(1, 2),
				},
				DRepVotingThresholds: conway.DRepVotingThresholds{
					MotionNoConfidence:    ratValue(1, 2),
					CommitteeNormal:       ratValue(1, 2),
					CommitteeNoConfidence: ratValue(1, 2),
					UpdateToConstitution:  ratValue(1, 2),
					HardForkInitiation:    ratValue(1, 2),
					PpNetworkGroup:        ratValue(1, 2),
					PpEconomicGroup:       ratValue(1, 2),
					PpTechnicalGroup:      ratValue(1, 2),
					PpGovGroup:            ratValue(1, 2),
					TreasuryWithdrawal:    ratValue(1, 2),
				},
			},
			MaxPledgeLeverage:                &cbor.Rat{Rat: leverage},
			MaxRefScriptSizePerBlock:         123,
			PerasHealingFactor:               rat(1, 1),
			PerasQuorumThresholdSafetyMargin: rat(0, 1),
		})
		require.NoError(t, err)
		return encoded
	}

	for _, leverage := range []*big.Rat{
		big.NewRat(0, 1),
		big.NewRat(1, 2),
		big.NewRat(10_001, 1),
	} {
		var decoded DijkstraProtocolParameters
		require.NoError(t, decoded.UnmarshalCBOR(encode(leverage)))
		require.Equal(t, leverage, decoded.MaxPledgeLeverage.Rat)
		require.Equal(t, uint32(123), decoded.MaxRefScriptSizePerBlock)
	}

	decoded := DijkstraProtocolParameters{
		MaxPledgeLeverage:        &cbor.Rat{Rat: big.NewRat(3, 1)},
		MaxRefScriptSizePerBlock: 77,
	}
	require.Error(t, decoded.UnmarshalCBOR(encode(big.NewRat(-1, 1))))
	require.Equal(t, big.NewRat(3, 1), decoded.MaxPledgeLeverage.Rat)
	require.Equal(t, uint32(77), decoded.MaxRefScriptSizePerBlock)
}

func TestDijkstraProtocolParametersRejectsOversizedArrayHeader(t *testing.T) {
	// The arity guard must reject an array whose declared length cannot be
	// represented before attempting to decode all of its elements.
	data := []byte{0x9b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	var decoded DijkstraProtocolParameters
	require.Error(t, decoded.UnmarshalCBOR(data))
}

func TestDijkstraProtocolParametersUpdateNil(t *testing.T) {
	pparams := DijkstraProtocolParameters{
		MaxRefScriptSizePerBlock: 1000,
	}

	require.NotPanics(t, func() {
		pparams.Update(nil)
	})
	require.Equal(t, uint32(1000), pparams.MaxRefScriptSizePerBlock)
}

func TestDijkstraProtocolParameterUpdateDecodesConwayAndDijkstraFields(
	t *testing.T,
) {
	updateCbor, err := cbor.Encode(map[uint]any{
		0:  uint(44),
		34: uint32(1000),
		35: uint32(2000),
		36: uint32(16),
		37: cbor.Rat{Rat: big.NewRat(2, 1)},
	})
	require.NoError(t, err)

	var update DijkstraProtocolParameterUpdate
	_, err = cbor.Decode(updateCbor, &update)
	require.NoError(t, err)
	require.Equal(t, updateCbor, update.Cbor())
	require.NotNil(t, update.MinFeeA)
	require.Equal(t, uint(44), *update.MinFeeA)
	require.NotNil(t, update.MaxRefScriptSizePerBlock)
	require.Equal(t, uint32(1000), *update.MaxRefScriptSizePerBlock)
	require.NotNil(t, update.RefScriptCostMultiplier)
	require.Equal(t, 0, update.RefScriptCostMultiplier.Cmp(big.NewRat(2, 1)))

	var pparams DijkstraProtocolParameters
	pparams.Update(&update)
	require.Equal(t, uint(44), pparams.MinFeeA)
	require.Equal(t, uint32(1000), pparams.MaxRefScriptSizePerBlock)
	require.Equal(t, uint32(2000), pparams.MaxRefScriptSizePerTx)
	require.Equal(t, uint32(16), pparams.RefScriptCostStride)
	require.Equal(t, 0, pparams.RefScriptCostMultiplier.Cmp(big.NewRat(2, 1)))
}

func TestDijkstraProtocolParameterUpdateCostModelLanguageIDDomain(
	t *testing.T,
) {
	for _, tc := range []struct {
		name    string
		id      uint
		wantErr bool
	}{
		{name: "unknown Word8 ID remains valid", id: 255},
		{name: "out-of-domain ID rejected", id: 256, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode(map[int]any{
				18: map[uint][]int64{tc.id: {1}},
			})
			require.NoError(t, err)
			var update DijkstraProtocolParameterUpdate
			err = update.UnmarshalCBOR(encoded)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Contains(t, update.CostModels, tc.id)
			}
		})
	}
	var params DijkstraProtocolParameters
	err := params.ApplyUpdate(&DijkstraProtocolParameterUpdate{
		CostModels: map[uint][]int64{256: {1}},
	})
	require.Error(t, err)
	require.Empty(t, params.CostModels)
}

func TestProtocolParameterUpdateFixedWidthIntegerDomains(t *testing.T) {
	tests := []struct {
		name string
		tag  int
		max  uint64
	}{
		{"maxBlockBodySize", 2, math.MaxUint32},
		{"maxTxSize", 3, math.MaxUint32},
		{"maxBlockHeaderSize", 4, math.MaxUint16},
		{"maxEpoch", 7, math.MaxUint32},
		{"nOpt", 8, math.MaxUint16},
		{"maxValueSize", 22, math.MaxUint32},
		{"collateralPercentage", 23, math.MaxUint16},
		{"maxCollateralInputs", 24, math.MaxUint16},
		{"minCommitteeSize", 27, math.MaxUint16},
		{"committeeTermLimit", 28, math.MaxUint32},
		{"govActionValidityPeriod", 29, math.MaxUint32},
		{"dRepInactivityPeriod", 32, math.MaxUint32},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, tcValue := range []struct {
				name    string
				value   uint64
				wantErr bool
			}{
				{name: "maximum", value: tc.max},
				{name: "maximum plus one", value: tc.max + 1, wantErr: true},
			} {
				t.Run(tcValue.name, func(t *testing.T) {
					encoded, err := cbor.Encode(
						map[int]any{tc.tag: tcValue.value},
					)
					require.NoError(t, err)
					var conwayUpdate conway.ConwayProtocolParameterUpdate
					err = conwayUpdate.UnmarshalCBOR(encoded)
					if tcValue.wantErr {
						require.Error(t, err)
					} else {
						require.NoError(t, err)
					}
					var dijkstraUpdate DijkstraProtocolParameterUpdate
					err = dijkstraUpdate.UnmarshalCBOR(encoded)
					if tcValue.wantErr {
						require.Error(t, err)
					} else {
						require.NoError(t, err)
					}
				})
			}
		})
	}
	if strconv.IntSize == 64 {
		tooLarge := uint(math.MaxUint32)
		tooLarge++
		conwayParams := conway.ConwayProtocolParameters{}
		require.Error(
			t,
			conwayParams.ApplyUpdate(&conway.ConwayProtocolParameterUpdate{
				MaxBlockBodySize: &tooLarge,
			}),
		)
		dijkstraParams := DijkstraProtocolParameters{}
		require.Error(
			t,
			dijkstraParams.ApplyUpdate(&DijkstraProtocolParameterUpdate{
				MaxBlockBodySize: &tooLarge,
			}),
		)
		require.Zero(t, conwayParams.MaxBlockBodySize)
		require.Zero(t, dijkstraParams.MaxBlockBodySize)
	}
}

func TestDijkstraProtocolParameterUpdateDijkstraFieldWidths(t *testing.T) {
	fields := []struct {
		name string
		tag  int
		max  uint64
	}{
		{"maxRefScriptSizePerBlock", 34, math.MaxUint32},
		{"maxRefScriptSizePerTx", 35, math.MaxUint32},
		{"refScriptCostStride", 36, math.MaxUint32},
		{"leiosAnnouncementPeriodLength", 40, math.MaxUint32},
		{"leiosVotePeriodLength", 41, math.MaxUint32},
		{"leiosDiffusionPeriodLength", 42, math.MaxUint32},
		{"leiosCommitteeSize", 43, math.MaxUint16},
		{"maxEndorserBlockReferencesSize", 45, math.MaxUint32},
		{"maxEndorserBlockTxsSize", 46, math.MaxUint32},
		{"maxRefScriptSizePerEndorserBlock", 48, math.MaxUint32},
		{"perasMinCandidateBlockAge", 49, math.MaxUint32},
		{"perasCertBoost", 51, math.MaxUint16},
		{"perasTargetCommitteeSize", 52, math.MaxUint16},
		{"perasBootstrapRound", 53, math.MaxUint32},
	}
	for _, field := range fields {
		t.Run(field.name, func(t *testing.T) {
			for _, value := range []struct {
				name string
				v    uint64
				bad  bool
			}{
				{name: "maximum", v: field.max},
				{name: "maximum plus one", v: field.max + 1, bad: true},
			} {
				t.Run(value.name, func(t *testing.T) {
					encoded, err := cbor.Encode(map[int]any{field.tag: value.v})
					require.NoError(t, err)
					var update DijkstraProtocolParameterUpdate
					err = update.UnmarshalCBOR(encoded)
					if value.bad {
						require.Error(t, err)
					} else {
						require.NoError(t, err)
					}
				})
			}
		})
	}
}

func TestDijkstraMaxPledgeLeverageNullUpdate(t *testing.T) {
	encoded, err := cbor.Encode(map[int]any{38: nil})
	require.NoError(t, err)
	var update DijkstraProtocolParameterUpdate
	require.NoError(t, update.UnmarshalCBOR(encoded))
	require.True(t, update.MaxPledgeLeverageSet)
	require.Nil(t, update.MaxPledgeLeverage)
	require.True(t, update.hasUpdate())
	require.NoError(t, validateDijkstraProtocolParameterUpdate(&update))

	update.SetCbor(nil)
	roundTrip, err := update.MarshalCBOR()
	require.NoError(t, err)
	var decoded DijkstraProtocolParameterUpdate
	require.NoError(t, decoded.UnmarshalCBOR(roundTrip))
	require.True(t, decoded.MaxPledgeLeverageSet)
	require.Nil(t, decoded.MaxPledgeLeverage)

	params := DijkstraProtocolParameters{
		MaxPledgeLeverage: &cbor.Rat{Rat: big.NewRat(3, 2)},
	}
	require.NoError(t, params.ApplyUpdate(&update))
	require.Nil(t, params.MaxPledgeLeverage)

	got := mustToPlutusData(t, update)
	want := data.NewMap([][2]data.PlutusData{{
		data.NewInteger(big.NewInt(38)),
		data.NewConstr(1),
	}})
	require.True(t, got.Equal(want))
	action := DijkstraParameterChangeGovAction{
		ParamUpdate: update,
	}
	wantAction := data.NewConstr(
		0,
		data.NewConstr(1),
		want,
		data.NewConstr(1),
	)
	require.True(t, mustToPlutusData(t, &action).Equal(wantAction))
}

// cardano-ledger types maxPledgeLeverage as a NonNegativeInterval and its
// ppuWellFormed has no zero check for it.
func TestDijkstraApplyUpdateAcceptsNonNegativeMaxPledgeLeverage(t *testing.T) {
	for _, leverage := range []*big.Rat{
		big.NewRat(0, 1),
		big.NewRat(1, 2),
		big.NewRat(10_001, 1),
	} {
		params := DijkstraProtocolParameters{
			MaxPledgeLeverage: &cbor.Rat{Rat: big.NewRat(3, 1)},
		}
		require.NoError(t, params.ApplyUpdate(&DijkstraProtocolParameterUpdate{
			MaxPledgeLeverage: &cbor.Rat{Rat: leverage},
		}))
		require.Equal(t, leverage, params.MaxPledgeLeverage.Rat)
	}
	params := DijkstraProtocolParameters{
		MaxPledgeLeverage: &cbor.Rat{Rat: big.NewRat(3, 1)},
	}
	require.Error(t, params.ApplyUpdate(&DijkstraProtocolParameterUpdate{
		MaxPledgeLeverage: &cbor.Rat{Rat: big.NewRat(-1, 1)},
	}))
	require.Equal(t, big.NewRat(3, 1), params.MaxPledgeLeverage.Rat)
}

func TestDijkstraProtocolParameterUpdateRejectsNullForNonNullableFields(
	t *testing.T,
) {
	tags := []int{0, 1, 5, 6, 14, 16, 17, 18, 20, 21, 25, 26, 30, 31}
	for tag := 34; tag <= 56; tag++ {
		if tag != 38 && tag != 53 {
			tags = append(tags, tag)
		}
	}
	for _, tag := range tags {
		t.Run(fmt.Sprintf("tag_%d", tag), func(t *testing.T) {
			encoded, err := cbor.Encode(map[int]any{0: uint(1), tag: nil})
			require.NoError(t, err)
			var update DijkstraProtocolParameterUpdate
			require.Error(t, update.UnmarshalCBOR(encoded))
		})
	}
}

func TestDijkstraProtocolParameterUpdateDomains(t *testing.T) {
	ratio := func(numerator, denominator int64) *cbor.Rat {
		return &cbor.Rat{Rat: big.NewRat(numerator, denominator)}
	}
	tests := []struct {
		name  string
		field map[int]any
		valid bool
	}{
		{
			name:  "positive stride multiplier",
			field: map[int]any{37: ratio(1, 1)},
			valid: true,
		},
		{
			name:  "positive leverage update",
			field: map[int]any{38: ratio(0, 1)},
			valid: true,
		},
		{
			name:  "negative leverage update",
			field: map[int]any{38: ratio(-1, 1)},
		},
		{name: "zero stride multiplier", field: map[int]any{37: ratio(0, 1)}},
		{
			name:  "negative stride multiplier",
			field: map[int]any{37: ratio(-1, 1)},
		},
		{
			name:  "min pool margin zero",
			field: map[int]any{39: ratio(0, 1)},
			valid: true,
		},
		{
			name:  "min pool margin one",
			field: map[int]any{39: ratio(1, 1)},
			valid: true,
		},
		{
			name:  "min pool margin below zero",
			field: map[int]any{39: ratio(-1, 1)},
		},
		{
			name:  "min pool margin above one",
			field: map[int]any{39: ratio(2, 1)},
		},
		{
			name:  "quorum threshold zero",
			field: map[int]any{44: ratio(0, 1)},
			valid: true,
		},
		{
			name:  "quorum threshold one",
			field: map[int]any{44: ratio(1, 1)},
			valid: true,
		},
		{
			name:  "quorum threshold below zero",
			field: map[int]any{44: ratio(-1, 1)},
		},
		{
			name:  "quorum threshold above one",
			field: map[int]any{44: ratio(2, 1)},
		},
		{
			name:  "positive Peras healing factor",
			field: map[int]any{50: ratio(1, 1)},
			valid: true,
		},
		{
			name:  "zero Peras healing factor",
			field: map[int]any{50: ratio(0, 1)},
		},
		{
			name:  "negative Peras healing factor",
			field: map[int]any{50: ratio(-1, 1)},
		},
		{
			name:  "Peras safety margin zero",
			field: map[int]any{54: ratio(0, 1)},
			valid: true,
		},
		{
			name:  "Peras safety margin one",
			field: map[int]any{54: ratio(1, 1)},
			valid: true,
		},
		{
			name:  "Peras safety margin below zero",
			field: map[int]any{54: ratio(-1, 1)},
		},
		{
			name:  "Peras safety margin above one",
			field: map[int]any{54: ratio(2, 1)},
		},
		{
			name:  "negative endorser memory",
			field: map[int]any{47: []int64{-1, 0}},
		},
		{
			name:  "negative endorser steps",
			field: map[int]any{47: []int64{0, -1}},
		},
		{
			name:  "zero endorser ex-units",
			field: map[int]any{47: []int64{0, 0}},
			valid: true,
		},
		{
			name:  "maximum endorser ex-units",
			field: map[int]any{47: []int64{math.MaxInt64, math.MaxInt64}},
			valid: true,
		},
		{name: "inherited negative a0", field: map[int]any{9: ratio(-1, 1)}},
		{
			name:  "inherited rho above unit interval",
			field: map[int]any{10: ratio(2, 1)},
		},
		{
			name:  "inherited tau below unit interval",
			field: map[int]any{11: ratio(-1, 1)},
		},
		{
			name:  "inherited negative execution memory price",
			field: map[int]any{19: []any{ratio(-1, 1), ratio(1, 1)}},
		},
		{
			name:  "inherited negative execution step price",
			field: map[int]any{19: []any{ratio(1, 1), ratio(-1, 1)}},
		},
		{
			name:  "inherited null execution price",
			field: map[int]any{0: uint(1), 19: []any{nil, ratio(1, 1)}},
		},
		{
			name:  "inherited negative tx ex-units",
			field: map[int]any{20: []int64{-1, 0}},
		},
		{
			name:  "inherited negative block ex-units",
			field: map[int]any{21: []int64{0, -1}},
		},
		{
			name: "inherited pool threshold above unit interval",
			field: map[int]any{25: conway.PoolVotingThresholds{
				MotionNoConfidence:    cbor.Rat{Rat: big.NewRat(1, 2)},
				CommitteeNormal:       cbor.Rat{Rat: big.NewRat(1, 2)},
				CommitteeNoConfidence: cbor.Rat{Rat: big.NewRat(1, 2)},
				HardForkInitiation:    cbor.Rat{Rat: big.NewRat(1, 2)},
				PpSecurityGroup:       cbor.Rat{Rat: big.NewRat(2, 1)},
			}},
		},
		{
			name: "inherited DRep threshold below unit interval",
			field: map[int]any{26: conway.DRepVotingThresholds{
				MotionNoConfidence:    cbor.Rat{Rat: big.NewRat(1, 2)},
				CommitteeNormal:       cbor.Rat{Rat: big.NewRat(1, 2)},
				CommitteeNoConfidence: cbor.Rat{Rat: big.NewRat(1, 2)},
				UpdateToConstitution:  cbor.Rat{Rat: big.NewRat(1, 2)},
				HardForkInitiation:    cbor.Rat{Rat: big.NewRat(1, 2)},
				PpNetworkGroup:        cbor.Rat{Rat: big.NewRat(1, 2)},
				PpEconomicGroup:       cbor.Rat{Rat: big.NewRat(1, 2)},
				PpTechnicalGroup:      cbor.Rat{Rat: big.NewRat(1, 2)},
				PpGovGroup:            cbor.Rat{Rat: big.NewRat(1, 2)},
				TreasuryWithdrawal:    cbor.Rat{Rat: big.NewRat(-1, 2)},
			}},
		},
		{
			name:  "inherited negative ref-script fee",
			field: map[int]any{33: ratio(-1, 1)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode(tc.field)
			require.NoError(t, err)
			var update DijkstraProtocolParameterUpdate
			err = update.UnmarshalCBOR(encoded)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestDijkstraProtocolParameterUpdateRejectsOutOfRangeRatios(t *testing.T) {
	tooWide := new(big.Int).Lsh(big.NewInt(1), 64)
	update := DijkstraProtocolParameterUpdate{
		RefScriptCostMultiplier: &cbor.Rat{Rat: new(big.Rat).SetInt(tooWide)},
	}
	require.Error(t, validateDijkstraProtocolParameterUpdateDomains(&update))

	max := new(big.Int).SetUint64(math.MaxUint64)
	valid := DijkstraProtocolParameterUpdate{
		RefScriptCostMultiplier: &cbor.Rat{
			Rat: new(big.Rat).SetFrac(max, big.NewInt(1)),
		},
	}
	require.NoError(t, validateDijkstraProtocolParameterUpdateDomains(&valid))

	invalidWireValues := map[string][]byte{
		// Both raw components are 2^64, which cbor.Rat reduces to 1/1.
		"oversized components that reduce into range": {
			0xa1, 0x18, 0x27, 0xd8, 0x1e, 0x82,
			0xc2, 0x49, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
			0xc2, 0x49, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		},
		"negative numerator and denominator that reduce into range": {
			0xa1, 0x18, 0x27, 0xd8, 0x1e, 0x82, 0x20, 0x20,
		},
		"negative denominator": {
			0xa1, 0x18, 0x27, 0xd8, 0x1e, 0x82, 0x01, 0x20,
		},
	}
	for name, raw := range invalidWireValues {
		t.Run(name, func(t *testing.T) {
			var decoded DijkstraProtocolParameterUpdate
			require.Error(t, decoded.UnmarshalCBOR(raw))
		})
	}

	wideRatio := cbor.RawMessage{
		0xd8, 0x1e, 0x82,
		0xc2, 0x49, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xc2, 0x49, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	for _, key := range []int{9, 10, 11, 33} {
		t.Run(
			fmt.Sprintf("inherited rational tag %d", key),
			func(t *testing.T) {
				raw, err := cbor.Encode(map[int]cbor.RawMessage{key: wideRatio})
				require.NoError(t, err)
				var decoded DijkstraProtocolParameterUpdate
				require.Error(t, decoded.UnmarshalCBOR(raw))
			},
		)
	}
	validRatio := cbor.RawMessage{0xd8, 0x1e, 0x82, 0x01, 0x02}
	for _, field := range []struct {
		key    int
		length int
	}{{19, 2}, {25, 5}, {26, 10}} {
		t.Run(
			fmt.Sprintf("inherited rational array tag %d", field.key),
			func(t *testing.T) {
				values := make([]cbor.RawMessage, field.length)
				for index := range values {
					values[index] = validRatio
				}
				values[0] = wideRatio
				array, err := cbor.Encode(values)
				require.NoError(t, err)
				raw, err := cbor.Encode(
					map[int]cbor.RawMessage{field.key: array},
				)
				require.NoError(t, err)
				var decoded DijkstraProtocolParameterUpdate
				require.Error(t, decoded.UnmarshalCBOR(raw))
			},
		)
	}

	maxBoundedComponents := []byte{
		0xa1, 0x18, 0x27, 0xd8, 0x1e, 0x82,
		0x1b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0x1b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	}
	var maxBounded DijkstraProtocolParameterUpdate
	require.NoError(t, maxBounded.UnmarshalCBOR(maxBoundedComponents))
}

func TestDijkstraProtocolParameterUpdateNullEncodingChangedParameters(
	t *testing.T,
) {
	var absent DijkstraProtocolParameterUpdate
	absentWire, err := absent.MarshalCBOR()
	require.NoError(t, err)
	var absentRoundTrip DijkstraProtocolParameterUpdate
	require.NoError(t, absentRoundTrip.UnmarshalCBOR(absentWire))
	require.False(t, absentRoundTrip.MaxPledgeLeverageSet)
	require.False(t, absentRoundTrip.hasUpdate())

	update := DijkstraProtocolParameterUpdate{MaxPledgeLeverageSet: true}
	encoded, err := update.MarshalCBOR()
	require.NoError(t, err)
	var decoded DijkstraProtocolParameterUpdate
	require.NoError(t, decoded.UnmarshalCBOR(encoded))
	require.True(t, decoded.MaxPledgeLeverageSet)
	require.Nil(t, decoded.MaxPledgeLeverage)

	got := mustToPlutusData(t, update)
	want := data.NewMap([][2]data.PlutusData{{
		data.NewInteger(big.NewInt(38)),
		data.NewConstr(1),
	}})
	require.True(t, got.Equal(want))

	ratioUpdate := DijkstraProtocolParameterUpdate{
		MaxPledgeLeverageSet: true,
		MaxPledgeLeverage:    &cbor.Rat{Rat: big.NewRat(3, 2)},
	}
	got = mustToPlutusData(t, ratioUpdate)
	want = data.NewMap([][2]data.PlutusData{{
		data.NewInteger(big.NewInt(38)),
		data.NewConstr(0, data.NewList(
			data.NewInteger(big.NewInt(3)),
			data.NewInteger(big.NewInt(2)),
		)),
	}})
	require.True(t, got.Equal(want))

	mixedWire, err := cbor.Encode(map[int]any{0: uint(44), 38: nil})
	require.NoError(t, err)
	var mixed DijkstraProtocolParameterUpdate
	require.NoError(t, mixed.UnmarshalCBOR(mixedWire))
	require.True(t, mixed.MaxPledgeLeverageSet)
	params := DijkstraProtocolParameters{
		ConwayProtocolParameters: conway.ConwayProtocolParameters{MinFeeA: 1},
		MaxPledgeLeverage:        &cbor.Rat{Rat: big.NewRat(3, 2)},
	}
	require.NoError(t, params.ApplyUpdate(&mixed))
	require.Equal(t, uint(44), params.MinFeeA)
	require.Nil(t, params.MaxPledgeLeverage)
}

func TestDijkstraProtocolParameterUpdateDecodesLeiosFields(t *testing.T) {
	quorum := cbor.Rat{Rat: big.NewRat(3, 4)}
	exUnits := common.ExUnits{Memory: 123, Steps: 456}
	updateCbor, err := cbor.Encode(map[uint]any{
		40: uint32(1000),
		41: uint32(2000),
		42: uint32(3000),
		43: uint16(42),
		44: quorum,
		45: uint32(500000),
		46: uint32(12000000),
		47: exUnits,
		48: uint32(1048576),
	})
	require.NoError(t, err)

	var update DijkstraProtocolParameterUpdate
	_, err = cbor.Decode(updateCbor, &update)
	require.NoError(t, err)
	require.Equal(t, updateCbor, update.Cbor())
	require.Equal(t, uint32(1000), *update.LeiosAnnouncementPeriodLength)
	require.Equal(t, uint32(2000), *update.LeiosVotePeriodLength)
	require.Equal(t, uint32(3000), *update.LeiosDiffusionPeriodLength)
	require.Equal(t, uint16(42), *update.LeiosCommitteeSize)
	require.Equal(t, 0, update.LeiosQuorumStakeThreshold.Cmp(quorum.Rat))
	require.Equal(t, uint32(500000), *update.MaxEndorserBlockReferencesSize)
	require.Equal(t, uint32(12000000), *update.MaxEndorserBlockTxsSize)
	require.Equal(t, exUnits, *update.MaxEndorserBlockExUnits)
	require.Equal(t, uint32(1048576), *update.MaxRefScriptSizePerEndorserBlock)

	var params DijkstraProtocolParameters
	params.Update(&update)
	require.Equal(t, uint32(1000), params.LeiosAnnouncementPeriodLength)
	require.Equal(t, uint32(2000), params.LeiosVotePeriodLength)
	require.Equal(t, uint32(3000), params.LeiosDiffusionPeriodLength)
	require.Equal(t, uint16(42), params.LeiosCommitteeSize)
	require.Equal(t, 0, params.LeiosQuorumStakeThreshold.Cmp(quorum.Rat))
	require.Equal(t, uint32(500000), params.MaxEndorserBlockReferencesSize)
	require.Equal(t, uint32(12000000), params.MaxEndorserBlockTxsSize)
	require.Equal(t, exUnits, params.MaxEndorserBlockExUnits)
	require.Equal(t, uint32(1048576), params.MaxRefScriptSizePerEndorserBlock)
}

func TestDijkstraProtocolParameterUpdateEncodesLeiosFields(t *testing.T) {
	announcement, vote, diffusion := uint32(1000), uint32(2000), uint32(3000)
	committee := uint16(42)
	references, txs, refScripts := uint32(
		500000,
	), uint32(
		12000000,
	), uint32(
		1048576,
	)
	exUnits := common.ExUnits{Memory: 123, Steps: 456}
	update := DijkstraProtocolParameterUpdate{
		LeiosAnnouncementPeriodLength:    &announcement,
		LeiosVotePeriodLength:            &vote,
		LeiosDiffusionPeriodLength:       &diffusion,
		LeiosCommitteeSize:               &committee,
		LeiosQuorumStakeThreshold:        &cbor.Rat{Rat: big.NewRat(3, 4)},
		MaxEndorserBlockReferencesSize:   &references,
		MaxEndorserBlockTxsSize:          &txs,
		MaxEndorserBlockExUnits:          &exUnits,
		MaxRefScriptSizePerEndorserBlock: &refScripts,
	}
	encoded, err := cbor.Encode(update)
	require.NoError(t, err)

	var fields map[uint]cbor.RawMessage
	_, err = cbor.Decode(encoded, &fields)
	require.NoError(t, err)
	for _, key := range []uint{40, 41, 42, 43, 44, 45, 46, 47, 48} {
		require.Contains(t, fields, key)
	}
}

func TestDijkstraProtocolParameterUpdateRoundTripsPerasAndReferenceInputFields(
	t *testing.T,
) {
	encoded, err := cbor.Encode(map[uint]any{
		49: uint32(10),
		50: &cbor.Rat{Rat: big.NewRat(3, 2)},
		51: uint16(11),
		52: uint16(12),
		53: uint32(13),
		54: &cbor.Rat{Rat: big.NewRat(1, 4)},
		55: uint64(14),
		56: uint64(15),
	})
	require.NoError(t, err)

	var update DijkstraProtocolParameterUpdate
	require.NoError(t, update.UnmarshalCBOR(encoded))
	require.Equal(t, uint32(10), *update.PerasMinCandidateBlockAge)
	require.Equal(t, big.NewRat(3, 2), update.PerasHealingFactor.Rat)
	require.Equal(t, uint16(11), *update.PerasCertBoost)
	require.Equal(t, uint16(12), *update.PerasTargetCommitteeSize)
	require.True(t, update.PerasBootstrapRoundSet)
	require.Equal(t, uint32(13), *update.PerasBootstrapRound)
	require.Equal(
		t,
		big.NewRat(1, 4),
		update.PerasQuorumThresholdSafetyMargin.Rat,
	)
	require.Equal(t, uint64(14), *update.RefInputsCostPerMultiAssetByte)
	require.Equal(t, uint64(14), *update.RefInputsCostPerMultiAssetPolicy)
	require.Equal(t, uint64(15), *update.RefInputsCostPerDatumByte)

	var params DijkstraProtocolParameters
	require.NoError(t, params.ApplyUpdate(&update))
	require.Equal(t, uint32(13), *params.PerasBootstrapRound)
	require.Equal(t, uint64(14), params.RefInputsCostPerMultiAssetPolicy)
	require.Equal(t, uint64(14), params.RefInputsCostPerMultiAssetByte)

	update.SetCbor(nil)
	reencoded, err := update.MarshalCBOR()
	require.NoError(t, err)
	var fields map[uint]cbor.RawMessage
	_, err = cbor.Decode(reencoded, &fields)
	require.NoError(t, err)
	for key := uint(49); key <= 56; key++ {
		require.Contains(t, fields, key)
	}
	wantPlutus := data.NewMap([][2]data.PlutusData{
		{data.NewInteger(big.NewInt(49)), data.NewInteger(big.NewInt(10))},
		{
			data.NewInteger(big.NewInt(50)),
			data.NewList(
				data.NewInteger(big.NewInt(3)),
				data.NewInteger(big.NewInt(2)),
			),
		},
		{data.NewInteger(big.NewInt(51)), data.NewInteger(big.NewInt(11))},
		{data.NewInteger(big.NewInt(52)), data.NewInteger(big.NewInt(12))},
		{
			data.NewInteger(big.NewInt(53)),
			data.NewConstr(0, data.NewInteger(big.NewInt(13))),
		},
		{
			data.NewInteger(big.NewInt(54)),
			data.NewList(
				data.NewInteger(big.NewInt(1)),
				data.NewInteger(big.NewInt(4)),
			),
		},
		{data.NewInteger(big.NewInt(55)), data.NewInteger(big.NewInt(14))},
		{data.NewInteger(big.NewInt(56)), data.NewInteger(big.NewInt(15))},
	})
	require.True(t, mustToPlutusData(t, update).Equal(wantPlutus))
	update.PerasHealingFactor.SetInt64(99)
	require.Equal(t, big.NewRat(3, 2), params.PerasHealingFactor.Rat)
	update.PerasQuorumThresholdSafetyMargin.SetInt64(99)
	require.Equal(
		t,
		big.NewRat(1, 4),
		params.PerasQuorumThresholdSafetyMargin.Rat,
	)
	*update.PerasBootstrapRound = 99
	require.Equal(t, uint32(13), *params.PerasBootstrapRound)
}

func TestDijkstraProtocolParameterUpdateClearsPerasBootstrapRound(
	t *testing.T,
) {
	encoded, err := cbor.Encode(map[uint]any{53: nil})
	require.NoError(t, err)
	var update DijkstraProtocolParameterUpdate
	require.NoError(t, update.UnmarshalCBOR(encoded))
	require.True(t, update.PerasBootstrapRoundSet)
	require.Nil(t, update.PerasBootstrapRound)

	bootstrapRound := uint32(99)
	params := DijkstraProtocolParameters{PerasBootstrapRound: &bootstrapRound}
	require.NoError(t, params.ApplyUpdate(&update))
	require.Nil(t, params.PerasBootstrapRound)

	want := data.NewMap([][2]data.PlutusData{{
		data.NewInteger(big.NewInt(53)),
		data.NewConstr(1),
	}})
	require.True(t, mustToPlutusData(t, update).Equal(want))
}

func TestDijkstraProtocolParameterUpdateRejectsGenesisOnlyLeiosFields(
	t *testing.T,
) {
	tests := []struct {
		name   string
		update DijkstraProtocolParameterUpdate
	}{
		{
			name: "committee stake coverage",
			update: DijkstraProtocolParameterUpdate{
				CommitteeStakeCoverage: &cbor.Rat{Rat: big.NewRat(99, 100)},
			},
		},
		{
			name: "legacy quorum stake threshold",
			update: DijkstraProtocolParameterUpdate{
				QuorumStakeThreshold: &cbor.Rat{Rat: big.NewRat(3, 4)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := cbor.Encode(tt.update)
			require.ErrorContains(t, err, "genesis-only settings")
			err = validateDijkstraProtocolParameterUpdate(&tt.update)
			require.ErrorContains(t, err, "genesis-only settings")
		})
	}
}

func dijkstraGenesisWithRequiredPerasIntervals() DijkstraGenesis {
	return DijkstraGenesis{
		PerasHealingFactor: &common.GenesisRat{Rat: big.NewRat(1, 1)},
		PerasQuorumThresholdSafetyMargin: &common.GenesisRat{
			Rat: big.NewRat(0, 1),
		},
	}
}

func TestDijkstraGenesisDecodesCurrentDevnetExample(t *testing.T) {
	genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(`{
  "maxRefScriptSizePerBlock": 1048576,
  "maxRefScriptSizePerTx": 204800,
  "refScriptCostStride": 25600,
  "refScriptCostMultiplier": 1.2,
  "perasHealingFactor": 1,
  "perasQuorumThresholdSafetyMargin": 0
}`))
	require.NoError(t, err)
	require.Equal(t, uint32(1048576), genesis.MaxRefScriptSizePerBlock)
	require.Equal(t, uint32(204800), genesis.MaxRefScriptSizePerTx)
	require.Equal(t, uint32(25600), genesis.RefScriptCostStride)
	require.Equal(t, 0, genesis.RefScriptCostMultiplier.Cmp(big.NewRat(6, 5)))

	var pparams DijkstraProtocolParameters
	require.NoError(t, pparams.UpdateFromGenesis(&genesis))
	require.Equal(t, uint32(1048576), pparams.MaxRefScriptSizePerBlock)
	require.Equal(t, uint32(204800), pparams.MaxRefScriptSizePerTx)
	require.Equal(t, uint32(25600), pparams.RefScriptCostStride)
	require.Equal(t, 0, pparams.RefScriptCostMultiplier.Cmp(big.NewRat(6, 5)))
}

func TestDijkstraGenesisLeiosStakeParameters(t *testing.T) {
	genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(`{
  "committeeStakeCoverage": 0.99,
  "quorumStakeThreshold": 0.75,
  "perasHealingFactor": 1,
  "perasQuorumThresholdSafetyMargin": 0
}`))
	require.NoError(t, err)

	var pparams DijkstraProtocolParameters
	require.NoError(t, pparams.UpdateFromGenesis(&genesis))
	require.Equal(
		t,
		0,
		pparams.CommitteeStakeCoverage.Cmp(big.NewRat(99, 100)),
	)
	require.Equal(
		t,
		0,
		pparams.QuorumStakeThreshold.Cmp(big.NewRat(3, 4)),
	)
}

func TestDijkstraGenesisDecodesLeiosProtocolParameters(t *testing.T) {
	genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(`{
  "leiosAnnouncementPeriodLength": 1000,
  "leiosVotePeriodLength": 2000,
  "leiosDiffusionPeriodLength": 3000,
  "leiosCommitteeSize": 42,
  "leiosQuorumStakeThreshold": 0.75,
  "plutusV4CostModel": [4000, 5000, 6000],
  "maxEndorserBlockReferencesSize": 500000,
  "maxEndorserBlockTxsSize": 12000000,
  "maxEndorserBlockExecutionUnits": {"memory": 123, "steps": 456},
  "maxRefScriptSizePerEndorserBlock": 1048576,
  "perasHealingFactor": 1,
  "perasQuorumThresholdSafetyMargin": 0
}`))
	require.NoError(t, err)

	var params DijkstraProtocolParameters
	require.NoError(t, params.UpdateFromGenesis(&genesis))
	require.Equal(t, uint32(1000), params.LeiosAnnouncementPeriodLength)
	require.Equal(t, uint32(2000), params.LeiosVotePeriodLength)
	require.Equal(t, uint32(3000), params.LeiosDiffusionPeriodLength)
	require.Equal(t, uint16(42), params.LeiosCommitteeSize)
	require.Equal(t, 0, params.LeiosQuorumStakeThreshold.Cmp(big.NewRat(3, 4)))
	require.Equal(t, uint32(500000), params.MaxEndorserBlockReferencesSize)
	require.Equal(t, uint32(12000000), params.MaxEndorserBlockTxsSize)
	require.Equal(
		t,
		common.ExUnits{Memory: 123, Steps: 456},
		params.MaxEndorserBlockExUnits,
	)
	require.Equal(t, uint32(1048576), params.MaxRefScriptSizePerEndorserBlock)
	require.Equal(t, []int64{4000, 5000, 6000}, params.CostModels[3])
}

func TestDijkstraGenesisDecodesPerasAndReferenceInputParameters(t *testing.T) {
	genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(`{
  "perasMinCandidateBlockAge": 10,
  "perasHealingFactor": 1.5,
  "perasCertBoost": 11,
  "perasTargetCommitteeSize": 12,
  "perasBootstrapRound": 13,
  "perasQuorumThresholdSafetyMargin": 0.25,
  "refInputsCostPerMultiAssetPolicy": 14,
  "refInputsCostPerDatumByte": 15
}`))
	require.NoError(t, err)

	var params DijkstraProtocolParameters
	require.NoError(t, params.UpdateFromGenesis(&genesis))
	require.Equal(t, uint32(10), params.PerasMinCandidateBlockAge)
	require.Equal(t, big.NewRat(3, 2), params.PerasHealingFactor.Rat)
	require.Equal(t, uint16(11), params.PerasCertBoost)
	require.Equal(t, uint16(12), params.PerasTargetCommitteeSize)
	require.Equal(t, uint32(13), *params.PerasBootstrapRound)
	require.Equal(
		t,
		big.NewRat(1, 4),
		params.PerasQuorumThresholdSafetyMargin.Rat,
	)
	require.Equal(t, uint64(14), params.RefInputsCostPerMultiAssetPolicy)
	require.Equal(t, uint64(15), params.RefInputsCostPerDatumByte)
}

func TestDijkstraGenesisDecodesMultiAssetByteCost(t *testing.T) {
	genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(`{
  "perasHealingFactor": 1,
  "perasQuorumThresholdSafetyMargin": 0,
  "refInputsCostPerMultiAssetByte": 14
}`))
	require.NoError(t, err)
	require.Equal(t, uint64(14), genesis.RefInputsCostPerMultiAssetByte)
	require.Equal(t, uint64(14), genesis.RefInputsCostPerMultiAssetPolicy)

	var params DijkstraProtocolParameters
	require.NoError(t, params.UpdateFromGenesis(&genesis))
	require.Equal(t, uint64(14), params.RefInputsCostPerMultiAssetByte)
	require.Equal(t, uint64(14), params.RefInputsCostPerMultiAssetPolicy)
}

func TestDijkstraGenesisRejectsConflictingMultiAssetCostNames(t *testing.T) {
	_, err := NewDijkstraGenesisFromReader(strings.NewReader(`{
  "refInputsCostPerMultiAssetByte": 14,
  "refInputsCostPerMultiAssetPolicy": 15
}`))
	require.ErrorContains(t, err, "conflicts")
}

func TestDijkstraParameterUpdateMultiAssetCostAliases(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"ApplyUpdate", "MarshalCBOR"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name      string
				canonical uint64
				legacy    uint64
				conflict  bool
			}{
				{"different", 14, 15, true},
				{"canonical zero", 0, 15, true},
				{"legacy zero", 14, 0, true},
				{"matching", 14, 14, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					fee := uint(11)
					update := DijkstraProtocolParameterUpdate{
						MinFeeA:                          &fee,
						RefInputsCostPerMultiAssetByte:   &tc.canonical,
						RefInputsCostPerMultiAssetPolicy: &tc.legacy,
					}
					var err error
					if operation == "ApplyUpdate" {
						params := DijkstraProtocolParameters{
							RefInputsCostPerMultiAssetByte:   7,
							RefInputsCostPerMultiAssetPolicy: 7,
						}
						params.MinFeeA = 9
						before := params
						err = params.ApplyUpdate(&update)
						if tc.conflict {
							require.Equal(t, before, params,
								"a rejected update must not change parameters")
						} else {
							require.Equal(t, fee, params.MinFeeA)
							require.Equal(t, tc.canonical,
								params.RefInputsCostPerMultiAssetByte)
							require.Equal(t, tc.canonical,
								params.RefInputsCostPerMultiAssetPolicy)
						}
					} else {
						_, err = update.MarshalCBOR()
					}
					if tc.conflict {
						require.ErrorIs(t, err,
							errRefInputsCostPerMultiAssetNameConflict)
					} else {
						require.NoError(t, err)
					}
				})
			}
		})
	}
}

func TestDijkstraProtocolParametersMultiAssetCostAliases(t *testing.T) {
	t.Parallel()
	encoded, err := os.ReadFile(
		"testdata/cardano_ledger_dijkstra_current_pparams.cbor",
	)
	require.NoError(t, err)
	var response []cbor.RawMessage
	_, err = cbor.Decode(encoded, &response)
	require.NoError(t, err)
	require.Len(t, response, 2)
	var valid DijkstraProtocolParameters
	require.NoError(t, valid.UnmarshalCBOR(response[0]))
	for _, tc := range []struct {
		name      string
		canonical uint64
		legacy    uint64
		want      uint64
		conflict  bool
	}{
		{"different", 14, 15, 0, true},
		{"matching", 14, 14, 14, false},
		{"canonical only", 14, 0, 14, false},
		{"legacy only", 0, 15, 15, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			params := valid
			params.RefInputsCostPerMultiAssetByte = tc.canonical
			params.RefInputsCostPerMultiAssetPolicy = tc.legacy
			wire, err := params.MarshalCBOR()
			if tc.conflict {
				require.ErrorIs(t, err,
					errRefInputsCostPerMultiAssetNameConflict)
				return
			}
			require.NoError(t, err)
			var decoded DijkstraProtocolParameters
			require.NoError(t, decoded.UnmarshalCBOR(wire))
			require.Equal(t, tc.want, decoded.RefInputsCostPerMultiAssetByte)
			require.Equal(t, tc.want, decoded.RefInputsCostPerMultiAssetPolicy)
		})
	}
}

func TestDijkstraGenesisDefaultsReferenceScriptFeeParameters(t *testing.T) {
	var pparams DijkstraProtocolParameters
	genesis := dijkstraGenesisWithRequiredPerasIntervals()
	require.NoError(t, pparams.UpdateFromGenesis(&genesis))
	require.Equal(
		t,
		uint32(conway.RefScriptCostStride),
		pparams.RefScriptCostStride,
	)
	require.NotNil(t, pparams.RefScriptCostMultiplier)
	require.Equal(
		t,
		0,
		pparams.RefScriptCostMultiplier.Cmp(big.NewRat(6, 5)),
	)
}

func TestDijkstraGenesisRejectsInvalidLeiosStakeParameters(t *testing.T) {
	genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(`{
  "committeeStakeCoverage": 0.75,
  "quorumStakeThreshold": 0.75,
  "perasHealingFactor": 1,
  "perasQuorumThresholdSafetyMargin": 0
}`))
	require.NoError(t, err)

	var pparams DijkstraProtocolParameters
	err = pparams.UpdateFromGenesis(&genesis)
	require.ErrorAs(t, err, &LeiosCommitteeStakeParametersError{})
}

func TestDijkstraGenesisRejectsInvalidRewardParameters(t *testing.T) {
	for _, test := range []struct {
		name         string
		genesis      string
		wantLeverage *big.Rat
		wantErr      bool
	}{
		{
			name:         "valid reward parameters",
			genesis:      `{"maxPledgeLeverage": 3.5, "minPoolMargin": 0.1, "perasHealingFactor": 1, "perasQuorumThresholdSafetyMargin": 0}`,
			wantLeverage: big.NewRat(7, 2),
		},
		{
			name:         "zero max pledge leverage",
			genesis:      `{"maxPledgeLeverage": 0, "minPoolMargin": 0.1, "perasHealingFactor": 1, "perasQuorumThresholdSafetyMargin": 0}`,
			wantLeverage: big.NewRat(0, 1),
		},
		{
			name:         "fractional max pledge leverage",
			genesis:      `{"maxPledgeLeverage": 0.25, "minPoolMargin": 0.1, "perasHealingFactor": 1, "perasQuorumThresholdSafetyMargin": 0}`,
			wantLeverage: big.NewRat(1, 4),
		},
		{
			name:    "negative max pledge leverage",
			genesis: `{"maxPledgeLeverage": -1, "maxRefScriptSizePerBlock": 123, "perasHealingFactor": 1, "perasQuorumThresholdSafetyMargin": 0}`,
			wantErr: true,
		},
		{
			name:    "min pool margin above one",
			genesis: `{"minPoolMargin": 1.1, "maxRefScriptSizePerBlock": 123, "perasHealingFactor": 1, "perasQuorumThresholdSafetyMargin": 0}`,
			wantErr: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			genesis, err := NewDijkstraGenesisFromReader(
				strings.NewReader(test.genesis),
			)
			require.NoError(t, err)

			params := DijkstraProtocolParameters{
				MaxRefScriptSizePerBlock: 77,
				MaxPledgeLeverage:        &cbor.Rat{Rat: big.NewRat(3, 1)},
			}
			err = params.UpdateFromGenesis(&genesis)
			if test.wantErr {
				require.Error(t, err)
				require.Equal(t, uint32(77), params.MaxRefScriptSizePerBlock)
				require.Equal(t, big.NewRat(3, 1), params.MaxPledgeLeverage.Rat)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.wantLeverage, params.MaxPledgeLeverage.Rat)
			require.Equal(t, big.NewRat(1, 10), params.MinPoolMargin.Rat)
		})
	}
}

func TestDijkstraGenesisRejectsInvalidPerasParametersAtomically(t *testing.T) {
	for _, input := range []string{
		`{"perasHealingFactor": 0, "perasQuorumThresholdSafetyMargin": 0, "perasMinCandidateBlockAge": 99}`,
		`{"perasHealingFactor": 1, "perasQuorumThresholdSafetyMargin": 1.1, "perasMinCandidateBlockAge": 99}`,
	} {
		genesis, err := NewDijkstraGenesisFromReader(strings.NewReader(input))
		require.NoError(t, err)
		params := DijkstraProtocolParameters{PerasMinCandidateBlockAge: 7}
		require.Error(t, params.UpdateFromGenesis(&genesis))
		require.Equal(t, uint32(7), params.PerasMinCandidateBlockAge)
	}
}

func TestDijkstraLeiosStakeParametersValidateSingleField(t *testing.T) {
	tests := []struct {
		name                   string
		committeeStakeCoverage *cbor.Rat
		quorumStakeThreshold   *cbor.Rat
		expectErr              bool
	}{
		{
			name:                   "valid coverage without quorum",
			committeeStakeCoverage: &cbor.Rat{Rat: big.NewRat(1, 2)},
		},
		{
			name:                 "valid quorum without coverage",
			quorumStakeThreshold: &cbor.Rat{Rat: big.NewRat(1, 2)},
		},
		{
			name:                   "invalid coverage without quorum",
			committeeStakeCoverage: &cbor.Rat{Rat: big.NewRat(0, 1)},
			expectErr:              true,
		},
		{
			name:                 "invalid quorum without coverage",
			quorumStakeThreshold: &cbor.Rat{Rat: big.NewRat(2, 1)},
			expectErr:            true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateLeiosCommitteeStakeParameters(
				tt.committeeStakeCoverage,
				tt.quorumStakeThreshold,
			)
			if tt.expectErr {
				require.ErrorAs(
					t,
					err,
					&LeiosCommitteeStakeParametersError{},
				)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestDijkstraGenesisOnlyLeiosParametersRejectProtocolUpdates(
	t *testing.T,
) {
	pparams := DijkstraProtocolParameters{
		MaxRefScriptSizePerBlock: 1000,
		CommitteeStakeCoverage:   &cbor.Rat{Rat: big.NewRat(99, 100)},
		QuorumStakeThreshold:     &cbor.Rat{Rat: big.NewRat(3, 4)},
	}
	maxRefScriptSizePerBlock := uint32(2000)
	update := &DijkstraProtocolParameterUpdate{
		MaxRefScriptSizePerBlock: &maxRefScriptSizePerBlock,
		CommitteeStakeCoverage:   &cbor.Rat{Rat: big.NewRat(4, 5)},
	}
	err := pparams.ApplyUpdate(update)
	require.ErrorContains(t, err, "genesis-only settings")
	require.Equal(t, uint32(1000), pparams.MaxRefScriptSizePerBlock)
	require.Equal(
		t,
		0,
		pparams.CommitteeStakeCoverage.Cmp(big.NewRat(99, 100)),
	)
	require.Equal(t, 0, pparams.QuorumStakeThreshold.Cmp(big.NewRat(3, 4)))
}

func TestDijkstraProtocolParametersUpdateDoesNotPartiallyApplyGenesisFields(
	t *testing.T,
) {
	pparams := DijkstraProtocolParameters{
		MaxRefScriptSizePerBlock: 1000,
		CommitteeStakeCoverage:   &cbor.Rat{Rat: big.NewRat(99, 100)},
		QuorumStakeThreshold:     &cbor.Rat{Rat: big.NewRat(3, 4)},
	}
	invalidCoverage := &cbor.Rat{Rat: big.NewRat(4, 5)}
	maxRefScriptSizePerBlock := uint32(2000)
	pparams.Update(&DijkstraProtocolParameterUpdate{
		MaxRefScriptSizePerBlock: &maxRefScriptSizePerBlock,
		CommitteeStakeCoverage:   invalidCoverage,
	})
	require.Equal(t, uint32(1000), pparams.MaxRefScriptSizePerBlock)
	require.Equal(
		t,
		0,
		pparams.CommitteeStakeCoverage.Cmp(big.NewRat(99, 100)),
	)
	require.Equal(t, 0, pparams.QuorumStakeThreshold.Cmp(big.NewRat(3, 4)))
}

func TestDijkstraProtocolParameterUpdateToPlutusDataCostModels(t *testing.T) {
	maxRefScriptSizePerBlock := uint32(1234)
	maxRefScriptSizePerTx := uint32(4321)
	refScriptCostStride := uint32(64)
	update := DijkstraProtocolParameterUpdate{
		CostModels: map[uint][]int64{
			3: {9, 8},
			1: {7},
		},
		MaxRefScriptSizePerBlock: &maxRefScriptSizePerBlock,
		MaxRefScriptSizePerTx:    &maxRefScriptSizePerTx,
		RefScriptCostStride:      &refScriptCostStride,
		RefScriptCostMultiplier:  &cbor.Rat{Rat: big.NewRat(5, 2)},
	}
	expected := data.NewMap([][2]data.PlutusData{
		{
			testPlutusInteger(18),
			data.NewMap([][2]data.PlutusData{
				{
					testPlutusInteger(1),
					data.NewList(testPlutusInteger(7)),
				},
				{
					testPlutusInteger(3),
					data.NewList(
						testPlutusInteger(9),
						testPlutusInteger(8),
					),
				},
			}),
		},
		{testPlutusInteger(34), testPlutusInteger(1234)},
		{testPlutusInteger(35), testPlutusInteger(4321)},
		{testPlutusInteger(36), testPlutusInteger(64)},
		{
			testPlutusInteger(37),
			data.NewList(testPlutusInteger(5), testPlutusInteger(2)),
		},
	})

	result := mustToPlutusData(t, update)
	require.True(t, expected.Equal(result), "got %#v", result)
}

func TestDijkstraParameterChangeGovActionDecodesDijkstraUpdateFields(
	t *testing.T,
) {
	maxRefScriptSizePerBlock := uint32(1000)
	action := &DijkstraParameterChangeGovAction{
		Type: uint(common.GovActionTypeParameterChange),
		ParamUpdate: DijkstraProtocolParameterUpdate{
			MaxRefScriptSizePerBlock: &maxRefScriptSizePerBlock,
		},
	}
	actionCbor, err := cbor.Encode(&DijkstraGovAction{Action: action})
	require.NoError(t, err)

	var decoded DijkstraGovAction
	_, err = cbor.Decode(actionCbor, &decoded)
	require.NoError(t, err)
	decodedAction, ok := decoded.Action.(*DijkstraParameterChangeGovAction)
	require.True(t, ok)
	require.NotNil(t, decodedAction.ParamUpdate.MaxRefScriptSizePerBlock)
	require.Equal(
		t,
		maxRefScriptSizePerBlock,
		*decodedAction.ParamUpdate.MaxRefScriptSizePerBlock,
	)
}

// TestDijkstraUpdateFromGenesis_PlutusV4CostModelNotAliased checks that
// UpdateFromGenesis copies the genesis PlutusV4 cost model, so mutating either
// side afterwards does not change the other.
func TestDijkstraUpdateFromGenesis_PlutusV4CostModelNotAliased(t *testing.T) {
	v4 := []int64{1, 2, 3}
	genesis := dijkstraGenesisWithRequiredPerasIntervals()
	genesis.PlutusV4CostModel = v4
	var params DijkstraProtocolParameters
	require.NoError(t, params.UpdateFromGenesis(&genesis))

	live, ok := params.CostModels[3]
	if !ok {
		t.Fatal("expected PlutusV4 cost model after UpdateFromGenesis")
	}
	live[0] = -1
	require.Equal(t, int64(1), v4[0])

	v4[1] = -1
	require.Equal(t, int64(2), live[1])
}

// TestDijkstraUpdate_CostModelsNotAliased checks that Update copies the
// update's cost-model slices through the Conway update it delegates to, so
// mutating either side afterwards does not change the other.
func TestDijkstraUpdate_CostModelsNotAliased(t *testing.T) {
	src0 := []int64{1, 2}
	src1 := []int64{3, 4}
	update := &DijkstraProtocolParameterUpdate{
		CostModels: map[uint][]int64{0: src0, 1: src1},
	}
	var params DijkstraProtocolParameters
	params.Update(update)

	live, ok := params.CostModels[1]
	if !ok {
		t.Fatal("expected cost model 1 after Update")
	}
	live[0] = -1
	require.Equal(t, []int64{3, 4}, src1)

	src0[0] = -1
	require.Equal(t, []int64{1, 2}, params.CostModels[0])
}

func TestDijkstraUpdateReturnsErrorOnInvalidCostModelLanguageID(t *testing.T) {
	params := &DijkstraProtocolParameters{}
	upd := &DijkstraProtocolParameterUpdate{
		CostModels: map[uint][]int64{256: {1}},
	}
	require.NotPanics(t, func() {
		require.Error(t, params.Update(upd))
	})
	_, err := upd.ToPlutusData()
	require.Error(t, err)
}

func TestDijkstraGovActionChainReportsUnconvertibleCostModels(t *testing.T) {
	for name, tc := range map[string]struct {
		costModels map[uint][]int64
		wantErr    bool
	}{
		"invalid": {map[uint][]int64{256: {1}}, true},
		"valid":   {map[uint][]int64{2: {1}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			action := &DijkstraParameterChangeGovAction{
				ParamUpdate: DijkstraProtocolParameterUpdate{
					CostModels: tc.costModels,
				},
			}
			govAction := DijkstraGovAction{Action: action}
			proposal := DijkstraProposalProcedure{PPGovAction: govAction}
			conversions := map[string]func() (data.PlutusData, error){
				"action":    action.ToPlutusData,
				"govaction": govAction.ToPlutusData,
				"proposal":  proposal.ToPlutusData,
			}
			for label, convert := range conversions {
				pd, err := convert()
				if tc.wantErr {
					require.Error(t, err, label)
					continue
				}
				require.NoError(t, err, label)
				require.NotNil(t, pd, label)
			}
		})
	}
}
