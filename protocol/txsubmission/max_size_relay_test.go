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
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// testShelleyTxBodyOfSize returns a decodable transaction body of exactly size
// bytes, padded through its metadata.
func testShelleyTxBodyOfSize(
	t *testing.T,
	fee uint64,
	size int,
) (TxBody, TxId) {
	t.Helper()
	// Two padding entries keep both byte string headers at three bytes.
	const half = 30_000
	encode := func(rest int) []byte {
		body := map[uint64]any{0: []any{}, 1: []any{}, 2: fee, 3: uint64(1)}
		metadata := map[uint64]any{
			0: bytes.Repeat([]byte{0x01}, half),
			1: bytes.Repeat([]byte{0x01}, rest),
		}
		txCbor, err := cbor.Encode([]any{body, map[uint64]any{}, metadata})
		require.NoError(t, err)
		return txCbor
	}
	overhead := len(encode(half)) - half
	txCbor := encode(size - overhead)
	require.Len(t, txCbor, size)
	tx, err := ledger.NewTransactionFromCbor(ledger.TxTypeShelley, txCbor)
	require.NoError(t, err)
	txId := TxId{EraId: uint16(ledger.TxTypeShelley)}
	hash := tx.Id()
	copy(txId.TxId[:], hash[:])
	return TxBody{EraId: txId.EraId, TxBody: txCbor}, txId
}

// TestMaxSizeTransactionsRelay relays transactions at the maximum ledger size
// between a client and a server, advertised at their stored length: 65,546
// bytes for a fee size of 65,536, and 65,572, the reference's max_TX_SIZE plus
// its size discrepancy allowance.
func TestMaxSizeTransactionsRelay(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		count int
		size  int
	}{
		"ledger maximum":         {count: 1, size: 65_546},
		"window at wire maximum": {count: MaxUnackedTxIds, size: 65_572},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			announced := make([]TxIdAndSize, 0, tc.count)
			txIds := make([]TxId, 0, tc.count)
			bodies := make([]TxBody, 0, tc.count)
			for i := range tc.count {
				body, txId := testShelleyTxBodyOfSize(t, uint64(i+1), tc.size)
				announced = append(announced, txIdAndSize(body, txId))
				txIds = append(txIds, txId)
				bodies = append(bodies, body)
			}

			localConn, remoteConn := net.Pipe()
			serverMuxer := muxer.New(localConn)
			clientMuxer := muxer.New(remoteConn)
			connectionId := connection.ConnectionId{
				LocalAddr:  localConn.LocalAddr(),
				RemoteAddr: localConn.RemoteAddr(),
			}
			errorChan := make(chan error, 10)
			options := func(m *muxer.Muxer) protocol.ProtocolOptions {
				return protocol.ProtocolOptions{
					ConnectionId: connectionId,
					Muxer:        m,
					ErrorChan:    errorChan,
					Mode:         protocol.ProtocolModeNodeToNode,
				}
			}
			client := NewClient(options(clientMuxer), &Config{
				RequestTxIdsFunc: func(
					CallbackContext, bool, uint16, uint16,
				) ([]TxIdAndSize, error) {
					return announced, nil
				},
				RequestTxsFunc: func(
					CallbackContext, []TxId,
				) ([]TxBody, error) {
					return bodies, nil
				},
			})
			initialized := make(chan struct{})
			server := NewServer(options(serverMuxer), &Config{
				InitFunc: func(CallbackContext) error {
					close(initialized)
					return nil
				},
			})
			serverMuxer.Start()
			clientMuxer.Start()
			server.Start()
			client.Start()
			t.Cleanup(func() {
				_ = client.Stop(context.Background())
				_ = server.Stop(context.Background())
				_ = clientMuxer.Stop(context.Background())
				_ = serverMuxer.Stop(context.Background())
				_ = localConn.Close()
				_ = remoteConn.Close()
			})
			client.Init()
			select {
			case <-initialized:
			case <-time.After(5 * time.Second):
				t.Fatal("server did not receive Init")
			}

			type outcome struct {
				txs []TxBody
				err error
			}
			result := make(chan outcome, 1)
			go func() {
				got, err := server.RequestTxIds(true, tc.count)
				if err != nil || len(got) != tc.count {
					result <- outcome{err: err}
					return
				}
				txs, err := server.RequestTxs(txIds)
				result <- outcome{txs: txs, err: err}
			}()
			select {
			case got := <-result:
				require.NoError(t, got.err)
				require.Equal(t, bodies, got.txs)
			case err := <-errorChan:
				t.Fatalf("relay failed: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("transactions were not relayed")
			}
		})
	}
}
