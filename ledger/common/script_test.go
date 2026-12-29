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
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeScriptHaskellFraming(t *testing.T) {
	var leaf common.NativeScript
	_, err := cbor.Decode([]byte{0x82, 0x04, 0x00}, &leaf)
	require.NoError(t, err)
	for _, width := range []struct {
		count  int
		header string
		end    string
	}{
		{0, "80", ""},
		{1, "81", ""},
		{23, "97", ""},
		{24, "9f", "ff"},
		{25, "9f", "ff"},
	} {
		children := make([]common.NativeScript, width.count)
		for i := range children {
			children[i] = leaf
		}
		for _, variant := range []struct {
			name   string
			value  any
			prefix string
		}{
			{"all", &common.NativeScriptAll{Type: 1, Scripts: children}, "8201"},
			{"any", &common.NativeScriptAny{Type: 2, Scripts: children}, "8202"},
			{"nofk", &common.NativeScriptNofK{
				Type: 3, N: -1, Scripts: children,
			}, "830320"},
		} {
			t.Run(fmt.Sprintf("%s/%d", variant.name, width.count), func(t *testing.T) {
				expected, err := hex.DecodeString(variant.prefix + width.header +
					strings.Repeat("820400", width.count) + width.end)
				require.NoError(t, err)
				var encoded []byte
				for _, value := range []any{
					variant.value,
					reflect.ValueOf(variant.value).Elem().Interface(),
				} {
					encoded, err = cbor.Encode(value)
					require.NoError(t, err)
					require.Equal(t, expected, encoded)
				}
				var decoded common.NativeScript
				_, err = cbor.Decode(encoded, &decoded)
				require.NoError(t, err)
				require.Equal(t, common.Blake2b224Hash(
					append([]byte{0}, expected...),
				), decoded.Hash())
				parent, err := cbor.Encode(common.NativeScriptAll{
					Type: 1, Scripts: []common.NativeScript{decoded},
				})
				require.NoError(t, err)
				require.Equal(t, append([]byte{0x82, 0x01, 0x81}, expected...), parent)
			})
		}
	}
	for _, empty := range []any{
		common.NativeScriptAll{Type: 1},
		common.NativeScriptAny{Type: 2},
		common.NativeScriptNofK{Type: 3},
	} {
		encoded, err := cbor.Encode(empty)
		require.NoError(t, err)
		require.Equal(t, byte(0x80), encoded[len(encoded)-1])
	}
}

func TestNativeScriptPreservesImportedFraming(t *testing.T) {
	for _, wire := range []string{
		"82019818" + strings.Repeat("820400", 24),
		"82019f" + strings.Repeat("820400", 24) + "ff",
		"82019f820400ff",
	} {
		raw, err := hex.DecodeString(wire)
		require.NoError(t, err)
		var script common.NativeScript
		_, err = cbor.Decode(raw, &script)
		require.NoError(t, err)
		require.Equal(t, common.Blake2b224Hash(
			append([]byte{0}, raw...),
		), script.Hash())
		for _, value := range []any{script, &script} {
			encoded, err := cbor.Encode(value)
			require.NoError(t, err)
			require.Equal(t, raw, encoded)
		}
		parent, err := cbor.Encode(common.NativeScriptAny{
			Type: 2, Scripts: []common.NativeScript{script},
		})
		require.NoError(t, err)
		require.Equal(t, append([]byte{0x82, 0x02, 0x81}, raw...), parent)
	}
}

func TestScriptRefDecodeEncode(t *testing.T) {
	// 24_0(<<[3, h'480123456789abcdef']>>)
	testCborHex := "d8184c820349480123456789abcdef"
	testCbor, _ := hex.DecodeString(testCborHex)
	scriptCbor, _ := hex.DecodeString("480123456789abcdef")
	expectedScript := common.PlutusV3Script(scriptCbor)
	var testScriptRef common.ScriptRef
	if _, err := cbor.Decode(testCbor, &testScriptRef); err != nil {
		t.Fatalf("unexpected error decoding script ref CBOR: %s", err)
	}
	if !reflect.DeepEqual(testScriptRef.Script, expectedScript) {
		t.Fatalf(
			"did not get expected script\n     got: %#v\n  wanted: %#v",
			testScriptRef.Script,
			expectedScript,
		)
	}
	if !bytes.Equal(testScriptRef.Script.RawScriptBytes(), scriptCbor) {
		t.Fatalf(
			"did not get expected raw script bytes\n     got: %x\n  wanted: %x",
			testScriptRef.Script.RawScriptBytes(),
			scriptCbor,
		)
	}
	scriptRefCbor, err := cbor.Encode(testScriptRef)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if hex.EncodeToString(scriptRefCbor) != testCborHex {
		t.Fatalf(
			"did not get expected CBOR\n     got: %x\n  wanted: %s",
			scriptRefCbor,
			testCborHex,
		)
	}
}

