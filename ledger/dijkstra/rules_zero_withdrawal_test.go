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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

func dijkstraWithdrawalAddress(tx *DijkstraTransaction) *common.Address {
	var address *common.Address
	for candidate := range tx.Body.TxWithdrawals {
		address = candidate
	}
	return address
}

func TestDijkstraLegacyWithdrawalAmounts(t *testing.T) {
	t.Parallel()
	const balance = uint64(1_000_000)
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra

	for _, tc := range []struct {
		name       string
		script     common.Script
		withdrawal uint64
		valid      bool
	}{
		{"legacy zero", common.PlutusV1Script{0x41, 0x00}, 0, true},
		{"legacy V3 zero", common.PlutusV3Script{0x41, 0x00}, 0, true},
		{"legacy full", common.PlutusV1Script{0x41, 0x00}, balance, true},
		{"legacy partial", common.PlutusV1Script{0x41, 0x00}, balance / 2, false},
		{"legacy one below", common.PlutusV2Script{0x41, 0x00}, balance - 1, false},
		{"legacy above", common.PlutusV1Script{0x41, 0x00}, balance + 1, false},
		{"non-legacy zero", common.PlutusV4Script{0x41, 0x00}, 0, true},
		{"non-legacy partial", common.PlutusV4Script{0x41, 0x00}, balance / 2, true},
		{"non-legacy above", common.PlutusV4Script{0x41, 0x00}, balance + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tx, credential := testDijkstraWithdrawalTx(
				t,
				tc.withdrawal,
				tc.script,
			)
			ls := mockledger.NewLedgerStateBuilder().
				WithRewardAccountCredentialBalance(credential, balance).
				Build()
			err := UtxoValidateWithdrawals(tx, 0, ls, pp)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			var target shelley.IncorrectWithdrawalAmountError
			require.ErrorAs(t, err, &target)
			require.Equal(t, balance, target.Balance)
		})
	}
}

func TestDijkstraProtocolVersionZeroWithdrawalByEra(t *testing.T) {
	t.Parallel()
	const balance = uint64(1_000_000)
	script := common.PlutusV1Script{0x41, 0x00}

	for _, tc := range []struct {
		name  string
		major uint
		valid bool
	}{
		{"conway rejects zero", common.ProtocolVersionConway, false},
		{"dijkstra accepts zero", common.ProtocolVersionDijkstra, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pp := &DijkstraProtocolParameters{}
			pp.ProtocolVersion.Major = tc.major
			tx, credential := testDijkstraWithdrawalTx(t, 0, script)
			ls := mockledger.NewLedgerStateBuilder().
				WithRewardAccountCredentialBalance(credential, balance).
				Build()
			err := conway.UtxoValidateWithdrawals(tx, 0, ls, pp)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			var target shelley.IncorrectWithdrawalAmountError
			require.ErrorAs(t, err, &target)
		})
	}
}

func TestDijkstraLegacyZeroWithdrawalAfterSubTransactionDeposit(t *testing.T) {
	t.Parallel()
	const (
		startingBalance = uint64(100)
		deposit         = uint64(50)
	)
	pp := &DijkstraProtocolParameters{}
	pp.ProtocolVersion.Major = common.ProtocolVersionDijkstra
	script := common.PlutusV1Script{0x41, 0x00}

	for _, tc := range []struct {
		name       string
		withdrawal uint64
		valid      bool
	}{
		{"observed balance", startingBalance + deposit, true},
		{"zero", 0, true},
		{"starting balance", startingBalance, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tx, credential := testDijkstraWithdrawalTx(
				t,
				tc.withdrawal,
				script,
			)
			address := dijkstraWithdrawalAddress(tx)
			tx.Body.TxSubTransactions = cbor.NewSetType(
				[]DijkstraSubTransaction{{Body: DijkstraSubTransactionBody{
					TxDirectDeposits: DijkstraDirectDeposits{
						dijkstraIntervalKey(t, address): deposit,
					},
				}}},
				false,
			)
			ls := mockledger.NewLedgerStateBuilder().
				WithRewardAccountCredentialBalance(
					credential,
					startingBalance,
				).
				Build()
			err := UtxoValidateWithdrawals(tx, 0, ls, pp)
			if tc.valid {
				require.NoError(t, err)
				batchRule, _ := dijkstraValidationRule(
					t,
					"ledger/dijkstra.UtxoValidateBatchWithdrawals",
				)
				require.NoError(t, batchRule(tx, 0, ls, pp))
				return
			}
			var target shelley.IncorrectWithdrawalAmountError
			require.ErrorAs(t, err, &target)
			require.Equal(t, startingBalance+deposit, target.Balance)
		})
	}
}

func TestDijkstraZeroWithdrawalLeavesThreadedBalanceUnchanged(t *testing.T) {
	t.Parallel()
	const balance = uint64(100)
	tx, credential := testDijkstraWithdrawalTx(
		t,
		0,
		common.PlutusV1Script{0x41, 0x00},
	)
	ls := mockledger.NewLedgerStateBuilder().
		WithRewardAccountCredentialBalance(credential, balance).
		Build()
	state := newDijkstraAccountStateOverlay(ls)

	require.NoError(t, dijkstraApplyAccountWithdrawals(&tx.Body, state))
	account, err := state.account(credential)
	require.NoError(t, err)
	require.True(t, account.registered)
	require.Equal(t, balance, account.balance)
}
