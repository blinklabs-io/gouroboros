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
	"context"
	"errors"
	"testing"

	ouroboros "github.com/blinklabs-io/gouroboros"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/blinklabs-io/gouroboros/protocol/handshake"
	ouroboros_mock "github.com/blinklabs-io/ouroboros-mock"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func TestCompressedBlocksThroughPipelinedRange(t *testing.T) {
	t.Parallel()
	for _, encoding := range []uint64{blockfetch.CompressionRaw, blockfetch.CompressionZstandard} {
		t.Run(string(rune('0'+encoding)), func(t *testing.T) {
			t.Parallel()
			recorder, err := blockfetch.NewReceiveRecorder(4)
			require.NoError(t, err)
			wrapped, point := testBlock(t, 100)
			data := wrapped
			if encoding == blockfetch.CompressionZstandard {
				enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1),
					zstd.WithEncoderPadding(2048))
				require.NoError(t, err)
				data = enc.EncodeAll(wrapped, nil)
				enc.Close()
			}
			handshakeReply := ouroboros_mock.ConversationEntryOutput{
				ProtocolId: handshake.ProtocolId, IsResponse: true,
				Messages: []protocol.Message{handshake.NewMsgAcceptVersion(
					15,
					protocol.VersionDataNtN13andUp{
						VersionDataNtN11to12: protocol.VersionDataNtN11to12{
							CborNetworkMagic: ouroboros_mock.MockNetworkMagic,
						},
					},
				)},
			}
			msg := &blockfetch.MsgCompressedBlocks{
				MessageBase: protocol.MessageBase{
					MessageType: blockfetch.MessageTypeCompressedBlocks,
				},
				Encoding: encoding, EncodedData: data,
			}
			wire, err := cbor.Encode(msg)
			require.NoError(t, err)
			blockWire, err := blockfetch.NewMsgBlock(wrapped).MarshalCBOR()
			require.NoError(t, err)
			limit := uint64(len(wire) + len(blockWire))
			if encoding == blockfetch.CompressionZstandard {
				require.Greater(t, len(data), len(blockWire))
			}
			h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
				ouroboros_mock.ConversationEntryHandshakeRequestGeneric, handshakeReply,
				requestRangeInput(), requestRangeInput(),
				batchOutput(
					blockfetch.NewMsgStartBatch(),
					msg,
					blockfetch.NewMsgBatchDone(),
				),
				batchOutput(
					blockfetch.NewMsgStartBatch(),
					msg,
					blockfetch.NewMsgBatchDone(),
				),
			}, blockfetch.WithCompressionEnabled(true),
				blockfetch.WithReceiveRecorder(recorder),
				blockfetch.WithMaxRangeBytes(limit))
			defer h.close(t)
			ctx, cancel := context.WithTimeout(
				context.Background(),
				testTimeout,
			)
			defer cancel()
			ids := make([]uint64, 0, 2)
			for range 2 {
				id, err := h.client.RequestRange(ctx, blockfetch.RangeRequest{
					Start: point, End: point, ExpectedBytes: limit,
				})
				require.NoError(t, err)
				ids = append(ids, id)
			}
			for _, id := range ids {
				require.Equal(
					t,
					deliveredBlock{requestId: id, slot: 100},
					h.nextBlock(t),
				)
				result := h.nextDone(t)
				require.Equal(t, id, result.requestId)
				require.NoError(t, result.err)
			}
			h.close(t)
			records := recorder.Snapshot()
			require.Len(t, records, 4)
			for i, id := range ids {
				parent, child := records[2*i], records[2*i+1]
				require.Equal(
					t,
					uint8(blockfetch.MessageTypeCompressedBlocks),
					parent.MessageType,
				)
				require.Equal(
					t,
					uint8(blockfetch.MessageTypeBlock),
					child.MessageType,
				)
				require.Equal(t, parent.ID, child.FrameID)
				require.Zero(t, child.FrameIndex)
				require.Equal(t, parent.ReceivedAt, child.ReceivedAt)
				require.Equal(t, uint64(1), parent.FrameBlocks)
				require.True(t, parent.FrameComplete)
				require.Equal(t, id, parent.RequestID)
				require.Equal(t, id, child.RequestID)
				require.Equal(t, parent.Session, child.Session)
				require.Equal(t, [32]byte(point.Hash), child.Point.Hash)
				require.Equal(t, blockfetch.ReceiveFailureNone, parent.Failure)
				require.Equal(t, blockfetch.ReceiveFailureNone, child.Failure)
			}
			require.Zero(t, recorder.Lost())
			require.Zero(t, recorder.Rejected())
		})
	}
}

