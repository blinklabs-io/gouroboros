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

package peras

import (
	"encoding/binary"
	"math/big"
	"testing"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	"golang.org/x/crypto/blake2b"
)

// testKey is a deterministic BLS12-381 key pair for tests.
type testKey struct {
	secret fr.Element
	public bls12381.G2Affine
}

func newTestKey(seed uint64) testKey {
	var k testKey
	k.secret.SetUint64(seed + 1000003)
	_, _, _, g2 := bls12381.Generators()
	var bi big.Int
	k.secret.BigInt(&bi)
	k.public.ScalarMultiplication(&g2, &bi)
	return k
}

// sign signs the role context followed by the hash, written out here
// independently of the production helpers.
func (k testKey) sign(t *testing.T, context string, hash [32]byte) []byte {
	t.Helper()
	msg := append([]byte(context), hash[:]...)
	h, err := bls12381.HashToG1(
		msg,
		[]byte("BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_POP_"),
	)
	if err != nil {
		t.Fatal(err)
	}
	var bi big.Int
	k.secret.BigInt(&bi)
	var sig bls12381.G1Affine
	sig.ScalarMultiplication(&h, &bi)
	b := sig.Bytes()
	return b[:]
}

func aggregateSigs(t *testing.T, sigs [][]byte) [SignatureSize]byte {
	t.Helper()
	var acc bls12381.G1Jac
	for _, s := range sigs {
		var p bls12381.G1Affine
		if _, err := p.SetBytes(s); err != nil {
			t.Fatal(err)
		}
		acc.AddMixed(&p)
	}
	var out bls12381.G1Affine
	out.FromJacobian(&acc)
	b := out.Bytes()
	return b
}

func testVoteHash(round uint64, b BoostedBlock) [32]byte {
	buf := binary.BigEndian.AppendUint64(nil, round)
	if !b.IsOrigin {
		buf = binary.BigEndian.AppendUint64(buf, b.Slot)
		buf = append(buf, b.Hash[:]...)
	}
	return blake2b.Sum256(buf)
}

func testVRFHash(round uint64, nonce []byte) [32]byte {
	buf := binary.BigEndian.AppendUint64(nil, round)
	buf = append(buf, nonce...)
	return blake2b.Sum256(buf)
}

type testPool struct {
	id    PoolID
	stake int64
	key   testKey
}

// testNetwork is a committee of pools with deterministic keys, in the
// order the pools were given, plus the committee's seat order.
type testNetwork struct {
	committee *Committee
	byID      map[PoolID]testPool
	nonce     []byte
}

func newTestNetwork(
	t *testing.T,
	stakes []int64,
	target uint64,
	nonce []byte,
) *testNetwork {
	t.Helper()
	n := &testNetwork{byID: map[PoolID]testPool{}, nonce: nonce}
	var candidates []Candidate
	for i, stake := range stakes {
		var id PoolID
		id[0], id[PoolIDSize-1] = byte(i+1), 0xa5
		key := newTestKey(uint64(i))
		raw := key.public.RawBytes()
		n.byID[id] = testPool{id: id, stake: stake, key: key}
		candidates = append(candidates, Candidate{
			PoolID:    id,
			Stake:     big.NewRat(stake, 1),
			PublicKey: raw[:],
		})
	}
	c, err := NewCommittee(CommitteeInput{
		EpochNonce: nonce,
		TargetSize: target,
		Candidates: candidates,
	})
	if err != nil {
		t.Fatal(err)
	}
	n.committee = c
	return n
}

func (n *testNetwork) keyAt(seat int) testKey {
	return n.byID[n.committee.seats[seat].poolID].key
}

func (n *testNetwork) context() *EpochContext {
	return &EpochContext{
		Committee:       n.committee,
		StartRound:      10,
		EndRound:        20,
		QuorumThreshold: big.NewRat(3, 4),
		SafetyMargin:    big.NewRat(0, 1),
	}
}

// forge builds a certificate from the given seats. Seats at or past the
// persistent size carry a VRF output.
func (n *testNetwork) forge(
	t *testing.T,
	round uint64,
	block BoostedBlock,
	seats []uint16,
) *Certificate {
	t.Helper()
	cert := &Certificate{RoundNo: round, BoostedBlock: block}
	cert.Voters.Seats = seats
	var sigs [][]byte
	for _, s := range seats {
		key := n.keyAt(int(s))
		sigs = append(sigs, key.sign(t, "VOTE:PERAS/LEDGER:V0",
			testVoteHash(round, block)))
		if n.committee.isPersistent(int(s)) {
			continue
		}
		var out VRFOutput
		copy(out[:], key.sign(t, "VRF:PERAS/LEDGER:V0",
			testVRFHash(round, n.nonce)))
		cert.Voters.NonPersistent = append(cert.Voters.NonPersistent, out)
	}
	cert.Signature = aggregateSigs(t, sigs)
	return cert
}

func testBlock() BoostedBlock {
	b := BoostedBlock{Slot: 1234}
	for i := range b.Hash {
		b.Hash[i] = byte(i)
	}
	return b
}
