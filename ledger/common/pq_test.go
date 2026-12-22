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

package common_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

var pqOn = &pqcrypto.Config{Enabled: true}

// newPQSignedConwayTx returns a transaction with one vkey witness signed
// with a pqcrypto scheme over the transaction hash.
func newPQSignedConwayTx(
	t *testing.T,
	alg pqcrypto.AlgID,
) (*conway.ConwayTransaction, []byte) {
	t.Helper()
	scheme, err := pqcrypto.Scheme(alg)
	require.NoError(t, err)
	seed := bytes.Repeat([]byte{0x07}, scheme.SeedSize())
	vk, err := pqcrypto.PublicKeyObject(alg, seed)
	require.NoError(t, err)
	tx := &conway.ConwayTransaction{TxIsValid: true}
	tx.Body.TxFee = 1
	bodyCbor, err := cbor.Encode(&tx.Body)
	require.NoError(t, err)
	tx.Body.SetCbor(bodyCbor)
	hash := tx.Hash()
	sig, err := pqcrypto.SignObject(alg, seed, hash[:])
	require.NoError(t, err)
	tx.WitnessSet.VkeyWitnesses = cbor.NewSetType(
		[]common.VkeyWitness{{Vkey: vk, Signature: sig}},
		false,
	)
	return tx, vk
}

func pqSignatureRule(
	tx common.Transaction,
	cfg *pqcrypto.Config,
	signatures *common.PreverifiedSignatures,
) error {
	return common.VerifyTransactionWithSignatures(
		tx,
		0,
		common.WithPQConfig(mockledger.NewMockLedgerStateWithUtxos(nil), cfg),
		nil,
		[]common.UtxoValidationRuleFunc{common.UtxoValidateSignatures},
		signatures,
	)
}

func TestPQWitnessesGateOnAccepts(t *testing.T) {
	t.Parallel()
	for _, alg := range []pqcrypto.AlgID{
		pqcrypto.AlgMLDSA44, pqcrypto.AlgFNDSA512, pqcrypto.AlgSLHDSASHA2128s,
	} {
		t.Run(alg.String(), func(t *testing.T) {
			t.Parallel()
			tx, _ := newPQSignedConwayTx(t, alg)
			require.NoError(t, pqSignatureRule(tx, pqOn, nil))
		})
	}
}

// A preverified result is classical. With the gate on it must not decide the
// outcome, or every PQ transaction preverified without the gate would fail.
func TestPQWitnessesGateOnIgnoresClassicalPreverification(t *testing.T) {
	t.Parallel()
	tx, _ := newPQSignedConwayTx(t, pqcrypto.AlgMLDSA44)
	signatures := common.PreverifySignatures(tx)
	require.Error(t, pqSignatureRule(tx, nil, signatures))
	require.NoError(t, pqSignatureRule(tx, pqOn, signatures))
}

// A result recorded by PreverifyPQSignatures decides the outcome with the gate
// on, so a transaction validated again is not verified again. A classical
// result never stands in for a post-quantum one, nor the reverse.
func TestPQWitnessesGateOnReusesPQPreverification(t *testing.T) {
	t.Parallel()
	recorded := errors.New("recorded outcome")
	tx, _ := newPQSignedConwayTx(t, pqcrypto.AlgMLDSA44)
	require.ErrorIs(t, pqSignatureRule(
		tx, pqOn, common.PreverifiedSignaturesWithError(tx, recorded, true),
	), recorded)
	require.NoError(t, pqSignatureRule(
		tx, pqOn, common.PreverifiedSignaturesWithError(tx, recorded, false),
	))
	classical := newSignedConwayTx(t, vkeyWitness, 1, true)
	require.NoError(t, pqSignatureRule(
		classical, nil, common.PreverifiedSignaturesWithError(classical, recorded, true),
	))
}

func TestPreverifyPQSignaturesMatchesInlineVerification(t *testing.T) {
	t.Parallel()
	tx, _ := newPQSignedConwayTx(t, pqcrypto.AlgFNDSA512)
	require.True(t, common.PreverifyPQSignatures(tx).PostQuantum())
	require.False(t, common.PreverifySignatures(tx).PostQuantum())
	require.NoError(t, pqSignatureRule(tx, pqOn, common.PreverifyPQSignatures(tx)))
	sig := tx.WitnessSet.VkeyWitnesses.Items()[0].Signature
	sig[len(sig)-1] ^= 0xff
	require.ErrorContains(
		t,
		pqSignatureRule(tx, pqOn, common.PreverifyPQSignatures(tx)),
		"invalid vkey signature",
	)
	legacy := newSignedConwayTx(t, vkeyWitness, 1, true)
	require.ErrorIs(
		t,
		pqSignatureRule(legacy, pqOn, common.PreverifyPQSignatures(legacy)),
		pqcrypto.ErrLegacyRejected,
	)
}

