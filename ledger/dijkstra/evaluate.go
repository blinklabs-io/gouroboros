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
	"errors"
	"fmt"
	"maps"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
)

// PlutusRedeemerEvaluation is the execution cost and trace messages of one
// Plutus redeemer of a Dijkstra transaction.
type PlutusRedeemerEvaluation struct {
	// SubTransactionIndex is the position of the sub-transaction carrying the
	// redeemer, or nil for a redeemer of the top-level transaction.
	SubTransactionIndex *uint32
	Key                 common.RedeemerKey
	ExUnits             common.ExUnits
	// Logs holds the messages the script emitted with the trace builtin, in
	// emission order, or nil if it traced nothing.
	Logs []string
}

// EvaluatePlutusScripts runs the Plutus script of every redeemer at every
// level of tx, with budget as each script's execution limit, and returns the
// execution units and trace messages of each one. A script failure is
// returned as a PlutusScriptLevelFailedError naming the failing level and
// wrapping a conway.PlutusScriptFailedError that carries the messages traced
// before it; the results of the scripts that succeeded before it are returned
// with it. Evaluation stops running scripts at the first failure, but every
// level's script contexts are still built, so a context error at any level
// takes precedence over a script failure.
//
// It applies the structural checks and runs the scripts exactly as
// UtxoValidatePlutusScripts does, except that the declared units and the
// IsValid flag are ignored. Results are ordered by level, sub-transactions
// first in body order and the top-level transaction last, then by redeemer
// tag and index.
func EvaluatePlutusScripts(
	tx *DijkstraTransaction,
	ls common.LedgerState,
	pp common.ProtocolParameters,
	budget common.ExUnits,
) ([]PlutusRedeemerEvaluation, error) {
	if tx == nil {
		return nil, errors.New("nil Dijkstra transaction")
	}
	params, err := conwayPparams(pp)
	if err != nil {
		return nil, fmt.Errorf("EvaluatePlutusScripts: conway pparams: %w", err)
	}
	levels, available, err := dijkstraScriptLevels(tx, ls)
	if err != nil {
		return nil, fmt.Errorf(
			"EvaluatePlutusScripts: dijkstra script levels: %w",
			err,
		)
	}
	if err := validateDijkstraPlutusScriptLevels(
		levels,
		available,
	); err != nil {
		return nil, fmt.Errorf(
			"EvaluatePlutusScripts: validate dijkstra plutus script levels: %w",
			err,
		)
	}
	return evaluateDijkstraPlutusLevels(levels, available, ls, params, &budget)
}

// evaluateDijkstraPlutusLevels runs every level's Plutus redeemers. On a
// script failure it returns the results of the scripts that succeeded and a
// PlutusScriptLevelFailedError; on any other error it returns no results. A
// nil budget limits each script to its declared units.
func evaluateDijkstraPlutusLevels(
	levels []dijkstraScriptLevel,
	available map[common.ScriptHash]common.Script,
	ls common.LedgerState,
	pp *conway.ConwayProtocolParameters,
	budget *common.ExUnits,
) ([]PlutusRedeemerEvaluation, error) {
	var ret []PlutusRedeemerEvaluation
	// The first script failure is held back so that every later level still
	// builds its script contexts: the reference ledger translates every
	// context before running any script, so a later translation error takes
	// precedence over an earlier execution failure. Later levels get no
	// budget and their results are discarded; a cost model with zero machine
	// costs can still let such a script run, so the budget alone does not
	// keep its result out.
	var firstFailure error
	for _, level := range levels {
		held := firstFailure != nil
		levelBudget := budget
		if held {
			levelBudget = &common.ExUnits{}
		}
		used, err := evaluateDijkstraPlutusLevel(
			level,
			available,
			ls,
			pp,
			levelBudget,
		)
		if err != nil {
			if _, ok := errors.AsType[common.PlutusScriptFailedError](err); !ok {
				return nil, fmt.Errorf(
					"evaluateDijkstraPlutusLevels: evaluate dijkstra plutus level: %w",
					err,
				)
			}
			err = PlutusScriptLevelFailedError{
				SubTransactionIndex: level.subTxIndex,
				Err:                 err,
			}
		}
		if wits := level.tx.Witnesses(); !held && wits != nil &&
			wits.Redeemers() != nil {
			for key := range wits.Redeemers().Iter() {
				result, ok := used[key]
				if !ok {
					continue
				}
				ret = append(ret, PlutusRedeemerEvaluation{
					SubTransactionIndex: level.subTxIndex,
					Key:                 key,
					ExUnits:             result.ExUnits,
					Logs:                result.Logs,
				})
			}
		}
		if err != nil && firstFailure == nil {
			firstFailure = err
		}
	}
	return ret, firstFailure
}

// evaluateDijkstraPlutusLevel runs one level's Plutus redeemers: V1-V3
// redeemers other than guards through the Conway rule, top-level V1-V3
// guards with guarding redeemers omitted from TxInfo, and V4 redeemers with
// the Dijkstra V4 context. On a script failure it returns the results of the
// level's scripts that succeeded before it.
func evaluateDijkstraPlutusLevel(
	level dijkstraScriptLevel,
	available map[common.ScriptHash]common.Script,
	ls common.LedgerState,
	pp *conway.ConwayProtocolParameters,
	budget *common.ExUnits,
) (map[common.RedeemerKey]common.PlutusScriptEvaluation, error) {
	v4Keys, err := dijkstraPlutusV4RedeemerKeys(level, available)
	if err != nil {
		return nil, fmt.Errorf(
			"evaluateDijkstraPlutusLevel: dijkstra plutus v4 redeemer keys: %w",
			err,
		)
	}
	used, err := conway.EvaluatePlutusScriptsWithLogs(
		transactionWithoutRedeemers{
			Transaction: transactionWithAvailablePlutusScripts{
				Transaction: level.tx,
				available:   available,
			},
			excluded: v4Keys,
			guarding: true,
		},
		ls,
		pp,
		budget,
	)
	// A script failure is held while the guard and V4 contexts are built, so
	// a context error there takes precedence over it. The scripts that follow
	// are given no budget and their results are discarded.
	var failure error
	if err != nil {
		if _, ok := errors.AsType[common.PlutusScriptFailedError](err); !ok {
			return used, fmt.Errorf(
				"evaluateDijkstraPlutusLevel: conway evaluate plutus scripts with logs: %w",
				err,
			)
		}
		failure = err
		budget = &common.ExUnits{}
	}
	if level.subTxIndex == nil {
		guards, err := validateGuardingPlutusScripts(
			level.tx,
			ls,
			pp,
			available,
			level.resolved,
			budget,
		)
		if failure == nil {
			maps.Copy(used, guards)
		}
		if err != nil {
			if _, ok := errors.AsType[common.PlutusScriptFailedError](err); !ok {
				return used, fmt.Errorf(
					"evaluateDijkstraPlutusLevel: validate guarding plutus scripts: %w",
					err,
				)
			}
			if failure == nil {
				failure = err
			}
		}
	}
	v4, err := validateDijkstraPlutusV4Scripts(
		level,
		pp,
		available,
		v4Keys,
		budget,
		common.PQConfigOf(ls),
	)
	if failure == nil {
		maps.Copy(used, v4)
	}
	if err != nil {
		if _, ok := errors.AsType[common.PlutusScriptFailedError](err); !ok {
			return used, fmt.Errorf(
				"evaluateDijkstraPlutusLevel: validate dijkstra plutus v4 scripts: %w",
				err,
			)
		}
		if failure == nil {
			failure = err
		}
	}
	return used, failure
}
