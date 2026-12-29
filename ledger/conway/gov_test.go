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
	"fmt"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConwayVotingProcedureCBOR(t *testing.T) {
	definite := []byte{0x82, common.GovVoteYes, 0xf6}
	var procedure ConwayVotingProcedure
	_, err := cbor.DecodeExact(definite, &procedure)
	require.NoError(t, err)

	reencoded, err := cbor.Encode(procedure)
	require.NoError(t, err)
	require.Equal(t, definite, reencoded)

	_, err = cbor.DecodeExact(
		[]byte{0x9f, common.GovVoteYes, 0xf6, 0xff},
		&procedure,
	)
	require.ErrorContains(
		t,
		err,
		"Conway voting procedure must be a definite-length CBOR array",
	)
}

func TestConwayProposalProcedureToPlutusData(t *testing.T) {
	addr := common.Address{}
	action := &common.InfoGovAction{}

	pp := &ConwayProposalProcedure{
		PPDeposit:       1000000,
		PPRewardAccount: addr,
		PPGovAction:     ConwayGovAction{Action: action},
	}

	pd := mustToPlutusData(t, pp)
	constr, ok := pd.(*data.Constr)
	assert.True(t, ok)
	assert.Equal(t, big.NewInt(0), constr.Tag)
	assert.Len(t, constr.Fields(), 3)
}

