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
	"testing"
)

func valueFormRegistration(last byte) RegistrationCertificate {
	return RegistrationCertificate{
		CertType: uint(CertificateTypeRegistration),
		StakeCredential: Credential{
			CredType:   CredentialTypeAddrKeyHash,
			Credential: NewBlake2b224(append(make([]byte, 27), last)),
		},
		Amount: 2_000_000,
	}
}

func TestValidateCertificateSetValueFormCertificates(t *testing.T) {
	t.Parallel()
	wrap := func(c Certificate) CertificateWrapper {
		return CertificateWrapper{
			Type:        uint(CertificateTypeRegistration),
			Certificate: c,
		}
	}
	t.Run("distinct value forms accepted", func(t *testing.T) {
		t.Parallel()
		a, b := valueFormRegistration(1), valueFormRegistration(2)
		if err := ValidateCertificateSet(
			[]CertificateWrapper{wrap(a), wrap(b)},
		); err != nil {
			t.Fatalf("distinct value-form certificates rejected: %v", err)
		}
	})
	t.Run("repeated value form rejected", func(t *testing.T) {
		t.Parallel()
		a := valueFormRegistration(1)
		err := ValidateCertificateSet(
			[]CertificateWrapper{wrap(a), wrap(a)},
		)
		var dup DuplicateCertificateError
		if !errors.As(err, &dup) || dup.Index != 1 {
			t.Fatalf("want duplicate at index 1, got %v", err)
		}
	})
	t.Run("value and pointer form of one certificate rejected", func(t *testing.T) {
		t.Parallel()
		a := valueFormRegistration(1)
		err := ValidateCertificateSet(
			[]CertificateWrapper{wrap(a), wrap(&a)},
		)
		var dup DuplicateCertificateError
		if !errors.As(err, &dup) {
			t.Fatalf("want duplicate certificate error, got %v", err)
		}
	})
}

func TestCertificateSetRejectsTypedNilCertificates(t *testing.T) {
	t.Parallel()
	var typedNil *RegistrationCertificate
	valid := valueFormRegistration(1)
	wrapper := func(c Certificate) CertificateWrapper {
		return CertificateWrapper{
			Type:        uint(CertificateTypeRegistration),
			Certificate: c,
		}
	}
	t.Run("ValidateCertificateSet", func(t *testing.T) {
		t.Parallel()
		err := ValidateCertificateSet(
			[]CertificateWrapper{wrapper(&valid), wrapper(typedNil)},
		)
		if err == nil {
			t.Fatal("typed-nil certificate accepted")
		}
	})
	t.Run("CertificateLogicalKey", func(t *testing.T) {
		t.Parallel()
		if _, err := CertificateLogicalKey(typedNil); err == nil {
			t.Fatal("typed-nil certificate accepted")
		}
	})
}
