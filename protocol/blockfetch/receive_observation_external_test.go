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
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/stretchr/testify/require"
)

func TestReceiveObservationPreservesNativeFailureBoundaries(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"success", "wrapper", "decode", "header", "range", "consumer", "panic", "missing"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			recorder, err := blockfetch.NewReceiveRecorder(4)
			require.NoError(t, err)
			writes, err := muxer.NewWriteRecorder(2)
			require.NoError(t, err)
			wrapped, point := testBlock(t, 100)
			start, end := point, point
			failure := blockfetch.ReceiveFailureNone
			wantCallback := true
			switch name {
			case "wrapper":
				wrapped, failure, wantCallback = []byte{
					0xff,
				}, blockfetch.ReceiveFailureWrapper, false
			case "decode", "header":
				wrapped, err = cbor.Encode(
					blockfetch.WrappedBlock{
						Type:     ledger.BlockTypeBabbage,
						RawBlock: cbor.RawMessage{0x80},
					},
				)
				require.NoError(t, err)
				failure, wantCallback = blockfetch.ReceiveFailureHeader, false
				if name == "decode" {
					failure = blockfetch.ReceiveFailureDecode
				}
			case "range":
				start.Slot, end.Slot = 99, 99
				failure, wantCallback = blockfetch.ReceiveFailureRange, false
			case "missing":
				failure, wantCallback = blockfetch.ReceiveFailureProtocol, false
			case "consumer":
				failure = blockfetch.ReceiveFailureConsumer
			case "panic":
				failure = blockfetch.ReceiveFailureInterrupted
			}
			callbacks := make(chan blockfetch.CallbackContext, 1)
			opts := []blockfetch.BlockFetchOptionFunc{
				blockfetch.WithReceiveRecorder(recorder),
				blockfetch.WithWriteRecorder(writes),
			}
			if name == "missing" {
				opts = append(opts, blockfetch.WithBlockFunc(nil))
			}
			if name != "decode" && name != "missing" {
				opts = append(
					opts,
					blockfetch.WithBlockRawFunc(
						func(ctx blockfetch.CallbackContext, _ uint, _ []byte) error {
							callbacks <- ctx
							if name == "consumer" {
								return errors.New("consumer rejected body")
							}
							if name == "panic" {
								panic("consumer panic")
							}
							return nil
						},
					),
				)
			}
			messages := []protocol.Message{
				blockfetch.NewMsgStartBatch(),
				blockfetch.NewMsgBlock(wrapped),
			}
			if failure == blockfetch.ReceiveFailureNone {
				messages = append(messages, blockfetch.NewMsgBatchDone())
			}
			h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
				ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
				ouroboros_mock.ConversationEntryHandshakeNtNResponse,
				requestRangeInput(), batchOutput(messages...),
			}, opts...)
			closeHarness := sync.OnceFunc(func() { h.close(t) })
			t.Cleanup(closeHarness)
			id, err := h.client.RequestRange(
				t.Context(),
				blockfetch.RangeRequest{Start: start, End: end},
			)
			require.NoError(t, err)
			result := awaitRangeDone(
				t,
				h,
				failure != blockfetch.ReceiveFailureNone,
			)
			require.Equal(t, id, result.requestId)
			if failure == blockfetch.ReceiveFailureNone {
				require.NoError(t, result.err)
			} else {
				require.Error(t, result.err)
			}
			closeHarness()
			records := recorder.Snapshot()
			require.Len(t, records, 1)
			r := records[0]
			require.Equal(t, id, r.RequestID)
			require.Equal(t, start.Slot, r.Start.Slot)
			require.Equal(t, [32]byte(start.Hash), r.Start.Hash)
			require.Equal(t, end.Slot, r.End.Slot)
			require.Equal(t, [32]byte(end.Hash), r.End.Hash)
			require.Equal(t, failure, r.Failure)
			require.Equal(t, h.client.WriteObservationSession(), r.Session)
			require.NotZero(t, r.Session)
			require.NotEmpty(t, r.Connection)
			require.Equal(t, blockfetch.MessageTypeBlock, int(r.MessageType))
			require.False(t, r.ReceivedAt.IsZero())
			require.False(t, r.HandlingStartedAt.Before(r.ReceivedAt))
			require.False(t, r.CompletedAt.Before(r.HandlingStartedAt))
			require.False(t, r.Lost)
			require.Zero(t, recorder.Lost())
			require.Zero(t, recorder.Rejected())
			requestWrites := writes.Snapshot()
			require.Len(t, requestWrites, 1)
			require.Equal(t, r.Session, requestWrites[0].Metadata.Session)
			require.Equal(t, r.RequestID, requestWrites[0].Metadata.RequestID)
			if wantCallback {
				require.Len(t, callbacks, 1)
				callback := <-callbacks
				require.Equal(t, r.ID, callback.ReceiveObservationID)
				require.Equal(t, r.ReceivedAt, callback.ReceivedAt)
				require.Equal(t, [32]byte(point.Hash), r.Point.Hash)
				require.True(t, r.DecodeSucceeded)
				require.False(
					t,
					r.CallbackStartedAt.Before(r.DecodeCompletedAt),
				)
				if name == "panic" {
					require.True(t, r.CallbackCompletedAt.IsZero())
				} else {
					require.False(t, r.CallbackCompletedAt.IsZero())
				}
			} else {
				require.Empty(t, callbacks)
				require.True(t, r.CallbackStartedAt.IsZero())
			}
		})
	}
}

