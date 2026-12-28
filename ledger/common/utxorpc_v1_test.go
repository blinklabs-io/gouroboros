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
	"errors"
	"math/big"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	"google.golang.org/protobuf/proto"
)

// viaWire re-decodes a v1alpha message as the wire-compatible v1 message. It
// is the oracle for conversions that must not change any field.
func viaWire[T proto.Message](t *testing.T, src proto.Message, dst T) T {
	t.Helper()
	raw, err := proto.Marshal(src)
	require.NoError(t, err)
	require.NoError(t, proto.Unmarshal(raw, dst))
	return dst
}

func TestUtxorpcV1MatchesV1AlphaCertificates(t *testing.T) {
	t.Parallel()
	for name, cert := range utxorpcTestCertificates() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			alpha, ok := cert.(CertificateUtxorpcV1Alpha)
			require.True(t, ok)
			old, err := alpha.UtxorpcV1Alpha()
			require.NoError(t, err)
			want := viaWire(t, old, &v1.Certificate{})
			conv, ok := cert.(CertificateUtxorpcV1)
			require.True(t, ok, "certificate lacks CertificateUtxorpcV1")
			got, err := conv.UtxorpcV1()
			require.NoError(t, err)
			require.True(t, proto.Equal(want, got))
			require.NotNil(t, got.GetCertificate())
		})
	}
}

func TestUtxorpcV1PoolRegistrationBlsKey(t *testing.T) {
	t.Parallel()
	cert := testPoolRegistrationCertificate(
		testGenesisRat(big.NewInt(1), big.NewInt(2)),
	)
	cert.LeiosKey = &LeiosKey{
		PublicKey:       bytes.Repeat([]byte{0xe1}, LeiosBlsPublicKeySize),
		PossessionProof: bytes.Repeat([]byte{0xe2}, LeiosBlsPossessionProofSize),
	}
	got, err := cert.UtxorpcV1()
	require.NoError(t, err)
	key := got.GetPoolRegistration().GetBlsKey()
	require.NotNil(t, key)
	require.Equal(t, cert.LeiosKey.PublicKey, key.GetBlsPubkey())
	require.Equal(t, cert.LeiosKey.PossessionProof, key.GetBlsPossessionProof())
	// The message does not alias the ledger key.
	cert.LeiosKey.PublicKey[0] ^= 0xff
	require.NotEqual(t, cert.LeiosKey.PublicKey, key.GetBlsPubkey())

	// Without a key the v1alpha form carries over unchanged.
	cert.LeiosKey = nil
	got, err = cert.UtxorpcV1()
	require.NoError(t, err)
	require.Nil(t, got.GetPoolRegistration().GetBlsKey())
}

func TestUtxorpcV1CredentialDrepMetadataAndRelay(t *testing.T) {
	t.Parallel()
	for _, credType := range []uint{
		CredentialTypeAddrKeyHash,
		CredentialTypeScriptHash,
	} {
		cred := &Credential{CredType: credType, Credential: Blake2b224{0x33}}
		old, err := cred.UtxorpcV1Alpha()
		require.NoError(t, err)
		got, err := cred.UtxorpcV1()
		require.NoError(t, err)
		require.True(t, proto.Equal(viaWire(t, old, &v1.StakeCredential{}), got))
	}
	for _, d := range []*Drep{
		{Type: DrepTypeAddrKeyHash, Credential: bytes.Repeat([]byte{1}, 28)},
		{Type: DrepTypeScriptHash, Credential: bytes.Repeat([]byte{2}, 28)},
		{Type: DrepTypeAbstain},
		{Type: DrepTypeNoConfidence},
	} {
		old, err := d.UtxorpcV1Alpha()
		require.NoError(t, err)
		got, err := d.UtxorpcV1()
		require.NoError(t, err)
		require.True(t, proto.Equal(viaWire(t, old, &v1.DRep{}), got))
	}
	_, err := (&Drep{Type: 99}).UtxorpcV1()
	require.Error(t, err)

	metadata := &PoolMetadata{
		Url:  "https://example.com/pool.json",
		Hash: PoolMetadataHash{0x44},
	}
	oldMeta, err := metadata.UtxorpcV1Alpha()
	require.NoError(t, err)
	gotMeta, err := metadata.UtxorpcV1()
	require.NoError(t, err)
	require.True(t, proto.Equal(viaWire(t, oldMeta, &v1.PoolMetadata{}), gotMeta))
	require.Equal(t, metadata.Url, gotMeta.GetUrl())
	var nilMeta *PoolMetadata
	gotNil, err := nilMeta.UtxorpcV1()
	require.NoError(t, err)
	require.Nil(t, gotNil)
	_, err = (&PoolMetadata{Url: string(make([]byte, 500))}).UtxorpcV1()
	require.Error(t, err)

	port := uint32(3001)
	host := "relay.example.com"
	ipv4 := net.IPv4(10, 0, 0, 1).To4()
	for _, relay := range []PoolRelay{
		{Type: PoolRelayTypeSingleHostAddress, Port: &port, Ipv4: (*net.IP)(&ipv4)},
		{Type: PoolRelayTypeSingleHostName, Port: &port, Hostname: &host},
		{Type: PoolRelayTypeMultiHostName, Hostname: &host},
	} {
		old, err := relay.UtxorpcV1Alpha()
		require.NoError(t, err)
		got, err := relay.UtxorpcV1()
		require.NoError(t, err)
		require.True(t, proto.Equal(viaWire(t, old, &v1.Relay{}), got))
	}
	badIPv6 := net.IP{1, 2, 3}
	_, err = PoolRelay{
		Type: PoolRelayTypeSingleHostAddress,
		Ipv6: &badIPv6,
	}.UtxorpcV1()
	require.Error(t, err)
}

