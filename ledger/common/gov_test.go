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
	"bytes"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGovernancePlutusDataUsesLedgerCredentialOrder(t *testing.T) {
	var scriptHash, keyHash CredentialHash
	copy(scriptHash[:], bytes.Repeat([]byte{0x11}, len(scriptHash)))
	copy(keyHash[:], bytes.Repeat([]byte{0x22}, len(keyHash)))
	scriptCredential := Credential{
		CredType:   CredentialTypeScriptHash,
		Credential: scriptHash,
	}
	keyCredential := Credential{
		CredType:   CredentialTypeAddrKeyHash,
		Credential: keyHash,
	}
	removed := []Credential{keyCredential, scriptCredential}
	added := map[*Credential]uint64{
		&keyCredential:    20,
		&scriptCredential: 10,
	}
	action := &UpdateCommitteeGovAction{Credentials: removed, CredEpochs: added}
	encodedAction := mustToPlutusData(t, action).(*data.Constr)
	removedData := encodedAction.Fields()[1].(*data.List)
	require.True(
		t,
		scriptCredential.ToPlutusData().Equal(removedData.Items()[0]),
	)
	require.True(t, keyCredential.ToPlutusData().Equal(removedData.Items()[1]))
	addedData := encodedAction.Fields()[2].(*data.Map)
	require.Equal(t, 2, len(addedData.Pairs()))
	require.True(
		t,
		scriptCredential.ToPlutusData().Equal(addedData.Pairs()[0][0]),
	)
	require.True(t, keyCredential.ToPlutusData().Equal(addedData.Pairs()[1][0]))

	other := &UpdateCommitteeGovAction{
		Credentials: []Credential{scriptCredential, keyCredential},
		CredEpochs: map[*Credential]uint64{
			&scriptCredential: 10,
			&keyCredential:    20,
		},
	}
	firstEncoding, err := data.Encode(mustToPlutusData(t, action))
	require.NoError(t, err)
	secondEncoding, err := data.Encode(mustToPlutusData(t, other))
	require.NoError(t, err)
	require.Equal(t, firstEncoding, secondEncoding)
}

func TestTreasuryWithdrawalPlutusDataUsesLedgerAddressOrder(t *testing.T) {
	hash := bytes.Repeat([]byte{0x33}, AddressHashSize)
	scriptAddress, err := NewAddressFromParts(
		AddressTypeNoneScript, AddressNetworkTestnet, nil, hash,
	)
	require.NoError(t, err)
	keyAddress, err := NewAddressFromParts(
		AddressTypeNoneKey, AddressNetworkTestnet, nil, hash,
	)
	require.NoError(t, err)
	key := &keyAddress
	script := &scriptAddress
	action := &TreasuryWithdrawalGovAction{
		Withdrawals: map[*Address]uint64{key: 2, script: 1},
	}
	encoded := mustToPlutusData(t, action).(*data.Constr).Fields()[0].(*data.Map)
	require.Len(t, encoded.Pairs(), 2)
	scriptData := script.ToPlutusData()
	if scriptData == nil {
		t.Fatal("expected script address Plutus data")
	}
	keyData := key.ToPlutusData()
	if keyData == nil {
		t.Fatal("expected key address Plutus data")
	}
	require.True(t, scriptData.Equal(encoded.Pairs()[0][0]))
	require.True(t, keyData.Equal(encoded.Pairs()[1][0]))

	other := &TreasuryWithdrawalGovAction{
		Withdrawals: map[*Address]uint64{script: 1, key: 2},
	}
	firstEncoding, err := data.Encode(mustToPlutusData(t, action))
	require.NoError(t, err)
	secondEncoding, err := data.Encode(mustToPlutusData(t, other))
	require.NoError(t, err)
	require.Equal(t, firstEncoding, secondEncoding)
}

func TestTreasuryWithdrawalMarshalCBORUsesLedgerAddressOrder(t *testing.T) {
	hash := bytes.Repeat([]byte{0x33}, AddressHashSize)
	scriptAddress, err := NewAddressFromParts(
		AddressTypeNoneScript, AddressNetworkTestnet, nil, hash,
	)
	require.NoError(t, err)
	keyAddress, err := NewAddressFromParts(
		AddressTypeNoneKey, AddressNetworkTestnet, nil, hash,
	)
	require.NoError(t, err)

	action := &TreasuryWithdrawalGovAction{
		Type: uint(GovActionTypeTreasuryWithdrawal),
		Withdrawals: map[*Address]uint64{
			&keyAddress:    2,
			&scriptAddress: 1,
		},
	}
	actual, err := cbor.Encode(action)
	require.NoError(t, err)

	withdrawals := appendCBORMapHeader(nil, 2)
	for _, item := range []struct {
		address *Address
		amount  uint64
	}{
		{address: &scriptAddress, amount: 1},
		{address: &keyAddress, amount: 2},
	} {
		encodedAddress, encodeErr := cbor.Encode(item.address)
		require.NoError(t, encodeErr)
		encodedAmount, encodeErr := cbor.Encode(item.amount)
		require.NoError(t, encodeErr)
		withdrawals = append(withdrawals, encodedAddress...)
		withdrawals = append(withdrawals, encodedAmount...)
	}
	expected, err := cbor.Encode([]any{
		uint(GovActionTypeTreasuryWithdrawal),
		cbor.RawMessage(withdrawals),
		nil,
	})
	require.NoError(t, err)
	require.Equal(t, expected, actual)
}

func TestVoterUnmarshalCBORValidTypes(t *testing.T) {
	for voterType := uint8(0); voterType <= VoterTypeStakingPoolKeyHash; voterType++ {
		t.Run(fmt.Sprintf("type_%d", voterType), func(t *testing.T) {
			encoded, err := cbor.Encode([]any{
				voterType,
				make([]byte, Blake2b224Size),
			})
			require.NoError(t, err)

			var voter Voter
			_, err = cbor.Decode(encoded, &voter)
			require.NoError(t, err)
			assert.Equal(t, voterType, voter.Type)
		})
	}
}