func TestCompressedBlocksRejectDisabledAndInvalidRanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		enabled bool
		version uint16
		payload []byte
		limit   uint64
	}{
		{name: "disabled", version: 15},
		{name: "before Dijkstra", enabled: true, version: 13},
		{name: "wrong block point", enabled: true, version: 15, payload: []byte{0x82, 0x00, 0x80}},
		{name: "malformed sequence", enabled: true, version: 15, payload: []byte{0x82}},
		{name: "wire and expanded budget", enabled: true, version: 15, limit: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wrapped, point := testBlock(t, 100)
			payload := wrapped
			if tc.payload != nil {
				payload = tc.payload
			}
			msg := &blockfetch.MsgCompressedBlocks{
				MessageBase: protocol.MessageBase{
					MessageType: blockfetch.MessageTypeCompressedBlocks,
				},
				Encoding: blockfetch.CompressionRaw, EncodedData: payload,
			}
			reply := ouroboros_mock.ConversationEntryOutput{
				ProtocolId: handshake.ProtocolId, IsResponse: true,
				Messages: []protocol.Message{
					handshake.NewMsgAcceptVersion(
						tc.version,
						protocol.VersionDataNtN13andUp{
							VersionDataNtN11to12: protocol.VersionDataNtN11to12{
								CborNetworkMagic: ouroboros_mock.MockNetworkMagic,
							},
						},
					),
				},
			}
			h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
				ouroboros_mock.ConversationEntryHandshakeRequestGeneric, reply,
				requestRangeInput(), batchOutput(blockfetch.NewMsgStartBatch(), msg),
			}, blockfetch.WithCompressionEnabled(tc.enabled), blockfetch.WithMaxRangeBytes(tc.limit))
			defer h.close(t)
			ctx, cancel := context.WithTimeout(
				context.Background(),
				testTimeout,
			)
			defer cancel()
			_, err := h.client.RequestRange(
				ctx,
				blockfetch.RangeRequest{
					Start:         point,
					End:           point,
					ExpectedBytes: 1,
				},
			)
			require.NoError(t, err)
			var failure error
			select {
			case result := <-h.done:
				failure = result.err
			case failure = <-h.connErrs:
			case <-ctx.Done():
				t.Fatal("expected compressed range rejection")
			}
			require.Error(t, failure)
			if tc.limit > 0 {
				require.True(
					t,
					errors.Is(failure, blockfetch.ErrRangeByteLimit),
				)
			}
		})
	}
}

