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
	"errors"
	"io"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/pipeline"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

const blockFetchTestShelleyEta0 = "829749cb2701843214ae3aee67ae12ec9bdb3502e060ac0b75275d0f52af349c"

func blockFetchShelleyMessage(t *testing.T) (*MsgBlock, pcommon.Point) {
	t.Helper()
	var fixture testdata.TestBlock
	for _, block := range testdata.GetTestBlocks() {
		if block.Name == "Shelley" {
			fixture = block
			break
		}
	}
	require.NotEmpty(t, fixture.Cbor)
	block, err := ledger.NewBlockFromCbor(fixture.BlockType, fixture.Cbor)
	require.NoError(t, err)
	wrapped, err := cbor.Encode(WrappedBlock{
		Type:     fixture.BlockType,
		RawBlock: cbor.RawMessage(fixture.Cbor),
	})
	require.NoError(t, err)
	return NewMsgBlock(wrapped), pcommon.NewPoint(
		block.SlotNumber(),
		block.Hash().Bytes(),
	)
}

func blockFetchTestPipeline(
	t *testing.T,
	validator pipeline.ChainContextValidator,
	apply pipeline.ApplyFunc,
) *pipeline.BlockPipeline {
	t.Helper()
	verifyConfig, err := testdata.ShelleyVerifyConfig()
	require.NoError(t, err)
	p := pipeline.NewBlockPipeline(
		pipeline.WithDecodeWorkers(1),
		pipeline.WithValidateWorkers(1),
		pipeline.WithBlockTypeResolver(
			func(context.Context, []byte) (uint, error) {
				return ledger.BlockTypeShelley, nil
			},
		),
		pipeline.WithEta0(blockFetchTestShelleyEta0),
		pipeline.WithSlotsPerKesPeriod(129600),
		pipeline.WithVerifyConfig(verifyConfig),
		pipeline.WithVerifyConfigProvider(
			func(context.Context, *pipeline.BlockItem) (lcommon.VerifyConfig, error) {
				return verifyConfig, nil
			},
		),
		pipeline.WithChainContextValidator(validator),
		pipeline.WithApplyFunc(apply),
	)
	require.NoError(t, p.Start(context.Background()))
	return p
}

func preparePipelineBatch(
	t *testing.T,
	c *Client,
	msg *MsgBlock,
	point pcommon.Point,
) *rangeRequest {
	t.Helper()
	req := c.appendTestRequest(1)
	req.start = point
	req.end = point
	require.NoError(t, c.handleStartBatch())
	require.NoError(t, c.handleBlock(msg))
	return req
}

func TestPipelineBatchFencesAtCompletion(t *testing.T) {
	applyStarted := make(chan struct{})
	releaseApply := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseApply) }) }
	p := blockFetchTestPipeline(
		t,
		func(context.Context, *pipeline.BlockItem) error { return nil },
		func(*pipeline.BlockItem) error {
			close(applyStarted)
			<-releaseApply
			return nil
		},
	)
	t.Cleanup(func() {
		release()
		require.NoError(t, p.Stop(context.Background()))
	})
	completion := make(chan error, 1)
	c := newQueueTestClient(&Config{
		Pipeline:          p,
		RequestPipelining: true,
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			completion <- err
			return nil
		},
	})
	t.Cleanup(c.pipelineCancel)
	msg, point := blockFetchShelleyMessage(t)
	preparePipelineBatch(t, c, msg, point)
	select {
	case <-applyStarted:
	case <-time.After(time.Second):
		t.Fatal("pipeline apply did not start")
	}

	done := make(chan error, 1)
	go func() { done <- c.handleBatchDone() }()
	select {
	case err := <-done:
		t.Fatalf("BatchDone completed before ordered apply: %v", err)
	default:
	}
	release()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("BatchDone did not complete after ordered apply")
	}
	require.NoError(t, <-completion)
}

func TestPipelineBatchReportsTailValidationFailure(t *testing.T) {
	rejected := errors.New("wrong active era")
	applyCalled := make(chan struct{}, 1)
	p := blockFetchTestPipeline(
		t,
		func(context.Context, *pipeline.BlockItem) error { return rejected },
		func(*pipeline.BlockItem) error {
			applyCalled <- struct{}{}
			return nil
		},
	)
	t.Cleanup(func() { require.NoError(t, p.Stop(context.Background())) })
	completion := make(chan error, 1)
	c := newQueueTestClient(&Config{
		Pipeline:          p,
		RequestPipelining: true,
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			completion <- err
			return nil
		},
	})
	t.Cleanup(c.pipelineCancel)
	msg, point := blockFetchShelleyMessage(t)
	preparePipelineBatch(t, c, msg, point)

	err := c.handleBatchDone()
	require.ErrorIs(t, err, rejected)
	require.ErrorIs(t, <-completion, rejected)
	select {
	case <-applyCalled:
		t.Fatal("rejected block reached ApplyFunc")
	default:
	}
}

func TestPipelineBlockTypeMismatchPrecedesBlockFetchTypedDecode(t *testing.T) {
	var allegra testdata.TestBlock
	for _, fixture := range testdata.GetTestBlocks() {
		if fixture.Name == "Allegra" {
			allegra = fixture
			break
		}
	}
	require.NotEmpty(t, allegra.Cbor)
	var fields []cbor.RawMessage
	_, err := cbor.Decode(allegra.Cbor, &fields)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(fields), 2)
	fields[1] = cbor.RawMessage{0x00}
	raw, err := cbor.Encode(fields)
	require.NoError(t, err)
	_, err = ledger.NewBlockFromCbor(ledger.BlockTypeMary, raw)
	require.Error(t, err, "the peer-selected decoder must reject the fixture")
	info, err := rawBlockHeaderInfoFromCbor(raw, 0)
	require.NoError(t, err)

	verifyConfig, err := testdata.ShelleyVerifyConfig()
	require.NoError(t, err)
	p := pipeline.NewBlockPipeline(
		pipeline.WithDecodeWorkers(1),
		pipeline.WithValidateWorkers(1),
		pipeline.WithBlockTypeResolver(
			func(context.Context, []byte) (uint, error) {
				return ledger.BlockTypeAllegra, nil
			},
		),
		pipeline.WithEta0(blockFetchTestShelleyEta0),
		pipeline.WithSlotsPerKesPeriod(129600),
		pipeline.WithVerifyConfig(verifyConfig),
		pipeline.WithVerifyConfigProvider(
			func(context.Context, *pipeline.BlockItem) (lcommon.VerifyConfig, error) {
				return verifyConfig, nil
			},
		),
		pipeline.WithChainContextValidator(
			func(context.Context, *pipeline.BlockItem) error { return nil },
		),
		pipeline.WithApplyFunc(func(*pipeline.BlockItem) error { return nil }),
	)
	require.NoError(t, p.Start(context.Background()))
	t.Cleanup(func() { require.NoError(t, p.Stop(context.Background())) })
	wrapper, err := cbor.Encode(WrappedBlock{
		Type:     ledger.BlockTypeMary,
		RawBlock: cbor.RawMessage(raw),
	})
	require.NoError(t, err)
	c := newQueueTestClient(&Config{Pipeline: p})
	t.Cleanup(c.pipelineCancel)
	req := c.appendTestRequest(1)
	req.start = info.point
	req.end = info.point
	require.NoError(t, c.handleStartBatch())
	require.NoError(t, c.handleBlock(NewMsgBlock(wrapper)))
	require.ErrorIs(t, c.handleBatchDone(), pipeline.ErrBlockTypeMismatch)
}

