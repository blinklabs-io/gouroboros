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
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/stretchr/testify/require"
)

func leiosPQTestObjects(
	t *testing.T,
) (publicKey []byte, signature []byte) {
	t.Helper()
	seed := bytes.Repeat([]byte{0x42}, 32)
	publicKey, err := pqcrypto.PublicKeyObject(pqcrypto.AlgFNDSA512, seed)
	require.NoError(t, err)
	signature, err = pqcrypto.SignObject(
		pqcrypto.AlgFNDSA512,
		seed,
		[]byte("vote"),
	)
	require.NoError(t, err)
	return publicKey, signature
}

func TestValidateLeiosSignatureAcceptsPQSignatureObject(t *testing.T) {
	t.Parallel()
	_, sig := leiosPQTestObjects(t)
	require.NoError(t, ValidateLeiosSignature("sig", sig))
}

func TestValidateLeiosSignatureRejectsMalformedPQObject(t *testing.T) {
	t.Parallel()
	_, sig := leiosPQTestObjects(t)
	// Truncated object: the version byte matches but the body length does not.
	require.Error(t, ValidateLeiosSignature("sig", sig[:len(sig)-1]))
	// A public key object is not a signature.
	pub, _ := leiosPQTestObjects(t)
	require.Error(t, ValidateLeiosSignature("sig", pub))
	require.Error(t, ValidateLeiosSignature("sig", bytes.Repeat([]byte{1}, 47)))
}

func TestLeiosVoteCborRoundTripPQSignature(t *testing.T) {
	t.Parallel()
	_, sig := leiosPQTestObjects(t)
	raw, err := cbor.Encode([]any{
		bytes.Repeat([]byte{0xAB}, Blake2b256Size),
		uint16(3),
		sig,
	})
	require.NoError(t, err)
	var vote LeiosVote
	require.NoError(t, vote.UnmarshalCBOR(raw))
	require.Equal(t, sig, vote.VoteSignature)
	var proto LeiosPrototypeVote
	require.NoError(t, proto.UnmarshalCBOR(raw))
	require.Equal(t, sig, proto.VoteSignature)
}

func TestLeiosEbCertificateCborRoundTripPQSignature(t *testing.T) {
	t.Parallel()
	_, sig := leiosPQTestObjects(t)
	cert := LeiosEbCertificate{
		SlotNo:              7,
		EndorserBlockHash:   NewBlake2b256(bytes.Repeat([]byte{0xAB}, 32)),
		Signers:             []byte{0xE0},
		AggregatedSignature: sig,
	}
	raw, err := cert.MarshalCBOR()
	require.NoError(t, err)
	var decoded LeiosEbCertificate
	require.NoError(t, decoded.UnmarshalCBOR(raw))
	require.Equal(t, sig, decoded.AggregatedSignature)
	require.NoError(t, decoded.Validate(3))
}

func TestDijkstraBlsKeyEncodingOfPQKey(t *testing.T) {
	t.Parallel()
	pub, sig := leiosPQTestObjects(t)
	encoding, err := DijkstraBlsKeyEncodingOf(
		LeiosKey{PublicKey: pub, PossessionProof: sig},
	)
	require.NoError(t, err)
	require.Equal(t, DijkstraBlsKeyEncodingPostQuantum, encoding)
	// A signature in the key slot is not a key.
	_, err = DijkstraBlsKeyEncodingOf(
		LeiosKey{PublicKey: sig, PossessionProof: sig},
	)
	require.Error(t, err)
}
