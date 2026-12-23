package cbor_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
)

func BenchmarkRatUnmarshalCBOR(b *testing.B) {
	wire := []byte{0xd8, 0x1e, 0x82, 0x01, 0x02}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var rat cbor.Rat
		if err := rat.UnmarshalCBOR(wire); err != nil {
			b.Fatal(err)
		}
	}
}
