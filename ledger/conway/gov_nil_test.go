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
package conway

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/stretchr/testify/require"
)

// TestIsNilGovActionForms pins that nil interfaces and interfaces holding a
// typed-nil pointer are nil, and that a real action is not.
func TestIsNilGovActionForms(t *testing.T) {
	t.Parallel()
	require.True(t, isNilGovAction(nil))
	typedNils := map[string]common.GovAction{
		"parameter change":    (*ConwayParameterChangeGovAction)(nil),
		"hard fork":           (*common.HardForkInitiationGovAction)(nil),
		"treasury withdrawal": (*common.TreasuryWithdrawalGovAction)(nil),
		"no confidence":       (*common.NoConfidenceGovAction)(nil),
		"update committee":    (*common.UpdateCommitteeGovAction)(nil),
		"new constitution":    (*common.NewConstitutionGovAction)(nil),
		"info":                (*common.InfoGovAction)(nil),
		"later era":           (*laterEraGovAction)(nil),
	}
	for name, a := range typedNils {
		require.True(t, a != nil, name)
		require.True(t, isNilGovAction(a), "typed nil %s", name)
	}
	real := map[string]common.GovAction{
		"parameter change":    &ConwayParameterChangeGovAction{},
		"hard fork":           &common.HardForkInitiationGovAction{},
		"treasury withdrawal": &common.TreasuryWithdrawalGovAction{},
		"no confidence":       &common.NoConfidenceGovAction{},
		"update committee":    &common.UpdateCommitteeGovAction{},
		"new constitution":    &common.NewConstitutionGovAction{},
		"info":                &common.InfoGovAction{},
		"later era":           &laterEraGovAction{},
	}
	for name, a := range real {
		require.False(t, isNilGovAction(a), "non-nil %s", name)
	}
}

// laterEraGovAction stands in for an action type this package cannot name.
type laterEraGovAction struct {
	common.GovActionBase
}

func (a *laterEraGovAction) IsNilGovAction() bool { return a == nil }

func (*laterEraGovAction) ToPlutusData() (data.PlutusData, error) {
	return nil, nil
}

// wrappedLaterEraGovAction inherits IsNilGovAction through an embedded pointer,
// so calling it on a nil wrapper panics.
type wrappedLaterEraGovAction struct {
	*laterEraGovAction
}

// TestNewConwayGovActionRejectsNilWrapper pins that an unsupported type is
// rejected with an error without its nil hook being called.
func TestNewConwayGovActionRejectsNilWrapper(t *testing.T) {
	t.Parallel()
	require.NotPanics(t, func() {
		_, err := NewConwayGovAction((*wrappedLaterEraGovAction)(nil))
		require.ErrorContains(t, err, "unsupported governance action type")
	})
}
