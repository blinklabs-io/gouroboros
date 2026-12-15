package core

import (
	"bytes"
	"testing"
)

func TestInvalidFieldEncodings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		code coefficientCode
		emit func(*bitWire)
	}{
		{"negative zero", innerZCode, func(w *bitWire) { w.bits(1, 1); w.rice(0, 7, 32768) }},
		{"positive int16 overflow", innerZCode, func(w *bitWire) { w.bits(0, 1); w.rice(32768, 7, 32768) }},
		{"out of range rice code", innerZCode, func(w *bitWire) { w.bits(1, 1); w.rice(32769, 7, 32768) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var writer bitWire
			tc.emit(&writer)
			reader := bitWire{data: writer.data, reading: true}
			var target [1]int16
			wireCoefficients(&reader, tc.code, target[:])
			if !reader.bad {
				t.Fatal("accepted invalid coefficient")
			}
		})
	}
}

// DecodeProof must consume its input exactly: a truncated, extended or
// wrongly framed encoding, or nonzero padding, is rejected, and the accepted
// encoding is canonical.
func TestProofEncoding(t *testing.T) {
	t.Parallel()
	enc := testProof(t).wire
	proof, err := DecodeProof(enc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(EncodeProof(proof), enc) {
		t.Fatal("re-encoded bytes differ")
	}
	for name, malformed := range map[string][]byte{
		"empty":     nil,
		"one byte":  enc[:1],
		"truncated": enc[:len(enc)-1],
		"extended":  append(bytes.Clone(enc), 0),
		"bad magic": append([]byte{'X'}, enc[1:]...),
	} {
		if _, err := DecodeProof(malformed); err == nil {
			t.Fatalf("accepted %s proof", name)
		}
	}
	// The final byte holds the padding bits whenever the bit length is not
	// a multiple of eight; setting every low bit must be caught either as
	// padding or as a changed field, never accepted as the same proof.
	bad := bytes.Clone(enc)
	bad[len(bad)-1] |= 0x7f
	if p, err := DecodeProof(bad); err == nil && bytes.Equal(EncodeProof(p), enc) {
		t.Fatal("accepted nonzero padding")
	}
}

// Every accepted input has exactly one canonical encoding for its decoded
// fields. Mutations of a real proof reach its variable-length tail.
func FuzzProofDecoding(f *testing.F) {
	f.Add(testProof(f).wire)
	f.Add([]byte(fsMagic))
	f.Fuzz(func(t *testing.T, data []byte) {
		proof, err := DecodeProof(data)
		if err == nil && !bytes.Equal(EncodeProof(proof), data) {
			t.Fatal("accepted noncanonical encoding")
		}
	})
}