func TestScriptRefRejectsInvalidTagAndExtraInnerFields(t *testing.T) {
	validInner, err := cbor.Encode([]any{uint(3), []byte{0x48, 0x01}})
	require.NoError(t, err)
	tests := []struct {
		name string
		wire []byte
	}{
		{
			name: "wrong outer tag",
			wire: mustEncodeScriptRefTag(t, 557, validInner),
		},
		{
			name: "extra inner field",
			wire: mustEncodeScriptRefTag(
				t,
				cbor.CborTagCbor,
				mustEncodeScriptRefInner(t),
			),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var decoded common.ScriptRef
			require.Error(t, decoded.UnmarshalCBOR(test.wire))
		})
	}
}

func mustEncodeScriptRefTag(
	t *testing.T,
	number uint64,
	content []byte,
) []byte {
	t.Helper()
	wire, err := cbor.Encode(cbor.Tag{Number: number, Content: content})
	require.NoError(t, err)
	return wire
}

func mustEncodeScriptRefInner(t *testing.T) []byte {
	t.Helper()
	wire, err := cbor.Encode([]any{uint(3), []byte{0x48, 0x01}, uint(0)})
	require.NoError(t, err)
	return wire
}

func TestPlutusScriptWrapperTrailingBytes(t *testing.T) {
	flatScript, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: lang.LanguageVersionV3,
		Term:    &syn.Error{},
	})
	require.NoError(t, err)
	wrappedScript, err := cbor.Encode(flatScript)
	require.NoError(t, err)
	malformedScript := append(append([]byte(nil), wrappedScript...), 0)

	context := &data.Constr{Tag: big.NewInt(0)}
	tests := []struct {
		name       string
		script     common.Script
		wantReject bool
	}{
		{"PlutusV1 exact wrapper", common.PlutusV1Script(wrappedScript), false},
		{"PlutusV2 exact wrapper", common.PlutusV2Script(wrappedScript), false},
		{"PlutusV3 exact wrapper", common.PlutusV3Script(wrappedScript), false},
		{"PlutusV4 exact wrapper", common.PlutusV4Script(wrappedScript), false},
		{"PlutusV1", common.PlutusV1Script(malformedScript), false},
		{"PlutusV2", common.PlutusV2Script(malformedScript), false},
		{"PlutusV3", common.PlutusV3Script(malformedScript), true},
		{"PlutusV4", common.PlutusV4Script(malformedScript), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			switch script := tt.script.(type) {
			case common.PlutusV1Script:
				_, err = script.Evaluate(context, context, context, common.ExUnits{}, nil)
			case common.PlutusV2Script:
				_, err = script.Evaluate(context, context, context, common.ExUnits{}, nil)
			case common.PlutusV3Script:
				_, err = script.Evaluate(context, common.ExUnits{}, nil)
			case common.PlutusV4Script:
				_, err = script.Evaluate(context, common.ExUnits{}, nil)
			default:
				t.Fatalf("unsupported script type %T", tt.script)
			}
			require.Error(t, err)
			if tt.wantReject {
				assert.Contains(t, err.Error(), "trailing bytes")
			} else {
				assert.NotContains(t, err.Error(), "trailing bytes")
			}
		})
	}
}

func TestNativeScriptHash(t *testing.T) {
	testScriptBytes, err := hex.DecodeString(
		"820181830301838200581c058a5ab0c66647dcce82d7244f80bfea41ba76c7c9ccaf86a41b00fe8200581c45cbc234959cb619ef54e36c16e7719318592e627cdf1a39bd3d64398200581c85fd53e110449649b709ef0fa93e86d99535bdce5db306ce0e7418fc",
	)
	// Make nilaway happy
	if err != nil {
		t.Fatalf("failed to decode hex string: %v", err)
	}
	expectedScriptHash := "1c0053ec18e2c0f7bd4d007fe14243ca220563f9c124381f75c43704"
	var testScript common.NativeScript
	if err := testScript.UnmarshalCBOR(testScriptBytes); err != nil {
		t.Fatalf("unexpected error decoding native script: %s", err)
	}
	tmpHash := testScript.Hash()
	assert.Equal(t, expectedScriptHash, tmpHash.String())
}

