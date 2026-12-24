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

package peras

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodePublicKeyRejectsTrailingBytes(t *testing.T) {
	t.Parallel()
	key := newTestKey(1).public
	compressed := key.Bytes()
	uncompressed := key.RawBytes()

	_, err := decodePublicKey(compressed[:])
	require.NoError(t, err)
	_, err = decodePublicKey(uncompressed[:])
	require.NoError(t, err)

	// A valid compressed key followed by 96 arbitrary bytes is as long as
	// an uncompressed key but only its first 96 bytes are consumed.
	padded := make([]byte, 0, uncompressedG2Size)
	padded = append(padded, compressed[:]...)
	for len(padded) < uncompressedG2Size {
		padded = append(padded, 0xab)
	}
	require.Len(t, padded, uncompressedG2Size)
	_, err = decodePublicKey(padded)
	assert.ErrorIs(t, err, ErrCrypto)
}

func TestDecodeSignatureRejectsTrailingBytes(t *testing.T) {
	t.Parallel()
	sig := newTestKey(1).sign(t, "VRF:PERAS/LEDGER:V0", [32]byte{1})
	require.Len(t, sig, 48)
	_, err := decodeSignature(sig)
	require.NoError(t, err)

	padded := make([]byte, 0, len(sig)+1)
	padded = append(padded, sig...)
	padded = append(padded, 0xab)
	_, err = decodeSignature(padded)
	assert.ErrorIs(t, err, ErrCrypto)
}
