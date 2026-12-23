package cbor_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
)

var decodedRawMapView map[uint64]cbor.RawMessage

func BenchmarkDecodeRawMapViewUint64(b *testing.B) {
	data := []byte{0xa3, 0x00, 0x80, 0x01, 0x80, 0x02, 0x00}
	b.ReportAllocs()
	for b.Loop() {
		var err error
		decodedRawMapView, _, err = cbor.DecodeRawMapView[uint64](data)
		if err != nil {
			b.Fatal(err)
		}
	}
}
