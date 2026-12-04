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

package blockfetch_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	ouroboros "github.com/blinklabs-io/gouroboros"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/stretchr/testify/require"
)

var errPreDecodeRefused = errors.New("pre-decode check refused the block")

// The Musashi fixture is a block the typed Conway decoder rejects, so a
// request that reaches the decoder fails with "decode Conway block error".
// Failing with the pre-decode error shows the check ran before the decode
// error was acted on; the receive record shows the decode never started.

func newPreDecodeRecorder(t *testing.T) *blockfetch.ReceiveRecorder {
	t.Helper()
	recorder, err := blockfetch.NewReceiveRecorder(4)
	require.NoError(t, err)
	return recorder
}

func requireRefusedBeforeDecode(
	t *testing.T,
	recorder *blockfetch.ReceiveRecorder,
) {
	t.Helper()
	records := recorder.Snapshot()
	require.Len(t, records, 1)
	require.Equal(t, blockfetch.ReceiveFailureConsumer, records[0].Failure)
	require.True(t, records[0].HasBlockType)
	require.True(t, records[0].DecodeStartedAt.IsZero())
}

func TestBlockPreDecodeFuncRefusesRangeBlockBeforeDecode(t *testing.T) {
	raw, point := musashiBlockFixture(t)
	recorder := newPreDecodeRecorder(t)
	conversation := append(
		conversationHandshakeRequestRange,
		ouroboros_mock.ConversationEntryOutput{
			ProtocolId: blockfetch.ProtocolId,
			IsResponse: true,
			Messages: []protocol.Message{
				blockfetch.NewMsgStartBatch(),
				blockfetch.NewMsgBlock(conwayTaggedWrappedBlock(t, raw)),
				blockfetch.NewMsgBatchDone(),
			},
		},
		ouroboros_mock.ConversationEntrySleep{Duration: 100 * time.Millisecond},
		ouroboros_mock.ConversationEntryClose{},
	)
	seen := make(chan []byte, 1)
	blockCalled := make(chan struct{}, 1)
	connErr := runTestExpectingError(
		t,
		conversation,
		func(t *testing.T, oConn *ouroboros.Connection) {
			require.NoError(
				t,
				oConn.BlockFetch().Client.GetBlockRange(point, point),
			)
		},
		ouroboros.WithBlockFetchConfig(blockfetch.Config{
			SkipBlockValidation: true,
			ReceiveRecorder:     recorder,
			BlockPreDecodeFunc: func(
				_ blockfetch.CallbackContext,
				blockType uint,
				block []byte,
			) error {
				require.Equal(t, uint(ledger.BlockTypeConway), blockType)
				seen <- bytes.Clone(block)
				return errPreDecodeRefused
			},
			BlockFunc: func(
				_ blockfetch.CallbackContext,
				_ uint,
				_ ledger.Block,
			) error {
				blockCalled <- struct{}{}
				return nil
			},
		}),
	)
	require.ErrorIs(t, connErr, errPreDecodeRefused)
	requireRefusedBeforeDecode(t, recorder)
	select {
	case got := <-seen:
		require.Equal(t, raw, got)
	default:
		require.Fail(t, "BlockPreDecodeFunc was not called")
	}
	select {
	case <-blockCalled:
		require.Fail(t, "BlockFunc was called for a refused block")
	default:
	}
}

func TestBlockPreDecodeFuncRefusesSingleBlockBeforeDecode(t *testing.T) {
	raw, point := musashiBlockFixture(t)
	recorder := newPreDecodeRecorder(t)
	conversation := append(
		conversationHandshakeRequestRange,
		ouroboros_mock.ConversationEntryOutput{
			ProtocolId: blockfetch.ProtocolId,
			IsResponse: true,
			Messages: []protocol.Message{
				blockfetch.NewMsgStartBatch(),
				blockfetch.NewMsgBlock(conwayTaggedWrappedBlock(t, raw)),
				blockfetch.NewMsgBatchDone(),
			},
		},
		ouroboros_mock.ConversationEntrySleep{Duration: 100 * time.Millisecond},
		ouroboros_mock.ConversationEntryClose{},
	)
	connErr := runTestExpectingError(
		t,
		conversation,
		func(t *testing.T, oConn *ouroboros.Connection) {
			_, err := oConn.BlockFetch().Client.GetBlock(point)
			require.ErrorIs(t, err, errPreDecodeRefused)
		},
		ouroboros.WithBlockFetchConfig(blockfetch.Config{
			SkipBlockValidation: true,
			ReceiveRecorder:     recorder,
			BlockPreDecodeFunc: func(
				blockfetch.CallbackContext,
				uint,
				[]byte,
			) error {
				return errPreDecodeRefused
			},
		}),
	)
	require.ErrorIs(t, connErr, errPreDecodeRefused)
	requireRefusedBeforeDecode(t, recorder)
}

// TestBlockPreDecodeFuncPassesAcceptedBlock covers the accepting case: the
// check sees the exact wire bytes, and a block it accepts is delivered as
// before.
func TestBlockPreDecodeFuncPassesAcceptedBlock(t *testing.T) {
	raw, point := musashiBlockFixture(t)
	conversation := append(
		conversationHandshakeRequestRange,
		ouroboros_mock.ConversationEntryOutput{
			ProtocolId: blockfetch.ProtocolId,
			IsResponse: true,
			Messages: []protocol.Message{
				blockfetch.NewMsgStartBatch(),
				blockfetch.NewMsgBlock(conwayTaggedWrappedBlock(t, raw)),
				blockfetch.NewMsgBatchDone(),
			},
		},
	)
	order := make(chan string, 2)
	doneChan := make(chan struct{}, 1)
	runTest(
		t,
		conversation,
		func(t *testing.T, oConn *ouroboros.Connection) {
			require.NoError(
				t,
				oConn.BlockFetch().Client.GetBlockRange(point, point),
			)
			select {
			case <-doneChan:
			case <-time.After(5 * time.Second):
				require.Fail(t, "BatchDoneFunc was not called within timeout")
			}
			require.Equal(t, "pre-decode", <-order)
			require.Equal(t, "raw", <-order)
		},
		ouroboros.WithBlockFetchConfig(blockfetch.Config{
			SkipBlockValidation: true,
			BlockPreDecodeFunc: func(
				_ blockfetch.CallbackContext,
				_ uint,
				block []byte,
			) error {
				if !bytes.Equal(raw, block) {
					return errors.New("pre-decode check saw other bytes")
				}
				order <- "pre-decode"
				return nil
			},
			BlockRawFunc: func(
				_ blockfetch.CallbackContext,
				_ uint,
				_ []byte,
			) error {
				order <- "raw"
				return nil
			},
			BatchDoneFunc: func(_ blockfetch.CallbackContext) error {
				doneChan <- struct{}{}
				return nil
			},
		}),
	)
}
