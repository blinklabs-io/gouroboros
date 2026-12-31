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

package consensus

import (
	"crypto/ed25519"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func BenchmarkValidateOpCertSignature(b *testing.B) {
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	hotKey := make([]byte, 32)
	input := &ValidateHeaderInput{
		IssuerVkey:           publicKey,
		OpCertHotVkey:        hotKey,
		OpCertSequenceNumber: 3,
		OpCertKesPeriod:      10,
		OpCertSignature: ed25519.Sign(privateKey,
			common.OpCertSignableBytes(hotKey, 3, 10)),
	}
	validator := &HeaderValidator{}
	b.ReportAllocs()
	for b.Loop() {
		if err := validator.validateOpCertSignature(input); err != nil {
			b.Fatal(err)
		}
	}
}
