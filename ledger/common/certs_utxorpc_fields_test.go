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
	"fmt"
	"math"
	"math/big"
	"net"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	"google.golang.org/protobuf/proto"
)

func TestStakeVoteRegistrationUtxorpcPoolIdentity(t *testing.T) {
	stake := Credential{
		CredType:   CredentialTypeAddrKeyHash,
		Credential: Blake2b224{0x11},
	}
	pool := PoolKeyHash{0x22}
	for _, drepType := range []int{
		DrepTypeAddrKeyHash, DrepTypeScriptHash,
		DrepTypeAbstain, DrepTypeNoConfidence,
	} {
		t.Run(fmt.Sprint(drepType), func(t *testing.T) {
			drep := Drep{Type: drepType}
			if drepType == DrepTypeAddrKeyHash ||
				drepType == DrepTypeScriptHash {
				drep.Credential = bytes.Repeat([]byte{0x33}, 28)
			}
			cert := StakeVoteRegistrationDelegationCertificate{
				StakeCredential: stake, PoolKeyHash: pool, Drep: drep,
				Amount: 2_000_000,
			}
			converted, err := cert.Utxorpc()
			require.NoError(t, err)
			wire, err := proto.Marshal(converted)
			require.NoError(t, err)
			var decoded utxorpc.Certificate
			require.NoError(t, proto.Unmarshal(wire, &decoded))
			got := decoded.GetStakeVoteRegDelegCert()
			require.NotNil(t, got)
			require.Equal(t, pool.Bytes(), got.GetPoolKeyhash())
			require.Equal(t, stake.Credential.Bytes(),
				got.GetStakeCredential().GetAddrKeyHash())
			require.NotNil(t, got.GetDrep())
			switch drepType {
			case DrepTypeAddrKeyHash:
				require.Equal(t, drep.Credential, got.Drep.GetAddrKeyHash())
			case DrepTypeScriptHash:
				require.Equal(t, drep.Credential, got.Drep.GetScriptHash())
			case DrepTypeAbstain:
				require.IsType(t, &utxorpc.DRep_Abstain{}, got.Drep.Drep)
			case DrepTypeNoConfidence:
				require.IsType(t, &utxorpc.DRep_NoConfidence{}, got.Drep.Drep)
			}
		})
	}
}

func TestRegistrationDelegationUtxorpcDeposits(t *testing.T) {
	stake := Credential{
		CredType:   CredentialTypeAddrKeyHash,
		Credential: Blake2b224{0x11},
	}
	for _, amount := range []int64{0, 2_000_000, math.MaxInt64} {
		t.Run(fmt.Sprint(amount), func(t *testing.T) {
			certs := []Certificate{
				&RegistrationCertificate{
					StakeCredential: stake, Amount: uint64(amount),
				},
				&DeregistrationCertificate{
					StakeCredential: stake, Amount: uint64(amount),
				},
				&RegistrationDrepCertificate{
					DrepCredential: stake, Amount: uint64(amount),
				},
				&DeregistrationDrepCertificate{
					DrepCredential: stake, Amount: uint64(amount),
				},
				&StakeRegistrationDelegationCertificate{
					StakeCredential: stake, PoolKeyHash: PoolKeyHash{0x22},
					Amount: uint64(amount),
				},
				&VoteRegistrationDelegationCertificate{
					StakeCredential: stake, Drep: Drep{Type: DrepTypeAbstain},
					Amount: uint64(amount),
				},
				&StakeVoteRegistrationDelegationCertificate{
					StakeCredential: stake, PoolKeyHash: PoolKeyHash{0x22},
					Drep: Drep{Type: DrepTypeAbstain}, Amount: uint64(amount),
				},
			}
			for _, cert := range certs {
				t.Run(fmt.Sprintf("%T", cert), func(t *testing.T) {
					converted, err := cert.Utxorpc()
					require.NoError(t, err)
					wire, err := proto.Marshal(converted)
					require.NoError(t, err)
					var decoded utxorpc.Certificate
					require.NoError(t, proto.Unmarshal(wire, &decoded))
					var coin *utxorpc.BigInt
					switch value := decoded.Certificate.(type) {
					case *utxorpc.Certificate_RegCert:
						coin = value.RegCert.GetCoin()
					case *utxorpc.Certificate_UnregCert:
						coin = value.UnregCert.GetCoin()
					case *utxorpc.Certificate_RegDrepCert:
						coin = value.RegDrepCert.GetCoin()
					case *utxorpc.Certificate_UnregDrepCert:
						coin = value.UnregDrepCert.GetCoin()
					case *utxorpc.Certificate_StakeRegDelegCert:
						coin = value.StakeRegDelegCert.GetCoin()
					case *utxorpc.Certificate_VoteRegDelegCert:
						coin = value.VoteRegDelegCert.GetCoin()
					case *utxorpc.Certificate_StakeVoteRegDelegCert:
						coin = value.StakeVoteRegDelegCert.GetCoin()
					default:
						t.Fatalf("unexpected certificate %T", value)
					}
					require.NotNil(t, coin, "deposit must be present")
					require.Equal(t, amount, coin.GetInt())
				})
			}
		})
	}
}

