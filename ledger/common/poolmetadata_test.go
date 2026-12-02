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
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	common "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	"google.golang.org/protobuf/proto"
)

func TestPoolMetadataUtxorpcAbsent(t *testing.T) {
	var metadata *common.PoolMetadata
	require.NotPanics(t, func() {
		converted, err := metadata.Utxorpc()
		require.NoError(t, err)
		require.Nil(t, converted)
	})
}

func TestPoolRegistrationUtxorpcOptionalMetadata(t *testing.T) {
	for _, test := range []struct {
		name     string
		metadata *common.PoolMetadata
	}{
		{name: "absent"},
		{name: "present empty", metadata: &common.PoolMetadata{}},
		{name: "populated", metadata: &common.PoolMetadata{
			Url:  "https://example.com/pool.json",
			Hash: common.PoolMetadataHash{1, 2, 3},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cert := common.PoolRegistrationCertificate{
				Operator:     common.PoolKeyHash{0x22},
				Margin:       common.NewGenesisRat(0, 1),
				PoolMetadata: test.metadata,
			}
			require.NoError(t, cert.SetRewardAccountCredential(
				common.Credential{CredType: common.CredentialTypeAddrKeyHash},
				common.AddressNetworkTestnet,
			))
			var converted *utxorpc.Certificate
			require.NotPanics(t, func() {
				var err error
				converted, err = cert.Utxorpc()
				require.NoError(t, err)
			})
			wire, err := proto.Marshal(converted)
			require.NoError(t, err)
			var decoded utxorpc.Certificate
			require.NoError(t, proto.Unmarshal(wire, &decoded))
			pool := decoded.GetPoolRegistration()
			require.NotNil(t, pool)
			require.Equal(t, cert.Operator.Bytes(), pool.GetOperator())
			if test.metadata == nil {
				require.Nil(t, pool.GetPoolMetadata())
				return
			}
			require.NotNil(t, pool.GetPoolMetadata())
			require.Equal(t, test.metadata.Url, pool.PoolMetadata.Url)
			require.Equal(t, []byte(test.metadata.Hash), pool.PoolMetadata.Hash)
		})
	}
}

func TestPoolMetadataURLDecodeBound(t *testing.T) {
	const maxURLLength = 128
	hash := common.PoolMetadataHash([]byte{1, 2, 3, 4, 5})

	for _, test := range []struct {
		name      string
		urlLength int
		wantErr   bool
	}{
		{name: "maximum", urlLength: maxURLLength},
		{name: "over maximum", urlLength: maxURLLength + 1, wantErr: true},
	} {
		t.Run(test.name+" CBOR marshal", func(t *testing.T) {
			metadata := &common.PoolMetadata{
				Url:  strings.Repeat("a", test.urlLength),
				Hash: hash,
			}
			_, err := cbor.Encode(metadata)
			if test.wantErr {
				require.ErrorIs(t, err, common.ErrPoolMetadataURLTooLong)
				return
			}
			require.NoError(t, err)
		})

		t.Run(test.name+" CBOR unmarshal", func(t *testing.T) {
			wire, err := cbor.Encode([]any{
				strings.Repeat("a", test.urlLength),
				hash,
			})
			require.NoError(t, err)
			var metadata common.PoolMetadata
			_, err = cbor.Decode(wire, &metadata)
			if test.wantErr {
				require.ErrorIs(t, err, common.ErrPoolMetadataURLTooLong)
				return
			}
			require.NoError(t, err)
		})

		t.Run(test.name+" JSON unmarshal", func(t *testing.T) {
			data, err := json.Marshal(map[string]any{
				"url":  strings.Repeat("a", test.urlLength),
				"hash": hash,
			})
			require.NoError(t, err)
			var metadata common.PoolMetadata
			err = json.Unmarshal(data, &metadata)
			require.NoError(t, err)
			require.Equal(t, strings.Repeat("a", test.urlLength), metadata.Url)
		})

		t.Run(test.name+" JSON marshal", func(t *testing.T) {
			metadata := common.PoolMetadata{
				Url:  strings.Repeat("a", test.urlLength),
				Hash: hash,
			}
			_, err := json.Marshal(metadata)
			require.NoError(t, err)
		})
	}
}

