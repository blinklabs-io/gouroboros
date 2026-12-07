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
	"bytes"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A hash type whose String method already returns hex is hex-encoded a
// second time by %x, which then prints the hex digits' ASCII codes. Each
// message must carry the hash in its single hex form.
func TestErrorsPrintHashesOnce(t *testing.T) {
	h224 := NewBlake2b224(bytes.Repeat([]byte{0x8f}, 28))
	h256 := NewBlake2b256(bytes.Repeat([]byte{0x11}, 32))
	other256 := NewBlake2b256(bytes.Repeat([]byte{0x22}, 32))
	hex224 := hex.EncodeToString(h224[:])
	hex256 := hex.EncodeToString(h256[:])
	hexOther := hex.EncodeToString(other256[:])

	manyOwners := make([]AddrKeyHash, 0, 10)
	for i := range 9 {
		manyOwners = append(
			manyOwners,
			NewBlake2b224(bytes.Repeat([]byte{byte(i + 1)}, 28)),
		)
	}
	manyOwners = append(manyOwners, h224)
	manyOwners[0] = h224
	poolOwnersErr := func(owners []AddrKeyHash) error {
		return ValidatePoolRegistrationOwners([]CertificateWrapper{{
			Certificate: &PoolRegistrationCertificate{PoolOwners: owners},
		}})
	}

	cred := Credential{
		CredType:   CredentialTypeAddrKeyHash,
		Credential: h224,
	}
	committee := &UpdateCommitteeGovAction{
		Credentials: []Credential{cred, cred},
		CredEpochs:  map[*Credential]uint64{},
		Quorum:      cbor.Rat{Rat: big.NewRat(1, 2)},
	}

	cases := []struct {
		name string
		err  error
		want []string
	}{
		{
			"MissingRequiredVKeyWitnessForSignerError",
			MissingRequiredVKeyWitnessForSignerError{Signer: h224},
			[]string{hex224},
		},
		{
			"MissingTransactionMetadataError",
			MissingTransactionMetadataError{Hash: h256},
			[]string{hex256},
		},
		{
			"MissingTransactionAuxiliaryDataHashError",
			MissingTransactionAuxiliaryDataHashError{Hash: h256},
			[]string{hex256},
		},
		{
			"ConflictingMetadataHashError",
			ConflictingMetadataHashError{Supplied: h256, Expected: other256},
			[]string{hex256, hexOther},
		},
		{
			"duplicate pool owner",
			poolOwnersErr([]AddrKeyHash{h224, h224}),
			[]string{hex224},
		},
		{
			"duplicate pool owner among many",
			poolOwnersErr(manyOwners),
			[]string{hex224},
		},
		{
			"duplicate committee removal",
			committee.Validate(),
			[]string{hex224},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Error(t, tc.err)
			msg := tc.err.Error()
			for _, want := range tc.want {
				assert.Contains(t, msg, want)
				assert.NotContains(t, msg, hex.EncodeToString([]byte(want)))
			}
		})
	}
}
