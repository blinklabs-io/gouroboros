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

package common

import (
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/data"
)

type DatumHash = Blake2b256

// DatumHashToBech32 encodes a DatumHash as a CIP-0005 bech32 string with "datum" prefix.
func DatumHashToBech32(d DatumHash) string {
	return d.Bech32("datum")
}

// Datum represents a Plutus datum.
// JSON serialization encodes the datum as a plain CBOR hex string ("<hex>")
// to preserve the interface type across round-trips.
type Datum struct {
	cbor.DecodeStoreCbor
	Data data.PlutusData
}

func (d Datum) MarshalJSON() ([]byte, error) {
	if d.Data == nil {
		return []byte("null"), nil
	}
	cborBytes, err := data.Encode(d.Data)
	if err != nil {
		return nil, fmt.Errorf("Datum.MarshalJSON: data encode: %w", err)
	}
	return json.Marshal(hex.EncodeToString(cborBytes))
}

func (d *Datum) UnmarshalJSON(jsonData []byte) error {
	var s *string
	if err := json.Unmarshal(jsonData, &s); err != nil {
		return fmt.Errorf("invalid datum JSON: expected hex string: %w", err)
	}
	if s == nil {
		d.Data = nil
		d.SetCbor(nil)
		return nil
	}
	cborBytes, err := hex.DecodeString(*s)
	if err != nil {
		return fmt.Errorf("invalid datum hex: %w", err)
	}
	pd, err := data.Decode(cborBytes)
	if err != nil {
		return fmt.Errorf("invalid datum CBOR: %w", err)
	}
	d.Data = pd
	d.SetCbor(cborBytes)
	return nil
}

func (d *Datum) UnmarshalCBOR(cborData []byte) error {
	d.SetCbor(cborData)
	tmpData, err := data.Decode(cborData)
	if err != nil {
		return fmt.Errorf("Datum.UnmarshalCBOR: data decode: %w", err)
	}
	d.Data = tmpData
	return nil
}

func (d *Datum) MarshalCBOR() ([]byte, error) {
	// Prefer the original stored CBOR (set on decode via SetCbor) so that
	// re-marshaling round-trips exactly, preserving the invariant that
	// blake2b256(MarshalCBOR()) == Hash(). Falling back to re-encoding via
	// plutigo is only correct when there is no original encoding to
	// preserve (e.g. a Datum built directly from Go data).
	if cborData := d.Cbor(); cborData != nil {
		return cborData, nil
	}
	tmpCbor, err := data.Encode(d.Data)
	if err != nil {
		return nil, fmt.Errorf("Datum.MarshalCBOR: data encode: %w", err)
	}
	return tmpCbor, nil
}

func (d *Datum) Hash() DatumHash {
	return Blake2b256Hash(d.Cbor())
}
