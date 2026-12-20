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

package consensus

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"math/big"
	"sync"
	"testing"

	"github.com/blinklabs-io/gouroboros/kes"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/blinklabs-io/gouroboros/vrf"
	"github.com/stretchr/testify/require"
)

type pqFixture struct {
	cfg        *pqcrypto.Config
	networkCfg NetworkConfig
	header     *Header
	bodyCbor   []byte
	input      *ValidateHeaderInput
	vrfKeyHash []byte
}

var (
	pqFixtureOnce sync.Once
	pqFixtureVal  *pqFixture
	pqFixtureErr  error

	pqHashedFixtureOnce sync.Once
	pqHashedFixtureVal  *pqFixture
	pqHashedFixtureErr  error
)

// pqHashedFixture is pqTestFixture on a network whose KES scheme is the
// hashed compact one.
func pqHashedFixture(t *testing.T) *pqFixture {
	t.Helper()
	pqHashedFixtureOnce.Do(func() {
		pqHashedFixtureVal, pqHashedFixtureErr = buildPQFixture(
			pqcrypto.AlgHashedCompactSum6KESFNDSA512,
		)
	})
	require.NoError(t, pqHashedFixtureErr)
	return pqHashedFixtureVal
}

// pqTestFixture forges one PQ header from deterministic seeds. It is built
// once because the LaV setup and proof are the slow steps.
func pqTestFixture(t *testing.T) *pqFixture {
	t.Helper()
	pqFixtureOnce.Do(func() {
		pqFixtureVal, pqFixtureErr = buildPQFixture(0)
	})
	require.NoError(t, pqFixtureErr)
	return pqFixtureVal
}

func buildPQFixture(kesAlg pqcrypto.AlgID) (*pqFixture, error) {
	cfg := &pqcrypto.Config{Enabled: true, KES: kesAlg}
	copy(cfg.VRFSeed[:], bytes.Repeat([]byte{0x42}, 32))
	networkCfg := testNetworkConfig()
	networkCfg.ActiveSlotCoeff = common.GenesisRat{Rat: big.NewRat(1, 1)}
	networkCfg.PQ = cfg

	kesSk, kesVk, err := cfg.KESScheme().KeyGen(bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		return nil, err
	}
	coldSeed := bytes.Repeat([]byte{0x22}, 32)
	issuer, err := pqcrypto.PublicKeyObject(pqcrypto.AlgFNDSA512, coldSeed)
	if err != nil {
		return nil, err
	}
	opSig, err := pqcrypto.SignObject(
		pqcrypto.AlgFNDSA512,
		coldSeed,
		common.OpCertSignableBytes(kesVk, 0, 0),
	)
	if err != nil {
		return nil, err
	}
	var vrfSeed [pqcrypto.VRFSeedSize]byte
	copy(vrfSeed[:], bytes.Repeat([]byte{0x33}, 32))
	vrfSigner, err := NewPQVRFSigner(cfg, vrfSeed)
	if err != nil {
		return nil, err
	}
	opCert := &OperationalCert{
		HotVkey: kesVk, SequenceNumber: 0, KesPeriod: 0, Signature: opSig,
	}
	builder := NewPQBlockBuilder(
		vrfSigner,
		NewPQKESSigner(kesSk),
		opCert,
		issuer,
		networkCfg.ActiveSlotCoeffRat(),
	)
	epochNonce := bytes.Repeat([]byte{0x44}, 32)
	header, _, err := builder.BuildHeader(BuildHeaderInput{
		Slot:          10,
		BlockNumber:   0,
		PrevHash:      make([]byte, 32),
		EpochNonce:    epochNonce,
		PoolStake:     1,
		TotalStake:    1,
		BlockBodyHash: bytes.Repeat([]byte{0x55}, 32),
		BlockBodySize: 4,
		ProtoMajor:    12,
	})
	if err != nil {
		return nil, err
	}
	bodyCbor, err := serializeHeaderBodyCPraos(&header.Body)
	if err != nil {
		return nil, err
	}
	counter := uint64(0)
	env := testEnvelope()
	env.HeaderSize = uint64(len(bodyCbor) + len(header.Signature))
	env.MaxBlockHeaderSize = 1 << 20
	env.ProtocolMajorVersion = 12
	env.MaxMajorProtocolVersion = 13
	env.BlockBodySize = 4
	vrfKeyHash := common.Blake2b256Hash(header.Body.VrfKey)
	return &pqFixture{
		cfg:        cfg,
		networkCfg: networkCfg,
		header:     header,
		bodyCbor:   bodyCbor,
		vrfKeyHash: vrfKeyHash.Bytes(),
		input: &ValidateHeaderInput{
			Envelope:             env,
			Slot:                 header.Body.Slot,
			BlockNumber:          0,
			PrevHash:             header.Body.PrevHash,
			IssuerVkey:           header.Body.IssuerVkey,
			VrfKey:               header.Body.VrfKey,
			VrfProof:             header.Body.VrfProof,
			VrfOutput:            header.Body.VrfOutput,
			KesSignature:         header.Signature,
			HeaderBodyCbor:       bodyCbor,
			OpCertHotVkey:        header.Body.OpCertHotVkey,
			OpCertSequenceNumber: 0,
			OpCertKesPeriod:      0,
			OpCertSignature:      header.Body.OpCertSignature,
			OpCertCounterState:   &counter,
			PrevIsOrigin:         true,
			EpochNonce:           epochNonce,
			PoolStake:            1,
			TotalStake:           1,
			RegisteredVrfKeyHash: vrfKeyHash.Bytes(),
		},
	}, nil
}

