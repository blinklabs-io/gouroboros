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

package ledger_test

import (
	"bytes"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/stretchr/testify/require"
)

// reuseAuth selects what the compact operational certificate carries.
type reuseAuth struct {
	issuer []byte // issuer position: pool key hash
	vkey   []byte // cold_auth issuer_vkey, nil with sig nil for empty auth
	sig    []byte
}

func reuseHeaderBodyCbor(
	t *testing.T,
	k *pqKeys,
	a reuseAuth,
	bodyHash common.Blake2b256,
	bodySize uint64,
) []byte {
	t.Helper()
	auth := []any{}
	if a.vkey != nil {
		auth = append(auth, []any{a.vkey, a.sig})
	}
	out, err := cbor.Encode([]any{
		uint64(0), uint64(10), make([]byte, 32), a.issuer, k.parts.vrfKey,
		[]any{k.parts.vrfOutput, k.parts.vrfProof},
		bodySize, bodyHash[:],
		[]any{k.hotVkey, uint64(0), uint64(0), auth},
		[]any{uint64(dijkstra.MinProtocolVersionDijkstra), uint64(0)},
		false, nil,
	})
	require.NoError(t, err)
	return out
}

func buildReuseBlock(t *testing.T, k *pqKeys, a reuseAuth) ledger.Block {
	t.Helper()
	body, err := cbor.Encode(dijkstra.DijkstraBlockBody{})
	require.NoError(t, err)
	bodyCbor := reuseHeaderBodyCbor(
		t, k, a, common.Blake2b256Hash(body), uint64(len(body)),
	)
	header, err := cbor.Encode([]any{
		cbor.RawMessage(bodyCbor), k.parts.kesSigner(bodyCbor),
	})
	require.NoError(t, err)
	blockCbor, err := cbor.Encode([]any{
		cbor.RawMessage(header), cbor.RawMessage(body),
	})
	require.NoError(t, err)
	block, err := ledger.NewBlockFromCbor(
		ledger.BlockTypeDijkstra,
		blockCbor,
		common.VerifyConfig{SkipBodyHashValidation: true},
	)
	require.NoError(t, err)
	return block
}

func reuseConfig(k *pqKeys) *pqcrypto.Config {
	cfg := &pqcrypto.Config{Enabled: true, OpCertReuse: true}
	cfg.VRFSeed = k.cfg.VRFSeed
	return cfg
}

func (k *pqKeys) poolHash() common.Blake2b224 {
	return common.Blake2b224Hash(k.parts.issuer)
}

func introduction(k *pqKeys) reuseAuth {
	h := k.poolHash()
	return reuseAuth{issuer: h[:], vkey: k.parts.issuer, sig: k.parts.opCertSig}
}

func reuse(k *pqKeys) reuseAuth {
	h := k.poolHash()
	return reuseAuth{issuer: h[:]}
}

func TestOpCertReuseHeaderRoundTrips(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	for name, a := range map[string]reuseAuth{
		"introduction": introduction(k),
		"reuse":        reuse(k),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := reuseHeaderBodyCbor(t, k, a, common.Blake2b256{}, 4)
			var decoded dijkstra.DijkstraBlockHeaderBody
			_, err := cbor.Decode(body, &decoded)
			require.NoError(t, err)
			require.True(t, decoded.OpCert.Compact)
			require.Equal(t, a.issuer, decoded.IssuerKeyHash)
			require.Equal(t, k.poolHash(), decoded.PoolKeyHash())
			require.Equal(t, a.vkey, decoded.OpCert.ColdVkey)
			require.Equal(t, a.sig, decoded.OpCert.Signature)
			require.Equal(t, a.vkey, decoded.IssuerVkeyBytes())

			// A constructed body must re-encode to the wire bytes.
			decoded.SetCbor(nil)
			reencoded, err := cbor.Encode(&decoded)
			require.NoError(t, err)
			require.Equal(t, body, reencoded)
		})
	}
}

func TestOpCertReuseAuthIsSmall(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	with := reuseHeaderBodyCbor(t, k, introduction(k), common.Blake2b256{}, 4)
	without := reuseHeaderBodyCbor(t, k, reuse(k), common.Blake2b256{}, 4)
	require.Greater(t, len(with)-len(without), 1500)
}

// The classic form must stay byte-identical: it is the only form a network
// without reuse accepts, and its encoding is the independent oracle here.
func TestOpCertClassicFormUnchanged(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	body := pqHeaderBodyCbor(
		t, k.parts, k.hotVkey, common.Blake2b256{}, 4, true,
	)
	var decoded dijkstra.DijkstraBlockHeaderBody
	_, err := cbor.Decode(body, &decoded)
	require.NoError(t, err)
	require.False(t, decoded.OpCert.Compact)
	require.Nil(t, decoded.IssuerKeyHash)
	require.Equal(t, k.poolHash(), decoded.PoolKeyHash())
	decoded.SetCbor(nil)
	reencoded, err := cbor.Encode(&decoded)
	require.NoError(t, err)
	require.Equal(t, body, reencoded)
}

func TestVerifyBlockOpCertReuseAcceptsIntroduction(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	block := buildReuseBlock(t, k, introduction(k))
	_, err := verifyPQBlock(block, pqVerifyConfig(reuseConfig(k)))
	require.NoError(t, err)
}