func TestVoterUnmarshalCBORRejectsInvalidTypes(t *testing.T) {
	for _, voterType := range []uint8{5, 255} {
		t.Run(fmt.Sprintf("type_%d", voterType), func(t *testing.T) {
			encoded, err := cbor.Encode([]any{
				voterType,
				make([]byte, Blake2b224Size),
			})
			require.NoError(t, err)

			var voter Voter
			_, err = cbor.Decode(encoded, &voter)
			require.ErrorContains(t, err, "invalid voter type")
		})
	}
}

func TestVotingProceduresMarshalCBORUsesLedgerMapOrder(t *testing.T) {
	var firstHash, secondHash [Blake2b224Size]byte
	for i := range firstHash {
		firstHash[i] = 0x11
		secondHash[i] = 0x22
	}
	var firstTxID, secondTxID [Blake2b256Size]byte
	for i := range firstTxID {
		firstTxID[i] = 0x11
		secondTxID[i] = 0x22
	}
	longFirstAction := GovActionId{
		TransactionId: firstTxID,
		GovActionIdx:  256,
	}
	shortSecondAction := GovActionId{
		TransactionId: secondTxID,
		GovActionIdx:  0,
	}
	actions := map[*GovActionId]VotingProcedure{
		&shortSecondAction: {Vote: GovVoteNo},
		&longFirstAction:   {Vote: GovVoteYes},
	}
	voters := []Voter{
		{Type: VoterTypeConstitutionalCommitteeHotKeyHash, Hash: secondHash},
		{Type: VoterTypeConstitutionalCommitteeHotScriptHash, Hash: secondHash},
		{Type: VoterTypeDRepKeyHash, Hash: secondHash},
		{Type: VoterTypeDRepScriptHash, Hash: secondHash},
		{Type: VoterTypeStakingPoolKeyHash, Hash: secondHash},
		{Type: VoterTypeConstitutionalCommitteeHotScriptHash, Hash: firstHash},
	}
	votingProcedures := VotingProcedures{}
	for i := range voters {
		votingProcedures[&voters[i]] = actions
	}

	actual, err := cbor.Encode(votingProcedures)
	require.NoError(t, err)

	orderedVoters := []Voter{
		voters[5],
		voters[1],
		voters[0],
		voters[3],
		voters[2],
		voters[4],
	}
	expected := appendCBORMapHeader(nil, uint64(len(orderedVoters)))
	for i := range orderedVoters {
		encodedVoter, encodeErr := cbor.Encode(&orderedVoters[i])
		require.NoError(t, encodeErr)
		expected = append(expected, encodedVoter...)

		expected = appendCBORMapHeader(expected, 2)
		for _, action := range []*GovActionId{
			&longFirstAction,
			&shortSecondAction,
		} {
			encodedAction, encodeErr := cbor.Encode(action)
			require.NoError(t, encodeErr)
			encodedProcedure, encodeErr := cbor.Encode(actions[action])
			require.NoError(t, encodeErr)
			expected = append(expected, encodedAction...)
			expected = append(expected, encodedProcedure...)
		}
	}
	require.Equal(t, expected, actual)
}

func TestGovernanceValueUnmarshalCBORRejectsNullAndUndefined(t *testing.T) {
	testCases := []struct {
		name   string
		decode func([]byte) error
	}{
		{
			name: "voter",
			decode: func(encoded []byte) error {
				var voter Voter
				return voter.UnmarshalCBOR(encoded)
			},
		},
		{
			name: "voting procedure",
			decode: func(encoded []byte) error {
				var procedure VotingProcedure
				return procedure.UnmarshalCBOR(encoded)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, cborData := range [][]byte{{0xf6}, {0xf7}} {
				require.Error(t, tc.decode(cborData))
			}
		})
	}
}

func TestVotingProcedureUnmarshalCBORVoteTypes(t *testing.T) {
	testCases := []struct {
		name    string
		vote    uint8
		wantErr bool
	}{
		{name: "no", vote: GovVoteNo},
		{name: "yes", vote: GovVoteYes},
		{name: "abstain", vote: GovVoteAbstain},
		{name: "invalid 3", vote: 3, wantErr: true},
		{name: "invalid 255", vote: 255, wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode([]any{tc.vote, nil})
			require.NoError(t, err)

			var procedure VotingProcedure
			_, err = cbor.Decode(encoded, &procedure)
			if tc.wantErr {
				require.ErrorContains(t, err, "invalid vote type")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.vote, procedure.Vote)
		})
	}
}

func TestVotingProcedureUnmarshalCBORRejectsExtraFields(t *testing.T) {
	encoded, err := cbor.Encode([]any{GovVoteYes, nil, uint8(0)})
	require.NoError(t, err)
	var procedure VotingProcedure
	require.Error(t, procedure.UnmarshalCBOR(encoded))
}

func TestVotingProcedureUnmarshalCBORAcceptsIndefiniteArray(t *testing.T) {
	var procedure VotingProcedure
	require.NoError(
		t,
		procedure.UnmarshalCBOR([]byte{0x9f, GovVoteYes, 0xf6, 0xff}),
	)
	require.Equal(t, GovVoteYes, procedure.Vote)
}

func TestVotingProceduresUnmarshalCBORVoterKeys(t *testing.T) {
	voter := Voter{Type: VoterTypeDRepKeyHash}
	actionId := GovActionId{}
	testCases := []struct {
		name    string
		votes   VotingProcedures
		wantErr bool
	}{
		{
			name: "valid voter",
			votes: VotingProcedures{
				&voter: {
					&actionId: {Vote: GovVoteYes},
				},
			},
		},
		{
			name: "nil voter",
			votes: VotingProcedures{
				nil: {},
			},
			wantErr: true,
		},
		{
			name: "nil action id",
			votes: VotingProcedures{
				&voter: {
					nil: {Vote: GovVoteYes},
				},
			},
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode(tc.votes)
			require.NoError(t, err)

			var votes VotingProcedures
			_, err = cbor.Decode(encoded, &votes)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Len(t, votes, 1)
		})
	}
}

