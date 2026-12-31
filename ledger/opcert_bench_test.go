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

package ledger

import (
	"crypto/ed25519"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func BenchmarkVerifyOpCertSignature(b *testing.B) {
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	hotKey := make([]byte, 32)
	opCert := &OpCert{
		KesVkey:     hotKey,
		IssueNumber: 3,
		KesPeriod:   10,
		ColdSignature: ed25519.Sign(privateKey,
			common.OpCertSignableBytes(hotKey, 3, 10)),
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := VerifyOpCertSignature(opCert, publicKey); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCreateOpCert(b *testing.B) {
	_, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	hotKey := make([]byte, 32)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := CreateOpCert(hotKey, 3, 10, privateKey); err != nil {
			b.Fatal(err)
		}
	}
}
