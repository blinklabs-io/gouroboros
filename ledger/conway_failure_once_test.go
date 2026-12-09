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
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/require"
)

// conwayRuleFailures runs every composed Conway rule on its own, as a node
// collecting the whole failure list does, and counts the rules whose error
// matches each named failure.
func conwayRuleFailures(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
	failures map[string]func(error) bool,
) map[string]int {
	counts := make(map[string]int, len(failures))
	for name := range failures {
		counts[name] = 0
	}
	for _, rule := range conway.UtxoValidationRules {
		err := rule(tx, slot, ls, pp)
		if err == nil {
			continue
		}
		for name, match := range failures {
			if match(err) {
				counts[name]++
			}
		}
	}
	return counts
}

func failureAs[T error]() func(error) bool {
	return func(err error) bool {
		var target T
		return errors.As(err, &target)
	}
}

const failureOnceTxId = "0101010101010101010101010101010101010101010101010101010101010101"

// TestConwayRulesReportEachFailureOnce runs each composed rule independently
// and checks that a failure the reference ledger reports once is reported by
// exactly one rule, and that a failure it reports is reported at all.
func TestConwayRulesReportEachFailureOnce(t *testing.T) {
	t.Parallel()

	t.Run("vote by an unknown DRep on an unknown action", func(t *testing.T) {
		t.Parallel()
		voter := &common.Voter{
			Type: common.VoterTypeDRepKeyHash,
			Hash: common.Blake2b224{0x01},
		}
		actionId := &common.GovActionId{
			TransactionId: common.Blake2b256{0x02},
		}
		tx := &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxVotingProcedures: common.VotingProcedures{
					voter: {actionId: {Vote: common.GovVoteYes}},
				},
			},
		}
		pp := &conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionPlomin,
			},
		}
		counts := conwayRuleFailures(
			tx, 0, mockledger.NewLedgerStateBuilder().Build(), pp,
			map[string]func(error) bool{
				"VotersDoNotExist":     failureAs[conway.UnknownVoterError](),
				"GovActionsDoNotExist": failureAs[conway.UnknownGovActionIdError](),
			},
		)
		require.Equal(t, map[string]int{
			"VotersDoNotExist":     1,
			"GovActionsDoNotExist": 0,
		}, counts)
	})

	t.Run("vote by an unknown DRep on an expired action", func(t *testing.T) {
		t.Parallel()
		voter := &common.Voter{
			Type: common.VoterTypeDRepKeyHash,
			Hash: common.Blake2b224{0x01},
		}
		actionId := common.GovActionId{
			TransactionId: common.Blake2b256{0x02},
		}
		tx := &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxVotingProcedures: common.VotingProcedures{
					voter: {&actionId: {Vote: common.GovVoteYes}},
				},
			},
		}
		ls := mockledger.NewLedgerStateBuilder().
			WithGovActions(map[string]*common.GovActionState{
				fmt.Sprintf("%x#%d", actionId.TransactionId[:], actionId.GovActionIdx): {
					ActionId:   actionId,
					ActionType: common.GovActionTypeInfo,
					ExpirySlot: 10,
				},
			}).
			Build()
		pp := &conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionPlomin,
			},
		}
		counts := conwayRuleFailures(
			tx, 11, ls, pp,
			map[string]func(error) bool{
				"VotersDoNotExist":         failureAs[conway.UnknownVoterError](),
				"VotingOnExpiredGovAction": failureAs[conway.VotingOnExpiredGovActionError](),
			},
		)
		require.Equal(t, map[string]int{
			"VotersDoNotExist":         1,
			"VotingOnExpiredGovAction": 0,
		}, counts)
	})

	t.Run("vote by a known DRep on an unknown action", func(t *testing.T) {
		t.Parallel()
		voter := &common.Voter{
			Type: common.VoterTypeDRepKeyHash,
			Hash: common.Blake2b224{0x01},
		}
		actionId := &common.GovActionId{
			TransactionId: common.Blake2b256{0x02},
		}
		tx := &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxVotingProcedures: common.VotingProcedures{
					voter: {actionId: {Vote: common.GovVoteYes}},
				},
			},
		}
		ls := mockledger.NewLedgerStateBuilder().
			WithDRepRegistrations([]common.DRepRegistration{{
				Credential: common.Credential{
					CredType:   common.CredentialTypeAddrKeyHash,
					Credential: voter.Hash,
				},
			}}).
			Build()
		pp := &conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionPlomin,
			},
		}
		counts := conwayRuleFailures(
			tx, 0, ls, pp,
			map[string]func(error) bool{
				"VotersDoNotExist":     failureAs[conway.UnknownVoterError](),
				"GovActionsDoNotExist": failureAs[conway.UnknownGovActionIdError](),
			},
		)
		require.Equal(t, map[string]int{
			"VotersDoNotExist":     0,
			"GovActionsDoNotExist": 1,
		}, counts)
	})

	t.Run("vote by a known pool on an unknown action", func(t *testing.T) {
		t.Parallel()
		pool := poolKeyHash(0x08)
		voter := &common.Voter{
			Type: common.VoterTypeStakingPoolKeyHash,
			Hash: common.Blake2b224(pool),
		}
		actionId := &common.GovActionId{
			TransactionId: common.Blake2b256{0x02},
		}
		tx := &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxVotingProcedures: common.VotingProcedures{
					voter: {actionId: {Vote: common.GovVoteYes}},
				},
			},
		}
		ls := mockledger.NewLedgerStateBuilder().
			WithPools([]*common.PoolRegistrationCertificate{{Operator: pool}}).
			Build()
		pp := &conway.ConwayProtocolParameters{
			ProtocolVersion: common.ProtocolParametersProtocolVersion{
				Major: common.ProtocolVersionPlomin,
			},
		}
		counts := conwayRuleFailures(
			tx, 0, ls, pp,
			map[string]func(error) bool{
				"VotersDoNotExist":     failureAs[conway.UnknownVoterError](),
				"GovActionsDoNotExist": failureAs[conway.UnknownGovActionIdError](),
			},
		)
		require.Equal(t, map[string]int{
			"VotersDoNotExist":     0,
			"GovActionsDoNotExist": 1,
		}, counts)
	})

	t.Run(
		"vote by an unknown pool on a treasury withdrawal",
		func(t *testing.T) {
			t.Parallel()
			voter := &common.Voter{
				Type: common.VoterTypeStakingPoolKeyHash,
				Hash: common.Blake2b224{0x09},
			}
			actionId := common.GovActionId{
				TransactionId: common.Blake2b256{0x02},
			}
			tx := &conway.ConwayTransaction{
				TxIsValid: true,
				Body: conway.ConwayTransactionBody{
					TxVotingProcedures: common.VotingProcedures{
						voter: {&actionId: {Vote: common.GovVoteYes}},
					},
				},
			}
			ls := mockledger.NewLedgerStateBuilder().
				WithGovActions(map[string]*common.GovActionState{
					fmt.Sprintf("%x#%d", actionId.TransactionId[:], actionId.GovActionIdx): {
						ActionId:   actionId,
						ActionType: common.GovActionTypeTreasuryWithdrawal,
						ExpirySlot: 10,
					},
				}).
				Build()
			pp := &conway.ConwayProtocolParameters{
				ProtocolVersion: common.ProtocolParametersProtocolVersion{
					Major: common.ProtocolVersionPlomin,
				},
			}
			counts := conwayRuleFailures(
				tx, 0, ls, pp,
				map[string]func(error) bool{
					"VotersDoNotExist": failureAs[conway.UnknownVoterError](),
					"DisallowedVoters": failureAs[conway.StakePoolVotingRestrictionError](),
				},
			)
			require.Equal(t, map[string]int{
				"VotersDoNotExist": 1,
				"DisallowedVoters": 0,
			}, counts)
		},
	)

	t.Run(
		"bootstrap vote by an unknown DRep on a parameter change",
		func(t *testing.T) {
			t.Parallel()
			voter := &common.Voter{
				Type: common.VoterTypeDRepKeyHash,
				Hash: common.Blake2b224{0x01},
			}
			actionId := common.GovActionId{
				TransactionId: common.Blake2b256{0x02},
			}
			tx := &conway.ConwayTransaction{
				TxIsValid: true,
				Body: conway.ConwayTransactionBody{
					TxVotingProcedures: common.VotingProcedures{
						voter: {&actionId: {Vote: common.GovVoteYes}},
					},
				},
			}
			ls := mockledger.NewLedgerStateBuilder().
				WithGovActions(map[string]*common.GovActionState{
					fmt.Sprintf("%x#%d", actionId.TransactionId[:], actionId.GovActionIdx): {
						ActionId:   actionId,
						ActionType: common.GovActionTypeParameterChange,
						ExpirySlot: 10,
					},
				}).
				Build()
			pp := &conway.ConwayProtocolParameters{
				ProtocolVersion: common.ProtocolParametersProtocolVersion{
					Major: common.ProtocolVersionConway,
				},
			}
			counts := conwayRuleFailures(
				tx, 0, ls, pp,
				map[string]func(error) bool{
					"VotersDoNotExist":               failureAs[conway.UnknownVoterError](),
					"DisallowedVotesDuringBootstrap": failureAs[conway.BootstrapVotingRestrictionError](),
				},
			)
			require.Equal(t, map[string]int{
				"VotersDoNotExist":               1,
				"DisallowedVotesDuringBootstrap": 0,
			}, counts)
		},
	)

	t.Run(
		"vote by an unknown committee member on no confidence",
		func(t *testing.T) {
			t.Parallel()
			voter := &common.Voter{
				Type: common.VoterTypeConstitutionalCommitteeHotKeyHash,
				Hash: common.Blake2b224{0x0a},
			}
			actionId := common.GovActionId{
				TransactionId: common.Blake2b256{0x02},
			}
			tx := &conway.ConwayTransaction{
				TxIsValid: true,
				Body: conway.ConwayTransactionBody{
					TxVotingProcedures: common.VotingProcedures{
						voter: {&actionId: {Vote: common.GovVoteYes}},
					},
				},
			}
			ls := mockledger.NewLedgerStateBuilder().
				WithGovActions(map[string]*common.GovActionState{
					fmt.Sprintf("%x#%d", actionId.TransactionId[:], actionId.GovActionIdx): {
						ActionId:   actionId,
						ActionType: common.GovActionTypeNoConfidence,
						ExpirySlot: 10,
					},
				}).
				Build()
			pp := &conway.ConwayProtocolParameters{
				ProtocolVersion: common.ProtocolParametersProtocolVersion{
					Major: common.ProtocolVersionPlomin,
				},
			}
			counts := conwayRuleFailures(
				tx, 0, ls, pp,
				map[string]func(error) bool{
					"VotersDoNotExist": failureAs[conway.UnknownVoterError](),
					"DisallowedVoters": failureAs[conway.CCVotingRestrictionError](),
				},
			)
			require.Equal(t, map[string]int{
				"VotersDoNotExist": 1,
				"DisallowedVoters": 0,
			}, counts)
		},
	)

	t.Run("re-registering a registered stake key", func(t *testing.T) {
		t.Parallel()
		const keyDeposit = 2_000_000
		credential := common.Credential{
			CredType:   common.CredentialTypeAddrKeyHash,
			Credential: common.Blake2b224{0x03},
		}
		tx := &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxCertificates: []common.CertificateWrapper{{
					Type: uint(common.CertificateTypeRegistration),
					Certificate: &common.RegistrationCertificate{
						CertType: uint(
							common.CertificateTypeRegistration,
						),
						StakeCredential: credential,
						Amount:          keyDeposit,
					},
				}},
			},
		}
		ls := mockledger.NewLedgerStateBuilder().
			WithStakeCredentialRegistered(credential.Credential, true).
			Build()
		pp := &conway.ConwayProtocolParameters{KeyDeposit: keyDeposit}
		counts := conwayRuleFailures(
			tx, 0, ls, pp,
			map[string]func(error) bool{
				"StakeKeyRegisteredDELEG": failureAs[conway.StakeCredentialAlreadyRegisteredError](),
			},
		)
		require.Equal(
			t,
			map[string]int{"StakeKeyRegisteredDELEG": 1},
			counts,
		)
	})

	t.Run("pool registration with a VRF key hash in use", func(t *testing.T) {
		t.Parallel()
		registeringPool := poolKeyHash(0x05)
		otherPool := poolKeyHash(0x06)
		sharedVrf := vrfKeyHash(0x07)
		cert := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		tx := &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxCertificates: []common.CertificateWrapper{{
					Type:        uint(common.CertificateTypePoolRegistration),
					Certificate: cert,
				}},
			},
		}
		ls := withFuturePoolState(mockledger.NewLedgerStateBuilder().
			WithNetworkId(common.AddressNetworkMainnet).
			WithVrfKeyInUseFunc(
				func(
					hash common.Blake2b256,
				) (bool, common.PoolKeyHash, error) {
					if hash == sharedVrf {
						return true, otherPool, nil
					}
					return false, common.PoolKeyHash{}, nil
				},
			).
			Build())
		counts := conwayRuleFailures(
			tx, 0, ls, conwayPparams(common.ProtocolVersionVanRossem, 0),
			map[string]func(error) bool{
				// Matched by message: the delegation rule used to report
				// this failure with an error type of its own.
				"VRFKeyHashAlreadyRegistered": func(err error) bool {
					return strings.Contains(err.Error(), "VRF key")
				},
			},
		)
		require.Equal(
			t,
			map[string]int{"VRFKeyHashAlreadyRegistered": 1},
			counts,
		)
	})

	t.Run("Plutus V1 spend of an output with no datum", func(t *testing.T) {
		t.Parallel()
		script := common.PlutusV1Script{0x01}
		input := shelley.MustNewShelleyTransactionInput(failureOnceTxId, 0)
		address, err := common.NewAddressFromParts(
			common.AddressTypeScriptNone,
			common.AddressNetworkTestnet,
			script.Hash().Bytes(),
			nil,
		)
		require.NoError(t, err)
		utxo := common.Utxo{
			Id: input,
			Output: &alonzo.AlonzoTransactionOutput{
				OutputAddress: address,
				OutputAmount: mary.MaryTransactionOutputValue{
					Amount: 1_000_000,
				},
			},
		}
		datum := common.Datum{Data: data.NewInteger(big.NewInt(1))}
		tx := &conway.ConwayTransaction{
			TxIsValid: true,
			Body: conway.ConwayTransactionBody{
				TxInputs: conway.NewConwayTransactionInputSet(
					[]shelley.ShelleyTransactionInput{input},
				),
			},
			WitnessSet: conway.ConwayTransactionWitnessSet{
				WsPlutusV1Scripts: cbor.NewSetType(
					[]common.PlutusV1Script{script},
					true,
				),
				WsPlutusData: cbor.NewSetType([]common.Datum{datum}, true),
			},
		}
		ls := mockledger.NewLedgerStateBuilder().
			WithUtxos([]common.Utxo{utxo}).
			Build()
		counts := conwayRuleFailures(
			tx, 0, ls, &conway.ConwayProtocolParameters{},
			map[string]func(error) bool{
				"UnspendableUTxONoDatumHash":   failureAs[common.MissingDatumForSpendingScriptError](),
				"NotAllowedSupplementalDatums": failureAs[common.NotAllowedSupplementalDatumsError](),
			},
		)
		require.Equal(t, map[string]int{
			"UnspendableUTxONoDatumHash":   1,
			"NotAllowedSupplementalDatums": 1,
		}, counts)
	})
}
