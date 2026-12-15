// The Lav128FS profile runs the reference commitments and responses with the
// inner LANES verifier challenges derived from the transcript. The hash
// layout follows RustCrypto's Lav128Compact round structure so the two stay
// comparable, but every domain string is distinct: a Lav128FS transcript
// can never be mistaken for a Lav128Compact one.
package core

import (
	"crypto/sha3"
	"encoding/binary"
)

const fsDomain = "BlinkLabs/LaV/Lav128FS/v1/"
const fsOuterDomain = fsDomain + "outer\x00"

func fsHash(label string, initial [32]byte) *sha3.SHAKE {
	h := sha3.NewSHAKE256()
	h.Write([]byte(fsDomain + label + "\x00"))
	h.Write(initial[:])
	return h
}

func outerPolyHash(h *sha3.SHAKE, poly *Poly) {
	var block [32 * 8]byte
	for i, x := range poly {
		binary.LittleEndian.PutUint64(block[8*i:], uint64(x))
	}
	h.Write(block[:])
}

func innerPolyHash(h *sha3.SHAKE, poly *Hat) {
	var block [128 * 4]byte
	for i, x := range poly {
		binary.LittleEndian.PutUint32(block[4*i:], uint32(x))
	}
	h.Write(block[:])
}

func fsDigest(h *sha3.SHAKE) (out [32]byte) {
	h.Read(out[:])
	return out
}

// fsStatement binds the setup seed, verification key, claimed output and
// message. It seeds the outer transcript, which in turn seeds the inner one.
func fsStatement(setup [32]byte, key []Poly, value Poly, msg []byte) [32]byte {
	h := fsHash("statement", setup)
	for i := range key {
		outerPolyHash(h, &key[i])
	}
	outerPolyHash(h, &value)
	h.Write(msg)
	return fsDigest(h)
}

// fsCoins hedges the prover's randomness with the statement.
func fsCoins(seed, statement [32]byte) [32]byte {
	h := fsHash("coins", seed)
	h.Write(statement[:])
	return fsDigest(h)
}

func fsInnerStatement(outer [32]byte, z []Poly, f Poly) [32]byte {
	h := fsHash("inner", outer)
	for i := range z {
		outerPolyHash(h, &z[i])
	}
	outerPolyHash(h, &f)
	return fsDigest(h)
}

// fsFirstRound derives the membership challenges alpha and the linear
// relation challenges gamma from the first message and the full commitment
// masks w.
func fsFirstRound(base [32]byte, tn0 Hat, w *[7]Hat, alpha []Hat, gamma []int64) [32]byte {
	h := fsHash("round1", base)
	innerPolyHash(h, &tn0)
	for i := range w {
		innerPolyHash(h, &w[i])
	}
	seed := fsDigest(h)
	sampleHatPolys(alpha, newPRG(seed, 0))
	sampleHat(gamma, newPRG(seed, 1))
	return seed
}

// fsLastRound binds the remaining prover messages. Its digest is the proof's
// transmitted seed; the inner challenge c is sampled from it.
func fsLastRound(first [32]byte, tn [3]Hat, h, v, vPrime Hat) [32]byte {
	state := fsHash("round2", first)
	for _, p := range []*Hat{&tn[1], &tn[2], &h, &v, &vPrime} {
		innerPolyHash(state, p)
	}
	return fsDigest(state)
}

func fsChallenge(seed [32]byte) (c Short) {
	sampleChallenge(&c, newPRG(seed, 2))
	return c
}
