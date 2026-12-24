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
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/btcsuite/btcd/btcutil/bech32"
)

const (
	ScriptRefTypeNativeScript = 0
	ScriptRefTypePlutusV1     = 1
	ScriptRefTypePlutusV2     = 2
	ScriptRefTypePlutusV3     = 3
	ScriptRefTypePlutusV4     = 4
)

type ScriptHash = Blake2b224

type Script interface {
	isScript()
	Hash() ScriptHash
	RawScriptBytes() []byte
}

func NewScriptHashFromBech32(scriptHash string) (ScriptHash, error) {
	var s ScriptHash
	_, data, err := bech32.DecodeNoLimit(scriptHash)
	if err != nil {
		return s, fmt.Errorf(
			"NewScriptHashFromBech32: bech32 decode no limit: %w",
			err,
		)
	}
	decoded, err := bech32.ConvertBits(data, 5, 8, false)
	if err != nil {
		return s, fmt.Errorf(
			"NewScriptHashFromBech32: bech32 convert bits: %w",
			err,
		)
	}
	if len(decoded) != 28 {
		return s, fmt.Errorf("invalid script hash length: %d", len(decoded))
	}
	s = ScriptHash(decoded)
	return s, nil
}

// ScriptHashToBech32 encodes a ScriptHash as a CIP-0005 bech32 string with "script" prefix.
func ScriptHashToBech32(s ScriptHash) string {
	return s.Bech32("script")
}

type ScriptRef struct {
	Type   uint
	Script Script
}

func decodePlutusScript(script []byte, rejectTrailing bool) ([]byte, error) {
	if len(script) > 0 && script[0]>>5 == 2 {
		additional := script[0] & 0x1f
		var size uint64
		header := 0
		switch {
		case additional < 24:
			size, header = uint64(additional), 1
		case additional == 24 && len(script) >= 2:
			size, header = uint64(script[1]), 2
		case additional == 25 && len(script) >= 3:
			size, header = uint64(binary.BigEndian.Uint16(script[1:])), 3
		case additional == 26 && len(script) >= 5:
			size, header = uint64(binary.BigEndian.Uint32(script[1:])), 5
		case additional == 27 && len(script) >= 9:
			size, header = binary.BigEndian.Uint64(script[1:]), 9
		}
		if header > 0 && size <= uint64(len(script)) &&
			int(size) <= len(script)-header {
			end := header + int(size)
			if rejectTrailing && end != len(script) {
				return nil, fmt.Errorf(
					"trailing bytes after CBOR script wrapper: %d",
					len(script)-end,
				)
			}
			return script[header:end], nil
		}
	}
	var innerScript []byte
	bytesRead, err := cbor.Decode(script, &innerScript)
	if err != nil {
		return nil, fmt.Errorf("decodePlutusScript: cbor decode: %w", err)
	}
	if rejectTrailing && bytesRead != len(script) {
		return nil, fmt.Errorf(
			"trailing bytes after CBOR script wrapper: %d",
			len(script)-bytesRead,
		)
	}
	return innerScript, nil
}

// decodePreparedPlutusProgram returns the cached program for innerScript,
// decoded, validated and prepared by cek.PrepareProgram, so
// cek.RunPreparedScriptContext can skip plutigo's per-run structure walk.
// Cached programs are shared across callers and goroutines.
func decodePreparedPlutusProgram(
	innerScript []byte,
	ledgerLanguage lang.LanguageVersion,
	evalContext *cek.EvalContext,
) (*cek.PreparedProgram, error) {
	if evalContext == nil {
		return nil, errors.New("evaluation context is required")
	}
	return defaultProgramCache.decodePrepared(
		innerScript,
		ledgerLanguage,
		evalContext.ProtoMajor,
		func() (*cek.PreparedProgram, error) {
			return preparePlutusProgramUncached(
				innerScript,
				ledgerLanguage,
				evalContext,
			)
		},
	)
}

func preparePlutusProgramUncached(
	innerScript []byte,
	ledgerLanguage lang.LanguageVersion,
	evalContext *cek.EvalContext,
) (*cek.PreparedProgram, error) {
	if evalContext == nil {
		return nil, errors.New("evaluation context is required")
	}
	programContext := syn.ProgramContext{
		LedgerLanguage: ledgerLanguage,
		ProtocolMajor:  evalContext.ProtoMajor,
	}
	prepared, err := cek.PrepareProgram(innerScript, programContext)
	if err != nil {
		return nil, fmt.Errorf(
			"preparePlutusProgramUncached: cek prepare program: %w",
			err,
		)
	}
	// The UPLC term-version-vs-ledger-language legality gate (the "van
	// Rossem" gate: UPLC 1.1.0 requires protocol major >= 11 for
	// PlutusV1/PlutusV2) is a phase-2, execution-time check in real
	// cardano-ledger (mkTermToEvaluate), not a decode-time well-formedness
	// check. This is only reached immediately before a program is actually
	// run through the CEK machine, so this is the correct place to enforce
	// it -- unlike the shared decode/well-formedness path used for a
	// transaction's own stored-but-unexecuted reference scripts, which must
	// never apply this gate. See syn.ValidateTermVersionForExecution.
	if err := syn.ValidateTermVersionForExecution(
		prepared.Version(),
		programContext,
	); err != nil {
		return nil, fmt.Errorf(
			"preparePlutusProgramUncached: syn validate term version for execution: %w",
			err,
		)
	}
	return prepared, nil
}

func (s *ScriptRef) UnmarshalCBOR(data []byte) error {
	// Unwrap outer CBOR tag
	var tmpTag cbor.Tag
	if _, err := cbor.Decode(data, &tmpTag); err != nil {
		return fmt.Errorf("ScriptRef.UnmarshalCBOR: decode cbor.Tag: %w", err)
	}
	if tmpTag.Number != cbor.CborTagCbor {
		return fmt.Errorf("unexpected script reference tag %d", tmpTag.Number)
	}
	innerCbor, ok := tmpTag.Content.([]byte)
	if !ok {
		return errors.New("unexpected tag type")
	}
	tagHeaderLength, err := cborTagHeaderLength(data)
	if err != nil {
		return fmt.Errorf(
			"ScriptRef.UnmarshalCBOR: cbor tag header length: %w",
			err,
		)
	}
	if err := validateDefiniteByteString(
		data[tagHeaderLength:],
		"script reference CBOR",
	); err != nil {
		return fmt.Errorf(
			"ScriptRef.UnmarshalCBOR: validate definite byte string: %w",
			err,
		)
	}
	// Determine script type
	if err := ValidateCBORArrayLength(innerCbor, 2, "script reference"); err != nil {
		return fmt.Errorf(
			"ScriptRef.UnmarshalCBOR: validate cbor array length: %w",
			err,
		)
	}
	var rawScript struct {
		cbor.StructAsArray
		Type uint
		Raw  cbor.RawMessage
	}
	if _, err := cbor.Decode(innerCbor, &rawScript); err != nil {
		return fmt.Errorf("ScriptRef.UnmarshalCBOR: cbor decode: %w", err)
	}
	var script Script
	switch rawScript.Type {
	case ScriptRefTypeNativeScript:
		tmpScript := &NativeScript{}
		if _, err := cbor.Decode(rawScript.Raw, tmpScript); err != nil {
			return fmt.Errorf(
				"ScriptRef.UnmarshalCBOR: decode NativeScript: %w",
				err,
			)
		}
		script = *tmpScript
	case ScriptRefTypePlutusV1:
		tmpScript := &PlutusV1Script{}
		if _, err := cbor.Decode(rawScript.Raw, tmpScript); err != nil {
			return fmt.Errorf(
				"ScriptRef.UnmarshalCBOR: decode PlutusV1Script: %w",
				err,
			)
		}
		script = *tmpScript
	case ScriptRefTypePlutusV2:
		tmpScript := &PlutusV2Script{}
		if _, err := cbor.Decode(rawScript.Raw, tmpScript); err != nil {
			return fmt.Errorf(
				"ScriptRef.UnmarshalCBOR: decode PlutusV2Script: %w",
				err,
			)
		}
		script = *tmpScript
	case ScriptRefTypePlutusV3:
		tmpScript := &PlutusV3Script{}
		if _, err := cbor.Decode(rawScript.Raw, tmpScript); err != nil {
			return fmt.Errorf(
				"ScriptRef.UnmarshalCBOR: decode PlutusV3Script: %w",
				err,
			)
		}
		script = *tmpScript
	case ScriptRefTypePlutusV4:
		tmpScript := &PlutusV4Script{}
		if _, err := cbor.Decode(rawScript.Raw, tmpScript); err != nil {
			return fmt.Errorf(
				"ScriptRef.UnmarshalCBOR: decode PlutusV4Script: %w",
				err,
			)
		}
		script = *tmpScript
	default:
		return fmt.Errorf("unknown script type %d", rawScript.Type)
	}
	s.Type = rawScript.Type
	s.Script = script
	return nil
}

