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

package conway

import (
	"errors"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// MempoolValidationRules holds the checks cardano-ledger applies only when a
// transaction is admitted to the mempool (Conway/Rules/Mempool.hs), on top of
// the ledger rules. They are not part of UtxoValidationRules: a block may
// contain a transaction they reject.
//
// A mempool must run these against the ledger state from before the
// transaction, in addition to UtxoValidationRules, for example:
//
//	err := common.VerifyTransaction(
//		tx, slot, ledgerState, pparams, conway.MempoolValidationRules,
//	)
var MempoolValidationRules = []common.UtxoValidationRuleFunc{
	MempoolValidateUnelectedCommitteeVoters,
}

// MempoolValidateUnelectedCommitteeVoters rejects a vote by a committee hot
// credential that no member of the enacted committee authorizes, before
// protocol version 11, with MempoolFailureUnelectedCommitteeVoterError. From version 11 the GOV rule enforces this itself
// (UtxoValidateUnelectedCommitteeVoters) and this rule does nothing.
//
// The reference evaluates it against the ledger state before the transaction,
// so an AuthCommitteeHotCertificate in the same transaction does not
// authorize the voter, and a cold credential named only in a pending
// UpdateCommittee proposal is not elected. Expired enacted members still
// count as elected.
func MempoolValidateUnelectedCommitteeVoters(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	conwayPp, ok := pp.(*ConwayProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	if conwayPp.ProtocolVersion.Major >= common.ProtocolVersionVanRossem {
		return nil
	}
	err := validateElectedCommitteeVoters(tx, ls, false)
	var unelected UnelectedCommitteeVoterError
	if errors.As(err, &unelected) {
		// The reference reports this check as ConwayMempoolFailure, not as
		// the GOV failure.
		return MempoolFailureUnelectedCommitteeVoterError{
			Voter: unelected.Voter,
		}
	}
	return err
}