func (f *pqFixture) inputCopy() *ValidateHeaderInput {
	in := *f.input
	return &in
}

func requireErrorIs(t *testing.T, res *ValidateResult, target error) {
	t.Helper()
	require.False(t, res.Valid)
	for _, err := range res.Errors {
		if errors.Is(err, target) {
			return
		}
	}
	t.Fatalf("no error wraps %v in %v", target, res.Errors)
}

func TestPQHeaderGateOnAccepts(t *testing.T) {
	t.Parallel()
	f := pqTestFixture(t)
	res := NewHeaderValidator(f.networkCfg).ValidateHeader(f.inputCopy())
	require.Empty(t, res.Errors)
	require.True(t, res.Valid)
	require.Len(t, res.VrfOutput, pqcrypto.VRFOutputSize)
	// The header is the size the experiment budgets for.
	require.Greater(t, len(f.bodyCbor)+len(f.header.Signature), 20000)
}

func TestPQHeaderKESSchemeFollowsConfig(t *testing.T) {
	t.Parallel()
	plain := pqTestFixture(t)
	hashed := pqHashedFixture(t)
	require.Less(t, len(hashed.header.Signature), len(plain.header.Signature))

	res := NewHeaderValidator(hashed.networkCfg).ValidateHeader(hashed.inputCopy())
	require.Empty(t, res.Errors)
	require.True(t, res.Valid)

	// A header signed under one scheme is rejected on a network that selects
	// the other.
	for name, tc := range map[string]struct{ cfg, header *pqFixture }{
		"hashed header on plain network": {plain, hashed},
		"plain header on hashed network": {hashed, plain},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			requireErrorIs(
				t,
				NewHeaderValidator(tc.cfg.networkCfg).ValidateHeader(
					tc.header.inputCopy(),
				),
				pqcrypto.ErrLegacyRejected,
			)
		})
	}
}

