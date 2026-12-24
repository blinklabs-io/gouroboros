// Copyright 2024 Cardano Foundation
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

package vrf

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/blake2b"
)

// Test seed (exactly 32 bytes)
var testSeed = []byte("test_seed_for_vrf_testing!!!_32!")

func TestKeyGen(t *testing.T) {
	pk, sk, err := KeyGen(testSeed)
	if err != nil {
		t.Fatalf("KeyGen failed: %v", err)
	}

	if len(pk) != PublicKeySize {
		t.Errorf(
			"expected public key of %d bytes, got %d",
			PublicKeySize,
			len(pk),
		)
	}
	if len(sk) != SeedSize {
		t.Errorf("expected secret key of %d bytes, got %d", SeedSize, len(sk))
	}
}

func TestKeyGenInvalidSeed(t *testing.T) {
	_, _, err := KeyGen([]byte("short"))
	if err == nil {
		t.Error("expected error for short seed")
	}
}

func TestProveInvalidSecretKey(t *testing.T) {
	_, _, err := Prove([]byte("short"), []byte("message"))
	if err == nil {
		t.Error("expected error for short secret key")
	}
}

func TestProveAndVerify(t *testing.T) {
	pk, sk, err := KeyGen(testSeed)
	if err != nil {
		t.Fatalf("KeyGen failed: %v", err)
	}

	alpha := []byte("test input message")
	proof, output, err := Prove(sk, alpha)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}

	if len(proof) != ProofSize {
		t.Errorf("expected proof of %d bytes, got %d", ProofSize, len(proof))
	}
	if len(output) != OutputSize {
		t.Errorf("expected output of %d bytes, got %d", OutputSize, len(output))
	}

	// Verify
	verifiedOutput, err := VerifyAndHash(pk, proof, alpha)
	if err != nil {
		t.Fatalf("VerifyAndHash failed: %v", err)
	}

	if !bytes.Equal(output, verifiedOutput) {
		t.Error("output mismatch between Prove and VerifyAndHash")
	}
}

func TestPreparedProverMatchesStandaloneProof(t *testing.T) {
	prover, err := NewPreparedProver(testSeed)
	require.NoError(t, err)
	defer prover.Destroy()
	inputs := [][]byte{
		nil,
		[]byte("test input message"),
		bytes.Repeat([]byte{0x42}, 256),
	}
	for _, alpha := range inputs {
		wantProof, wantOutput, err := Prove(testSeed, alpha)
		require.NoError(t, err)
		proof, output, err := prover.Prove(alpha)
		require.NoError(t, err)
		require.Equal(t, wantProof, proof)
		require.Equal(t, wantOutput, output)
		verified, err := VerifyAndHash(prover.PublicKey(), proof, alpha)
		require.NoError(t, err)
		require.Equal(t, output, verified)
	}
}

