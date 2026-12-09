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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

const oversizedArrayElements = 60000

// oversizedArrayAllocLimit is far below one allocation per element, so a
// decoder that copies every element of an oversized array before refusing its
// length exceeds it.
const oversizedArrayAllocLimit = 1000

// oversizedArray returns an array whose first element is first and whose
// remaining elements are zero, in definite or indefinite form.
func oversizedArray(first byte, indefinite bool) []byte {
	var out []byte
	if indefinite {
		out = append(out, 0x9f)
	} else {
		out = append(out, 0x99, 0xea, 0x60)
	}
	out = append(out, first)
	out = append(out, make([]byte, oversizedArrayElements-1)...)
	if indefinite {
		out = append(out, 0xff)
	}
	return out
}

// Not t.Parallel: testing.AllocsPerRun counts allocations process-wide.
func TestOversizedArraysAreRefusedBeforeCopyingElements(t *testing.T) {
	decoders := []struct {
		name   string
		first  byte
		decode func([]byte) error
	}{
		{
			name:  "certificate wrapper",
			first: byte(CertificateTypeStakeRegistration),
			decode: func(data []byte) error {
				var c CertificateWrapper
				return c.UnmarshalCBOR(data)
			},
		},
		{
			name:  "registration certificate",
			first: byte(CertificateTypeRegistration),
			decode: func(data []byte) error {
				var c RegistrationCertificate
				return c.UnmarshalCBOR(data)
			},
		},
		{
			name:  "pool registration certificate",
			first: byte(CertificateTypePoolRegistration),
			decode: func(data []byte) error {
				var c PoolRegistrationCertificate
				return c.UnmarshalCBOR(data)
			},
		},
		{
			name:  "single host address relay",
			first: byte(PoolRelayTypeSingleHostAddress),
			decode: func(data []byte) error {
				var r PoolRelay
				return r.UnmarshalCBOR(data)
			},
		},
		{
			name:  "single host name relay",
			first: byte(PoolRelayTypeSingleHostName),
			decode: func(data []byte) error {
				var r PoolRelay
				return r.UnmarshalCBOR(data)
			},
		},
		{
			name:  "voter",
			first: byte(VoterTypeConstitutionalCommitteeHotKeyHash),
			decode: func(data []byte) error {
				var v Voter
				return v.UnmarshalCBOR(data)
			},
		},
	}
	for _, d := range decoders {
		for _, indefinite := range []bool{false, true} {
			name := d.name + "/definite"
			if indefinite {
				name = d.name + "/indefinite"
			}
			t.Run(name, func(t *testing.T) {
				data := oversizedArray(d.first, indefinite)
				require.NoError(t, cbor.ValidateExact(data))
				require.Error(t, d.decode(data))
				allocs := testing.AllocsPerRun(3, func() {
					_ = d.decode(data)
				})
				require.Less(t, allocs, float64(oversizedArrayAllocLimit))
			})
		}
	}
}
