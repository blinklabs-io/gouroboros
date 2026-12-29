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

package common_test

import (
	"math"
	"slices"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

const indefiniteKeyHashError = "expected a definite-length byte string"

func nativeScriptTestKeyHash() []byte {
	keyHash := make([]byte, common.Blake2b224Size)
	for i := range keyHash {
		keyHash[i] = byte(0xA0 + i)
	}
	return keyHash
}

// definiteKeyHashScript is [0, h'<28 bytes>'].
func definiteKeyHashScript(keyHash []byte) []byte {
	return slices.Concat(
		[]byte{0x82, 0x00, 0x58, byte(len(keyHash))},
		keyHash,
	)
}

// indefiniteKeyHashScript is [0, (_ chunks...)], the form seen on the
// Musashi Leios devnet in endorser block e88834bf...
func indefiniteKeyHashScript(chunks ...[]byte) []byte {
	ret := []byte{0x82, 0x00, 0x5f}
	for _, chunk := range chunks {
		ret = append(ret, 0x58, byte(len(chunk)))
		ret = append(ret, chunk...)
	}
	return append(ret, 0xff)
}

func wrapNativeScript(t *testing.T, constructor string, child []byte) []byte {
	t.Helper()
	var wrapped any
	switch constructor {
	case "leaf":
		return child
	case "all":
		wrapped = []any{uint(1), []any{cbor.RawMessage(child)}}
	case "any":
		wrapped = []any{uint(2), []any{cbor.RawMessage(child)}}
	case "n-of-k":
		wrapped = []any{uint(3), int64(1), []any{cbor.RawMessage(child)}}
	default:
		t.Fatalf("unknown constructor %q", constructor)
	}
	encoded, err := cbor.Encode(wrapped)
	require.NoError(t, err)
	return encoded
}

// TestNativeScriptRejectsIndefiniteKeyHash checks that a key hash must be a
// definite-length byte string in every era: the reference ledger's decodeBytes
// accepts only that form, including from protocol version 12 (Dijkstra,
// maximum native-script constructor 6). The rule applies at every nesting
// level.
func TestNativeScriptRejectsIndefiniteKeyHash(t *testing.T) {
	t.Parallel()
	keyHash := nativeScriptTestKeyHash()
	encodings := []struct {
		name       string
		script     []byte
		indefinite bool
	}{
		{
			name:   "definite",
			script: definiteKeyHashScript(keyHash),
		},
		{
			name:       "indefinite one chunk",
			script:     indefiniteKeyHashScript(keyHash),
			indefinite: true,
		},
		{
			name: "indefinite two chunks",
			script: indefiniteKeyHashScript(
				keyHash[:14],
				keyHash[14:],
			),
			indefinite: true,
		},
	}
	for _, constructor := range []string{"leaf", "all", "any", "n-of-k"} {
		for _, encoding := range encodings {
			t.Run(constructor+"/"+encoding.name, func(t *testing.T) {
				t.Parallel()
				raw := wrapNativeScript(t, constructor, encoding.script)
				var script common.NativeScript
				err := script.UnmarshalCBOR(raw)
				if encoding.indefinite {
					require.ErrorContains(t, err, indefiniteKeyHashError)
					return
				}
				require.NoError(t, err)
				// The script hash covers the bytes as received.
				require.Equal(t, raw, []byte(script.Cbor()))
				require.Equal(
					t,
					common.ScriptHash(common.Blake2b224Hash(
						slices.Concat([]byte{0x00}, raw),
					)),
					script.Hash(),
				)
				require.True(
					t,
					script.Evaluate(
						0,
						0,
						math.MaxUint64,
						map[common.Blake2b224]bool{
							common.Blake2b224(keyHash): true,
						},
					),
				)
				scripts := []common.NativeScript{script}
				// Dijkstra, then Allegra through Conway, then Shelley.
				require.NoError(
					t,
					common.ValidateNativeScriptConstructors(scripts, 6),
				)
				require.NoError(
					t,
					common.ValidateNativeScriptConstructors(scripts, 5),
				)
				require.NoError(
					t,
					common.ValidatePreAllegraNativeScripts(scripts),
				)
			})
		}
	}
}

func TestNativeScriptIndefiniteKeyHashRejectsMalformedChunks(t *testing.T) {
	t.Parallel()
	keyHash := nativeScriptTestKeyHash()
	tests := []struct {
		name string
		raw  []byte
		// wantErr is empty where the CBOR decoder rejects the item as
		// malformed before the key hash is checked.
		wantErr string
	}{
		{
			name:    "short",
			raw:     indefiniteKeyHashScript(keyHash[:27]),
			wantErr: indefiniteKeyHashError,
		},
		{
			name: "long",
			raw: indefiniteKeyHashScript(
				keyHash,
				[]byte{0x00},
			),
			wantErr: indefiniteKeyHashError,
		},
		{
			name: "nested indefinite chunk",
			raw: slices.Concat(
				[]byte{0x82, 0x00, 0x5f, 0x5f, 0x58, 0x1c},
				keyHash,
				[]byte{0xff, 0xff},
			),
			wantErr: "",
		},
		{
			name: "text chunk",
			raw: slices.Concat(
				[]byte{0x82, 0x00, 0x5f, 0x78, 0x1c},
				keyHash,
				[]byte{0xff},
			),
			wantErr: "",
		},
		{
			name: "unterminated",
			raw: slices.Concat(
				[]byte{0x82, 0x00, 0x5f, 0x58, 0x1c},
				keyHash,
			),
			wantErr: "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var script common.NativeScript
			err := script.UnmarshalCBOR(test.raw)
			require.Error(t, err)
			if test.wantErr != "" {
				require.ErrorContains(t, err, test.wantErr)
			}
		})
	}
}

