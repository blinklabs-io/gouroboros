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

package localstatequery

import (
	"errors"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// debugLedgerConfigReply stands in for a node's ledger configuration. The
// indefinite-length list and the tag would not survive a decode and
// re-encode, so seeing them intact shows the reply is passed through as is.
var debugLedgerConfigReply = []byte{
	0x82, 0x9f, 0x01, 0xff, 0xd8, 0x1e, 0x82, 0x01, 0x03,
}

func TestDebugLedgerConfigQueryRoundTrip(t *testing.T) {
	raw := []byte{0x81, 0x04}
	var w QueryWrapper
	_, err := cbor.Decode(raw, &w)
	require.NoError(t, err)
	require.IsType(t, &DebugLedgerConfigQuery{}, w.Query)
	reencoded, err := cbor.Encode(&w)
	require.NoError(t, err)
	require.Equal(t, raw, reencoded)
	sent, err := cbor.Encode(buildQuery(QueryTypeDebugLedgerConfig))
	require.NoError(t, err)
	require.Equal(t, raw, sent)
}

// ouroboros-consensus maps node-to-client versions 20 and later to
// QueryVersion3, the first query version that decodes DebugLedgerConfig.
func TestDebugLedgerConfigVersionGate(t *testing.T) {
	for _, v := range []uint16{9, 16, 19} {
		assert.False(t,
			topLevelQuerySupported(QueryTypeDebugLedgerConfig, ntc(v)),
			"version %d", v)
	}
	for _, v := range []uint16{20, 21, 23, 24} {
		assert.True(t,
			topLevelQuerySupported(QueryTypeDebugLedgerConfig, ntc(v)),
			"version %d", v)
	}
	assert.True(t,
		topLevelQuerySupported(QueryTypeDebugLedgerConfig, 0),
		"an unset version reads as the newest")
	for _, queryType := range []int{
		QueryTypeSystemStart, QueryTypeChainBlockNo, QueryTypeChainPoint,
	} {
		assert.True(t, topLevelQuerySupported(queryType, ntc(19)))
	}
}

func TestClientRefusesDebugLedgerConfigBeforeVersion20(t *testing.T) {
	c := newClientWithVersion(ntc(19))
	// The client is not started, so a call that gets past its gate blocks
	// on the protocol instead of returning.
	errCh := make(chan error, 1)
	go func() {
		_, err := c.GetDebugLedgerConfig()
		errCh <- err
	}()
	select {
	case err := <-errCh:
		require.ErrorIs(t, err, ErrQueryUnsupportedVersion)
	case <-time.After(5 * time.Second):
		t.Fatal("call passed the version gate")
	}
}

func TestServerGatesDebugLedgerConfigByVersion(t *testing.T) {
	errCallback := errors.New("callback reached")
	for _, tc := range []struct {
		version uint16
		want    error
	}{
		{19, ErrQueryUnsupportedVersion},
		{20, errCallback},
		{23, errCallback},
	} {
		called := false
		s := newServerWithVersion(
			ntc(tc.version),
			func(_ CallbackContext, w QueryWrapper) (any, error) {
				called = true
				assert.IsType(t, &DebugLedgerConfigQuery{}, w.Query)
				// Failing here keeps the unstarted server from sending a
				// reply.
				return nil, errCallback
			},
		)
		msg := NewMsgQuery(&DebugLedgerConfigQuery{
			simpleQueryBase{Type: QueryTypeDebugLedgerConfig},
		})
		require.ErrorIs(t, s.handleQuery(msg), tc.want, "version %d", tc.version)
		assert.Equal(t, tc.want == errCallback, called, "version %d", tc.version)
	}
}

// A server answering with a node's raw reply hands the client the same
// bytes.
func TestGetDebugLedgerConfigPassesReplyThrough(t *testing.T) {
	client, _, errs := newModelPair(t, func(
		_ CallbackContext,
		w QueryWrapper,
	) (any, error) {
		if _, ok := w.Query.(*DebugLedgerConfigQuery); !ok {
			return nil, errors.New("unexpected query")
		}
		return cbor.RawMessage(debugLedgerConfigReply), nil
	})
	got, err := client.GetDebugLedgerConfig()
	require.NoError(t, err)
	require.Equal(t, debugLedgerConfigReply, []byte(got))
	select {
	case err := <-errs:
		t.Fatalf("protocol error: %v", err)
	default:
	}
}
