// The reference PRG starts each AES-256-CTR stream at counter zero and uses
// 64-byte squeeze blocks (four AES blocks). See prg/aes256ctr.c.
package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha3"
	"encoding/binary"
)

type prg struct {
	stream cipher.Stream
}

func newPRG(seed [32]byte, nonce uint64) *prg {
	block, err := aes.NewCipher(seed[:])
	if err != nil {
		panic(err) // A 32-byte AES-256 key always has a valid length.
	}
	var iv [aes.BlockSize]byte
	binary.LittleEndian.PutUint64(iv[:8], nonce)
	return &prg{stream: cipher.NewCTR(block, iv[:])}
}

func (r *prg) fill(out []byte) {
	clear(out)
	r.stream.XORKeyStream(out, out)
}

// draw starts a new squeeze block whenever a draw would cross its boundary.
// The reference discards any remaining bytes at the end of each sampler call.
func (r *prg) draw() func(int) uint64 {
	var block [64]byte
	pos := len(block)
	return func(width int) uint64 {
		if pos+width > len(block) {
			r.fill(block[:])
			pos = 0
		}
		var word [8]byte
		copy(word[:], block[pos:pos+width])
		pos += width
		return binary.LittleEndian.Uint64(word[:])
	}
}

func drawBelow(draw func(int) uint64, width int, limit uint64) uint64 {
	for {
		x := draw(width)
		if x < limit {
			return x
		}
	}
}

func sampleCRTWith(out []CRT, draw func(int) uint64) {
	for i := range out {
		for j := range out[i].Q0 {
			out[i].Q0[j] = int32(drawBelow(draw, 1, 244) % Q0)
			out[i].P[j] = int64(drawBelow(draw, 5, 1_097_498_362_337) % P)
		}
	}
}

func sampleCRT(out []CRT, ctx *prg) {
	sampleCRTWith(out, ctx.draw())
}

func gCRT(out []CRT, msg []byte) {
	xof := sha3.NewSHAKE256()
	xof.Write(msg)
	sampleCRTWith(out, func(width int) uint64 {
		var word [8]byte
		xof.Read(word[:width])
		return binary.LittleEndian.Uint64(word[:])
	})
}

func sampleTernary(out []Poly, ctx *prg) {
	draw := ctx.draw()
	for i := range out {
		for j := range out[i] {
			out[i][j] = int64(uint32(drawBelow(draw, 1, 255))%3) - 1
		}
	}
}

func sampleHatWith(out []int64, draw func(int) uint64) {
	const limit = (1 << 32) / QHat * QHat
	for i := range out {
		out[i] = int64(uint32(drawBelow(draw, 4, limit)) % QHat)
	}
}

func sampleHat(out []int64, ctx *prg) {
	sampleHatWith(out, ctx.draw())
}

func sampleHatPolys(out []Hat, ctx *prg) {
	draw := ctx.draw()
	for i := range out {
		sampleHatWith(out[i][:], draw)
	}
}

// sampleChallenge samples eleven signed positions in each of four columns
// with the reference's partial Fisher–Yates shuffle.
func sampleChallenge(out *Short, ctx *prg) {
	clear(out[:])
	draw := ctx.draw()
	signs := draw(6)
	for i := range 4 {
		for j := 21; j < 32; j++ {
			x := int(draw(1) & 31)
			for x > j {
				x = int(draw(1) & 31)
			}
			out[4*j+i] = out[4*x+i]
			out[4*x+i] = 1 - 2*int16(signs&1)
			signs >>= 1
		}
	}
}
