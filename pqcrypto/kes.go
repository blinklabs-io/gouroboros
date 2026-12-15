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
	"fmt"

	"github.com/blinklabs-io/gouroboros/kes"
)

// KESSignObject signs msg at period with a Sum6KES-FN-DSA-512 key and returns
// the signature as a versioned object.
func KESSignObject(sk *kes.SumSecretKey, period uint64, msg []byte) ([]byte, error) {
	sig, err := kes.Sum6FNDSA512.Sign(sk, period, msg)
	if err != nil {
		return nil, err
	}
	return Encode(AlgSum6KESFNDSA512, KindSignature, sig)
}

// KESVerifyObject verifies a KES signature object against the raw 32-byte
// root verification key an operational certificate carries. The root key
// stays raw because the opcert binds it under the cold key's signature, and
// the signature object names the scheme.
func KESVerifyObject(vk []byte, period uint64, msg, sigObj []byte) (bool, error) {
	sig, err := DecodeAs(sigObj, KindSignature)
	if err != nil {
		return false, err
	}
	if sig.Alg != AlgSum6KESFNDSA512 {
		return false, fmt.Errorf("%w: %s is not a KES scheme", ErrMalformed, sig.Alg)
	}
	return kes.Sum6FNDSA512.Verify(vk, period, msg, sig.Body), nil
}