func TestVotingProceduresUnmarshalCBORRejectsNullProcedure(t *testing.T) {
	voter := Voter{Type: VoterTypeDRepKeyHash}
	actionId := GovActionId{}
	encoded, err := cbor.Encode(map[*Voter]map[*GovActionId]any{
		&voter: {
			&actionId: nil,
		},
	})
	require.NoError(t, err)

	var votes VotingProcedures
	_, err = cbor.Decode(encoded, &votes)
	require.Error(t, err)
}

func TestVotingProceduresUnmarshalCBORRequiresNonEmptyMaps(t *testing.T) {
	voter := Voter{Type: VoterTypeDRepKeyHash}
	actionId := GovActionId{}
	testCases := []struct {
		name    string
		encode  func() ([]byte, error)
		wantErr bool
	}{
		{
			name: "valid nonempty maps",
			encode: func() ([]byte, error) {
				return cbor.Encode(VotingProcedures{
					&voter: {
						&actionId: {Vote: GovVoteYes},
					},
				})
			},
		},
		{
			name: "top level null",
			encode: func() ([]byte, error) {
				return []byte{0xf6}, nil
			},
			wantErr: true,
		},
		{
			name: "top level undefined",
			encode: func() ([]byte, error) {
				return []byte{0xf7}, nil
			},
			wantErr: true,
		},
		{
			name: "empty outer map",
			encode: func() ([]byte, error) {
				return cbor.Encode(VotingProcedures{})
			},
			wantErr: true,
		},
		{
			name: "null inner map",
			encode: func() ([]byte, error) {
				return cbor.Encode(map[*Voter]map[*GovActionId]VotingProcedure{
					&voter: nil,
				})
			},
			wantErr: true,
		},
		{
			name: "undefined inner map",
			encode: func() ([]byte, error) {
				return cbor.Encode(map[*Voter]cbor.RawMessage{
					&voter: {0xf7},
				})
			},
			wantErr: true,
		},
		{
			name: "empty inner map",
			encode: func() ([]byte, error) {
				return cbor.Encode(map[*Voter]map[*GovActionId]VotingProcedure{
					&voter: {},
				})
			},
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := tc.encode()
			require.NoError(t, err)

			var votes VotingProcedures
			_, err = cbor.Decode(encoded, &votes)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Len(t, votes, 1)
		})
	}
}

func TestTreasuryWithdrawalGovActionUnmarshalCBORAddressKeys(t *testing.T) {
	addressBytes := append([]byte{0xe0}, make([]byte, AddressHashSize)...)
	address, err := NewAddressFromBytes(addressBytes)
	require.NoError(t, err)
	testCases := []struct {
		name        string
		withdrawals map[*Address]uint64
		wantErr     bool
	}{
		{
			name: "valid address",
			withdrawals: map[*Address]uint64{
				&address: 1,
			},
		},
		{
			name: "nil address",
			withdrawals: map[*Address]uint64{
				nil: 1,
			},
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := cbor.Encode([]any{
				uint(GovActionTypeTreasuryWithdrawal),
				tc.withdrawals,
				nil,
			})
			require.NoError(t, err)

			var action TreasuryWithdrawalGovAction
			_, err = cbor.Decode(encoded, &action)
			if tc.wantErr {
				require.ErrorContains(t, err, "nil withdrawal address")
				return
			}
			require.NoError(t, err)
			require.Len(t, action.Withdrawals, 1)
		})
	}
}

// Ttests the ToPlutusData method for Voter types
func TestVoterToPlutusData(t *testing.T) {
	// Use the same hash value for all tests to avoid confusion
	testHash := [28]byte{
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
	}
	testHashBytes := []byte{
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
		0x11,
	}

	testCases := []struct {
		name          string
		voter         Voter
		expectedData  data.PlutusData
		expectedPanic string
	}{
		{
			name: "ConstitutionalCommitteeHotScriptHash",
			voter: Voter{
				Type: VoterTypeConstitutionalCommitteeHotScriptHash,
				Hash: testHash,
			},
			expectedData: data.NewConstr(
				0,
				data.NewConstr(1, data.NewByteString(testHashBytes)),
			),
		},
		{
			name: "ConstitutionalCommitteeHotKeyHash",
			voter: Voter{
				Type: VoterTypeConstitutionalCommitteeHotKeyHash,
				Hash: testHash,
			},
			expectedData: data.NewConstr(
				0,
				data.NewConstr(0, data.NewByteString(testHashBytes)),
			),
		},
		{
			name: "DRepScriptHash",
			voter: Voter{
				Type: VoterTypeDRepScriptHash,
				Hash: testHash,
			},
			expectedData: data.NewConstr(
				1,
				data.NewConstr(1, data.NewByteString(testHashBytes)),
			),
		},
		{
			name: "DRepKeyHash",
			voter: Voter{
				Type: VoterTypeDRepKeyHash,
				Hash: testHash,
			},
			expectedData: data.NewConstr(
				1,
				data.NewConstr(0, data.NewByteString(testHashBytes)),
			),
		},
		{
			name: "StakingPoolKeyHash",
			voter: Voter{
				Type: VoterTypeStakingPoolKeyHash,
				Hash: testHash,
			},
			expectedData: data.NewConstr(2, data.NewByteString(testHashBytes)),
		},
		{
			name: "UnknownType",
			voter: Voter{
				Type: 255, // Unknown type
				Hash: [28]byte{},
			},
			expectedData:  nil,
			expectedPanic: "unsupported voter type: 255",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			func() {
				defer func() {
					if r := recover(); r != nil {
						if tc.expectedPanic == "" {
							t.Fatalf("unexpected panic: %v", r)
						} else {
							if r != tc.expectedPanic {
								t.Errorf("did not get expected panic: got %v, wanted %s", r, tc.expectedPanic)
							}
						}
					}
				}()
				result := tc.voter.ToPlutusData()
				if tc.expectedPanic != "" {
					t.Errorf("did not panic as expected")
					return
				}
				if !reflect.DeepEqual(result, tc.expectedData) {
					t.Errorf(
						"ToPlutusData() = %#v, want %#v",
						result,
						tc.expectedData,
					)
				}
			}()
		})
	}
}

