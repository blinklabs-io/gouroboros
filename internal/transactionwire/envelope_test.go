// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package transactionwire

import (
	"bytes"
	"testing"
)

func TestDecodeAlonzoFamilyEnvelopeReferencesInput(t *testing.T) {
	t.Parallel()
	wire := []byte{0x83, 0xa0, 0xa0, 0xf6}
	envelope, err := DecodeAlonzoFamilyEnvelope(wire)
	if err != nil {
		t.Fatal(err)
	}

	wire[1] = 0x80
	if envelope.Body[0] != wire[1] {
		t.Fatal("transaction body was copied instead of referencing the input")
	}
}

func TestDecodeAlonzoFamilyEnvelopeArrayForms(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		wire   []byte
		want   int
		third  byte
		fourth []byte
	}{
		{"three", []byte{0x83, 0xa0, 0xa0, 0xf6}, 4, 0xf6, nil},
		{"four", []byte{0x84, 0xa0, 0xa0, 0xf5, 0xf6}, 5, 0xf5, []byte{0xf6}},
		{"wide_head", []byte{0x98, 0x03, 0xa0, 0xa0, 0xf6}, 5, 0xf6, nil},
		{"indefinite_three", []byte{0x9f, 0xa0, 0xa0, 0xf6, 0xff}, 5, 0xf6, nil},
		{"indefinite_four", []byte{0x9f, 0xa0, 0xa0, 0xf5, 0xf6, 0xff}, 6, 0xf5, []byte{0xf6}},
		{"trailing", []byte{0x83, 0xa0, 0xa0, 0xf6, 0xf5}, 4, 0xf6, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := DecodeAlonzoFamilyEnvelope(tc.wire)
			if err != nil {
				t.Fatal(err)
			}
			if got.WireSize != tc.want ||
				!bytes.Equal(got.Body, []byte{0xa0}) ||
				!bytes.Equal(got.WitnessSet, []byte{0xa0}) ||
				!bytes.Equal(got.third, []byte{tc.third}) ||
				!bytes.Equal(got.fourth, tc.fourth) {
				t.Fatalf("unexpected envelope: %#v", got)
			}
		})
	}
}

func TestDecodeAlonzoFamilyEnvelopeRejectsInvalidArrays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		wire []byte
	}{
		{"empty", nil},
		{"not_array", []byte{0xa0}},
		{"too_few", []byte{0x82, 0xa0, 0xa0}},
		{"too_many", []byte{0x85, 0xa0, 0xa0, 0xf5, 0xf6, 0xf6}},
		{"truncated_three", []byte{0x83, 0xa0, 0xa0}},
		{"truncated_four", []byte{0x84, 0xa0, 0xa0, 0xf5}},
		{"invalid_nested", []byte{0x83, 0xa0, 0xa0, 0x18}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := DecodeAlonzoFamilyEnvelope(tc.wire); err == nil {
				t.Fatal("expected decode error")
			}
		})
	}
}