func TestPQWitnessesGateOnRejectsClassical(t *testing.T) {
	t.Parallel()
	for _, kind := range []witnessKind{vkeyWitness, bootstrapWitness} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			tx := newSignedConwayTx(t, kind, 1, true)
			// The classical signature is valid, so only the gate rejects it.
			require.NoError(t, pqSignatureRule(tx, nil, nil))
			require.ErrorIs(
				t, pqSignatureRule(tx, pqOn, nil), pqcrypto.ErrLegacyRejected,
			)
		})
	}
}

func TestPQWitnessesGateOnRejectsBadSignature(t *testing.T) {
	t.Parallel()
	tx, _ := newPQSignedConwayTx(t, pqcrypto.AlgMLDSA44)
	sig := tx.WitnessSet.VkeyWitnesses.Items()[0].Signature
	sig[len(sig)-1] ^= 0xff
	err := pqSignatureRule(tx, pqOn, nil)
	require.ErrorContains(t, err, "invalid vkey signature")
	require.NotErrorIs(t, err, pqcrypto.ErrLegacyRejected)
}

func TestPQWitnessesGateOffRejectsObjects(t *testing.T) {
	t.Parallel()
	tx, _ := newPQSignedConwayTx(t, pqcrypto.AlgMLDSA44)
	require.ErrorIs(t, pqSignatureRule(tx, nil, nil), pqcrypto.ErrNotEnabled)
	require.ErrorIs(
		t,
		pqSignatureRule(tx, &pqcrypto.Config{}, nil),
		pqcrypto.ErrNotEnabled,
	)
}

// The credential hash covers the object header: the hash an input address
// names is Blake2b-224 of the whole object, not of the raw key body.
func TestPQWitnessKeyHashCoversObjectHeader(t *testing.T) {
	t.Parallel()
	_, vk := newPQSignedConwayTx(t, pqcrypto.AlgMLDSA44)
	obj, err := pqcrypto.Decode(vk)
	require.NoError(t, err)
	witnesses := mockledger.NewMockTransactionWitnessSet().WithVkeyWitnesses(
		common.VkeyWitness{Vkey: vk},
	)

	input, state := keyHashInputFixture(t, common.Blake2b224Hash(vk))
	tx := mockledger.NewTransactionBuilder().WithWitnesses(witnesses)
	tx.WithInputs(input)
	require.NoError(t, common.ValidateInputVKeyWitnesses(tx, state))

	input, state = keyHashInputFixture(t, common.Blake2b224Hash(obj.Body))
	tx = mockledger.NewTransactionBuilder().WithWitnesses(witnesses)
	tx.WithInputs(input)
	require.ErrorContains(
		t,
		common.ValidateInputVKeyWitnesses(tx, state),
		"missing vkey witness for input",
	)
}

func TestVkeyWitnessDecodeAcceptsObjectsOrLegacyLengths(t *testing.T) {
	t.Parallel()
	vk, err := pqcrypto.PublicKeyObject(
		pqcrypto.AlgMLDSA44, bytes.Repeat([]byte{1}, 32),
	)
	require.NoError(t, err)
	sig, err := pqcrypto.SignObject(
		pqcrypto.AlgMLDSA44, bytes.Repeat([]byte{1}, 32), []byte("m"),
	)
	require.NoError(t, err)
	decode := func(vkey, signature []byte) error {
		data, err := cbor.Encode([]any{vkey, signature})
		require.NoError(t, err)
		var w common.VkeyWitness
		_, err = cbor.Decode(data, &w)
		return err
	}
	require.NoError(t, decode(vk, sig))
	require.NoError(t, decode(make([]byte, 32), make([]byte, 64)))
	// Neither the legacy length nor a well-formed object.
	require.Error(t, decode(vk[:len(vk)-1], sig))
	require.Error(t, decode(vk, sig[:len(sig)-1]))
	require.Error(t, decode(make([]byte, 33), make([]byte, 64)))
	// A well-formed object of the wrong kind in either position.
	require.Error(t, decode(sig, sig))
	require.Error(t, decode(vk, vk))
}

func TestNonceFromPraosVRFAcceptsLaVOutput(t *testing.T) {
	t.Parallel()
	out := bytes.Repeat([]byte{0x5A}, pqcrypto.VRFOutputSize)
	got, err := common.NonceFromPraosVRF(out)
	require.NoError(t, err)
	// H(H("N" || output)), as for the 64-byte output.
	inner := common.Blake2b256Hash(append([]byte{'N'}, out...))
	want := common.Blake2b256Hash(inner[:])
	require.Equal(t, [32]byte(want), [32]byte(got.Value))
	_, err = common.NonceFromPraosVRF(out[:100])
	require.Error(t, err)
}
