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
	"encoding/hex"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// A plain integer reads null as zero, so a certificate with a null in a
// required position, such as a deposit, must be refused explicitly. Only the
// anchor of a DRep or committee certificate, and the metadata of a pool
// registration, are optional.
func TestCertificateWrapperNullElements(t *testing.T) {
	t.Parallel()
	for _, tc := range certificateNullElementCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wire, err := hex.DecodeString(tc.wire)
			require.NoError(t, err)
			var certificate common.CertificateWrapper
			_, err = cbor.Decode(wire, &certificate)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}

// Each certificate type is exported with its own decoder, so a certificate
// decoded directly, without CertificateWrapper, is held to the same rules.
func TestCertificateNullElementsDirectDecode(t *testing.T) {
	t.Parallel()
	for _, tc := range certificateNullElementCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wire, err := hex.DecodeString(tc.wire)
			require.NoError(t, err)
			certType, err := cbor.DecodeIdFromList(wire)
			require.NoError(t, err)
			var certificate common.Certificate
			switch common.CertificateType(certType) {
			case common.CertificateTypeRegistration:
				certificate = &common.RegistrationCertificate{}
			case common.CertificateTypeStakeVoteRegistrationDelegation:
				certificate = &common.StakeVoteRegistrationDelegationCertificate{}
			case common.CertificateTypePoolRetirement:
				certificate = &common.PoolRetirementCertificate{}
			case common.CertificateTypeRegistrationDrep:
				certificate = &common.RegistrationDrepCertificate{}
			case common.CertificateTypePoolRegistration:
				certificate = &common.PoolRegistrationCertificate{}
			case common.CertificateTypeUpdateDrep:
				certificate = &common.UpdateDrepCertificate{}
			case common.CertificateTypeResignCommitteeCold:
				certificate = &common.ResignCommitteeColdCertificate{}
			default:
				t.Fatalf("no concrete type for certificate type %d", certType)
			}
			_, err = cbor.Decode(wire, certificate)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}

type certificateNullElementCase struct {
	name  string
	wire  string
	valid bool
}

func certificateNullElementCases() []certificateNullElementCase {
	credential := "820058" + "1c" + strings.Repeat("11", 28)
	hash := "581c" + strings.Repeat("22", 28)
	anchor := "82" + "6968747470733a2f2f78" + "5820" + strings.Repeat("33", 32)
	poolPrefix := "8a03" + hash + "5820" + strings.Repeat("44", 32)
	poolSuffix := "d81e82011864" + "581de1" + strings.Repeat("55", 28) + "80"
	pool := func(pledge, cost, relays string) string {
		return poolPrefix + pledge + cost + poolSuffix + relays + "f6"
	}
	return []certificateNullElementCase{
		{"registration", "8307" + credential + "01", true},
		{"registration null deposit", "8307" + credential + "f6", false},
		{
			"stake vote registration delegation null deposit",
			"850d" + credential + hash + "8103" + "f6",
			false,
		},
		{
			"stake vote registration delegation",
			"850d" + credential + hash + "8103" + "01",
			true,
		},
		{"pool retirement null epoch", "8304" + hash + "f6", false},
		{"registration undefined deposit", "8307" + credential + "f7", false},
		{"drep registration", "8410" + credential + "01" + "f6", true},
		{"drep registration anchor", "8410" + credential + "01" + anchor, true},
		{
			"drep registration null deposit",
			"8410" + credential + "f6" + "f6",
			false,
		},
		{
			"drep registration undefined anchor",
			"8410" + credential + "01" + "f7",
			false,
		},
		{"pool registration", pool("01", "02", "80"), true},
		{"pool registration null pledge", pool("f6", "02", "80"), false},
		{"pool registration null cost", pool("01", "f6", "80"), false},
		{
			"pool registration relay null port",
			pool("01", "02", "81"+"8400f6"+"44"+"7f000001"+"f6"),
			true,
		},
		{
			"pool registration relay undefined port",
			pool("01", "02", "81"+"8400f7"+"44"+"7f000001"+"f6"),
			false,
		},
		{
			"pool registration host name relay undefined port",
			pool("01", "02", "81"+"8301f7"+"6161"),
			false,
		},
		{"drep update null anchor", "8312" + credential + "f6", true},
		{"drep update undefined anchor", "8312" + credential + "f7", false},
		{"committee resignation null anchor", "830f" + credential + "f6", true},
		{
			"committee resignation undefined anchor",
			"830f" + credential + "f7",
			false,
		},
	}
}
