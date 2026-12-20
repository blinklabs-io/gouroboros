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

package common_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

const (
	repeatedDeregInput           = uint64(100_000_000)
	repeatedDeregRecordedDeposit = uint64(2_000_000)
	repeatedDeregKeyDeposit      = uint(3_000_000)
)

func repeatedDeregCredential() common.Credential {
	credential := common.Credential{CredType: common.CredentialTypeAddrKeyHash}
	credential.Credential[0] = 0x42
	return credential
}

func repeatedDeregInputId() shelley.ShelleyTransactionInput {
	return shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
}

// repeatedDeregState holds one UTxO and a credential registered before the
// transaction with a recorded deposit that differs from the current key
// deposit.
func repeatedDeregState() common.LedgerState {
	credential := repeatedDeregCredential()
	return mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{{
			Id: repeatedDeregInputId(),
			Output: shelley.ShelleyTransactionOutput{
				OutputAmount: repeatedDeregInput,
			},
		}}).
		WithStakeRegistrations([]common.StakeRegistrationCertificate{{
			StakeCredential: credential,
		}}).
		WithStakeCredentialDeposits(map[mockledger.RewardAccountKey]uint64{
			mockledger.NewRewardAccountKey(credential): repeatedDeregRecordedDeposit,
		}).
		Build()
}

func repeatedDeregTx(
	t *testing.T,
	outputAmount uint64,
	valid bool,
	certs ...common.Certificate,
) common.Transaction {
	t.Helper()
	output, err := mockledger.NewTransactionOutputBuilder().
		WithLovelace(outputAmount).Build()
	require.NoError(t, err)
	tx, err := mockledger.NewTransactionBuilder().
		WithCertificates(certs...).
		WithInputs(repeatedDeregInputId()).
		WithOutputs(output).
		WithValid(valid).
		Build()
	require.NoError(t, err)
	require.Equal(t, valid, tx.IsValid())
	return tx
}

// TestRepeatedStakeDeregistrationRefundsEachOccurrence pins the pre-Conway
// refund term of the consumed value to shelleyTotalRefundsTxCerts in
// eras/shelley/impl/src/Cardano/Ledger/Shelley/TxCert.hs, which every era
// from Shelley to Babbage uses. A deregistration that does not follow a
// registration in the same transaction is refunded the deposit recorded
// before the transaction, each time it appears.
func TestRepeatedStakeDeregistrationRefundsEachOccurrence(t *testing.T) {
	credential := repeatedDeregCredential()
	dereg := &common.StakeDeregistrationCertificate{StakeCredential: credential}
	reg := &common.StakeRegistrationCertificate{StakeCredential: credential}
	validators := []struct {
		name string
		call func(common.Transaction, uint64, common.LedgerState, common.ProtocolParameters) error
		pp   common.ProtocolParameters
	}{
		{
			"Shelley",
			shelley.UtxoValidateValueNotConservedUtxo,
			&shelley.ShelleyProtocolParameters{
				KeyDeposit: repeatedDeregKeyDeposit,
			},
		},
		{
			"Allegra",
			allegra.UtxoValidateValueNotConservedUtxo,
			&allegra.AllegraProtocolParameters{
				KeyDeposit: repeatedDeregKeyDeposit,
			},
		},
		{
			"Mary",
			mary.UtxoValidateValueNotConservedUtxo,
			&mary.MaryProtocolParameters{KeyDeposit: repeatedDeregKeyDeposit},
		},
		{
			"Alonzo",
			alonzo.UtxoValidateValueNotConservedUtxo,
			&alonzo.AlonzoProtocolParameters{
				KeyDeposit: repeatedDeregKeyDeposit,
			},
		},
		{
			"Babbage",
			babbage.UtxoValidateValueNotConservedUtxo,
			&babbage.BabbageProtocolParameters{
				KeyDeposit: repeatedDeregKeyDeposit,
			},
		},
	}
	keyDeposit := uint64(repeatedDeregKeyDeposit)
	cases := []struct {
		name  string
		certs []common.Certificate
		// refunds is the consumed refund term; deposits is the produced
		// deposit term.
		refunds  uint64
		deposits uint64
		// onceRefunds is the refund term when a credential is refunded only
		// at its first deregistration.
		onceRefunds uint64
	}{
		{
			name:        "deregistered twice",
			certs:       []common.Certificate{dereg, dereg},
			refunds:     2 * repeatedDeregRecordedDeposit,
			onceRefunds: repeatedDeregRecordedDeposit,
		},
		{
			// Only the deregistration that follows the in-transaction
			// registration is matched to it; the third is refunded the
			// recorded deposit again.
			name:        "deregistered, registered, deregistered twice",
			certs:       []common.Certificate{dereg, reg, dereg, dereg},
			refunds:     2*repeatedDeregRecordedDeposit + keyDeposit,
			deposits:    keyDeposit,
			onceRefunds: repeatedDeregRecordedDeposit + keyDeposit,
		},
	}
	state := repeatedDeregState()
	for _, validator := range validators {
		for _, tc := range cases {
			t.Run(validator.name+"/"+tc.name, func(t *testing.T) {
				balanced := repeatedDeregInput + tc.refunds - tc.deposits
				require.NoError(
					t,
					validator.call(
						repeatedDeregTx(t, balanced, true, tc.certs...),
						0, state, validator.pp,
					),
					"consumed must refund every deregistration not matched to an in-transaction registration",
				)
				refundedOnce := repeatedDeregInput + tc.onceRefunds - tc.deposits
				err := validator.call(
					repeatedDeregTx(t, refundedOnce, true, tc.certs...),
					0, state, validator.pp,
				)
				var notConserved shelley.ValueNotConservedUtxoError
				require.ErrorAs(t, err, &notConserved)
			})
		}
	}
}