func (s *ScriptRef) MarshalCBOR() ([]byte, error) {
	tmpData := []any{
		s.Type,
		s.Script,
	}
	tmpDataCbor, err := cbor.Encode(tmpData)
	if err != nil {
		return nil, fmt.Errorf(
			"ScriptRef.MarshalCBOR: encode CBOR array: %w",
			err,
		)
	}
	tmpTag := cbor.Tag{
		Number:  24,
		Content: tmpDataCbor,
	}
	return cbor.Encode(tmpTag)
}

type PlutusV1Script []byte

func exBudgetFromUnits(units ExUnits) cek.ExBudget {
	return cek.ExBudget{Cpu: units.Steps, Mem: units.Memory}
}

func (PlutusV1Script) isScript() {}

func (s PlutusV1Script) Hash() ScriptHash {
	return scriptHash(ScriptRefTypePlutusV1, s)
}

func (s PlutusV1Script) RawScriptBytes() []byte {
	return []byte(s)
}

// Evaluate executes a PlutusV1 script with datum, redeemer, and script context.
// V1 scripts take 3 arguments applied in order: datum, redeemer, context.
// Data arguments must be finite, valid Plutus data sourced from the ledger.
// The provided execution budget is enforced exactly, including zero.
func (s PlutusV1Script) Evaluate(
	datum data.PlutusData,
	redeemer data.PlutusData,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	return s.EvaluateContext(
		context.Background(),
		datum,
		redeemer,
		scriptContext,
		budget,
		evalContext,
	)
}

// EvaluateContext executes a PlutusV1 script and stops when ctx is canceled.
// Its data arguments must be finite, valid Plutus data sourced from the ledger.
func (s PlutusV1Script) EvaluateContext(
	ctx context.Context,
	datum data.PlutusData,
	redeemer data.PlutusData,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	usedExUnits, _, err := s.EvaluateContextWithLogs(
		ctx,
		datum,
		redeemer,
		scriptContext,
		budget,
		evalContext,
	)
	if err != nil {
		err = fmt.Errorf(
			"PlutusV1Script.EvaluateContext: evaluate context with logs: %w",
			err,
		)
	}
	return usedExUnits, err
}

// EvaluateContextWithLogs is EvaluateContext that also returns the messages
// the script emitted with the trace builtin, in emission order. The messages
// are returned whether or not the script succeeds, and are nil when it traced
// nothing.
func (s PlutusV1Script) EvaluateContextWithLogs(
	ctx context.Context,
	datum data.PlutusData,
	redeemer data.PlutusData,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, []string, error) {
	if err := ctx.Err(); err != nil {
		return ExUnits{}, nil, err
	}
	// Normalize the script-visible arguments rather than trusting every
	// caller to do it. Decode preserves each container's definite/indefinite
	// length choice so a decoded value re-encodes to its original bytes, but
	// cardano-ledger rebuilds these values instead, which is equivalent to the
	// package default encoding. A datum or redeemer applied straight from the
	// wire can therefore serialise to different bytes than the reference
	// implementation's for the same semantic value, and a script that hashes or
	// compares SerialiseData output diverges from the rest of the network.
	// V3 takes no datum or redeemer argument -- its redeemer travels inside the
	// script context, which NewScriptContextV3 normalizes.
	datum = data.NormalizeShared(datum)
	redeemer = data.NormalizeShared(redeemer)
	var usedExUnits ExUnits
	var err error
	var program *cek.PreparedProgram
	machineBudget := exBudgetFromUnits(budget)
	// Decode raw script as bytestring to get actual script bytes
	innerScript, err := decodePlutusScript([]byte(s), false)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode cbor: %w", err)
	}
	// Decode program
	program, err = decodePreparedPlutusProgram(
		innerScript,
		lang.LanguageVersionV1,
		evalContext,
	)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode script: %w", err)
	}
	// Apply ledger data as trusted arguments so it does not count against the
	// structural limit on the UPLC program itself.
	trustedArguments := make([]data.PlutusData, 0, 3)
	if datum != nil {
		trustedArguments = append(trustedArguments, datum)
	}
	trustedArguments = append(trustedArguments, redeemer, scriptContext)
	consumedBudget, logs, _, runErr := runPooledPreparedContext(
		ctx,
		cek.LanguageVersionV1,
		evalContext,
		machineBudget,
		program,
		trustedArguments...,
	)
	usedExUnits.Memory = consumedBudget.Mem
	usedExUnits.Steps = consumedBudget.Cpu
	if runErr != nil {
		return usedExUnits, logs, fmt.Errorf("execute script: %w", runErr)
	}
	return usedExUnits, logs, nil
}

type PlutusV2Script []byte

func (PlutusV2Script) isScript() {}

func (s PlutusV2Script) Hash() ScriptHash {
	return scriptHash(ScriptRefTypePlutusV2, s)
}

func (s PlutusV2Script) RawScriptBytes() []byte {
	return []byte(s)
}

// Evaluate executes a PlutusV2 script with datum, redeemer, and script context.
// V2 scripts take 3 arguments applied in order: datum, redeemer, context.
// Data arguments must be finite, valid Plutus data sourced from the ledger.
// The provided execution budget is enforced exactly, including zero.
func (s PlutusV2Script) Evaluate(
	datum data.PlutusData,
	redeemer data.PlutusData,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	return s.EvaluateContext(
		context.Background(),
		datum,
		redeemer,
		scriptContext,
		budget,
		evalContext,
	)
}

// EvaluateContext executes a PlutusV2 script and stops when ctx is canceled.
// Its data arguments must be finite, valid Plutus data sourced from the ledger.
func (s PlutusV2Script) EvaluateContext(
	ctx context.Context,
	datum data.PlutusData,
	redeemer data.PlutusData,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	usedExUnits, _, err := s.EvaluateContextWithLogs(
		ctx,
		datum,
		redeemer,
		scriptContext,
		budget,
		evalContext,
	)
	if err != nil {
		err = fmt.Errorf(
			"PlutusV2Script.EvaluateContext: evaluate context with logs: %w",
			err,
		)
	}
	return usedExUnits, err
}

