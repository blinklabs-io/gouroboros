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

package common_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

// TestVerifyTransactionPassesNilLedgerState pins that rules run by
// VerifyTransaction see a missing ledger state as a nil interface, so they do
// not have to recognize a typed nil pointer.
func TestVerifyTransactionPassesNilLedgerState(t *testing.T) {
	t.Parallel()
	for name, ls := range map[string]common.LedgerState{
		"nil":       nil,
		"typed nil": (*mockledger.MockLedgerState)(nil),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ran := false
			rule := func(
				_ common.Transaction,
				_ uint64,
				got common.LedgerState,
				_ common.ProtocolParameters,
			) error {
				ran = true
				require.True(t, got == nil)
				return nil
			}
			require.NoError(t, common.VerifyTransaction(
				nil, 0, ls, nil, []common.UtxoValidationRuleFunc{rule},
			))
			require.True(t, ran)
		})
	}
}
