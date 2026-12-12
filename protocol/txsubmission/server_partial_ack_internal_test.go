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

package txsubmission

import (
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// pendingAck returns the acknowledgement of the request the server is
// waiting on, which is the count it put on the wire.
func (p *replyValidationPeer) pendingAck(t *testing.T) int {
	t.Helper()
	p.server.stateMu.Lock()
	defer p.server.stateMu.Unlock()
	require.NotNil(t, p.server.pendingTxIds)
	return p.server.pendingTxIds.ack
}

func (p *replyValidationPeer) outstanding() []TxIdAndSize {
	p.server.stateMu.Lock()
	defer p.server.stateMu.Unlock()
	return append([]TxIdAndSize(nil), p.server.outstandingTxIds...)
}

// TestServerAcknowledgesOnlyAPrefixOfOfferedIds pins that a server which
// processed the first IDs of a reply can acknowledge just those, leaving the
// rest announced and held for a later request, and that RequestTxIds then
// acknowledges everything held, the unprocessed tail included.
func TestServerAcknowledgesOnlyAPrefixOfOfferedIds(t *testing.T) {
	t.Parallel()
	peer := newReplyValidationPeer(t)
	all := smallTxIdAndSizes(8)
	peer.announceTxIds(t, all[:5])

	type result struct {
		txIds []TxIdAndSize
		err   error
	}
	resultChan := make(chan result, 1)
	go func() {
		txIds, err := peer.server.RequestTxIdsWithAck(false, 2, 3)
		resultChan <- result{txIds, err}
	}()
	peer.waitForRequest(t)
	require.Equal(t, 2, peer.pendingAck(t))
	peer.send(t, NewMsgReplyTxIds(all[5:8]))
	select {
	case got := <-resultChan:
		require.NoError(t, got.err)
		require.Equal(t, all[5:8], got.txIds)
	case <-time.After(time.Second):
		t.Fatal("RequestTxIdsWithAck did not return after its reply")
	}
	require.Equal(
		t, all[2:8], peer.outstanding(),
		"the unacknowledged tail stays held ahead of the new IDs",
	)

	go func() {
		txIds, err := peer.server.RequestTxIds(true, 1)
		resultChan <- result{txIds, err}
	}()
	peer.waitForRequest(t)
	require.Equal(
		t, 6, peer.pendingAck(t),
		"RequestTxIds acknowledges every ID held, not only the last reply",
	)
	peer.send(t, NewMsgReplyTxIds(smallTxIdAndSizes(9)[8:9]))
	select {
	case got := <-resultChan:
		require.NoError(t, got.err)
	case <-time.After(time.Second):
		t.Fatal("RequestTxIds did not return after its reply")
	}
	require.Len(t, peer.outstanding(), 1)
}

// TestServerRefusesAnIllegalAcknowledgement checks every request the
// acknowledgement can make illegal is refused before it is sent: more than
// the server holds, a negative count, a blocking request that leaves IDs
// unacknowledged, and a non-blocking request that leaves none.
func TestServerRefusesAnIllegalAcknowledgement(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		blocking bool
		ack      int
		req      int
		wantErr  error
	}{
		{
			"more than held", false, 6, 1,
			protocol.ErrProtocolViolationRequestExceeded,
		},
		{
			"negative", false, -1, 1,
			protocol.ErrProtocolViolationRequestExceeded,
		},
		{
			"blocking leaving IDs", true, 2, 1,
			protocol.ErrProtocolViolationInvalidMessage,
		},
		{
			"non-blocking leaving none", false, 5, 1,
			protocol.ErrProtocolViolationInvalidMessage,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			peer := newReplyValidationPeer(t)
			peer.announceTxIds(t, smallTxIdAndSizes(5))
			errChan := make(chan error, 1)
			go func() {
				_, err := peer.server.RequestTxIdsWithAck(
					tc.blocking, tc.ack, tc.req,
				)
				errChan <- err
			}()
			select {
			case err := <-errChan:
				require.ErrorIs(t, err, tc.wantErr)
			case <-peer.outbound:
				t.Fatal("the server sent an illegal acknowledgement")
			case <-time.After(pendingBytesWindow):
				t.Fatal("the request was neither refused nor sent")
			}
		})
	}
}

// TestServerBlockingRequestAcknowledgesEverythingHeld is the paired legal
// case: a blocking request that acknowledges every ID held is sent.
func TestServerBlockingRequestAcknowledgesEverythingHeld(t *testing.T) {
	t.Parallel()
	peer := newReplyValidationPeer(t)
	peer.announceTxIds(t, smallTxIdAndSizes(5))
	go func() { _, _ = peer.server.RequestTxIdsWithAck(true, 5, 1) }()
	peer.waitForRequest(t)
	require.Equal(t, 5, peer.pendingAck(t))
}