func TestVoterString(t *testing.T) {
	var zeroHash [28]byte
	var sequentialHash [28]byte
	for i := range sequentialHash {
		sequentialHash[i] = byte(i)
	}
	testCases := []struct {
		name  string
		voter Voter
		want  string
	}{
		{
			name: "CIP129CcHotKeyHash",
			voter: Voter{
				Type: VoterTypeConstitutionalCommitteeHotKeyHash,
				Hash: zeroHash,
			},
			want: "cc_hot1qgqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqvcdjk7",
		},
		{
			name: "CIP129CcHotScriptHash",
			voter: Voter{
				Type: VoterTypeConstitutionalCommitteeHotScriptHash,
				Hash: zeroHash,
			},
			want: "cc_hot1zvqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq9zprpe",
		},
		{
			name: "CIP129DRepKeyHash",
			voter: Voter{
				Type: VoterTypeDRepKeyHash,
				Hash: zeroHash,
			},
			want: "drep1ygqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq7vlc9n",
		},
		{
			name: "CIP129DRepScriptHash",
			voter: Voter{
				Type: VoterTypeDRepScriptHash,
				Hash: zeroHash,
			},
			want: "drep1xvqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqhknfj5",
		},
		{
			name: "StakingPoolKeyHash",
			voter: Voter{
				Type: VoterTypeStakingPoolKeyHash,
				Hash: sequentialHash,
			},
			want: "pool1qqqsyqcyq5rqwzqfpg9scrgwpugpzysnzs23v9ccrydpk35lkuk",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.voter.String())
		})
	}
	// Test unknown type returns descriptive string (doesn't panic)
	t.Run("UnknownType", func(t *testing.T) {
		result := Voter{Type: 99}.String()
		assert.Equal(t, "voter_unknown_99", result)
	})
}

// Tests the ToPlutusData method for Vote types
func TestVoteToPlutusData(t *testing.T) {
	testCases := []struct {
		name          string
		vote          Vote
		expectedData  data.PlutusData
		expectedPanic string
	}{
		{
			name:         "No",
			vote:         Vote(GovVoteNo),
			expectedData: data.NewConstr(0),
		},
		{
			name:         "Yes",
			vote:         Vote(GovVoteYes),
			expectedData: data.NewConstr(1),
		},
		{
			name:         "Abstain",
			vote:         Vote(GovVoteAbstain),
			expectedData: data.NewConstr(2),
		},
		{
			name:          "Unknown",
			vote:          Vote(255), // Unknown vote
			expectedData:  nil,
			expectedPanic: "unsupported vote type: 255",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			func() {
				defer func() {
					if r := recover(); r != nil {
						if tc.expectedPanic == "" {
							t.Fatalf("unexpected panic: %v", r)
						} else {
							if r != tc.expectedPanic {
								t.Errorf("did not get expected panic: got %v, wanted %s", r, tc.expectedPanic)
							}
						}
					}
				}()
				result := tc.vote.ToPlutusData()
				if tc.expectedPanic != "" {
					t.Errorf("did not panic as expected")
					return
				}
				if !reflect.DeepEqual(result, tc.expectedData) {
					t.Errorf(
						"ToPlutusData() = %#v, want %#v",
						result,
						tc.expectedData,
					)
				}
			}()
		})
	}
}

// Tests the ToPlutusData method for VotingProcedure types
func TestVotingProcedureToPlutusData(t *testing.T) {
	testCases := []struct {
		name          string
		procedure     VotingProcedure
		expectedData  data.PlutusData
		expectedPanic string
	}{
		{
			name: "NoVote",
			procedure: VotingProcedure{
				Vote: GovVoteNo,
			},
			expectedData: data.NewConstr(0),
		},
		{
			name: "YesVote",
			procedure: VotingProcedure{
				Vote: GovVoteYes,
			},
			expectedData: data.NewConstr(1),
		},
		{
			name: "AbstainVote",
			procedure: VotingProcedure{
				Vote: GovVoteAbstain,
			},
			expectedData: data.NewConstr(2),
		},
		{
			name: "UnknownVote",
			procedure: VotingProcedure{
				Vote: 255, // Unknown vote
			},
			expectedData:  nil,
			expectedPanic: "unsupported vote type: 255",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			func() {
				defer func() {
					if r := recover(); r != nil {
						if tc.expectedPanic == "" {
							t.Fatalf("unexpected panic: %v", r)
						} else {
							if r != tc.expectedPanic {
								t.Errorf("did not get expected panic: got %v, wanted %s", r, tc.expectedPanic)
							}
						}
					}
				}()
				result := tc.procedure.ToPlutusData()
				if tc.expectedPanic != "" {
					t.Errorf("did not panic as expected")
					return
				}
				if !reflect.DeepEqual(result, tc.expectedData) {
					t.Errorf(
						"ToPlutusData() = %#v, want %#v",
						result,
						tc.expectedData,
					)
				}
			}()
		})
	}
}

func TestVotingProceduresAddOrReplaceValueSemantics(t *testing.T) {
	voter := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x11,
	)
	action := testVotingProceduresGovActionId(0x22, 0)

	votes := VotingProcedures(nil)
	votes = votes.AddOrReplace(
		voter,
		action,
		VotingProcedure{Vote: GovVoteNo},
	)
	votes = votes.AddOrReplace(
		testVotingProceduresVoter(VoterTypeDRepKeyHash, 0x11),
		testVotingProceduresGovActionId(0x22, 0),
		VotingProcedure{Vote: GovVoteYes},
	)

	require.Len(t, votes, 1)
	_, actions, ok := votes.LookupVoter(voter)
	require.True(t, ok)
	require.Len(t, actions, 1)

	procedure, ok := votes.Lookup(voter, action)
	require.True(t, ok)
	assert.Equal(t, GovVoteYes, procedure.Vote)
}