func TestPreparedProverOutputMatchesProof(t *testing.T) {
	seeds := [][]byte{
		testSeed,
		bytes.Repeat([]byte{0}, SeedSize),
		bytes.Repeat([]byte{0xff}, SeedSize),
	}
	inputs := [][]byte{nil, []byte("leader slot"), bytes.Repeat([]byte{0x42}, 256)}
	nonces := []common.Nonce{
		{Type: common.NonceTypeNeutral},
		{Type: common.NonceTypeNonce, Value: [32]byte{1, 2, 3}},
	}
	for _, nonce := range nonces {
		cpraos, err := MkInputVrfFromNonce(42, nonce)
		require.NoError(t, err)
		tpraos, err := MkSeedTPraosFromNonce(42, nonce, SeedL())
		require.NoError(t, err)
		inputs = append(inputs, cpraos, tpraos)
	}
	for _, seed := range seeds {
		prover, err := NewPreparedProver(seed)
		require.NoError(t, err)
		for _, input := range inputs {
			proof, want, err := prover.Prove(input)
			require.NoError(t, err)
			got, err := prover.Output(input)
			require.NoError(t, err)
			require.Equal(t, want, got)
			fromProof, err := ProofToHash(proof)
			require.NoError(t, err)
			require.Equal(t, fromProof, got)
		}
		prover.Destroy()
		got, err := prover.Output([]byte("after destroy"))
		require.NoError(t, err)
		_, want, err := prover.Prove([]byte("after destroy"))
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	var nilProver *PreparedProver
	_, err := nilProver.Output(nil)
	require.EqualError(t, err, "secret key must be 32 bytes")
	_, err = (&PreparedProver{}).Output(nil)
	require.EqualError(t, err, "secret key must be 32 bytes")
}

func TestPreparedProverDestroyPreservesSignerBehavior(t *testing.T) {
	prover, err := NewPreparedProver(testSeed)
	require.NoError(t, err)
	publicKey := prover.PublicKey()
	publicKey[0] ^= 0xff
	require.NotEqual(t, publicKey, prover.PublicKey())
	prover.Destroy()
	for _, v := range prover.state.secretKey {
		require.Zero(t, v)
	}
	proof, output, err := prover.Prove([]byte("after destroy"))
	require.NoError(t, err)
	wantProof, wantOutput, err := Prove(make([]byte, SeedSize), []byte("after destroy"))
	require.NoError(t, err)
	require.Equal(t, wantProof, proof)
	require.Equal(t, wantOutput, output)
}

func TestPreparedProverCopyObservesDestroy(t *testing.T) {
	t.Parallel()
	prover, err := NewPreparedProver(testSeed)
	require.NoError(t, err)
	clone := *prover
	prover.Destroy()
	alpha := []byte("after destroy")
	wantProof, wantOutput, err := Prove(make([]byte, SeedSize), alpha)
	require.NoError(t, err)
	proof, output, err := clone.Prove(alpha)
	require.NoError(t, err)
	require.Equal(t, wantProof, proof)
	require.Equal(t, wantOutput, output)
}

func TestPreparedProverPublicKeyNeverNil(t *testing.T) {
	t.Parallel()
	var nilProver *PreparedProver
	require.NotNil(t, nilProver.PublicKey())
	require.NotNil(t, (&PreparedProver{}).PublicKey())
}

// Run with -race: the race detector reports an unsynchronized Destroy.
func TestPreparedProverConcurrentProveAndDestroy(t *testing.T) {
	t.Parallel()
	prover, err := NewPreparedProver(testSeed)
	require.NoError(t, err)
	alpha := []byte("concurrent")
	liveProof, liveOutput, err := Prove(testSeed, alpha)
	require.NoError(t, err)
	zeroProof, zeroOutput, err := Prove(make([]byte, SeedSize), alpha)
	require.NoError(t, err)
	const provers = 8
	start := make(chan struct{})
	proofs := make([][]byte, provers)
	outputs := make([][]byte, provers)
	errs := make([]error, provers)
	outputErrs := make([]error, provers)
	var wg sync.WaitGroup
	for i := range provers {
		wg.Go(func() {
			<-start
			proofs[i], _, errs[i] = prover.Prove(alpha)
			outputs[i], outputErrs[i] = prover.Output(alpha)
		})
	}
	wg.Go(func() {
		<-start
		prover.Destroy()
	})
	close(start)
	wg.Wait()
	for i := range provers {
		require.NoError(t, errs[i])
		require.NoError(t, outputErrs[i])
		require.Condition(t, func() bool {
			return bytes.Equal(proofs[i], liveProof) ||
				bytes.Equal(proofs[i], zeroProof)
		}, "proof %d is neither the live nor the destroyed signer's proof", i)
		require.Condition(t, func() bool {
			return bytes.Equal(outputs[i], liveOutput) ||
				bytes.Equal(outputs[i], zeroOutput)
		}, "output %d is neither the live nor the destroyed signer's output", i)
	}
}

func TestVerify(t *testing.T) {
	pk, sk, err := KeyGen(testSeed)
	if err != nil {
		t.Fatalf("KeyGen failed: %v", err)
	}

	alpha := []byte("test input")
	proof, output, err := Prove(sk, alpha)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}

	// Verify with correct output
	valid, err := Verify(pk, proof, output, alpha)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !valid {
		t.Error("expected valid verification")
	}

	// Verify with wrong output
	wrongOutput := make([]byte, OutputSize)
	valid, err = Verify(pk, proof, wrongOutput, alpha)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if valid {
		t.Error("expected invalid verification with wrong output")
	}
}

func TestProofDeterminism(t *testing.T) {
	_, sk, err := KeyGen(testSeed)
	if err != nil {
		t.Fatalf("KeyGen failed: %v", err)
	}

	alpha := []byte("determinism test")

	proof1, output1, err := Prove(sk, alpha)
	if err != nil {
		t.Fatalf("first Prove failed: %v", err)
	}

	proof2, output2, err := Prove(sk, alpha)
	if err != nil {
		t.Fatalf("second Prove failed: %v", err)
	}

	if !bytes.Equal(proof1, proof2) {
		t.Error("proofs are not deterministic")
	}
	if !bytes.Equal(output1, output2) {
		t.Error("outputs are not deterministic")
	}
}

