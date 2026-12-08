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

package localtxmonitor

import (
	"context"
	"errors"
	"math"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/stretchr/testify/require"
)

// startMeasuresPair connects a client and a server that negotiated version.
func startMeasuresPair(
	t *testing.T,
	version uint16,
	txs []TxAndEraId,
	options ...LocalTxMonitorOptionFunc,
) (*Client, chan error) {
	t.Helper()
	connA, connB := net.Pipe()
	clientMuxer := muxer.New(connA)
	serverMuxer := muxer.New(connB)
	errorChan := make(chan error, 10)
	opts := func(m *muxer.Muxer) protocol.ProtocolOptions {
		return protocol.ProtocolOptions{
			ConnectionId: connection.ConnectionId{
				LocalAddr:  &net.TCPAddr{},
				RemoteAddr: &net.TCPAddr{},
			},
			Muxer:     m,
			ErrorChan: errorChan,
			Mode:      protocol.ProtocolModeNodeToClient,
			Version:   version,
		}
	}
	cfg := NewConfig(append([]LocalTxMonitorOptionFunc{WithGetMempoolFunc(
		func(CallbackContext) (uint64, uint32, []TxAndEraId, error) {
			return 7, 1000, txs, nil
		},
	)}, options...)...)
	client := NewClient(opts(clientMuxer), &cfg)
	server := NewServer(opts(serverMuxer), &cfg)
	client.Start()
	server.Start()
	clientMuxer.Start()
	serverMuxer.Start()
	t.Cleanup(func() {
		_ = client.Protocol.Stop(context.Background())
		_ = server.Stop(context.Background())
		_ = clientMuxer.Stop(context.Background())
		_ = serverMuxer.Stop(context.Background())
		connA.Close()
		connB.Close()
	})
	return client, errorChan
}

// TestGetMeasuresCountsRemainingTransactions checks a client and server
// round trip, and that the measures cover the transactions NextTx has not
// returned, as the reference server's do.
func TestGetMeasuresCountsRemainingTransactions(t *testing.T) {
	txs := []TxAndEraId{
		{EraId: 6, Tx: make([]byte, 10)},
		{EraId: 6, Tx: make([]byte, 25)},
	}
	client, errorChan := startMeasuresPair(
		t,
		protocol.ProtocolVersionNtCOffset+getMeasuresMinVersion,
		txs,
	)
	measures, err := client.GetMeasures()
	require.NoError(t, err)
	// Each transaction counts its length plus the 4-byte per-transaction
	// overhead.
	require.Equal(t, MempoolMeasures{
		TxCount: 2,
		Measures: map[string]MeasureSizeAndCapacity{
			MeasureTransactionBytes:      {Size: 43, Capacity: 1000},
			MeasureExUnitsMemory:         {},
			MeasureExUnitsSteps:          {},
			MeasureReferenceScriptsBytes: {},
		},
	}, measures)
	_, err = client.NextTx()
	require.NoError(t, err)
	measures, err = client.GetMeasures()
	require.NoError(t, err)
	require.Equal(t, uint32(1), measures.TxCount)
	require.Equal(
		t,
		MeasureSizeAndCapacity{Size: 29, Capacity: 1000},
		measures.Measures[MeasureTransactionBytes],
	)
	select {
	case err := <-errorChan:
		t.Fatalf("protocol failed: %v", err)
	default:
	}
}

// TestGetMeasuresReportsApplicationMeasures checks that the server reports
// the execution units and reference script bytes of the remaining
// transactions against the capacity GetMempoolCapacityFunc returns, as the
// reference node does for a Conway mempool.
func TestGetMeasuresReportsApplicationMeasures(t *testing.T) {
	txs := []TxAndEraId{
		{
			EraId:                 6,
			Tx:                    make([]byte, 10),
			ExUnitsMemory:         452015,
			ExUnitsSteps:          142565456,
			ReferenceScriptsBytes: 0,
		},
		{
			EraId:                 6,
			Tx:                    make([]byte, 25),
			ExUnitsMemory:         1000,
			ExUnitsSteps:          2000,
			ReferenceScriptsBytes: 3000,
		},
	}
	var capacityCalls atomic.Int32
	client, errorChan := startMeasuresPair(
		t,
		protocol.ProtocolVersionNtCOffset+getMeasuresMinVersion,
		txs,
		WithGetMempoolCapacityFunc(
			func(CallbackContext) (MempoolCapacity, error) {
				capacityCalls.Add(1)
				return MempoolCapacity{
					ExUnitsMemory:         144000000,
					ExUnitsSteps:          40000000000,
					ReferenceScriptsBytes: 2097152,
				}, nil
			},
		),
	)
	require.NoError(t, client.Acquire())
	measures, err := client.GetMeasures()
	require.NoError(t, err)
	require.Equal(t, MempoolMeasures{
		TxCount: 2,
		Measures: map[string]MeasureSizeAndCapacity{
			MeasureTransactionBytes: {Size: 43, Capacity: 1000},
			MeasureExUnitsMemory:    {Size: 453015, Capacity: 144000000},
			MeasureExUnitsSteps: {
				Size:     142567456,
				Capacity: 40000000000,
			},
			MeasureReferenceScriptsBytes: {Size: 3000, Capacity: 2097152},
		},
	}, measures)
	_, err = client.NextTx()
	require.NoError(t, err)
	measures, err = client.GetMeasures()
	require.NoError(t, err)
	require.Equal(t, map[string]MeasureSizeAndCapacity{
		MeasureTransactionBytes:      {Size: 29, Capacity: 1000},
		MeasureExUnitsMemory:         {Size: 1000, Capacity: 144000000},
		MeasureExUnitsSteps:          {Size: 2000, Capacity: 40000000000},
		MeasureReferenceScriptsBytes: {Size: 3000, Capacity: 2097152},
	}, measures.Measures)
	require.Equal(t, int32(1), capacityCalls.Load())
	select {
	case err := <-errorChan:
		t.Fatalf("protocol failed: %v", err)
	default:
	}
}

