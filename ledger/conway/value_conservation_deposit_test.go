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

package conway_test

import (
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

func TestValueConservationFoldsStakeDepositsSequentially(t *testing.T) {
	const (
		inputAmount    = uint64(100_000_000)
		historical     = uint64(2_000_000)
		current        = uint64(3_000_000)
		correctRefunds = historical + current
	)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	for _, credType := range []uint{common.CredentialTypeAddrKeyHash, common.CredentialTypeScriptHash} {
		credential := common.Credential{CredType: credType}
		credential.Credential[0] = 0x42
		state := certificateDepositLedgerState{
			LedgerState: mockledger.NewLedgerStateBuilder().
				WithUtxos([]common.Utxo{{
					Id: input,
					Output: shelley.ShelleyTransactionOutput{
						OutputAmount: inputAmount,
					},
				}}).
				WithStakeRegistrations([]common.StakeRegistrationCertificate{{StakeCredential: credential}}).
				Build(),
			deposits: map[certificateDepositCredentialKey]uint64{{
				credType: credential.CredType,
				hash:     credential.Credential,
			}: historical},
		}
		certificates := []common.CertificateWrapper{
			{
				Type: uint(common.CertificateTypeStakeDeregistration),
				Certificate: &common.StakeDeregistrationCertificate{
					StakeCredential: credential,
				},
			},
			{
				Type: uint(common.CertificateTypeStakeRegistration),
				Certificate: &common.StakeRegistrationCertificate{
					StakeCredential: credential,
				},
			},
			{
				Type: uint(common.CertificateTypeStakeDeregistration),
				Certificate: &common.StakeDeregistrationCertificate{
					StakeCredential: credential,
				},
			},
		}
		makeTx := func(output uint64) *conway.ConwayTransaction {
			return &conway.ConwayTransaction{
				TxIsValid: true,
				Body: conway.ConwayTransactionBody{
					TxInputs: conway.NewConwayTransactionInputSet(
						[]shelley.ShelleyTransactionInput{input},
					),
					TxOutputs: []babbage.BabbageTransactionOutput{
						{
							OutputAmount: mary.MaryTransactionOutputValue{
								Amount: output,
							},
						},
					},
					TxCertificates: certificates,
				},
			}
		}
		params := &conway.ConwayProtocolParameters{KeyDeposit: uint(current)}
		require.NoError(t, conway.UtxoValidateValueNotConservedUtxo(
			makeTx(inputAmount+correctRefunds-current), 0, state, params,
		))
		require.Error(t, conway.UtxoValidateValueNotConservedUtxo(
			makeTx(inputAmount+2*historical-current), 0, state, params,
		))
	}
}

func TestInvalidTransactionValueConservationUsesProtocolAndRecordedDeposits(
	t *testing.T,
) {
	const inputAmount = uint64(100_000_000)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	credential := common.Credential{CredType: common.CredentialTypeAddrKeyHash}
	credential.Credential[0] = 0x42
	drepCredential := common.Credential{
		CredType: common.CredentialTypeScriptHash,
	}
	drepCredential.Credential[0] = 0x24
	const (
		keyDeposit      = uint64(2_000_000)
		recordedStake   = uint64(1_500_000)
		drepDeposit     = uint64(3_000_000)
		proposalDeposit = uint64(4_000_000)
	)
	baseState := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{{Id: input, Output: shelley.ShelleyTransactionOutput{OutputAmount: inputAmount}}}).
		WithStakeRegistrations([]common.StakeRegistrationCertificate{{StakeCredential: credential}}).
		Build()
	state := certificateDepositLedgerState{
		LedgerState: baseState,
		deposits: map[certificateDepositCredentialKey]uint64{{
			credType: credential.CredType,
			hash:     credential.Credential,
		}: recordedStake},
	}
	params := &conway.ConwayProtocolParameters{
		KeyDeposit:       uint(keyDeposit),
		DRepDeposit:      drepDeposit,
		GovActionDeposit: proposalDeposit,
	}
	tests := []struct {
		name        string
		certificate common.Certificate
		proposal    bool
		deposit     uint64
		refund      bool
	}{
		{
			"legacy stake registration",
			&common.StakeRegistrationCertificate{StakeCredential: credential},
			false,
			keyDeposit,
			false,
		},
		{
			"explicit stake registration",
			&common.RegistrationCertificate{
				StakeCredential: credential,
				Amount:          keyDeposit,
			},
			false,
			keyDeposit,
			false,
		},
		{
			"stake registration delegation",
			&common.StakeRegistrationDelegationCertificate{
				StakeCredential: credential,
				Amount:          keyDeposit,
			},
			false,
			keyDeposit,
			false,
		},
		{
			"stake vote registration delegation",
			&common.StakeVoteRegistrationDelegationCertificate{
				StakeCredential: credential,
				Amount:          keyDeposit,
			},
			false,
			keyDeposit,
			false,
		},
		{
			"vote registration delegation",
			&common.VoteRegistrationDelegationCertificate{
				StakeCredential: credential,
				Amount:          keyDeposit,
			},
			false,
			keyDeposit,
			false,
		},
		{
			"DRep registration",
			&common.RegistrationDrepCertificate{
				DrepCredential: drepCredential,
				Amount:         uint64(drepDeposit),
			},
			false,
			drepDeposit,
			false,
		},
		{
			"explicit stake refund",
			&common.DeregistrationCertificate{
				StakeCredential: credential,
				Amount:          recordedStake,
			},
			false,
			recordedStake,
			true,
		},
		{"proposal deposit", nil, true, proposalDeposit, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			outputAmount := inputAmount - test.deposit
			if test.refund {
				outputAmount = inputAmount + test.deposit
			}
			makeTx := func(output uint64) *conway.ConwayTransaction {
				body := conway.ConwayTransactionBody{
					TxInputs: conway.NewConwayTransactionInputSet(
						[]shelley.ShelleyTransactionInput{input},
					),
					TxOutputs: []babbage.BabbageTransactionOutput{
						{
							OutputAmount: mary.MaryTransactionOutputValue{
								Amount: output,
							},
						},
					},
				}
				if test.certificate != nil {
					body.TxCertificates = []common.CertificateWrapper{
						{
							Type:        uint(test.certificate.Type()),
							Certificate: test.certificate,
						},
					}
				}
				if test.proposal {
					body.TxProposalProcedures = []conway.ConwayProposalProcedure{
						{PPDeposit: test.deposit},
					}
				}
				return &conway.ConwayTransaction{Body: body, TxIsValid: false}
			}
			require.NoError(
				t,
				conway.UtxoValidateValueNotConservedUtxo(
					makeTx(outputAmount),
					0,
					state,
					params,
				),
			)
			wrongBodyTx := makeTx(outputAmount)
			if test.proposal {
				wrongBodyTx.Body.TxProposalProcedures[0].PPDeposit = 1
			} else {
				switch certificate := wrongBodyTx.Body.TxCertificates[0].Certificate.(type) {
				case *common.RegistrationCertificate:
					certificate.Amount = 1
				case *common.StakeRegistrationDelegationCertificate:
					certificate.Amount = 1
				case *common.StakeVoteRegistrationDelegationCertificate:
					certificate.Amount = 1
				case *common.VoteRegistrationDelegationCertificate:
					certificate.Amount = 1
				case *common.RegistrationDrepCertificate:
					certificate.Amount = 1
				case *common.DeregistrationCertificate:
					certificate.Amount = 1
				}
			}
			if _, legacyRegistration := test.certificate.(*common.StakeRegistrationCertificate); !legacyRegistration &&
				!test.proposal {
				require.NoError(
					t,
					conway.UtxoValidateValueNotConservedUtxo(
						wrongBodyTx,
						0,
						state,
						params,
					),
				)
			} else if test.proposal {
				require.NoError(t, conway.UtxoValidateValueNotConservedUtxo(wrongBodyTx, 0, state, params))
			}
			wrongOutput := outputAmount
			if test.refund {
				wrongOutput++
			} else {
				wrongOutput--
			}
			require.Error(
				t,
				conway.UtxoValidateValueNotConservedUtxo(
					makeTx(wrongOutput),
					0,
					state,
					params,
				),
			)
		})
	}
}

