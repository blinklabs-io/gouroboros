// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package dijkstra

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

// TestIsNilGovActionForms pins that nil interfaces and interfaces holding a
// typed-nil pointer are nil, and that a real action is not.
func TestIsNilGovActionForms(t *testing.T) {
	t.Parallel()
	require.True(t, isNilGovAction(nil))
	typedNils := map[string]common.GovAction{
		"parameter change":        (*DijkstraParameterChangeGovAction)(nil),
		"conway parameter change": (*conway.ConwayParameterChangeGovAction)(nil),
		"hard fork":               (*common.HardForkInitiationGovAction)(nil),
		"treasury withdrawal":     (*common.TreasuryWithdrawalGovAction)(nil),
		"no confidence":           (*common.NoConfidenceGovAction)(nil),
		"update committee":        (*common.UpdateCommitteeGovAction)(nil),
		"new constitution":        (*common.NewConstitutionGovAction)(nil),
		"info":                    (*common.InfoGovAction)(nil),
	}
	for name, a := range typedNils {
		require.True(t, a != nil, name)
		require.True(t, isNilGovAction(a), "typed nil %s", name)
	}
	real := map[string]common.GovAction{
		"parameter change":        &DijkstraParameterChangeGovAction{},
		"conway parameter change": &conway.ConwayParameterChangeGovAction{},
		"hard fork":               &common.HardForkInitiationGovAction{},
		"treasury withdrawal":     &common.TreasuryWithdrawalGovAction{},
		"no confidence":           &common.NoConfidenceGovAction{},
		"update committee":        &common.UpdateCommitteeGovAction{},
		"new constitution":        &common.NewConstitutionGovAction{},
		"info":                    &common.InfoGovAction{},
	}
	for name, a := range real {
		require.False(t, isNilGovAction(a), "non-nil %s", name)
	}
}

// TestDijkstraLedgerStateIsNilForms pins that a LedgerState holding a
// typed-nil pointer is nil, and a real state is not.
func TestDijkstraLedgerStateIsNilForms(t *testing.T) {
	t.Parallel()
	require.True(t, dijkstraLedgerStateIsNil((*mockledger.MockLedgerState)(nil)))
	require.False(t, dijkstraLedgerStateIsNil(&mockledger.MockLedgerState{}))
}

// foreignParameterChange stands in for a parameter change action defined
// outside this package that embeds the Dijkstra one.
type foreignParameterChange struct {
	*DijkstraParameterChangeGovAction
}

// TestIsNilGovActionForeignTypes pins that a typed-nil pointer of an action
// type this package does not list is nil, and a live one is not.
func TestIsNilGovActionForeignTypes(t *testing.T) {
	t.Parallel()
	typedNil := common.GovAction((*foreignParameterChange)(nil))
	require.True(t, typedNil != nil)
	require.True(t, isNilGovAction(typedNil))
	live := common.GovAction(&foreignParameterChange{
		DijkstraParameterChangeGovAction: &DijkstraParameterChangeGovAction{},
	})
	require.False(t, isNilGovAction(live))
}
