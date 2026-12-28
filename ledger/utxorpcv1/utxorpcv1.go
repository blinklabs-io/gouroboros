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

// Package utxorpcv1 converts ledger types to the UTxO RPC utxorpc.v1 Cardano
// messages, the only UTxO RPC version that carries the Dijkstra fields. The
// Utxorpc methods on the ledger types keep returning utxorpc.v1alpha.
//
// The conversions cover Conway and Dijkstra. Messages whose wire format is the
// same in both versions are built by the v1alpha conversions and re-decoded as
// v1; everything else is built here.
package utxorpcv1

import (
	"errors"
	"fmt"
	"math"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	"google.golang.org/protobuf/proto"
)

// Plutus data nests one level per byte of CBOR, which exceeds protobuf's
// default recursion limit.
var unmarshalOptions = proto.UnmarshalOptions{RecursionLimit: math.MaxInt32}

// transcode re-decodes a v1alpha message as the wire-compatible v1 message T.
// An unset source converts to nil.
func transcode[T any, P interface {
	*T
	proto.Message
}](src proto.Message) (P, error) {
	if src == nil || !src.ProtoReflect().IsValid() {
		return nil, nil
	}
	raw, err := proto.Marshal(src)
	if err != nil {
		return nil, fmt.Errorf("marshal %T: %w", src, err)
	}
	dst := P(new(T))
	if err := unmarshalOptions.Unmarshal(raw, dst); err != nil {
		return nil, fmt.Errorf("unmarshal %T: %w", dst, err)
	}
	return dst, nil
}

func transcodeAll[T any, P interface {
	*T
	proto.Message
}, S proto.Message](src []S) ([]P, error) {
	var ret []P
	for _, item := range src {
		converted, err := transcode[T, P](item)
		if err != nil {
			return nil, err
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

// PlutusDataToUtxorpc converts Plutus data.
func PlutusDataToUtxorpc(pd data.PlutusData) (*v1.PlutusData, error) {
	old, err := common.PlutusDataToUtxorpc(pd)
	if err != nil {
		return nil, err
	}
	return transcode[v1.PlutusData](old)
}

// ScriptToUtxorpc converts a native or Plutus script.
func ScriptToUtxorpc(script common.Script) (*v1.Script, error) {
	var native common.NativeScript
	switch s := script.(type) {
	case common.NativeScript:
		native = s
	case *common.NativeScript:
		if s == nil {
			return nil, errors.New("nil native script")
		}
		native = *s
	default:
		old, err := common.ScriptToUtxorpc(script)
		if err != nil {
			return nil, err
		}
		return transcode[v1.Script](old)
	}
	converted, err := nativeScriptToUtxorpc(native.Item())
	if err != nil {
		return nil, err
	}
	return &v1.Script{Script: &v1.Script_Native{Native: converted}}, nil
}

func nativeScriptsToUtxorpc(
	scripts []common.NativeScript,
) ([]*v1.NativeScript, error) {
	ret := make([]*v1.NativeScript, 0, len(scripts))
	for _, s := range scripts {
		converted, err := nativeScriptToUtxorpc(s.Item())
		if err != nil {
			return nil, err
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

func nativeScriptToUtxorpc(item any) (*v1.NativeScript, error) {
	ret := &v1.NativeScript{}
	switch s := item.(type) {
	case *common.NativeScriptPubkey:
		ret.NativeScript = &v1.NativeScript_ScriptPubkeyHash{
			ScriptPubkeyHash: s.Hash,
		}
	case *common.NativeScriptAll:
		items, err := nativeScriptsToUtxorpc(s.Scripts)
		if err != nil {
			return nil, err
		}
		ret.NativeScript = &v1.NativeScript_ScriptAll{
			ScriptAll: &v1.NativeScriptList{Items: items},
		}
	case *common.NativeScriptAny:
		items, err := nativeScriptsToUtxorpc(s.Scripts)
		if err != nil {
			return nil, err
		}
		ret.NativeScript = &v1.NativeScript_ScriptAny{
			ScriptAny: &v1.NativeScriptList{Items: items},
		}
	case *common.NativeScriptNofK:
		items, err := nativeScriptsToUtxorpc(s.Scripts)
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
	case *common.NativeScriptInvalidBefore:
		ret.NativeScript = &v1.NativeScript_InvalidBefore{
			InvalidBefore: s.Slot,
		}
	case *common.NativeScriptInvalidHereafter:
		ret.NativeScript = &v1.NativeScript_InvalidHereafter{
			InvalidHereafter: s.Slot,
		}
	case *common.NativeScriptRequireGuard:
		credential, err := stakeCredential(s.Credential)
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

func stakeCredential(c common.Credential) (*v1.StakeCredential, error) {
	old, err := c.UtxorpcV1Alpha()
	if err != nil {
		return nil, fmt.Errorf("stake credential: %w", err)
	}
	return transcode[v1.StakeCredential](old)
}