// EvaluateContextWithLogs is EvaluateContext that also returns the messages
// the script emitted with the trace builtin, in emission order. The messages
// are returned whether or not the script succeeds, and are nil when it traced
// nothing.
func (s PlutusV2Script) EvaluateContextWithLogs(
	ctx context.Context,
	datum data.PlutusData,
	redeemer data.PlutusData,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, []string, error) {
	if err := ctx.Err(); err != nil {
		return ExUnits{}, nil, err
	}
	// Normalize the script-visible arguments rather than trusting every
	// caller to do it. Decode preserves each container's definite/indefinite
	// length choice so a decoded value re-encodes to its original bytes, but
	// cardano-ledger rebuilds these values instead, which is equivalent to the
	// package default encoding. A datum or redeemer applied straight from the
	// wire can therefore serialise to different bytes than the reference
	// implementation's for the same semantic value, and a script that hashes or
	// compares SerialiseData output diverges from the rest of the network.
	// V3 takes no datum or redeemer argument -- its redeemer travels inside the
	// script context, which NewScriptContextV3 normalizes.
	datum = data.NormalizeShared(datum)
	redeemer = data.NormalizeShared(redeemer)
	var usedExUnits ExUnits
	var err error
	var program *cek.PreparedProgram
	machineBudget := exBudgetFromUnits(budget)
	// Decode raw script as bytestring to get actual script bytes
	innerScript, err := decodePlutusScript([]byte(s), false)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode cbor: %w", err)
	}
	// Decode program
	program, err = decodePreparedPlutusProgram(
		innerScript,
		lang.LanguageVersionV2,
		evalContext,
	)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode script: %w", err)
	}
	// Apply ledger data as trusted arguments so it does not count against the
	// structural limit on the UPLC program itself.
	trustedArguments := make([]data.PlutusData, 0, 3)
	if datum != nil {
		trustedArguments = append(trustedArguments, datum)
	}
	trustedArguments = append(trustedArguments, redeemer, scriptContext)
	consumedBudget, logs, _, runErr := runPooledPreparedContext(
		ctx,
		cek.LanguageVersionV2,
		evalContext,
		machineBudget,
		program,
		trustedArguments...,
	)
	usedExUnits.Memory = consumedBudget.Mem
	usedExUnits.Steps = consumedBudget.Cpu
	if runErr != nil {
		return usedExUnits, logs, fmt.Errorf("execute script: %w", runErr)
	}
	return usedExUnits, logs, nil
}

type PlutusV3Script []byte

func (PlutusV3Script) isScript() {}

func (s PlutusV3Script) Hash() ScriptHash {
	return scriptHash(ScriptRefTypePlutusV3, s)
}

func (s PlutusV3Script) RawScriptBytes() []byte {
	return []byte(s)
}

// Evaluate executes a PlutusV3 script with its script context. The context
// must be finite, valid Plutus data sourced from the ledger.
// The provided execution budget is enforced exactly, including zero.
func (s PlutusV3Script) Evaluate(
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	return s.EvaluateContext(
		context.Background(),
		scriptContext,
		budget,
		evalContext,
	)
}

// EvaluateContext executes a PlutusV3 script and stops when ctx is canceled.
// The context must be finite, valid Plutus data sourced from the ledger.
func (s PlutusV3Script) EvaluateContext(
	ctx context.Context,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	usedExUnits, _, err := s.EvaluateContextWithLogs(
		ctx,
		scriptContext,
		budget,
		evalContext,
	)
	if err != nil {
		err = fmt.Errorf(
			"PlutusV3Script.EvaluateContext: evaluate context with logs: %w",
			err,
		)
	}
	return usedExUnits, err
}

// EvaluateContextWithLogs is EvaluateContext that also returns the messages
// the script emitted with the trace builtin, in emission order. The messages
// are returned whether or not the script succeeds, and are nil when it traced
// nothing.
func (s PlutusV3Script) EvaluateContextWithLogs(
	ctx context.Context,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, []string, error) {
	if err := ctx.Err(); err != nil {
		return ExUnits{}, nil, err
	}
	var usedExUnits ExUnits
	var err error
	var program *cek.PreparedProgram
	machineBudget := exBudgetFromUnits(budget)
	// Decode raw script as bytestring to get actual script bytes
	innerScript, err := decodePlutusScript([]byte(s), true)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode cbor: %w", err)
	}
	// Decode program
	program, err = decodePreparedPlutusProgram(
		innerScript,
		lang.LanguageVersionV3,
		evalContext,
	)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode script: %w", err)
	}
	// Execute the program with its ledger context as a trusted argument so it
	// does not count against the structural limit on the UPLC program itself.
	consumedBudget, logs, isUnit, runErr := runPooledPreparedContext(
		ctx,
		cek.LanguageVersionV3,
		evalContext,
		machineBudget,
		program,
		scriptContext,
	)
	if runErr == nil && !isUnit {
		runErr = PlutusScriptResultNotUnitError{}
	}
	usedExUnits.Memory = consumedBudget.Mem
	usedExUnits.Steps = consumedBudget.Cpu
	if runErr != nil {
		return usedExUnits, logs, fmt.Errorf("execute script: %w", runErr)
	}
	return usedExUnits, logs, nil
}

type PlutusV4Script []byte

func (PlutusV4Script) isScript() {}

func (s PlutusV4Script) Hash() ScriptHash {
	return scriptHash(ScriptRefTypePlutusV4, s)
}

func (s PlutusV4Script) RawScriptBytes() []byte {
	return []byte(s)
}

// Evaluate executes a PlutusV4 script with its script context. The context
// must be finite, valid Plutus data sourced from the ledger.
// The provided execution budget is enforced exactly, including zero.
func (s PlutusV4Script) Evaluate(
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	return s.EvaluateContext(
		context.Background(),
		scriptContext,
		budget,
		evalContext,
	)
}

// EvaluateContext executes a PlutusV4 script and stops when ctx is canceled.
// The context must be finite, valid Plutus data sourced from the ledger.
func (s PlutusV4Script) EvaluateContext(
	ctx context.Context,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, error) {
	usedExUnits, _, err := s.EvaluateContextWithLogs(
		ctx,
		scriptContext,
		budget,
		evalContext,
	)
	if err != nil {
		err = fmt.Errorf(
			"PlutusV4Script.EvaluateContext: evaluate context with logs: %w",
			err,
		)
	}
	return usedExUnits, err
}

// EvaluateContextWithLogs is EvaluateContext that also returns the messages
// the script emitted with the trace builtin, in emission order. The messages
// are returned whether or not the script succeeds, and are nil when it traced
// nothing.
func (s PlutusV4Script) EvaluateContextWithLogs(
	ctx context.Context,
	scriptContext data.PlutusData,
	budget ExUnits,
	evalContext *cek.EvalContext,
) (ExUnits, []string, error) {
	if err := ctx.Err(); err != nil {
		return ExUnits{}, nil, err
	}
	var usedExUnits ExUnits
	var err error
	var program *cek.PreparedProgram
	machineBudget := exBudgetFromUnits(budget)
	innerScript, err := decodePlutusScript([]byte(s), true)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode cbor: %w", err)
	}
	program, err = decodePreparedPlutusProgram(
		innerScript,
		lang.LanguageVersionV4,
		evalContext,
	)
	if err != nil {
		return usedExUnits, nil, fmt.Errorf("decode script: %w", err)
	}
	consumedBudget, logs, isUnit, runErr := runPooledPreparedContext(
		ctx,
		cek.LanguageVersionV4,
		evalContext,
		machineBudget,
		program,
		scriptContext,
	)
	if runErr == nil && !isUnit {
		runErr = PlutusScriptResultNotUnitError{}
	}
	usedExUnits.Memory = consumedBudget.Mem
	usedExUnits.Steps = consumedBudget.Cpu
	if runErr != nil {
		return usedExUnits, logs, fmt.Errorf("execute script: %w", runErr)
	}
	return usedExUnits, logs, nil
}

