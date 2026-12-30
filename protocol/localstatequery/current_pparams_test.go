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

package localstatequery_test

import (
	"encoding/hex"
	"testing"

	ouroboros "github.com/blinklabs-io/gouroboros"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/localstatequery"
	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/stretchr/testify/require"
)

// TestGetCurrentProtocolParamsPreConwayReference answers the query with
// parameters the reference node encoded. Each vector is the curPParams field of
// the governance state in ouroboros-consensus-cardano/golden/cardano/disk/
// LedgerState_<era> of IntersectMBO/ouroboros-consensus at revision
// 022030ab6eddb95d854bac5b9008ea415f8b9428. The reply to GetCurrentPParams uses
// the same encoding.
func TestGetCurrentProtocolParamsPreConwayReference(t *testing.T) {
	// Not t.Parallel: runTest checks goleak.VerifyNone, which is process-wide.
	tests := []struct {
		name  string
		era   uint8
		major uint
		cbor  string
	}{
		{
			name:  "Shelley",
			era:   ledger.EraIdShelley,
			major: 2,
			cbor: "91000000190800000000001864d81e820001d81e820001d81e820001" +
				"d81e82000181008202000100",
		},
		{
			name:  "Allegra",
			era:   ledger.EraIdAllegra,
			major: 3,
			cbor: "91000000190800000000001864d81e820001d81e820001d81e820001" +
				"d81e82000181008203000100",
		},
		{
			name:  "Mary",
			era:   ledger.EraIdMary,
			major: 4,
			cbor: "91000000190800000000001864d81e820001d81e820001d81e820001" +
				"d81e82000181008204000100",
		},
		{
			name:  "Alonzo",
			era:   ledger.EraIdAlonzo,
			major: 5,
			cbor: "9818000000190800000000001864d81e820001d81e820001d81e8200" +
				"01d81e82000181008205000001a082d81e820001d81e820001820000" +
				"82000000189605",
		},
		{
			name:  "Babbage",
			era:   ledger.EraIdBabbage,
			major: 7,
			cbor: "96000000190800000000001864d81e820001d81e820001d81e820001" +
				"8207000001a082d81e820001d81e82000182000082000000189605",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pparams, err := hex.DecodeString(tt.cbor)
			require.NoError(t, err)
			// The hard-fork combinator wraps a successful result in a
			// one-item list.
			reply := append([]byte{0x81}, pparams...)
			query := ouroboros_mock.ConversationEntryInput{
				ProtocolId:  localstatequery.ProtocolId,
				MessageType: localstatequery.MessageTypeQuery,
			}
			result := func(data []byte) ouroboros_mock.ConversationEntryOutput {
				return ouroboros_mock.ConversationEntryOutput{
					ProtocolId: localstatequery.ProtocolId,
					IsResponse: true,
					Messages: []protocol.Message{
						localstatequery.NewMsgResult(data),
					},
				}
			}
			conversation := append(
				append(
					[]ouroboros_mock.ConversationEntry{},
					conversationHandshakeAcquire...,
				),
				query,
				result([]byte{tt.era}),
				query,
				result(reply),
			)
			runTest(
				t,
				conversation,
				func(t *testing.T, oConn *ouroboros.Connection) {
					params, err := oConn.LocalStateQuery().Client.
						GetCurrentProtocolParams()
					require.NoError(t, err)
					provider, ok := params.(lcommon.ProtocolParametersProtocolVersionProvider)
					require.True(t, ok)
					require.Equal(
						t,
						lcommon.ProtocolParametersProtocolVersion{Major: tt.major},
						provider.ProtocolParametersProtocolVersion(),
					)
					encoded, err := cbor.Encode(params)
					require.NoError(t, err)
					require.Equal(t, tt.cbor, hex.EncodeToString(encoded))
				},
			)
		})
	}
}
