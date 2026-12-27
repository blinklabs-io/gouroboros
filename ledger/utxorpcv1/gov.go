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
	"fmt"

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
				PolicyHash:          old.GetPolicyHash(),
			},
		},
	}, nil
}
