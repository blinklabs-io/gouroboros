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
	"errors"
	"fmt"
	"math"

	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	"github.com/blinklabs-io/plutigo/data"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

// PlutusDataToUtxorpcV1 converts Plutus data.
func PlutusDataToUtxorpcV1(pd data.PlutusData) (*v1.PlutusData, error) {
	old, err := PlutusDataToUtxorpc(pd)
	if err != nil {
		return nil, err
	}
	return utxorpcproto.Transcode[v1.PlutusData](old)
}

// ScriptToUtxorpcV1 converts a native or Plutus script.
func ScriptToUtxorpcV1(script Script) (*v1.Script, error) {
	var native NativeScript
	switch s := script.(type) {
	case NativeScript:
		native = s
	case *NativeScript:
		if s == nil {
			return nil, errors.New("nil native script")
		}
		native = *s
	default:
		old, err := ScriptToUtxorpc(script)
		if err != nil {
			return nil, err
		}
		return utxorpcproto.Transcode[v1.Script](old)
	}
	converted, err := nativeScriptToUtxorpcV1(native.Item())
	if err != nil {
		return nil, err
	}
	return &v1.Script{Script: &v1.Script_Native{Native: converted}}, nil
}

func nativeScriptsToUtxorpcV1(
	scripts []NativeScript,
) ([]*v1.NativeScript, error) {
	ret := make([]*v1.NativeScript, 0, len(scripts))
	for _, s := range scripts {
		converted, err := nativeScriptToUtxorpcV1(s.Item())
		if err != nil {
			return nil, err
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

func nativeScriptToUtxorpcV1(item any) (*v1.NativeScript, error) {
	ret := &v1.NativeScript{}
	switch s := item.(type) {
	case *NativeScriptPubkey:
		ret.NativeScript = &v1.NativeScript_ScriptPubkeyHash{
			ScriptPubkeyHash: s.Hash,
		}
	case *NativeScriptAll:
		items, err := nativeScriptsToUtxorpcV1(s.Scripts)
		if err != nil {
			return nil, err
		}
		ret.NativeScript = &v1.NativeScript_ScriptAll{
			ScriptAll: &v1.NativeScriptList{Items: items},
		}
	case *NativeScriptAny:
		items, err := nativeScriptsToUtxorpcV1(s.Scripts)
		if err != nil {
			return nil, err
		}
		ret.NativeScript = &v1.NativeScript_ScriptAny{
			ScriptAny: &v1.NativeScriptList{Items: items},
		}
	case *NativeScriptNofK:
		items, err := nativeScriptsToUtxorpcV1(s.Scripts)
		if err != nil {
			return nil, err
		}
		// Clamped to the uint32 field as the v1alpha conversion does.
		ret.NativeScript = &v1.NativeScript_ScriptNOfK{
			ScriptNOfK: &v1.ScriptNOfK{
				K:       uint32(min(max(s.N, 0), math.MaxUint32)), // #nosec G115 -- clamped
				Scripts: items,
			},
		}
	case *NativeScriptInvalidBefore:
		ret.NativeScript = &v1.NativeScript_InvalidBefore{
			InvalidBefore: s.Slot,
		}
	case *NativeScriptInvalidHereafter:
		ret.NativeScript = &v1.NativeScript_InvalidHereafter{
			InvalidHereafter: s.Slot,
		}
	case *NativeScriptRequireGuard:
		credential, err := s.Credential.UtxorpcV1()
		if err != nil {
			return nil, err
		}
		ret.NativeScript = &v1.NativeScript_ScriptRequireGuard{
			ScriptRequireGuard: credential,
		}
	default:
		return nil, fmt.Errorf("unsupported native script %T", item)
	}
	return ret, nil
}
