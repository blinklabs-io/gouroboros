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
	"encoding/base64"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/data"
)

// PlutusEvaluationError is the failure of one Plutus script evaluation
// together with the inputs it ran with. It is the Err of the
// PlutusScriptFailedError the validation rules return; retrieve it with
// errors.As. Its message is that of Err. Its slices and data share memory
// with the transaction and must not be modified.
type PlutusEvaluationError struct {
	Err           error
	ProtocolMajor uint
	// Language is the ledger's language tag, the cost model key: 0 for
	// PlutusV1 through 3 for PlutusV4.
	Language uint
	Script   []byte
	// Args holds the script's arguments in application order: the datum, if
	// any, the redeemer and the script context for PlutusV1 and PlutusV2,
	// and the script context alone for later languages.
	Args []data.PlutusData
	// ExUnits is the limit the script ran under.
	ExUnits   ExUnits
	CostModel []int64
}

// NewPlutusEvaluationError attaches the inputs of a failed evaluation to err.
// datum is nil when the script takes none; datum and redeemer are ignored for
// PlutusV3 and later, whose script context carries both.
func NewPlutusEvaluationError(
	err error,
	protocolMajor uint,
	language uint,
	script []byte,
	datum data.PlutusData,
	redeemer data.PlutusData,
	scriptContext data.PlutusData,
	exUnits ExUnits,
	costModel []int64,
) *PlutusEvaluationError {
	args := []data.PlutusData{scriptContext}
	if language < 2 {
		args = []data.PlutusData{redeemer, scriptContext}
		if datum != nil {
			args = []data.PlutusData{datum, redeemer, scriptContext}
		}
	}
	return &PlutusEvaluationError{
		Err:           err,
		ProtocolMajor: protocolMajor,
		Language:      language,
		Script:        script,
		Args:          args,
		ExUnits:       exUnits,
		CostModel:     costModel,
	}
}

func (e *PlutusEvaluationError) Error() string {
	return e.Err.Error()
}

func (e *PlutusEvaluationError) Unwrap() error {
	return e.Err
}

// PlutusFailureReconstruction returns the base64-encoded CBOR form of
// cardano-ledger's PlutusWithContext, which a PlutusFailure carries so the
// evaluation can be replayed:
// [protocolMajor, [language, script], args, [mem, steps], costModel].
// args is a list for PlutusV1 and PlutusV2 and the bare script context for
// later languages.
func (e *PlutusEvaluationError) PlutusFailureReconstruction() ([]byte, error) {
	args := make([]any, len(e.Args))
	for i, arg := range e.Args {
		args[i] = data.NormalizeShared(arg)
	}
	var encodedArgs any = args
	if e.Language >= 2 {
		if len(args) != 1 {
			return nil, fmt.Errorf(
				"plutus failure reconstruction: %d arguments, want 1",
				len(args),
			)
		}
		encodedArgs = args[0]
	}
	wire, err := cbor.Encode([]any{
		e.ProtocolMajor,
		[]any{e.Language, e.Script},
		encodedArgs,
		[]any{e.ExUnits.Memory, e.ExUnits.Steps},
		// A nil slice would encode as null rather than an empty list.
		append([]int64{}, e.CostModel...),
	})
	if err != nil {
		return nil, fmt.Errorf("plutus failure reconstruction: %w", err)
	}
	return base64.StdEncoding.AppendEncode(nil, wire), nil
}
