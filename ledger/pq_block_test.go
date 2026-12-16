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
	"crypto/ed25519"
	"encoding/hex"
	"sync"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/kes"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/blinklabs-io/gouroboros/vrf"
	"github.com/stretchr/testify/require"
)

const pqTestSlotsPerKesPeriod = uint64(129600)

var pqTestEta0 = bytes.Repeat([]byte{0x44}, 32)

// pqHeaderParts are the fields of a Dijkstra header body. A test replaces one
// to substitute a classical value for a post-quantum one.
type pqHeaderParts struct {
	issuer, vrfKey, vrfOutput, vrfProof, opCertSig []byte
	kesSigner                                      func(body []byte) []byte
}

type pqKeys struct {
	cfg       *pqcrypto.Config
	parts     pqHeaderParts
	hotVkey   []byte
	vrfSeed   [pqcrypto.VRFSeedSize]byte
	kesSecret *kes.SumSecretKey
}

var (
	pqKeysOnce sync.Once
	pqKeysVal  *pqKeys
	pqKeysErr  error
)

func pqTestKeys(t *testing.T) *pqKeys {
	t.Helper()
	pqKeysOnce.Do(func() { pqKeysVal, pqKeysErr = buildPQKeys() })
	require.NoError(t, pqKeysErr)
	return pqKeysVal
}

func buildPQKeys() (*pqKeys, error) {
	return buildPQKeysFor(0)
}

func buildPQKeysFor(kesAlg pqcrypto.AlgID) (*pqKeys, error) {
	k := &pqKeys{cfg: &pqcrypto.Config{Enabled: true, KES: kesAlg}}
	copy(k.cfg.VRFSeed[:], bytes.Repeat([]byte{0x42}, 32))
	copy(k.vrfSeed[:], bytes.Repeat([]byte{0x33}, 32))
	sk, vk, err := k.cfg.KESScheme().KeyGen(bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		return nil, err
	}
	k.kesSecret, k.hotVkey = sk, vk
	coldSeed := bytes.Repeat([]byte{0x22}, 32)
	opCert, issuer, err := ledger.CreateOpCertPQ(
		vk, 0, 0, pqcrypto.AlgFNDSA512, coldSeed,
	)
	if err != nil {
		return nil, err
	}
	vrfKey, err := k.cfg.VRFParams().PublicKeyObject(k.vrfSeed)
	if err != nil {
		return nil, err
	}
	nonce := common.Nonce{Type: common.NonceTypeNonce}
	copy(nonce.Value[:], pqTestEta0)
	msg, err := vrf.MkInputVrfFromNonce(10, nonce)
	if err != nil {
		return nil, err
	}
	out, proof, err := k.cfg.VRFParams().Prove(k.vrfSeed, msg)
	if err != nil {
		return nil, err
	}
	k.parts = pqHeaderParts{
		issuer: issuer, vrfKey: vrfKey, vrfOutput: out, vrfProof: proof,
		opCertSig: opCert.ColdSignature,
		kesSigner: func(body []byte) []byte {
			sig, err := pqcrypto.KESSignObject(sk, 0, body)
			if err != nil {
				panic(err)
			}
			return sig
		},
	}
	return k, nil
}

func pqHeaderBodyCbor(
	t *testing.T,
	p pqHeaderParts,
	hot []byte,
	bodyHash common.Blake2b256,
	bodySize uint64,
	extension bool,
) []byte {
	t.Helper()
	elems := []any{
		uint64(0), uint64(10), make([]byte, 32), p.issuer, p.vrfKey,
		[]any{p.vrfOutput, p.vrfProof},
		bodySize, bodyHash[:],
		[]any{hot, uint64(0), uint64(0), p.opCertSig},
		[]any{uint64(dijkstra.MinProtocolVersionDijkstra), uint64(0)},
	}
	if extension {
		elems = append(elems, false, nil)
	}
	out, err := cbor.Encode(elems)
	require.NoError(t, err)
	return out
}

