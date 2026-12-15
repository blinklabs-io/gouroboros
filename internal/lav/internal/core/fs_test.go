package core

import (
	"bytes"
	"testing"
)

func TestHonestProofVerifies(t *testing.T) {
	t.Parallel()
	f := testProof(t)
	if !f.verify(f.wire) {
		t.Fatal("honest proof rejected")
	}
}

func TestVerifyRejectsWrongStatement(t *testing.T) {
	t.Parallel()
	f := testProof(t)
	vk := f.sk.VerifyingKey()

	badValue := f.value.Bytes()
	badValue[0] ^= 1
	other, err := ParseOutput(badValue)
	if err != nil {
		t.Fatal(err)
	}
	otherKey := f.pp.NewProvingKey([SeedSize]byte{9}).VerifyingKey()
	otherParams := NewPublicParams([SeedSize]byte{7})
	otherParamsKey, err := otherParams.ParseVerifyingKey(vk.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		vk    *VerifyingKey
		msg   []byte
		value Output
	}{
		{"wrong message", vk, append(bytes.Clone(f.msg), 0), f.value},
		{"wrong key", otherKey, f.msg, f.value},
		{"wrong output", vk, f.msg, other},
		{"wrong public params", otherParamsKey, f.msg, f.value},
	} {
		if f.verifyFor(tc.vk, tc.msg, tc.value, f.wire) {
			t.Errorf("%s accepted", tc.name)
		}
	}
}

// The output is a function of key and message alone; the proof depends on the
// prover's coins as well.
func TestOutputDeterministicProofRandomised(t *testing.T) {
	t.Parallel()
	f := testProof(t)
	value, proof := Prove(f.sk, f.msg, [SeedSize]byte{4})
	if value != f.value {
		t.Fatal("output changed with proof coins")
	}
	wire := EncodeProof(Raw(proof))
	if bytes.Equal(wire, f.wire) {
		t.Fatal("proofs repeat across different coins")
	}
	if !f.verify(wire) {
		t.Fatal("second honest proof rejected")
	}
	again, same := Prove(f.sk, f.msg, testCoins)
	if again != f.value || !bytes.Equal(EncodeProof(Raw(same)), f.wire) {
		t.Fatal("proving is not a function of its coins")
	}
}

// Every field the verifier reads is bound: changing any one of them breaks
// verification.
func TestMutatedFieldsRejected(t *testing.T) {
	t.Parallel()
	f := testProof(t)
	for name, mutate := range map[string]func(p *RoundProof){
		"outer c":         func(p *RoundProof) { p.Pi.C[0] = -p.Pi.C[0] },
		"outer z":         func(p *RoundProof) { p.Pi.Z[0][0]++ },
		"outer f":         func(p *RoundProof) { p.Pi.F[0]++ },
		"t0":              func(p *RoundProof) { p.T.T0[0][0] = (p.T.T0[0][0] + 1) % QHat },
		"t":               func(p *RoundProof) { p.T.T[0][0] = (p.T.T[0][0] + 1) % QHat },
		"tn0":             func(p *RoundProof) { p.Pi.Lanes.TN[0][0] = (p.Pi.Lanes.TN[0][0] + 1) % QHat },
		"tn1":             func(p *RoundProof) { p.Pi.Lanes.TN[1][0] = (p.Pi.Lanes.TN[1][0] + 1) % QHat },
		"tn2":             func(p *RoundProof) { p.Pi.Lanes.TN[2][0] = (p.Pi.Lanes.TN[2][0] + 1) % QHat },
		"h":               func(p *RoundProof) { p.Pi.Lanes.H[1] = (p.Pi.Lanes.H[1] + 1) % QHat },
		"inner z":         func(p *RoundProof) { p.Pi.Lanes.Z[0][0]++ },
		"inner z tail":    func(p *RoundProof) { p.Pi.Lanes.Z[21][127]++ },
		"transcript seed": func(p *RoundProof) { p.Pi.Lanes.Seed[0] ^= 1 },
	} {
		raw, err := DecodeProof(f.wire)
		if err != nil {
			t.Fatal(err)
		}
		mutate(raw)
		if f.verify(EncodeProof(raw)) {
			t.Errorf("mutated %s accepted", name)
		}
	}
}

// Flipping a single bit anywhere in the encoding is either a decode error or
// a verification failure.
func TestBitFlipsRejected(t *testing.T) {
	t.Parallel()
	f := testProof(t)
	for i := 0; i < len(f.wire); i += 53 {
		for _, bit := range []uint{0, 7} {
			flipped := bytes.Clone(f.wire)
			flipped[i] ^= 1 << bit
			if f.verify(flipped) {
				t.Fatalf("bit %d of byte %d accepted", bit, i)
			}
		}
	}
	last := len(f.wire) - 1
	for bit := uint(0); bit < 8; bit++ {
		flipped := bytes.Clone(f.wire)
		flipped[last] ^= 1 << bit
		if f.verify(flipped) {
			t.Fatalf("bit %d of final byte accepted", bit)
		}
	}
}
