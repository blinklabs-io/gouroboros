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

package localtxmonitor_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"runtime"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/test/restartwindow"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/localtxmonitor"
	"github.com/stretchr/testify/require"
)

// A measures map that declares many pairs and holds only nulls must be refused
// without reserving room for the declared count.
func TestMsgReplyGetMeasuresBoundsMalformedMapAllocation(t *testing.T) {
	// Not t.Parallel: TotalAlloc is process-wide.
	const pairs = 100_000
	// [12, 0, {null: null, ...}]
	wire := []byte{0x83, localtxmonitor.MessageTypeReplyGetMeasures, 0x00, 0xba}
	wire = binary.BigEndian.AppendUint32(wire, pairs)
	wire = append(wire, bytes.Repeat([]byte{0xf6}, pairs*2)...)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	msg, err := localtxmonitor.NewMsgFromCbor(
		localtxmonitor.MessageTypeReplyGetMeasures,
		wire,
	)
	runtime.ReadMemStats(&after)

	require.Error(t, err)
	require.Nil(t, msg)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("wire=%d allocated=%d", len(wire), allocated)
	require.LessOrEqual(t, allocated, uint64(64<<10))
}

func TestMsgReplyGetMeasuresRejectsMalformedPairs(t *testing.T) {
	t.Parallel()

	for name, measures := range map[string]map[any]any{
		"null value":    {"a": nil},
		"null size":     {"a": []any{nil, 1}},
		"null capacity": {"a": []any{1, nil}},
		"short value":   {"a": []any{1}},
		"null name":     {nil: []any{1, 2}},
		"empty name":    {"": []any{1, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wire, err := cbor.Encode(
				[]any{localtxmonitor.MessageTypeReplyGetMeasures, 0, measures},
			)
			require.NoError(t, err)
			msg, err := localtxmonitor.NewMsgFromCbor(
				localtxmonitor.MessageTypeReplyGetMeasures,
				wire,
			)
			require.Error(t, err)
			require.Nil(t, msg)
		})
	}
}

// A running server must refuse an unsolicited measures reply while decoding it,
// before protocol state is considered.
func TestServerRejectsMalformedMeasuresReply(t *testing.T) {
	t.Parallel()
	const pairs = 20_000
	// [12, 0, {null: null, ...}]
	wire := []byte{0x83, localtxmonitor.MessageTypeReplyGetMeasures, 0x00, 0xba}
	wire = binary.BigEndian.AppendUint32(wire, pairs)
	wire = append(wire, bytes.Repeat([]byte{0xf6}, pairs*2)...)

	h := restartwindow.New(t, localtxmonitor.ProtocolId)
	errorChan := make(chan error, 1)
	server := newRestartTestServer(h, protocol.ProtocolOptions{
		ErrorChan: errorChan,
	})
	server.Start()
	t.Cleanup(func() { _ = server.Stop(context.Background()) })
	h.Start()

	h.Send(cbor.RawMessage(wire))

	select {
	case err := <-errorChan:
		require.ErrorContains(t, err, "decode error")
		require.ErrorContains(t, err, "measure name is null or empty")
	case <-time.After(restartwindow.Timeout):
		t.Fatal("server did not reject the reply")
	}
}
