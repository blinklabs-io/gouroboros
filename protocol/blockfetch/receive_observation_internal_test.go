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
	"crypto/sha256"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/pipeline"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

func TestReceiveRecorderBoundsAndImmutableSnapshots(t *testing.T) {
	t.Parallel()
	for _, capacity := range []int{-1, 0, 1_000_001} {
		_, err := NewReceiveRecorder(capacity)
		require.Error(t, err)
	}
	r, err := NewReceiveRecorder(1)
	require.NoError(t, err)
	encoded := []byte{0x82, 4, 0x80}
	hash := sha256.Sum256(encoded)
	o := r.begin(
		ReceiveRecord{
			Session: math.MaxUint64, RequestID: math.MaxUint64,
			ReceivedAt: time.Now(), Point: muxer.WritePoint{HashLength: 32, Hash: [32]byte{42}},
		},
		encoded,
	)
	require.NotNil(t, o)
	encoded[0] = 0xff
	records := r.Snapshot()
	require.Equal(t, hash, records[0].EncodedHash)
	require.Equal(t, uint64(math.MaxUint64), records[0].Session)
	records[0].Point.Hash[0] = 99
	require.Equal(t, byte(42), r.Snapshot()[0].Point.Hash[0])
	require.Nil(t, r.begin(ReceiveRecord{}, nil))
	require.Equal(t, uint64(1), r.Rejected())
	require.Len(t, r.Snapshot(), 1)
	require.Nil(
		t,
		r.begin(ReceiveRecord{Connection: strings.Repeat("x", 1025)}, nil),
	)
	require.Equal(t, uint64(2), r.Rejected())
}

func BenchmarkBlockReceiveRecorded(b *testing.B) {
	benchmarkBlockReceive(b,
		func(count int) (*Config, func()) {
			recorder, err := NewReceiveRecorder(count)
			require.NoError(b, err)
			return &Config{ReceiveRecorder: recorder}, func() {
				records := recorder.Snapshot()
				require.Len(b, records, count)
				require.Zero(b, recorder.Lost())
				require.Zero(b, recorder.Rejected())
				for _, record := range records {
					require.Equal(b, ReceiveFailureNone, record.Failure)
				}
			}
		},
		func(c *Client, kind uint, raw []byte) (protocol.Message, error) {
			return c.receiveMessageFromCbor(kind, raw)
		},
	)
	b.ReportMetric(
		float64(reflect.TypeFor[receiveObservation]().Size()),
		"B/slot",
	)
}

func TestReceiveRecorderContendedUpdateNeverWaits(t *testing.T) {
	t.Parallel()
	r, err := NewReceiveRecorder(1)
	require.NoError(t, err)
	o := r.begin(ReceiveRecord{ReceivedAt: time.Now()}, nil)
	require.NotNil(t, o)
	o.mu.Lock()
	called := false
	o.update(func(*ReceiveRecord) { called = true })
	o.mu.Unlock()
	require.False(t, called)
	require.Equal(t, uint64(1), r.Lost())
	require.True(t, r.Snapshot()[0].Lost)
}

func TestReceiveRecorderCannotOverwriteAfterCounterWrap(t *testing.T) {
	t.Parallel()
	r, err := NewReceiveRecorder(1)
	require.NoError(t, err)
	require.NotNil(t, r.begin(ReceiveRecord{Session: 42}, nil))
	r.next.Store(math.MaxUint64)
	require.Nil(t, r.begin(ReceiveRecord{Session: 99}, nil))
	require.Nil(t, r.begin(ReceiveRecord{Session: 99}, nil))
	records := r.Snapshot()
	require.Len(t, records, 1)
	require.Equal(t, uint64(42), records[0].Session)
	require.Equal(t, uint64(2), r.Rejected())
}

func TestReceiveObservationRetainsPendingReceiptAcrossProtocolInstances(
	t *testing.T,
) {
	t.Parallel()
	r, err := NewReceiveRecorder(2)
	require.NoError(t, err)
	c := newQueueTestClient(&Config{ReceiveRecorder: r})
	t.Cleanup(c.pipelineCancel)
	other := newQueueTestClient(&Config{ReceiveRecorder: r})
	t.Cleanup(other.pipelineCancel)
	session := c.WriteObservationSession()
	require.NotZero(t, session)
	require.NotEqual(t, session, other.WriteObservationSession())
	msg, _ := blockFetchShelleyMessage(t)
	encoded, err := msg.MarshalCBOR()
	require.NoError(t, err)
	_, err = c.receiveMessageFromCbor(MessageTypeBlock, encoded)
	require.NoError(t, err)
	c.initProtocol()
	require.Equal(t, session, c.WriteObservationSession())
	records := r.Snapshot()
	require.Len(t, records, 1)
	require.Equal(t, session, records[0].Session)
	require.False(t, records[0].ReceivedAt.IsZero())
	require.True(t, records[0].HandlingStartedAt.IsZero())
	require.True(t, records[0].CompletedAt.IsZero())
	require.Zero(t, r.Rejected())
	require.Zero(t, r.Lost())
}

func TestReceiveObservationDoesNotAttributePipelineDecodeToClient(
	t *testing.T,
) {
	p := blockFetchTestPipeline(t,
		func(context.Context, *pipeline.BlockItem) error { return nil },
		func(*pipeline.BlockItem) error { return nil },
	)
	t.Cleanup(func() { require.NoError(t, p.Stop(context.Background())) })
	r, err := NewReceiveRecorder(1)
	require.NoError(t, err)
	c := newQueueTestClient(
		&Config{ReceiveRecorder: r, Pipeline: p, RequestPipelining: true},
	)
	t.Cleanup(c.pipelineCancel)
	msg, point := blockFetchShelleyMessage(t)
	req := c.appendTestRequest(1)
	req.start, req.end = point, point
	require.NoError(t, c.handleStartBatch())
	require.NoError(
		t,
		c.handleBlock(c.observeReceivedMessage(msg, time.Now(), 0, 0)),
	)
	require.NoError(t, c.handleBatchDone())
	records := r.Snapshot()
	require.Len(t, records, 1)
	record := records[0]
	require.True(t, record.Pipeline)
	require.False(t, record.DecodeSucceeded)
	require.True(t, record.DecodeStartedAt.IsZero())
	require.True(t, record.DecodeCompletedAt.IsZero())
	require.True(t, record.CallbackStartedAt.IsZero())
	require.False(t, record.CorrelatedAt.IsZero())
	require.False(t, record.CompletedAt.IsZero())
	require.Equal(t, ReceiveFailureNone, record.Failure)
	require.Zero(t, r.Rejected())
	require.Zero(t, r.Lost())
}