func TestPipelineBatchShutdownReportsProtocolError(t *testing.T) {
	for _, directProtocolStop := range []bool{false, true} {
		name := "client stop"
		if directProtocolStop {
			name = "protocol stop"
		}
		t.Run(name, func(t *testing.T) {
			applyStarted := make(chan struct{})
			releaseApply := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(releaseApply) }) }
			p := blockFetchTestPipeline(
				t,
				func(context.Context, *pipeline.BlockItem) error { return nil },
				func(*pipeline.BlockItem) error {
					close(applyStarted)
					<-releaseApply
					return nil
				},
			)
			t.Cleanup(func() {
				release()
				require.NoError(t, p.Stop(context.Background()))
			})
			completion := make(chan error, 1)
			peer := newInMemoryPeer(t, &Config{
				Pipeline:          p,
				RequestPipelining: true,
				RangeDoneFunc: func(_ CallbackContext, err error) error {
					completion <- err
					return nil
				},
			}, true, make(chan error, 1))
			c := peer.client
			msg, point := blockFetchShelleyMessage(t)
			preparePipelineBatch(t, c, msg, point)
			<-applyStarted

			fenceStarted := make(chan struct{})
			c.testBatchFence = func() { close(fenceStarted) }
			done := make(chan error, 1)
			go func() { done <- c.handleBatchDone() }()
			<-fenceStarted
			stopDone := make(chan error, 1)
			if directProtocolStop {
				proto := c.ProtocolInstance()
				proto.Stop(context.Background())
				go func() {
					<-proto.DoneChan()
					stopDone <- nil
				}()
			} else {
				go func() { stopDone <- c.Stop(context.Background()) }()
			}
			select {
			case err := <-done:
				require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
				require.NotErrorIs(t, err, context.Canceled)
			case <-time.After(time.Second):
				t.Fatal("shutdown did not unblock the batch fence")
			}
			select {
			case err := <-stopDone:
				require.NoError(t, err)
			case <-time.After(time.Second):
				t.Fatal("shutdown remained blocked behind the batch fence")
			}
			callbackErr := <-completion
			require.ErrorIs(t, callbackErr, protocol.ErrProtocolShuttingDown)
			require.NotErrorIs(t, callbackErr, context.Canceled)
		})
	}
}

func TestPointInRange(t *testing.T) {
	start := pcommon.NewPoint(100, []byte("start"))
	end := pcommon.NewPoint(200, []byte("end"))
	tests := []struct {
		name  string
		point pcommon.Point
		want  bool
	}{
		{name: "before", point: pcommon.NewPoint(99, []byte("before"))},
		{
			name:  "inside",
			point: pcommon.NewPoint(150, []byte("inside")),
			want:  true,
		},
		{name: "after", point: pcommon.NewPoint(201, []byte("after"))},
		{name: "start", point: start, want: true},
		{name: "end", point: end, want: true},
		// Slot bounds only: a same-slot block with another hash (Byron EBB
		// and first main block) is accepted here and vetted by recordBlock.
		{
			name:  "same slot as start, other hash",
			point: pcommon.NewPoint(100, []byte("other")),
			want:  true,
		},
		{
			name:  "same slot as end, other hash",
			point: pcommon.NewPoint(200, []byte("other")),
			want:  true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := pointInRange(test.point, start, end); got != test.want {
				t.Fatalf("pointInRange() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestBatchDoneRejectsIncompleteRequestedRange(t *testing.T) {
	var completionErr error
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			completionErr = err
			return nil
		},
	})

	req := c.appendTestRequest(1024)
	req.start = pcommon.NewPoint(100, []byte("start"))
	req.end = pcommon.NewPoint(200, []byte("end"))

	require.NoError(t, c.handleStartBatch())

	err := c.handleBatchDone()
	require.Error(
		t,
		err,
		"BatchDone must reject a batch that never delivered the requested range",
	)
	require.Error(
		t,
		completionErr,
		"RangeDoneFunc must not report an incomplete range as successful",
	)
}

func TestRangeRequestCumulativeBudgets(t *testing.T) {
	now := time.Now()
	t.Run("exact byte boundary and overflow", func(t *testing.T) {
		req := &rangeRequest{id: 1, deadline: now.Add(time.Minute)}
		require.NoError(t, req.chargeBlock(now, 4, 3, 7))
		require.NoError(t, req.chargeBlock(now, 3, 3, 7))
		err := req.chargeBlock(now, 1, 3, 7)
		require.ErrorIs(t, err, ErrRangeByteLimit)
		require.Equal(t, uint64(2), req.blocksReceived)
		require.Equal(t, uint64(7), req.bytesReceived)
	})

	t.Run("block count", func(t *testing.T) {
		req := &rangeRequest{id: 2, deadline: now.Add(time.Minute)}
		require.NoError(t, req.chargeBlock(now, 1, 1, 2))
		err := req.chargeBlock(now, 1, 1, 2)
		require.ErrorIs(t, err, ErrRangeBlockLimit)
	})

	t.Run("total deadline", func(t *testing.T) {
		req := &rangeRequest{id: 3, deadline: now}
		err := req.chargeBlock(now, 1, 1, 1)
		require.ErrorIs(t, err, ErrRangeTimeout)
		require.Zero(t, req.blocksReceived)
		require.Zero(t, req.bytesReceived)
	})

	t.Run("overflow-safe byte accumulation", func(t *testing.T) {
		req := &rangeRequest{
			id:            4,
			deadline:      now.Add(time.Minute),
			bytesReceived: math.MaxUint64,
		}
		err := req.chargeBlock(now, 1, 2, math.MaxUint64)
		require.ErrorIs(t, err, ErrRangeByteLimit)
	})
}

func TestHandleBlockRejectsRangeBytesBeforeDecodeOrDelivery(t *testing.T) {
	delivered := false
	c := newQueueTestClient(&Config{
		MaxRangeBytes: 3,
		BlockRawFunc: func(CallbackContext, uint, []byte) error {
			delivered = true
			return nil
		},
	})
	req := c.appendTestRequest(1)
	req.started = true
	req.deadline = time.Now().Add(time.Minute)
	msg := NewMsgBlock([]byte{0xff})
	msg.SetCbor([]byte{0x01, 0x02, 0x03, 0x04})

	err := c.handleBlock(msg)
	require.ErrorIs(t, err, ErrRangeByteLimit)
	require.False(t, delivered)
	require.Zero(t, req.blocksReceived)
	require.Zero(t, req.bytesReceived)
}

func TestRangeTotalDeadlineDoesNotRenewAfterBlock(t *testing.T) {
	done := make(chan error, 1)
	blockDelivered := make(chan struct{})
	first, firstPoint := queueTestBlock(t, 100, lcommon.Blake2b256{})
	_, lastPoint := queueTestBlock(
		t,
		200,
		lcommon.Blake2b256(firstPoint.Hash),
	)
	cfg := &Config{
		RequestPipelining:   true,
		SkipBlockValidation: true,
		BatchStartTimeout:   time.Second,
		BlockTimeout:        2 * time.Second,
		RangeTimeout:        500 * time.Millisecond,
		BlockRawFunc: func(CallbackContext, uint, []byte) error {
			close(blockDelivered)
			return nil
		},
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			done <- err
			return nil
		},
	}
	p := newIdlePeer(t, cfg)
	start := time.Now()
	outboundStart := p.outboundRead.value()
	_, err := p.client.RequestRange(context.Background(), RangeRequest{
		Start:         firstPoint,
		End:           lastPoint,
		ExpectedBytes: 1024,
	})
	require.NoError(t, err)
	requestData, err := cbor.Encode(NewMsgRequestRange(firstPoint, lastPoint))
	require.NoError(t, err)
	p.waitForOutboundBytes(
		t,
		outboundStart+binary.Size(muxer.SegmentHeader{})+len(requestData),
	)
	p.send(t, NewMsgStartBatch())
	p.send(t, first)
	select {
	case <-blockDelivered:
	case <-time.After(time.Second):
		t.Fatal("progress block was not delivered before the total deadline")
	}

	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrRangeTimeout)
		require.Less(t, time.Since(start), cfg.BlockTimeout)
	case <-time.After(2 * time.Second):
		t.Fatal("range total deadline did not stop a progressing batch")
	}
}

func TestRangeDeadlineWaitsForActiveCallback(t *testing.T) {
	done := make(chan error, 1)
	callbackStarted := make(chan struct{})
	releaseCallback := make(chan struct{})
	block, point := queueTestBlock(t, 100, lcommon.Blake2b256{})
	c := newQueueTestClient(&Config{
		RequestPipelining:   true,
		SkipBlockValidation: true,
		RangeTimeout:        time.Second,
		BlockRawFunc: func(CallbackContext, uint, []byte) error {
			close(callbackStarted)
			<-releaseCallback
			return nil
		},
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			done <- err
			return nil
		},
	})
	req := c.appendTestRequest(1024)
	req.start = point
	req.end = point
	req.started = true
	req.retired = make(chan struct{})
	handlerDone := make(chan error, 1)
	go func() { handlerDone <- c.handleBlock(block) }()
	select {
	case <-callbackStarted:
	case <-time.After(time.Second):
		t.Fatal("block callback did not start")
	}
	req.deadline = time.Now().Add(25 * time.Millisecond)
	go c.watchRangeDeadline(req)
	select {
	case err := <-done:
		t.Fatalf("range retired while its block callback was active: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	close(releaseCallback)
	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrRangeTimeout)
	case <-time.After(time.Second):
		t.Fatal("range deadline was not reported after callback returned")
	}
	require.NoError(t, <-handlerDone)
}

