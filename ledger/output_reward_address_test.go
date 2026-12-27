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
	"encoding/hex"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

func TestOutputRejectsRewardAddress(t *testing.T) {
	t.Parallel()
	addressHex := func(addressType byte) string {
		return hex.EncodeToString([]byte{addressType << 4}) +
			strings.Repeat("11", common.AddressHashSize)
	}
	decoders := map[string]func([]byte) error{
		"shelley": func(data []byte) error {
			var o shelley.ShelleyTransactionOutput
			return o.UnmarshalCBOR(data)
		},
		"mary": func(data []byte) error {
			var o mary.MaryTransactionOutput
			return o.UnmarshalCBOR(data)
		},
		"alonzo": func(data []byte) error {
			var o alonzo.AlonzoTransactionOutput
			return o.UnmarshalCBOR(data)
		},
		"babbage": func(data []byte) error {
			var o babbage.BabbageTransactionOutput
			return o.UnmarshalCBOR(data)
		},
		"dijkstra": func(data []byte) error {
			var o dijkstra.DijkstraTransactionOutput
			return o.UnmarshalCBOR(data)
		},
	}
	mapDecoders := map[string]bool{"babbage": true, "dijkstra": true}
	for _, tc := range []struct {
		name        string
		addressType byte
		ok          bool
	}{
		{name: "enterprise key", addressType: common.AddressTypeKeyNone, ok: true},
		{name: "reward key", addressType: common.AddressTypeNoneKey},
		{name: "reward script", addressType: common.AddressTypeNoneScript},
	} {
		addrCbor := trailerAddressCbor(t, addressHex(tc.addressType))
		for era, decode := range decoders {
			outputs := map[string][]byte{"array": arrayOutput(addrCbor)}
			if mapDecoders[era] {
				outputs["map"] = mapOutput(addrCbor)
			}
			for form, output := range outputs {
				t.Run(tc.name+"/"+era+"/"+form, func(t *testing.T) {
					t.Parallel()
					err := decode(output)
					if tc.ok {
						require.NoError(t, err)
					} else {
						require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
					}
				})
			}
		}
	}
}

// A reward address in an output is a read encoding the ledger refuses, not
// an unreadable layout.
func TestCheckOutputAddressRejectionIsNotAccepted(t *testing.T) {
	t.Parallel()
	addr, err := common.NewAddressFromBytes(
		append([]byte{0xe0}, make([]byte, 28)...),
	)
	require.NoError(t, err)
	require.ErrorIs(t, common.CheckOutputAddress(addr), common.ErrDecodeNotAccepted)
}
