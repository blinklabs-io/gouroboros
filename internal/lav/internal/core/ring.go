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

func mulQ0(a, b *[32]int32) (out [32]int32) {
	var coeff [64]int32
	for i, x := range a {
		for j, y := range b {
			coeff[i+j] += x * y
		}
	}
	for i := range out {
		out[i] = int32(reduceSigned(int64(coeff[i]-coeff[i+32]), Q0, ^uint64(0)/Q0))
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
