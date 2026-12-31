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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/internal/testdata/cip0206"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/stretchr/testify/require"
)

func cip0206PParams() *conway.ConwayProtocolParameters {
	return &conway.ConwayProtocolParameters{
		ProtocolVersion: common.ProtocolParametersProtocolVersion{Major: 11},
		CostModels: map[uint][]int64{
			2: testdata.Epoch653PlutusV3CostModel,
		},
	}
}

// TestCIP0206PrototypeBuiltinsNetworkSwitch evaluates the same script bytes
// under each setting in turn, so it also shows that no cached result of one
// setting is served to another: the settings without the switch come both
// before and after the one with it.
func TestCIP0206PrototypeBuiltinsNetworkSwitch(t *testing.T) {
	t.Parallel()
	wrapped, err := cip0206.MlDsaScript(nil)
	require.NoError(t, err)
	tx := traceMintTx(common.PlutusV3Script(wrapped))
	pp := cip0206PParams()
	budget := common.ExUnits{
		Memory: cek.DefaultExBudget.Mem,
		Steps:  cek.DefaultExBudget.Cpu,
	}
	optedIn := &pqcrypto.Config{Enabled: true, PlutusBuiltins: true}
	for _, tc := range []struct {
		name     string
		cfg      *pqcrypto.Config
		accepted bool
	}{
		{"classical network", nil, false},
		{"post-quantum without the switch", &pqcrypto.Config{Enabled: true}, false},
		{"switch without post-quantum", &pqcrypto.Config{PlutusBuiltins: true}, false},
		{"post-quantum with the switch", optedIn, true},
		{"without the switch again", &pqcrypto.Config{Enabled: true}, false},
		{"classical network again", nil, false},
		{"with the switch again", optedIn, true},
	} {
		ls := common.WithPQConfig(
			mockledger.NewLedgerStateBuilder().Build(), tc.cfg,
		)
		wellFormed := conway.UtxoValidateMalformedReferenceScripts(
			tx, 0, ls, pp,
		)
		_, evaluated := conway.EvaluatePlutusScripts(tx, ls, pp, &budget)
		if tc.accepted {
			require.NoError(t, wellFormed, tc.name)
			require.NoError(t, evaluated, tc.name)
			continue
		}
		var malformed common.MalformedScriptWitnessesError
		require.ErrorAs(t, wellFormed, &malformed, tc.name)
		require.Error(t, evaluated, tc.name)
	}
}

func TestCIP0206PrototypeBuiltinRejectsUnsignedMessage(t *testing.T) {
	t.Parallel()
	wrapped, err := cip0206.MlDsaScript([]byte("not the message"))
	require.NoError(t, err)
	ls := common.WithPQConfig(
		mockledger.NewLedgerStateBuilder().Build(),
		&pqcrypto.Config{Enabled: true, PlutusBuiltins: true},
	)
	budget := common.ExUnits{
		Memory: cek.DefaultExBudget.Mem,
		Steps:  cek.DefaultExBudget.Cpu,
	}
	_, err = conway.EvaluatePlutusScripts(
		traceMintTx(common.PlutusV3Script(wrapped)),
		ls,
		cip0206PParams(),
		&budget,
	)
	var scriptErr conway.PlutusScriptFailedError
	require.ErrorAs(t, err, &scriptErr)
}

// TestCIP0206PrototypeBuiltinsAuxiliaryData covers the well-formedness check
// of scripts carried in auxiliary data.
func TestCIP0206PrototypeBuiltinsAuxiliaryData(t *testing.T) {
	t.Parallel()
	wrapped, err := cip0206.MlDsaScript([]byte("auxiliary data"))
	require.NoError(t, err)
	// Auxiliary data key 4 holds PlutusV3 scripts.
	auxCbor, err := cbor.Encode(
		cbor.Tag{Number: 259, Content: map[uint][][]byte{4: {wrapped}}},
	)
	require.NoError(t, err)
	auxHash := common.Blake2b256Hash(auxCbor)
	txCbor, err := cbor.Encode([]any{
		map[uint]any{0: []any{}, 1: []any{}, 2: 0, 7: auxHash},
		map[uint]any{},
		true,
		cbor.RawMessage(auxCbor),
	})
	require.NoError(t, err)
	var tx conway.ConwayTransaction
	_, err = cbor.Decode(txCbor, &tx)
	require.NoError(t, err)
	base := mockledger.NewLedgerStateBuilder().Build()
	require.Error(t, conway.UtxoValidateMetadata(
		&tx, 0,
		common.WithPQConfig(base, &pqcrypto.Config{Enabled: true}),
		cip0206PParams(),
	))
	require.NoError(t, conway.UtxoValidateMetadata(
		&tx, 0,
		common.WithPQConfig(
			base,
			&pqcrypto.Config{Enabled: true, PlutusBuiltins: true},
		),
		cip0206PParams(),
	))
}