func TestNestedNativeScriptRetainsSingleCborBuffer(t *testing.T) {
	const depth = 128
	wire := append(
		[]byte{0x82, 0x00, 0x58, common.Blake2b224Size},
		make([]byte, common.Blake2b224Size)...,
	)
	for range depth {
		wire = append([]byte{0x82, 0x01, 0x81}, wire...)
	}

	var script common.NativeScript
	require.NoError(t, script.UnmarshalCBOR(wire))
	rootScript := script
	rootCbor := script.Cbor()
	wantCbor := bytes.Clone(wire)
	wantHash := rootScript.Hash()
	require.NotSame(t, &wire[0], &rootCbor[0])
	for level := range depth + 1 {
		raw := script.Cbor()
		offset := level * 3
		require.Equal(t, rootCbor[offset:], raw)
		require.Same(t, &rootCbor[offset], &raw[0])
		if level == depth {
			_, ok := script.Item().(*common.NativeScriptPubkey)
			require.True(t, ok)
			break
		}
		all, ok := script.Item().(*common.NativeScriptAll)
		require.True(t, ok)
		require.Len(t, all.Scripts, 1)
		script = all.Scripts[0]
	}
	for i := range wire {
		wire[i] ^= 0xff
	}
	require.Equal(t, wantCbor, rootScript.Cbor())
	require.Equal(t, wantHash, rootScript.Hash())

	roundTrip, err := cbor.Encode(rootScript)
	require.NoError(t, err)
	require.Equal(t, wantCbor, roundTrip)
}

func TestNativeScriptDecodeRejectsExtraFields(t *testing.T) {
	raw, err := cbor.Encode([]any{
		uint(0),
		make([]byte, common.Blake2b224Size),
		uint(0),
	})
	require.NoError(t, err)
	var script common.NativeScript
	_, err = cbor.Decode(raw, &script)
	require.Error(t, err)
}

func TestNativeScriptDecodeRejectsIndefiniteKeyHash(t *testing.T) {
	indefiniteHash := append(
		[]byte{0x5f, 0x58, 0x1c},
		make([]byte, common.Blake2b224Size)...)
	indefiniteHash = append(indefiniteHash, 0xff)
	raw, err := cbor.Encode([]any{
		uint(0),
		cbor.RawMessage(indefiniteHash),
	})
	require.NoError(t, err)
	var script common.NativeScript
	_, err = cbor.Decode(raw, &script)
	require.Error(t, err)
}

func TestNativeScriptRequireGuardEvaluation(t *testing.T) {
	var guardHash common.Blake2b224
	for i := range guardHash {
		guardHash[i] = byte(i + 1)
	}
	guardCred := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: guardHash,
	}
	scriptCbor, err := cbor.Encode(common.NativeScriptRequireGuard{
		Type:       6,
		Credential: guardCred,
	})
	require.NoError(t, err)
	var script common.NativeScript
	require.NoError(t, script.UnmarshalCBOR(scriptCbor))

	require.False(t, script.Evaluate(0, 0, 0, nil))
	require.True(
		t,
		script.EvaluateWithGuards(0, 0, 0, nil, []common.Credential{guardCred}),
	)

	guardHash[0] ^= 0xff
	require.False(
		t,
		script.EvaluateWithGuards(0, 0, 0, nil, []common.Credential{{
			CredType:   common.CredentialTypeAddrKeyHash,
			Credential: guardHash,
		}}),
	)
}

func TestValidateNativeScriptConstructorsByEra(t *testing.T) {
	t.Parallel()
	invalidBeforeCBOR, err := cbor.Encode(
		common.NativeScriptInvalidBefore{Type: 4, Slot: 0},
	)
	require.NoError(t, err)
	var invalidBefore common.NativeScript
	_, err = cbor.Decode(invalidBeforeCBOR, &invalidBefore)
	require.NoError(t, err)

	guardCBOR, err := cbor.Encode(common.NativeScriptRequireGuard{Type: 6})
	require.NoError(t, err)
	var guard common.NativeScript
	_, err = cbor.Decode(guardCBOR, &guard)
	require.NoError(t, err)

	require.Error(
		t,
		common.ValidateNativeScriptConstructors(
			[]common.NativeScript{invalidBefore},
			3,
		),
	)
	require.NoError(
		t,
		common.ValidateNativeScriptConstructors(
			[]common.NativeScript{invalidBefore},
			5,
		),
	)
	require.Error(
		t,
		common.ValidateNativeScriptConstructors(
			[]common.NativeScript{guard},
			5,
		),
	)
	require.NoError(
		t,
		common.ValidateNativeScriptConstructors(
			[]common.NativeScript{guard},
			6,
		),
	)

	nestedCBOR, err := cbor.Encode(common.NativeScriptAll{
		Type:    1,
		Scripts: []common.NativeScript{invalidBefore},
	})
	require.NoError(t, err)
	var nested common.NativeScript
	_, err = cbor.Decode(nestedCBOR, &nested)
	require.NoError(t, err)
	require.Error(
		t,
		common.ValidateNativeScriptConstructors(
			[]common.NativeScript{nested},
			3,
		),
	)
}

