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
	"errors"
	"fmt"
	"strings"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/data"
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	"golang.org/x/crypto/blake2b"
)

const (
	CredentialTypeAddrKeyHash = 0
	CredentialTypeScriptHash  = 1
)

type CredentialHash = Blake2b224

type Credential struct {
	cbor.StructAsArray
	cbor.DecodeStoreCbor
	CredType   uint
	Credential CredentialHash
}

func (c *Credential) UnmarshalCBOR(cborData []byte) error {
	return c.unmarshalCBOR(cborData, false)
}

// unmarshalCBOR decodes a credential. allowIndefiniteHash accepts the hash as
// an indefinite-length byte string, as the reference ledger does from
// protocol version 12 (decodeBytesDefOrIndef); callers pass true only for
// structures that exist solely in those protocol versions.
func (c *Credential) unmarshalCBOR(
	cborData []byte,
	allowIndefiniteHash bool,
) error {
	if len(cborData) == 1 && (cborData[0] == 0xf6 || cborData[0] == 0xf7) {
		return errors.New("credential cannot be CBOR null or undefined")
	}
	count, headerSize, indefinite := cbor.ArrayInfo(cborData)
	if count < 0 || (!indefinite && count != 2) {
		return errors.New("credential must be a two-element CBOR array")
	}
	if int(headerSize) >= len(cborData) || cborData[headerSize]>>5 != 0 {
		return errors.New("credential type must be an unsigned CBOR integer")
	}
	type tCredential Credential
	var tmp tCredential
	if allowIndefiniteHash {
		// An indefinite array passes the count check above; bound it to
		// two elements before decoding into a slice.
		if err := ValidateCBORArrayLength(
			cborData,
			2,
			"credential",
		); err != nil {
			return fmt.Errorf(
				"Credential.unmarshalCBOR: validate cbor array length: %w",
				err,
			)
		}
		var fields []cbor.RawMessage
		if _, err := cbor.Decode(cborData, &fields); err != nil {
			return fmt.Errorf(
				"Credential.unmarshalCBOR: decode CBOR array: %w",
				err,
			)
		}
		if len(fields) != 2 {
			return errors.New("credential must be a two-element CBOR array")
		}
		if _, err := cbor.Decode(fields[0], &tmp.CredType); err != nil {
			return fmt.Errorf("Credential.unmarshalCBOR: cbor decode: %w", err)
		}
		if err := unmarshalByteStringDefOrIndef(
			fields[1],
			tmp.Credential[:],
			"blake2b-224 hash",
		); err != nil {
			return fmt.Errorf(
				"Credential.unmarshalCBOR: unmarshal byte string def or indef: %w",
				err,
			)
		}
	} else if _, err := cbor.Decode(cborData, &tmp); err != nil {
		return fmt.Errorf(
			"Credential.unmarshalCBOR: decode tCredential: %w",
			err,
		)
	}
	if tmp.CredType > CredentialTypeScriptHash {
		return fmt.Errorf("invalid credential type: %d", tmp.CredType)
	}
	*c = Credential(tmp)
	c.SetCbor(cborData)
	return nil
}

func (c *Credential) UnmarshalJSON(data []byte) error {
	var tmpData string
	if err := json.Unmarshal(data, &tmpData); err != nil {
		return fmt.Errorf("decode credential: %w", err)
	}
	if strings.HasPrefix(tmpData, `keyHash-`) {
		c.CredType = CredentialTypeAddrKeyHash
		tmpCred, err := hex.DecodeString(tmpData[8:])
		if err != nil {
			return fmt.Errorf("decode credential hash: %w", err)
		}
		if len(tmpCred) != 28 {
			return errors.New("credential hash is wrong length")
		}
		c.Credential = CredentialHash(tmpCred)
	} else if strings.HasPrefix(tmpData, `scriptHash-`) {
		c.CredType = CredentialTypeScriptHash
		tmpCred, err := hex.DecodeString(tmpData[11:])
		if err != nil {
			return fmt.Errorf("decode credential hash: %w", err)
		}
		if len(tmpCred) != 28 {
			return errors.New("credential hash is wrong length")
		}
		c.Credential = CredentialHash(tmpCred)
	} else {
		return errors.New("unknown credential prefix")
	}
	return nil
}

func (c *Credential) Hash() Blake2b224 {
	hash, err := blake2b.New(28, nil)
	if err != nil {
		panic(
			fmt.Sprintf(
				"unexpected error creating empty blake2b hash: %s",
				err,
			),
		)
	}
	if c != nil {
		hash.Write(c.Credential[:])
	}
	return Blake2b224(hash.Sum(nil))
}

func (c *Credential) UtxorpcV1Alpha() (*utxorpc.StakeCredential, error) {
	ret := &utxorpc.StakeCredential{}
	switch c.CredType {
	case CredentialTypeAddrKeyHash:
		ret.StakeCredential = &utxorpc.StakeCredential_AddrKeyHash{
			AddrKeyHash: c.Credential[:],
		}
	case CredentialTypeScriptHash:
		ret.StakeCredential = &utxorpc.StakeCredential_ScriptHash{
			ScriptHash: c.Credential[:],
		}
	}
	return ret, nil
}

// Utxorpc is an alias for UtxorpcV1Alpha.
//
// Deprecated: use UtxorpcV1 (or UtxorpcV1Alpha for the previous behavior).
func (c *Credential) Utxorpc() (*utxorpc.StakeCredential, error) {
	return c.UtxorpcV1Alpha()
}

func (c *Credential) ToPlutusData() data.PlutusData {
	switch c.CredType {
	case CredentialTypeAddrKeyHash:
		return data.NewConstr(
			0,
			data.NewByteString(c.Credential.Bytes()),
		)
	case CredentialTypeScriptHash:
		return data.NewConstr(
			1,
			data.NewByteString(c.Credential.Bytes()),
		)
	default:
		panic(fmt.Sprintf("unsupported credential type: %d", c.CredType))
	}
}