func TestVotingProceduresAddOrReplaceDistinctActionsForOneVoter(
	t *testing.T,
) {
	voter := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x11,
	)
	action1 := testVotingProceduresGovActionId(0x22, 0)
	action2 := testVotingProceduresGovActionId(0x22, 1)

	votes := VotingProcedures(nil)
	votes = votes.AddOrReplace(
		voter,
		action1,
		VotingProcedure{Vote: GovVoteYes},
	)
	votes = votes.AddOrReplace(
		testVotingProceduresVoter(VoterTypeDRepKeyHash, 0x11),
		action2,
		VotingProcedure{Vote: GovVoteAbstain},
	)

	require.Len(t, votes, 1)
	_, actions, ok := votes.LookupVoter(voter)
	require.True(t, ok)
	require.Len(t, actions, 2)

	procedure1, ok := votes.Lookup(voter, action1)
	require.True(t, ok)
	assert.Equal(t, GovVoteYes, procedure1.Vote)

	procedure2, ok := votes.Lookup(voter, action2)
	require.True(t, ok)
	assert.Equal(t, GovVoteAbstain, procedure2.Vote)
}

func TestVotingProceduresAddOrReplaceDistinctVotersForOneAction(
	t *testing.T,
) {
	voter1 := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x11,
	)
	voter2 := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x12,
	)
	action := testVotingProceduresGovActionId(0x22, 0)

	votes := VotingProcedures(nil)
	votes = votes.AddOrReplace(
		voter1,
		action,
		VotingProcedure{Vote: GovVoteYes},
	)
	votes = votes.AddOrReplace(
		voter2,
		testVotingProceduresGovActionId(0x22, 0),
		VotingProcedure{Vote: GovVoteNo},
	)

	require.Len(t, votes, 2)

	procedure1, ok := votes.Lookup(voter1, action)
	require.True(t, ok)
	assert.Equal(t, GovVoteYes, procedure1.Vote)

	procedure2, ok := votes.Lookup(voter2, action)
	require.True(t, ok)
	assert.Equal(t, GovVoteNo, procedure2.Vote)
}

func TestVotingProceduresAddOrReplaceCopiesInputValues(t *testing.T) {
	voter := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x11,
	)
	action := testVotingProceduresGovActionId(0x22, 0)
	anchor := testVotingProceduresAnchor("https://example.com/a", 0x33)
	originalVoter := voter
	originalAction := action

	votes := VotingProcedures(nil).AddOrReplace(
		voter,
		action,
		VotingProcedure{
			Vote:   GovVoteYes,
			Anchor: anchor,
		},
	)

	voter.Hash[0] = 0xff
	action.GovActionIdx = 99
	anchor.Url = "https://example.com/changed"

	procedure, ok := votes.Lookup(originalVoter, originalAction)
	require.True(t, ok)
	require.NotNil(t, procedure.Anchor)
	assert.Equal(t, GovVoteYes, procedure.Vote)
	assert.Equal(t, "https://example.com/a", procedure.Anchor.Url)
}

func TestVotingProceduresCloneIndependence(t *testing.T) {
	voter := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x11,
	)
	action := testVotingProceduresGovActionId(0x22, 0)
	anchor := testVotingProceduresAnchor("https://example.com/a", 0x33)

	original := VotingProcedures(nil).AddOrReplace(
		voter,
		action,
		VotingProcedure{
			Vote:   GovVoteYes,
			Anchor: anchor,
		},
	)
	clone := original.Clone()

	cloneVoterKey, cloneActions, ok := clone.LookupVoter(voter)
	require.True(t, ok)
	require.NotNil(t, cloneActions)
	cloneActionKey, cloneProcedure, ok := clone.LookupGovActionId(
		voter,
		action,
	)
	require.True(t, ok)
	require.NotNil(t, cloneProcedure.Anchor)

	cloneVoterKey.Hash[0] = 0xff
	cloneActionKey.GovActionIdx = 99
	cloneProcedure.Anchor.Url = "https://example.com/changed"
	cloneActions[cloneActionKey] = VotingProcedure{Vote: GovVoteNo}

	originalProcedure, ok := original.Lookup(voter, action)
	require.True(t, ok)
	require.NotNil(t, originalProcedure.Anchor)
	assert.Equal(t, GovVoteYes, originalProcedure.Vote)
	assert.Equal(t, "https://example.com/a", originalProcedure.Anchor.Url)
}

func TestVotingProceduresClonePreservesNilActions(t *testing.T) {
	voter := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x11,
	)
	voterKey := voter
	original := VotingProcedures{
		&voterKey: nil,
	}

	clone := original.Clone()
	_, actions, ok := clone.LookupVoter(voter)

	require.True(t, ok)
	assert.Nil(t, actions)
}

func TestVotingProceduresAddOrReplaceCborEncodingUnchanged(t *testing.T) {
	voter := testVotingProceduresVoter(
		VoterTypeDRepKeyHash,
		0x11,
	)
	action := testVotingProceduresGovActionId(0x22, 0)
	procedure := VotingProcedure{
		Vote: GovVoteYes,
		Anchor: testVotingProceduresAnchor(
			"https://example.com/a",
			0x33,
		),
	}
	directVoter := voter
	directAction := action
	direct := VotingProcedures{
		&directVoter: {
			&directAction: procedure,
		},
	}
	viaHelper := VotingProcedures(nil).AddOrReplace(
		voter,
		action,
		procedure,
	)

	directCbor, err := cbor.Encode(direct)
	require.NoError(t, err)
	helperCbor, err := cbor.Encode(viaHelper)
	require.NoError(t, err)
	assert.Equal(t, directCbor, helperCbor)
}

func TestGovActionIdToPlutusData(t *testing.T) {
	txId := [32]byte{1, 2, 3, 4}
	govActionId := &GovActionId{
		TransactionId: txId,
		GovActionIdx:  42,
	}

	pd := govActionId.ToPlutusData()
	constr, ok := pd.(*data.Constr)
	assert.True(t, ok)
	assert.Equal(t, big.NewInt(0), constr.Tag)
	assert.Len(t, constr.Fields(), 2)
}

