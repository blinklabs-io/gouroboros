package core

import (
	"crypto/sha3"
	"encoding/binary"
)

// Rho binds the high bits of the public-key relation to the LANES+ challenge.
// Verification reconstructs these bytes from z and c and calls Callback with nil.
// Statement is the digest of the public statement; every transcript starts from it.
type Rho struct {
	Statement [32]byte
	Callback  func(dst []byte, y []CRT)
}

type PlusProof struct {
	C, F  Poly
	Z     [secretRank]Poly
	Lanes LanesProof
}

type plusRelation struct {
	a    []CRT
	b, t CRT
}

const (
	phiEtaBound  = 1_318_888
	phiEtaMBound = 6_256_029
)

// Store the public part of the challenge transcript once per commitment. The
// byte order is fixed by lanes_plus.c: 32-bit inner coefficients, 40-bit CRT
// pairs, and 40-bit little-endian entries of both linear-relation matrices.
func (rel *plusRelation) prefix(pp *lanesParams, com *Commitment, rho *Rho) []byte {
	buf := make([]byte, 0, 224<<10)
	buf = append(buf, fsOuterDomain...)
	buf = append(buf, rho.Statement[:]...)
	appendHat := func(p *Hat) {
		for _, x := range p {
			buf = binary.LittleEndian.AppendUint32(buf, uint32(x))
		}
	}
	for i := range pp.B0 {
		for j := range pp.B0[i] {
			appendHat(&pp.B0[i][j])
		}
	}
	for i := range pp.B {
		for j := range pp.B[i] {
			appendHat(&pp.B[i][j])
		}
	}
	for i := range rel.a {
		buf = appendCRT(buf, &rel.a[i])
	}
	buf = appendCRT(buf, &rel.b)
	buf = appendCRT(buf, &rel.t)
	appendInt40 := func(x int64) {
		buf = binary.LittleEndian.AppendUint32(buf, uint32(x))
		buf = append(buf, byte(x>>32))
	}
	for i := range roundingG1 {
		for _, x := range roundingG1[i] {
			appendInt40(x)
		}
	}
	for i := range roundingG2 {
		for _, x := range roundingG2[i] {
			appendInt40(x)
		}
	}
	for i := range com.T0 {
		appendHat(&com.T0[i])
	}
	for i := range com.T {
		appendHat(&com.T[i])
	}
	return buf
}

func appendCRT(dst []byte, p *CRT) []byte {
	for i, q0 := range p.Q0 {
		dst = append(dst, byte(q0))
		dst = binary.LittleEndian.AppendUint32(dst, uint32(p.P[i]))
	}
	return dst
}

func outerChallenge(prefix []byte, w *CRT, rho *Rho, y []CRT) (Poly, [32]byte) {
	buf := appendCRT(prefix, w)
	const rhoBytes = publicRank * 32 * 2
	offset := len(buf)
	buf = append(buf, make([]byte, rhoBytes)...)
	rho.Callback(buf[offset:], y)
	var digest [32]byte
	h := sha3.NewSHAKE256()
	h.Write(buf)
	h.Read(digest[:])
	var c Poly
	for i, b := range digest {
		c[i] = (1 - 2*int64(b>>4&1)) * (1 + int64(b&15))
	}
	return c, digest
}

func innerBase(digest [32]byte, pi *PlusProof) [32]byte {
	return fsInnerStatement(digest, pi.Z[:], pi.F)
}

// The first block of the inner relation enforces u + c*m = f in the
// negacyclic ring. The second enforces G1*m - G2*v = 0.
func innerRelation(c, f *Poly) (*[64][192]int64, *[64]int64) {
	a := new([64][192]int64)
	u := new([64]int64)
	for i := range c {
		a[i][i] = 1
		for j := 0; j < i; j++ {
			a[j][32+i] = -c[32+j-i]
		}
		for j := i; j < len(c); j++ {
			a[j][32+i] = c[j-i]
		}
		copy(a[32+i][32:64], roundingG1[i][:])
		for j, x := range roundingG2[i] {
			a[32+i][64+j] = -x
		}
	}
	copy(u[:], f[:])
	return a, u
}

func plusNormBad(z []Poly, bound uint64) uint64 {
	var mask uint64
	for i := range z {
		for _, x := range z[i] {
			mask |= (bound - uint64(x)) | (uint64(x) + bound)
		}
	}
	return mask >> 63
}

func plusReject(z, shift []Poly, bound uint64, bernoulli func(int64, *prg) uint64, rng *prg) bool {
	var exponent int64
	for i := range z {
		for j, x := range shift[i] {
			exponent += x * (x - 2*z[i][j])
		}
	}
	// Always draw the Bernoulli coin, including when the norm check fails.
	return plusNormBad(z, bound)|(bernoulli(exponent, rng)>>63) != 0
}

func plusProve(out *PlusProof, rel *plusRelation, pp *lanesParams, com *Commitment,
	sec *lanesSecret, s []Poly, m, u *Poly, witness *[192]int64, rng *prg, rho *Rho) bool {
	prefix := rel.prefix(pp, com, rho)
	uCRT := toCRT(u)
	bu := crtMul(&rel.b, &uCRT)
	var y, cs [secretRank]Poly
	var yCRT [secretRank]CRT
	for {
		for i := range y {
			samplePhiEta(y[i][:], rng)
			yCRT[i] = toCRT(&y[i])
		}
		w := crtDot(rel.a, yCRT[:])
		w = crtAdd(&w, &bu)
		c, digest := outerChallenge(prefix, &w, rho, yCRT[:])
		out.C = c
		for i := range s {
			cs[i] = polyMul(&c, &s[i])
			out.Z[i] = polyAdd(&y[i], &cs[i])
		}
		cm := polyMul(&c, m)
		out.F = polyAdd(u, &cm)
		if plusReject(out.Z[:], cs[:], phiEtaBound, rejPhiEta, rng) {
			continue
		}
		if plusReject([]Poly{out.F}, []Poly{cm}, phiEtaMBound, rejPhiEtaM, rng) {
			continue
		}
		a, target := innerRelation(&c, &out.F)
		return lanesProve(&out.Lanes, pp, a, target, sec, witness, rng, innerBase(digest, out))
	}
}

func plusVerify(in *PlusProof, rel *plusRelation, pp *lanesParams, com *Commitment, rho *Rho) bool {
	if plusNormBad(in.Z[:], phiEtaBound)|plusNormBad([]Poly{in.F}, phiEtaMBound) != 0 {
		return false
	}
	var zCRT [secretRank]CRT
	for i := range in.Z {
		zCRT[i] = toCRT(&in.Z[i])
	}
	var offset Poly
	for i := range offset {
		offset[i] = Q0 / 2
	}
	offset = polyMul(&offset, &in.C)
	f := polyAdd(&in.F, &offset)
	fCRT, cCRT := toCRT(&f), toCRT(&in.C)
	w := crtDot(rel.a, zCRT[:])
	bf, ct := crtMul(&rel.b, &fCRT), crtMul(&cCRT, &rel.t)
	w = crtAdd(&w, &bf)
	w = crtSub(&w, &ct)
	c, digest := outerChallenge(rel.prefix(pp, com, rho), &w, rho, nil)
	if c != in.C {
		return false
	}
	a, target := innerRelation(&in.C, &in.F)
	return lanesVerify(pp, a, target, com, &in.Lanes, innerBase(digest, in))
}