// stubV1 implements every UtxorpcV1 extension with fixed results, so a
// dispatcher that reaches the method returns the stub's own message.
type stubBlock struct {
	Block
	res *v1.Block
}

func (s stubBlock) UtxorpcV1() (*v1.Block, error) { return s.res, nil }

type stubTx struct {
	Transaction
	res *v1.Tx
	err error
}

func (s stubTx) UtxorpcV1() (*v1.Tx, error) { return s.res, s.err }

type stubOutput struct {
	TransactionOutput
	res *v1.TxOutput
}

func (s stubOutput) UtxorpcV1() (*v1.TxOutput, error) { return s.res, nil }

type stubParams struct {
	ProtocolParameters
	res *v1.PParams
}

func (s stubParams) UtxorpcV1() (*v1.PParams, error) { return s.res, nil }

func TestConvertToUtxorpcV1UsesTheMethod(t *testing.T) {
	t.Parallel()
	block := &v1.Block{Header: &v1.BlockHeader{Slot: 9}}
	got, err := ConvertBlockToUtxorpcV1(stubBlock{res: block})
	require.NoError(t, err)
	require.Same(t, block, got)

	tx := &v1.Tx{Successful: true}
	gotTx, err := ConvertTransactionToUtxorpcV1(stubTx{res: tx})
	require.NoError(t, err)
	require.Same(t, tx, gotTx)
	_, err = ConvertTransactionToUtxorpcV1(stubTx{err: errors.New("method failure")})
	require.EqualError(t, err, "method failure")

	out := &v1.TxOutput{Address: []byte{1}}
	gotOut, err := ConvertTransactionOutputToUtxorpcV1(stubOutput{res: out})
	require.NoError(t, err)
	require.Same(t, out, gotOut)

	params := &v1.PParams{MaxTxSize: 7}
	gotParams, err := ConvertProtocolParametersToUtxorpcV1(stubParams{res: params})
	require.NoError(t, err)
	require.Same(t, params, gotParams)
}

type alphaOnlyCert struct {
	Certificate
	res *v1alpha.Certificate
}

func (a alphaOnlyCert) UtxorpcV1Alpha() (*v1alpha.Certificate, error) {
	return a.res, nil
}

type legacyOnlyCert struct {
	Certificate
	res *v1alpha.Certificate
	err error
}

func (l legacyOnlyCert) Utxorpc() (*v1alpha.Certificate, error) {
	return l.res, l.err
}

// A certificate converts with its UtxorpcV1 method when it has one, through its
// UtxorpcV1Alpha method when it only has that, and through the legacy Utxorpc
// method otherwise.
func TestConvertCertificateToUtxorpcV1Branches(t *testing.T) {
	t.Parallel()
	pool := testPoolRegistrationCertificate(
		testGenesisRat(big.NewInt(1), big.NewInt(2)),
	)
	pool.LeiosKey = &LeiosKey{PublicKey: []byte{1}, PossessionProof: []byte{2}}
	// Only the method adds the BLS key, so the key shows which branch ran.
	got, err := convertCertificateToUtxorpcV1(&pool)
	require.NoError(t, err)
	require.NotNil(t, got.GetPoolRegistration().GetBlsKey())

	alpha := &v1alpha.Certificate{
		Certificate: &v1alpha.Certificate_PoolRetirement{
			PoolRetirement: &v1alpha.PoolRetirementCert{
				PoolKeyhash: []byte{1},
				Epoch:       3,
			},
		},
	}
	want := viaWire(t, alpha, &v1.Certificate{})
	got, err = convertCertificateToUtxorpcV1(alphaOnlyCert{res: alpha})
	require.NoError(t, err)
	require.True(t, proto.Equal(want, got))
	got, err = convertCertificateToUtxorpcV1(legacyOnlyCert{res: alpha})
	require.NoError(t, err)
	require.True(t, proto.Equal(want, got))
	_, err = convertCertificateToUtxorpcV1(
		legacyOnlyCert{err: errors.New("legacy failure")},
	)
	require.EqualError(t, err, "legacy failure")
}