// TestGetMeasuresNeedsVersion20 checks that before node-to-client version
// 20 the client refuses GetMeasures without sending it, and the connection
// stays usable.
func TestGetMeasuresNeedsVersion20(t *testing.T) {
	client, errorChan := startMeasuresPair(
		t,
		protocol.ProtocolVersionNtCOffset+getMeasuresMinVersion-1,
		nil,
	)
	_, err := client.GetMeasures()
	require.ErrorIs(t, err, ErrGetMeasuresUnsupported)
	_, _, _, err = client.GetSizes()
	require.NoError(t, err)
	select {
	case err := <-errorChan:
		t.Fatalf("protocol failed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestServerRefusesGetMeasuresBeforeVersion20 checks that a server on an
// older version fails the protocol instead of replying, as the reference
// encoder does.
func TestServerRefusesGetMeasuresBeforeVersion20(t *testing.T) {
	s := &Server{
		config:            &Config{},
		enableGetMeasures: supportsGetMeasures(protocol.ProtocolVersionNtCOffset + 19),
	}
	s.proto = protocol.New(protocol.ProtocolConfig{
		Name:         ProtocolName,
		Role:         protocol.ProtocolRoleServer,
		StateMap:     StateMap,
		InitialState: stateIdle,
	})
	require.ErrorContains(t, s.handleGetMeasures(), "version 20")
	require.True(t, supportsGetMeasures(protocol.ProtocolVersionNtCOffset+20))
}

// TestServerAcquireFailsOnCapacityError checks that an error from
// GetMempoolCapacityFunc fails the acquire rather than reporting a zero
// capacity.
func TestServerAcquireFailsOnCapacityError(t *testing.T) {
	txs := []TxAndEraId{{EraId: 6, Tx: make([]byte, 10)}}
	s := newTestMempoolServer(t, &txs)
	s.config.GetMempoolCapacityFunc = func(
		CallbackContext,
	) (MempoolCapacity, error) {
		return MempoolCapacity{}, errors.New("no protocol parameters")
	}
	_, err := s.acquireMempool()
	require.ErrorContains(t, err, "no protocol parameters")
}

// TestServerGetMeasuresRefusesOverflow checks that a measure summing past
// uint64 fails instead of reporting a wrapped size.
func TestServerGetMeasuresRefusesOverflow(t *testing.T) {
	s := &Server{
		config:            &Config{},
		enableGetMeasures: true,
		mempoolTxs: []TxAndEraId{
			{EraId: 6, ExUnitsSteps: math.MaxUint64},
			{EraId: 6, ExUnitsSteps: 1},
		},
	}
	s.proto = protocol.New(protocol.ProtocolConfig{
		Name:         ProtocolName,
		Role:         protocol.ProtocolRoleServer,
		StateMap:     StateMap,
		InitialState: stateIdle,
	})
	require.ErrorContains(t, s.handleGetMeasures(), "overflow")
}

// TestMempoolSizesCountLedgerSizePlusOverhead checks that GetSizes and
// GetMeasures count a transaction as the reference Shelley mempool does: its
// ledger size, which leaves out the IsValid flag an Alonzo-era envelope
// carries, plus a per-transaction overhead of 4 bytes.
func TestMempoolSizesCountLedgerSizePlusOverhead(t *testing.T) {
	t.Parallel()
	txs := []TxAndEraId{
		// [body, witnesses, IsValid, auxiliary data]: 5 bytes on the
		// wire, ledger size 4.
		{EraId: 6, Tx: []byte{0x84, 0xa0, 0xa0, 0xf5, 0xf6}},
		// [body, witnesses, auxiliary data]: ledger size 4.
		{EraId: 3, Tx: []byte{0x83, 0xa0, 0xa0, 0xf6}},
	}
	client, errorChan := startMeasuresPair(
		t,
		protocol.ProtocolVersionNtCOffset+getMeasuresMinVersion,
		txs,
	)
	_, size, numTxs, err := client.GetSizes()
	require.NoError(t, err)
	require.Equal(t, uint32(2), numTxs)
	require.Equal(t, uint32(16), size)
	measures, err := client.GetMeasures()
	require.NoError(t, err)
	require.Equal(
		t,
		MeasureSizeAndCapacity{Size: 16, Capacity: 1000},
		measures.Measures[MeasureTransactionBytes],
	)
	select {
	case err := <-errorChan:
		t.Fatalf("protocol failed: %v", err)
	default:
	}
}
