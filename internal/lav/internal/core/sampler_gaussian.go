// Scalar implementation of the distributions in prg/gaussian_avx.c.
package core

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// CDT entries are 126-bit thresholds, each stored as two 63-bit limbs.
var gaussianCDT = [...][2]uint64{
	{2200310400551559144, 3327841033070651387},
	{7912151619254726620, 380075531178589176},
	{5167367257772081627, 11604843442081400},
	{5081592746475748971, 90134450315532},
	{6522074513864805092, 175786317361},
	{2579734681240182346, 85801740},
	{8175784047440310133, 10472},
	{2947787991558061753, 0},
	{22489665999543, 0},
}

// Binary64 coefficients of the reference polynomial for 2^x on [0, 1].
var exp2Coeffs = [...]float64{
	math.Float64frombits(0x3e833b70ffa2c5d4), math.Float64frombits(0x3eb4a480fda7e6e1),
	math.Float64frombits(0x3ef01b254493363f), math.Float64frombits(0x3f242e0e0aa273cc),
	math.Float64frombits(0x3f55d8a2334ed31b), math.Float64frombits(0x3f83b2aa56db0f1a),
	math.Float64frombits(0x3fac6b08e11fc57e), math.Float64frombits(0x3fcebfbdff556072),
	math.Float64frombits(0x3fe62e42fefa7fe6), 1,
}

func cdtSample(low, high uint64) uint64 {
	low &= math.MaxInt64
	high &= math.MaxInt64
	var x uint64
	for _, t := range gaussianCDT {
		_, borrow := bits.Sub64(low, t[0], 0)
		_, borrow = bits.Sub64(high, t[1], borrow)
		x += borrow
	}
	return x
}

const (
	mantissaMask = 1<<52 - 1
	drawMask     = 1<<53 - 1
	oneBits      = 1023 << 52
)

// gaussianAcceptBit uses the reference's 72-bit Bernoulli draw. All inputs x
// are products of at most 25- and 21-bit integers and are exact in binary64.
func gaussianAcceptBit(x, draw uint64, extra byte, negInvK2 float64) uint64 {
	v := float64(float64(x) * negInvK2)
	whole := math.Floor(v)
	fraction := v - whole
	sum := exp2Coeffs[0]
	for _, coef := range exp2Coeffs[1:] {
		sum = math.FMA(sum, fraction, coef)
	}
	res := (uint64(int64(whole)) << 52) + math.Float64bits(sum)
	mantissa := res&mantissaMask | 1<<52
	exponent := uint64(1) << ((res >> 52) + 20 - 1023)
	randomExp := draw>>53 | uint64(extra)<<11
	_, ltMantissa := bits.Sub64(draw&drawMask, mantissa, 0)
	_, ltExponent := bits.Sub64(randomExp, exponent, 0)
	diff := res ^ oneBits
	equalOne := 1 ^ ((diff | -diff) >> 63)
	return equalOne | (ltMantissa & ltExponent)
}

type gaussianDistribution struct {
	k                       uint64
	width, words, batchSize int
	limit                   uint64
	reduce                  func(uint64) uint64
}

// Reduce a 40-bit uniform draw modulo k. The reciprocal is floor(2^40/k),
// so the estimated quotient is at most one too small.
func gaussianMod40(x, k, reciprocal uint64) uint64 {
	r := x - ((x*reciprocal)>>40)*k
	d, borrow := bits.Sub64(r, k, 0)
	return d + (-borrow & k)
}

var (
	s1      = gaussianDistribution{7, 1, 34, 256, 252, func(x uint64) uint64 { return uint64(uint32(x) % 7) }}
	s2      = gaussianDistribution{308, 3, 17, 256, 16_777_068, func(x uint64) uint64 { return uint64(uint32(x) % 308) }}
	phiEta  = gaussianDistribution{258_812, 5, 15, 320, 1_099_511_537_224, func(x uint64) uint64 { return gaussianMod40(x, 258_812, (1<<40)/258_812) }}
	phiEtaM = gaussianDistribution{1_227_652, 5, 15, 320, 1_099_510_911_892, func(x uint64) uint64 { return gaussianMod40(x, 1_227_652, (1<<40)/1_227_652) }}
)

