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

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// betaViaWire re-decodes a v1alpha message as the wire-compatible v1beta
// message. It is the oracle for conversions that must not change any field.
func betaViaWire[T proto.Message](t *testing.T, src proto.Message, dst T) T {
	t.Helper()
	raw, err := proto.Marshal(src)
	require.NoError(t, err)
	require.NoError(t, proto.Unmarshal(raw, dst))
	return dst
}

// requireNoUnknownFields fails when a message, or any message it holds,
// carries fields its schema does not define.
func requireNoUnknownFields(t *testing.T, m proto.Message) {
	t.Helper()
	var walk func(protoreflect.Message)
	walk = func(msg protoreflect.Message) {
		require.Empty(
			t,
			msg.GetUnknown(),
			"unknown fields in %s",
			msg.Descriptor().FullName(),
		)
		msg.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			switch {
			case fd.IsMap() || fd.Message() == nil:
			case fd.IsList():
				for i := range v.List().Len() {
					walk(v.List().Get(i).Message())
				}
			default:
				walk(v.Message())
			}
			return true
		})
	}
	walk(m.ProtoReflect())
}

func TestUtxorpcV1BetaMatchesV1AlphaCertificates(t *testing.T) {
	t.Parallel()
	certs := utxorpcTestCertificates()
	require.Len(t, certs, 19)
	for name, cert := range certs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			alpha, ok := cert.(CertificateUtxorpcV1Alpha)
			require.True(t, ok)
			old, err := alpha.UtxorpcV1Alpha()
			require.NoError(t, err)
			want := betaViaWire(t, old, &v1beta.Certificate{})
			conv, ok := cert.(CertificateUtxorpcV1Beta)
			require.True(t, ok, "certificate lacks CertificateUtxorpcV1Beta")
			got, err := conv.UtxorpcV1Beta()
			require.NoError(t, err)
			require.True(t, proto.Equal(want, got))
			require.NotNil(t, got.GetCertificate())
			requireNoUnknownFields(t, got)
		})
	}
}

func TestUtxorpcV1BetaPoolRegistrationOmitsBlsKey(t *testing.T) {
	t.Parallel()
	cert := testPoolRegistrationCertificate(
		testGenesisRat(big.NewInt(1), big.NewInt(2)),
	)
	without, err := cert.UtxorpcV1Beta()
	require.NoError(t, err)
	cert.LeiosKey = &LeiosKey{
		PublicKey:       bytes.Repeat([]byte{0xe1}, LeiosBlsPublicKeySize),
		PossessionProof: bytes.Repeat([]byte{0xe2}, LeiosBlsPossessionProofSize),
	}
	with, err := cert.UtxorpcV1Beta()
	require.NoError(t, err)
	// v1beta has no field for the key: the message is the same.
	require.True(t, proto.Equal(without, with))
	requireNoUnknownFields(t, with)
}

func TestUtxorpcV1BetaCredentialDrepMetadataAndRelay(t *testing.T) {
	t.Parallel()
	for _, credType := range []uint{
		CredentialTypeAddrKeyHash,
		CredentialTypeScriptHash,
	} {
		cred := &Credential{CredType: credType, Credential: Blake2b224{0x33}}
		old, err := cred.UtxorpcV1Alpha()
		require.NoError(t, err)
		got, err := cred.UtxorpcV1Beta()
		require.NoError(t, err)
		require.True(
			t,
			proto.Equal(betaViaWire(t, old, &v1beta.StakeCredential{}), got),
		)
		require.Equal(t, cred.Credential.Bytes(), append(
			got.GetAddrKeyHash(),
			got.GetScriptHash()...,
		))
	}
	for _, d := range []*Drep{
		{Type: DrepTypeAddrKeyHash, Credential: bytes.Repeat([]byte{1}, 28)},
		{Type: DrepTypeScriptHash, Credential: bytes.Repeat([]byte{2}, 28)},
		{Type: DrepTypeAbstain},
		{Type: DrepTypeNoConfidence},
	} {
		old, err := d.UtxorpcV1Alpha()
		require.NoError(t, err)
		got, err := d.UtxorpcV1Beta()
		require.NoError(t, err)
		require.True(t, proto.Equal(betaViaWire(t, old, &v1beta.DRep{}), got))
		requireNoUnknownFields(t, got)
	}
	_, err := (&Drep{Type: 99}).UtxorpcV1Beta()
	require.Error(t, err)

	metadata := &PoolMetadata{
		Url:  "https://example.com/pool.json",
		Hash: PoolMetadataHash{0x44},
	}
	oldMeta, err := metadata.UtxorpcV1Alpha()
	require.NoError(t, err)
	gotMeta, err := metadata.UtxorpcV1Beta()
	require.NoError(t, err)
	require.True(
		t,
		proto.Equal(betaViaWire(t, oldMeta, &v1beta.PoolMetadata{}), gotMeta),
	)
	require.Equal(t, metadata.Url, gotMeta.GetUrl())
	require.Equal(t, []byte(metadata.Hash), gotMeta.GetHash())
	var nilMeta *PoolMetadata
	gotNil, err := nilMeta.UtxorpcV1Beta()
	require.NoError(t, err)
	require.Nil(t, gotNil)
	_, err = (&PoolMetadata{Url: string(make([]byte, 500))}).UtxorpcV1Beta()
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
		got, err := relay.UtxorpcV1Beta()
		require.NoError(t, err)
		require.True(t, proto.Equal(betaViaWire(t, old, &v1beta.Relay{}), got))
		requireNoUnknownFields(t, got)
	}
	badIPv6 := net.IP{1, 2, 3}
	_, err = PoolRelay{
		Type: PoolRelayTypeSingleHostAddress,
		Ipv6: &badIPv6,
	}.UtxorpcV1Beta()
	require.Error(t, err)
}