func TestVerifyBlockOpCertReuseNeedsAncestorLookup(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	block := buildReuseBlock(t, k, reuse(k))

	t.Run("nil callback rejects", func(t *testing.T) {
		t.Parallel()
		_, err := verifyPQBlock(block, pqVerifyConfig(reuseConfig(k)))
		require.ErrorContains(t, err, "no ancestor lookup")
		var verr *common.ValidationError
		require.ErrorAs(t, err, &verr)
		require.Equal(t, common.ValidationErrorTypeOpCert, verr.Type)
	})
	t.Run("lookup false rejects", func(t *testing.T) {
		t.Parallel()
		config := pqVerifyConfig(reuseConfig(k))
		config.LookupIntroducedOpCert = func(
			common.Blake2b224, []byte, uint64, uint64,
		) bool {
			return false
		}
		_, err := verifyPQBlock(block, config)
		require.ErrorContains(t, err, "no ancestor introduced")
	})
	t.Run("lookup true accepts the certificate asked about", func(t *testing.T) {
		t.Parallel()
		config := pqVerifyConfig(reuseConfig(k))
		var gotPool common.Blake2b224
		var gotHot []byte
		var gotSeq, gotPeriod uint64
		config.LookupIntroducedOpCert = func(
			pool common.Blake2b224, hot []byte, seq, period uint64,
		) bool {
			gotPool, gotHot, gotSeq, gotPeriod = pool, hot, seq, period
			return true
		}
		_, err := verifyPQBlock(block, config)
		require.NoError(t, err)
		require.Equal(t, k.poolHash(), gotPool)
		require.Equal(t, k.hotVkey, gotHot)
		require.Zero(t, gotSeq)
		require.Zero(t, gotPeriod)
	})
	t.Run("introduction does not consult the callback", func(t *testing.T) {
		t.Parallel()
		config := pqVerifyConfig(reuseConfig(k))
		config.LookupIntroducedOpCert = func(
			common.Blake2b224, []byte, uint64, uint64,
		) bool {
			t.Error("lookup called for an introduction")
			return false
		}
		_, err := verifyPQBlock(buildReuseBlock(t, k, introduction(k)), config)
		require.NoError(t, err)
	})
}

func TestVerifyBlockOpCertReuseRejects(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	cfg := reuseConfig(k)
	badSig := append([]byte(nil), k.parts.opCertSig...)
	badSig[len(badSig)-1] ^= 0xff
	wrongHash := introduction(k)
	wrongHash.issuer = bytes.Repeat([]byte{0x77}, 28)
	tamperedSig := introduction(k)
	tamperedSig.sig = badSig
	cases := map[string]struct {
		cfg  *pqcrypto.Config
		auth reuseAuth
		want string
	}{
		"issuer hash mismatch": {cfg, wrongHash, "does not match the cold key hash"},
		"bad signature":        {cfg, tamperedSig, "signature"},
		"reuse form on a network without reuse": {
			k.cfg, introduction(k), "reuse setting",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			block := buildReuseBlock(t, k, tc.auth)
			_, err := verifyPQBlock(block, pqVerifyConfig(tc.cfg))
			require.ErrorContains(t, err, tc.want)
		})
	}
	t.Run("classic form on a network with reuse", func(t *testing.T) {
		t.Parallel()
		block := buildPQBlock(t, k, k.parts)
		_, err := verifyPQBlock(block, pqVerifyConfig(cfg))
		require.ErrorContains(t, err, "reuse setting")
	})
}

func TestOpCertReuseDecodeRejectsMalformed(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	h := k.poolHash()
	cases := map[string]func() reuseAuth{
		"issuer key beside empty auth": func() reuseAuth {
			// A 32-byte issuer is the classic form and needs a signature.
			return reuseAuth{issuer: bytes.Repeat([]byte{1}, 32)}
		},
		"cold key that is not an object": func() reuseAuth {
			return reuseAuth{
				issuer: h[:], vkey: bytes.Repeat([]byte{1}, 32), sig: k.parts.opCertSig,
			}
		},
		"signature that is not an object": func() reuseAuth {
			return reuseAuth{
				issuer: h[:], vkey: k.parts.issuer, sig: bytes.Repeat([]byte{1}, 64),
			}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := reuseHeaderBodyCbor(t, k, build(), common.Blake2b256{}, 4)
			var decoded dijkstra.DijkstraBlockHeaderBody
			_, err := cbor.Decode(body, &decoded)
			require.Error(t, err)
		})
	}
	t.Run("two cold_auth entries", func(t *testing.T) {
		t.Parallel()
		pair := []any{k.parts.issuer, k.parts.opCertSig}
		body, err := cbor.Encode([]any{
			uint64(0), uint64(10), make([]byte, 32), h[:], k.parts.vrfKey,
			[]any{k.parts.vrfOutput, k.parts.vrfProof},
			uint64(4), make([]byte, 32),
			[]any{k.hotVkey, uint64(0), uint64(0), []any{pair, pair}},
			[]any{uint64(dijkstra.MinProtocolVersionDijkstra), uint64(0)},
		})
		require.NoError(t, err)
		var decoded babbage.BabbageBlockHeaderBody
		_, err = cbor.Decode(body, &decoded)
		require.ErrorContains(t, err, "at most 1")
	})
}