func buildPQBlock(
	t *testing.T,
	k *pqKeys,
	p pqHeaderParts,
) ledger.Block {
	t.Helper()
	body, err := cbor.Encode(dijkstra.DijkstraBlockBody{})
	require.NoError(t, err)
	bodyCbor := pqHeaderBodyCbor(
		t, p, k.hotVkey, common.Blake2b256Hash(body), uint64(len(body)), true,
	)
	header, err := cbor.Encode([]any{
		cbor.RawMessage(bodyCbor), p.kesSigner(bodyCbor),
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

func pqVerifyConfig(cfg *pqcrypto.Config) common.VerifyConfig {
	return common.VerifyConfig{
		MaxKesEvolutions:          62,
		SkipBlockLimitsValidation: true,
		SkipTransactionValidation: true,
		SkipStakePoolValidation:   true,
		PQ:                        cfg,
	}
}

func verifyPQBlock(
	block ledger.Block,
	config common.VerifyConfig,
) (string, error) {
	valid, vrfHex, _, _, err := ledger.VerifyBlock(
		block, hex.EncodeToString(pqTestEta0), pqTestSlotsPerKesPeriod, config,
	)
	if err == nil && !valid {
		panic("invalid without error")
	}
	return vrfHex, err
}

func TestVerifyBlockPQGateOnAccepts(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	block := buildPQBlock(t, k, k.parts)
	require.Greater(t, len(block.Header().Cbor()), 20000)
	vrfHex, err := verifyPQBlock(block, pqVerifyConfig(k.cfg))
	require.NoError(t, err)
	require.Equal(t, hex.EncodeToString(k.parts.vrfOutput), vrfHex)
}

func TestVerifyBlockPQGateOnRejectsClassical(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	pk, sk, err := vrf.KeyGen(bytes.Repeat([]byte{7}, 32))
	require.NoError(t, err)
	nonce := common.Nonce{Type: common.NonceTypeNonce}
	copy(nonce.Value[:], pqTestEta0)
	msg, err := vrf.MkInputVrfFromNonce(10, nonce)
	require.NoError(t, err)
	ecProof, ecOut, err := vrf.Prove(sk, msg)
	require.NoError(t, err)
	edPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))

	cases := map[string]func(p *pqHeaderParts){
		"ECVRF": func(p *pqHeaderParts) {
			p.vrfKey, p.vrfProof, p.vrfOutput = pk, ecProof, ecOut
		},
		"Ed25519 KES": func(p *pqHeaderParts) {
			p.kesSigner = func([]byte) []byte {
				return make([]byte, kes.CardanoKesSignatureSize)
			}
		},
		"Ed25519 cold key": func(p *pqHeaderParts) {
			p.issuer = edPriv.Public().(ed25519.PublicKey)
			p.opCertSig = ed25519.Sign(
				edPriv, common.OpCertSignableBytes(k.hotVkey, 0, 0),
			)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parts := k.parts
			mutate(&parts)
			block := buildPQBlock(t, k, parts)
			_, err := verifyPQBlock(block, pqVerifyConfig(k.cfg))
			require.ErrorIs(t, err, pqcrypto.ErrLegacyRejected)
			// The classical value is well formed; the gate off accepts it
			// or rejects it for another reason, never as a PQ object.
			_, err = verifyPQBlock(block, pqVerifyConfig(nil))
			require.NotErrorIs(t, err, pqcrypto.ErrLegacyRejected)
		})
	}
}

func TestVerifyBlockPQGateOffRejectsObjects(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	block := buildPQBlock(t, k, k.parts)
	for _, cfg := range []*pqcrypto.Config{nil, {}} {
		_, err := verifyPQBlock(block, pqVerifyConfig(cfg))
		require.ErrorIs(t, err, pqcrypto.ErrNotEnabled)
	}

	// With the VRF certificate classical, each remaining object is rejected
	// by its own check: the opcert cold key and the KES signature.
	pk, sk, err := vrf.KeyGen(bytes.Repeat([]byte{7}, 32))
	require.NoError(t, err)
	nonce := common.Nonce{Type: common.NonceTypeNonce}
	copy(nonce.Value[:], pqTestEta0)
	msg, err := vrf.MkInputVrfFromNonce(10, nonce)
	require.NoError(t, err)
	proof, out, err := vrf.Prove(sk, msg)
	require.NoError(t, err)
	parts := k.parts
	parts.vrfKey, parts.vrfProof, parts.vrfOutput = pk, proof, out
	block = buildPQBlock(t, k, parts)
	_, err = verifyPQBlock(block, pqVerifyConfig(nil))
	require.ErrorIs(t, err, pqcrypto.ErrNotEnabled)
	require.ErrorContains(t, err, "operational certificate")

	// With the cold key classical too, only the KES signature is an object.
	edPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	parts.issuer = edPriv.Public().(ed25519.PublicKey)
	parts.opCertSig = ed25519.Sign(
		edPriv, common.OpCertSignableBytes(k.hotVkey, 0, 0),
	)
	block = buildPQBlock(t, k, parts)
	_, err = verifyPQBlock(block, pqVerifyConfig(nil))
	require.ErrorIs(t, err, pqcrypto.ErrNotEnabled)
	require.ErrorContains(t, err, "KES verification failed")
}

