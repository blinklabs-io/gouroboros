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

package protocol

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

// wireFields returns the number of fields the version data for version has
// on the wire, as GetProtocolVersionMap encodes it.
func wireFields(t *testing.T, data VersionData) int {
	t.Helper()
	encoded, err := cbor.Encode(&data)
	require.NoError(t, err)
	var fields []any
	_, err = cbor.Decode(encoded, &fields)
	require.NoError(t, err)
	return len(fields)
}

// The node-to-node versions this node proposes: 14 and 15 carry four data
// fields [magic, initiatorOnly, peerSharing 0|1, query]; 16 and 17 add the
// Peras field. The reference moved that field from 16 to 17 (ouroboros-network
// 7732e7ec, cardano-diffusion NodeToNode/Version.hs, minPerasVersion), so
// version 16 is proposed with five fields for peers on the earlier release
// and a peer on the later one, which offers 17, never decodes it. Every
// version from 14 runs keep-alive, full duplex and peer sharing with the
// two-mode encoding.
func TestNodeToNodeVersionsMatchReference(t *testing.T) {
	const magic = 764824073
	versions := GetProtocolVersionsNtN()
	for _, test := range []struct {
		version uint16
		fields  int
	}{
		{14, 4},
		{15, 4},
		{16, 5},
		{17, 5},
	} {
		require.Contains(t, versions, test.version)
		info := GetProtocolVersion(test.version)
		require.True(t, info.EnableKeepAliveProtocol, "version %d", test.version)
		require.True(t, info.EnableFullDuplex, "version %d", test.version)
		require.True(t, info.EnablePeerSharingProtocol, "version %d", test.version)
		require.False(t, info.PeerSharingUseV11, "version %d", test.version)
		for _, peerSharing := range []bool{false, true} {
			table := GetProtocolVersionMapWithPerasSupport(
				ProtocolModeNodeToNode, magic,
				DiffusionModeInitiatorOnly, peerSharing, false, true,
			)
			data := table[test.version]
			require.Equal(t, test.fields, wireFields(t, data), "version %d", test.version)
			encoded, err := cbor.Encode(&data)
			require.NoError(t, err)
			var fields []any
			_, err = cbor.Decode(encoded, &fields)
			require.NoError(t, err)
			require.NotNil(t, fields)
			// peerSharing is 0 (disabled) or 1 (enabled), nothing else.
			want := uint64(0)
			if peerSharing {
				want = 1
			}
			require.Equal(t, want, fields[2], "version %d", test.version)
			// The Peras field is carried, and only carried, from 16.
			_, carriesPeras := data.(interface{ PerasSupported() bool })
			require.Equal(t, test.fields == 5, carriesPeras)
			decoded, err := info.NewVersionDataFromCborFunc(encoded)
			require.NoError(t, err)
			require.Equal(t, peerSharing, decoded.PeerSharing())
		}
	}
	// Without the Peras option the version 16 and 17 field is sent as false.
	data := GetProtocolVersionMap(
		ProtocolModeNodeToNode, magic, DiffusionModeInitiatorOnly, true, false,
	)
	for _, version := range []uint16{16, 17} {
		peras, ok := data[version].(interface{ PerasSupported() bool })
		require.True(t, ok)
		require.False(t, peras.PerasSupported())
	}
}

// The latest node-to-client version of the reference
// (NodeToClient/Version.hs) is 24 with bit 15 set, and its data is
// [magic, query]. dmq-node's
// node-to-client version is 1 with bit 12 set and the same data; its
// node-to-node versions are 1 and 2 with four fields
// (DMQ/NodeToNode/Version.hs).
func TestOtherVersionTablesMatchReference(t *testing.T) {
	const magic = 3141592
	require.Contains(t, GetProtocolVersionsNtC(), uint16(24+ProtocolVersionNtCOffset))
	for _, query := range []bool{false, true} {
		ntc := GetProtocolVersionMap(ProtocolModeNodeToClient, magic, false, false, query)
		data := ntc[24+ProtocolVersionNtCOffset]
		require.NotNil(t, data)
		require.Equal(t, 2, wireFields(t, data))
		require.Equal(t, query, data.Query())

		require.Equal(t, []uint16{1 + ProtocolVersionDMQNtCOffset}, GetProtocolVersionsDMQNtC())
		dmqNtC := GetProtocolVersionMapDMQNtC(magic, query)[1+ProtocolVersionDMQNtCOffset]
		require.NotNil(t, dmqNtC)
		require.Equal(t, 2, wireFields(t, dmqNtC))
		require.Equal(t, query, dmqNtC.Query())

		require.Equal(t, []uint16{1, 2, 3}, GetProtocolVersionsDMQNtN())
		for version, data := range GetProtocolVersionMapDMQNtN(
			magic, DiffusionModeInitiatorAndResponder, true, query,
		) {
			require.Equal(t, 4, wireFields(t, data), "version %d", version)
			require.Equal(t, query, data.Query())
			require.True(t, data.PeerSharing())
		}
	}
}

