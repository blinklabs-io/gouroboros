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

	"github.com/stretchr/testify/require"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	"google.golang.org/protobuf/proto"
)

func TestUtxorpcAliasMatchesV1AlphaCertificates(t *testing.T) {
	t.Parallel()
	for name, cert := range utxorpcTestCertificates() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conv, ok := cert.(CertificateUtxorpcV1Alpha)
			require.True(t, ok, "certificate lacks CertificateUtxorpcV1Alpha")
			want, err := conv.UtxorpcV1Alpha()
			require.NoError(t, err)
			require.NotNil(t, want)
			got, err := cert.Utxorpc()
			require.NoError(t, err)
			require.True(t, proto.Equal(want, got))
		})
	}
}

func TestUtxorpcAliasMatchesV1AlphaCredentialAndDrep(t *testing.T) {
	t.Parallel()
	cred := &Credential{
		CredType:   CredentialTypeScriptHash,
		Credential: Blake2b224{0x33},
	}
	wantCred, err := cred.UtxorpcV1Alpha()
	require.NoError(t, err)
	gotCred, err := cred.Utxorpc()
	require.NoError(t, err)
	require.True(t, proto.Equal(wantCred, gotCred))

	drep := &Drep{Type: DrepTypeNoConfidence}
	wantDrep, err := drep.UtxorpcV1Alpha()
	require.NoError(t, err)
	gotDrep, err := drep.Utxorpc()
	require.NoError(t, err)
	require.True(t, proto.Equal(wantDrep, gotDrep))
}

// legacyOnlyTransaction models an external Transaction implementation that
// predates UtxorpcV1Alpha: embedding the interface exposes only the methods
// declared on Transaction.
type legacyOnlyTransaction struct {
	Transaction
	result *utxorpc.Tx
	err    error
}

func (l legacyOnlyTransaction) Utxorpc() (*utxorpc.Tx, error) {
	return l.result, l.err
}

type legacyOnlyOutput struct {
	TransactionOutput
	result *utxorpc.TxOutput
}

func (l legacyOnlyOutput) Utxorpc() (*utxorpc.TxOutput, error) {
	return l.result, nil
}

func TestConvertToUtxorpcV1AlphaFallsBackToLegacyMethod(t *testing.T) {
	t.Parallel()
	want := &utxorpc.Tx{Fee: ToUtxorpcBigInt(5)}
	tx := legacyOnlyTransaction{result: want}
	_, isExt := any(tx).(TransactionUtxorpcV1Alpha)
	require.False(t, isExt)
	got, err := ConvertTransactionToUtxorpcV1Alpha(tx)
	require.NoError(t, err)
	require.Same(t, want, got)

	failing := legacyOnlyTransaction{err: errors.New("legacy failure")}
	_, err = ConvertTransactionToUtxorpcV1Alpha(failing)
	require.EqualError(t, err, "legacy failure")

	wantOut := &utxorpc.TxOutput{Coin: ToUtxorpcBigInt(7)}
	gotOut, err := ConvertTransactionOutputToUtxorpcV1Alpha(
		legacyOnlyOutput{result: wantOut},
	)
	require.NoError(t, err)
	require.Same(t, wantOut, gotOut)
}