// PlutusScriptEvaluation is the result of one successful Plutus script run.
type PlutusScriptEvaluation struct {
	ExUnits ExUnits
	// Logs holds the messages the script emitted with the trace builtin, in
	// emission order, or nil if it traced nothing.
	Logs []string
}

func PlutusScriptVersion(script Script) (uint, bool) {
	switch script.(type) {
	case PlutusV1Script, *PlutusV1Script:
		return 0, true
	case PlutusV2Script, *PlutusV2Script:
		return 1, true
	case PlutusV3Script, *PlutusV3Script:
		return 2, true
	case PlutusV4Script, *PlutusV4Script:
		return 3, true
	default:
		return 0, false
	}
}

func plutusScriptLanguage(
	script Script,
) (lang.LanguageVersion, bool, bool, error) {
	switch s := script.(type) {
	case PlutusV1Script:
		return lang.LanguageVersionV1, false, true, nil
	case *PlutusV1Script:
		if s == nil {
			return lang.LanguageVersion{}, false, true,
				errors.New("plutus V1 script is nil")
		}
		return lang.LanguageVersionV1, false, true, nil
	case PlutusV2Script:
		return lang.LanguageVersionV2, false, true, nil
	case *PlutusV2Script:
		if s == nil {
			return lang.LanguageVersion{}, false, true,
				errors.New("plutus V2 script is nil")
		}
		return lang.LanguageVersionV2, false, true, nil
	case PlutusV3Script:
		return lang.LanguageVersionV3, true, true, nil
	case *PlutusV3Script:
		if s == nil {
			return lang.LanguageVersion{}, false, true,
				errors.New("plutus V3 script is nil")
		}
		return lang.LanguageVersionV3, true, true, nil
	case PlutusV4Script:
		return lang.LanguageVersionV4, true, true, nil
	case *PlutusV4Script:
		if s == nil {
			return lang.LanguageVersion{}, false, true,
				errors.New("plutus V4 script is nil")
		}
		return lang.LanguageVersionV4, true, true, nil
	default:
		return lang.LanguageVersion{}, false, false, nil
	}
}

func validatePlutusScriptWellFormed(
	script Script,
	protocolMajor uint,
) (ScriptHash, error) {
	ledgerLanguage, rejectTrailing, ok, err := plutusScriptLanguage(script)
	if err != nil {
		return ScriptHash{}, fmt.Errorf(
			"validatePlutusScriptWellFormed: plutus script language: %w",
			err,
		)
	}
	if !ok {
		return ScriptHash{}, nil
	}
	scriptHash := script.Hash()
	key := wellFormedScriptKey{
		hash:           scriptHash,
		language:       ledgerLanguage,
		rejectTrailing: rejectTrailing,
		protocolMajor:  protocolMajor,
	}
	if wellFormedScriptKnown(key) {
		return scriptHash, nil
	}
	innerScript, err := decodePlutusScript(
		script.RawScriptBytes(),
		rejectTrailing,
	)
	if err != nil {
		return scriptHash, fmt.Errorf("decode CBOR script wrapper: %w", err)
	}
	_, err = syn.DecodeDeBruijnWithContext(innerScript, syn.ProgramContext{
		LedgerLanguage: ledgerLanguage,
		ProtocolMajor:  protocolMajor,
	})
	if err != nil {
		return scriptHash, fmt.Errorf("decode Plutus program: %w", err)
	}
	rememberWellFormedScript(key)
	return scriptHash, nil
}

// wellFormedScriptsMax bounds wellFormedScripts. A full set is emptied rather
// than evicted from.
const wellFormedScriptsMax = 16384

// wellFormedScriptKey identifies a well-formedness check by everything its
// outcome depends on. The script hash covers the language tag and the exact
// script bytes, so equal hashes mean the same script.
type wellFormedScriptKey struct {
	hash           ScriptHash
	language       lang.LanguageVersion
	rejectTrailing bool
	protocolMajor  uint
}

// wellFormedScripts records scripts that passed the well-formedness check.
// Every validation decodes each witness and output reference script in full to
// check it, and the same scripts recur in transaction after transaction, and
// again each time block forging revalidates a mempool transaction. Failures
// are never recorded.
var wellFormedScripts = struct {
	// RWMutex guards keys, both the map and its replacement.
	sync.RWMutex
	keys map[wellFormedScriptKey]struct{}
}{keys: make(map[wellFormedScriptKey]struct{})}

func wellFormedScriptKnown(key wellFormedScriptKey) bool {
	wellFormedScripts.RLock()
	_, ok := wellFormedScripts.keys[key]
	wellFormedScripts.RUnlock()
	return ok
}

func rememberWellFormedScript(key wellFormedScriptKey) {
	wellFormedScripts.Lock()
	if len(wellFormedScripts.keys) >= wellFormedScriptsMax {
		wellFormedScripts.keys = make(map[wellFormedScriptKey]struct{})
	}
	wellFormedScripts.keys[key] = struct{}{}
	wellFormedScripts.Unlock()
}

func plutusWitnessScripts(witnesses TransactionWitnessSet) []Script {
	if witnesses == nil {
		return nil
	}
	ret := make([]Script, 0)
	for _, script := range witnesses.PlutusV1Scripts() {
		ret = append(ret, script)
	}
	for _, script := range witnesses.PlutusV2Scripts() {
		ret = append(ret, script)
	}
	for _, script := range witnesses.PlutusV3Scripts() {
		ret = append(ret, script)
	}
	for _, script := range PlutusV4ScriptsFromWitnessSet(witnesses) {
		ret = append(ret, script)
	}
	return ret
}

// ValidateAuxiliaryDataPlutusScriptsWellFormed validates every Plutus script
// carried in transaction auxiliary data using the active protocol version.
// These scripts are checked even when they are not needed or executed.
func ValidateAuxiliaryDataPlutusScriptsWellFormed(
	auxiliaryData AuxiliaryData,
	protocolMajor uint,
) error {
	if auxiliaryData == nil {
		return nil
	}
	v1, err := auxiliaryData.PlutusV1Scripts()
	if err != nil {
		return fmt.Errorf("read auxiliary-data Plutus V1 scripts: %w", err)
	}
	if err := validateAuxiliaryPlutusScripts(plutusScripts(v1), 1, protocolMajor); err != nil {
		return fmt.Errorf(
			"ValidateAuxiliaryDataPlutusScriptsWellFormed: validate auxiliary plutus scripts: %w",
			err,
		)
	}
	v2, err := auxiliaryData.PlutusV2Scripts()
	if err != nil {
		return fmt.Errorf("read auxiliary-data Plutus V2 scripts: %w", err)
	}
	if err := validateAuxiliaryPlutusScripts(plutusScripts(v2), 2, protocolMajor); err != nil {
		return fmt.Errorf(
			"ValidateAuxiliaryDataPlutusScriptsWellFormed: validate auxiliary plutus scripts: %w",
			err,
		)
	}
	v3, err := auxiliaryData.PlutusV3Scripts()
	if err != nil {
		return fmt.Errorf("read auxiliary-data Plutus V3 scripts: %w", err)
	}
	if err := validateAuxiliaryPlutusScripts(plutusScripts(v3), 3, protocolMajor); err != nil {
		return fmt.Errorf(
			"ValidateAuxiliaryDataPlutusScriptsWellFormed: validate auxiliary plutus scripts: %w",
			err,
		)
	}
	v4, err := auxiliaryData.PlutusV4Scripts()
	if err != nil {
		return fmt.Errorf("read auxiliary-data Plutus V4 scripts: %w", err)
	}
	return validateAuxiliaryPlutusScripts(plutusScripts(v4), 4, protocolMajor)
}

