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

package peras

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// CBOR major types used by the Peras certificate encoding.
const (
	cborMajorUint  = 0
	cborMajorBytes = 2
	cborMajorArray = 4
)

// ErrMalformedCertificate reports a Peras certificate whose CBOR does not
// match the V1 certificate encoding.
var ErrMalformedCertificate = errors.New("malformed Peras certificate")

// reader is a minimal strict CBOR reader for the Peras certificate. It
// accepts what the reference decoder accepts: definite-length items with
// any integer head width, and indefinite arrays only where the reference
// list codec requires them.
type reader struct {
	data []byte
	pos  int
}

func (r *reader) fail(format string, args ...any) error {
	return fmt.Errorf(
		"%w: "+format,
		append([]any{ErrMalformedCertificate}, args...)...,
	)
}

// head reads an item head and returns its major type, additional
// information and argument. Additional information 31 (indefinite or
// break) is returned with a zero argument for the caller to interpret.
func (r *reader) head() (major, info byte, arg uint64, err error) {
	if r.pos >= len(r.data) {
		return 0, 0, 0, r.fail("unexpected end of data")
	}
	b := r.data[r.pos]
	r.pos++
	major, info = b>>5, b&0x1f
	switch {
	case info < 24:
		return major, info, uint64(info), nil
	case info == 31:
		return major, info, 0, nil
	case info > 27:
		return 0, 0, 0, r.fail("reserved additional information %d", info)
	}
	size := 1 << (info - 24)
	if len(r.data)-r.pos < size {
		return 0, 0, 0, r.fail("unexpected end of data")
	}
	for i := 0; i < size; i++ {
		arg = arg<<8 | uint64(r.data[r.pos+i])
	}
	r.pos += size
	return major, info, arg, nil
}

// uint reads an unsigned integer that fits in bits bits.
func (r *reader) uint(bits uint) (uint64, error) {
	major, info, arg, err := r.head()
	if err != nil {
		return 0, err
	}
	if major != cborMajorUint || info == 31 {
		return 0, r.fail("expected unsigned integer")
	}
	if bits < 64 && arg>>bits != 0 {
		return 0, r.fail("integer %d exceeds %d bits", arg, bits)
	}
	return arg, nil
}

// arrayLen reads a definite-length array head and requires want elements.
func (r *reader) arrayLen(want uint64) error {
	major, info, arg, err := r.head()
	if err != nil {
		return err
	}
	if major != cborMajorArray || info == 31 {
		return r.fail("expected definite-length array")
	}
	if arg != want {
		return r.fail("array has %d elements, want %d", arg, want)
	}
	return nil
}

// arrayLenAny reads a definite-length array head and returns its length.
func (r *reader) arrayLenAny() (uint64, error) {
	major, info, arg, err := r.head()
	if err != nil {
		return 0, err
	}
	if major != cborMajorArray || info == 31 {
		return 0, r.fail("expected definite-length array")
	}
	return arg, nil
}

// bytesOf reads a definite-length byte string of exactly size bytes.
func (r *reader) bytesOf(size int) ([]byte, error) {
	b, err := r.byteString()
	if err != nil {
		return nil, err
	}
	if len(b) != size {
		return nil, r.fail("byte string has %d bytes, want %d", len(b), size)
	}
	return b, nil
}

// byteString reads a definite-length byte string.
func (r *reader) byteString() ([]byte, error) {
	major, info, arg, err := r.head()
	if err != nil {
		return nil, err
	}
	if major != cborMajorBytes || info == 31 {
		return nil, r.fail("expected definite-length byte string")
	}
	remaining := r.data[r.pos:]
	if arg > uint64(len(remaining)&math.MaxInt) {
		return nil, r.fail("byte string exceeds available data")
	}
	n := int(arg & math.MaxInt)
	r.pos += n
	return remaining[:n], nil
}

// indefiniteArrayStart requires an indefinite-length array head.
func (r *reader) indefiniteArrayStart() error {
	major, info, _, err := r.head()
	if err != nil {
		return err
	}
	if major != cborMajorArray || info != 31 {
		return r.fail("expected indefinite-length array")
	}
	return nil
}

// atBreak consumes a break stop code when one is next.
func (r *reader) atBreak() bool {
	if r.pos < len(r.data) && r.data[r.pos] == 0xff {
		r.pos++
		return true
	}
	return false
}

// done requires that all input has been consumed.
func (r *reader) done() error {
	if r.pos != len(r.data) {
		return r.fail("%d trailing bytes", len(r.data)-r.pos)
	}
	return nil
}

// appendHead appends a minimal-width item head.
func appendHead(dst []byte, major byte, arg uint64) []byte {
	m := major << 5
	switch {
	case arg < 24:
		return append(dst, m|byte(arg&0x1f))
	case arg <= math.MaxUint8:
		return append(dst, m|24, byte(arg&0xff))
	case arg <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(
			append(dst, m|25), uint16(arg&math.MaxUint16),
		)
	case arg <= math.MaxUint32:
		return binary.BigEndian.AppendUint32(
			append(dst, m|26), uint32(arg&math.MaxUint32),
		)
	default:
		return binary.BigEndian.AppendUint64(append(dst, m|27), arg)
	}
}

func appendBytes(dst, b []byte) []byte {
	dst = appendHead(dst, cborMajorBytes, uint64(len(b)))
	return append(dst, b...)
}
