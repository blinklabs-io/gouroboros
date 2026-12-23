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
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExtractAndSetTransactionCborAliasesInput(t *testing.T) {
	t.Parallel()
	// array(4): header, [body], [witness set], metadata
	cborData := []byte{0x84, 0x01, 0x81, 0xa0, 0x81, 0xa0, 0xa0}
	body, witness, metadata := []byte{}, []byte{}, []byte{}
	err := ExtractAndSetTransactionCbor(
		cborData,
		func(_ int, data []byte) { body = data },
		func(_ int, data []byte) { witness = data },
		func(data []byte) { metadata = data },
		1,
		1,
	)
	require.NoError(t, err)
	require.Equal(t, []byte{0xa0}, body)
	require.Len(t, body, 1)
	require.Len(t, witness, 1)
	require.Len(t, metadata, 1)
	require.Equal(t, []byte{0xa0}, witness)
	require.Equal(t, []byte{0xa0}, metadata)
	require.Same(t, &cborData[3], &body[0])
	require.Same(t, &cborData[5], &witness[0])
	require.Same(t, &cborData[6], &metadata[0])
}