func TestInvalidExplicitRegistrationStillUsesProtocolDepositForValueConservation(
	t *testing.T,
) {
	const (
		inputAmount = uint64(100_000_000)
		keyDeposit  = uint64(2_000_000)
	)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	credential := common.Credential{CredType: common.CredentialTypeAddrKeyHash}
	credential.Credential[0] = 0x42
	state := mockledger.NewLedgerStateBuilder().WithUtxos([]common.Utxo{{
		Id: input, Output: shelley.ShelleyTransactionOutput{OutputAmount: inputAmount},
	}}).Build()
	tx := &conway.ConwayTransaction{
		TxIsValid: false,
		Body: conway.ConwayTransactionBody{
			TxInputs: conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{input},
			),
			TxOutputs: []babbage.BabbageTransactionOutput{
				{
					OutputAmount: mary.MaryTransactionOutputValue{
						Amount: inputAmount - 1,
					},
				},
			},
			TxCertificates: []common.CertificateWrapper{
				{
					Type: uint(common.CertificateTypeRegistration),
					Certificate: &common.RegistrationCertificate{
						StakeCredential: credential,
						Amount:          1,
					},
				},
			},
		},
	}
	err := conway.UtxoValidateValueNotConservedUtxo(
		tx,
		0,
		state,
		&conway.ConwayProtocolParameters{KeyDeposit: uint(keyDeposit)},
	)
	var target shelley.ValueNotConservedUtxoError
	require.ErrorAs(t, err, &target)
}

