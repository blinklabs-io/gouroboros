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
	"testing"

	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/stretchr/testify/require"
)

func TestDijkstraLeiosCertificateCborRoundTripPQSignature(t *testing.T) {
	t.Parallel()
	sig, err := pqcrypto.SignObject(
		pqcrypto.AlgFNDSA512,
		bytes.Repeat([]byte{0x42}, 32),
		[]byte("vote"),
	)
	require.NoError(t, err)
	cert := DijkstraLeiosCertificate{
		Signers:             []byte{0xE0},
		AggregatedSignature: sig,
	}
	raw, err := cert.MarshalCBOR()
	require.NoError(t, err)
	var decoded DijkstraLeiosCertificate
	require.NoError(t, decoded.UnmarshalCBOR(raw))
	require.Equal(t, sig, decoded.AggregatedSignature)
	require.NoError(t, decoded.Validate(3))
}