func TestHardForkInitiationGovActionToPlutusData(t *testing.T) {
	action := &HardForkInitiationGovAction{
		ActionId: &GovActionId{},
		ProtocolVersion: struct {
			cbor.StructAsArray
			Major uint
			Minor uint
		}{
			Major: 8,
			Minor: 0,
		},
	}

	pd := mustToPlutusData(t, action)
	constr, ok := pd.(*data.Constr)
	assert.True(t, ok)
	assert.Equal(t, big.NewInt(1), constr.Tag)
	assert.Len(t, constr.Fields(), 2)
}

func TestTreasuryWithdrawalGovActionToPlutusData(t *testing.T) {
	addr := Address{}
	withdrawals := map[*Address]uint64{
		&addr: 5000000,
	}

	action := &TreasuryWithdrawalGovAction{
		Withdrawals: withdrawals,
		PolicyHash:  []byte{1, 2, 3},
	}

	pd := mustToPlutusData(t, action)
	constr, ok := pd.(*data.Constr)
	assert.True(t, ok)
	assert.Equal(t, big.NewInt(2), constr.Tag)
	assert.Len(t, constr.Fields(), 2)
}

func TestTreasuryWithdrawalGovActionToPlutusDataCanonicalizesAddressOrder(
	t *testing.T,
) {
	newRewardAddress := func(addressType, network, hash byte) Address {
		encoded := make([]byte, 1+AddressHashSize)
		encoded[0] = addressType<<4 | network
		for idx := 1; idx < len(encoded); idx++ {
			encoded[idx] = hash
		}
		address, err := NewAddressFromBytes(encoded)
		require.NoError(t, err)
		return address
	}
	key := newRewardAddress(0xe, 0, 0x01)
	script := newRewardAddress(0xf, 0, 0x02)
	otherNetwork := newRewardAddress(0xf, 1, 0x00)
	first := &TreasuryWithdrawalGovAction{
		Withdrawals: map[*Address]uint64{&otherNetwork: 3, &key: 1, &script: 2},
	}
	second := &TreasuryWithdrawalGovAction{
		Withdrawals: map[*Address]uint64{&script: 2, &otherNetwork: 3, &key: 1},
	}
	firstData := mustToPlutusData(t, first)
	secondData := mustToPlutusData(t, second)
	require.Equal(t, firstData, secondData)
	firstCbor, err := data.Encode(firstData)
	require.NoError(t, err)
	secondCbor, err := data.Encode(secondData)
	require.NoError(t, err)
	require.Equal(t, firstCbor, secondCbor)
	constr := firstData.(*data.Constr)
	withdrawals := constr.Fields()[0].(*data.Map)
	want := []data.PlutusData{
		script.ToPlutusData(),
		key.ToPlutusData(),
		otherNetwork.ToPlutusData(),
	}
	for idx, pair := range withdrawals.Pairs() {
		require.Equal(t, want[idx], pair[0])
	}
}

func TestNoConfidenceGovActionToPlutusData(t *testing.T) {
	action := &NoConfidenceGovAction{
		ActionId: &GovActionId{},
	}

	pd := mustToPlutusData(t, action)
	constr, ok := pd.(*data.Constr)
	assert.True(t, ok)
	assert.Equal(t, big.NewInt(3), constr.Tag)
	assert.Len(t, constr.Fields(), 1)
}

func TestUpdateCommitteeGovActionToPlutusData(t *testing.T) {
	cred := Credential{
		CredType:   CredentialTypeAddrKeyHash,
		Credential: NewBlake2b224([]byte("test")),
	}
	creds := []Credential{cred}
	credEpochs := map[*Credential]uint64{
		&cred: 42,
	}

	// Test with zero value Rat
	t.Run("ZeroValueRat", func(t *testing.T) {
		action := &UpdateCommitteeGovAction{
			ActionId:    &GovActionId{},
			Credentials: creds,
			CredEpochs:  credEpochs,
			Quorum:      cbor.Rat{}, // Zero value
		}

		pd := mustToPlutusData(t, action)
		assert.NotNil(t, pd)

		constr, ok := pd.(*data.Constr)
		assert.True(t, ok)
		assert.Equal(t, big.NewInt(4), constr.Tag)

		innerConstr, ok := constr.Fields()[3].(*data.Constr)
		assert.True(t, ok)
		assert.Equal(t, big.NewInt(0), innerConstr.Tag)

		// Verify default values were used
		num, ok := innerConstr.Fields()[0].(*data.Integer)
		assert.True(t, ok)
		assert.Equal(t, int64(0), num.Inner.Int64())

		den, ok := innerConstr.Fields()[1].(*data.Integer)
		assert.True(t, ok)
		assert.Equal(t, int64(1), den.Inner.Int64())
	})

	t.Run("NilCase", func(t *testing.T) {
	})
}

func TestUpdateCommitteeGovActionToPlutusDataCanonicalizesCollections(
	t *testing.T,
) {
	key := Credential{
		CredType: CredentialTypeAddrKeyHash,
		Credential: Blake2b224{
			0x02,
		},
	}
	scriptLow := Credential{
		CredType: CredentialTypeScriptHash,
		Credential: Blake2b224{
			0x01,
		},
	}
	scriptHigh := Credential{
		CredType: CredentialTypeScriptHash,
		Credential: Blake2b224{
			0x02,
		},
	}
	keyPtr, scriptLowPtr, scriptHighPtr := key, scriptLow, scriptHigh
	first := &UpdateCommitteeGovAction{
		Credentials: []Credential{key, scriptHigh, scriptLow},
		CredEpochs: map[*Credential]uint64{
			&keyPtr:        3,
			&scriptHighPtr: 2,
			&scriptLowPtr:  1,
		},
		Quorum: cbor.Rat{Rat: big.NewRat(1, 2)},
	}
	second := &UpdateCommitteeGovAction{
		Credentials: []Credential{scriptLow, key, scriptHigh},
		CredEpochs: map[*Credential]uint64{
			&scriptLowPtr:  1,
			&keyPtr:        3,
			&scriptHighPtr: 2,
		},
		Quorum: cbor.Rat{Rat: big.NewRat(1, 2)},
	}
	firstData := mustToPlutusData(t, first)
	secondData := mustToPlutusData(t, second)
	require.Equal(t, firstData, secondData)
	wantCredentialOrder := []data.PlutusData{
		scriptLow.ToPlutusData(),
		scriptHigh.ToPlutusData(),
		key.ToPlutusData(),
	}
	constr := firstData.(*data.Constr)
	removals := constr.Fields()[1].(*data.List)
	require.Equal(t, wantCredentialOrder, removals.Items())
	additions := constr.Fields()[2].(*data.Map)
	require.Len(t, additions.Pairs(), 3)
	for idx, pair := range additions.Pairs() {
		require.Equal(t, wantCredentialOrder[idx], pair[0])
	}
	firstCbor, err := data.Encode(firstData)
	require.NoError(t, err)
	secondCbor, err := data.Encode(secondData)
	require.NoError(t, err)
	require.Equal(t, firstCbor, secondCbor)
}