func TestPlutusV3ScriptHash(t *testing.T) {
	testScriptBytes, _ := hex.DecodeString(
		"587f01010032323232323225333002323232323253330073370e900118041baa0011323232533300a3370e900018059baa00513232533300f301100214a22c6eb8c03c004c030dd50028b18069807001180600098049baa00116300a300b0023009001300900230070013004375400229309b2b2b9a5573aaae7955cfaba157441",
	)
	testScript := common.PlutusV3Script(testScriptBytes)
	expectedScriptHash := "2909c3d0441e76cd6ae1fc09664bb209868902e191c2b8c30b82d331"
	tmpHash := testScript.Hash()
	assert.Equal(t, expectedScriptHash, tmpHash.String())
}

// TestScriptHashToBech32 tests CIP-0005 bech32 encoding for script hashes.
func TestScriptHashToBech32(t *testing.T) {
	testCases := []struct {
		name       string
		hash       common.ScriptHash
		wantPrefix string
	}{
		{
			name: "ZeroHash",
			hash: common.ScriptHash{
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
				0,
			},
			wantPrefix: "script1",
		},
		{
			name: "SequentialHash",
			hash: common.ScriptHash{
				0,
				1,
				2,
				3,
				4,
				5,
				6,
				7,
				8,
				9,
				10,
				11,
				12,
				13,
				14,
				15,
				16,
				17,
				18,
				19,
				20,
				21,
				22,
				23,
				24,
				25,
				26,
				27,
			},
			wantPrefix: "script1",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := common.ScriptHashToBech32(tc.hash)
			if len(result) <= len(tc.wantPrefix) {
				t.Fatalf("result too short: got %s", result)
			}
			if result[:len(tc.wantPrefix)] != tc.wantPrefix {
				t.Errorf(
					"wrong prefix: got %s, want prefix %s",
					result,
					tc.wantPrefix,
				)
			}
		})
	}
}

// TestScriptHashBech32RoundTrip tests that bech32 encoding/decoding is consistent.
func TestScriptHashBech32RoundTrip(t *testing.T) {
	// Create a known script hash
	originalHash := common.ScriptHash{
		0x29, 0x09, 0xc3, 0xd0, 0x44, 0x1e, 0x76, 0xcd,
		0x6a, 0xe1, 0xfc, 0x09, 0x66, 0x4b, 0xb2, 0x09,
		0x86, 0x89, 0x02, 0xe1, 0x91, 0xc2, 0xb8, 0xc3,
		0x0b, 0x82, 0xd3, 0x31,
	}

	// Encode to bech32
	bech32Str := common.ScriptHashToBech32(originalHash)

	// Decode back
	decodedHash, err := common.NewScriptHashFromBech32(bech32Str)
	if err != nil {
		t.Fatalf("failed to decode bech32: %v", err)
	}

	// Verify round-trip
	if decodedHash != originalHash {
		t.Errorf(
			"round-trip failed: got %x, want %x",
			decodedHash,
			originalHash,
		)
	}
}

// TestNewScriptHashFromBech32_Negative tests invalid inputs for script hash decoding.
func TestNewScriptHashFromBech32_Negative(t *testing.T) {
	testCases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{
			name:    "InvalidBech32",
			input:   "not-valid-bech32!@#",
			wantErr: true,
		},
		{
			name:    "EmptyString",
			input:   "",
			wantErr: true,
		},
		{
			name:    "WrongLength",
			input:   "script1qqqqqqqqqqqqqqqqqq", // too short
			wantErr: true,
		},
		{
			name:    "InvalidChecksum",
			input:   "script1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqabc123",
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := common.NewScriptHashFromBech32(tc.input)
			if tc.wantErr && err == nil {
				t.Errorf("expected error for input %q, got nil", tc.input)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error for input %q: %v", tc.input, err)
			}
		})
	}
}