func TestCompressedBlocksPreserveMultiBlockOrder(t *testing.T) {
	t.Parallel()
	first, firstPoint := testBlock(t, 100)
	secondBlock := newTestBabbageBlock(101, 101)
	copy(secondBlock.BlockHeader.Body.PrevHash[:], firstPoint.Hash)
	encoded, err := cbor.Encode(secondBlock)
	require.NoError(t, err)
	_, err = cbor.Decode(encoded, &secondBlock)
	require.NoError(t, err)
	second, err := cbor.Encode(
		blockfetch.WrappedBlock{
			Type:     ledger.BlockTypeBabbage,
			RawBlock: encoded,
		},
	)
	require.NoError(t, err)
	lastPoint := pcommon.NewPoint(101, secondBlock.Hash().Bytes())
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	require.NoError(t, err)
	defer enc.Close()
	msg := &blockfetch.MsgCompressedBlocks{
		MessageBase: protocol.MessageBase{
			MessageType: blockfetch.MessageTypeCompressedBlocks,
		},
		Encoding: blockfetch.CompressionZstandard, EncodedData: enc.EncodeAll(append(first, second...), nil),
	}
	reply := ouroboros_mock.ConversationEntryOutput{
		ProtocolId: handshake.ProtocolId, IsResponse: true,
		Messages: []protocol.Message{handshake.NewMsgAcceptVersion(
			15,
			protocol.VersionDataNtN13andUp{
				VersionDataNtN11to12: protocol.VersionDataNtN11to12{
					CborNetworkMagic: ouroboros_mock.MockNetworkMagic,
				},
			},
		)},
	}
	h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
		ouroboros_mock.ConversationEntryHandshakeRequestGeneric, reply,
		requestRangeInput(), batchOutput(blockfetch.NewMsgStartBatch(), msg, blockfetch.NewMsgBatchDone()),
	}, blockfetch.WithCompressionEnabled(true))
	defer h.close(t)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	id, err := h.client.RequestRange(
		ctx,
		blockfetch.RangeRequest{
			Start:         firstPoint,
			End:           lastPoint,
			ExpectedBytes: 8192,
		},
	)
	require.NoError(t, err)
	require.Equal(t, deliveredBlock{requestId: id, slot: 100}, h.nextBlock(t))
	require.Equal(t, deliveredBlock{requestId: id, slot: 101}, h.nextBlock(t))
	result := h.nextDone(t)
	require.NoError(t, result.err)
}

// TestCompressedBlocksRunPreDecodeCheck covers a check that refuses the
// second block of a compressed frame: the first is still delivered, and the
// range fails with the check's error. The receive record proves the refused
// block's decode never started; its payload is valid CBOR inside a valid
// envelope but not a Babbage block, so a decode that ran first would also fail
// the range with a decode error instead.
func TestCompressedBlocksRunPreDecodeCheck(t *testing.T) {
	t.Parallel()
	first, firstPoint := testBlock(t, 100)
	encoded := []byte{0x82, 0x01, 0x02}
	_, err := ledger.NewBlockFromCbor(ledger.BlockTypeBabbage, encoded)
	require.Error(t, err)
	second, err := cbor.Encode(
		blockfetch.WrappedBlock{
			Type:     ledger.BlockTypeBabbage,
			RawBlock: encoded,
		},
	)
	require.NoError(t, err)
	lastPoint := pcommon.NewPoint(101, bytes.Repeat([]byte{0x01}, 32))
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	require.NoError(t, err)
	defer enc.Close()
	msg := &blockfetch.MsgCompressedBlocks{
		MessageBase: protocol.MessageBase{
			MessageType: blockfetch.MessageTypeCompressedBlocks,
		},
		Encoding: blockfetch.CompressionZstandard, EncodedData: enc.EncodeAll(append(first, second...), nil),
	}
	reply := ouroboros_mock.ConversationEntryOutput{
		ProtocolId: handshake.ProtocolId, IsResponse: true,
		Messages: []protocol.Message{handshake.NewMsgAcceptVersion(
			15,
			protocol.VersionDataNtN13andUp{
				VersionDataNtN11to12: protocol.VersionDataNtN11to12{
					CborNetworkMagic: ouroboros_mock.MockNetworkMagic,
				},
			},
		)},
	}
	refused := errors.New("pre-decode check refused the block")
	recorder, err := blockfetch.NewReceiveRecorder(8)
	require.NoError(t, err)
	h := newPipelineHarness(t, []ouroboros_mock.ConversationEntry{
		ouroboros_mock.ConversationEntryHandshakeRequestGeneric, reply,
		requestRangeInput(), batchOutput(blockfetch.NewMsgStartBatch(), msg, blockfetch.NewMsgBatchDone()),
	},
		blockfetch.WithCompressionEnabled(true),
		blockfetch.WithReceiveRecorder(recorder),
		blockfetch.WithBlockPreDecodeFunc(
			func(_ blockfetch.CallbackContext, _ uint, raw []byte) error {
				if bytes.Equal(raw, encoded) {
					return refused
				}
				return nil
			},
		),
	)
	defer h.close(t)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	id, err := h.client.RequestRange(
		ctx,
		blockfetch.RangeRequest{
			Start:         firstPoint,
			End:           lastPoint,
			ExpectedBytes: 8192,
		},
	)
	require.NoError(t, err)
	require.Equal(t, deliveredBlock{requestId: id, slot: 100}, h.nextBlock(t))
	result := waitForDone(t, h)
	require.ErrorIs(t, result.err, refused)
	h.close(t)
	bodies := make(map[uint64]blockfetch.ReceiveRecord)
	for _, r := range recorder.Snapshot() {
		if r.MessageType == blockfetch.MessageTypeBlock {
			bodies[r.FrameIndex] = r
		}
	}
	require.Len(t, bodies, 2)
	require.False(t, bodies[0].DecodeStartedAt.IsZero())
	require.Equal(t, blockfetch.ReceiveFailureConsumer, bodies[1].Failure)
	require.True(t, bodies[1].HasBlockType)
	require.True(t, bodies[1].DecodeStartedAt.IsZero())
}