// TestAuxiliaryDataIndefiniteKeyHashEra decodes auxiliary data holding a
// native script with an indefinite-length key hash in both auxiliary-data
// shapes. No era accepts it.
func TestAuxiliaryDataIndefiniteKeyHashEra(t *testing.T) {
	t.Parallel()
	script := indefiniteKeyHashScript(nativeScriptTestKeyHash())
	shapes := map[string][]byte{
		// [{}, [script]]
		"shelley-ma array": slices.Concat([]byte{0x82, 0xa0, 0x81}, script),
		// 259({1: [script]})
		"tagged map": slices.Concat(
			[]byte{0xd9, 0x01, 0x03, 0xa1, 0x01, 0x81},
			script,
		),
	}
	eras := []struct {
		name string
		era  common.AuxiliaryDataEra
	}{
		{"allegra", common.AuxiliaryDataEraAllegra},
		{"mary", common.AuxiliaryDataEraMary},
		{"alonzo", common.AuxiliaryDataEraAlonzo},
		{"babbage", common.AuxiliaryDataEraBabbage},
		{"conway", common.AuxiliaryDataEraConway},
		{"dijkstra", common.AuxiliaryDataEraDijkstra},
	}
	for shapeName, raw := range shapes {
		for _, era := range eras {
			if shapeName == "tagged map" &&
				era.era < common.AuxiliaryDataEraAlonzo {
				continue
			}
			t.Run(shapeName+"/"+era.name, func(t *testing.T) {
				t.Parallel()
				_, err := common.DecodeAuxiliaryDataForEra(raw, era.era)
				require.ErrorContains(t, err, indefiniteKeyHashError)
			})
		}
	}
}