func TestRangeDeadlineWaitsForEveryActiveDelivery(t *testing.T) {
	done := make(chan error, 2)
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeTimeout:      time.Second,
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			done <- err
			return nil
		},
	})
	active := c.appendTestRequest(1)
	active.retired = make(chan struct{})
	timedOut := c.appendTestRequest(1)
	timedOut.retired = make(chan struct{})
	timedOut.deadline = time.Now().Add(25 * time.Millisecond)

	active.deliveryMu.Lock()
	go c.watchRangeDeadline(timedOut)
	select {
	case err := <-done:
		t.Fatalf("range retired while another delivery was active: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	active.deliveryMu.Unlock()
	for range 2 {
		select {
		case err := <-done:
			require.ErrorIs(t, err, ErrRangeTimeout)
		case <-time.After(time.Second):
			t.Fatal("range deadline did not retire every protocol request")
		}
	}
}

func TestRangeDeadlineCompletionCanDeliverOnRestartedProtocol(t *testing.T) {
	block, point := queueTestBlock(t, 100, lcommon.Blake2b256{})
	restarted := newQueueTestClient(&Config{}).ProtocolInstance()
	callbackDone := make(chan error, 1)
	var c *Client
	c = newQueueTestClient(&Config{
		RequestPipelining:   true,
		SkipBlockValidation: true,
		BlockRawFunc: func(CallbackContext, uint, []byte) error {
			return nil
		},
		RangeDoneFunc: func(_ CallbackContext, _ error) error {
			req := c.appendTestRequest(1)
			req.protocol = restarted
			req.start = point
			req.end = point
			req.started = true
			req.retired = make(chan struct{})
			callbackDone <- c.handleBlock(block)
			return nil
		},
	})
	old := c.appendTestRequest(1)
	old.retired = make(chan struct{})
	old.deadline = time.Now().Add(25 * time.Millisecond)
	go c.watchRangeDeadline(old)

	select {
	case err := <-callbackDone:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal(
			"old range completion blocked delivery on the restarted protocol",
		)
	}
}

func TestAcceptedRangeIgnoresCallerDeadlineAfterAdmission(t *testing.T) {
	const rangeTimeout = 2 * time.Second
	p := newIdlePeer(t, &Config{
		RequestPipelining: true,
		RangeTimeout:      rangeTimeout,
		RangeDoneFunc: func(CallbackContext, error) error {
			return nil
		},
	})
	ctx, cancel := context.WithTimeout(
		context.Background(),
		250*time.Millisecond,
	)
	defer cancel()
	point := pcommon.NewPoint(1, []byte{1})
	_, err := p.client.RequestRange(ctx, RangeRequest{
		Start:         point,
		End:           point,
		ExpectedBytes: 1,
	})
	require.NoError(t, err)
	cancel()

	p.client.queueMutex.Lock()
	require.Len(t, p.client.queue, 1)
	deadline := p.client.queue[0].deadline
	p.client.queueMutex.Unlock()
	require.WithinDuration(
		t,
		time.Now().Add(rangeTimeout),
		deadline,
		time.Second,
	)

	select {
	case <-p.client.ProtocolInstance().DoneChan():
		t.Fatal("caller context cancellation stopped an accepted range")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestExpiredRangeRejectsTerminalResponse(t *testing.T) {
	for _, test := range []struct {
		name   string
		handle func(*Client) error
	}{
		{
			name: "no blocks",
			handle: func(c *Client) error {
				return c.handleNoBlocks()
			},
		},
		{
			name: "batch done",
			handle: func(c *Client) error {
				return c.handleBatchDone()
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var completionErr error
			c := newQueueTestClient(&Config{
				RequestPipelining: true,
				RangeDoneFunc: func(_ CallbackContext, err error) error {
					completionErr = err
					return nil
				},
			})
			req := c.appendTestRequest(1)
			req.retired = make(chan struct{})
			req.deadline = time.Now().Add(-time.Nanosecond)
			if test.name == "batch done" {
				req.started = true
				req.end = pcommon.NewPoint(1, []byte{1})
				req.lastPoint = req.end
				req.hasLastPoint = true
			}

			err := test.handle(c)
			require.ErrorIs(t, err, ErrRangeTimeout)
			require.ErrorIs(t, completionErr, ErrRangeTimeout)
		})
	}
}

func TestRangeDeadlineCancelsBlockedPipelineSubmit(t *testing.T) {
	msg, point := blockFetchShelleyMessage(t)
	var wrapped WrappedBlock
	_, err := cbor.Decode(msg.WrappedBlock, &wrapped)
	require.NoError(t, err)
	verifyConfig, err := testdata.ShelleyVerifyConfig()
	require.NoError(t, err)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	blockPipeline := pipeline.NewBlockPipeline(
		pipeline.WithDecodeWorkers(1),
		pipeline.WithValidateWorkers(1),
		pipeline.WithBlockTypeResolver(
			func(context.Context, []byte) (uint, error) { return ledger.BlockTypeShelley, nil },
		),
		pipeline.WithEta0(blockFetchTestShelleyEta0),
		pipeline.WithSlotsPerKesPeriod(129600),
		pipeline.WithVerifyConfig(verifyConfig),
		pipeline.WithVerifyConfigProvider(
			func(context.Context, *pipeline.BlockItem) (lcommon.VerifyConfig, error) { return verifyConfig, nil },
		),
		pipeline.WithChainContextValidator(
			func(context.Context, *pipeline.BlockItem) error { close(entered); <-release; return nil },
		),
		pipeline.WithMaxRawCborBytes(2*uint64(len(wrapped.RawBlock))),
		pipeline.WithApplyFunc(func(*pipeline.BlockItem) error { return nil }),
	)
	require.NoError(t, blockPipeline.Start(context.Background()))
	defer func() { unblock(); require.NoError(t, blockPipeline.Stop(context.Background())) }()
	require.NoError(t, blockPipeline.Submit(
		context.Background(),
		wrapped.Type,
		wrapped.RawBlock,
		pcommon.Tip{},
	))
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first block did not enter validation")
	}

	done := make(chan error, 1)
	cfg := &Config{
		RequestPipelining:   true,
		SkipBlockValidation: true,
		BatchStartTimeout:   time.Second,
		BlockTimeout:        time.Second,
		RangeTimeout:        200 * time.Millisecond,
		Pipeline:            blockPipeline,
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			done <- err
			return nil
		},
	}
	p := newIdlePeer(t, cfg)
	outboundStart := p.outboundRead.value()
	_, err = p.client.RequestRange(context.Background(), RangeRequest{
		Start:         point,
		End:           point,
		ExpectedBytes: 1024,
	})
	require.NoError(t, err)
	requestData, err := cbor.Encode(NewMsgRequestRange(point, point))
	require.NoError(t, err)
	p.waitForOutboundBytes(
		t,
		outboundStart+binary.Size(muxer.SegmentHeader{})+len(requestData),
	)
	p.send(t, NewMsgStartBatch())
	p.send(t, msg)

	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrRangeTimeout)
	case <-time.After(time.Second):
		t.Fatal("range deadline did not cancel blocked pipeline admission")
	}
}

func TestRangeDeadlineBoundsAdmissionWait(t *testing.T) {
	c := newQueueTestClient(&Config{RangeTimeout: 25 * time.Millisecond})
	<-c.rangeSendToken
	defer func() { c.rangeSendToken <- struct{}{} }()
	started := time.Now()
	_, err := c.sendRequestRange(
		context.Background(),
		pcommon.NewPoint(1, []byte{1}),
		pcommon.NewPoint(2, []byte{2}),
		deliveryCallback,
		false,
		1,
		true,
		0,
		0,
	)
	require.ErrorIs(t, err, ErrRangeTimeout)
	require.Less(t, time.Since(started), time.Second)
}

