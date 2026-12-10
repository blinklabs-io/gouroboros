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

package blockfetch

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/stretchr/testify/require"
)

// A peer that answers inside RequestRange, so the blocks and the completion
// reach the callbacks before RequestRange returns the request ID, still report
// the caller's token.
func TestRequestRangeTokenReportedBeforeReturn(t *testing.T) {
	const token = 9001
	type event struct {
		requestID uint64
		token     uint64
		done      bool
	}
	events := make(chan event, 4)
	p := newIdlePeer(t, &Config{
		RequestPipelining:   true,
		SkipBlockValidation: true,
		BlockFunc: func(ctx CallbackContext, _ uint, _ ledger.Block) error {
			events <- event{requestID: ctx.RequestId, token: ctx.RequestToken}
			return nil
		},
		RangeDoneFunc: func(ctx CallbackContext, _ error) error {
			events <- event{
				requestID: ctx.RequestId,
				token:     ctx.RequestToken,
				done:      true,
			}
			return nil
		},
	})
	c := p.client
	blockMsg, point := queueTestBlock(t, 100, lcommon.Blake2b256{})
	requestData, err := cbor.Encode(NewMsgRequestRange(point, point))
	require.NoError(t, err)
	wantOutbound := p.outboundRead.value() +
		binary.Size(muxer.SegmentHeader{}) + len(requestData)
	returned := false
	c.afterRangeSend = func() {
		c.afterRangeSend = nil
		// The hook runs once the request is queued, not once the send loop
		// has moved the protocol to Busy. A peer answers only after it has
		// read the request, and by then the state has moved, so wait for the
		// same thing.
		p.waitForOutboundBytes(t, wantOutbound)
		p.send(t, NewMsgStartBatch())
		p.send(t, blockMsg)
		p.send(t, NewMsgBatchDone())
		for _, wantDone := range []bool{false, true} {
			select {
			case ev := <-events:
				require.False(t, returned)
				require.Equal(
					t,
					event{requestID: 1, token: token, done: wantDone},
					ev,
				)
			case <-time.After(3 * time.Second):
				t.Error("callback did not run before RequestRange returned")
			}
		}
	}

	id, err := c.RequestRange(context.Background(), RangeRequest{
		Start:         point,
		End:           point,
		ExpectedBytes: 1,
		Token:         token,
	})
	returned = true

	require.NoError(t, err)
	require.Equal(t, uint64(1), id)
}