// TestNativeScriptRequireGuardIndefiniteCredentialHash decodes
// script_require_guard = [6, credential] with the credential hash as a
// definite- and as an indefinite-length byte string. Only the definite form
// decodes, in either array form of the credential, as for a standalone
// credential (as in certificates).
func TestNativeScriptRequireGuardIndefiniteCredentialHash(t *testing.T) {
	t.Parallel()
	keyHash := nativeScriptTestKeyHash()
	credentialHeaders := map[string][]byte{
		"definite array":   {0x82},
		"indefinite array": {0x9f},
	}
	for name, header := range credentialHeaders {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			build := func(hash []byte) []byte {
				credential := slices.Concat(header, []byte{0x01}, hash)
				if header[0] == 0x9f {
					credential = append(credential, 0xff)
				}
				return credential
			}
			chunked := slices.Concat(
				[]byte{0x5f, 0x58, 0x0e},
				keyHash[:14],
				[]byte{0x58, 0x0e},
				keyHash[14:],
				[]byte{0xff},
			)
			definite := slices.Concat([]byte{0x58, 0x1c}, keyHash)

			credential := build(definite)
			raw := slices.Concat([]byte{0x82, 0x06}, credential)
			var script common.NativeScript
			require.NoError(t, script.UnmarshalCBOR(raw))
			guard, ok := script.Item().(*common.NativeScriptRequireGuard)
			require.True(t, ok)
			require.Equal(t, uint(6), guard.Type)
			require.Equal(
				t,
				uint(common.CredentialTypeScriptHash),
				guard.Credential.CredType,
			)
			require.Equal(t, keyHash, guard.Credential.Credential[:])
			require.Equal(t, credential, []byte(guard.Credential.Cbor()))
			scripts := []common.NativeScript{script}
			require.NoError(
				t,
				common.ValidateNativeScriptConstructors(scripts, 6),
			)
			require.ErrorContains(
				t,
				common.ValidateNativeScriptConstructors(scripts, 5),
				"constructor 6 is not supported",
			)

			chunkedCredential := build(chunked)
			var rejected common.NativeScript
			require.ErrorContains(
				t,
				rejected.UnmarshalCBOR(
					slices.Concat([]byte{0x82, 0x06}, chunkedCredential),
				),
				indefiniteKeyHashError,
			)
			var standalone common.Credential
			_, err := cbor.Decode(chunkedCredential, &standalone)
			require.ErrorContains(t, err, indefiniteKeyHashError)
		})
	}
}

func TestNativeScriptRequireGuardRejectsMalformedCredential(t *testing.T) {
	t.Parallel()
	keyHash := nativeScriptTestKeyHash()
	tests := map[string][]byte{
		"short hash": slices.Concat(
			[]byte{0x82, 0x06, 0x82, 0x00, 0x5f, 0x58, 0x1b},
			keyHash[:27],
			[]byte{0xff},
		),
		"credential type 2": slices.Concat(
			[]byte{0x82, 0x06, 0x82, 0x02, 0x5f, 0x58, 0x1c},
			keyHash,
			[]byte{0xff},
		),
		"three-field credential": slices.Concat(
			[]byte{0x82, 0x06, 0x83, 0x00, 0x5f, 0x58, 0x1c},
			keyHash,
			[]byte{0xff, 0x00},
		),
		"three-field guard": slices.Concat(
			[]byte{0x83, 0x06, 0x82, 0x00, 0x58, 0x1c},
			keyHash,
			[]byte{0x00},
		),
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var script common.NativeScript
			require.Error(t, script.UnmarshalCBOR(raw))
		})
	}
}

// TestNativeScriptIndefiniteArrayExtraFieldsBounded checks that a
// two-field native script or credential given as an indefinite-length array
// with many extra fields is rejected without materializing those fields.
// The declared-length precheck only covers definite arrays, so the
// indefinite form must be bounded by walking exactly two elements.
func TestNativeScriptIndefiniteArrayExtraFieldsBounded(t *testing.T) {
	keyHash := nativeScriptTestKeyHash()
	extra := make([]byte, 100_000) // 100,000 CBOR zeros
	definiteHash := slices.Concat([]byte{0x58, 0x1c}, keyHash)
	tests := map[string][]byte{
		"pubkey": slices.Concat(
			[]byte{0x9f, 0x00},
			definiteHash,
			extra,
			[]byte{0xff},
		),
		"require guard": slices.Concat(
			[]byte{0x9f, 0x06, 0x82, 0x00},
			definiteHash,
			extra,
			[]byte{0xff},
		),
		"require guard credential": slices.Concat(
			[]byte{0x82, 0x06, 0x9f, 0x00},
			definiteHash,
			extra,
			[]byte{0xff},
		),
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			var script common.NativeScript
			require.Error(t, script.UnmarshalCBOR(raw))
			allocs := testing.AllocsPerRun(3, func() {
				var script common.NativeScript
				_ = script.UnmarshalCBOR(raw)
			})
			require.Less(t, allocs, float64(1000))
		})
	}
}
