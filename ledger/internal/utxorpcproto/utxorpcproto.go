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

// Package utxorpcproto holds the protobuf helpers shared by the utxorpc v1
// conversions of ledger/common and the era packages. It imports no ledger
// package, so each of them can use it.
package utxorpcproto

import (
	"fmt"
	"math"

	"google.golang.org/protobuf/proto"
)

// Plutus data nests one level per byte of CBOR, which exceeds protobuf's
// default recursion limit.
var unmarshalOptions = proto.UnmarshalOptions{RecursionLimit: math.MaxInt32}

// Transcode re-decodes a message as the wire-compatible message T. An unset
// source converts to nil.
func Transcode[T any, P interface {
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

// TranscodeResult transcodes the result of a conversion, so a method returning
// a message and an error can be passed directly. It returns err unchanged.
func TranscodeResult[T any, P interface {
	*T
	proto.Message
}](src proto.Message, err error) (P, error) {
	if err != nil {
		return nil, err
	}
	return Transcode[T, P](src)
}

// TranscodeAll transcodes each message of src.
func TranscodeAll[T any, P interface {
	*T
	proto.Message
}, S proto.Message](src []S) ([]P, error) {
	var ret []P
	for _, item := range src {
		converted, err := Transcode[T, P](item)
		if err != nil {
			return nil, err
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

// Widen returns a pointer to the value widened to uint64, or nil when v is
// nil.
func Widen[T uint | uint16 | uint32 | uint64](v *T) *uint64 {
	if v == nil {
		return nil
	}
	ret := uint64(*v)
	return &ret
}

// Widen32 returns a pointer to the value widened to uint32, or nil when v is
// nil.
func Widen32[T uint16](v *T) *uint32 {
	if v == nil {
		return nil
	}
	ret := uint32(*v)
	return &ret
}