func TestMkInputVrf(t *testing.T) {
	slot := int64(12345)
	eta0 := make([]byte, 32)
	for i := range eta0 {
		eta0[i] = byte(i)
	}

	input, err := MkInputVrf(slot, eta0)
	if err != nil {
		t.Fatalf("MkInputVrf failed: %v", err)
	}
	if len(input) != 32 {
		t.Errorf("expected 32-byte input, got %d", len(input))
	}

	// Same inputs should produce same output
	input2, err := MkInputVrf(slot, eta0)
	if err != nil {
		t.Fatalf("MkInputVrf failed: %v", err)
	}
	if !bytes.Equal(input, input2) {
		t.Error("MkInputVrf not deterministic")
	}

	// Different slot should produce different output
	input3, err := MkInputVrf(slot+1, eta0)
	if err != nil {
		t.Fatalf("MkInputVrf failed: %v", err)
	}
	if bytes.Equal(input, input3) {
		t.Error("expected different outputs for different slots")
	}
}

func TestMkInputVrfInvalidEta0Length(t *testing.T) {
	tests := []struct {
		name string
		eta0 []byte
	}{
		{name: "ZeroLength", eta0: []byte{}},
		{name: "Short", eta0: make([]byte, 31)},
		{name: "Oversized", eta0: make([]byte, 33)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := MkInputVrf(12345, tc.eta0)
			assert.Error(t, err)
		})
	}
}

func TestMkSeedTPraos(t *testing.T) {
	slot := int64(12345)
	eta0 := make([]byte, 32)
	for i := range eta0 {
		eta0[i] = byte(i)
	}

	// MkSeedTPraos with zero seed constant should equal MkInputVrf
	// (XOR with zero is identity)
	zeroSeed := make([]byte, 32)
	tpraosWithZero, err := MkSeedTPraos(slot, eta0, zeroSeed)
	assert.NoError(t, err)
	praos, err := MkInputVrf(slot, eta0)
	assert.NoError(t, err)
	assert.Equal(
		t,
		praos,
		tpraosWithZero,
		"MkSeedTPraos with zero seed should equal MkInputVrf",
	)

	// MkSeedTPraos with SeedEta should differ from MkInputVrf
	tpraosSeed, err := MkSeedTPraos(slot, eta0, SeedEta())
	assert.NoError(t, err)
	assert.NotEqual(
		t,
		praos,
		tpraosSeed,
		"TPraos seed should differ from CPraos input",
	)

	// MkSeedTPraos should be deterministic
	tpraosSeed2, err := MkSeedTPraos(slot, eta0, SeedEta())
	assert.NoError(t, err)
	assert.Equal(t, tpraosSeed, tpraosSeed2, "MkSeedTPraos not deterministic")

	// Different seed constants should produce different results
	tpraosL, err := MkSeedTPraos(slot, eta0, SeedL())
	assert.NoError(t, err)
	assert.NotEqual(
		t,
		tpraosSeed,
		tpraosL,
		"SeedEta and SeedL should produce different results",
	)

	// Verify SeedEta is blake2b-256 of uint64be(0)
	seedEtaVal := SeedEta()
	var uint64beBytes [8]byte
	binary.BigEndian.PutUint64(uint64beBytes[:], 0)
	expected := blake2b.Sum256(uint64beBytes[:])
	assert.Equal(
		t,
		expected[:],
		seedEtaVal,
		"SeedEta should be blake2b-256(uint64be(0))",
	)

	// Verify XOR property: base XOR seed XOR seed = base
	recovered := make([]byte, len(tpraosSeed))
	for i := range tpraosSeed {
		recovered[i] = tpraosSeed[i] ^ seedEtaVal[i]
	}
	assert.Equal(t, praos, recovered, "XOR inverse should recover base")
}