func TestBlockFetchZeroRangeLimitsUseSecureDefaults(t *testing.T) {
	c := newQueueTestClient(&Config{})
	require.Equal(t, DefaultMaxBlocksPerRange, c.maxBlocksPerRange())
	require.Equal(t, DefaultMaxRangeBytes, c.maxRangeBytes())
	require.Equal(t, DefaultRangeTimeout, c.rangeTimeout())
	require.Equal(
		t,
		BusyTimeout+time.Duration(DefaultMaxBlocksPerRange+1)*StreamingTimeout,
		DefaultRangeTimeout,
	)
}

func TestRangeRequestDefaultBlockLimitAllowsInclusiveSecurityWindow(
	t *testing.T,
) {
	require.Equal(
		t,
		uint64(pipeline.DefaultMaxPendingBlocks+1),
		DefaultMaxBlocksPerRange,
	)
	req := &rangeRequest{deadline: time.Now().Add(time.Hour)}
	for range DefaultMaxBlocksPerRange {
		require.NoError(t, req.chargeBlock(
			time.Now(),
			1,
			DefaultMaxBlocksPerRange,
			DefaultMaxRangeBytes,
		))
	}
	require.Equal(t, DefaultMaxBlocksPerRange, req.blocksReceived)
	require.ErrorIs(t, req.chargeBlock(
		time.Now(),
		1,
		DefaultMaxBlocksPerRange,
		DefaultMaxRangeBytes,
	), ErrRangeBlockLimit)
}

// shutdownRaceIterations bounds how many times a test drives a select whose
// cases are all ready. Go chooses uniformly at random among ready cases, so
// correct code passes every iteration while a branch that discards an
// already-reported result is caught with high probability.
const shutdownRaceIterations = 200

// closedDoneChan returns an already-closed protocol done channel, so protocol
// shutdown is observable before the call under test runs.
func closedDoneChan() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

// TestWaitForBatchStartPreservesResultAtShutdown verifies waitForBatchStart
// reports a batch-start outcome that arrived before protocol shutdown became
// observable, whichever ready select branch runs.
func TestWaitForBatchStartPreservesResultAtShutdown(t *testing.T) {
	startErr := errors.New("request failed")
	tests := []struct {
		name        string
		resultReady bool
		result      error
		want        error
	}{
		{
			name:        "request error before shutdown",
			resultReady: true,
			result:      startErr,
			want:        startErr,
		},
		{
			name:        "batch started before shutdown",
			resultReady: true,
		},
		{
			// A shutdown with nothing reported stays a shutdown, and must
			// not synthesize a batch-start result.
			name: "shutdown without a request result",
			want: protocol.ErrProtocolShuttingDown,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &Client{}
			for i := range shutdownRaceIterations {
				req := &rangeRequest{startChan: make(chan error, 1)}
				if test.resultReady {
					req.startChan <- test.result
				}
				require.ErrorIsf(
					t,
					client.waitForBatchStart(req, closedDoneChan()),
					test.want,
					"iteration %d",
					i,
				)
			}
		})
	}
}

// TestAwaitBlockPreservesResultAtShutdown verifies awaitBlock reports the
// block and the completion a request already has when protocol shutdown is
// observable at the same time.
func TestAwaitBlockPreservesResultAtShutdown(t *testing.T) {
	rangeErr := errors.New("batch completed before requested range end")
	block := &ledger.BabbageBlock{}
	tests := []struct {
		name          string
		bufferedBlock ledger.Block
		resultReady   bool
		result        error
		wantBlock     ledger.Block
		wantErr       error
	}{
		{
			name:          "complete range reports its block",
			bufferedBlock: block,
			resultReady:   true,
			wantBlock:     block,
		},
		{
			name:          "incomplete range error survives shutdown",
			bufferedBlock: block,
			resultReady:   true,
			result:        rangeErr,
			wantErr:       rangeErr,
		},
		{
			name:        "no blocks error survives shutdown",
			resultReady: true,
			result:      ErrNoBlocks,
			wantErr:     ErrNoBlocks,
		},
		{
			name:        "completed batch without a block reports no blocks",
			resultReady: true,
			wantErr:     ErrNoBlocks,
		},
		{
			// A shutdown with no completion stays a shutdown, and must not
			// report a delivered block as a complete range.
			name:          "shutdown without a completion",
			bufferedBlock: block,
			wantErr:       protocol.ErrProtocolShuttingDown,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &Client{}
			for i := range shutdownRaceIterations {
				req := &rangeRequest{
					blockChan: make(chan ledger.Block, 1),
					doneChan:  make(chan error, 1),
				}
				if test.bufferedBlock != nil {
					req.blockChan <- test.bufferedBlock
				}
				if test.resultReady {
					req.doneChan <- test.result
				}
				gotBlock, gotErr := client.awaitBlock(
					req,
					closedDoneChan(),
					0,
				)
				require.ErrorIsf(t, gotErr, test.wantErr, "iteration %d", i)
				if test.wantBlock == nil {
					require.Nilf(t, gotBlock, "iteration %d", i)
				} else {
					require.Samef(
						t,
						test.wantBlock,
						gotBlock,
						"iteration %d",
						i,
					)
				}
			}
		})
	}
}

func queueTestBlock(
	t *testing.T,
	slot uint64,
	prevHash lcommon.Blake2b256,
) (*MsgBlock, pcommon.Point) {
	t.Helper()
	blk := ledger.BabbageBlock{BlockHeader: &ledger.BabbageBlockHeader{}}
	blk.BlockHeader.Body.BlockNumber = slot
	blk.BlockHeader.Body.Slot = slot
	blk.BlockHeader.Body.PrevHash = prevHash
	blk.BlockHeader.Body.VrfKey = make([]byte, 32)
	blk.BlockHeader.Body.VrfResult = lcommon.VrfResult{
		Output: make([]byte, 64),
		Proof:  make([]byte, 80),
	}
	blk.BlockHeader.Body.OpCert.HotVkey = make([]byte, 32)
	blk.BlockHeader.Body.OpCert.Signature = make([]byte, 64)
	blk.BlockHeader.Signature = make([]byte, 448)
	blockCbor, err := cbor.Encode(blk)
	require.NoError(t, err)
	_, err = cbor.Decode(blockCbor, &blk)
	require.NoError(t, err)
	wrapped, err := cbor.Encode(WrappedBlock{
		Type:     ledger.BlockTypeBabbage,
		RawBlock: cbor.RawMessage(blockCbor),
	})
	require.NoError(t, err)
	return NewMsgBlock(wrapped), pcommon.NewPoint(slot, blk.Hash().Bytes())
}

func TestRangeDeliveryValidation(t *testing.T) {
	firstMsg, firstPoint := queueTestBlock(t, 100, lcommon.Blake2b256{})
	firstHash := lcommon.Blake2b256(firstPoint.Hash)
	middleMsg, middlePoint := queueTestBlock(t, 200, firstHash)
	middleHash := lcommon.Blake2b256(middlePoint.Hash)
	lastMsg, lastPoint := queueTestBlock(t, 300, middleHash)

	tests := []struct {
		name      string
		messages  []*MsgBlock
		wantError string
	}{
		{
			name:     "complete linked range",
			messages: []*MsgBlock{firstMsg, middleMsg, lastMsg},
		},
		{
			name:      "missing range end",
			messages:  []*MsgBlock{firstMsg, middleMsg},
			wantError: "before requested range end",
		},
		{
			name:      "missing range start",
			messages:  []*MsgBlock{middleMsg, lastMsg},
			wantError: "does not match requested range start",
		},
		{
			name:      "duplicate block",
			messages:  []*MsgBlock{firstMsg, firstMsg},
			wantError: "duplicate block",
		},
		{
			name:      "missing interior block",
			messages:  []*MsgBlock{firstMsg, lastMsg},
			wantError: "does not follow previous range point",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var completionErr error
			c := newQueueTestClient(&Config{
				RequestPipelining:   true,
				SkipBlockValidation: true,
				BlockFunc: func(CallbackContext, uint, ledger.Block) error {
					return nil
				},
				RangeDoneFunc: func(_ CallbackContext, err error) error {
					completionErr = err
					return nil
				},
			})
			req := c.appendTestRequest(1024)
			req.start = firstPoint
			req.end = lastPoint

			require.NoError(t, c.handleStartBatch())
			var gotErr error
			for _, msg := range test.messages {
				gotErr = c.handleBlock(msg)
				if gotErr != nil {
					break
				}
			}
			if gotErr == nil {
				gotErr = c.handleBatchDone()
			}
			if test.wantError == "" {
				require.NoError(t, gotErr)
				require.NoError(t, completionErr)
				return
			}
			require.ErrorContains(t, gotErr, test.wantError)
			require.ErrorContains(t, completionErr, test.wantError)
		})
	}
}