func TestValueConservationAllowsZeroDRepDeposits(t *testing.T) {
	const inputAmount = uint64(100_000_000)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	credential := common.Credential{CredType: common.CredentialTypeAddrKeyHash}
	credential.Credential[0] = 0x42
	zero := uint64(0)
	base := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{{Id: input, Output: shelley.ShelleyTransactionOutput{OutputAmount: inputAmount}}}).
		Build()
	registered := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{{Id: input, Output: shelley.ShelleyTransactionOutput{OutputAmount: inputAmount}}}).
		WithDRepRegistrations([]common.DRepRegistration{{Credential: credential, Deposit: &zero}}).
		Build()
	makeTx := func(cert common.Certificate) *conway.ConwayTransaction {
		return &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxInputs: conway.NewConwayTransactionInputSet(
					[]shelley.ShelleyTransactionInput{input},
				),
				TxOutputs: []babbage.BabbageTransactionOutput{
					{
						OutputAmount: mary.MaryTransactionOutputValue{
							Amount: inputAmount,
						},
					},
				},
				TxCertificates: []common.CertificateWrapper{{
					Type: uint(cert.Type()), Certificate: cert,
				}},
			},
		}
	}
	params := &conway.ConwayProtocolParameters{DRepDeposit: 0}
	require.NoError(t, conway.UtxoValidateValueNotConservedUtxo(
		makeTx(
			&common.RegistrationDrepCertificate{
				DrepCredential: credential,
				Amount:         0,
			},
		),
		0,
		base,
		params,
	))
	require.NoError(t, conway.UtxoValidateValueNotConservedUtxo(
		makeTx(
			&common.DeregistrationDrepCertificate{
				DrepCredential: credential,
				Amount:         0,
			},
		),
		0,
		registered,
		params,
	))
}