// The stubs implement one UtxorpcV1Beta extension with a fixed result, so a
// dispatcher that reaches the method returns the stub's own message.
type stubBetaBlock struct {
	Block
	res *v1beta.Block
}

func (s stubBetaBlock) UtxorpcV1Beta() (*v1beta.Block, error) {
	return s.res, nil
}

type stubBetaTx struct {
	Transaction
	res *v1beta.Tx
	err error
}

func (s stubBetaTx) UtxorpcV1Beta() (*v1beta.Tx, error) { return s.res, s.err }

type stubBetaOutput struct {
	TransactionOutput
	res *v1beta.TxOutput
}

func (s stubBetaOutput) UtxorpcV1Beta() (*v1beta.TxOutput, error) {
	return s.res, nil
}

type stubBetaParams struct {
	ProtocolParameters
	res *v1beta.PParams
}

func (s stubBetaParams) UtxorpcV1Beta() (*v1beta.PParams, error) {
	return s.res, nil
}

type stubBetaCert struct {
	Certificate
	res *v1beta.Certificate
}

func (s stubBetaCert) UtxorpcV1Beta() (*v1beta.Certificate, error) {
	return s.res, nil
}

func TestConvertToUtxorpcV1BetaUsesTheMethod(t *testing.T) {
	t.Parallel()
	block := &v1beta.Block{Header: &v1beta.BlockHeader{Slot: 9}}
	got, err := ConvertBlockToUtxorpcV1Beta(stubBetaBlock{res: block})
	require.NoError(t, err)
	require.Same(t, block, got)

	tx := &v1beta.Tx{Successful: true}
	gotTx, err := ConvertTransactionToUtxorpcV1Beta(stubBetaTx{res: tx})
	require.NoError(t, err)
	require.Same(t, tx, gotTx)
	_, err = ConvertTransactionToUtxorpcV1Beta(
		stubBetaTx{err: errors.New("method failure")},
	)
	require.EqualError(t, err, "method failure")

	out := &v1beta.TxOutput{Address: []byte{1}}
	gotOut, err := ConvertTransactionOutputToUtxorpcV1Beta(
		stubBetaOutput{res: out},
	)
	require.NoError(t, err)
	require.Same(t, out, gotOut)

	params := &v1beta.PParams{MaxTxSize: 7}
	gotParams, err := ConvertProtocolParametersToUtxorpcV1Beta(
		stubBetaParams{res: params},
	)
	require.NoError(t, err)
	require.Same(t, params, gotParams)

	cert := &v1beta.Certificate{
		Certificate: &v1beta.Certificate_PoolRetirement{
			PoolRetirement: &v1beta.PoolRetirementCert{Epoch: 3},
		},
	}
	gotCert, err := convertCertificateToUtxorpcV1Beta(stubBetaCert{res: cert})
	require.NoError(t, err)
	require.Same(t, cert, gotCert)
}

// A value without the method converts through the builder, here the v1alpha
// form of the parameters.
func TestConvertToUtxorpcV1BetaFallsBackWithoutTheMethod(t *testing.T) {
	t.Parallel()
	got, err := ConvertProtocolParametersToUtxorpcV1Beta(
		stubAlphaParams{res: &v1alpha.PParams{MaxTxSize: 7}},
	)
	require.NoError(t, err)
	require.Equal(t, uint64(7), got.GetMaxTxSize())
}

type stubAlphaParams struct {
	ProtocolParameters
	res *v1alpha.PParams
}

func (s stubAlphaParams) UtxorpcV1Alpha() (*v1alpha.PParams, error) {
	return s.res, nil
}