// The pool ID and the registered VRF key hash cover the whole object,
// header included.
func TestVerifyBlockPQPoolAndVrfHashesCoverObjects(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	block := buildPQBlock(t, k, k.parts)
	config := pqVerifyConfig(k.cfg)
	config.SkipStakePoolValidation = false
	vrfObj, err := pqcrypto.Decode(k.parts.vrfKey)
	require.NoError(t, err)

	var gotPool common.Blake2b224
	respond := func(hash common.Blake2b256) func(
		uint64, common.Blake2b224,
	) (*common.Blake2b256, error) {
		return func(_ uint64, pool common.Blake2b224) (*common.Blake2b256, error) {
			gotPool = pool
			return &hash, nil
		}
	}
	config.LeaderPoolVrfKeyHash = respond(common.Blake2b256Hash(k.parts.vrfKey))
	_, err = verifyPQBlock(block, config)
	require.NoError(t, err)
	require.Equal(t, common.Blake2b224Hash(k.parts.issuer), gotPool)

	config.LeaderPoolVrfKeyHash = respond(common.Blake2b256Hash(vrfObj.Body))
	_, err = verifyPQBlock(block, config)
	require.ErrorContains(t, err, "VRF key mismatch")
}

func TestPQHeaderDecodeKeepsObjectsAndRoundTrips(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	body := pqHeaderBodyCbor(
		t,
		k.parts,
		k.hotVkey,
		common.Blake2b256{},
		4,
		false,
	)
	var decoded babbage.BabbageBlockHeaderBody
	_, err := cbor.Decode(body, &decoded)
	require.NoError(t, err)
	require.Equal(t, k.parts.issuer, decoded.IssuerVkeyBytes())
	require.Equal(t, k.parts.vrfKey, decoded.VrfKey)
	require.Equal(
		t,
		common.Blake2b256Hash(k.parts.issuer),
		common.Blake2b256(decoded.IssuerVkey),
	)

	// A constructed body re-encodes the object, not the digest stand-in.
	decoded.SetCbor(nil)
	reencoded, err := cbor.Encode(&decoded)
	require.NoError(t, err)
	require.Equal(t, body, reencoded)
}

func TestPQHeaderDecodeRejectsMalformedObjects(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	mutations := map[string]func(p *pqHeaderParts){
		"truncated issuer":  func(p *pqHeaderParts) { p.issuer = p.issuer[:len(p.issuer)-1] },
		"truncated VRF key": func(p *pqHeaderParts) { p.vrfKey = p.vrfKey[:100] },
		"VRF key is a signature key": func(p *pqHeaderParts) {
			p.vrfKey = k.parts.issuer
		},
		"opcert signature is a key": func(p *pqHeaderParts) {
			p.opCertSig = k.parts.issuer
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parts := k.parts
			mutate(&parts)
			body := pqHeaderBodyCbor(
				t,
				parts,
				k.hotVkey,
				common.Blake2b256{},
				4,
				false,
			)
			var decoded babbage.BabbageBlockHeaderBody
			_, err := cbor.Decode(body, &decoded)
			require.Error(t, err)
		})
	}
}