func TestValueConservationUsesDRepCertificateRefunds(t *testing.T) {
	const inputAmount = uint64(100_000_000)
	const recordedDeposit = uint64(500_000_000)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22", 0,
	)
	credential := common.Credential{CredType: common.CredentialTypeScriptHash}
	credential.Credential[0] = 0x24
	params := &conway.ConwayProtocolParameters{DRepDeposit: recordedDeposit}
	for _, test := range []struct {
		name              string
		registered        bool
		refunds           []uint64
		validCertificates bool
	}{
		{"mismatched refund", true, []uint64{1_000_000}, false},
		{"unregistered DRep", false, []uint64{1_000_000}, false},
		{"repeated refund", true, []uint64{recordedDeposit, 1_000_000}, false},
		{"matching refund", true, []uint64{recordedDeposit}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			builder := mockledger.NewLedgerStateBuilder().
				WithUtxos([]common.Utxo{{
					Id: input,
					Output: shelley.ShelleyTransactionOutput{
						OutputAmount: inputAmount,
					},
				}})
			if test.registered {
				deposit := recordedDeposit
				builder.WithDRepRegistrations([]common.DRepRegistration{{
					Credential: credential, Deposit: &deposit,
				}})
			}
			state := builder.Build()
			output := inputAmount
			var certificates []common.CertificateWrapper
			for _, refund := range test.refunds {
				output += refund
				certificates = append(certificates, common.CertificateWrapper{
					Type: uint(common.CertificateTypeDeregistrationDrep),
					Certificate: &common.DeregistrationDrepCertificate{
						CertType: uint(
							common.CertificateTypeDeregistrationDrep,
						),
						DrepCredential: credential, Amount: refund,
					},
				})
			}
			tx := &conway.ConwayTransaction{Body: conway.ConwayTransactionBody{
				TxInputs: conway.NewConwayTransactionInputSet(
					[]shelley.ShelleyTransactionInput{input},
				),
				TxOutputs: []babbage.BabbageTransactionOutput{{
					OutputAmount: mary.MaryTransactionOutputValue{
						Amount: output,
					},
				}},
				TxCertificates: certificates,
			}}
			for _, phase2Valid := range []bool{false, true} {
				tx.TxIsValid = phase2Valid
				require.NoError(t, conway.UtxoValidateValueNotConservedUtxo(
					tx, 0, state, params,
				))
				err := conway.UtxoValidateCertificateDeposits(
					tx,
					0,
					state,
					params,
				)
				if phase2Valid && !test.validCertificates {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
			}
			tx.TxIsValid = false
			wrongOutput := inputAmount + recordedDeposit
			if wrongOutput == output {
				wrongOutput++
			}
			tx.Body.TxOutputs[0].OutputAmount.Amount = wrongOutput
			err := conway.UtxoValidateValueNotConservedUtxo(
				tx,
				0,
				state,
				params,
			)
			var conservationErr shelley.ValueNotConservedUtxoError
			require.ErrorAs(t, err, &conservationErr)
			require.Equal(
				t,
				new(big.Int).SetUint64(output),
				conservationErr.Consumed,
			)
			require.Equal(
				t,
				new(big.Int).SetUint64(wrongOutput),
				conservationErr.Produced,
			)
		})
	}
}

