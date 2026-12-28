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
	"slices"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

// Auxiliary data in the Dijkstra era reads script bytes with decodeBytes,
// which accepts only a definite-length byte string, while metadata is read
// by a decoder that accepts a chunked one.
func TestDecodeAuxiliaryDataDijkstraScriptBytesAreDefinite(t *testing.T) {
	t.Parallel()
	hash := make([]byte, 28)
	definiteHash := slices.Concat([]byte{0x58, 0x1c}, hash)
	chunkedHash := slices.Concat([]byte{0x5f, 0x58, 0x1c}, hash, []byte{0xff})
	// [0, hash]: a native script that requires one key.
	nativeScript := func(h []byte) []byte {
		return slices.Concat([]byte{0x82, 0x00}, h)
	}
	definiteScript := []byte{0x41, 0xaa}
	chunkedScript := []byte{0x5f, 0x41, 0xaa, 0xff}
	tagged := func(key byte, array ...[]byte) []byte {
		return slices.Concat(
			[]byte{0xd9, 0x01, 0x03, 0xa1, key, 0x81},
			slices.Concat(array...),
		)
	}
	scriptCases := map[string]struct {
		key     byte
		element func(script, hash []byte) []byte
	}{
		"plutus v1": {2, nil},
		"plutus v2": {3, nil},
		"plutus v3": {4, nil},
		"plutus v4": {5, nil},
	}
	type vector struct {
		raw     []byte
		wantErr bool
	}
	vectors := map[string]vector{}
	for name, c := range scriptCases {
		vectors[name+" tagged definite"] = vector{
			raw: tagged(c.key, definiteScript),
		}
		vectors[name+" tagged chunked"] = vector{
			raw:     tagged(c.key, chunkedScript),
			wantErr: true,
		}
	}
	vectors["native script tagged definite"] = vector{
		raw: tagged(1, nativeScript(definiteHash)),
	}
	vectors["native script tagged chunked hash"] = vector{
		raw:     tagged(1, nativeScript(chunkedHash)),
		wantErr: true,
	}
	arrayForm := func(h []byte) []byte {
		return slices.Concat([]byte{0x82, 0xa0, 0x81}, nativeScript(h))
	}
	vectors["native script array definite"] = vector{
		raw: arrayForm(definiteHash),
	}
	vectors["native script array chunked hash"] = vector{
		raw:     arrayForm(chunkedHash),
		wantErr: true,
	}
	// Metadata keeps accepting a chunked byte string wherever it sits.
	chunkedMetadata := []byte{0xa1, 0x01, 0x5f, 0x41, 0xaa, 0xff}
	vectors["metadata bare map"] = vector{raw: chunkedMetadata}
	vectors["metadata tagged map"] = vector{
		raw: slices.Concat([]byte{0xd9, 0x01, 0x03, 0xa1, 0x00}, chunkedMetadata),
	}
	vectors["metadata array form"] = vector{
		raw: slices.Concat([]byte{0x82}, chunkedMetadata, []byte{0x80}),
	}
	vectors["metadata beside a definite script"] = vector{
		raw: slices.Concat(
			[]byte{0xd9, 0x01, 0x03, 0xa2, 0x00},
			chunkedMetadata,
			[]byte{0x02, 0x81},
			definiteScript,
		),
	}
	vectors["metadata beside a chunked script"] = vector{
		raw: slices.Concat(
			[]byte{0xd9, 0x01, 0x03, 0xa2, 0x00},
			chunkedMetadata,
			[]byte{0x02, 0x81},
			chunkedScript,
		),
		wantErr: true,
	}
	for name, v := range vectors {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for entry, decode := range map[string]func([]byte) (
				common.AuxiliaryData, error,
			){
				"DecodeAuxiliaryData": common.DecodeAuxiliaryData,
				"DecodeAuxiliaryDataForEra": func(raw []byte) (
					common.AuxiliaryData, error,
				) {
					return common.DecodeAuxiliaryDataForEra(
						raw,
						common.AuxiliaryDataEraDijkstra,
					)
				},
			} {
				_, err := decode(v.raw)
				if !v.wantErr {
					require.NoError(t, err, entry)
					continue
				}
				require.Error(t, err, entry)
				require.ErrorIs(t, err, common.ErrDecodeNotAccepted, entry)
				require.ErrorContains(t, err, "definite-length", entry)
			}
		})
	}
}

// Earlier eras keep reading script bytes as they did.
func TestDecodeAuxiliaryDataConwayAcceptsChunkedPlutusScript(t *testing.T) {
	t.Parallel()
	raw := []byte{0xd9, 0x01, 0x03, 0xa1, 0x02, 0x81, 0x5f, 0x41, 0xaa, 0xff}
	_, err := common.DecodeAuxiliaryDataForEra(
		raw,
		common.AuxiliaryDataEraConway,
	)
	require.NoError(t, err)
}