// newQueueTestClient builds a client whose protocol was never started. The
// outstanding-request queue and the in-flight byte accounting do not touch the
// network, so they can be exercised directly.
func newQueueTestClient(cfg *Config) *Client {
	return NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  &net.TCPAddr{},
			RemoteAddr: &net.TCPAddr{},
		},
	}, cfg)
}

// newInMemoryPeer is the shared transport fixture for queue tests that need a
// live muxer. ouroboros-mock emits one muxer segment per message, so it cannot
// inject the multi-segment oversized messages exercised by the Idle ingress
// tests below.
func newInMemoryPeer(
	t *testing.T,
	cfg *Config,
	startMuxer bool,
	errorChan chan error,
) *idlePeer {
	t.Helper()
	localConn, peerConn := net.Pipe()
	m := muxer.New(localConn)
	if startMuxer {
		m.Start()
	}
	peerDone := make(chan struct{})
	outboundRead := &peerByteCounter{wakeup: make(chan struct{}, 1)}
	go func() {
		_, _ = io.Copy(outboundRead, peerConn)
		close(peerDone)
	}()
	c := NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  localConn.LocalAddr(),
			RemoteAddr: localConn.RemoteAddr(),
		},
		Muxer:     m,
		ErrorChan: errorChan,
		Mode:      protocol.ProtocolModeNodeToNode,
	}, cfg)
	c.Start()
	t.Cleanup(func() {
		proto := c.ProtocolInstance()
		proto.Stop(context.Background())
		select {
		case <-proto.DoneChan():
		case <-time.After(time.Second):
			t.Error("protocol did not stop")
		}
		c.failOutstandingForProtocol(
			c.ProtocolInstance(),
			protocol.ErrProtocolShuttingDown,
		)
		_ = m.Stop(context.Background())
		_ = peerConn.Close()
		select {
		case <-peerDone:
		case <-time.After(time.Second):
			t.Error("peer drain did not stop")
		}
	})
	return &idlePeer{
		client:       c,
		conn:         peerConn,
		errorChan:    errorChan,
		outboundRead: outboundRead,
	}
}

// newStartedQueueTestClient provides a live protocol send queue while draining
// the other side of an in-memory connection. It deliberately sends no peer
// responses, leaving accepted requests outstanding for queue assertions.
func newStartedQueueTestClient(t *testing.T, cfg *Config) *Client {
	t.Helper()
	return newInMemoryPeer(t, cfg, false, nil).client
}

func (c *Client) appendTestRequest(reservedBytes uint64) *rangeRequest {
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	c.nextRequestId++
	req := &rangeRequest{
		id:            c.nextRequestId,
		protocol:      c.ProtocolInstance(),
		delivery:      deliveryCallback,
		pipelined:     true,
		reservedBytes: reservedBytes,
		startChan:     make(chan error, 1),
		blockChan:     make(chan ledger.Block, 1),
		doneChan:      make(chan error, 1),
	}
	c.queue = append(c.queue, req)
	c.inFlightBytes += reservedBytes
	return req
}

// TestQueueRejectsResponseWithNoOutstandingRequest covers a peer answering
// when nothing was asked for.
func TestQueueRejectsResponseWithNoOutstandingRequest(t *testing.T) {
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeDoneFunc: func(CallbackContext, error) error {
			return nil
		},
	})
	require.ErrorContains(
		t,
		c.handleStartBatch(),
		"no outstanding range request",
	)
	require.ErrorContains(
		t,
		c.handleBatchDone(),
		"no outstanding range request",
	)
	require.ErrorContains(t, c.handleNoBlocks(), "no outstanding range request")
}

// TestQueueExcessBatchDoneIsNotAppliedToNextRequest is the negative case for
// FIFO attribution: once a request is retired, a further MsgBatchDone must be
// rejected instead of completing the request behind it.
func TestQueueExcessBatchDoneIsNotAppliedToNextRequest(t *testing.T) {
	completions := make(chan uint64, 4)
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeDoneFunc: func(ctx CallbackContext, err error) error {
			require.NoError(t, err)
			completions <- ctx.RequestId
			return nil
		},
	})
	first := c.appendTestRequest(1024)
	second := c.appendTestRequest(1024)
	first.end = pcommon.NewPoint(100, []byte("first"))
	first.lastPoint = first.end
	first.hasLastPoint = true

	require.NoError(t, c.handleStartBatch())
	require.True(t, first.started)
	require.False(t, second.started)
	require.NoError(t, c.handleBatchDone())
	require.Equal(t, uint64(1), <-completions)

	// The second request is now at the head but has never been started, so a
	// further BatchDone belongs to nothing.
	require.ErrorContains(t, c.handleBatchDone(), "in the wrong order")
	c.queueMutex.Lock()
	queueLen := len(c.queue)
	c.queueMutex.Unlock()
	require.Equal(t, 1, queueLen, "the queue must still hold request 2")
	require.Len(t, completions, 0, "request 2 must not be reported complete")
	select {
	case err := <-second.doneChan:
		t.Fatalf("request 2 was resolved by an excess BatchDone: %v", err)
	default:
	}
}

// TestQueueRejectsBlockBeforeStartBatch covers a peer streaming a block for a
// request the head entry has not started.
func TestQueueRejectsBlockBeforeStartBatch(t *testing.T) {
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeDoneFunc: func(CallbackContext, error) error {
			return nil
		},
	})
	c.appendTestRequest(1024)
	require.ErrorContains(
		t,
		c.handleBlock(NewMsgBlock([]byte{0x80})),
		"in the wrong order",
	)
}

// TestQueueRetiredBytesAreReleased covers the in-flight accounting: retiring a
// request returns its reserved bytes to the budget.
func TestQueueRetiredBytesAreReleased(t *testing.T) {
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeDoneFunc: func(CallbackContext, error) error {
			return nil
		},
	})
	req := c.appendTestRequest(4096)
	req.end = pcommon.NewPoint(100, []byte("block"))
	req.lastPoint = req.end
	req.hasLastPoint = true
	c.queueMutex.Lock()
	inFlight := c.inFlightBytes
	c.queueMutex.Unlock()
	require.Equal(t, uint64(4096), inFlight)

	require.NoError(t, c.handleStartBatch())
	require.NoError(t, c.handleBatchDone())
	c.queueMutex.Lock()
	inFlight = c.inFlightBytes
	queueLen := len(c.queue)
	c.queueMutex.Unlock()
	require.Equal(t, uint64(0), inFlight)
	require.Equal(t, 0, queueLen)
}

// TestInFlightCapacityAdmitsOversizedRequestOnEmptyQueue verifies a range
// whose expected size exceeds the whole bound is still admitted when nothing
// else is outstanding, so an oversized range cannot stall forever.
func TestInFlightCapacityAdmitsOversizedRequestOnEmptyQueue(t *testing.T) {
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		MaxInFlightBytes:  1024,
	})
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	require.True(t, c.hasInFlightCapacityLocked(1024*1024))
}

// TestInFlightCapacityBlocksAtBound verifies that a request which does not fit
// is held until the existing request retires.
func TestInFlightCapacityBlocksAtBound(t *testing.T) {
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		MaxInFlightBytes:  1024,
	})
	req := c.appendTestRequest(1024)
	c.queueMutex.Lock()
	require.False(t, c.hasInFlightCapacityLocked(1024))
	c.queueMutex.Unlock()

	// Releasing the outstanding request makes room again
	c.queueMutex.Lock()
	c.removeLocked(req)
	require.True(t, c.hasInFlightCapacityLocked(1024))
	c.queueMutex.Unlock()
}

// TestInFlightCapacityDefaultsBound verifies an unset MaxInFlightBytes
// resolves to the documented default rather than to zero, which would admit
// nothing.
func TestInFlightCapacityDefaultsBound(t *testing.T) {
	c := newQueueTestClient(&Config{RequestPipelining: true})
	require.Equal(t, DefaultMaxInFlightBytes, c.maxInFlightBytes())
}

