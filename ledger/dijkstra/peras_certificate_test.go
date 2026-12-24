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

package dijkstra

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/peras"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// perasCertBytes is a Peras V1 certificate for round 12 boosting slot 1234,
// voted by seats 0 to 2, with an all-0xaa signature.
func perasCertBytes(t *testing.T) []byte {
	t.Helper()
	h := "84" + "0c" + "81" + "82" + "1904d2" + "5820" +
		"000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f" +
		"82" + "82" + "02" + "4107" + "9fff" + "5830" +
		hex.EncodeToString(bytes.Repeat([]byte{0xaa}, 48))
	b, err := hex.DecodeString(h)
	require.NoError(t, err)
	return b
}

func TestDijkstraBlockBodyDecodesPerasCertificate(t *testing.T) {
	t.Parallel()
	certBytes := perasCertBytes(t)
	body := DijkstraBlockBody{
		Transactions:     []DijkstraTransaction{},
		PerasCertificate: certBytes,
	}
	raw, err := body.MarshalCBOR()
	require.NoError(t, err)

	var decoded DijkstraBlockBody
	require.NoError(t, decoded.UnmarshalCBOR(raw))
	again, err := decoded.MarshalCBOR()
	require.NoError(t, err)
	assert.Equal(t, raw, again)
	assert.Equal(t, certBytes, decoded.PerasCertificate)

	cert, err := decoded.DecodePerasCertificate()
	require.NoError(t, err)
	require.NotNil(t, cert)
	assert.Equal(t, uint64(12), cert.RoundNo)
	assert.Equal(t, uint64(1234), cert.BoostedBlock.Slot)
	assert.Equal(t, []uint16{0, 1, 2}, cert.Voters.Seats)
	assert.Equal(t, certBytes, cert.Cbor())
}

func TestDijkstraBlockBodyNullPerasCertificate(t *testing.T) {
	t.Parallel()
	body := DijkstraBlockBody{Transactions: []DijkstraTransaction{}}
	cert, err := body.DecodePerasCertificate()
	require.NoError(t, err)
	assert.Nil(t, cert)
}

// The field stays opaque: a body carrying bytes that are not a certificate
// still decodes and round-trips, and only the typed accessor fails.
func TestDijkstraBlockBodyOpaquePerasCertificateStillDecodes(t *testing.T) {
	t.Parallel()
	body := DijkstraBlockBody{
		Transactions:     []DijkstraTransaction{},
		PerasCertificate: []byte{0x01, 0x02},
	}
	raw, err := body.MarshalCBOR()
	require.NoError(t, err)
	var decoded DijkstraBlockBody
	require.NoError(t, decoded.UnmarshalCBOR(raw))
	_, err = decoded.DecodePerasCertificate()
	require.Error(t, err)
	assert.ErrorIs(t, err, peras.ErrMalformedCertificate)
}