func validateAuxiliaryPlutusScripts(
	scripts []Script,
	version, protocolMajor uint,
) error {
	for _, script := range scripts {
		scriptHash, err := validatePlutusScriptWellFormed(script, protocolMajor)
		if err != nil {
			return fmt.Errorf(
				"malformed auxiliary-data Plutus V%d script %s: %w",
				version,
				scriptHash,
				err,
			)
		}
	}
	return nil
}

// ValidatePlutusScriptsWellFormed contextually validates every Plutus witness
// and newly produced reference script before phase-2 execution. Validation is
// independent of the transaction's IsValid flag.
func ValidatePlutusScriptsWellFormed(
	tx Transaction,
	protocolMajor uint,
) error {
	if tx == nil {
		return errors.New("transaction is required")
	}
	subTransactionWitnesses := SubTransactionWitnessSetsFromTransaction(tx)
	witnessSets := make(
		[]TransactionWitnessSet,
		0,
		1+len(subTransactionWitnesses),
	)
	witnessSets = append(witnessSets, tx.Witnesses())
	witnessSets = append(witnessSets, subTransactionWitnesses...)
	var malformedWitnesses []ScriptHash
	var witnessCause error
	for _, witnesses := range witnessSets {
		for _, script := range plutusWitnessScripts(witnesses) {
			scriptHash, err := validatePlutusScriptWellFormed(
				script,
				protocolMajor,
			)
			if err != nil {
				malformedWitnesses = append(
					malformedWitnesses,
					scriptHash,
				)
				if witnessCause == nil {
					witnessCause = err
				}
			}
		}
	}

	outputs := append([]TransactionOutput(nil), tx.Outputs()...)
	outputs = append(outputs, SubTransactionOutputsFromTransaction(tx)...)
	if collateralReturn := tx.CollateralReturn(); collateralReturn != nil {
		outputs = append(outputs, collateralReturn)
	}
	var malformedReferences []ScriptHash
	for _, output := range outputs {
		if output == nil {
			continue
		}
		script := output.ScriptRef()
		if script == nil {
			continue
		}
		scriptHash, err := validatePlutusScriptWellFormed(
			script,
			protocolMajor,
		)
		if err != nil {
			malformedReferences = append(
				malformedReferences,
				scriptHash,
			)
		}
	}

	var witnessErr error
	if len(malformedWitnesses) > 0 {
		witnessErr = MalformedScriptWitnessesError{
			ScriptHashes: malformedWitnesses,
			Cause:        witnessCause,
		}
	}
	var referenceErr error
	if len(malformedReferences) > 0 {
		referenceErr = MalformedReferenceScriptsError{
			ScriptHashes: malformedReferences,
		}
	}
	auxiliaryDataErr := ValidateAuxiliaryDataPlutusScriptsWellFormed(
		tx.AuxiliaryData(),
		protocolMajor,
	)
	if auxiliaryDataErr != nil {
		return errors.Join(witnessErr, referenceErr, auxiliaryDataErr)
	}
	if witnessErr != nil && referenceErr != nil {
		return errors.Join(witnessErr, referenceErr)
	}
	if witnessErr != nil {
		return witnessErr
	}
	return referenceErr
}

// ValidateAuxiliaryDataScriptsWellFormed checks every script stored in
// auxiliary data, including scripts that are not needed or executed.
func ValidateAuxiliaryDataScriptsWellFormed(
	tx Transaction,
	protocolMajor uint,
) error {
	if tx == nil {
		return errors.New("transaction is required")
	}
	auxiliaryData := tx.AuxiliaryData()
	if auxiliaryData == nil {
		return nil
	}
	nativeScripts, err := auxiliaryData.NativeScripts()
	if err != nil {
		return fmt.Errorf("decode auxiliary-data native scripts: %w", err)
	}
	maxNativeScriptConstructor := uint(5)
	if tx.Type() >= 7 { // Dijkstra transaction type.
		maxNativeScriptConstructor = 6
	}
	if err := ValidateNativeScriptConstructors(
		nativeScripts,
		maxNativeScriptConstructor,
	); err != nil {
		return fmt.Errorf("invalid auxiliary-data native script: %w", err)
	}
	return ValidateAuxiliaryDataPlutusScriptsWellFormed(
		auxiliaryData,
		protocolMajor,
	)
}

type NativeScript struct {
	cbor.DecodeStoreCbor
	item any
}

func (NativeScript) isScript() {}

func (n NativeScript) Item() any {
	return n.item
}

func (n *NativeScript) UnmarshalCBOR(data []byte) error {
	n.SetCbor(data)
	raw := n.Cbor()
	decoded, _, err := parseNativeScriptReference(raw, 0)
	if err != nil {
		return fmt.Errorf(
			"NativeScript.UnmarshalCBOR: parse native script reference: %w",
			err,
		)
	}
	*n = decoded.nativeScript()
	n.SetCborReference(raw)
	return nil
}

// nativeScriptReference keeps every nested script's CBOR as a slice of the
// root NativeScript's owned buffer.
type nativeScriptReference struct {
	cbor.DecodeStoreCbor
	item any
}

type nativeScriptListReference struct {
	cbor.StructAsArray
	Type    uint
	Scripts []nativeScriptReference
}

type nativeScriptNofKReference struct {
	cbor.StructAsArray
	Type    uint
	N       int64
	Scripts []nativeScriptReference
}