// script_n_of_k types n as int64 (conway.cddl), and the reference evaluator
// treats n <= 0 as satisfied (isValidMOf n _ = n <= 0 || ...).
func TestNativeScriptNofKThresholdIsInt64(t *testing.T) {
	var key1, key2 common.Blake2b224
	key1[0] = 1
	key2[0] = 2
	pubkey := func(h common.Blake2b224) common.NativeScript {
		b, err := cbor.Encode(common.NativeScriptPubkey{Type: 0, Hash: h[:]})
		require.NoError(t, err)
		var s common.NativeScript
		require.NoError(t, s.UnmarshalCBOR(b))
		return s
	}
	signedBy := map[common.Blake2b224]bool{key1: true}
	testCases := []struct {
		n        int64
		noSigner bool
		oneSign  bool
	}{
		{n: -1, noSigner: true, oneSign: true},
		{n: 0, noSigner: true, oneSign: true},
		{n: 1, noSigner: false, oneSign: true},
		{n: 2, noSigner: false, oneSign: false},
	}
	for _, tc := range testCases {
		scriptCbor, err := cbor.Encode(common.NativeScriptNofK{
			Type:    3,
			N:       tc.n,
			Scripts: []common.NativeScript{pubkey(key1), pubkey(key2)},
		})
		require.NoError(t, err)
		var script common.NativeScript
		require.NoError(t, script.UnmarshalCBOR(scriptCbor), "n=%d", tc.n)
		nofk, ok := script.Item().(*common.NativeScriptNofK)
		require.True(t, ok)
		require.Equal(t, tc.n, nofk.N)
		reencoded, err := cbor.Encode(&script)
		require.NoError(t, err)
		require.Equal(t, scriptCbor, reencoded, "n=%d", tc.n)
		require.Equal(
			t,
			tc.noSigner,
			script.Evaluate(0, 0, 0, nil),
			"n=%d",
			tc.n,
		)
		require.Equal(
			t,
			tc.oneSign,
			script.Evaluate(0, 0, 0, signedBy),
			"n=%d",
			tc.n,
		)
	}
}

// The reference ledger reads script bytes, and the hashes of a native script,
// with decodeBytes, which accepts only a definite-length byte string. A script
// reference therefore refuses a chunked one inside its tag 24 payload.
func TestScriptRefRejectsChunkedScriptBytes(t *testing.T) {
	t.Parallel()
	body := []byte{0x01, 0x02, 0x03, 0x04}
	hash := bytes.Repeat([]byte{0xab}, common.Blake2b224Size)
	definite := func(b []byte) []byte {
		head := []byte{0x58, byte(len(b))}
		if len(b) < 24 {
			head = []byte{0x40 + byte(len(b))}
		}
		return append(head, b...)
	}
	chunked := func(b []byte) []byte {
		half := len(b) / 2
		out := []byte{0x5f}
		out = append(out, definite(b[:half])...)
		out = append(out, definite(b[half:])...)
		return append(out, 0xff)
	}
	// payload wraps [scriptType, script] in the tag 24 byte string.
	payload := func(scriptType byte, script []byte) []byte {
		inner := append([]byte{0x82, scriptType}, script...)
		return append(
			[]byte{0xd8, 0x18, 0x58, byte(len(inner))},
			inner...,
		)
	}
	pubkey := func(h []byte) []byte {
		return append([]byte{0x82, 0x00}, h...)
	}
	cases := map[string]func(encode func([]byte) []byte) []byte{
		"native script key hash": func(e func([]byte) []byte) []byte {
			return payload(0, pubkey(e(hash)))
		},
		"native script key hash nested in all": func(
			e func([]byte) []byte,
		) []byte {
			return payload(0, append([]byte{0x82, 0x01, 0x81}, pubkey(e(hash))...))
		},
		"plutus v1 script": func(e func([]byte) []byte) []byte {
			return payload(1, e(body))
		},
		"plutus v2 script": func(e func([]byte) []byte) []byte {
			return payload(2, e(body))
		},
		"plutus v3 script": func(e func([]byte) []byte) []byte {
			return payload(3, e(body))
		},
		"plutus v4 script": func(e func([]byte) []byte) []byte {
			return payload(4, e(body))
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var ok common.ScriptRef
			require.NoError(t, ok.UnmarshalCBOR(build(definite)))

			var bad common.ScriptRef
			err := bad.UnmarshalCBOR(build(chunked))
			require.ErrorContains(t, err, "definite-length")
		})
	}
}
