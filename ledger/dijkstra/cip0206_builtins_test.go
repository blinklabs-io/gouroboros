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

	"github.com/blinklabs-io/gouroboros/internal/testdata/cip0206"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/stretchr/testify/require"
)

// TestCIP0206PrototypeBuiltinsDijkstraPaths covers each place Dijkstra builds
// an evaluation context that runs these scripts: V3 through the Conway rule,
// V4 scripts and sub-transaction levels. (A V1-V3 script context cannot hold a
// script-hash guard, so guards only run V4 scripts.)
func TestCIP0206PrototypeBuiltinsDijkstraPaths(t *testing.T) {
	t.Parallel()
	type build = func(
		*testing.T,
		common.Script,
	) (*DijkstraTransaction, common.LedgerState)
	topLevel := func(
		tx func(*testing.T, common.Script) *DijkstraTransaction,
	) build {
		return func(
			t *testing.T,
			s common.Script,
		) (*DijkstraTransaction, common.LedgerState) {
			return tx(t, s), mockledger.NewLedgerStateBuilder().Build()
		}
	}
	for _, tc := range []struct {
		name    string
		version [3]uint32
		build   build
	}{
		{"V3 mint", lang.LanguageVersionV3, topLevel(evaluateTestMintTx)},
		{"V4 guard", lang.LanguageVersionV4, topLevel(evaluateTestTopLevelGuardTx)},
		{"V4 mint", lang.LanguageVersionV4, topLevel(evaluateTestMintTx)},
		{"sub-transaction V4 mint", lang.LanguageVersionV4, evaluateTestSubTxMintTx},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wrapped, err := cip0206.MlDsaScript(nil)
			require.NoError(t, err)
			var script common.Script = common.PlutusV3Script(wrapped)
			if tc.version == lang.LanguageVersionV4 {
				script = common.PlutusV4Script(wrapped)
			}
			tx, ls := tc.build(t, script)
			pp := dijkstraGuardTestPParams()
			budget := common.ExUnits{
				Memory: cek.DefaultExBudget.Mem,
				Steps:  cek.DefaultExBudget.Cpu,
			}

			optedOut := common.WithPQConfig(ls, &pqcrypto.Config{Enabled: true})
			_, err = EvaluatePlutusScripts(tx, optedOut, pp, budget)
			require.Error(t, err)

			optedIn := common.WithPQConfig(
				ls,
				&pqcrypto.Config{Enabled: true, PlutusBuiltins: true},
			)
			require.NoError(t, UtxoValidateMalformedReferenceScripts(
				tx, 0, optedIn, pp,
			))
			results, err := EvaluatePlutusScripts(
				tx, optedIn, pp, budget,
			)
			require.NoError(t, err)
			require.Len(t, results, 1)
		})
	}
}
