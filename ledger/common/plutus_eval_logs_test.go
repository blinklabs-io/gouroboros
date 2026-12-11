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

package common

import (
	"context"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/builtin"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/require"
)

// traceTestScript builds a script for version that traces message and then
// returns unit, or raises error when fail is set. The failing form delays the
// error so that trace runs before it.
func traceTestScript(
	t *testing.T,
	version lang.LanguageVersion,
	message string,
	fail bool,
) []byte {
	t.Helper()
	var result syn.Term[syn.DeBruijn] = &syn.Constant{Con: &syn.Unit{}}
	if fail {
		result = &syn.Delay[syn.DeBruijn]{Term: &syn.Error{}}
	}
	var body syn.Term[syn.DeBruijn] = &syn.Apply[syn.DeBruijn]{
		Function: &syn.Apply[syn.DeBruijn]{
			Function: &syn.Force[syn.DeBruijn]{
				Term: &syn.Builtin{DefaultFunction: builtin.Trace},
			},
			Argument: &syn.Constant{Con: &syn.String{Inner: message}},
		},
		Argument: result,
	}
	if fail {
		body = &syn.Force[syn.DeBruijn]{Term: body}
	}
	argumentCount := 1
	if version == lang.LanguageVersionV1 || version == lang.LanguageVersionV2 {
		argumentCount = 3
	}
	for range argumentCount {
		body = &syn.Lambda[syn.DeBruijn]{Body: body}
	}
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: lang.LanguageVersion{1, 0, 0},
		Term:    body,
	})
	require.NoError(t, err)
	wrapper, err := cbor.Encode(flat)
	require.NoError(t, err)
	return wrapper
}

func traceTestEvalContext(
	t *testing.T,
	version lang.LanguageVersion,
) *cek.EvalContext {
	t.Helper()
	params := make([]int64, len(lang.GetParamNamesForVersion(version)))
	for i := range params {
		params[i] = 1
	}
	evalContext, err := cek.NewEvalContext(
		version,
		cek.ProtoVersion{Major: 12},
		params,
	)
	require.NoError(t, err)
	return evalContext
}

// evaluateTraceTestScript runs a traceTestScript through the version's
// EvaluateContextWithLogs.
func evaluateTraceTestScript(
	t *testing.T,
	version lang.LanguageVersion,
	evalContext *cek.EvalContext,
	message string,
	fail bool,
) ([]string, error) {
	t.Helper()
	raw := traceTestScript(t, version, message, fail)
	ctx := context.Background()
	budget := machinePoolTestBudget()
	argument := machinePoolTestScriptContext()
	var logs []string
	var err error
	switch version {
	case lang.LanguageVersionV1:
		_, logs, err = PlutusV1Script(raw).EvaluateContextWithLogs(
			ctx, argument, argument, argument, budget, evalContext,
		)
	case lang.LanguageVersionV2:
		_, logs, err = PlutusV2Script(raw).EvaluateContextWithLogs(
			ctx, argument, argument, argument, budget, evalContext,
		)
	case lang.LanguageVersionV3:
		_, logs, err = PlutusV3Script(raw).EvaluateContextWithLogs(
			ctx, argument, budget, evalContext,
		)
	case lang.LanguageVersionV4:
		_, logs, err = PlutusV4Script(raw).EvaluateContextWithLogs(
			ctx, argument, budget, evalContext,
		)
	default:
		t.Fatalf("unsupported Plutus language version %v", version)
	}
	return logs, err
}

func TestPlutusScriptEvaluationReturnsTraceLogs(t *testing.T) {
	t.Parallel()
	versions := map[string]lang.LanguageVersion{
		"V1": lang.LanguageVersionV1,
		"V2": lang.LanguageVersionV2,
		"V3": lang.LanguageVersionV3,
		"V4": lang.LanguageVersionV4,
	}
	for name, version := range versions {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			evalContext := traceTestEvalContext(t, version)

			logs, err := evaluateTraceTestScript(
				t, version, evalContext, "hello-trace", false,
			)
			require.NoError(t, err)
			require.Equal(t, []string{"hello-trace"}, logs)

			logs, err = evaluateTraceTestScript(
				t, version, evalContext, "about-to-fail", true,
			)
			require.Error(t, err)
			require.Equal(t, []string{"about-to-fail"}, logs)
		})
	}
}

// TestPlutusScriptEvaluationLogsSurviveMachineReuse checks that the logs
// returned for one evaluation are not overwritten when the pooled Machine
// that produced them runs the next script.
func TestPlutusScriptEvaluationLogsSurviveMachineReuse(t *testing.T) {
	t.Parallel()
	evalContext := traceTestEvalContext(t, lang.LanguageVersionV3)
	first, err := evaluateTraceTestScript(
		t, lang.LanguageVersionV3, evalContext, "first", false,
	)
	require.NoError(t, err)
	_, err = evaluateTraceTestScript(
		t, lang.LanguageVersionV3, evalContext, "second", false,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"first"}, first)
}

func TestPlutusScriptEvaluationWithoutTraceReturnsNoLogs(t *testing.T) {
	t.Parallel()
	evalContext := traceTestEvalContext(t, lang.LanguageVersionV3)
	_, logs, err := buildMachinePoolTestV3Script(t).EvaluateContextWithLogs(
		context.Background(),
		data.PlutusData(machinePoolTestScriptContext()),
		machinePoolTestBudget(),
		evalContext,
	)
	require.NoError(t, err)
	require.Nil(t, logs)
}