// Wire form of the node-to-node version data, as the reference encodes it
// and decodes it for the version. The bytes are the reference's form for
// magic 164, initiator and responder, peer sharing enabled, query off, Peras
// unsupported. Versions 14 and 15 are four fields. Version 17 is five fields
// and refuses four. Version 16 is proposed with five fields (the release
// before minPerasVersion moved the flag to 17 requires them) and decoded
// from four or five (the later release sends four).
func TestNodeToNodeVersionDataWireFormByVersion(t *testing.T) {
	four := []byte{0x84, 0x18, 0xa4, 0xf4, 0x01, 0xf4}
	five := []byte{0x85, 0x18, 0xa4, 0xf4, 0x01, 0xf4, 0xf4}
	table := GetProtocolVersionMap(
		ProtocolModeNodeToNode, 164, DiffusionModeInitiatorAndResponder, true, false,
	)
	for _, test := range []struct {
		version  uint16
		want     []byte
		accepted [][]byte
		refused  [][]byte
	}{
		{14, four, [][]byte{four}, [][]byte{five}},
		{15, four, [][]byte{four}, [][]byte{five}},
		{16, five, [][]byte{four, five}, nil},
		{17, five, [][]byte{five}, [][]byte{four}},
	} {
		data := table[test.version]
		encoded, err := cbor.Encode(&data)
		require.NoError(t, err)
		require.Equal(t, test.want, encoded, "version %d", test.version)
		info := GetProtocolVersion(test.version)
		for _, wire := range test.accepted {
			decoded, err := info.NewVersionDataFromCborFunc(wire)
			require.NoError(t, err, "version %d accepts %x", test.version, wire)
			require.Equal(t, uint32(164), decoded.NetworkMagic())
			require.True(t, decoded.PeerSharing())
		}
		for _, wire := range test.refused {
			_, err := info.NewVersionDataFromCborFunc(wire)
			require.Error(t, err, "version %d refuses %x", test.version, wire)
		}
	}
	// A version 16 list of any other length is refused.
	_, err := GetProtocolVersion(16).NewVersionDataFromCborFunc(
		[]byte{0x83, 0x18, 0xa4, 0xf4, 0x01},
	)
	require.Error(t, err)
	// A four-field version 16 list decodes without the Peras flag.
	decoded, err := GetProtocolVersion(16).NewVersionDataFromCborFunc(four)
	require.NoError(t, err)
	_, hasPeras := decoded.(interface{ PerasSupported() bool })
	require.False(t, hasPeras)
}

// Version 16 data of either length decodes, indefinite-length arrays
// included, and a list of any other length is refused before its fields are
// materialized: a 5000-element list costs no per-field allocation.
func TestNodeToNodeVersion16DecodeBoundsFieldCount(t *testing.T) {
	decode := GetProtocolVersion(16).NewVersionDataFromCborFunc
	indefiniteFour := []byte{0x9f, 0x18, 0xa4, 0xf4, 0x01, 0xf4, 0xff}
	indefiniteFive := []byte{0x9f, 0x18, 0xa4, 0xf4, 0x01, 0xf4, 0xf4, 0xff}
	indefiniteSix := []byte{0x9f, 0x18, 0xa4, 0xf4, 0x01, 0xf4, 0xf4, 0xf4, 0xff}
	got, err := decode(indefiniteFour)
	require.NoError(t, err)
	require.Equal(t, uint32(164), got.NetworkMagic())
	_, hasPeras := got.(interface{ PerasSupported() bool })
	require.False(t, hasPeras)
	got, err = decode(indefiniteFive)
	require.NoError(t, err)
	require.Equal(t, uint32(164), got.NetworkMagic())
	_, hasPeras = got.(interface{ PerasSupported() bool })
	require.True(t, hasPeras)
	_, err = decode(indefiniteSix)
	require.Error(t, err)
	_, err = decode([]byte{0x80})
	require.Error(t, err)
	_, err = decode([]byte{0x01})
	require.Error(t, err)

	big := append([]byte{0x99, 0x13, 0x88}, make([]byte, 5000)...)
	allocs := testing.AllocsPerRun(10, func() {
		_, err := decode(big)
		require.Error(t, err)
	})
	require.Less(t, allocs, 50.0)
}

// DMQ node-to-node versions 1, 2 and 3 share the four-field version data
// (nodeToNodeCodecCBORTerm maps every version to the same codec).
func TestDMQNtNVersionDataWireFormAllVersions(t *testing.T) {
	t.Parallel()
	four := []byte{0x84, 0x18, 0xa4, 0xf4, 0x01, 0xf4}
	table := GetProtocolVersionMapDMQNtN(
		164, DiffusionModeInitiatorAndResponder, true, false,
	)
	for _, version := range []uint16{
		ProtocolVersionDMQNtN1,
		ProtocolVersionDMQNtN2,
		ProtocolVersionDMQNtN3,
	} {
		data, ok := table[version]
		require.True(t, ok, "version %d missing", version)
		encoded, err := cbor.Encode(&data)
		require.NoError(t, err)
		require.Equal(t, four, encoded, "version %d", version)
		decoded, err := GetProtocolVersion(version).NewVersionDataFromCborFunc(four)
		require.NoError(t, err, "version %d", version)
		require.Equal(t, uint32(164), decoded.NetworkMagic())
		require.True(t, decoded.PeerSharing())
		require.False(t, decoded.Query())
		_, err = GetProtocolVersion(version).NewVersionDataFromCborFunc(
			[]byte{0x85, 0x18, 0xa4, 0xf4, 0x01, 0xf4, 0xf4},
		)
		require.Error(t, err, "version %d refuses five fields", version)
	}
}
