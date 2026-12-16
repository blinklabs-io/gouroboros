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

package ledger_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/stretchr/testify/require"
)

func vrfFreeConfig(base common.VerifyConfig) common.VerifyConfig {
	base.VRFFree = true
	return base
}

func emptyVRFParts(p pqHeaderParts) pqHeaderParts {
	p.vrfKey, p.vrfOutput, p.vrfProof = []byte{}, []byte{}, []byte{}
	return p
}

// A VRF-free header carries an empty key, output and proof, and no VRF check
// runs. The rest of the header is still verified.
func TestVerifyBlockVRFFreeAcceptsEmptyCertificate(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	block := buildPQBlock(t, k, emptyVRFParts(k.parts))

	vrfHex, err := verifyPQBlock(block, vrfFreeConfig(pqVerifyConfig(k.cfg)))
	require.NoError(t, err)
	require.Empty(t, vrfHex)

	// The same header is invalid anywhere the VRF is required.
	_, err = verifyPQBlock(block, pqVerifyConfig(k.cfg))
	require.Error(t, err)
	var verr *common.ValidationError
	require.ErrorAs(t, err, &verr)
	require.Equal(t, common.ValidationErrorTypeVRF, verr.Type)
}

// The mode has one representation: a header that carries a VRF certificate,
// or any part of one, is rejected, so a leader cannot attach grindable bytes.
func TestVerifyBlockVRFFreeRejectsAnyVRFBytes(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	cases := map[string]func(p *pqHeaderParts){
		"full certificate": func(p *pqHeaderParts) { *p = k.parts },
		"output only":      func(p *pqHeaderParts) { p.vrfOutput = k.parts.vrfOutput },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parts := emptyVRFParts(k.parts)
			mutate(&parts)
			block := buildPQBlock(t, k, parts)
			_, err := verifyPQBlock(block, vrfFreeConfig(pqVerifyConfig(k.cfg)))
			require.Error(t, err)
			var verr *common.ValidationError
			require.ErrorAs(t, err, &verr)
			require.Equal(t, common.ValidationErrorTypeVRF, verr.Type)
			require.Contains(t, verr.Message, "VRF-free")
		})
	}
}

// A key without a proof, or a proof without a key, is not a header of any
// network: it does not decode.
func TestPQHeaderDecodeRejectsHalfEmptyVRFCertificate(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	for name, mutate := range map[string]func(p *pqHeaderParts){
		"key only":   func(p *pqHeaderParts) { p.vrfKey = k.parts.vrfKey },
		"proof only": func(p *pqHeaderParts) { p.vrfProof = k.parts.vrfProof },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parts := emptyVRFParts(k.parts)
			mutate(&parts)
			body, err := cbor.Encode(dijkstra.DijkstraBlockBody{})
			require.NoError(t, err)
			bodyCbor := pqHeaderBodyCbor(
				t, parts, k.hotVkey, common.Blake2b256Hash(body),
				uint64(len(body)), true,
			)
			header, err := cbor.Encode([]any{
				cbor.RawMessage(bodyCbor), parts.kesSigner(bodyCbor),
			})
			require.NoError(t, err)
			var decoded dijkstra.DijkstraBlockHeader
			_, err = cbor.Decode(header, &decoded)
			require.Error(t, err)
		})
	}
}

// Dropping the VRF does not relax the KES check.
func TestVerifyBlockVRFFreeStillChecksKES(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	parts := emptyVRFParts(k.parts)
	parts.kesSigner = func(body []byte) []byte {
		return k.parts.kesSigner(append([]byte{0}, body...))
	}
	block := buildPQBlock(t, k, parts)
	_, err := verifyPQBlock(block, vrfFreeConfig(pqVerifyConfig(k.cfg)))
	require.Error(t, err)
	require.ErrorContains(t, err, "KES")
}
