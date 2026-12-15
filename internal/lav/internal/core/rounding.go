package core

type RoundProof struct {
	T  Commitment
	Pi PlusProof
}

// The gadget for the low rounding digit uses weights 1, 3, 9, and 17.
// Where two decompositions are possible the C implementation fixes the one
// below. A full scan keeps the secret remainder out of table addresses.
var q0Digits = [61][4]int8{
	{-1, -1, -1, -1}, {0, -1, -1, -1}, {1, -1, -1, -1}, {-1, 0, -1, -1}, {0, 0, -1, -1}, {1, 0, -1, -1}, {-1, 1, -1, -1}, {0, 1, -1, -1}, {1, 1, -1, -1},
	{-1, -1, 0, -1}, {0, -1, 0, -1}, {1, -1, 0, -1}, {-1, 0, 0, -1}, {0, 0, 0, -1}, {1, 0, 0, -1}, {-1, 1, 0, -1}, {0, 1, 0, -1},
	{-1, -1, -1, 0}, {0, -1, -1, 0}, {1, -1, -1, 0}, {-1, 0, -1, 0}, {0, 0, -1, 0}, {1, 0, -1, 0}, {-1, 1, -1, 0}, {0, 1, -1, 0}, {1, 1, -1, 0},
	{-1, -1, 0, 0}, {0, -1, 0, 0}, {1, -1, 0, 0}, {-1, 0, 0, 0}, {0, 0, 0, 0}, {1, 0, 0, 0}, {-1, 1, 0, 0}, {0, 1, 0, 0}, {1, 1, 0, 0},
	{-1, -1, 1, 0}, {0, -1, 1, 0}, {1, -1, 1, 0}, {-1, 0, 1, 0}, {0, 0, 1, 0}, {1, 0, 1, 0}, {-1, 1, 1, 0}, {0, 1, 1, 0}, {1, 1, 1, 0},
	{0, -1, 0, 1}, {1, -1, 0, 1}, {-1, 0, 0, 1}, {0, 0, 0, 1}, {1, 0, 0, 1}, {-1, 1, 0, 1}, {0, 1, 0, 1}, {1, 1, 0, 1},
	{-1, -1, 1, 1}, {0, -1, 1, 1}, {1, -1, 1, 1}, {-1, 0, 1, 1}, {0, 0, 1, 1}, {1, 0, 1, 1}, {-1, 1, 1, 1}, {0, 1, 1, 1}, {1, 1, 1, 1},
}

func decomposeQ0(x int64) (out [4]int64) {
	for i, digits := range q0Digits {
		diff := int64(i) ^ x
		mask := ^((diff | -diff) >> 63)
		for j, d := range digits {
			out[j] |= int64(d) & mask
		}
	}
	return
}

var roundingG1, roundingG2 = func() ([32][32]int64, [32][128]int64) {
	var g1 [32][32]int64
	var g2 [32][128]int64
	gadget := [...]int64{1, 3, 9, 17}
	for i := range g1 {
		g1[i][i] = 1
		copy(g2[i][4*i:], gadget[:])
	}
	return g1, g2
}()

func roundingRelation(b []CRT, v *Poly) plusRelation {
	// The P component is -1 in the reference's Plantard representation.
	var negOne CRT
	negOne.Q0[0], negOne.P[0] = 60, 773_725_730
	return plusRelation{a: b, b: negOne, t: roundToCRT(v)}
}

func roundingProve(out *RoundProof, pp *lanesParams, b []CRT, v *Poly, s []Poly, rng *prg, rho *Rho) bool {
	rel := roundingRelation(b, v)
	var sCRT [secretRank]CRT
	for i := range s {
		sCRT[i] = toCRT(&s[i])
	}
	eCRT := crtDot(b, sCRT[:])
	eCRT = crtSub(&eCRT, &rel.t)
	e := fromCRT(&eCRT)

	var witness [192]int64
	var u Poly
	samplePhiEtaM(u[:], rng)
	copy(witness[:32], u[:])
	for i, x := range e {
		digits := decomposeQ0(x)
		copy(witness[64+4*i:], digits[:])
		e[i] = x - Q0/2
	}
	copy(witness[32:64], e[:])

	var sec lanesSecret
	lanesCommit(&out.T, &sec, pp, &witness, rng)
	return plusProve(&out.Pi, &rel, pp, &out.T, &sec, s, &e, &u, &witness, rng, rho)
}

func roundingVerify(pp *lanesParams, b []CRT, v *Poly, in *RoundProof, rho *Rho) bool {
	rel := roundingRelation(b, v)
	return plusVerify(&in.Pi, &rel, pp, &in.T, rho)
}
