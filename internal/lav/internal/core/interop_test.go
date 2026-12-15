package core

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"
)

type kat map[string]string

func readKATs(t *testing.T) []kat {
	t.Helper()
	data, err := os.ReadFile("../../testdata/lav-kats.rsp")
	if err != nil {
		t.Fatal(err)
	}
	var cases []kat
	for _, record := range strings.Split(strings.TrimSpace(string(data)), "\n\n") {
		k := kat{}
		for _, line := range strings.Split(record, "\n") {
			name, value, ok := strings.Cut(line, "=")
			if !ok {
				t.Fatalf("invalid KAT line %q", line)
			}
			k[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
		cases = append(cases, k)
	}
	if len(cases) != 3 {
		t.Fatalf("expected three C KATs, got %d", len(cases))
	}
	return cases
}

func (k kat) seed(t *testing.T, name string) [32]byte {
	t.Helper()
	b, err := hex.DecodeString(k[name])
	if err != nil || len(b) != 32 {
		t.Fatalf("malformed %s", name)
	}
	return [32]byte(b)
}

func (k kat) residueBytes(t *testing.T, name string) []byte {
	t.Helper()
	var b []byte
	for _, s := range strings.Fields(k[name]) {
		x, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			t.Fatal(err)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(x))
	}
	return b
}

// Public keys and VRF outputs must match the C reference vectors, which is
// also what upstream lav-go reproduces: only the proof differs.
func TestCKeysAndOutputs(t *testing.T) {
	t.Parallel()
	for _, k := range readKATs(t) {
		t.Run(k["count"], func(t *testing.T) {
			t.Parallel()
			pp := NewPublicParams(k.seed(t, "param_seed"))
			sk := pp.NewProvingKey(k.seed(t, "key_seed"))
			if !bytes.Equal(sk.VerifyingKey().Bytes(), k.residueBytes(t, "pk.t")) {
				t.Fatal("public key differs from C")
			}
			msg, err := hex.DecodeString(k["msg"])
			if err != nil {
				t.Fatal(err)
			}
			value, proof := Prove(sk, msg, k.seed(t, "eval_seed"))
			if !bytes.Equal(value.Bytes(), k.residueBytes(t, "v")) {
				t.Fatal("output differs from C")
			}
			if !Verify(sk.VerifyingKey(), msg, value, proof) {
				t.Fatal("proof rejected")
			}
		})
	}
}

// Secret coefficients are absent from the public Go API. Check them against
// the original C key-generation vectors independently of public-key equality.
func TestCSecretKeys(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../testdata/lav-kats.rsp")
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range strings.Split(strings.TrimSpace(string(data)), "\n\n") {
		fields := map[string]string{}
		for _, line := range strings.Split(record, "\n") {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				t.Fatal("malformed C KAT")
			}
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		t.Run(fields["count"], func(t *testing.T) {
			t.Parallel()
			seed := func(name string) [32]byte {
				b, err := hex.DecodeString(fields[name])
				if err != nil || len(b) != 32 {
					t.Fatalf("malformed %s", name)
				}
				return [32]byte(b)
			}
			sk := NewPublicParams(seed("param_seed")).NewProvingKey(seed("key_seed"))
			want := strings.Fields(fields["sk.s"])
			if len(want) != len(sk.s)*len(sk.s[0]) {
				t.Fatal("wrong secret length")
			}
			for i := range sk.s {
				for j, x := range sk.s[i] {
					if strconv.FormatInt(x, 10) != want[i*len(sk.s[i])+j] {
						t.Fatalf("secret coefficient [%d][%d] differs from C", i, j)
					}
				}
			}
		})
	}
}
