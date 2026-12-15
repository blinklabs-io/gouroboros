package lav_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/blinklabs-io/gouroboros/internal/lav"
)

func TestProveVerifyParse(t *testing.T) {
	t.Parallel()
	pp := lav.NewPublicParams([lav.SeedSize]byte{1})
	sk := pp.NewProvingKey([lav.SeedSize]byte{2})
	vk, err := pp.ParseVerifyingKey(sk.VerifyingKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("api round trip")
	value, proof, err := sk.ProveWithRand(bytes.NewReader(make([]byte, 32)), msg)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := lav.ParseProof(proof.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !vk.Verify(msg, value, parsed) {
		t.Fatal("honest proof rejected")
	}
	if vk.Verify([]byte("other"), value, parsed) {
		t.Fatal("proof accepted for another message")
	}
	if vk.Verify(msg, value, nil) || vk.Verify(msg, value, &lav.Proof{}) {
		t.Fatal("empty proof accepted")
	}
	if _, err := lav.ParseProof(proof.Bytes()[1:]); !errors.Is(err, lav.ErrInvalidEncoding) {
		t.Fatal("accepted malformed proof", err)
	}
}

func TestShortEntropy(t *testing.T) {
	t.Parallel()
	sk := lav.NewPublicParams([lav.SeedSize]byte{}).NewProvingKey([lav.SeedSize]byte{})
	if _, _, err := sk.ProveWithRand(bytes.NewReader(make([]byte, 31)), nil); err == nil {
		t.Fatal("accepted short proof coins")
	}
}
