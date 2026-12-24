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

package peras

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func rep(b byte, n int) string {
	return hex.EncodeToString(bytes.Repeat([]byte{b}, n))
}

const hashHex = "000102030405060708090a0b0c0d0e0f" +
	"101112131415161718191a1b1c1d1e1f"

// Expected encodings are written out by hand from the V1 CDDL, not produced
// by the encoder under test.
func TestCertificateDecodeAndEncodeKnownBytes(t *testing.T) {
	t.Parallel()
	sig := rep(0xaa, 48)
	proof := rep(0xbb, 48)
	cases := []struct {
		name    string
		hex     string
		want    Certificate
		persist int
	}{
		{
			name: "persistent voters",
			hex: "84" + "0c" + "81" + "82" + "1904d2" + "5820" + hashHex +
				"82" + "82" + "02" + "4107" + "9fff" +
				"5830" + sig,
			want: Certificate{
				RoundNo:      12,
				BoostedBlock: testBlock(),
				Voters:       Voters{Seats: []uint16{0, 1, 2}},
			},
		},
		{
			name: "non-persistent voter and origin",
			hex: "84" + "1a00010000" + "80" +
				"82" + "82" + "03" + "410d" + "9f" + "5830" + proof + "ff" +
				"5830" + sig,
			want: Certificate{
				RoundNo:      0x10000,
				BoostedBlock: BoostedBlock{IsOrigin: true},
				Voters: Voters{
					Seats:         []uint16{0, 2, 3},
					NonPersistent: []VRFOutput{filled(0xbb)},
				},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := mustHex(t, tc.hex)
			tc.want.Signature = filledSig(0xaa)
			got, err := DecodeCertificate(raw)
			require.NoError(t, err)
			assert.Equal(t, raw, got.Cbor())
			stored := got.Cbor()
			got.SetCbor(nil)
			assert.Equal(t, tc.want, *got)

			// Re-encoding the decoded fields reproduces the bytes.
			again, err := got.MarshalCBOR()
			require.NoError(t, err)
			assert.Equal(t, raw, again)
			assert.Equal(t, raw, stored)
		})
	}
}

func filled(b byte) VRFOutput {
	var v VRFOutput
	copy(v[:], bytes.Repeat([]byte{b}, SignatureSize))
	return v
}

func filledSig(b byte) [SignatureSize]byte { return filled(b) }

// A bitmap whose logical bound exceeds its highest seat decodes, keeps its
// original bytes, and re-encodes to the canonical, shorter form.
func TestCertificatePreservesNonCanonicalBytes(t *testing.T) {
	t.Parallel()
	raw := mustHex(t, "84"+"0c"+"80"+
		"82"+"82"+"09"+"420301"+"9fff"+"5830"+rep(0xaa, 48))
	cert, err := DecodeCertificate(raw)
	require.NoError(t, err)
	assert.Equal(t, []uint16{0, 1, 8}, cert.Voters.Seats)
	out, err := cert.MarshalCBOR()
	require.NoError(t, err)
	assert.Equal(t, raw, out)

	cert.SetCbor(nil)
	canonical, err := cert.MarshalCBOR()
	require.NoError(t, err)
	assert.NotEqual(t, raw, canonical)
	again, err := DecodeCertificate(canonical)
	require.NoError(t, err)
	assert.Equal(t, cert.Voters, again.Voters)
}

func TestCertificateRejectsMalformed(t *testing.T) {
	t.Parallel()
	sig := rep(0xaa, 48)
	base := func(voters string) string {
		return "84" + "0c" + "80" + voters + "5830" + sig
	}
	cases := map[string]string{
		"definite non-persistent list": base(
			"82" + "82" + "00" + "4101" + "80"),
		"empty bitmap": base("82" + "82" + "00" + "4100" + "9fff"),
		"bitmap size mismatch": base(
			"82" + "82" + "09" + "4101" + "9fff"),
		"more proofs than voters": base(
			"82" + "82" + "00" + "4101" + "9f" + "5830" + rep(1, 48) +
				"5830" + rep(2, 48) + "ff"),
		"short proof": base(
			"82" + "82" + "00" + "4101" + "9f" + "502f" + "ff"),
		"seat above 16 bits": base(
			"82" + "82" + "1a00010000" + "4101" + "9fff"),
		"trailing bytes": base("82"+"82"+"00"+"4101"+"9fff") + "00",
		"short signature": "84" + "0c" + "80" +
			"82" + "82" + "00" + "4101" + "9fff" + "4100",
		"wrong arity": "83" + "0c" + "80" + "80",
		"origin with two elements": "84" + "0c" + "82" + "00" + "00" +
			"82" + "82" + "00" + "4101" + "9fff" + "5830" + sig,
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := DecodeCertificate(mustHex(t, h))
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrMalformedCertificate), err)
		})
	}
}