func TestUpdateCommitteeGovActionEncodesCredentialSet(t *testing.T) {
	key := Credential{
		CredType: CredentialTypeAddrKeyHash,
		Credential: Blake2b224{
			0x02,
		},
	}
	scriptLow := Credential{
		CredType: CredentialTypeScriptHash,
		Credential: Blake2b224{
			0x01,
		},
	}
	scriptHigh := Credential{
		CredType: CredentialTypeScriptHash,
		Credential: Blake2b224{
			0x02,
		},
	}
	keyPtr, scriptLowPtr, scriptHighPtr := key, scriptLow, scriptHigh
	action := UpdateCommitteeGovAction{
		Type:        uint(GovActionTypeUpdateCommittee),
		Credentials: []Credential{key, scriptHigh, scriptLow},
		CredEpochs: map[*Credential]uint64{
			&keyPtr:        3,
			&scriptHighPtr: 2,
			&scriptLowPtr:  1,
		},
		Quorum: cbor.Rat{Rat: big.NewRat(1, 2)},
	}
	got, err := cbor.Encode(action)
	require.NoError(t, err)
	credentials := []Credential{scriptLow, scriptHigh, key}
	epochs := []uint64{1, 2, 3}
	wantEpochMap := appendCBORMapHeader(nil, uint64(len(credentials)))
	for index, credential := range credentials {
		encodedCredential, err := cbor.Encode(&credential)
		require.NoError(t, err)
		encodedEpoch, err := cbor.Encode(epochs[index])
		require.NoError(t, err)
		wantEpochMap = append(wantEpochMap, encodedCredential...)
		wantEpochMap = append(wantEpochMap, encodedEpoch...)
	}
	credentialSet := cbor.NewSetType(credentials, true)
	want, err := cbor.Encode([]any{
		action.Type,
		action.ActionId,
		&credentialSet,
		cbor.RawMessage(wantEpochMap),
		action.Quorum,
	})
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestNewConstitutionGovActionToPlutusData(t *testing.T) {
	action := &NewConstitutionGovAction{
		ActionId: &GovActionId{},
		Constitution: struct {
			cbor.StructAsArray
			Anchor     GovAnchor
			ScriptHash []byte
		}{
			ScriptHash: []byte{1, 2, 3},
		},
	}

	pd := mustToPlutusData(t, action)
	constr, ok := pd.(*data.Constr)
	assert.True(t, ok)
	assert.Equal(t, big.NewInt(5), constr.Tag)
	assert.Len(t, constr.Fields(), 2)
}

func TestInfoGovActionToPlutusData(t *testing.T) {
	action := &InfoGovAction{}

	pd := mustToPlutusData(t, action)
	constr, ok := pd.(*data.Constr)
	assert.True(t, ok)
	assert.Equal(t, big.NewInt(6), constr.Tag)
	assert.Len(t, constr.Fields(), 0)
}

// TestGovActionIdString tests CIP-0129 bech32 encoding for governance action IDs.
func TestGovActionIdString(t *testing.T) {
	testCases := []struct {
		name        string
		govActionId GovActionId
		wantPrefix  string
	}{
		{
			name: "ZeroTxIdZeroIdx",
			govActionId: GovActionId{
				TransactionId: [32]byte{},
				GovActionIdx:  0,
			},
			wantPrefix: "gov_action",
		},
		{
			name: "NonZeroTxIdWithIdx",
			govActionId: GovActionId{
				TransactionId: [32]byte{
					0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08,
					0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10,
					0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18,
					0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20,
				},
				GovActionIdx: 42,
			},
			wantPrefix: "gov_action",
		},
		{
			name: "MaxValidActionIdx",
			govActionId: GovActionId{
				TransactionId: [32]byte{
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
					0xff,
				},
				GovActionIdx: 255,
			},
			wantPrefix: "gov_action",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := tc.govActionId.String()
			assert.True(
				t,
				len(result) > len(tc.wantPrefix),
				"result should be longer than prefix",
			)
			assert.Equal(
				t,
				tc.wantPrefix+"1",
				result[:len(tc.wantPrefix)+1],
				"should have correct prefix",
			)
		})
	}

	// An index the CIP-0129 bech32 payload cannot carry renders as the
	// non-bech32 sentinel instead, in both cases the wire format allows.
	for _, idx := range []uint32{256, 65535} {
		t.Run(
			fmt.Sprintf("SentinelOnIndexExceedsLimit/%d", idx),
			func(t *testing.T) {
				govActionId := GovActionId{
					TransactionId: [32]byte{},
					GovActionIdx:  idx,
				}
				result := govActionId.String()
				assert.Equal(
					t,
					fmt.Sprintf("%x#%d", [32]byte{}, idx),
					result,
				)
				assert.NotContains(t, result, "gov_action1")
			},
		)
	}
}

