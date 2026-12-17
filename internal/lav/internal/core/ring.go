// The reference transcript hashes CRT and transformed coefficients. Their
// ordering and the Plantard scaling are part of the interoperability contract.
package core

import "math/bits"

const (
	Q0   = 61
	P    = 2_281_701_377
	QHat = 67_112_897
)

// Poly and CRT represent the outer ring Z/(61*p)[X]/(X^32+1). The P
// component of a CRT is Plantard-scaled; only that component supports an NTT.
type Poly [32]int64
type CRT struct {
	Q0 [32]int32
	P  [32]int64
}

// Hat is an element of the LANES ring Z/qhat[X]/(X^128+1).
// Its transformed form is a product of 32 quartic factors.
type Hat [128]int64
type Short [128]int16

// mulConst multiplies by a precomputed Plantard constant. The wrap in
// the first multiplication (modulo 2^64) is intentional.
func mulConst(a int64, b uint64, q uint64) int64 {
	x := uint64(a) * b
	return int64((((x >> 32) + 1) * q) >> 32)
}

func pProduct(a, b int64) int64 {
	return mulConst(a, uint64(b)*5206161166958592001, P)
}

func hatProduct(a, b int64) int64 {
	return mulConst(a, uint64(b)*4458602998682878017, QHat)
}

func hatConvert(a int64) int64 { return mulConst(a, 5855145954016288630, QHat) }

// reduceSigned computes a canonical residue using a precomputed reciprocal.
// This avoids the value-dependent software division used by the Go compiler
// for 64-bit remainders on some 32-bit platforms. For the positive odd moduli
// used here, floor((2^64-1)/q) equals floor(2^64/q), so the approximate
// quotient differs from the exact one by at most one.
func reduceSigned(a int64, q int64, reciprocal uint64) int64 {
	sign := a >> 63
	magnitude := uint64((a ^ sign) - sign)
	quotient, _ := bits.Mul64(magnitude, reciprocal)
	r := int64(magnitude - quotient*uint64(q))
	r = correct(r-q, q)
	return correct((r^sign)-sign, q)
}

func hatReduceCoeff(a int64) int64 {
	return reduceSigned(a, QHat, ^uint64(0)/QHat)
}

// correct adds the modulus if r is negative. Its callers supply r in [-q,q).
func correct(r, q int64) int64 { return r + ((r >> 63) & q) }

// The C implementation encodes the normalization/conversion in the twiddle
// constants for the first forward and last inverse butterflies.
func forwardNTT(a []int64, roots *[32]uint64, q int64, firstScale uint64) {
	for groups := 1; groups < 32; groups *= 2 {
		half := len(a) / (2 * groups)
		for i := 0; i < groups; i++ {
			start := 2 * i * half
			twiddle := roots[groups+i]
			for j := start; j < start+half; j++ {
				x := a[j]
				if groups == 1 && firstScale != 0 {
					x = mulConst(x, firstScale, uint64(q))
				}
				y := mulConst(a[j+half], twiddle, uint64(q))
				a[j], a[j+half] = correct(x+y-q, q), correct(x-y, q)
			}
		}
	}
}

func inverseNTT(a []int64, roots *[32]uint64, q int64, lastScale uint64) {
	for groups := 16; groups >= 1; groups /= 2 {
		half := len(a) / (2 * groups)
		for i := 0; i < groups; i++ {
			start := 2 * i * half
			twiddle := roots[groups+i]
			for j := start; j < start+half; j++ {
				x, y := a[j], a[j+half]
				sum := correct(x+y-q, q)
				if groups == 1 {
					sum = mulConst(sum, lastScale, uint64(q))
				}
				a[j], a[j+half] = sum, mulConst(correct(x-y, q), twiddle, uint64(q))
			}
		}
	}
}

func pNTT(a *[32]int64)  { forwardNTT(a[:], &pRoots, P, 0) }
func pINTT(a *[32]int64) { inverseNTT(a[:], &pInvRoots, P, 17870283321658773263) }
func hatNTT(a *Hat)      { forwardNTT(a[:], &hatRoots, QHat, 5855145954016288630) }
func hatINTT(a *Hat)     { inverseNTT(a[:], &hatInvRoots, QHat, 1292252848315686915) }

func toCRT(a *Poly) (out CRT) {
	for i, x := range a {
		out.Q0[i] = int32(reduceSigned(x, Q0, ^uint64(0)/Q0))
		// Convert the canonical residue to the reference's -2^64 scale.
		out.P[i] = mulConst(reduceSigned(x, P, ^uint64(0)/P), 12191446746712278813, P)
	}
	return out
}

func roundToCRT(a *Poly) (out CRT) {
	for i, x := range a {
		out.P[i] = mulConst(reduceSigned(x*Q0, P, ^uint64(0)/P), 12191446746712278813, P)
	}
	return out
}

// crtRound recovers floor(x / 61), with x the canonical CRT lift.
func crtRound(a *CRT) (out Poly) {
	for i, xp := range a.P {
		x0 := int64(a.Q0[i])
		// Multiply the residue difference by 61^{-1} modulo P.
		delta := pProduct(xp, 1) - x0 + P
		out[i] = mulConst(mulConst(delta, 9157516120954838369, P), 12191446746712278813, P)
	}
	return out
}

