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
	"context"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

type tokenEvent struct {
	requestID uint64
	token     uint64
	slot      uint64
	done      bool
}

// newTokenHarness builds a pipelining client whose callbacks report the
// request ID and token of every block and range completion on one channel.
func newTokenHarness(
	t *testing.T,
	blocks ...[]byte,
) (*pipelineHarness, chan tokenEvent) {
	t.Helper()
	events := make(chan tokenEvent, 16)
	conversation := []ouroboros_mock.ConversationEntry{
		ouroboros_mock.ConversationEntryHandshakeRequestGeneric,
		ouroboros_mock.ConversationEntryHandshakeNtNResponse,
	}
	for range blocks {
		conversation = append(conversation, requestRangeInput())
	}
	for _, wrapped := range blocks {
		conversation = append(conversation, batchOutput(
			blockfetch.NewMsgStartBatch(),
			blockfetch.NewMsgBlock(wrapped),
			blockfetch.NewMsgBatchDone(),
		))
	}
	h := newPipelineHarness(
		t,
		conversation,
		blockfetch.WithBlockFunc(
			func(ctx blockfetch.CallbackContext, _ uint, block ledger.Block) error {
				events <- tokenEvent{
					requestID: ctx.RequestId,
					token:     ctx.RequestToken,
					slot:      block.SlotNumber(),
				}
				return nil
			},
		),
		blockfetch.WithRangeDoneFunc(
			func(ctx blockfetch.CallbackContext, _ error) error {
				events <- tokenEvent{
					requestID: ctx.RequestId,
					token:     ctx.RequestToken,
					done:      true,
				}
				return nil
			},
		),
	)
	return h, events
}

func nextTokenEvent(t *testing.T, events chan tokenEvent) tokenEvent {
	t.Helper()
	select {
	case ev := <-events:
		return ev
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for a callback")
	}
	return tokenEvent{}
}

// TestRequestRangeTokenEchoedInCallbacks verifies each request's token is
// reported for its block and its completion, and that requests made without a
// token report zero while RequestId is unchanged.
func TestRequestRangeTokenEchoedInCallbacks(t *testing.T) {
	defer goleak.VerifyNone(t)
	wrapped1, point1 := testBlock(t, 100)
	wrapped2, point2 := testBlock(t, 200)
	wrapped3, point3 := testBlock(t, 300)
	h, events := newTokenHarness(t, wrapped1, wrapped2, wrapped3)
	defer h.close(t)

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	tokens := []uint64{7777, 0, 42}
	points := []pcommon.Point{point1, point2, point3}
	ids := make([]uint64, 0, len(points))
	for i, point := range points {
		id, err := h.client.RequestRange(ctx, blockfetch.RangeRequest{
			Start:         point,
			End:           point,
			ExpectedBytes: 1024,
			Token:         tokens[i],
		})
		require.NoError(t, err)
		ids = append(ids, id)
	}
	require.Equal(t, []uint64{1, 2, 3}, ids)

	for i, slot := range []uint64{100, 200, 300} {
		require.Equal(
			t,
			tokenEvent{requestID: ids[i], token: tokens[i], slot: slot},
			nextTokenEvent(t, events),
		)
		require.Equal(
			t,
			tokenEvent{requestID: ids[i], token: tokens[i], done: true},
			nextTokenEvent(t, events),
		)
	}
}