func TestPQHeaderGateOnRejectsClassical(t *testing.T) {
	t.Parallel()
	f := pqTestFixture(t)
	validator := NewHeaderValidator(f.networkCfg)

	t.Run("Ed25519 KES signature", func(t *testing.T) {
		t.Parallel()
		in := f.inputCopy()
		in.KesSignature = make([]byte, kes.CardanoKesSignatureSize)
		requireErrorIs(
			t,
			validator.ValidateHeader(in),
			pqcrypto.ErrLegacyRejected,
		)
	})
	t.Run("ECVRF", func(t *testing.T) {
		t.Parallel()
		pk, sk, err := vrf.KeyGen(bytes.Repeat([]byte{7}, 32))
		require.NoError(t, err)
		nonce, err := epochNonceFromBytes(f.input.EpochNonce)
		require.NoError(t, err)
		msg, err := vrf.MkInputVrfFromNonce(f.input.Slot, nonce)
		require.NoError(t, err)
		proof, out, err := vrf.Prove(sk, msg)
		require.NoError(t, err)
		in := f.inputCopy()
		in.VrfKey, in.VrfProof, in.VrfOutput = pk, proof, out
		// Registered under the ECVRF key's own hash, so only the key
		// type distinguishes it at the registration check.
		in.RegisteredVrfKeyHash = common.Blake2b256Hash(pk).Bytes()
		res := validator.ValidateHeader(in)
		requireErrorIs(t, res, pqcrypto.ErrLegacyRejected)
		require.Contains(
			t,
			errors.Join(res.Errors...).Error(),
			"VRF key is not a LaV object",
		)
	})
	t.Run("Ed25519 cold key", func(t *testing.T) {
		t.Parallel()
		priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
		in := f.inputCopy()
		in.IssuerVkey = priv.Public().(ed25519.PublicKey)
		in.OpCertSignature = ed25519.Sign(priv, common.OpCertSignableBytes(
			in.OpCertHotVkey, 0, 0,
		))
		requireErrorIs(
			t,
			validator.ValidateHeader(in),
			pqcrypto.ErrLegacyRejected,
		)
	})
	t.Run("forged KES signature is a verification failure", func(t *testing.T) {
		t.Parallel()
		in := f.inputCopy()
		in.HeaderBodyCbor = append([]byte{0}, f.bodyCbor...)
		res := validator.ValidateHeader(in)
		require.False(t, res.Valid)
		for _, err := range res.Errors {
			require.NotErrorIs(t, err, pqcrypto.ErrLegacyRejected)
		}
	})
	t.Run("registered VRF key hash mismatch", func(t *testing.T) {
		t.Parallel()
		in := f.inputCopy()
		in.RegisteredVrfKeyHash = bytes.Repeat([]byte{1}, 32)
		res := validator.ValidateHeader(in)
		require.False(t, res.Valid)
	})
}

func TestPQHeaderGateOffRejectsObjects(t *testing.T) {
	t.Parallel()
	f := pqTestFixture(t)
	cfg := f.networkCfg
	cfg.PQ = nil
	res := NewHeaderValidator(cfg).ValidateHeader(f.inputCopy())
	requireErrorIs(t, res, pqcrypto.ErrNotEnabled)
	// Each of the three PQ-specific checks reports it.
	count := 0
	for _, err := range res.Errors {
		if errors.Is(err, pqcrypto.ErrNotEnabled) {
			count++
		}
	}
	require.GreaterOrEqual(t, count, 3, "%v", res.Errors)

	cfg.PQ = &pqcrypto.Config{}
	res = NewHeaderValidator(cfg).ValidateHeader(f.inputCopy())
	requireErrorIs(t, res, pqcrypto.ErrNotEnabled)
}

func TestCheckLaVOutputAppliesCPraosRule(t *testing.T) {
	t.Parallel()
	out := bytes.Repeat([]byte{0xA5}, pqcrypto.VRFOutputSize)
	ev, err := NewLeaderEligibility(
		1,
		20,
		big.NewRat(1, 2),
		ConsensusModeCPraos,
	)
	require.NoError(t, err)
	got, err := ev.CheckLaVOutput(out)
	require.NoError(t, err)
	want, err := ev.CheckCertifiedNatural(
		new(big.Int).SetBytes(VrfLeaderValue(out)),
	)
	require.NoError(t, err)
	require.Equal(t, want, got)

	_, err = ev.CheckLaVOutput(out[:64])
	require.Error(t, err)
	// The 64-byte ECVRF entry point still refuses the LaV output.
	_, err = ev.CheckVRFOutput(out)
	require.Error(t, err)
}

func TestPQHeaderMLDSA44KES(t *testing.T) {
	t.Parallel()
	for name, alg := range map[string]pqcrypto.AlgID{
		"plain":  pqcrypto.AlgSum6KESMLDSA44,
		"hashed": pqcrypto.AlgHashedCompactSum6KESMLDSA44,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, err := buildPQFixture(alg)
			require.NoError(t, err)
			obj, err := pqcrypto.DecodeAs(f.header.Signature, pqcrypto.KindSignature)
			require.NoError(t, err)
			require.Equal(t, alg, obj.Alg)

			res := NewHeaderValidator(f.networkCfg).ValidateHeader(f.inputCopy())
			require.Empty(t, res.Errors)
			require.True(t, res.Valid)

			// The FN-DSA-512 network rejects the ML-DSA-44 header.
			other := pqTestFixture(t)
			requireErrorIs(
				t,
				NewHeaderValidator(other.networkCfg).ValidateHeader(f.inputCopy()),
				pqcrypto.ErrLegacyRejected,
			)
		})
	}
}
