package core

import (
	"math/rand/v2"
	"testing"
)

// mulQ0Ref is the schoolbook product mulQ0 replaced, kept as its oracle.
func mulQ0Ref(a, b *[32]int32) (out [32]int32) {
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

func TestMulQ0MatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	fill := func(p *[32]int32, lo, hi int32) {
		for i := range p {
			p[i] = lo + rng.Int32N(hi-lo+1)
		}
	}
	ranges := [][2]int32{{0, Q0 - 1}, {-Q0, Q0}, {-2000, 2000}}
	for _, r := range ranges {
		for range 20000 {
			var a, b [32]int32
			fill(&a, r[0], r[1])
			fill(&b, r[0], r[1])
			if got, want := mulQ0(&a, &b), mulQ0Ref(&a, &b); got != want {
				t.Fatalf("range %v: mulQ0(%v, %v) = %v, want %v", r, a, b, got, want)
			}
		}
	}
	// Extremes: every coefficient at the largest centred magnitude.
	for _, x := range []int32{0, 1, 30, 31, Q0 - 1, -30, -31} {
		for _, y := range []int32{0, 1, 30, 31, Q0 - 1, -30, -31} {
			var a, b [32]int32
			for i := range a {
				a[i], b[i] = x, y
			}
			if got, want := mulQ0(&a, &b), mulQ0Ref(&a, &b); got != want {
				t.Fatalf("constant %d*%d: got %v, want %v", x, y, got, want)
			}
		}
	}
}

func BenchmarkMulQ0(b *testing.B) {
	rng := rand.New(rand.NewPCG(3, 4))
	var x, y [32]int32
	for i := range x {
		x[i], y[i] = rng.Int32N(Q0), rng.Int32N(Q0)
	}
	b.Run("packed", func(b *testing.B) {
		for b.Loop() {
			x = mulQ0(&x, &y)
		}
	})
	b.Run("reference", func(b *testing.B) {
		for b.Loop() {
			x = mulQ0Ref(&x, &y)
		}
	})
}