func fromCRT(a *CRT) Poly {
	out := crtRound(a)
	for i := range out {
		out[i] = out[i]*Q0 + int64(a.Q0[i])
	}
	return out
}

func crtAdd(a, b *CRT) (out CRT) {
	for i := range out.P {
		out.P[i] = correct(a.P[i]+b.P[i]-P, P)
		out.Q0[i] = int32(correct(int64(a.Q0[i]+b.Q0[i])-Q0, Q0))
	}
	return out
}

func crtSub(a, b *CRT) (out CRT) {
	for i := range out.P {
		out.P[i] = correct(a.P[i]-b.P[i], P)
		out.Q0[i] = int32(correct(int64(a.Q0[i]-b.Q0[i]), Q0))
	}
	return out
}

// centerQ0 maps a coefficient to its residue modulo Q0 in [-30, 30].
func centerQ0(x int32) int64 {
	r := reduceSigned(int64(x), Q0, ^uint64(0)/Q0)
	if r > Q0/2 {
		r -= Q0
	}
	return r
}

// mulQ0 multiplies in Z/61[X]/(X^32+1). It packs four centred coefficients
// of b into each 64-bit word, 16 bits apiece, so one multiply by a
// coefficient of a performs four multiply-adds. Every product coefficient is
// a sum of at most 32 terms of magnitude at most 30*30, so |c| <= 28800 fits
// a signed 16-bit lane and the lanes unpack exactly despite carries between
// them.
func mulQ0(a, b *[32]int32) (out [32]int32) {
	var ca [32]int64
	// cb holds b at offset 3, with zeros on both sides, so every shifted
	// packing reads in bounds without a branch.
	var cb [40]int64
	canonical := true
	for i := range a {
		x, y := a[i], b[i]
		if uint32(x) >= Q0 || uint32(y) >= Q0 {
			canonical = false
			break
		}
		ca[i] = int64(x) - Q0*int64((Q0/2-x)>>31&1)
		cb[i+3] = int64(y) - Q0*int64((Q0/2-y)>>31&1)
	}
	if !canonical {
		for i := range a {
			ca[i] = centerQ0(a[i])
			cb[i+3] = centerQ0(b[i])
		}
	}
	// packed[s][g] holds b[4g-s .. 4g-s+3], so coefficient i = 4m+s of a
	// adds a[i]*packed[s][g] to output group m+g.
	var packed [4][9]int64
	for s := range 4 {
		for g := range 9 {
			k := 4*g - s + 3
			packed[s][g] = cb[k] + cb[k+1]<<16 + cb[k+2]<<32 + cb[k+3]<<48
		}
	}
	// Output group G (coefficients 4G..4G+3) collects a[4m+s]*packed[s][G-m]
	// over m; summing it in a register avoids a read-modify-write per term.
	var acc [16]int64
	for G := range 16 {
		var sum int64
		for m := max(0, G-8); m <= min(7, G); m++ {
			g, base := G-m, 4*m
			sum += ca[base]*packed[0][g] + ca[base+1]*packed[1][g] +
				ca[base+2]*packed[2][g] + ca[base+3]*packed[3][g]
		}
		acc[G] = sum
	}
	// X^32 = -1: fold the upper half onto the lower one while still packed.
	// Coefficient k and k+32 together collect exactly 32 terms, so the
	// difference still fits a signed 16-bit lane.
	for G := range 8 {
		w := acc[G] - acc[G+8]
		for l := range 4 {
			lane := int64(int16(w))
			out[4*G+l] = int32(reduceSigned(lane, Q0, ^uint64(0)/Q0))
			w = (w - lane) >> 16
		}
	}
	return out
}

func crtMul(a, b *CRT) (out CRT) {
	out.Q0 = mulQ0(&a.Q0, &b.Q0)
	var coeff [64]int64
	for i, x := range a.P {
		for j, y := range b.P {
			coeff[i+j] += pProduct(x, y)
		}
	}
	for i := range out.P {
		out.P[i] = reduceSigned(coeff[i]-coeff[i+32], P, ^uint64(0)/P)
	}
	return out
}

func crtMulNTT(a, b *CRT) (out CRT) {
	out.Q0 = mulQ0(&a.Q0, &b.Q0)
	for i := range out.P {
		out.P[i] = pProduct(a.P[i], b.P[i])
	}
	return out
}

func crtDot(a, b []CRT) (out CRT) {
	if len(a) != len(b) {
		panic("lav: inconsistent CRT dimensions")
	}
	for i := range a {
		term := crtMul(&a[i], &b[i])
		out = crtAdd(&out, &term)
	}
	return out
}

func crtDotNTT(a, b []CRT) (out CRT) {
	if len(a) != len(b) {
		panic("lav: inconsistent CRT dimensions")
	}
	for i := range a {
		term := crtMulNTT(&a[i], &b[i])
		out = crtAdd(&out, &term)
	}
	return out
}

func polyMul(a, b *Poly) (out Poly) {
	var coeff [64]int64
	for i, x := range a {
		for j, y := range b {
			coeff[i+j] += x * y
		}
	}
	for i := range out {
		out[i] = coeff[i] - coeff[i+32]
	}
	return out
}

func polyAdd(a, b *Poly) (out Poly) {
	for i := range out {
		out[i] = a[i] + b[i]
	}
	return out
}