// uniform returns eight samples and their sign bits. If the reserved words
// run out, discard this batch as the Rust implementation does.
func (d *gaussianDistribution) uniform(tail []byte) (out [8]uint64, signs byte, ok bool) {
	signOffset := d.words * d.width
	signs = tail[signOffset]
	for offset, n := 0, 0; offset < signOffset; offset += d.width {
		var word [8]byte
		copy(word[:], tail[offset:offset+d.width])
		x := binary.LittleEndian.Uint64(word[:])
		if x < d.limit {
			out[n] = d.reduce(x)
			n++
			if n == len(out) {
				return out, signs, true
			}
		}
	}
	return out, signs, false
}

func gaussianSamples[T int16 | int64](out []T, ctx *prg, d *gaussianDistribution) {
	var batch [320]byte
	negInvK2 := -1.0 / float64(d.k*d.k)
	for written := 0; written < len(out); {
		ctx.fill(batch[:d.batchSize])
		uniform, signs, ok := d.uniform(batch[200:d.batchSize])
		if !ok {
			continue
		}
		// Each 100-byte half stores the low limbs, high limbs, 64-bit
		// Bernoulli words and finally the four extra Bernoulli bytes.
		for i, y := range uniform {
			half := batch[100*(i/4):]
			lane := i % 4
			low := binary.LittleEndian.Uint64(half[8*lane:])
			high := binary.LittleEndian.Uint64(half[32+8*lane:])
			draw := binary.LittleEndian.Uint64(half[64+8*lane:])
			x := cdtSample(low, high) * d.k
			z := x + y
			sign := uint64(signs>>i) & 1
			accepted := gaussianAcceptBit((z+x)*y, draw, half[96+lane], negInvK2)
			// Count zero once: reject the encoding with z = sign = 0.
			magnitudeOrSign := z | sign
			if accepted&((magnitudeOrSign|-magnitudeOrSign)>>63) != 0 {
				out[written] = T((z ^ -sign) + sign)
				written++
				if written == len(out) {
					return
				}
			}
		}
	}
}

func sampleS1(out []int16, ctx *prg)      { gaussianSamples(out, ctx, &s1) }
func sampleS2(out []int16, ctx *prg)      { gaussianSamples(out, ctx, &s2) }
func samplePhiEta(out []int64, ctx *prg)  { gaussianSamples(out, ctx, &phiEta) }
func samplePhiEtaM(out []int64, ctx *prg) { gaussianSamples(out, ctx, &phiEtaM) }

func rejBernoulli(x int64, draw uint64, k uint64) uint64 {
	// The reference rejection test rounds the products separately.
	// Explicit float64 conversions forbid contraction into an FMA in Go.
	const mu = float64(1+float64(1.0/288.0)) / float64(math.Ln2)
	invK2 := 1.0 / float64(k*k)
	v := float64(float64(x)*invK2) - mu
	whole := math.Floor(v)
	fraction := v - whole
	sum := exp2Coeffs[0]
	for _, coef := range exp2Coeffs[1:] {
		sum = float64(sum*fraction) + coef
	}
	res := (uint64(int64(whole)) << 52) + math.Float64bits(sum)
	mantissa := res&mantissaMask | 1<<52
	exponent := uint64(1) << (((res >> 52) + 12 - 1023) & 63)
	return ((res - oneBits) | (oneBits - res)) &
		(1<<63 ^ ((draw&drawMask)-mantissa)&((draw>>53)-exponent))
}

func gaussianRejection(x int64, ctx *prg, k uint64) uint64 {
	var block [64]byte
	ctx.fill(block[:])
	return rejBernoulli(x, binary.LittleEndian.Uint64(block[:]), k)
}

func rejPhiEta(x int64, ctx *prg) uint64  { return gaussianRejection(x, ctx, phiEta.k) }
func rejPhiEtaM(x int64, ctx *prg) uint64 { return gaussianRejection(x, ctx, phiEtaM.k) }