func TestPoolRegistrationUtxorpcRelays(t *testing.T) {
	port := uint32(3001)
	singleName := "preview-node.world.dev.cardano.org"
	multiName := "relays.example.org"
	ipv4 := net.IP{192, 0, 2, 1}
	cert := testPoolRegistrationCertificate(
		testGenesisRat(big.NewInt(1), big.NewInt(2)),
	)
	cert.Relays = []PoolRelay{
		{
			Type:     PoolRelayTypeSingleHostName,
			Port:     &port,
			Hostname: &singleName,
		},
		{
			Type:     PoolRelayTypeMultiHostName,
			Hostname: &multiName,
		},
		{
			Type: PoolRelayTypeSingleHostAddress,
			Port: &port,
			Ipv4: &ipv4,
		},
	}
	converted, err := cert.Utxorpc()
	require.NoError(t, err)
	wire, err := proto.Marshal(converted)
	require.NoError(t, err)
	var decoded utxorpc.Certificate
	require.NoError(t, proto.Unmarshal(wire, &decoded))
	relays := decoded.GetPoolRegistration().GetRelays()
	require.Len(t, relays, 3)

	require.Equal(t, singleName, relays[0].GetDnsName())
	require.Equal(t, port, relays[0].GetPort())
	require.Empty(t, relays[0].GetIpV4())
	require.Empty(t, relays[0].GetIpV6())

	require.Equal(t, multiName, relays[1].GetDnsName())
	require.Zero(t, relays[1].GetPort())
	require.Empty(t, relays[1].GetIpV4())
	require.Empty(t, relays[1].GetIpV6())

	require.Empty(t, relays[2].GetDnsName())
	require.Equal(t, port, relays[2].GetPort())
	require.Equal(t, []byte(ipv4), relays[2].GetIpV4())
	require.Empty(t, relays[2].GetIpV6())
}

// A relay decoded into a PoolRelay that held another relay type keeps the
// fields that type does not use, so the conversion must take each field
// only from the relay types that carry it.
func TestPoolRelayUtxorpcIgnoresFieldsOfOtherRelayTypes(t *testing.T) {
	port := uint32(3001)
	name := "relays.example.org"
	ipv4 := net.IP{192, 0, 2, 1}
	cases := []struct {
		name  string
		first PoolRelay
		next  PoolRelay
	}{
		{
			name: "address after name",
			first: PoolRelay{
				Type:     PoolRelayTypeSingleHostName,
				Port:     &port,
				Hostname: &name,
			},
			next: PoolRelay{Type: PoolRelayTypeSingleHostAddress, Ipv4: &ipv4},
		},
		{
			name: "multi name after address",
			first: PoolRelay{
				Type: PoolRelayTypeSingleHostAddress,
				Port: &port,
				Ipv4: &ipv4,
			},
			next: PoolRelay{Type: PoolRelayTypeMultiHostName, Hostname: &name},
		},
		{
			name:  "single name after address",
			first: PoolRelay{Type: PoolRelayTypeSingleHostAddress, Ipv4: &ipv4},
			next:  PoolRelay{Type: PoolRelayTypeSingleHostName, Hostname: &name},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			firstCbor, err := cbor.Encode(tc.first)
			require.NoError(t, err)
			nextCbor, err := cbor.Encode(tc.next)
			require.NoError(t, err)
			var reused, fresh PoolRelay
			require.NoError(t, reused.UnmarshalCBOR(firstCbor))
			require.NoError(t, reused.UnmarshalCBOR(nextCbor))
			require.NoError(t, fresh.UnmarshalCBOR(nextCbor))
			want, err := fresh.Utxorpc()
			require.NoError(t, err)
			got, err := reused.Utxorpc()
			require.NoError(t, err)
			require.True(t, proto.Equal(want, got), "want %v, got %v", want, got)
		})
	}
}
