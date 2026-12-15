package core

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"
)

func TestSignedReduction(t *testing.T) {
	t.Parallel()
	for _, q := range []int64{Q0, P, QHat} {
		for _, x := range []int64{-1 << 63, -q * q, -q - 1, -q, -q + 1, -1, 0, 1, q - 1, q, q + 1, q * q, 1<<63 - 1} {
			want := x % q
			if want < 0 {
				want += q
			}
			if got := reduceSigned(x, q, ^uint64(0)/uint64(q)); got != want {
				t.Fatalf("reduceSigned(%d, %d) = %d, want %d", x, q, got, want)
			}
		}
	}
}

// The fixture hashes canonical C coefficient arrays, encoded little-endian
// int64 in the order below (tarcieri/lav at 64574f8). Including intermediate
// representations catches a consistent change of scale or twiddle ordering
// that ring identities and final products alone would miss.
func TestReferenceRingRepresentations(t *testing.T) {
	t.Parallel()
	h := sha256.New()
	write := func(p []int64) {
		for _, x := range p {
			var word [8]byte
			binary.LittleEndian.PutUint64(word[:], uint64(x))
			h.Write(word[:])
		}
	}
	var a, b Poly
	for i := range a {
		a[i] = int64(7919 * (i - 15))
		b[i] = int64(43211 * ((i * i % 19) - 9))
	}
	ca, cb := toCRT(&a), toCRT(&b)
	write(ca.P[:])
	direct := crtMul(&ca, &cb)
	pNTT(&ca.P)
	pNTT(&cb.P)
	write(ca.P[:])
	prod := crtMulNTT(&ca, &cb)
	pINTT(&prod.P)
	if prod != direct {
		t.Fatal("NTT and coefficient-domain products disagree")
	}
	r := fromCRT(&prod)
	write(r[:])
	r = crtRound(&prod)
	write(r[:])

	var x, y Hat
	for i := range x {
		j := int64(i)
		x[i] = (1000003*j*j + 317*j) % QHat
		y[i] = (90091*j + 14037) % QHat
	}
	hatNTT(&x)
	hatNTT(&y)
	write(x[:])
	z := hatMul(&x, &y)
	write(z[:])
	hatINTT(&z)
	write(z[:])
	const want = "93ae0f8573bc6992aa77d493bb7668601ca7ce0b3904aa7db960c588df2a770b"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("C reference ring digest = %s, want %s", got, want)
	}
}
