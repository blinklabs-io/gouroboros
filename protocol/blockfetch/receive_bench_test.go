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
	"log/slog"
	"net"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/stretchr/testify/require"
)

func BenchmarkBlockReceiveDisabled(b *testing.B) {
	benchmarkBlockReceive(
		b,
		func(int) (*Config, func()) { return &Config{}, nil },
		func(_ *Client, kind uint, raw []byte) (protocol.Message, error) {
			return NewMsgFromCbor(kind, raw)
		},
	)
}

func benchmarkBlockReceive(
	b *testing.B,
	newBatch func(int) (*Config, func()),
	decode func(*Client, uint, []byte) (protocol.Message, error),
) {
	b.Helper()
	b.StopTimer()
	var fixture testdata.TestBlock
	for _, block := range testdata.GetTestBlocks() {
		if block.Name == "Babbage" {
			fixture = block
			break
		}
	}
	require.NotEmpty(b, fixture.Cbor)
	block, err := ledger.NewBlockFromCbor(fixture.BlockType, fixture.Cbor)
	require.NoError(b, err)
	wrapped, err := cbor.Encode(
		WrappedBlock{
			Type:     fixture.BlockType,
			RawBlock: cbor.RawMessage(fixture.Cbor),
		},
	)
	require.NoError(b, err)
	encoded, err := NewMsgBlock(wrapped).MarshalCBOR()
	require.NoError(b, err)
	b.ReportAllocs()
	b.ResetTimer()
	for remaining := b.N; remaining > 0; {
		count := min(remaining, 10_000)
		cfg, inspect := newBatch(count)
		cfg.BlockRawFunc = func(CallbackContext, uint, []byte) error { return nil }
		func() {
			c := NewClient(protocol.ProtocolOptions{
				Logger: slog.New(slog.DiscardHandler),
				ConnectionId: connection.ConnectionId{
					LocalAddr: &net.TCPAddr{}, RemoteAddr: &net.TCPAddr{},
				},
			}, cfg)
			defer c.pipelineCancel()
			req := c.appendTestRequest(1)
			req.start = pcommon.NewPoint(
				block.SlotNumber(),
				block.Hash().Bytes(),
			)
			req.end, req.started = req.start, true
			b.StartTimer()
			for range count {
				req.hasLastPoint, req.blocksReceived, req.bytesReceived = false, 0, 0
				msg, err := decode(c, MessageTypeBlock, encoded)
				if err != nil {
					b.Fatal(err)
				}
				if err := c.handleBlock(msg); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
		}()
		if inspect != nil {
			inspect()
		}
		remaining -= count
	}
}
