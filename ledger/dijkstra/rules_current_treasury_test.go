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
	"errors"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

func dijkstraTreasuryValue(value uint64) *uint64 {
	return &value
}

func decodeDijkstraTreasuryBody(
	t *testing.T,
	treasuryValue *uint64,
) DijkstraTransactionBody {
	t.Helper()
	bodyFields := map[uint]any{
		0: cbor.NewSetType([]shelley.ShelleyTransactionInput{}, true),
		1: []DijkstraTransactionOutput{},
		2: uint64(0),
	}
	if treasuryValue != nil {
		bodyFields[21] = *treasuryValue
	}
	bodyCbor, err := cbor.Encode(bodyFields)
	require.NoError(t, err)
	var body DijkstraTransactionBody
	require.NoError(t, body.UnmarshalCBOR(bodyCbor))
	reencoded, err := cbor.Encode(&body)
	require.NoError(t, err)
	require.Equal(t, bodyCbor, reencoded)
	return body
}

func TestDijkstraCurrentTreasuryValuePresence(t *testing.T) {
	absent := decodeDijkstraTreasuryBody(t, nil)
	require.False(t, absent.CurrentTreasuryValuePresent())
	require.Nil(t, absent.CurrentTreasuryValue())

	zero := decodeDijkstraTreasuryBody(t, dijkstraTreasuryValue(0))
	require.True(t, zero.CurrentTreasuryValuePresent())
	require.Zero(t, zero.CurrentTreasuryValue().Sign())

	nonzero := decodeDijkstraTreasuryBody(t, dijkstraTreasuryValue(42))
	require.True(t, nonzero.CurrentTreasuryValuePresent())
	require.Equal(t, big.NewInt(42), nonzero.CurrentTreasuryValue())

	constructed := DijkstraTransactionBody{}
	require.Nil(t, constructed.CurrentTreasuryValue())
	constructed.SetCurrentTreasuryValuePresence(true)
	encoded, err := cbor.Encode(&constructed)
	require.NoError(t, err)
	var encodedFields map[uint]cbor.RawMessage
	_, err = cbor.Decode(encoded, &encodedFields)
	require.NoError(t, err)
	encodedZero, ok := encodedFields[21]
	require.True(t, ok)
	var value uint64
	_, err = cbor.Decode(encodedZero, &value)
	require.NoError(t, err)
	require.Zero(t, value)

	subBodyCbor, err := cbor.Encode(map[uint]any{
		0: []any{}, 1: []any{}, 21: uint64(0),
	})
	require.NoError(t, err)
	var subBody DijkstraSubTransactionBody
	require.NoError(t, subBody.UnmarshalCBOR(subBodyCbor))
	require.True(t, subBody.CurrentTreasuryValuePresent())
	require.Zero(t, subBody.CurrentTreasuryValue().Sign())
}

type dijkstraValidityBounds interface {
	ValidityIntervalLowerBound() (uint64, bool)
	ValidityIntervalUpperBound() (uint64, bool)
}

func TestDijkstraValidityIntervalBoundPresence(t *testing.T) {
	t.Parallel()

	decode := func(t *testing.T, level string, raw []byte) dijkstraValidityBounds {
		t.Helper()
		switch level {
		case "body":
			body := &DijkstraTransactionBody{}
			require.NoError(t, body.UnmarshalCBOR(raw))
			return body
		case "transaction":
			tx := &DijkstraTransaction{}
			require.NoError(t, tx.Body.UnmarshalCBOR(raw))
			return tx
		default:
			body := &DijkstraSubTransactionBody{}
			require.NoError(t, body.UnmarshalCBOR(raw))
			return body
		}
	}
	for _, level := range []string{"body", "transaction", "sub-transaction body"} {
		for _, zeroKey := range []uint{3, 8} {
			name := level + " lower bound"
			if zeroKey == 3 {
				name = level + " upper bound"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				fields := map[uint]any{0: []any{}, 1: []any{}}
				if level != "sub-transaction body" {
					fields[2] = uint64(0)
				}
				absentCbor, err := cbor.Encode(fields)
				require.NoError(t, err)
				fields[zeroKey] = uint64(0)
				zeroCbor, err := cbor.Encode(fields)
				require.NoError(t, err)

				absent := decode(t, level, absentCbor)
				for _, bound := range []func() (uint64, bool){
					absent.ValidityIntervalLowerBound,
					absent.ValidityIntervalUpperBound,
				} {
					slot, present := bound()
					require.Zero(t, slot)
					require.False(t, present)
				}

				zero := decode(t, level, zeroCbor)
				lowerSlot, lowerPresent := zero.ValidityIntervalLowerBound()
				upperSlot, upperPresent := zero.ValidityIntervalUpperBound()
				require.Zero(t, lowerSlot)
				require.Zero(t, upperSlot)
				require.Equal(t, zeroKey == 8, lowerPresent)
				require.Equal(t, zeroKey == 3, upperPresent)
			})
		}
	}
}

