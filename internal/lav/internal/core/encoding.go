// Canonical MSB-first Lav128FS v1 encoding. The parser walks fixed-size
// fields and stops unary runs at their bound.
package core

import (
	"bytes"
	"errors"
)

const fsMagic = "LaVF\x01"

var errProofEncoding = errors.New("lav: invalid proof encoding")

// EncodeProof accepts only core-generated or successfully decoded proofs.
func EncodeProof(proof *RoundProof) []byte {
	wire := bitWire{data: make([]byte, 0, 24000)}
	wire.data = append(wire.data, fsMagic...)
	wire.data = append(wire.data, proof.Pi.Lanes.Seed[:]...)
	wire.pos = 8 * len(wire.data)
	wire.proof(proof)
	return wire.data
}

// DecodeProof checks coefficient ranges, exact consumption and zero padding.
// It does not check the proof against a statement.
func DecodeProof(data []byte) (*RoundProof, error) {
	proof := new(RoundProof)
	if len(data) < len(fsMagic)+32 || !bytes.HasPrefix(data, []byte(fsMagic)) {
		return nil, errProofEncoding
	}
	copy(proof.Pi.Lanes.Seed[:], data[len(fsMagic):])
	data = data[len(fsMagic)+32:]
	wire := bitWire{data: data, reading: true}
	wire.proof(proof)
	if wire.bad || (wire.pos+7)/8 != len(data) || wire.bits(0, (-wire.pos)&7) != 0 {
		return nil, errProofEncoding
	}
	return proof, nil
}

type bitWire struct {
	data    []byte
	pos     int
	reading bool
	bad     bool
}

func (w *bitWire) bits(value uint32, width int) uint32 {
	if w.bad {
		return 0
	}
	var out uint32
	for i := width - 1; i >= 0; i-- {
		at := w.pos / 8
		shift := 7 - uint(w.pos%8)
		if w.reading {
			if at >= len(w.data) {
				w.bad = true
				return 0
			}
			out = out<<1 | uint32((w.data[at]>>shift)&1)
		} else {
			if w.pos%8 == 0 {
				w.data = append(w.data, 0)
			}
			w.data[at] |= byte((value>>uint(i))&1) << shift
		}
		w.pos++
	}
	return out
}

func (w *bitWire) truncated(value uint32, width int, short uint32) uint32 {
	if w.reading {
		prefix := w.bits(0, width)
		if prefix < short {
			return prefix
		}
		return 2*prefix + w.bits(0, 1) - short
	}
	if value < short {
		w.bits(value, width)
	} else {
		w.bits(value+short, width+1)
	}
	return 0
}

func (w *bitWire) rice(value uint32, k int, bound uint32) uint32 {
	x := w.bits(value, k)
	if w.reading {
		for !w.bad && x <= bound {
			if w.bits(0, 1) == 1 {
				return x
			}
			x += 1 << uint(k)
		}
		w.bad = true
		return 0
	}
	for i := value >> uint(k); i > 0; i-- {
		w.bits(0, 1)
	}
	w.bits(1, 1)
	return 0
}

type coefficientCode int

const (
	challengeCode coefficientCode = iota
	residueCode
	outerZCode
	outerFCode
	innerZCode
)

func (w *bitWire) coefficient(code coefficientCode, x int64) int64 {
	sign := uint32(uint64(x) >> 63)
	switch code {
	case challengeCode:
		mag := x
		if x < 0 {
			mag = -x
		}
		word := w.bits(sign<<4|uint32(mag-1)&15, 5)
		value := int64(word&15) + 1
		if word&16 != 0 {
			value = -value
		}
		return value
	case residueCode:
		return int64(w.truncated(uint32(x), 26, (1<<27)-QHat))
	default:
		var k int
		var bound uint32
		switch code {
		case outerZCode:
			k, bound = 17, phiEtaBound
		case outerFCode:
			k, bound = 19, phiEtaMBound
		case innerZCode:
			k, bound = 7, 32768
		default:
			panic("unknown coefficient code")
		}
		if x < 0 {
			x = -x
		}
		s := w.bits(sign, 1)
		mag := int64(w.rice(uint32(x), k, bound))
		if s == 1 {
			if mag == 0 {
				w.bad = true
			}
			return -mag
		}
		return mag
	}
}

// A shared field walk keeps the encoder and decoder in lockstep. Only the
// decoder writes to the proof, so encoding a shared proof is safe.
func wireCoefficients[T ~int16 | ~int64](w *bitWire, code coefficientCode, coeffs []T) {
	for i, x := range coeffs {
		if w.bad {
			return
		}
		value := w.coefficient(code, int64(x))
		if w.reading {
			if int64(T(value)) != value {
				w.bad = true
				return
			}
			coeffs[i] = T(value)
		}
	}
}

func (w *bitWire) hats(polys []Hat) {
	for i := range polys {
		wireCoefficients(w, residueCode, polys[i][:])
	}
}

func (w *bitWire) proof(p *RoundProof) {
	wireCoefficients(w, challengeCode, p.Pi.C[:])
	for i := range p.Pi.Z {
		wireCoefficients(w, outerZCode, p.Pi.Z[i][:])
	}
	wireCoefficients(w, outerFCode, p.Pi.F[:])
	w.hats(p.T.T0[:])
	w.hats(p.T.T[:])
	inner := &p.Pi.Lanes
	w.hats(inner.TN[:])
	wireCoefficients(w, residueCode, inner.H[:])
	for i := range inner.Z {
		wireCoefficients(w, innerZCode, inner.Z[i][:])
	}
}
