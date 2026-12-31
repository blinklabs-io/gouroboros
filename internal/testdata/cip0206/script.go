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

// Package cip0206 builds test scripts from a CIP-0206 test vector. It does
// not import ledger, so ledger tests can use it.
package cip0206

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/builtin"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
)

// The first ML-DSA-44 verification vector of CIP-0206; the file records its
// source.
//
//go:embed ml_dsa_44.json
var mlDsa44JSON []byte

// MlDsaScript returns a serialized Plutus script, for any language
// version that takes a single argument, which succeeds only if
// verifyMlDsaSignature accepts the CIP-0206 ML-DSA-44 vector. A non-nil
// message replaces the vector's signed message.
func MlDsaScript(message []byte) ([]byte, error) {
	var vector struct {
		PublicKey string `json:"publicKey"`
		Message   string `json:"message"`
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal(mlDsa44JSON, &vector); err != nil {
		return nil, fmt.Errorf("decode CIP-0206 vector: %w", err)
	}
	args := make([][]byte, 3)
	for i, encoded := range []string{
		vector.PublicKey, vector.Message, vector.Signature,
	} {
		decoded, err := hex.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("decode CIP-0206 vector: %w", err)
		}
		args[i] = decoded
	}
	if message != nil {
		args[1] = message
	}
	var verify syn.Term[syn.DeBruijn] = &syn.Builtin{
		DefaultFunction: builtin.VerifyMlDsaSignature,
	}
	for _, arg := range args {
		verify = &syn.Apply[syn.DeBruijn]{
			Function: verify,
			Argument: &syn.Constant{Con: &syn.ByteString{Inner: arg}},
		}
	}
	// force (ifThenElse verify (delay ()) (delay error))
	branch := &syn.Force[syn.DeBruijn]{Term: &syn.Apply[syn.DeBruijn]{
		Function: &syn.Apply[syn.DeBruijn]{
			Function: &syn.Apply[syn.DeBruijn]{
				Function: &syn.Force[syn.DeBruijn]{Term: &syn.Builtin{
					DefaultFunction: builtin.IfThenElse,
				}},
				Argument: verify,
			},
			Argument: &syn.Delay[syn.DeBruijn]{
				Term: &syn.Constant{Con: &syn.Unit{}},
			},
		},
		Argument: &syn.Delay[syn.DeBruijn]{Term: &syn.Error{}},
	}}
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: lang.LanguageVersion{1, 1, 0},
		Term:    &syn.Lambda[syn.DeBruijn]{Body: branch},
	})
	if err != nil {
		return nil, fmt.Errorf("encode script: %w", err)
	}
	wrapped, err := cbor.Encode(flat)
	if err != nil {
		return nil, fmt.Errorf("wrap script: %w", err)
	}
	return wrapped, nil
}