func TestCompressionServerEmitsOptInWireMessage(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{false, true} {
		t.Run(
			map[bool]string{false: "legacy", true: "compressed"}[enabled],
			func(t *testing.T) {
				t.Parallel()
				wrapped, point := testBlock(t, 100)
				var block blockfetch.WrappedBlock
				_, err := cbor.Decode(wrapped, &block)
				require.NoError(t, err)
				vd := protocol.VersionDataNtN13andUp{
					VersionDataNtN11to12: protocol.VersionDataNtN11to12{
						CborNetworkMagic: ouroboros_mock.MockNetworkMagic,
					},
				}
				serverVD := vd
				serverVD.CborInitiatorAndResponderDiffusionMode = true
				conversation := ouroboros_mock.NewConversationHandshakeNtNAsClient(
					15,
					vd,
					serverVD,
				)
				typ := uint(blockfetch.MessageTypeBlock)
				if enabled {
					typ = blockfetch.MessageTypeCompressedBlocks
				}
				conversation = append(
					conversation,
					ouroboros_mock.ConversationEntryOutput{
						ProtocolId: blockfetch.ProtocolId,
						Messages: []protocol.Message{
							blockfetch.NewMsgRequestRange(point, point),
						},
					},
					ouroboros_mock.ConversationEntryInput{
						ProtocolId:  blockfetch.ProtocolId,
						IsResponse:  true,
						MessageType: blockfetch.MessageTypeStartBatch,
					},
					ouroboros_mock.ConversationEntryInput{
						ProtocolId:  blockfetch.ProtocolId,
						IsResponse:  true,
						MessageType: typ,
					},
					ouroboros_mock.ConversationEntryInput{
						ProtocolId:  blockfetch.ProtocolId,
						IsResponse:  true,
						MessageType: blockfetch.MessageTypeBatchDone,
					},
				)
				mock := ouroboros_mock.NewConnection(
					ouroboros_mock.ProtocolRoleServer,
					conversation,
				)
				cfg, err := blockfetch.NewConfig(
					blockfetch.WithCompressionEnabled(enabled),
					blockfetch.WithRequestRangeFunc(
						func(ctx blockfetch.CallbackContext, _, _ pcommon.Point) error {
							if err := ctx.Server.StartBatch(); err != nil {
								return err
							}
							if err := ctx.Server.Block(block.Type, block.RawBlock); err != nil {
								return err
							}
							return ctx.Server.BatchDone()
						},
					),
				)
				require.NoError(t, err)
				conn, err := ouroboros.New(
					ouroboros.WithConnection(mock),
					ouroboros.WithNetworkMagic(ouroboros_mock.MockNetworkMagic),
					ouroboros.WithNodeToNode(true),
					ouroboros.WithServer(true),
					ouroboros.WithBlockFetchConfig(cfg),
				)
				require.NoError(t, err)
				defer conn.Close(context.Background())
				ctx, cancel := context.WithTimeout(
					context.Background(),
					testTimeout,
				)
				defer cancel()
				select {
				case err, ok := <-mock.(*ouroboros_mock.Connection).ErrorChan():
					if ok {
						require.NoError(t, err)
					}
				case <-ctx.Done():
					t.Fatal("server did not emit expected block wire type")
				}
			},
		)
	}
}
