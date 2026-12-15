package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

func refSamplerPRG() *prg {
	var key [32]byte
	for i := range key {
		key[i] = byte(i)
	}
	return newPRG(key, 0x0123456789abcdef)
}

// Blocks from aes256ctr_squeezeblocks in the C reference.
func TestReferenceAES(t *testing.T) {
	t.Parallel()
	var stream [257 * 16]byte
	refSamplerPRG().fill(stream[:])
	for block, want := range map[int]string{
		0:   "99cb4b61876d0a5fb7f8969a516ada4d",
		255: "8fc000f9daec4327e4135ceabdca3615",
		256: "738aa7f4757e14e31a0b738303c89eb0",
	} {
		if got := hex.EncodeToString(stream[16*block : 16*block+16]); got != want {
			t.Errorf("block %d = %s, want %s", block, got, want)
		}
	}
}

// Computed with prg/gaussian_avx.c at 64574f85, compiled with
// -O3 -march=native -ffp-contract=off. Each call consumes the same stream.
func TestReferenceGaussianStream(t *testing.T) {
	t.Parallel()
	ctx := refSamplerPRG()
	h := sha256.New()
	var small [4096]int16
	for _, sample := range []func([]int16, *prg){sampleS1, sampleS2} {
		sample(small[:], ctx)
		if err := binary.Write(h, binary.LittleEndian, small[:]); err != nil {
			t.Fatal(err)
		}
	}
	var wide [4096]int64
	for _, sample := range []func([]int64, *prg){samplePhiEta, samplePhiEtaM} {
		sample(wide[:], ctx)
		if err := binary.Write(h, binary.LittleEndian, wide[:]); err != nil {
			t.Fatal(err)
		}
	}
	for x := int64(-1 << 36); x < 1<<40; x += 1 << 30 {
		for _, reject := range []func(int64, *prg) uint64{rejPhiEta, rejPhiEtaM} {
			if err := binary.Write(h, binary.LittleEndian, reject(x, ctx)); err != nil {
				t.Fatal(err)
			}
		}
	}
	const want = "2a7e99cd841d524437aca61384083de44863cf8e6e94e8470b6469ef5ac681a2"
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		t.Errorf("Gaussian stream digest = %s, want %s", got, want)
	}
}

// At these exact mantissas substituting fused for separately rounded
// arithmetic (or vice versa) changes the decision.
func TestBernoulliRounding(t *testing.T) {
	t.Parallel()
	// S1 with CDT sample 1 and uniform draw 5. Fusing the initial
	// scaling with subtraction of the floor moves this cutoff by one.
	if gaussianAcceptBit(95, 0x10b190beec1247, 0, -1.0/49) != 0 {
		t.Error("S1 exponent rounding")
	}
	const cutoff = 0x001ffff0ad3c1a4f
	k := s2.k
	if gaussianAcceptBit(1, cutoff-1, 0, -1.0/float64(k*k)) != 1 || gaussianAcceptBit(1, cutoff, 0, -1.0/float64(k*k)) != 0 {
		t.Error("Gaussian Bernoulli boundary")
	}
	const rejCutoff = 0x00177671debc7176
	if rejBernoulli(27, rejCutoff-1, phiEta.k)>>63 != 0 || rejBernoulli(27, rejCutoff, phiEta.k)>>63 != 1 {
		t.Error("rejection Bernoulli boundary")
	}
}
