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

package localstatequery

import (
	"fmt"
	"math"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/protocol/internal/cborpreflight"
)

// growingArray decodes a CBOR array (optionally tagged, such as a tag-258 set)
// one entry at a time. Decoding straight into a []T sizes the slice from the
// peer-declared count, so an array of one-byte entries would reserve a whole T
// per byte before the first entry fails to decode. Here the slice grows only
// with entries that decode.
type growingArray[T any] []T

func isNullOrUndefined(data []byte) bool {
	d := cbor.SkipTags(data)
	return len(d) == 1 && (d[0] == 0xf6 || d[0] == 0xf7)
}

func (a *growingArray[T]) UnmarshalCBOR(data []byte) error {
	// A null or undefined, tagged or not, decodes to a nil slice, as it does
	// for a plain []T.
	if isNullOrUndefined(data) {
		*a = nil
		return nil
	}
	items := make([]T, 0)
	err := cborpreflight.VisitArray(
		data,
		math.MaxInt,
		"array",
		func(idx int, raw []byte) error {
			// A null entry is not a value of T. Decoding it would append a
			// zero-valued T for every one-byte entry.
			if isNullOrUndefined(raw) {
				return fmt.Errorf("array item %d is null or undefined", idx)
			}
			var item T
			if _, err := cbor.Decode(raw, &item); err != nil {
				return fmt.Errorf("decode array item %d: %w", idx, err)
			}
			items = append(items, item)
			return nil
		},
	)
	if err != nil {
		return fmt.Errorf(
			"growingArray.UnmarshalCBOR: cborpreflight visit array: %w",
			err,
		)
	}
	*a = items
	return nil
}