// parseNativeScriptReference decodes the native script at the start of data
// and returns it with the number of bytes it occupies. Container scripts are
// walked in place rather than handed whole to the CBOR decoder, which would
// re-validate every nested script at each level and make decode time
// quadratic in nesting depth. Each byte is decoded once: only a leaf script
// or a type tag reaches the CBOR decoder, and those are fixed-size.
//
// Every script level occupies two CBOR nesting levels (its own array and its
// child list), so the depth bound matches the decoder's cbor.MaxNestedLevels.
func parseNativeScriptReference(
	data []byte,
	depth int,
) (nativeScriptReference, int, error) {
	var ret nativeScriptReference
	if 2*depth+2 > cbor.MaxNestedLevels {
		return ret, 0, errors.New("native script nesting is too deep")
	}
	length, headerLength, indefinite := cbor.ArrayInfo(data)
	if length < 0 || (!indefinite && length == 0) ||
		int(headerLength) >= len(data) {
		return ret, 0, errors.New(
			"native script must be a non-empty CBOR array",
		)
	}
	pos := int(headerLength)
	var id uint
	idLength, err := cbor.Decode(data[pos:], &id)
	if err != nil {
		return ret, 0, fmt.Errorf("decode native script type: %w", err)
	}
	if id > 6 {
		return ret, 0, fmt.Errorf("unknown native script type %d", id)
	}
	if id != 1 && id != 2 && id != 3 {
		var item any
		switch id {
		case 0:
			item = &NativeScriptPubkey{}
		case 4:
			item = &NativeScriptInvalidBefore{}
		case 5:
			item = &NativeScriptInvalidHereafter{}
		default:
			item = &NativeScriptRequireGuard{}
		}
		consumed, err := cbor.Decode(data, item)
		if err != nil {
			return ret, 0, err
		}
		ret.SetCborReference(data[:consumed:consumed])
		ret.item = item
		return ret, consumed, nil
	}
	pos += idLength
	fields := 2
	var threshold int64
	if id == 3 {
		fields = 3
		if pos >= len(data) || data[pos]>>5 > 1 {
			return ret, 0, errors.New(
				"native script n-of-k threshold must be an integer",
			)
		}
		thresholdLength, err := cbor.Decode(data[pos:], &threshold)
		if err != nil {
			return ret, 0, err
		}
		pos += thresholdLength
	}
	if !indefinite && length != fields {
		return ret, 0, fmt.Errorf(
			"native script type %d must contain %d fields, got %d",
			id,
			fields,
			length,
		)
	}
	children, childrenLength, err := parseNativeScriptChildren(
		data[pos:],
		depth,
	)
	if err != nil {
		return ret, 0, err
	}
	pos += childrenLength
	if indefinite {
		if pos >= len(data) || data[pos] != 0xff {
			return ret, 0, fmt.Errorf(
				"native script type %d must contain %d fields",
				id,
				fields,
			)
		}
		pos++
	}
	ret.SetCborReference(data[:pos:pos])
	if id == 3 {
		ret.item = &nativeScriptNofKReference{
			Type:    id,
			N:       threshold,
			Scripts: children,
		}
	} else {
		ret.item = &nativeScriptListReference{Type: id, Scripts: children}
	}
	return ret, pos, nil
}

// parseNativeScriptChildren decodes a definite or indefinite list of native
// scripts at the start of data and returns it with its encoded length. CBOR
// null and undefined are rejected: the field must be an array.
func parseNativeScriptChildren(
	data []byte,
	depth int,
) ([]nativeScriptReference, int, error) {
	if len(data) == 0 {
		return nil, 0, errors.New("native script child list is missing")
	}
	length, headerLength, indefinite := cbor.ArrayInfo(data)
	if length < 0 {
		return nil, 0, errors.New("native script children must be an array")
	}
	pos := int(headerLength)
	// No preallocation from the declared length: each nesting level would
	// reserve capacity for the rest of the buffer before its first child is
	// read, so a chain of lists with oversized lengths costs memory
	// quadratic in depth. append grows only with children actually parsed.
	var children []nativeScriptReference
	for i := 0; indefinite || i < length; i++ {
		if pos >= len(data) {
			return nil, 0, errors.New("native script child list is truncated")
		}
		if indefinite && data[pos] == 0xff {
			return children, pos + 1, nil
		}
		child, consumed, err := parseNativeScriptReference(
			data[pos:],
			depth+1,
		)
		if err != nil {
			return nil, 0, err
		}
		children = append(children, child)
		pos += consumed
	}
	return children, pos, nil
}

func (n nativeScriptReference) nativeScript() NativeScript {
	ret := NativeScript{item: n.item}
	ret.SetCborReference(n.Cbor())
	switch item := n.item.(type) {
	case *nativeScriptListReference:
		scripts := make([]NativeScript, len(item.Scripts))
		for i := range item.Scripts {
			scripts[i] = item.Scripts[i].nativeScript()
		}
		if item.Type == 1 {
			ret.item = &NativeScriptAll{Type: item.Type, Scripts: scripts}
		} else {
			ret.item = &NativeScriptAny{Type: item.Type, Scripts: scripts}
		}
	case *nativeScriptNofKReference:
		scripts := make([]NativeScript, len(item.Scripts))
		for i := range item.Scripts {
			scripts[i] = item.Scripts[i].nativeScript()
		}
		ret.item = &NativeScriptNofK{
			Type:    item.Type,
			N:       item.N,
			Scripts: scripts,
		}
	}
	return ret
}

// ValidatePreAllegraNativeScripts rejects native-script forms that are not
// valid before Allegra. Allegra and later eras use signed N-of-K thresholds.
func ValidatePreAllegraNativeScripts(scripts []NativeScript) error {
	return ValidateNativeScriptConstructors(scripts, 3)
}

// ValidateNativeScriptConstructors rejects constructors above the maximum
// constructor supported by the decoding era, recursively through child
// scripts.
func ValidateNativeScriptConstructors(
	scripts []NativeScript,
	maxConstructor uint,
) error {
	for _, script := range scripts {
		if err := validateNativeScriptConstructor(script, maxConstructor); err != nil {
			return fmt.Errorf(
				"ValidateNativeScriptConstructors: validate native script constructor: %w",
				err,
			)
		}
	}
	return nil
}

// ValidateNativeScriptOutputConstructor applies an era's native-script
// constructor domain to a transaction output's reference script, if present.
func ValidateNativeScriptOutputConstructor(
	output TransactionOutput,
	maxConstructor uint,
) error {
	if output == nil {
		return nil
	}
	script := output.ScriptRef()
	if script == nil {
		return nil
	}
	native, ok := script.(NativeScript)
	if !ok {
		return nil
	}
	return ValidateNativeScriptConstructors(
		[]NativeScript{native},
		maxConstructor,
	)
}

