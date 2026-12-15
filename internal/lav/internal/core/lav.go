// Package core implements the C reference protocol and the RustCrypto extensions.
package core

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	secretRank       = 40
	publicRank       = 48
	roundBits        = 26
	rejectionBound   = 33_523_200
	SeedSize         = 32
	OutputSize       = 32 * 4
	VerifyingKeySize = publicRank * OutputSize
)

var (
	ErrEncoding = errors.New("lav: invalid key or output encoding")
	ErrKey      = errors.New("lav: uninitialized key or public parameters")
)

type expanded struct {
	lanes lanesParams
	a     [publicRank][secretRank]CRT
}

// PublicParams is a shareable handle to the expanded public matrices.
type PublicParams struct {
	seed [SeedSize]byte
	data *expanded
}

func NewPublicParams(seed [SeedSize]byte) *PublicParams {
	pp := &PublicParams{seed: seed, data: new(expanded)}
	rng := newPRG(seed, 0)
	lanesGenerate(&pp.data.lanes, rng)
	for i := range pp.data.a {
		sampleCRT(pp.data.a[i][:], rng)
	}
	return pp
}

type ProvingKey struct {
	*keyMaterial
}

type keyMaterial struct {
	s  [secretRank]Poly
	vk VerifyingKey
}

type VerifyingKey struct {
	pp PublicParams
	t  [publicRank]Poly
}

type Output struct{ v Poly }

type Proof struct{ raw *RoundProof }

func (pp *PublicParams) NewProvingKey(seed [SeedSize]byte) *ProvingKey {
	if pp == nil || pp.data == nil {
		return nil
	}
	sk := &ProvingKey{&keyMaterial{vk: VerifyingKey{pp: *pp}}}
	sampleTernary(sk.s[:], newPRG(seed, 0))
	var sNTT [secretRank]CRT
	for i := range sk.s {
		sNTT[i] = toCRT(&sk.s[i])
		pNTT(&sNTT[i].P)
	}
	for i := range pp.data.a {
		x := crtDotNTT(pp.data.a[i][:], sNTT[:])
		pINTT(&x.P)
		sk.vk.t[i] = crtRound(&x)
	}
	return sk
}

func (sk *ProvingKey) VerifyingKey() *VerifyingKey {
	if sk == nil || sk.keyMaterial == nil {
		return nil
	}
	// Return a distinct public handle; callers may reassign its contents.
	vk := sk.vk
	return &vk
}

func ReadSeed(r io.Reader) (seed [SeedSize]byte, err error) {
	if r == nil {
		return seed, errors.New("lav: nil randomness source")
	}
	_, err = io.ReadFull(r, seed[:])
	return seed, err
}

func (vk *VerifyingKey) transformed() (qt [publicRank]CRT) {
	for i := range vk.t {
		qt[i] = roundToCRT(&vk.t[i])
		pNTT(&qt[i].P)
	}
	return qt
}

func reconstruct(pp *expanded, pi *PlusProof, qt *[publicRank]CRT) (w [publicRank]Poly) {
	var z [secretRank]CRT
	for i := range pi.Z {
		z[i] = toCRT(&pi.Z[i])
		pNTT(&z[i].P)
	}
	c := toCRT(&pi.C)
	pNTT(&c.P)
	for i := range w {
		az := crtDotNTT(pp.a[i][:], z[:])
		ct := crtMulNTT(&c, &qt[i])
		x := crtSub(&az, &ct)
		pINTT(&x.P)
		w[i] = fromCRT(&x)
	}
	return w
}

func highBits(x int64) int64 { return (x + (1 << (roundBits - 1)) - 1) >> roundBits }

func writeHigh(dst []byte, p *Poly) {
	for i, x := range p {
		binary.LittleEndian.PutUint16(dst[2*i:], uint16(highBits(x)))
	}
}

func accepted(w *[publicRank]Poly) bool {
	var reject uint64
	for i := range w {
		for _, x := range w[i] {
			low := x - (highBits(x) << roundBits)
			reject |= uint64(rejectionBound-low) | uint64(low+rejectionBound)
		}
	}
	return reject>>63 == 0
}

