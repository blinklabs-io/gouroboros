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

package pqcrypto

import (
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/kes"
)

// KESSchemeOf returns the KES scheme an algorithm identifier names, and false
// when the identifier is not a KES scheme.
func KESSchemeOf(alg AlgID) (kes.SumScheme, bool) {
	switch alg { //nolint:exhaustive // every other identifier is not a KES scheme
	case AlgSum6KESFNDSA512:
		return kes.Sum6FNDSA512, true
	case AlgHashedCompactSum6KESFNDSA512:
		return kes.HashedCompactSum6FNDSA512, true
	case AlgSum6KESMLDSA44:
		return kes.Sum6MLDSA44, true
	case AlgHashedCompactSum6KESMLDSA44:
		return kes.HashedCompactSum6MLDSA44, true
	default:
		return kes.SumScheme{}, false
	}
}

// KESAlgorithmOf returns the identifier of the scheme a KES secret key
// belongs to.
func KESAlgorithmOf(sk *kes.SumSecretKey) (AlgID, error) {
	scheme := sk.Scheme()
	for _, alg := range []AlgID{
		AlgSum6KESFNDSA512, AlgHashedCompactSum6KESFNDSA512,
		AlgSum6KESMLDSA44, AlgHashedCompactSum6KESMLDSA44,
	} {
		if known, _ := KESSchemeOf(alg); known == scheme {
			return alg, nil
		}
	}
	return 0, errors.New("pqcrypto: KES key belongs to an unsupported scheme")
}

// IsKESSignatureObject reports whether b is a well-formed signature object of
// any KES scheme.
func IsKESSignatureObject(b []byte) bool {
	obj, err := DecodeAs(b, KindSignature)
	if err != nil {
		return false
	}
	_, ok := KESSchemeOf(obj.Alg)
	return ok
}

// KESSignObject signs msg at period with a KES key and returns the signature
// as a versioned object naming the key's scheme.
func KESSignObject(sk *kes.SumSecretKey, period uint64, msg []byte) ([]byte, error) {
	alg, err := KESAlgorithmOf(sk)
	if err != nil {
		return nil, err
	}
	scheme, _ := KESSchemeOf(alg)
	sig, err := scheme.Sign(sk, period, msg)
	if err != nil {
		return nil, err
	}
	return Encode(alg, KindSignature, sig)
}

// KESVerifyObject verifies a KES signature object against the raw 32-byte
// root verification key an operational certificate carries. The root key
// stays raw because the opcert binds it under the cold key's signature, and
// the signature object names the scheme. A caller that enforces a network's
// scheme compares the object's algorithm with Config.KESAlgorithm first.
func KESVerifyObject(vk []byte, period uint64, msg, sigObj []byte) (bool, error) {
	sig, err := DecodeAs(sigObj, KindSignature)
	if err != nil {
		return false, err
	}
	scheme, ok := KESSchemeOf(sig.Alg)
	if !ok {
		return false, fmt.Errorf("%w: %s is not a KES scheme", ErrMalformed, sig.Alg)
	}
	return scheme.Verify(vk, period, msg, sig.Body), nil
}