// The deposit rule alone reports the wrong supplied deposit or refund error.
// Value conservation counts the protocol-parameter deposits and the recorded
// stake refunds, so a transaction balanced against the wrong supplied amount
// is also a value mismatch, and one whose refund the ledger would not pay
// still balances without it.
func TestValueConservationLeavesDepositFailuresToDepositRules(t *testing.T) {
	t.Parallel()
	const (
		inputAmount     = uint64(10_000_000_000)
		keyDeposit      = uint64(2_000_000)
		drepDeposit     = uint64(500_000_000)
		proposalDeposit = uint64(1_000_000_000)
		recordedStake   = uint64(2_000_000)
		wrongAmount     = uint64(1_000_000)
	)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	credential := common.Credential{CredType: common.CredentialTypeAddrKeyHash}
	credential.Credential[0] = 0x42
	params := &conway.ConwayProtocolParameters{
		KeyDeposit:       uint(keyDeposit),
		DRepDeposit:      drepDeposit,
		GovActionDeposit: proposalDeposit,
	}
	rewardAddr := makeConwayRewardAddress(t, credential.Credential)
	unregistered := mockledger.NewLedgerStateBuilder().
		WithUtxos([]common.Utxo{{
			Id:     input,
			Output: shelley.ShelleyTransactionOutput{OutputAmount: inputAmount},
		}}).
		Build()
	registered := certificateDepositLedgerState{
		LedgerState: mockledger.NewLedgerStateBuilder().
			WithUtxos([]common.Utxo{{
				Id: input,
				Output: shelley.ShelleyTransactionOutput{
					OutputAmount: inputAmount,
				},
			}}).
			WithRewardAccountCredentialBalance(credential, 0).
			Build(),
		deposits: map[certificateDepositCredentialKey]uint64{{
			credType: credential.CredType,
			hash:     credential.Credential,
		}: recordedStake},
	}
	certificate := func(cert common.Certificate) []common.CertificateWrapper {
		return []common.CertificateWrapper{{
			Type: uint(cert.Type()), Certificate: cert,
		}}
	}
	for _, test := range []struct {
		name         string
		state        common.LedgerState
		certificates []common.CertificateWrapper
		proposals    []conway.ConwayProposalProcedure
		// output balances the transaction against the supplied amounts.
		output          uint64
		conserved       bool
		depositRule     common.UtxoValidationRuleFunc
		depositRuleWant error
	}{
		{
			name:  "proposal deposit",
			state: unregistered,
			proposals: []conway.ConwayProposalProcedure{{
				PPDeposit:       wrongAmount,
				PPRewardAccount: rewardAddr,
				PPGovAction: conway.ConwayGovAction{
					Action: &common.InfoGovAction{},
				},
			}},
			output:      inputAmount - wrongAmount,
			depositRule: conway.UtxoValidateProposalDeposit,
			depositRuleWant: conway.ProposalDepositIncorrectError{
				Supplied: wrongAmount, Expected: proposalDeposit,
			},
		},
		{
			name:  "DRep registration deposit",
			state: unregistered,
			certificates: certificate(&common.RegistrationDrepCertificate{
				CertType:       uint(common.CertificateTypeRegistrationDrep),
				DrepCredential: credential,
				Amount:         wrongAmount,
			}),
			output:      inputAmount - wrongAmount,
			depositRule: conway.UtxoValidateCertificateDeposits,
			depositRuleWant: conway.CertificateDepositIncorrectError{
				CertificateType: common.CertificateTypeRegistrationDrep,
				Supplied:        wrongAmount,
				Expected:        drepDeposit,
			},
		},
		{
			name:  "stake registration deposit",
			state: unregistered,
			certificates: certificate(&common.RegistrationCertificate{
				CertType:        uint(common.CertificateTypeRegistration),
				StakeCredential: credential,
				Amount:          wrongAmount,
			}),
			output:      inputAmount - wrongAmount,
			depositRule: conway.UtxoValidateCertificateDeposits,
			depositRuleWant: conway.CertificateDepositIncorrectError{
				CertificateType: common.CertificateTypeRegistration,
				Supplied:        wrongAmount,
				Expected:        keyDeposit,
			},
		},
		{
			name:  "stake deregistration refund",
			state: registered,
			certificates: certificate(&common.DeregistrationCertificate{
				CertType:        uint(common.CertificateTypeDeregistration),
				StakeCredential: credential,
				Amount:          wrongAmount,
			}),
			output:      inputAmount + wrongAmount,
			depositRule: conway.UtxoValidateCertificateDeposits,
			depositRuleWant: conway.CertificateRefundIncorrectError{
				CertificateType: common.CertificateTypeDeregistration,
				Supplied:        wrongAmount,
				Expected:        recordedStake,
			},
		},
		{
			name:  "deregistration of an unregistered credential",
			state: unregistered,
			certificates: certificate(&common.StakeDeregistrationCertificate{
				CertType:        uint(common.CertificateTypeStakeDeregistration),
				StakeCredential: credential,
			}),
			output:      inputAmount,
			conserved:   true,
			depositRule: conway.UtxoValidateCertificateDeposits,
			depositRuleWant: conway.StakeCredentialNotRegisteredError{
				Credential: credential,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			tx := &conway.ConwayTransaction{
				TxIsValid: true,
				Body: conway.ConwayTransactionBody{
					TxInputs: conway.NewConwayTransactionInputSet(
						[]shelley.ShelleyTransactionInput{input},
					),
					TxOutputs: []babbage.BabbageTransactionOutput{{
						OutputAmount: mary.MaryTransactionOutputValue{
							Amount: test.output,
						},
					}},
					TxCertificates:       test.certificates,
					TxProposalProcedures: test.proposals,
				},
			}
			err := conway.UtxoValidateValueNotConservedUtxo(
				tx, 0, test.state, params,
			)
			if test.conserved {
				require.NoError(t, err)
			} else {
				var notConserved shelley.ValueNotConservedUtxoError
				require.ErrorAs(t, err, &notConserved)
			}
			require.Equal(
				t,
				test.depositRuleWant,
				test.depositRule(tx, 0, test.state, params),
			)
		})
	}
}