func (pp *expanded) commitHigh(dst []byte, y []CRT) {
	var transformed [secretRank]CRT
	copy(transformed[:], y)
	for i := range transformed {
		pNTT(&transformed[i].P)
	}
	for i := range pp.a {
		x := crtDotNTT(pp.a[i][:], transformed[:])
		pINTT(&x.P)
		poly := fromCRT(&x)
		writeHigh(dst[i*64:], &poly)
	}
}

// Prove follows lav_eval. A new attempt consumes the next private stream bytes.
func Prove(sk *ProvingKey, msg []byte, seed [SeedSize]byte) (Output, *Proof) {
	vk := &sk.vk
	pp := vk.pp.data
	var b, s [secretRank]CRT
	gCRT(b[:], msg)
	for i := range sk.s {
		s[i] = toCRT(&sk.s[i])
	}
	x := crtDot(b[:], s[:])
	value := Output{crtRound(&x)}
	stmt := fsStatement(vk.pp.seed, vk.t[:], value.v, msg)
	rho := Rho{Statement: stmt, Callback: pp.commitHigh}
	seed = fsCoins(seed, stmt)
	rng := newPRG(seed, 0)
	qt := vk.transformed()
	raw := new(RoundProof)
	for {
		if !roundingProve(raw, &pp.lanes, b[:], &value.v, sk.s[:], rng, &rho) {
			continue
		}
		w := reconstruct(pp, &raw.Pi, &qt)
		if accepted(&w) {
			return value, Wrap(raw)
		}
	}
}

func ProveWithRand(r io.Reader, sk *ProvingKey, msg []byte) (Output, *Proof, error) {
	if sk == nil || sk.keyMaterial == nil {
		return Output{}, nil, ErrKey
	}
	seed, err := ReadSeed(r)
	if err != nil {
		return Output{}, nil, err
	}
	v, p := Prove(sk, msg, seed)
	return v, p, nil
}

func Verify(vk *VerifyingKey, msg []byte, value Output, p *Proof) bool {
	if vk == nil || vk.pp.data == nil || Raw(p) == nil {
		return false
	}
	var b [secretRank]CRT
	gCRT(b[:], msg)
	qt := vk.transformed()
	w := reconstruct(vk.pp.data, &p.raw.Pi, &qt)
	rho := Rho{Statement: fsStatement(vk.pp.seed, vk.t[:], value.v, msg), Callback: func(dst []byte, _ []CRT) {
		for i := range w {
			writeHigh(dst[i*64:], &w[i])
		}
	}}
	return roundingVerify(&vk.pp.data.lanes, b[:], &value.v, p.raw, &rho)
}

func Raw(p *Proof) *RoundProof {
	if p == nil {
		return nil
	}
	return p.raw
}

func Wrap(raw *RoundProof) *Proof {
	if raw == nil {
		return nil
	}
	return &Proof{raw}
}

func encodePoly(dst []byte, p *Poly) {
	for i, c := range p {
		binary.LittleEndian.PutUint32(dst[4*i:], uint32(c))
	}
}

func decodePoly(src []byte, p *Poly) bool {
	for i := range p {
		c := binary.LittleEndian.Uint32(src[4*i:])
		if c >= P {
			return false
		}
		p[i] = int64(c)
	}
	return true
}

func (vk *VerifyingKey) Bytes() []byte {
	if vk == nil || vk.pp.data == nil {
		return nil
	}
	buf := make([]byte, VerifyingKeySize)
	for i := range vk.t {
		encodePoly(buf[i*OutputSize:], &vk.t[i])
	}
	return buf
}

func (pp *PublicParams) ParseVerifyingKey(b []byte) (*VerifyingKey, error) {
	if pp == nil || pp.data == nil {
		return nil, ErrKey
	}
	if len(b) != VerifyingKeySize {
		return nil, ErrEncoding
	}
	vk := &VerifyingKey{pp: *pp}
	for i := range vk.t {
		if !decodePoly(b[i*OutputSize:], &vk.t[i]) {
			return nil, ErrEncoding
		}
	}
	return vk, nil
}

func (value Output) Bytes() []byte {
	buf := make([]byte, OutputSize)
	encodePoly(buf, &value.v)
	return buf
}

func ParseOutput(b []byte) (Output, error) {
	var out Output
	if len(b) != OutputSize || !decodePoly(b, &out.v) {
		return Output{}, ErrEncoding
	}
	return out, nil
}