func TestConwayGovActionHardForkProtocolVersionMajorBound(t *testing.T) {
	for _, test := range []struct {
		major   uint
		wantErr bool
	}{
		{major: 12},
		{major: 13, wantErr: true},
	} {
		t.Run(fmt.Sprintf("major_%d", test.major), func(t *testing.T) {
			encoded, err := cbor.Encode([]any{
				uint(common.GovActionTypeHardForkInitiation),
				nil,
				[]any{test.major, uint(0)},
			})
			require.NoError(t, err)

			var action ConwayGovAction
			_, err = cbor.DecodeExact(encoded, &action)
			if test.wantErr {
				require.Error(
					t,
					err,
					"Conway must reject hard fork major versions above 12",
				)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestConwayProposalProcedureCbor(t *testing.T) {
	// Test CBOR encoding/decoding for CIP-1694 governance proposal procedures
	addr, err := common.NewAddress(
		"stake_test1uqehkck0lajq8gr28t9uxnuvgcqrc6070x3k9r8048z8y5gssrtvn",
	)
	require.NoError(t, err)
	action := &common.InfoGovAction{Type: uint(common.GovActionTypeInfo)}

	pp := &ConwayProposalProcedure{
		PPDeposit:       1000000,
		PPRewardAccount: addr,
		PPGovAction:     ConwayGovAction{Action: action},
		PPAnchor:        common.GovAnchor{},
	}

	// Encode to CBOR
	cborData, err := cbor.Encode(pp)
	require.NoError(t, err)
	assert.NotEmpty(t, cborData)

	// Decode back from CBOR
	var decoded ConwayProposalProcedure
	_, err = cbor.Decode(cborData, &decoded)
	require.NoError(t, err)

	// Verify fields match
	assert.Equal(t, pp.PPDeposit, decoded.PPDeposit)
	assert.Equal(
		t,
		pp.PPRewardAccount.String(),
		decoded.PPRewardAccount.String(),
	)
	// Verify the gov action type
	decodedAction, ok := decoded.PPGovAction.Action.(*common.InfoGovAction)
	require.True(t, ok, "expected InfoGovAction type")
	assert.Equal(t, uint(common.GovActionTypeInfo), decodedAction.Type)
}

func TestConwayProposalProcedureRejectsBaseAddress(t *testing.T) {
	baseBytes := append(
		[]byte{common.AddressTypeKeyKey << 4},
		make([]byte, 56)...)
	actionWire, err := cbor.Encode(
		common.InfoGovAction{Type: uint(common.GovActionTypeInfo)},
	)
	require.NoError(t, err)
	wire, err := cbor.Encode([]any{
		uint64(0), baseBytes, cbor.RawMessage(actionWire), common.GovAnchor{},
	})
	require.NoError(t, err)
	var decoded ConwayProposalProcedure
	require.ErrorContains(
		t,
		decoded.UnmarshalCBOR(wire),
		"invalid account address type",
	)
}

func TestConwayProposalProcedureRejectsIndefiniteArray(t *testing.T) {
	addr, err := common.NewAddress(
		"stake_test1uqehkck0lajq8gr28t9uxnuvgcqrc6070x3k9r8048z8y5gssrtvn",
	)
	require.NoError(t, err)
	actionWire, err := cbor.Encode(
		common.InfoGovAction{Type: uint(common.GovActionTypeInfo)},
	)
	require.NoError(t, err)
	anchorWire, err := cbor.Encode(common.GovAnchor{Url: "https://example.com"})
	require.NoError(t, err)
	wire, err := cbor.Encode([]any{
		uint64(1),
		addr,
		cbor.RawMessage(actionWire),
		cbor.RawMessage(anchorWire),
	})
	require.NoError(t, err)
	indefinite := append([]byte{0x9f}, wire[1:]...)
	indefinite = append(indefinite, 0xff)

	var decoded ConwayProposalProcedure
	require.ErrorContains(
		t,
		decoded.UnmarshalCBOR(indefinite),
		"Conway proposal procedure must be a definite-length CBOR array",
	)
}

func TestConwayProposalProcedureRejectsTrailingData(t *testing.T) {
	addr, err := common.NewAddress(
		"stake_test1uqehkck0lajq8gr28t9uxnuvgcqrc6070x3k9r8048z8y5gssrtvn",
	)
	require.NoError(t, err)
	actionWire, err := cbor.Encode(
		common.InfoGovAction{Type: uint(common.GovActionTypeInfo)},
	)
	require.NoError(t, err)
	anchorWire, err := cbor.Encode(common.GovAnchor{Url: "https://example.com"})
	require.NoError(t, err)
	wire, err := cbor.Encode([]any{
		uint64(1),
		addr,
		cbor.RawMessage(actionWire),
		cbor.RawMessage(anchorWire),
	})
	require.NoError(t, err)
	wire = append(wire, 0x00)

	var decoded ConwayProposalProcedure
	require.Error(t, decoded.UnmarshalCBOR(wire))
}

func TestConwayGovActionCbor(t *testing.T) {
	// Test CBOR encoding/decoding for CIP-1694 governance actions
	action := &common.InfoGovAction{Type: uint(common.GovActionTypeInfo)}

	ga := ConwayGovAction{Action: action}

	// Encode to CBOR
	cborData, err := ga.MarshalCBOR()
	assert.NoError(t, err)
	assert.NotEmpty(t, cborData)

	// Decode back from CBOR
	var decoded ConwayGovAction
	err = decoded.UnmarshalCBOR(cborData)
	assert.NoError(t, err)

	// Verify the action type matches
	assert.IsType(t, &common.InfoGovAction{}, decoded.Action)
	infoAction, ok := decoded.Action.(*common.InfoGovAction)
	require.True(t, ok, "type assertion to *common.InfoGovAction failed")
	assert.Equal(t, uint(common.GovActionTypeInfo), infoAction.Type)
}

func TestConwayParameterChangeGovActionAcceptsIndefiniteArray(t *testing.T) {
	encoded, err := cbor.Encode([]any{
		uint(common.GovActionTypeParameterChange),
		nil,
		ConwayProtocolParameterUpdate{},
		nil,
	})
	require.NoError(t, err)
	length, headerLength, indefinite := cbor.ArrayInfo(encoded)
	require.GreaterOrEqual(t, length, 0)
	require.False(t, indefinite)
	encoded = append([]byte{0x9f}, encoded[headerLength:]...)
	encoded = append(encoded, 0xff)

	var decoded ConwayParameterChangeGovAction
	require.NoError(t, decoded.UnmarshalCBOR(encoded))
}