func TestInFlightCapacityDoesNotOverflow(t *testing.T) {
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		MaxInFlightBytes:  math.MaxUint64,
	})
	c.appendTestRequest(math.MaxUint64)
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	require.False(t, c.hasInFlightCapacityLocked(1))
}

// TestConcurrentAdmissionRespectsInFlightBound pins the recheck under the send
// token: two callers released into the admission path together both pass the
// capacity check made before the token, so without the recheck the second is
// admitted past MaxInFlightBytes.
func TestConcurrentAdmissionRespectsInFlightBound(t *testing.T) {
	c := newStartedQueueTestClient(t, &Config{
		RequestPipelining: true,
		MaxInFlightBytes:  1,
		RangeDoneFunc: func(CallbackContext, error) error {
			return nil
		},
	})

	var arrived sync.WaitGroup
	arrived.Add(2)
	release := make(chan struct{})
	c.beforeRequestAdmission = func() {
		arrived.Done()
		<-release
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := c.RequestRange(ctx, RangeRequest{ExpectedBytes: 1})
			results <- err
		}()
	}
	arrived.Wait()
	close(release)

	// Both callers reached the admission boundary while the queue was empty.
	// Exactly one may reserve the entire bound; the other must be held back by
	// the recheck under the same lock as reservation.
	select {
	case err := <-results:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("no request was admitted")
	}
	select {
	case err := <-results:
		t.Fatalf("second request was admitted past the bound: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	c.queueMutex.Lock()
	require.Len(t, c.queue, 1)
	require.Equal(t, uint64(1), c.inFlightBytes)
	c.queueMutex.Unlock()
	cancel()
	select {
	case err := <-results:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("waiting RequestRange did not return after cancellation")
	}
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	require.Len(t, c.queue, 1)
	require.Equal(t, uint64(1), c.inFlightBytes)
}

// TestInFlightWaitDoesNotBlockOtherCallers covers the wedge: a pipelined
// caller parked on the in-flight byte bound must not hold the send token,
// because every other request path shares it. GetBlockRange and GetBlock pass
// context.Background(), so a caller wedged behind the parked request would
// only be released by protocol shutdown.
func TestInFlightWaitDoesNotBlockOtherCallers(t *testing.T) {
	c := newStartedQueueTestClient(t, &Config{
		RequestPipelining: true,
		MaxInFlightBytes:  1,
		RangeDoneFunc: func(CallbackContext, error) error {
			return nil
		},
	})
	waiting := make(chan struct{})
	var waitingOnce sync.Once
	c.beforeInFlightWait = func() {
		waitingOnce.Do(func() { close(waiting) })
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The first request takes the whole bound. The test peer never answers,
	// so nothing retires it and nothing releases capacity.
	_, err := c.RequestRange(ctx, RangeRequest{ExpectedBytes: 1})
	require.NoError(t, err)

	// The second request cannot be admitted and parks on the byte bound.
	blocked := make(chan error, 1)
	go func() {
		_, err := c.RequestRange(ctx, RangeRequest{ExpectedBytes: 1})
		blocked <- err
	}()
	select {
	case <-waiting:
	case err := <-blocked:
		t.Fatalf("second request was not held by the byte bound: %v", err)
	case <-time.After(time.Second):
		t.Fatal("second request never reached the in-flight wait")
	}

	// A concurrent GetBlockRange must still reach the wire. It blocks
	// afterwards waiting for MsgStartBatch, which the test peer never sends,
	// so the observable is its queue entry rather than its return.
	legacyDone := make(chan error, 1)
	go func() {
		legacyDone <- c.GetBlockRange(pcommon.Point{}, pcommon.Point{})
	}()
	require.Eventually(
		t,
		func() bool {
			c.queueMutex.Lock()
			defer c.queueMutex.Unlock()
			for _, queued := range c.queue {
				if !queued.pipelined {
					return true
				}
			}
			return false
		},
		time.Second,
		time.Millisecond,
		"GetBlockRange never queued its request: it is wedged behind a RequestRange parked on the in-flight byte bound",
	)

	// The parked request is still parked, holding nothing.
	select {
	case err := <-blocked:
		t.Fatalf("second request was admitted past the bound: %v", err)
	default:
	}
	cancel()
	select {
	case err := <-blocked:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("parked RequestRange did not return after cancellation")
	}
	c.failOutstandingForProtocol(
		c.ProtocolInstance(),
		protocol.ErrProtocolShuttingDown,
	)
	select {
	case err := <-legacyDone:
		require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
	case <-time.After(time.Second):
		t.Fatal("GetBlockRange was not released by shutdown")
	}
}

func TestRequestRangeContextCancelsBlockedSend(t *testing.T) {
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		MaxInFlightBytes:  1,
		RangeDoneFunc: func(CallbackContext, error) error {
			return nil
		},
	})
	// A protocol that has not started queues what it is sent without writing
	// it, so filling its send queue leaves the request blocked after
	// reservation rather than already queued.
	proto := c.ProtocolInstance()
	for {
		fillCtx, fillCancel := context.WithTimeout(
			context.Background(),
			10*time.Millisecond,
		)
		err := proto.SendMessageContext(fillCtx, NewMsgClientDone())
		fillCancel()
		if err != nil {
			require.ErrorIs(t, err, context.DeadlineExceeded)
			break
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	results := make(chan error, 1)
	go func() {
		_, err := c.RequestRange(ctx, RangeRequest{ExpectedBytes: 1})
		results <- err
	}()

	require.Eventually(t, func() bool {
		c.queueMutex.Lock()
		defer c.queueMutex.Unlock()
		return len(c.queue) == 1 && c.inFlightBytes == 1
	}, time.Second, time.Millisecond)
	cancel()
	select {
	case err := <-results:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("RequestRange remained blocked after cancellation")
	}
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	require.Empty(t, c.queue)
	require.Zero(t, c.inFlightBytes)
}

func TestOldProtocolShutdownDoesNotFailRestartedRequests(t *testing.T) {
	var completions []uint64
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeDoneFunc: func(ctx CallbackContext, _ error) error {
			completions = append(completions, ctx.RequestId)
			return nil
		},
	})
	oldProto := c.ProtocolInstance()
	c.initProtocol()
	newProto := c.ProtocolInstance()
	req := c.appendTestRequest(1)

	c.failOutstandingForProtocol(
		oldProto,
		protocol.ErrProtocolShuttingDown,
	)
	c.queueMutex.Lock()
	require.Len(t, c.queue, 1)
	require.Same(t, req, c.queue[0])
	require.Equal(t, uint64(1), c.inFlightBytes)
	c.queueMutex.Unlock()
	require.Empty(t, completions)
	select {
	case err := <-req.doneChan:
		t.Fatalf("old protocol shutdown resolved restarted request: %v", err)
	default:
	}

	c.failOutstandingForProtocol(
		newProto,
		protocol.ErrProtocolShuttingDown,
	)
	require.Equal(t, []uint64{req.id}, completions)
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	require.Empty(t, c.queue)
	require.Zero(t, c.inFlightBytes)
}

func TestShutdownWatcherContainsRangeDonePanic(t *testing.T) {
	errorChan := make(chan error, 1)
	c := NewClient(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  &net.TCPAddr{},
			RemoteAddr: &net.TCPAddr{},
		},
		ErrorChan: errorChan,
	}, &Config{
		RequestPipelining: true,
		RangeDoneFunc: func(CallbackContext, error) error {
			panic("injected range completion callback panic")
		},
	})
	req := c.appendTestRequest(1)
	proto := c.ProtocolInstance()
	done := c.startShutdownWatcher(proto)
	proto.Stop(context.Background())

	select {
	case err := <-errorChan:
		require.ErrorIs(t, err, protocol.ErrHandlerPanic)
		require.ErrorContains(t, err, "shutdown watcher")
		require.ErrorContains(
			t, err, "injected range completion callback panic",
		)
	case <-time.After(5 * time.Second):
		t.Fatal("range completion callback panic was not reported")
	}
	select {
	case err := <-req.doneChan:
		require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
	case <-time.After(time.Second):
		t.Fatal("shutdown did not resolve the outstanding range")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown watcher did not return after callback panic")
	}
}