func TestReceiveObservationSeparatesQueueWaitFromDecode(t *testing.T) {
	t.Parallel()
	recorder, err := blockfetch.NewReceiveRecorder(4)
	require.NoError(t, err)
	blocks, err := fixtures.GenerateAlonzoChain(
		1,
		lcommon.Blake2b256{},
		10,
		5,
		2,
	)
	require.NoError(t, err)
	messages := []protocol.Message{blockfetch.NewMsgStartBatch()}
	for _, block := range blocks {
		wrapped, err := cbor.Encode(
			blockfetch.WrappedBlock{
				Type:     uint(block.Type()),
				RawBlock: cbor.RawMessage(block.Cbor()),
			},
		)
		require.NoError(t, err)
		messages = append(messages, blockfetch.NewMsgBlock(wrapped))
	}
	messages = append(messages, blockfetch.NewMsgBatchDone())
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseAt time.Time
	releaseOnce := sync.OnceFunc(
		func() { releaseAt = time.Now(); close(release) },
	)
	var calls uint64
	h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
		ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
		ouroboros_mock.ConversationEntryHandshakeNtNResponse,
		requestRangeInput(), batchOutput(messages...),
	}, blockfetch.WithReceiveRecorder(recorder), blockfetch.WithBlockRawFunc(func(blockfetch.CallbackContext, uint, []byte) error {
		calls++
		if calls == 1 {
			close(entered)
			<-release
		}
		return nil
	}))
	t.Cleanup(func() { releaseOnce(); h.close(t) })
	point := func(block ledger.Block) pcommon.Point {
		return pcommon.NewPoint(block.SlotNumber(), block.Hash().Bytes())
	}
	id, err := h.client.RequestRange(
		t.Context(),
		blockfetch.RangeRequest{Start: point(blocks[0]), End: point(blocks[1])},
	)
	require.NoError(t, err)
	select {
	case <-entered:
	case <-time.After(testTimeout):
		t.Fatal("first callback did not enter")
	}
	// The first callback is parked, so neither body can update its record
	// during this live snapshot. The read loop can still admit the second.
	require.Eventually(
		t,
		func() bool { return len(recorder.Snapshot()) == 2 },
		testTimeout,
		time.Millisecond,
	)
	releaseOnce()
	require.NoError(t, h.nextDone(t).err)
	h.close(t)
	records := recorder.Snapshot()
	require.Len(t, records, 2)
	second := records[1]
	require.Equal(t, id, second.RequestID)
	require.Equal(t, uint64(1), second.RangeIndex)
	require.Equal(t, blocks[1].SlotNumber(), second.Point.Slot)
	require.Equal(t, [32]byte(blocks[1].Hash().Bytes()), second.Point.Hash)
	require.Equal(t, [32]byte(blocks[0].Hash().Bytes()), second.ParentHash)
	require.False(t, second.ReceivedAt.After(releaseAt))
	require.False(t, second.HandlingStartedAt.Before(releaseAt))
	require.False(t, second.DecodeStartedAt.Before(second.HandlingStartedAt))
	require.False(t, second.DecodeCompletedAt.Before(second.DecodeStartedAt))
	require.Zero(t, recorder.Lost())
}

func TestReceiveObservationExhaustionPreservesDelivery(t *testing.T) {
	t.Parallel()
	recorder, err := blockfetch.NewReceiveRecorder(1)
	require.NoError(t, err)
	wrapped, point := testBlock(t, 100)
	h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
		ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
		ouroboros_mock.ConversationEntryHandshakeNtNResponse,
		requestRangeInput(), requestRangeInput(),
		batchOutput(
			blockfetch.NewMsgStartBatch(),
			blockfetch.NewMsgBlock(wrapped),
			blockfetch.NewMsgBatchDone(),
		),
		batchOutput(
			blockfetch.NewMsgStartBatch(),
			blockfetch.NewMsgBlock(wrapped),
			blockfetch.NewMsgBatchDone(),
		),
	}, blockfetch.WithReceiveRecorder(recorder))
	t.Cleanup(func() { h.close(t) })
	var ids []uint64
	for range 2 {
		id, err := h.client.RequestRange(
			t.Context(),
			blockfetch.RangeRequest{Start: point, End: point},
		)
		require.NoError(t, err)
		ids = append(ids, id)
	}
	for _, id := range ids {
		require.Equal(t, id, h.nextBlock(t).requestId)
		result := h.nextDone(t)
		require.Equal(t, id, result.requestId)
		require.NoError(t, result.err)
	}
	h.close(t)
	require.Len(t, recorder.Snapshot(), 1)
	require.Equal(t, uint64(1), recorder.Rejected())
}

func TestReceiveObservationRetainsRawLayoutFallback(t *testing.T) {
	t.Parallel()
	recorder, err := blockfetch.NewReceiveRecorder(1)
	require.NoError(t, err)
	raw, point := musashiBlockFixture(t)
	h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
		ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
		ouroboros_mock.ConversationEntryHandshakeNtNResponse,
		requestRangeInput(), batchOutput(blockfetch.NewMsgStartBatch(), blockfetch.NewMsgBlock(conwayTaggedWrappedBlock(t, raw)), blockfetch.NewMsgBatchDone()),
	}, blockfetch.WithReceiveRecorder(recorder), blockfetch.WithBlockRawFunc(func(blockfetch.CallbackContext, uint, []byte) error { return nil }))
	t.Cleanup(func() { h.close(t) })
	_, err = h.client.RequestRange(
		t.Context(),
		blockfetch.RangeRequest{Start: point, End: point},
	)
	require.NoError(t, err)
	require.NoError(t, h.nextDone(t).err)
	h.close(t)
	records := recorder.Snapshot()
	require.Len(t, records, 1)
	require.True(t, records[0].RawFallback)
	require.False(t, records[0].DecodeSucceeded)
	require.True(t, records[0].HasPoint)
	require.Equal(t, [32]byte(point.Hash), records[0].Point.Hash)
	require.Equal(t, blockfetch.ReceiveFailureNone, records[0].Failure)
}