// TestPhase2InvalidRepeatedStakeDeregistrationIsBalanced drives the rules an
// Alonzo or Babbage block applies to an IsValid=false transaction. The
// reference skips DELEGS for such a transaction (ledgerTransition in
// eras/alonzo/impl/src/Cardano/Ledger/Alonzo/Rules/Ledger.hs) but still checks
// value conservation (utxoTransition in .../Alonzo/Rules/Utxo.hs), so the
// refund term alone decides the outcome.
func TestPhase2InvalidRepeatedStakeDeregistrationIsBalanced(t *testing.T) {
	credential := repeatedDeregCredential()
	dereg := &common.StakeDeregistrationCertificate{StakeCredential: credential}
	for _, era := range []struct {
		name        string
		rules       []common.UtxoValidationRuleFunc
		descriptors []common.UtxoValidationRuleDescriptor
		pp          common.ProtocolParameters
	}{
		{
			"Alonzo",
			alonzo.UtxoValidationRules,
			alonzo.UtxoValidationRuleDescriptors(),
			&alonzo.AlonzoProtocolParameters{KeyDeposit: repeatedDeregKeyDeposit},
		},
		{
			"Babbage",
			babbage.UtxoValidationRules,
			babbage.UtxoValidationRuleDescriptors(),
			&babbage.BabbageProtocolParameters{KeyDeposit: repeatedDeregKeyDeposit},
		},
	} {
		t.Run(era.name, func(t *testing.T) {
			require.Len(t, era.rules, len(era.descriptors))
			registered := func(id common.UtxoValidationRuleId) common.UtxoValidationRuleFunc {
				for idx, descriptor := range era.descriptors {
					if descriptor.Id == id {
						return era.rules[idx]
					}
				}
				t.Fatalf("%s rule %q is not registered", era.name, id)
				return nil
			}
			valueRule := registered(common.UtxoValidationRuleValueNotConserved)
			delegationRule := registered(common.UtxoValidationRuleDelegation)
			state := repeatedDeregState()

			tx := repeatedDeregTx(
				t,
				repeatedDeregInput+2*repeatedDeregRecordedDeposit,
				false,
				dereg, dereg,
			)
			require.NoError(t, delegationRule(tx, 0, state, era.pp))
			require.NoError(
				t,
				valueRule(tx, 0, state, era.pp),
				"an IsValid=false transaction balanced for a refund per deregistration must be accepted",
			)

			refundedOnce := repeatedDeregTx(
				t,
				repeatedDeregInput+repeatedDeregRecordedDeposit,
				false,
				dereg, dereg,
			)
			var notConserved shelley.ValueNotConservedUtxoError
			require.ErrorAs(
				t,
				valueRule(refundedOnce, 0, state, era.pp),
				&notConserved,
			)
		})
	}
}
