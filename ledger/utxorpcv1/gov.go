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

package utxorpcv1

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

func govAction(
	action common.GovAction,
	old *v1alpha.GovernanceAction,
) (*v1.GovernanceAction, error) {
	switch a := action.(type) {
	case *common.InfoGovAction:
		return &v1.GovernanceAction{
			GovernanceAction: &v1.GovernanceAction_InfoAction{
				InfoAction: &v1.InfoAction{},
			},
		}, nil
	case *conway.ConwayParameterChangeGovAction:
		update, err := conwayParamUpdate(a)
		if err != nil {
			return nil, err
		}
		return parameterChange(old.GetParameterChangeAction(), update)
	case *dijkstra.DijkstraParameterChangeGovAction:
		update, err := dijkstraParamUpdate(a)
		if err != nil {
			return nil, err
		}
		return parameterChange(old.GetParameterChangeAction(), update)
	}
	return transcode[v1.GovernanceAction](old)
}

func parameterChange(
	old *v1alpha.ParameterChangeAction,
	update *v1.PParamsUpdate,
) (*v1.GovernanceAction, error) {
	id, err := transcode[v1.GovernanceActionId](old.GetGovActionId())
	if err != nil {
		return nil, fmt.Errorf("previous action id: %w", err)
	}
	return &v1.GovernanceAction{
		GovernanceAction: &v1.GovernanceAction_ParameterChangeAction{
			ParameterChangeAction: &v1.ParameterChangeAction{
				GovActionId:         id,
				ProtocolParamUpdate: update,
				PolicyHash:          bytes.Clone(old.GetPolicyHash()),
			},
		},
	}, nil
}

// votes converts the voting procedures, ordered as cardano-ledger serializes
// them: committee, DRep and pool voters, script credentials before key
// credentials, then by hash; each voter's votes by governance action ID.
func votes(procedures common.VotingProcedures) ([]*v1.VoterVotes, error) {
	voters := make([]*common.Voter, 0, len(procedures))
	for voter := range procedures {
		if voter == nil {
			return nil, errors.New("nil voter")
		}
		voters = append(voters, voter)
	}
	slices.SortFunc(voters, func(a, b *common.Voter) int {
		if c := cmp.Compare(voterOrder(a.Type), voterOrder(b.Type)); c != 0 {
			return c
		}
		return bytes.Compare(a.Hash[:], b.Hash[:])
	})
	var ret []*v1.VoterVotes
	for _, voter := range voters {
		converted, err := voterVotes(voter)
		if err != nil {
			return nil, err
		}
		actions := procedures[voter]
		ids := make([]*common.GovActionId, 0, len(actions))
		for id := range actions {
			if id == nil {
				return nil, errors.New("nil governance action ID")
			}
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b *common.GovActionId) int {
			if c := bytes.Compare(
				a.TransactionId[:],
				b.TransactionId[:],
			); c != 0 {
				return c
			}
			return cmp.Compare(a.GovActionIdx, b.GovActionIdx)
		})
		for _, id := range ids {
			procedure, err := votingProcedure(id, actions[id])
			if err != nil {
				return nil, err
			}
			converted.Votes = append(converted.Votes, procedure)
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

func voterOrder(voterType uint8) int {
	switch voterType {
	case common.VoterTypeConstitutionalCommitteeHotScriptHash:
		return 0
	case common.VoterTypeConstitutionalCommitteeHotKeyHash:
		return 1
	case common.VoterTypeDRepScriptHash:
		return 2
	case common.VoterTypeDRepKeyHash:
		return 3
	}
	return 4 + int(voterType)
}

func voterVotes(voter *common.Voter) (*v1.VoterVotes, error) {
	credential := func(credType uint) (*v1.StakeCredential, error) {
		return stakeCredential(common.Credential{
			CredType:   credType,
			Credential: common.Blake2b224(voter.Hash),
		})
	}
	ret := &v1.VoterVotes{}
	switch voter.Type {
	case common.VoterTypeConstitutionalCommitteeHotKeyHash,
		common.VoterTypeConstitutionalCommitteeHotScriptHash:
		credType := uint(common.CredentialTypeAddrKeyHash)
		if voter.Type == common.VoterTypeConstitutionalCommitteeHotScriptHash {
			credType = common.CredentialTypeScriptHash
		}
		c, err := credential(credType)
		if err != nil {
			return nil, err
		}
		ret.Voter = &v1.VoterVotes_ConstitutionalCommittee{
			ConstitutionalCommittee: c,
		}
	case common.VoterTypeDRepKeyHash, common.VoterTypeDRepScriptHash:
		credType := uint(common.CredentialTypeAddrKeyHash)
		if voter.Type == common.VoterTypeDRepScriptHash {
			credType = common.CredentialTypeScriptHash
		}
		c, err := credential(credType)
		if err != nil {
			return nil, err
		}
		ret.Voter = &v1.VoterVotes_Drep{Drep: c}
	case common.VoterTypeStakingPoolKeyHash:
		ret.Voter = &v1.VoterVotes_Spo{Spo: bytes.Clone(voter.Hash[:])}
	default:
		return nil, fmt.Errorf("unsupported voter type %d", voter.Type)
	}
	return ret, nil
}

func votingProcedure(
	id *common.GovActionId,
	procedure common.VotingProcedure,
) (*v1.VotingProcedure, error) {
	ret := &v1.VotingProcedure{
		GovActionId: &v1.GovernanceActionId{
			TransactionId:         bytes.Clone(id.TransactionId[:]),
			GovernanceActionIndex: id.GovActionIdx,
		},
	}
	switch procedure.Vote {
	case common.GovVoteNo:
		ret.Vote = v1.Vote_VOTE_NO
	case common.GovVoteYes:
		ret.Vote = v1.Vote_VOTE_YES
	case common.GovVoteAbstain:
		ret.Vote = v1.Vote_VOTE_ABSTAIN
	default:
		return nil, fmt.Errorf("unsupported vote %d", procedure.Vote)
	}
	if anchor := procedure.Anchor; anchor != nil {
		ret.Anchor = &v1.Anchor{
			Url:         anchor.Url,
			ContentHash: bytes.Clone(anchor.DataHash[:]),
		}
	}
	return ret, nil
}