func TestGovAnchorUnmarshalCBORURLLength(t *testing.T) {
	dataHash := make([]byte, 32)
	_, err := NewGovAnchor(strings.Repeat("x", 128), dataHash)
	require.NoError(t, err)
	_, err = NewGovAnchor(strings.Repeat("x", 129), dataHash)
	require.ErrorIs(t, err, ErrGovAnchorURLTooLong)

	for _, tc := range []struct {
		length  int
		wantErr bool
	}{
		{length: 128},
		{length: 129, wantErr: true},
	} {
		t.Run(fmt.Sprintf("length_%d", tc.length), func(t *testing.T) {
			encoded, err := cbor.Encode([]any{
				strings.Repeat("x", tc.length), dataHash,
			})
			require.NoError(t, err)
			var anchor GovAnchor
			_, err = cbor.Decode(encoded, &anchor)
			if tc.wantErr {
				require.ErrorIs(t, err, ErrGovAnchorURLTooLong)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestGovAnchorUnmarshalCBORRejectsIndefiniteURL(t *testing.T) {
	wire := []byte{0x82, 0x7f, 0x61, 'x', 0xff, 0x58, 0x20}
	wire = append(wire, make([]byte, 32)...)
	var anchor GovAnchor
	_, err := cbor.Decode(wire, &anchor)
	require.Error(t, err)
}

func TestGovAnchorUnmarshalCBORRejectsExtraFields(t *testing.T) {
	encoded, err := cbor.Encode(
		[]any{"https://example.com", make([]byte, 32), uint8(0)},
	)
	require.NoError(t, err)
	var anchor GovAnchor
	require.Error(t, anchor.UnmarshalCBOR(encoded))
}

func TestVoterTextRoundTrip(t *testing.T) {
	var zeroHash [28]byte
	var sequentialHash [28]byte
	for i := range sequentialHash {
		sequentialHash[i] = byte(i)
	}
	testCases := []struct {
		name  string
		voter Voter
	}{
		{
			name: "CcHotKeyHash",
			voter: Voter{
				Type: VoterTypeConstitutionalCommitteeHotKeyHash,
				Hash: zeroHash,
			},
		},
		{
			name: "CcHotScriptHash",
			voter: Voter{
				Type: VoterTypeConstitutionalCommitteeHotScriptHash,
				Hash: zeroHash,
			},
		},
		{
			name:  "DRepKeyHash",
			voter: Voter{Type: VoterTypeDRepKeyHash, Hash: sequentialHash},
		},
		{
			name:  "DRepScriptHash",
			voter: Voter{Type: VoterTypeDRepScriptHash, Hash: sequentialHash},
		},
		{
			name: "StakingPoolKeyHash",
			voter: Voter{
				Type: VoterTypeStakingPoolKeyHash,
				Hash: sequentialHash,
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			text, err := tc.voter.MarshalText()
			require.NoError(t, err)
			var decoded Voter
			require.NoError(t, decoded.UnmarshalText(text))
			assert.Equal(t, tc.voter.Type, decoded.Type)
			assert.Equal(t, tc.voter.Hash, decoded.Hash)
		})
	}
}

func testVotingProceduresVoter(voterType uint8, seed byte) Voter {
	var hash [28]byte
	for i := range hash {
		hash[i] = seed + byte(i)
	}
	return Voter{
		Type: voterType,
		Hash: hash,
	}
}

func testVotingProceduresGovActionId(seed byte, idx uint32) GovActionId {
	var txId [32]byte
	for i := range txId {
		txId[i] = seed + byte(i)
	}
	return GovActionId{
		TransactionId: txId,
		GovActionIdx:  idx,
	}
}

func testVotingProceduresAnchor(url string, seed byte) *GovAnchor {
	var dataHash [32]byte
	for i := range dataHash {
		dataHash[i] = seed + byte(i)
	}
	return &GovAnchor{
		Url:      url,
		DataHash: dataHash,
	}
}

func TestVoterMarshalTextUnknownType(t *testing.T) {
	v := Voter{Type: 99}
	_, err := v.MarshalText()
	assert.Error(t, err)
}

func TestVoterUnmarshalTextErrors(t *testing.T) {
	testCases := []struct {
		name  string
		input string
	}{
		{"InvalidBech32", "not-valid-bech32!!!"},
		{
			"UnknownPrefix",
			"unknown1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq2uwmrs",
		},
		{
			"CcHotWithDRepType",
			"cc_hot1ygqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq7guj37",
		},
		{
			"DRepWithCcHotType",
			"drep1qgqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqvuwczn",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var v Voter
			assert.Error(t, v.UnmarshalText([]byte(tc.input)))
		})
	}
}

func TestGovActionIdTextRoundTrip(t *testing.T) {
	testCases := []struct {
		name        string
		govActionId GovActionId
	}{
		{
			name: "ZeroTxIdZeroIdx",
			govActionId: GovActionId{
				TransactionId: [32]byte{},
				GovActionIdx:  0,
			},
		},
		{
			name: "NonZeroTxIdWithIdx",
			govActionId: GovActionId{
				TransactionId: [32]byte{
					0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08,
					0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10,
					0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18,
					0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20,
				},
				GovActionIdx: 42,
			},
		},
		{
			name: "MaxValidIdx",
			govActionId: GovActionId{
				TransactionId: [32]byte{0xff},
				GovActionIdx:  255,
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			text, err := tc.govActionId.MarshalText()
			require.NoError(t, err)
			var decoded GovActionId
			require.NoError(t, decoded.UnmarshalText(text))
			assert.Equal(t, tc.govActionId.TransactionId, decoded.TransactionId)
			assert.Equal(t, tc.govActionId.GovActionIdx, decoded.GovActionIdx)
		})
	}
}

func TestGovActionIdMarshalTextNil(t *testing.T) {
	var id *GovActionId
	_, err := id.MarshalText()
	assert.Error(t, err)
}

func TestGovActionIdMarshalTextOverflow(t *testing.T) {
	id := &GovActionId{GovActionIdx: 256}
	_, err := id.MarshalText()
	assert.Error(t, err)
}

func TestGovActionIdUnmarshalTextErrors(t *testing.T) {
	testCases := []struct {
		name  string
		input string
	}{
		{"InvalidBech32", "not-valid!!!"},
		{
			"WrongPrefix",
			"pool1qqqsyqcyq5rqwzqfpg9scrgwpugpzysnzs23v9ccrydpk35lkuk",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var id GovActionId
			assert.Error(t, id.UnmarshalText([]byte(tc.input)))
		})
	}
}