func TestNonPipelinedShutdownCallsBatchDone(t *testing.T) {
	completions := make(chan uint64, 2)
	c := newQueueTestClient(&Config{
		BatchDoneFunc: func(ctx CallbackContext) error {
			completions <- ctx.RequestId
			return nil
		},
	})
	req := c.appendTestRequest(1)
	req.pipelined = false
	req.started = true

	c.failOutstandingForProtocol(
		c.ProtocolInstance(),
		protocol.ErrProtocolShuttingDown,
	)

	select {
	case id := <-completions:
		require.Equal(t, req.id, id)
	case <-time.After(time.Second):
		t.Fatal("non-pipelined shutdown did not report batch completion")
	}
	select {
	case id := <-completions:
		t.Fatalf(
			"non-pipelined shutdown reported completion twice for request %d",
			id,
		)
	default:
	}
}

func TestConcurrentRequestResolutionCallsRangeDoneOnce(t *testing.T) {
	callbackErr := errors.New("range completion callback failed")
	callbacks := make(chan struct{}, 2)
	c := newQueueTestClient(&Config{
		RequestPipelining: true,
		RangeDoneFunc: func(CallbackContext, error) error {
			callbacks <- struct{}{}
			return callbackErr
		},
	})
	req := c.appendTestRequest(1)
	start := make(chan struct{})
	resolved := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			resolved <- c.resolve(req, protocol.ErrProtocolShuttingDown)
		}()
	}
	close(start)
	for range 2 {
		<-resolved
	}

	select {
	case <-callbacks:
	case <-time.After(time.Second):
		t.Fatal("request resolution did not call RangeDoneFunc")
	}
	select {
	case <-callbacks:
		t.Fatal("concurrent request resolution called RangeDoneFunc twice")
	default:
	}
	select {
	case err := <-req.doneChan:
		require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
	default:
		t.Fatal("request resolution did not notify the caller")
	}
	select {
	case err := <-req.doneChan:
		t.Fatalf("request resolution notified the caller twice: %v", err)
	default:
	}
}

func TestNonPipelinedNoBlocksDoesNotCallBatchDone(t *testing.T) {
	completions := make(chan uint64, 1)
	c := newQueueTestClient(&Config{
		BatchDoneFunc: func(ctx CallbackContext) error {
			completions <- ctx.RequestId
			return nil
		},
	})
	req := c.appendTestRequest(1)
	req.pipelined = false

	require.NoError(t, c.handleNoBlocks())
	select {
	case id := <-completions:
		t.Fatalf("no-blocks response reported completion for request %d", id)
	default:
	}
}

func TestNonPipelinedBatchDoneErrorCallsBatchDoneOnce(t *testing.T) {
	callbackErr := errors.New("batch callback failed")
	completions := make(chan uint64, 2)
	c := newQueueTestClient(&Config{
		BatchDoneFunc: func(ctx CallbackContext) error {
			completions <- ctx.RequestId
			return callbackErr
		},
	})
	req := c.appendTestRequest(1)
	req.pipelined = false
	req.started = true
	req.end = pcommon.NewPoint(1, []byte("end"))
	req.lastPoint = req.end
	req.hasLastPoint = true

	require.ErrorIs(t, c.handleBatchDone(), callbackErr)
	require.Equal(t, req.id, <-completions)
	select {
	case id := <-completions:
		t.Fatalf("batch completion reported twice for request %d", id)
	default:
	}
}

// idleLimitObservationWindow bounds the out-of-agency rejection checks below.
const idleLimitObservationWindow = time.Second

// idlePeer drives a client attached to a real muxer over an in-memory
// connection. The ouroboros-mock conversation harness cannot express these
// cases: it puts each message in a single muxer segment, and a segment
// payload is capped at muxer.SegmentMaxPayloadLength, so it cannot deliver a
// mainnet-sized block at all.
type idlePeer struct {
	client       *Client
	conn         net.Conn
	errorChan    chan error
	outboundRead *peerByteCounter
}

type peerByteCounter struct {
	mu     sync.Mutex
	count  int
	wakeup chan struct{}
}

func (c *peerByteCounter) Write(data []byte) (int, error) {
	c.mu.Lock()
	c.count += len(data)
	c.mu.Unlock()
	select {
	case c.wakeup <- struct{}{}:
	default:
	}
	return len(data), nil
}

func (c *peerByteCounter) value() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count
}

func (p *idlePeer) waitForOutboundBytes(t *testing.T, total int) {
	t.Helper()
	deadline := time.After(time.Second)
	for p.outboundRead.value() < total {
		select {
		case <-p.outboundRead.wakeup:
		case <-deadline:
			t.Fatalf(
				"peer read %d outbound bytes, want %d",
				p.outboundRead.value(),
				total,
			)
		}
	}
}

func newIdlePeer(t *testing.T, cfg *Config) *idlePeer {
	t.Helper()
	errorChan := make(chan error, 10)
	return newInMemoryPeer(t, cfg, true, errorChan)
}

// send writes a message to the client as raw muxer segments, splitting it
// across segments the way Protocol.sendLoop does for an oversized payload.
// net.Pipe is unbuffered, so this returns only once the client's muxer has
// read every byte.
func (p *idlePeer) send(t *testing.T, msg protocol.Message) {
	t.Helper()
	data, err := cbor.Encode(msg)
	require.NoError(t, err)
	require.NotEmpty(t, data)
	for len(data) > 0 {
		chunkLen := min(len(data), muxer.SegmentMaxPayloadLength)
		segment := muxer.NewSegment(ProtocolId, data[:chunkLen], true)
		require.NotNil(t, segment)
		require.NoError(
			t,
			binary.Write(p.conn, binary.BigEndian, segment.SegmentHeader),
		)
		_, err := p.conn.Write(segment.Payload)
		require.NoError(t, err)
		data = data[chunkLen:]
	}
}

// completeOneBatch drives a single pipelined request to completion so the
// client's state machine returns to Idle through MsgBatchDone, which is the
// state a peer's next MsgBlock can arrive in.
func (p *idlePeer) completeOneBatch(t *testing.T, done chan error) {
	t.Helper()
	blockMsg, point := queueTestBlock(t, 100, lcommon.Blake2b256{})
	outboundStart := p.outboundRead.value()
	_, err := p.client.RequestRange(
		context.Background(),
		RangeRequest{Start: point, End: point, ExpectedBytes: 1},
	)
	require.NoError(t, err)
	requestData, err := cbor.Encode(NewMsgRequestRange(point, point))
	require.NoError(t, err)
	p.waitForOutboundBytes(
		t,
		outboundStart+binary.Size(muxer.SegmentHeader{})+len(requestData),
	)
	p.send(t, NewMsgStartBatch())
	p.send(t, blockMsg)
	p.send(t, NewMsgBatchDone())
	select {
	case err := <-done:
		require.NoError(t, err)
	case err := <-p.errorChan:
		t.Fatalf(
			"unexpected protocol error before the batch completed: %s",
			err,
		)
	case <-time.After(5 * time.Second):
		t.Fatal("the first range request never completed")
	}
}

// bigBlockMsg returns a MsgBlock whose encoded size exceeds
// IdleMaxPendingMessageBytes. Its body is one maximum-size mainnet block body,
// which is what a real peer streams during catch-up sync.
func bigBlockMsg(t *testing.T) protocol.Message {
	t.Helper()
	msg := NewMsgBlock(make([]byte, DefaultRequestExpectedBytes))
	encoded, err := cbor.Encode(msg)
	require.NoError(t, err)
	require.Greater(t, len(encoded), IdleMaxPendingMessageBytes)
	require.LessOrEqual(t, len(encoded), PipelinedIdleMaxPendingMessageBytes)
	return msg
}

func TestRequestPipeliningRaisesIdleMessageLimit(t *testing.T) {
	for _, test := range []struct {
		name              string
		requestPipelining bool
		wantLimit         int
	}{
		{
			name:      "without pipelining",
			wantLimit: IdleMaxPendingMessageBytes,
		},
		{
			name:              "with pipelining",
			requestPipelining: true,
			wantLimit:         PipelinedIdleMaxPendingMessageBytes,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &Client{config: &Config{
				RequestPipelining: test.requestPipelining,
			}}
			entry, ok := client.protocolStateMap()[StateIdle]
			require.True(t, ok)
			require.Equal(t, test.wantLimit, entry.PendingMessageByteLimit)
		})
	}
}