func TestPoolMetadataURLLengthUsesBytes(t *testing.T) {
	hash := common.PoolMetadataHash([]byte{1, 2, 3, 4, 5})
	for _, test := range []struct {
		name    string
		url     string
		wantErr bool
	}{
		{name: "128 UTF-8 bytes", url: strings.Repeat("é", 64)},
		{name: "over 128 UTF-8 bytes", url: strings.Repeat("é", 65), wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := cbor.Encode(
				&common.PoolMetadata{Url: test.url, Hash: hash},
			)
			if test.wantErr {
				require.ErrorIs(t, err, common.ErrPoolMetadataURLTooLong)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestPoolMetadataJSONURLIsUnbounded(t *testing.T) {
	hash := common.PoolMetadataHash([]byte{1, 2, 3})
	for _, length := range []int{65, 129} {
		t.Run(strconv.Itoa(length)+" bytes", func(t *testing.T) {
			metadata := common.PoolMetadata{
				Url:  strings.Repeat("a", length),
				Hash: hash,
			}
			data, err := json.Marshal(metadata)
			require.NoError(t, err)
			var decoded common.PoolMetadata
			require.NoError(t, json.Unmarshal(data, &decoded))
			require.Equal(t, metadata.Url, decoded.Url)
			require.Equal(t, metadata.Hash, decoded.Hash)
		})
	}
}

// Tests for stake pool metadata (CIP-0006)
func TestPoolMetadataUtxorpc(t *testing.T) {
	hash := common.PoolMetadataHash([]byte{1, 2, 3, 4})
	pm := &common.PoolMetadata{
		Url:  "https://example.com/poolmeta.json",
		Hash: hash,
	}

	rpc, err := pm.Utxorpc()
	require.NoError(t, err)
	require.NotNil(t, rpc)
	assert.Equal(t, pm.Url, rpc.Url)
	assert.True(t, bytes.Equal(pm.Hash[:], rpc.Hash))
}

func TestPoolRegistrationCertificateUtxorpcIncludesMetadata(t *testing.T) {
	hash := common.PoolMetadataHash([]byte{9, 8, 7, 6})
	pm := &common.PoolMetadata{
		Url:  "https://example.org/pm.json",
		Hash: hash,
	}

	cert := &common.PoolRegistrationCertificate{
		CertType:      1,
		Operator:      common.PoolKeyHash{1, 2, 3},
		VrfKeyHash:    common.VrfKeyHash(common.NewBlake2b256([]byte{0x0})),
		Pledge:        0,
		Cost:          0,
		Margin:        common.NewGenesisRat(0, 1),
		RewardAccount: common.AddrKeyHash{},
		PoolOwners:    []common.AddrKeyHash{},
		Relays:        []common.PoolRelay{},
		PoolMetadata:  pm,
	}
	require.NoError(t, cert.SetRewardAccountCredential(
		common.Credential{CredType: common.CredentialTypeAddrKeyHash},
		common.AddressNetworkTestnet,
	))

	rpcCert, err := cert.Utxorpc()
	assert.NoError(t, err)
	if !assert.NotNil(t, rpcCert) {
		t.FailNow()
	}

	pr, ok := rpcCert.Certificate.(*utxorpc.Certificate_PoolRegistration)
	assert.True(t, ok, "expected PoolRegistration certificate type")
	if !assert.NotNil(t, pr.PoolRegistration.PoolMetadata) {
		t.FailNow()
	}
	assert.Equal(t, pm.Url, pr.PoolRegistration.PoolMetadata.Url)
	assert.True(
		t,
		bytes.Equal(pm.Hash[:], pr.PoolRegistration.PoolMetadata.Hash),
	)
}

func TestPoolMetadataCbor(t *testing.T) {
	// Test CBOR encoding/decoding for CIP-0006 compliance
	hash := common.PoolMetadataHash([]byte{1, 2, 3, 4, 5})
	pm := &common.PoolMetadata{
		Url:  "https://pool.example.com/metadata.json",
		Hash: hash,
	}

	// Encode to CBOR
	cborData, err := cbor.Encode(pm)
	assert.NoError(t, err)
	assert.NotEmpty(t, cborData)

	// Decode back from CBOR
	var decoded common.PoolMetadata
	_, err = cbor.Decode(cborData, &decoded)
	assert.NoError(t, err)

	// Verify fields match
	assert.Equal(t, pm.Url, decoded.Url)
	assert.Equal(t, pm.Hash, decoded.Hash)

	// Re-encode and verify byte-identical round-trip
	reEncodedData, err := cbor.Encode(&decoded)
	assert.NoError(t, err)
	assert.Equal(
		t,
		cborData,
		reEncodedData,
		"CBOR round-trip should be byte-identical",
	)
}