// Expected values follow the reference VRF inputs, which append nothing for a
// NeutralNonce epoch nonce: Praos mkInputVRF (Cardano.Protocol.Praos.VRF) is
// blake2b-256(slot_be64 || η0), TPraos mkSeed
// (Cardano.Protocol.TPraos.BlockHeader) XORs that with the seed constant.
// The hashes were computed with b2sum -l 256, not with the reference itself.
func TestVrfInputFromNonce(t *testing.T) {
	const slot = 12345
	neutral := common.Nonce{Type: common.NonceTypeNeutral}
	eta0 := common.Nonce{Type: common.NonceTypeNonce}
	for i := range eta0.Value {
		eta0.Value[i] = byte(i)
	}
	for _, test := range []struct {
		name string
		mk   func(common.Nonce) ([]byte, error)
		// want for a neutral epoch nonce: blake2b-256(slot_be64), XORed
		// with the seed constant for TPraos.
		neutral string
		// want for eta0: blake2b-256(slot_be64 || eta0), XORed likewise.
		nonce string
	}{
		{
			"Praos",
			func(n common.Nonce) ([]byte, error) {
				return MkInputVrfFromNonce(slot, n)
			},
			"8e39b6af2f61349cdb5ef1ddb1dfd7d73f86c669e7ae2aad0c2c9ab6c0ce11a6",
			"28822b975b7cb607daffde60986defec28effe291de49ddcedd7058099f28939",
		},
		{
			"TPraos nonce seed",
			func(n common.Nonce) ([]byte, error) {
				return MkSeedTPraosFromNonce(slot, n, SeedEta())
			},
			"0fddccb6c9d3af96bee7a8cad3118694d2b6164ff9f30e0e2c3bc8e6abeee0fa",
			"",
		},
		{
			"TPraos leader seed",
			func(n common.Nonce) ([]byte, error) {
				return MkSeedTPraosFromNonce(slot, n, SeedL())
			},
			"9ce4bcc5526f16b64ccc9c7d8b048da05755daae226c97c524cdd0cbe5342bc6",
			"",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.mk(neutral)
			require.NoError(t, err)
			require.Equal(t, test.neutral, hex.EncodeToString(got))
			got, err = test.mk(eta0)
			require.NoError(t, err)
			if test.nonce != "" {
				require.Equal(t, test.nonce, hex.EncodeToString(got))
			}
			_, err = test.mk(common.Nonce{Type: 2})
			require.Error(t, err)
		})
	}
	// A nonneutral epoch nonce gives the byte functions' value.
	legacy, err := MkInputVrf(slot, eta0.Value[:])
	require.NoError(t, err)
	got, err := MkInputVrfFromNonce(slot, eta0)
	require.NoError(t, err)
	require.Equal(t, legacy, got)
	for _, seed := range [][]byte{SeedEta(), SeedL()} {
		legacy, err := MkSeedTPraos(slot, eta0.Value[:], seed)
		require.NoError(t, err)
		got, err := MkSeedTPraosFromNonce(slot, eta0, seed)
		require.NoError(t, err)
		require.Equal(t, legacy, got)
	}
	_, err = MkSeedTPraosFromNonce(slot, eta0, make([]byte, 31))
	require.Error(t, err)
}

func TestProofToHash(t *testing.T) {
	_, sk, err := KeyGen(testSeed)
	if err != nil {
		t.Fatalf("KeyGen failed: %v", err)
	}

	alpha := []byte("test")
	proof, output, err := Prove(sk, alpha)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}

	hash, err := ProofToHash(proof)
	if err != nil {
		t.Fatalf("ProofToHash failed: %v", err)
	}

	if !bytes.Equal(output, hash) {
		t.Error("ProofToHash output doesn't match Prove output")
	}
}

func TestProofToHashInvalidProof(t *testing.T) {
	_, err := ProofToHash([]byte("short"))
	if err == nil {
		t.Error("expected error for short proof")
	}
}

// TestWithCardanoVectors tests against known Cardano test vectors
func TestWithCardanoVectors(t *testing.T) {
	// Known test vector from Cardano
	seedHex := "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60"
	seed, err := hex.DecodeString(seedHex)
	if err != nil {
		t.Fatalf("failed to decode seed hex: %v", err)
	}

	pk, sk, err := KeyGen(seed)
	if err != nil {
		t.Fatalf("KeyGen failed: %v", err)
	}

	// The public key should be deterministic
	expectedPkHex := "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a"
	expectedPk, err := hex.DecodeString(expectedPkHex)
	if err != nil {
		t.Fatalf("failed to decode expected public key hex: %v", err)
	}
	if !bytes.Equal(pk, expectedPk) {
		t.Errorf(
			"public key mismatch:\nexpected: %x\ngot:      %x",
			expectedPk,
			pk,
		)
	}

	// Test proving with empty alpha
	alpha := []byte("")
	proof, _, err := Prove(sk, alpha)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}

	// Verify the proof
	_, err = VerifyAndHash(pk, proof, alpha)
	if err != nil {
		t.Errorf("Verification failed: %v", err)
	}
}
