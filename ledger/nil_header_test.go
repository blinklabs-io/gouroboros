// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package ledger_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/byron"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

// TestExtractOpCertFromHeaderNilForms pins how every supported header type
// behaves when the interface is nil, holds a typed-nil pointer, or holds a
// real header. A nil or typed-nil header is a protocol validation error; a
// non-nil header never is.
func TestExtractOpCertFromHeaderNilForms(t *testing.T) {
	t.Parallel()
	const nilMsg = "cannot extract operational certificate from nil block header"
	cases := []struct {
		name     string
		typedNil common.BlockHeader
		nonNil   common.BlockHeader
		hasCert  bool
	}{
		{"byron main", (*byron.ByronMainBlockHeader)(nil), &byron.ByronMainBlockHeader{}, false},
		{"byron ebb", (*byron.ByronEpochBoundaryBlockHeader)(nil), &byron.ByronEpochBoundaryBlockHeader{}, false},
		{"shelley", (*shelley.ShelleyBlockHeader)(nil), &shelley.ShelleyBlockHeader{}, true},
		{"allegra", (*allegra.AllegraBlockHeader)(nil), &allegra.AllegraBlockHeader{}, true},
		{"mary", (*mary.MaryBlockHeader)(nil), &mary.MaryBlockHeader{}, true},
		{"alonzo", (*alonzo.AlonzoBlockHeader)(nil), &alonzo.AlonzoBlockHeader{}, true},
		{"babbage", (*babbage.BabbageBlockHeader)(nil), &babbage.BabbageBlockHeader{}, true},
		{"conway", (*conway.ConwayBlockHeader)(nil), &conway.ConwayBlockHeader{}, true},
		{"dijkstra", (*dijkstra.DijkstraBlockHeader)(nil), &dijkstra.DijkstraBlockHeader{}, true},
	}
	_, err := ledger.ExtractOpCertFromHeader(nil)
	require.ErrorContains(t, err, nilMsg)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.True(t, tc.typedNil != nil, "interface must hold a typed nil")
			_, err := ledger.ExtractOpCertFromHeader(tc.typedNil)
			require.ErrorContains(t, err, nilMsg)

			oc, err := ledger.ExtractOpCertFromHeader(tc.nonNil)
			require.NoError(t, err)
			if tc.hasCert {
				require.NotNil(t, oc)
			} else {
				require.Nil(t, oc)
			}
		})
	}
}
