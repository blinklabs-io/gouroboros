package core

import (
	"sync"
	"testing"
)

type fixture struct {
	pp    *PublicParams
	sk    *ProvingKey
	msg   []byte
	value Output
	wire  []byte
}

var (
	fixtureOnce sync.Once
	fixtureData fixture
)

var (
	testSetup   = [SeedSize]byte{1}
	testKeySeed = [SeedSize]byte{2}
	testCoins   = [SeedSize]byte{3}
)

// testProof returns one honest proof shared by the tests that only inspect it.
func testProof(tb testing.TB) *fixture {
	tb.Helper()
	fixtureOnce.Do(func() {
		pp := NewPublicParams(testSetup)
		sk := pp.NewProvingKey(testKeySeed)
		msg := []byte("lav fs test message")
		value, proof := Prove(sk, msg, testCoins)
		fixtureData = fixture{pp: pp, sk: sk, msg: msg, value: value, wire: EncodeProof(Raw(proof))}
	})
	return &fixtureData
}

func (f *fixture) verify(wire []byte) bool {
	return f.verifyFor(f.sk.VerifyingKey(), f.msg, f.value, wire)
}

func (f *fixture) verifyFor(vk *VerifyingKey, msg []byte, value Output, wire []byte) bool {
	raw, err := DecodeProof(wire)
	if err != nil {
		return false
	}
	return Verify(vk, msg, value, Wrap(raw))
}
