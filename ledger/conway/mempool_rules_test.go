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
	"errors"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

func TestMempoolValidateUnelectedCommitteeVoters(t *testing.T) {
	t.Parallel()
	coldHash := common.Blake2b224Hash([]byte("mempool-cc-cold"))
	hotHash := common.Blake2b224Hash([]byte("mempool-cc-hot"))
	cold := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: coldHash,
	}
	hot := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: hotHash,
	}
	keyVoter := common.Voter{
		Type: common.VoterTypeConstitutionalCommitteeHotKeyHash,
		Hash: hotHash,
	}
	scriptVoter := common.Voter{
		Type: common.VoterTypeConstitutionalCommitteeHotScriptHash,
		Hash: hotHash,
	}
	drepVoter := common.Voter{
		Type: common.VoterTypeDRepKeyHash,
		Hash: hotHash,
	}
	authorizeCert := []common.CertificateWrapper{
		mkCertWrapper(
			uint(common.CertificateTypeAuthCommitteeHot),
			&common.AuthCommitteeHotCertificate{
				CertType:       uint(common.CertificateTypeAuthCommitteeHot),
				ColdCredential: cold,
				HotCredential:  hot,
			},
		),
	}
	pparams := func(major uint) *conway.ConwayProtocolParameters {
		pp := govOverlayPparams()
		pp.ProtocolVersion.Major = major
		return pp
	}
	// state models the snapshot before the transaction: authorized reports
	// whether the hot credential is already authorized by the cold one and
	// elected whether the cold credential is in the enacted committee.
	state := func(authorized, elected bool) committeeCredentialLedgerState {
		return committeeCredentialLedgerState{
			LedgerState: mockledger.NewLedgerStateBuilder().Build(),
			available:   true,
			hotColdLookup: func(
				credential common.Credential,
			) ([]common.Credential, error) {
				if authorized && sameCredential(credential, hot) {
					return []common.Credential{cold}, nil
				}
				return nil, nil
			},
			electedLookup: func(credential common.Credential) (bool, error) {
				return elected && sameCredential(credential, cold), nil
			},
		}
	}
	actionId := common.GovActionId{TransactionId: common.Blake2b256{0x71}}

	tests := []struct {
		name       string
		major      uint
		voter      common.Voter
		certs      []common.CertificateWrapper
		authorized bool
		elected    bool
		wantErr    bool
		// wantBlockErr is the result of the block-validation rule, which
		// applies the election restriction only from PV11.
		wantBlockErr bool
	}{
		{
			name: "PV10 member of pending proposal only", major: 10,
			voter: keyVoter, authorized: true, elected: false,
			wantErr: true,
		},
		{
			name: "PV9 member of pending proposal only", major: 9,
			voter: keyVoter, authorized: true, elected: false,
			wantErr: true,
		},
		{
			name: "PV10 authorized in the same transaction", major: 10,
			voter: keyVoter, certs: authorizeCert,
			authorized: false, elected: true, wantErr: true,
		},
		{
			name: "PV10 script voter, key authorized only", major: 10,
			voter: scriptVoter, authorized: true, elected: true,
			wantErr: true,
		},
		{
			name: "PV10 elected authorized member", major: 10,
			voter: keyVoter, authorized: true, elected: true,
		},
		{
			name: "PV10 DRep voter is not checked", major: 10,
			voter: drepVoter, authorized: false, elected: false,
		},
		{
			name:  "PV11 unelected voter is left to block validation",
			major: 11, voter: keyVoter, authorized: true, elected: false,
			wantBlockErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tx := mkCertsAndVoteTx(tt.certs, tt.voter, actionId)
			ls := state(tt.authorized, tt.elected)
			pp := pparams(tt.major)

			err := common.VerifyTransaction(
				tx, 0, ls, pp, conway.MempoolValidationRules,
			)
			if tt.wantErr {
				var failure conway.MempoolFailureUnelectedCommitteeVoterError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, tt.voter, failure.Voter)
				// The mempool failure is not the GOV failure.
				var govErr conway.UnelectedCommitteeVoterError
				require.False(t, errors.As(err, &govErr))
			} else {
				require.NoError(t, err)
			}

			blockErr := conway.UtxoValidateUnelectedCommitteeVoters(
				tx, 0, ls, pp,
			)
			if tt.wantBlockErr {
				var unelected conway.UnelectedCommitteeVoterError
				require.ErrorAs(t, blockErr, &unelected)
			} else {
				require.NoError(t, blockErr)
			}
		})
	}
}

func sameCredential(a, b common.Credential) bool {
	return a.CredType == b.CredType && a.Credential == b.Credential
}

func TestMempoolValidateUnelectedCommitteeVotersNonCommitteeVoters(t *testing.T) {
	t.Parallel()
	hash := common.Blake2b224Hash([]byte("mempool-non-cc-voter"))
	actionId := common.GovActionId{TransactionId: common.Blake2b256{0x72}}
	pp := govOverlayPparams()
	pp.ProtocolVersion.Major = 10
	// A provider without committee credential or voting capabilities.
	ls := mockledger.NewLedgerStateBuilder().Build()

	tests := []struct {
		name  string
		voter common.Voter
		// wantUnavailable is set for a committee voter, which needs the
		// committee capabilities.
		wantUnavailable bool
	}{
		{
			name:  "DRep key voter",
			voter: common.Voter{Type: common.VoterTypeDRepKeyHash, Hash: hash},
		},
		{
			name: "DRep script voter",
			voter: common.Voter{
				Type: common.VoterTypeDRepScriptHash, Hash: hash,
			},
		},
		{
			name: "stake pool voter",
			voter: common.Voter{
				Type: common.VoterTypeStakingPoolKeyHash, Hash: hash,
			},
		},
		{
			name: "committee voter needs committee state",
			voter: common.Voter{
				Type: common.VoterTypeConstitutionalCommitteeHotKeyHash,
				Hash: hash,
			},
			wantUnavailable: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tx := mkCertsAndVoteTx(nil, tt.voter, actionId)
			err := common.VerifyTransaction(
				tx, 0, ls, pp, conway.MempoolValidationRules,
			)
			if tt.wantUnavailable {
				var unavailable conway.CommitteeStateUnavailableError
				require.ErrorAs(t, err, &unavailable)
				return
			}
			require.NoError(t, err)
		})
	}
}