// conwayTotalRefundsTxCerts (Shelley TxCert.hs shelleyTotalRefundsTxCerts)
// refunds a deregistration of a credential registered earlier in the same
// transaction at the key deposit, and any other deregistration at the deposit
// recorded before the transaction. Validity of a repeated deregistration is
// the certificate rules' concern, so value conservation counts each one.
func TestValueConservationRefundsEachDeregistrationAsReference(
	t *testing.T,
) {
	t.Parallel()
	const (
		inputAmount = uint64(100_000_000)
		keyDeposit  = uint64(3_000_000)
		recorded    = uint64(2_000_000)
	)
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	credential := common.Credential{CredType: common.CredentialTypeAddrKeyHash}
	credential.Credential[0] = 0x42
	state := certificateDepositLedgerState{
		LedgerState: mockledger.NewLedgerStateBuilder().
			WithUtxos([]common.Utxo{{
				Id: input,
				Output: shelley.ShelleyTransactionOutput{
					OutputAmount: inputAmount,
				},
			}}).
			WithStakeRegistrations([]common.StakeRegistrationCertificate{
				{StakeCredential: credential},
			}).
			Build(),
		deposits: map[certificateDepositCredentialKey]uint64{{
			credType: credential.CredType,
			hash:     credential.Credential,
		}: recorded},
	}
	legacyDeregistration := common.CertificateWrapper{
		Type: uint(common.CertificateTypeStakeDeregistration),
		Certificate: &common.StakeDeregistrationCertificate{
			StakeCredential: credential,
		},
	}
	explicitDeregistration := common.CertificateWrapper{
		Type: uint(common.CertificateTypeDeregistration),
		Certificate: &common.DeregistrationCertificate{
			StakeCredential: credential,
			Amount:          recorded,
		},
	}
	registration := common.CertificateWrapper{
		Type: uint(common.CertificateTypeStakeRegistration),
		Certificate: &common.StakeRegistrationCertificate{
			StakeCredential: credential,
		},
	}
	params := &conway.ConwayProtocolParameters{KeyDeposit: uint(keyDeposit)}
	tests := []struct {
		name         string
		certificates []common.CertificateWrapper
		output       uint64
	}{
		{
			name: "legacy and explicit deregistration",
			certificates: []common.CertificateWrapper{
				legacyDeregistration,
				explicitDeregistration,
			},
			output: inputAmount + 2*recorded,
		},
		{
			name: "registration then two deregistrations",
			certificates: []common.CertificateWrapper{
				registration,
				legacyDeregistration,
				explicitDeregistration,
			},
			output: inputAmount - keyDeposit + keyDeposit + recorded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tx := &conway.ConwayTransaction{
				TxIsValid: true,
				Body: conway.ConwayTransactionBody{
					TxInputs: conway.NewConwayTransactionInputSet(
						[]shelley.ShelleyTransactionInput{input},
					),
					TxOutputs: []babbage.BabbageTransactionOutput{{
						OutputAmount: mary.MaryTransactionOutputValue{
							Amount: tt.output,
						},
					}},
					TxCertificates: tt.certificates,
				},
			}
			require.NoError(t, conway.UtxoValidateValueNotConservedUtxo(
				tx, 0, state, params,
			))
		})
	}
}