func validateNativeScriptConstructor(
	script NativeScript,
	maxConstructor uint,
) error {
	item := script.Item()
	if item == nil {
		return errors.New("native script has no decoded item")
	}
	var constructor uint
	switch item := item.(type) {
	case *NativeScriptPubkey:
		constructor = item.Type
	case *NativeScriptAll:
		constructor = item.Type
	case *NativeScriptAny:
		constructor = item.Type
	case *NativeScriptNofK:
		constructor = item.Type
	case *NativeScriptInvalidBefore:
		constructor = item.Type
	case *NativeScriptInvalidHereafter:
		constructor = item.Type
	case *NativeScriptRequireGuard:
		constructor = item.Type
	default:
		return fmt.Errorf("unsupported native script type %T", item)
	}
	if constructor > maxConstructor {
		return fmt.Errorf(
			"native script constructor %d is not supported in this era",
			constructor,
		)
	}
	// Dijkstra (protocol version 12) is the first era whose maximum
	// constructor is nativeScriptRequireGuardConstructor, and the first in
	// which the reference ledger accepts indefinite-length byte strings
	// (decodeBytesDefOrIndef). Earlier eras accept only the definite form.
	if pubkey, ok := item.(*NativeScriptPubkey); ok &&
		pubkey.hashIndefinite &&
		maxConstructor < nativeScriptRequireGuardConstructor {
		return errors.New(
			"decode native script key hash: " +
				"expected a definite-length byte string",
		)
	}
	switch item := script.Item().(type) {
	case *NativeScriptNofK:
		for _, child := range item.Scripts {
			if err := validateNativeScriptConstructor(child, maxConstructor); err != nil {
				return err
			}
		}
	case *NativeScriptAll:
		for _, child := range item.Scripts {
			if err := validateNativeScriptConstructor(child, maxConstructor); err != nil {
				return err
			}
		}
	case *NativeScriptAny:
		for _, child := range item.Scripts {
			if err := validateNativeScriptConstructor(child, maxConstructor); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s NativeScript) Hash() ScriptHash {
	return ScriptHash(Blake2b224Hash(
		slices.Concat(
			[]byte{ScriptRefTypeNativeScript},
			[]byte(s.Cbor()),
		),
	))
}

func (s NativeScript) RawScriptBytes() []byte {
	return s.Cbor()
}

func (n NativeScript) MarshalCBOR() ([]byte, error) {
	if raw := n.Cbor(); len(raw) > 0 {
		return raw, nil
	}
	if n.item == nil {
		return nil, errors.New("native script has no backing item")
	}
	return cbor.Encode(n.item)
}

// FirstInvalidNativeScript evaluates each native-script witness against the
// transaction's validity interval and key witnesses. It returns the hash of
// the first script that fails.
func FirstInvalidNativeScript(
	tx Transaction,
	slot uint64,
) (ScriptHash, bool) {
	witnesses := tx.Witnesses()
	if witnesses == nil {
		return ScriptHash{}, false
	}
	return FirstInvalidNativeScriptIn(tx, slot, witnesses.NativeScripts())
}

// FirstInvalidNativeScriptIn evaluates the given native scripts against the
// transaction's witness key hashes and validity interval. Eras that must also
// evaluate reference scripts pass the resolved list from
// NativeScriptsForValidation; the evaluation itself is identical.
func FirstInvalidNativeScriptIn(
	tx Transaction,
	slot uint64,
	nativeScripts []NativeScript,
) (ScriptHash, bool) {
	if len(nativeScripts) == 0 {
		return ScriptHash{}, false
	}
	witnesses := tx.Witnesses()

	keyHashes := make(map[Blake2b224]bool)
	if witnesses != nil {
		for _, vkw := range witnesses.Vkey() {
			keyHashes[Blake2b224Hash(vkw.Vkey)] = true
		}
	}

	validityStart, validityStartPresent := TransactionValidityIntervalLowerBound(
		tx,
	)
	validityEnd, validityEndPresent := TransactionValidityIntervalUpperBound(tx)

	for _, nativeScript := range nativeScripts {
		if !nativeScript.EvaluateWithBounds(
			slot,
			validityStart,
			validityEnd,
			validityStartPresent,
			validityEndPresent,
			keyHashes,
		) {
			return nativeScript.Hash(), true
		}
	}
	return ScriptHash{}, false
}

type NativeScriptPubkey struct {
	cbor.StructAsArray
	Type uint
	Hash []byte
	// hashIndefinite records that Hash was encoded as an indefinite-length
	// byte string. The reference ledger reads byte strings with
	// decodeBytesDefOrIndef from protocol version 12 (Dijkstra) and with
	// decodeBytesDefinite before it, so the era validation rejects this
	// form for earlier eras (see validateNativeScriptConstructor).
	hashIndefinite bool
}

// UnmarshalCBOR requires the signature hash to match its ledger-defined width.
// The hash may be a definite- or an indefinite-length byte string; whether
// the indefinite form is allowed depends on the era and is checked by
// ValidateNativeScriptConstructors.
func (s *NativeScriptPubkey) UnmarshalCBOR(data []byte) error {
	// Check the element count before decoding into a slice, which
	// allocates in proportion to the item count. For an indefinite array
	// this walks exactly two elements and rejects any more.
	if err := ValidateCBORArrayLength(
		data,
		2,
		"native script pubkey",
	); err != nil {
		return fmt.Errorf(
			"NativeScriptPubkey.UnmarshalCBOR: validate cbor array length: %w",
			err,
		)
	}
	var fields []cbor.RawMessage
	if _, err := cbor.Decode(data, &fields); err != nil {
		return fmt.Errorf(
			"NativeScriptPubkey.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(fields) != 2 {
		return fmt.Errorf(
			"native script pubkey must contain 2 fields, got %d",
			len(fields),
		)
	}
	_, _, hashIndefinite, err := byteStringHeader(fields[1])
	if err != nil {
		return fmt.Errorf("decode native script key hash: %w", err)
	}
	if hashIndefinite {
		var hash [Blake2b224Size]byte
		if err := unmarshalByteStringDefOrIndef(
			fields[1],
			hash[:],
			"native script key hash",
		); err != nil {
			return fmt.Errorf(
				"NativeScriptPubkey.UnmarshalCBOR: unmarshal byte string def or indef: %w",
				err,
			)
		}
	} else if err := validateFixedLengthByteString(
		fields[1],
		Blake2b224Size,
		"native script key hash",
	); err != nil {
		return fmt.Errorf(
			"NativeScriptPubkey.UnmarshalCBOR: validate fixed length byte string: %w",
			err,
		)
	}
	type nativeScriptPubkeyAlias NativeScriptPubkey
	var decoded nativeScriptPubkeyAlias
	if _, err := cbor.Decode(data, &decoded); err != nil {
		return fmt.Errorf(
			"NativeScriptPubkey.UnmarshalCBOR: decode nativeScriptPubkeyAlias: %w",
			err,
		)
	}
	if len(decoded.Hash) != Blake2b224Size {
		return fmt.Errorf(
			"invalid native script key hash: expected %d bytes, got %d",
			Blake2b224Size,
			len(decoded.Hash),
		)
	}
	decoded.hashIndefinite = hashIndefinite
	*s = NativeScriptPubkey(decoded)
	return nil
}

type NativeScriptAll struct {
	cbor.StructAsArray
	Type    uint
	Scripts []NativeScript
}

// MarshalCBOR encodes child lists using cardano-binary's variable framing.
func (s NativeScriptAll) MarshalCBOR() ([]byte, error) {
	return cbor.Encode([]any{s.Type, nativeScriptChildren(s.Scripts)})
}

type NativeScriptAny struct {
	cbor.StructAsArray
	Type    uint
	Scripts []NativeScript
}

// MarshalCBOR encodes child lists using cardano-binary's variable framing.
func (s NativeScriptAny) MarshalCBOR() ([]byte, error) {
	return cbor.Encode([]any{s.Type, nativeScriptChildren(s.Scripts)})
}

// NativeScriptNofK is script_n_of_k. The CDDL types n as int64 (Allegra
// onwards), and a threshold of zero or less is always satisfied.
type NativeScriptNofK struct {
	cbor.StructAsArray
	Type    uint
	N       int64
	Scripts []NativeScript
}

// MarshalCBOR encodes child lists using cardano-binary's variable framing.
func (s NativeScriptNofK) MarshalCBOR() ([]byte, error) {
	return cbor.Encode([]any{s.Type, s.N, nativeScriptChildren(s.Scripts)})
}

type nativeScriptChildren []NativeScript

func (scripts nativeScriptChildren) MarshalCBOR() ([]byte, error) {
	if len(scripts) == 0 {
		return []byte{0x80}, nil
	}
	// cardano-binary uses indefinite lists above its 23-element threshold.
	if len(scripts) <= 23 {
		return cbor.Encode([]NativeScript(scripts))
	}
	items := make(cbor.IndefLengthList, len(scripts))
	for i := range scripts {
		items[i] = scripts[i]
	}
	return items.MarshalCBOR()
}

type NativeScriptInvalidBefore struct {
	cbor.StructAsArray
	Type uint
	Slot uint64
}

type NativeScriptInvalidHereafter struct {
	cbor.StructAsArray
	Type uint
	Slot uint64
}

// nativeScriptRequireGuardConstructor is the Dijkstra-era script_require_guard
// constructor, the highest native-script constructor of that era.
const nativeScriptRequireGuardConstructor = 6

type NativeScriptRequireGuard struct {
	cbor.StructAsArray
	Type       uint
	Credential Credential
}

// UnmarshalCBOR decodes script_require_guard = [6, credential]. The
// constructor exists only from Dijkstra (protocol version 12), where the
// reference ledger reads byte strings with decodeBytesDefOrIndef, so the
// credential hash may be a definite- or indefinite-length byte string.
// Earlier eras reject the constructor in ValidateNativeScriptConstructors.
func (s *NativeScriptRequireGuard) UnmarshalCBOR(data []byte) error {
	// Bound the element count, definite or indefinite, before decoding
	// into a slice (see NativeScriptPubkey.UnmarshalCBOR).
	if err := ValidateCBORArrayLength(
		data,
		2,
		"native script require guard",
	); err != nil {
		return fmt.Errorf(
			"NativeScriptRequireGuard.UnmarshalCBOR: validate cbor array length: %w",
			err,
		)
	}
	var fields []cbor.RawMessage
	if _, err := cbor.Decode(data, &fields); err != nil {
		return fmt.Errorf(
			"NativeScriptRequireGuard.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(fields) != 2 {
		return fmt.Errorf(
			"native script require guard must contain 2 fields, got %d",
			len(fields),
		)
	}
	var decoded NativeScriptRequireGuard
	if _, err := cbor.Decode(fields[0], &decoded.Type); err != nil {
		return fmt.Errorf(
			"NativeScriptRequireGuard.UnmarshalCBOR: cbor decode: %w",
			err,
		)
	}
	if err := decoded.Credential.unmarshalCBOR(fields[1], true); err != nil {
		return fmt.Errorf(
			"NativeScriptRequireGuard.UnmarshalCBOR: decode credential: %w",
			err,
		)
	}
	*s = decoded
	return nil
}

// Evaluate evaluates the native script against the given context.
// It returns true if the script conditions are satisfied, false otherwise.
// Parameters:
//   - slot: The current slot number for time-based conditions
//   - validityStart: The transaction's validity start slot (0 if not set)
//   - validityEnd: The transaction's validity end slot (math.MaxUint64 if not set)
//   - keyHashes: Set of key hashes from VKey witnesses in the transaction
func (n NativeScript) Evaluate(
	slot uint64,
	validityStart, validityEnd uint64,
	keyHashes map[Blake2b224]bool,
) bool {
	return n.evaluate(nativeScriptEvalContext{
		validityStart:        validityStart,
		validityEnd:          validityEnd,
		validityStartPresent: true,
		validityEndPresent:   true,
		keyHashes:            keyHashes,
	})
}

// EvaluateWithBounds evaluates a native script while preserving whether each
// transaction validity bound was present on the wire.
func (n NativeScript) EvaluateWithBounds(
	slot uint64,
	validityStart, validityEnd uint64,
	validityStartPresent, validityEndPresent bool,
	keyHashes map[Blake2b224]bool,
) bool {
	return n.evaluate(nativeScriptEvalContext{
		validityStart:        validityStart,
		validityEnd:          validityEnd,
		validityStartPresent: validityStartPresent,
		validityEndPresent:   validityEndPresent,
		keyHashes:            keyHashes,
	})
}

func (n NativeScript) EvaluateWithGuards(
	slot uint64,
	validityStart, validityEnd uint64,
	keyHashes map[Blake2b224]bool,
	guardCredentials []Credential,
) bool {
	return n.evaluate(nativeScriptEvalContext{
		validityStart:        validityStart,
		validityEnd:          validityEnd,
		validityStartPresent: true,
		validityEndPresent:   true,
		keyHashes:            keyHashes,
		guardCredentials:     newCredentialSet(guardCredentials),
	})
}

// EvaluateWithGuardsAndBounds evaluates a guarded native script while
// preserving whether each transaction validity bound was present on the wire.
func (n NativeScript) EvaluateWithGuardsAndBounds(
	slot uint64,
	validityStart, validityEnd uint64,
	validityStartPresent, validityEndPresent bool,
	keyHashes map[Blake2b224]bool,
	guardCredentials []Credential,
) bool {
	return n.evaluate(nativeScriptEvalContext{
		validityStart:        validityStart,
		validityEnd:          validityEnd,
		validityStartPresent: validityStartPresent,
		validityEndPresent:   validityEndPresent,
		keyHashes:            keyHashes,
		guardCredentials:     newCredentialSet(guardCredentials),
	})
}

type nativeScriptEvalContext struct {
	validityStart        uint64
	validityEnd          uint64
	validityStartPresent bool
	validityEndPresent   bool
	keyHashes            map[Blake2b224]bool
	guardCredentials     map[credentialKey]bool
}

type credentialKey struct {
	typ  uint
	hash Blake2b224
}

func newCredentialSet(credentials []Credential) map[credentialKey]bool {
	if len(credentials) == 0 {
		return nil
	}
	ret := make(map[credentialKey]bool, len(credentials))
	for _, cred := range credentials {
		ret[credentialKey{typ: cred.CredType, hash: cred.Credential}] = true
	}
	return ret
}

func (n NativeScript) evaluate(ctx nativeScriptEvalContext) bool {
	if n.item == nil {
		return false
	}

	switch s := n.item.(type) {
	case *NativeScriptPubkey:
		// The CDDL types this as a 28-byte addr_keyhash, but the field decodes
		// as an unbounded bytestring. Building the lookup key with an unchecked
		// copy would zero-pad a short hash and truncate a long one, so a
		// wrong-length hash could match a witness key hash it is not equal to
		// and an invalid witness would satisfy the script. A hash that is not
		// exactly Blake2b224Size bytes is satisfied by nothing.
		hash, err := NewBlake2b224Checked(s.Hash)
		if err != nil {
			return false
		}
		return ctx.keyHashes[hash]

	case *NativeScriptAll:
		// All sub-scripts must pass
		for i := range s.Scripts {
			if !s.Scripts[i].evaluate(ctx) {
				return false
			}
		}
		return true

	case *NativeScriptAny:
		// At least one sub-script must pass
		for i := range s.Scripts {
			if s.Scripts[i].evaluate(ctx) {
				return true
			}
		}
		return false

	case *NativeScriptNofK:
		// At least N of K sub-scripts must pass
		count := int64(0)
		for i := range s.Scripts {
			if s.Scripts[i].evaluate(ctx) {
				count++
			}
		}
		return count >= s.N

	case *NativeScriptInvalidBefore:
		// Transaction is only valid at or after this slot
		// For native scripts, we check against the transaction's validity interval
		// The tx must start at or after the script's slot requirement
		return ctx.validityStartPresent && ctx.validityStart >= s.Slot

	case *NativeScriptInvalidHereafter:
		// Transaction is only valid before this slot
		// The tx must end at or before the script's slot requirement
		// TTL = X means tx valid at slots [start, X), which is entirely within [0, X)
		return ctx.validityEndPresent && ctx.validityEnd <= s.Slot

	case *NativeScriptRequireGuard:
		if ctx.guardCredentials == nil {
			return false
		}
		key := credentialKey{
			typ:  s.Credential.CredType,
			hash: s.Credential.Credential,
		}
		return ctx.guardCredentials[key]

	default:
		return false
	}
}