func TestDijkstraCurrentTreasuryValueProductionRules(t *testing.T) {
	providerErr := errors.New("treasury provider failed")
	tests := []struct {
		name             string
		treasuryValue    *uint64
		isValid          bool
		ledgerValue      uint64
		ledgerErr        error
		wantProviderCall int
		wantRuleId       common.UtxoValidationRuleId
		checkError       func(*testing.T, error)
	}{
		{
			name:        "absent",
			isValid:     true,
			ledgerValue: 42,
			wantRuleId:  common.UtxoValidationRuleInputSetEmpty,
			checkError: func(t *testing.T, err error) {
				var target shelley.InputSetEmptyUtxoError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:             "equal",
			treasuryValue:    dijkstraTreasuryValue(42),
			isValid:          true,
			ledgerValue:      42,
			wantProviderCall: 1,
			wantRuleId:       common.UtxoValidationRuleInputSetEmpty,
			checkError: func(t *testing.T, err error) {
				var target shelley.InputSetEmptyUtxoError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:             "unequal",
			treasuryValue:    dijkstraTreasuryValue(41),
			isValid:          true,
			ledgerValue:      42,
			wantProviderCall: 1,
			wantRuleId:       common.UtxoValidationRuleCurrentTreasuryValue,
			checkError: func(t *testing.T, err error) {
				var target common.CurrentTreasuryValueMismatchError
				require.ErrorAs(t, err, &target)
				require.Equal(t, big.NewInt(41), target.Supplied)
				require.Equal(t, uint64(42), target.Expected)
			},
		},
		{
			name:             "present zero is unequal",
			treasuryValue:    dijkstraTreasuryValue(0),
			isValid:          true,
			ledgerValue:      42,
			wantProviderCall: 1,
			wantRuleId:       common.UtxoValidationRuleCurrentTreasuryValue,
			checkError: func(t *testing.T, err error) {
				var target common.CurrentTreasuryValueMismatchError
				require.ErrorAs(t, err, &target)
				require.Zero(t, target.Supplied.Sign())
				require.Equal(t, uint64(42), target.Expected)
			},
		},
		{
			name:             "provider error",
			treasuryValue:    dijkstraTreasuryValue(42),
			isValid:          true,
			ledgerErr:        providerErr,
			wantProviderCall: 1,
			wantRuleId:       common.UtxoValidationRuleCurrentTreasuryValue,
			checkError: func(t *testing.T, err error) {
				var target common.TreasuryValueQueryError
				require.ErrorAs(t, err, &target)
				require.ErrorIs(t, err, providerErr)
			},
		},
		{
			name:             "phase-2 invalid queries provider",
			treasuryValue:    dijkstraTreasuryValue(41),
			ledgerErr:        providerErr,
			wantProviderCall: 1,
			wantRuleId:       common.UtxoValidationRuleCurrentTreasuryValue,
			checkError: func(t *testing.T, err error) {
				var target common.TreasuryValueQueryError
				require.ErrorAs(t, err, &target)
				require.ErrorIs(t, err, providerErr)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := decodeDijkstraTreasuryBody(t, test.treasuryValue)
			tx := &DijkstraTransaction{
				Body:      body,
				TxIsValid: test.isValid,
			}
			providerCalls := 0
			state := mockledger.NewLedgerStateBuilder().WithTreasuryValue(
				func() (uint64, error) {
					providerCalls++
					return test.ledgerValue, test.ledgerErr
				},
			).Build()
			err := common.VerifyTransaction(
				tx,
				0,
				state,
				&DijkstraProtocolParameters{
					ConwayProtocolParameters: conway.ConwayProtocolParameters{},
				},
				UtxoValidationRules,
			)
			test.checkError(t, err)
			require.Equal(t, test.wantProviderCall, providerCalls)
			var validationErr *common.ValidationError
			require.ErrorAs(t, err, &validationErr)
			require.Equal(
				t,
				dijkstraValidationRuleIndex(t, test.wantRuleId),
				validationErr.Details["rule_index"],
			)
		})
	}
}

func decodeDijkstraTreasurySubTransaction(
	t *testing.T,
	treasuryValue *uint64,
) DijkstraSubTransaction {
	t.Helper()
	bodyFields := map[uint]any{0: []any{}, 1: []any{}}
	if treasuryValue != nil {
		bodyFields[21] = *treasuryValue
	}
	bodyCbor, err := cbor.Encode(bodyFields)
	require.NoError(t, err)
	var body DijkstraSubTransactionBody
	require.NoError(t, body.UnmarshalCBOR(bodyCbor))
	return DijkstraSubTransaction{Body: body}
}

func TestDijkstraCurrentTreasuryValueValidatesAllSubTransactions(
	t *testing.T,
) {
	t.Run(
		"validates every sub-transaction before top level",
		func(t *testing.T) {
			body := decodeDijkstraTreasuryBody(t, dijkstraTreasuryValue(43))
			body.TxSubTransactions = cbor.NewSetType(
				[]DijkstraSubTransaction{
					decodeDijkstraTreasurySubTransaction(
						t,
						dijkstraTreasuryValue(42),
					),
					decodeDijkstraTreasurySubTransaction(
						t,
						dijkstraTreasuryValue(41),
					),
				},
				true,
			)
			tx := &DijkstraTransaction{
				Body:      body,
				TxIsValid: true,
			}
			providerCalls := 0
			state := mockledger.NewLedgerStateBuilder().WithTreasuryValue(
				func() (uint64, error) {
					providerCalls++
					return 42, nil
				},
			).Build()
			err := common.VerifyTransaction(
				tx,
				0,
				state,
				&DijkstraProtocolParameters{
					ConwayProtocolParameters: conway.ConwayProtocolParameters{},
				},
				UtxoValidationRules,
			)
			var target common.CurrentTreasuryValueMismatchError
			require.ErrorAs(t, err, &target)
			require.Equal(t, big.NewInt(41), target.Supplied)
			require.Equal(t, 1, providerCalls)
		},
	)

	t.Run(
		"top-level phase-2-invalid still validates sub-transactions",
		func(t *testing.T) {
			body := decodeDijkstraTreasuryBody(t, nil)
			body.TxSubTransactions = cbor.NewSetType(
				[]DijkstraSubTransaction{
					decodeDijkstraTreasurySubTransaction(
						t,
						dijkstraTreasuryValue(41),
					),
				},
				true,
			)
			tx := &DijkstraTransaction{Body: body}
			providerCalls := 0
			state := mockledger.NewLedgerStateBuilder().WithTreasuryValue(
				func() (uint64, error) {
					providerCalls++
					return 42, nil
				},
			).Build()
			err := common.VerifyTransaction(
				tx,
				0,
				state,
				&DijkstraProtocolParameters{
					ConwayProtocolParameters: conway.ConwayProtocolParameters{},
				},
				UtxoValidationRules,
			)
			var target common.CurrentTreasuryValueMismatchError
			require.ErrorAs(t, err, &target)
			require.Equal(t, big.NewInt(41), target.Supplied)
			require.Equal(t, 1, providerCalls)
		},
	)
}

func TestDijkstraCurrentTreasuryValuePrecedesMetadata(t *testing.T) {
	body := decodeDijkstraTreasuryBody(t, dijkstraTreasuryValue(41))
	body.TxAuxDataHash = &common.Blake2b256{}
	tx := &DijkstraTransaction{
		Body:      body,
		TxIsValid: true,
	}
	state := mockledger.NewLedgerStateBuilder().
		WithTreasuryAmount(42).
		Build()
	err := common.VerifyTransaction(
		tx,
		0,
		state,
		&DijkstraProtocolParameters{
			ConwayProtocolParameters: conway.ConwayProtocolParameters{},
		},
		UtxoValidationRules,
	)
	var target common.CurrentTreasuryValueMismatchError
	require.ErrorAs(t, err, &target)
	var validationErr *common.ValidationError
	require.ErrorAs(t, err, &validationErr)
	require.NotNil(t, validationErr)
	require.Equal(
		t,
		dijkstraValidationRuleIndex(
			t,
			common.UtxoValidationRuleCurrentTreasuryValue,
		),
		validationErr.Details["rule_index"],
	)
}