// A certificate converts with its UtxorpcV1Beta method when it has one, through
// its UtxorpcV1Alpha method when it only has that, and through the legacy
// Utxorpc method otherwise.
func TestConvertCertificateToUtxorpcV1BetaBranches(t *testing.T) {
	t.Parallel()
	alpha := &v1alpha.Certificate{
		Certificate: &v1alpha.Certificate_PoolRetirement{
			PoolRetirement: &v1alpha.PoolRetirementCert{
				PoolKeyhash: []byte{1},
				Epoch:       3,
			},
		},
	}
	want := betaViaWire(t, alpha, &v1beta.Certificate{})
	got, err := convertCertificateToUtxorpcV1Beta(alphaOnlyCert{res: alpha})
	require.NoError(t, err)
	require.True(t, proto.Equal(want, got))
	got, err = convertCertificateToUtxorpcV1Beta(legacyOnlyCert{res: alpha})
	require.NoError(t, err)
	require.True(t, proto.Equal(want, got))
	_, err = convertCertificateToUtxorpcV1Beta(
		legacyOnlyCert{err: errors.New("legacy failure")},
	)
	require.EqualError(t, err, "legacy failure")
}

func TestRedeemerPurposeToUtxorpcV1Beta(t *testing.T) {
	t.Parallel()
	for tag, want := range map[RedeemerTag]v1beta.RedeemerPurpose{
		RedeemerTagSpend:     v1beta.RedeemerPurpose_REDEEMER_PURPOSE_SPEND,
		RedeemerTagMint:      v1beta.RedeemerPurpose_REDEEMER_PURPOSE_MINT,
		RedeemerTagCert:      v1beta.RedeemerPurpose_REDEEMER_PURPOSE_CERT,
		RedeemerTagReward:    v1beta.RedeemerPurpose_REDEEMER_PURPOSE_REWARD,
		RedeemerTagVoting:    v1beta.RedeemerPurpose_REDEEMER_PURPOSE_VOTE,
		RedeemerTagProposing: v1beta.RedeemerPurpose_REDEEMER_PURPOSE_PROPOSE,
	} {
		got, ok := redeemerPurposeToUtxorpcV1Beta(tag)
		require.True(t, ok, "tag %d", tag)
		require.Equal(t, want, got, "tag %d", tag)
	}
	// v1beta has no guard purpose.
	_, ok := redeemerPurposeToUtxorpcV1Beta(RedeemerTagGuarding)
	require.False(t, ok)
	_, ok = redeemerPurposeToUtxorpcV1Beta(RedeemerTag(200))
	require.False(t, ok)
}

// The v1alpha info action carries a number; v1beta's is an empty message.
func TestProposalsToUtxorpcV1BetaInfoAction(t *testing.T) {
	t.Parallel()
	old := []*v1alpha.GovernanceActionProposal{{
		Deposit: &v1alpha.BigInt{BigInt: &v1alpha.BigInt_Int{Int: 5}},
		GovAction: &v1alpha.GovernanceAction{
			GovernanceAction: &v1alpha.GovernanceAction_InfoAction{
				InfoAction: uint32(GovActionTypeInfo),
			},
		},
	}, {
		GovAction: &v1alpha.GovernanceAction{
			GovernanceAction: &v1alpha.GovernanceAction_NoConfidenceAction{
				NoConfidenceAction: &v1alpha.NoConfidenceAction{
					GovActionId: &v1alpha.GovernanceActionId{
						TransactionId:         bytes.Repeat([]byte{7}, 32),
						GovernanceActionIndex: 2,
					},
				},
			},
		},
	}}
	got, err := proposalsToUtxorpcV1Beta(old)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.NotNil(t, got[0].GetGovAction().GetInfoAction())
	require.Equal(t, int64(5), got[0].GetDeposit().GetInt())
	noConfidence := got[1].GetGovAction().GetNoConfidenceAction()
	require.NotNil(t, noConfidence)
	require.Equal(t, uint32(2), noConfidence.GetGovActionId().GetGovernanceActionIndex())
	for _, p := range got {
		requireNoUnknownFields(t, p)
	}
}

// A minted quantity moves from Asset.mint_coin to Asset.quantity, negative
// when burning.
func TestMintToUtxorpcV1Beta(t *testing.T) {
	t.Parallel()
	policy := Blake2b224{0x91}
	mint := NewMultiAsset[MultiAssetTypeMint](
		map[Blake2b224]map[cbor.ByteString]*big.Int{
			policy: {
				cbor.NewByteString([]byte("burn")): big.NewInt(-5),
				cbor.NewByteString([]byte("mint")): big.NewInt(7),
				cbor.NewByteString([]byte("huge")): new(big.Int).Lsh(
					big.NewInt(1),
					100,
				),
			},
		},
	)
	got, err := mintToUtxorpcV1Beta(&mint)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, policy.Bytes(), got[0].GetPolicyId())
	quantities := map[string]*v1beta.BigInt{}
	for _, a := range got[0].GetAssets() {
		quantities[string(a.GetName())] = a.GetQuantity()
	}
	require.Equal(t, int64(-5), quantities["burn"].GetInt())
	require.Equal(t, int64(7), quantities["mint"].GetInt())
	require.NotNil(t, quantities["huge"].GetBigUInt())
	requireNoUnknownFields(t, got[0])
	none, err := mintToUtxorpcV1Beta(nil)
	require.NoError(t, err)
	require.Nil(t, none)
}