func TestValidateOpCertWithConfigFollowsPQGate(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	pqCert := &ledger.OpCert{
		KesVkey: k.hotVkey, ColdSignature: k.parts.opCertSig,
	}
	const slot, maxEvolutions = 10, 62

	evolution, err := ledger.ValidateOpCertWithConfig(
		pqCert, k.parts.issuer, slot, pqTestSlotsPerKesPeriod, maxEvolutions,
		k.cfg,
	)
	require.NoError(t, err)
	require.Zero(t, evolution)
	for _, cfg := range []*pqcrypto.Config{nil, {}} {
		_, err = ledger.ValidateOpCertWithConfig(
			pqCert, k.parts.issuer, slot, pqTestSlotsPerKesPeriod,
			maxEvolutions, cfg,
		)
		require.ErrorIs(t, err, pqcrypto.ErrNotEnabled)
	}
	_, err = ledger.ValidateOpCert(
		pqCert, k.parts.issuer, slot, pqTestSlotsPerKesPeriod, maxEvolutions,
	)
	require.ErrorIs(t, err, pqcrypto.ErrNotEnabled)

	edPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	edVkey := edPriv.Public().(ed25519.PublicKey)
	legacyCert := &ledger.OpCert{
		KesVkey: k.hotVkey,
		ColdSignature: ed25519.Sign(
			edPriv, common.OpCertSignableBytes(k.hotVkey, 0, 0),
		),
	}
	_, err = ledger.ValidateOpCertWithConfig(
		legacyCert, edVkey, slot, pqTestSlotsPerKesPeriod, maxEvolutions,
		k.cfg,
	)
	require.ErrorIs(t, err, pqcrypto.ErrLegacyRejected)
	_, err = ledger.ValidateOpCert(
		legacyCert, edVkey, slot, pqTestSlotsPerKesPeriod, maxEvolutions,
	)
	require.NoError(t, err)
}

func TestVerifyBlockPQKESSchemeFollowsConfig(t *testing.T) {
	t.Parallel()
	plain := pqTestKeys(t)
	hashed, err := buildPQKeysFor(pqcrypto.AlgHashedCompactSum6KESFNDSA512)
	require.NoError(t, err)

	hashedBlock := buildPQBlock(t, hashed, hashed.parts)
	plainBlock := buildPQBlock(t, plain, plain.parts)
	require.Less(t, len(hashedBlock.Header().Cbor()), len(plainBlock.Header().Cbor()))

	_, err = verifyPQBlock(hashedBlock, pqVerifyConfig(hashed.cfg))
	require.NoError(t, err)
	_, err = verifyPQBlock(hashedBlock, pqVerifyConfig(plain.cfg))
	require.ErrorIs(t, err, pqcrypto.ErrLegacyRejected)
	_, err = verifyPQBlock(plainBlock, pqVerifyConfig(hashed.cfg))
	require.ErrorIs(t, err, pqcrypto.ErrLegacyRejected)

	valid, err := ledger.VerifyKesWithConfig(
		hashedBlock.Header(), pqTestSlotsPerKesPeriod, hashed.cfg,
	)
	require.NoError(t, err)
	require.True(t, valid)
	_, err = ledger.VerifyKesWithConfig(
		hashedBlock.Header(), pqTestSlotsPerKesPeriod, plain.cfg,
	)
	require.ErrorIs(t, err, pqcrypto.ErrLegacyRejected)
}

func TestVerifyKesWithConfigFollowsPQGate(t *testing.T) {
	t.Parallel()
	k := pqTestKeys(t)
	block := buildPQBlock(t, k, k.parts)

	valid, err := ledger.VerifyKesWithConfig(
		block.Header(), pqTestSlotsPerKesPeriod, k.cfg,
	)
	require.NoError(t, err)
	require.True(t, valid)
	for _, cfg := range []*pqcrypto.Config{nil, {}} {
		_, err = ledger.VerifyKesWithConfig(
			block.Header(), pqTestSlotsPerKesPeriod, cfg,
		)
		require.ErrorIs(t, err, pqcrypto.ErrNotEnabled)
	}
	_, err = ledger.VerifyKes(block.Header(), pqTestSlotsPerKesPeriod)
	require.ErrorIs(t, err, pqcrypto.ErrNotEnabled)

	parts := k.parts
	parts.kesSigner = func([]byte) []byte {
		return make([]byte, kes.CardanoKesSignatureSize)
	}
	legacy := buildPQBlock(t, k, parts)
	_, err = ledger.VerifyKesWithConfig(
		legacy.Header(), pqTestSlotsPerKesPeriod, k.cfg,
	)
	require.ErrorIs(t, err, pqcrypto.ErrLegacyRejected)
}