// TestPipeliningDoesNotGrantPeerAgencyWithoutOutstandingRequest ensures that
// enabling request pipelining does not let the peer send after a completed
// request when no pipelined request remains outstanding.
func TestPipeliningRejectsReplyWithoutOutstandingRequest(t *testing.T) {
	done := make(chan error, 4)
	p := newIdlePeer(t, &Config{
		RequestPipelining:   true,
		SkipBlockValidation: true,
		BlockFunc: func(CallbackContext, uint, ledger.Block) error {
			return nil
		},
		RangeDoneFunc: func(_ CallbackContext, err error) error {
			done <- err
			return nil
		},
	})
	p.completeOneBatch(t, done)
	p.send(t, bigBlockMsg(t))
	select {
	case err := <-p.errorChan:
		require.ErrorContains(t, err, "without peer agency")
	case <-time.After(idleLimitObservationWindow):
		t.Fatal("an out-of-agency block was not rejected")
	}
}

func TestUnpipelinedIdleRejectsOutOfAgencyBlock(t *testing.T) {
	p := newIdlePeer(t, &Config{})
	p.send(t, bigBlockMsg(t))
	select {
	case err := <-p.errorChan:
		require.ErrorContains(t, err, "without peer agency")
	case <-time.After(idleLimitObservationWindow):
		t.Fatal("an out-of-agency block in Idle was not rejected")
	}
}

func TestPeerBlockRejectsTrustedDecodeOnlyPipeline(t *testing.T) {
	for _, headerOnly := range []bool{false, true} {
		name := "trusted decode only"
		if headerOnly {
			name = "header only"
		}
		t.Run(name, func(t *testing.T) {
			options := []pipeline.PipelineOption{
				pipeline.WithTrustedDecodeOnly(),
			}
			if headerOnly {
				options = []pipeline.PipelineOption{
					pipeline.WithHeaderOnly(), pipeline.WithValidateWorkers(1),
					pipeline.WithBlockTypeResolver(
						func(context.Context, []byte) (uint, error) { return ledger.BlockTypeShelley, nil },
					),
					pipeline.WithEta0(
						"829749cb2701843214ae3aee67ae12ec9bdb3502e060ac0b75275d0f52af349c",
					),
					pipeline.WithSlotsPerKesPeriod(129600),
				}
			}
			p := pipeline.NewBlockPipeline(options...)
			require.NoError(t, p.Start(context.Background()))
			t.Cleanup(func() { require.NoError(t, p.Stop(context.Background())) })
			cfg := Config{Pipeline: p}
			require.ErrorIs(t, cfg.validate(), ErrPipelineValidationRequired)
			_, configErr := NewConfig(WithPipeline(p))
			require.ErrorIs(t, configErr, ErrPipelineValidationRequired)
			c := newQueueTestClient(&cfg)
			msg, point := blockFetchShelleyMessage(t)
			req := c.appendTestRequest(1)
			req.start, req.end = point, point
			require.NoError(t, c.handleStartBatch())
			require.ErrorIs(
				t,
				c.handleBlock(msg),
				ErrPipelineValidationRequired,
			)
			require.Zero(t, p.PendingCount())
			require.Empty(t, p.DrainResults())
		})
	}
}

// TestRequestRangeRefusedAtShutdownGetsNoRangeDone covers a shutdown drain
// that finds a request after it was queued but before its send failed: the
// caller gets an error from RequestRange and no request id, so RangeDoneFunc
// must never run for that request.
func TestRequestRangeRefusedAtShutdownGetsNoRangeDone(t *testing.T) {
	drains := map[string]func(*Client, *protocol.Protocol){
		"failOutstandingForProtocol": func(
			c *Client,
			proto *protocol.Protocol,
		) {
			c.failOutstandingForProtocol(
				proto,
				protocol.ErrProtocolShuttingDown,
			)
		},
	}
	for name, drain := range drains {
		t.Run(name, func(t *testing.T) {
			var callbacksMu sync.Mutex
			var callbacks []uint64
			c := newStartedQueueTestClient(t, &Config{
				RequestPipelining: true,
				RangeDoneFunc: func(ctx CallbackContext, _ error) error {
					callbacksMu.Lock()
					defer callbacksMu.Unlock()
					callbacks = append(callbacks, ctx.RequestId)
					return nil
				},
			})
			proto := c.ProtocolInstance()
			c.beforeRangeSend = func() {
				_ = proto.Stop(context.Background())
				<-proto.DoneChan()
				drain(c, proto)
			}

			id, err := c.RequestRange(
				context.Background(),
				RangeRequest{ExpectedBytes: 1},
			)
			require.ErrorIs(t, err, protocol.ErrProtocolShuttingDown)
			require.Zero(t, id)

			// A drain after the refusal must not find the request either.
			c.failOutstandingForProtocol(
				c.ProtocolInstance(),
				protocol.ErrProtocolShuttingDown,
			)
			callbacksMu.Lock()
			defer callbacksMu.Unlock()
			require.Empty(t, callbacks)
			c.queueMutex.Lock()
			defer c.queueMutex.Unlock()
			require.Empty(t, c.queue)
			require.Zero(t, c.inFlightBytes)
		})
	}
}

// TestRequestRangeDrainedBeforeSendIsResolvedOnce covers the other outcome of
// the same window: the drain finds the request before its send, and the send
// then succeeds. RequestRange returns the id, so the request must still be
// resolved, once, with the drain's error.
func TestRequestRangeDrainedBeforeSendIsResolvedOnce(t *testing.T) {
	type completion struct {
		id  uint64
		err error
	}
	completions := make(chan completion, 2)
	c := newStartedQueueTestClient(t, &Config{
		RequestPipelining: true,
		RangeDoneFunc: func(ctx CallbackContext, err error) error {
			completions <- completion{id: ctx.RequestId, err: err}
			return nil
		},
	})
	c.beforeRangeSend = func() {
		c.failOutstandingForProtocol(
			c.ProtocolInstance(),
			protocol.ErrProtocolShuttingDown,
		)
	}

	id, err := c.RequestRange(
		context.Background(),
		RangeRequest{ExpectedBytes: 1},
	)
	require.NoError(t, err)
	require.NotZero(t, id)

	select {
	case got := <-completions:
		require.Equal(t, id, got.id)
		require.ErrorIs(t, got.err, protocol.ErrProtocolShuttingDown)
	case <-time.After(time.Second):
		t.Fatal("a request drained before its send was never resolved")
	}
	c.failOutstandingForProtocol(
		c.ProtocolInstance(),
		protocol.ErrProtocolShuttingDown,
	)
	select {
	case got := <-completions:
		t.Fatalf("request %d resolved twice: %v", got.id, got.err)
	default:
	}
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	require.Empty(t, c.queue)
	require.Zero(t, c.inFlightBytes)
}

// TestRequestRangeRefusedHoldsTokenUntilRemoved covers a send that fails while
// the protocol still runs. The send token is what keeps queue order equal to
// wire order, so it must not be free while the refused request is still in
// the queue: another RequestRange could then queue its request behind the
// stale entry, and headForResponse would give that range's answers to it.
func TestRequestRangeRefusedHoldsTokenUntilRemoved(t *testing.T) {
	c := newStartedQueueTestClient(t, &Config{
		RequestPipelining: true,
		RangeDoneFunc:     func(CallbackContext, error) error { return nil },
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type observation struct {
		tokenFree   bool
		staleQueued bool
	}
	observed := make(chan observation, 1)
	var hookOnce sync.Once
	c.beforeRangeSend = func() {
		hookOnce.Do(func() {
			// The send below fails on the canceled context. Hold queueMutex
			// so the failed request cannot be removed, then see whether its
			// caller hands the token back anyway.
			cancel()
			locked := make(chan struct{})
			go func() {
				c.queueMutex.Lock()
				close(locked)
				var got observation
				select {
				case <-c.rangeSendToken:
					got.tokenFree = true
					got.staleQueued = len(c.queue) > 0
					c.rangeSendToken <- struct{}{}
				case <-time.After(500 * time.Millisecond):
				}
				c.queueMutex.Unlock()
				observed <- got
			}()
			<-locked
		})
	}

	id, err := c.RequestRange(ctx, RangeRequest{ExpectedBytes: 1})
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, id)
	got := <-observed
	require.False(t, got.tokenFree,
		"send token released while the refused request was queued (still queued: %v)",
		got.staleQueued)
	c.queueMutex.Lock()
	defer c.queueMutex.Unlock()
	require.Empty(t, c.queue)
	require.Zero(t, c.inFlightBytes)
}
