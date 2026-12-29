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
	"bytes"
	"crypto/sha3"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/btcsuite/btcd/btcutil/base58"
	"github.com/btcsuite/btcd/btcutil/bech32"
)

const (
	AddressHeaderTypeMask    = 0xF0
	AddressHeaderNetworkMask = 0x0F
	AddressHashSize          = 28

	AddressNetworkTestnet = 0
	AddressNetworkMainnet = 1

	AddressTypeKeyKey        = 0b0000
	AddressTypeScriptKey     = 0b0001
	AddressTypeKeyScript     = 0b0010
	AddressTypeScriptScript  = 0b0011
	AddressTypeKeyPointer    = 0b0100
	AddressTypeScriptPointer = 0b0101
	AddressTypeKeyNone       = 0b0110
	AddressTypeScriptNone    = 0b0111
	AddressTypeByron         = 0b1000
	AddressTypeNoneKey       = 0b1110
	AddressTypeNoneScript    = 0b1111

	AddressTypeScriptBit = 0x01

	// Byron address attribute keys, from the EncCBOR and DecCBOR instances
	// for Attributes AddrAttributes (cardano-ledger
	// eras/byron/ledger/impl/src/Cardano/Chain/Common/AddrAttributes.hs)
	byronAddressAttrDerivationPath = 1
	byronAddressAttrNetworkMagic   = 2

	ByronAddressTypePubkey = 0
	ByronAddressTypeScript = 1
	ByronAddressTypeRedeem = 2
)

// init registers a bech32/base58 address formatter with the cbor package so
// AnnotateAddresses and the Cardano-aware diagnostic formatters can render
// raw address byte strings in their human-readable form. The hook is
// best-effort: it only fires for byte strings that successfully parse as an
// Address; anything else falls through unannotated.
func init() {
	cbor.RegisterAddressFormatter(func(b []byte) (string, bool) {
		addr, err := NewAddressFromBytes(b)
		if err != nil {
			return "", false
		}
		s := addr.String()
		if s == "" {
			return "", false
		}
		return s, true
	})
}

type AddrKeyHash = Blake2b224

type Address struct {
	addressType    uint8
	networkId      uint8
	paymentPayload AddressPayload
	stakingPayload AddressPayload
	trailingBytes  []byte
	// pointerOutOfRange names the first pointer component that decodePtr would
	// reject, and is empty for every other address. Decoding normalizes such a
	// pointer as decodePtrLenient does; CheckAddressPointerInRange turns the
	// record into the rejection that decoder version 9 onward requires.
	pointerOutOfRange string
	byronAddressType  uint64
	byronAddressAttr  ByronAddressAttributes
}

// NewAddress returns an Address based on the provided bech32/base58 address
// string.
func NewAddress(addr string) (Address, error) {
	var decoded []byte
	hrp, data, err := bech32.DecodeNoLimit(addr)
	isBech32 := err == nil
	if err == nil {
		decoded, err = bech32.ConvertBits(data, 5, 8, false)
		if err != nil {
			return Address{}, fmt.Errorf(
				"NewAddress: bech32 convert bits: %w",
				err,
			)
		}
	} else {
		// A string with a known Shelley HRP was intended to be bech32. Do not
		// reinterpret a checksum or mixed-case failure as a Byron address.
		if hasShelleyAddressHRP(addr) {
			if err != nil {
				err = fmt.Errorf("NewAddress: bech32 decode no limit: %w", err)
			}
			return Address{}, err
		}
		// bech32 failed — try base58 (Byron addresses)
		decoded = base58.Decode(addr)
		if len(decoded) == 0 {
			if err != nil {
				err = fmt.Errorf("NewAddress: bech32 decode no limit: %w", err)
			}
			return Address{}, err
		}
	}
	a := Address{}
	err = a.populateFromBytes(decoded, false)
	if err != nil {
		return Address{}, fmt.Errorf("NewAddress: populate from bytes: %w", err)
	}
	if isBech32 {
		if a.addressType == AddressTypeByron {
			return Address{}, errors.New(
				"byron addresses must use base58 encoding",
			)
		}
		expectedHRP := a.generateHRP()
		if !strings.EqualFold(hrp, expectedHRP) {
			return Address{}, fmt.Errorf(
				"address HRP %q does not match expected HRP %q",
				hrp,
				expectedHRP,
			)
		}
	}
	return a, nil
}

func hasShelleyAddressHRP(addr string) bool {
	return hasFoldedPrefix(addr, "addr1") ||
		hasFoldedPrefix(addr, "addr_test1") ||
		hasFoldedPrefix(addr, "stake1") ||
		hasFoldedPrefix(addr, "stake_test1")
}

func hasFoldedPrefix(value, prefix string) bool {
	return len(value) >= len(prefix) &&
		strings.EqualFold(value[:len(prefix)], prefix)
}

// NewAddressFromBytes returns an Address based on the raw bytes provided
func NewAddressFromBytes(addrBytes []byte) (Address, error) {
	var ret Address
	if err := ret.populateFromBytes(addrBytes, false); err != nil {
		return Address{}, fmt.Errorf(
			"NewAddressFromBytes: populate from bytes: %w",
			err,
		)
	}
	return ret, nil
}

// NewAddressFromBytesLenient decodes an address using the pre-Babbage output
// rule, which crops bytes after the address payload. Callers decoding a
// transaction output must apply the era-specific strictness at that boundary;
// general address validation should use NewAddressFromBytes instead.
func NewAddressFromBytesLenient(addrBytes []byte) (Address, error) {
	var ret Address
	if err := ret.populateFromBytes(addrBytes, true); err != nil {
		return Address{}, fmt.Errorf(
			"NewAddressFromBytesLenient: populate from bytes: %w",
			err,
		)
	}
	return ret, nil
}

// NewAddressFromParts returns an Address based on the individual parts of the address that are provided
func NewAddressFromParts(
	addrType uint8,
	networkId uint8,
	paymentAddr []byte,
	stakingAddr []byte,
) (Address, error) {
	// Validate network ID
	if networkId != AddressNetworkTestnet &&
		networkId != AddressNetworkMainnet {
		return Address{}, errors.New("invalid network ID")
	}

	ret := Address{
		addressType: addrType,
		networkId:   networkId,
	}

	switch addrType {
	case AddressTypeKeyKey, AddressTypeKeyScript, AddressTypeKeyNone:
		if len(paymentAddr) != AddressHashSize {
			return Address{}, fmt.Errorf(
				"invalid payment address hash length: %d",
				len(paymentAddr),
			)
		}
		ret.paymentPayload = AddressPayloadKeyHash{
			Hash: AddrKeyHash(paymentAddr),
		}
	case AddressTypeScriptKey, AddressTypeScriptScript, AddressTypeScriptNone:
		if len(paymentAddr) != AddressHashSize {
			return Address{}, fmt.Errorf(
				"invalid payment address hash length: %d",
				len(paymentAddr),
			)
		}
		ret.paymentPayload = AddressPayloadScriptHash{
			Hash: ScriptHash(paymentAddr),
		}
	case AddressTypeNoneKey, AddressTypeNoneScript:
		if len(paymentAddr) != 0 {
			return Address{}, fmt.Errorf(
				"unexpected payment payload length: %d",
				len(paymentAddr),
			)
		}
	case AddressTypeKeyPointer, AddressTypeScriptPointer:
		// Preserve pointer-address behavior via the existing byte path.
		fallthrough
	default:
		addrBytes := make([]byte, 1+len(paymentAddr)+len(stakingAddr))
		addrBytes[0] = (addrType << 4) | (networkId & AddressHeaderNetworkMask)
		offset := 1 + copy(addrBytes[1:], paymentAddr)
		copy(addrBytes[offset:], stakingAddr)
		return NewAddressFromBytes(addrBytes)
	}

	switch addrType {
	case AddressTypeKeyKey, AddressTypeScriptKey, AddressTypeNoneKey:
		if len(stakingAddr) != AddressHashSize {
			return Address{}, fmt.Errorf(
				"invalid staking address hash length: %d",
				len(stakingAddr),
			)
		}
		ret.stakingPayload = AddressPayloadKeyHash{
			Hash: AddrKeyHash(stakingAddr),
		}
	case AddressTypeKeyScript, AddressTypeScriptScript, AddressTypeNoneScript:
		if len(stakingAddr) != AddressHashSize {
			return Address{}, fmt.Errorf(
				"invalid staking address hash length: %d",
				len(stakingAddr),
			)
		}
		ret.stakingPayload = AddressPayloadScriptHash{
			Hash: ScriptHash(stakingAddr),
		}
	case AddressTypeKeyNone, AddressTypeScriptNone:
		if len(stakingAddr) != 0 {
			return Address{}, fmt.Errorf(
				"unexpected staking payload length: %d",
				len(stakingAddr),
			)
		}
	}

	return ret, nil
}

func NewByronAddressFromParts(
	byronAddrType uint64,
	paymentAddr []byte,
	attr ByronAddressAttributes,
) (Address, error) {
	if len(paymentAddr) != AddressHashSize {
		return Address{}, fmt.Errorf(
			"invalid payment address hash length: %d",
			len(paymentAddr),
		)
	}
	return Address{
		addressType: AddressTypeByron,
		paymentPayload: AddressPayloadKeyHash{
			Hash: AddrKeyHash(paymentAddr),
		},
		byronAddressType: byronAddrType,
		byronAddressAttr: attr,
	}, nil
}

func NewByronAddressRedeem(
	pubkey []byte,
	attr ByronAddressAttributes,
) (Address, error) {
	if len(pubkey) != 32 {
		return Address{}, fmt.Errorf(
			"invalid redeem pubkey length: %d",
			len(pubkey),
		)
	}
	addrRoot := []any{
		ByronAddressTypeRedeem,
		[]any{
			ByronAddressTypeRedeem,
			pubkey,
		},
		attr,
	}
	addrRootBytes, err := cbor.Encode(addrRoot)
	if err != nil {
		return Address{}, fmt.Errorf(
			"NewByronAddressRedeem: encode CBOR array: %w",
			err,
		)
	}
	sha3Sum := sha3.Sum256(addrRootBytes)
	addrHash := Blake2b224Hash(sha3Sum[:])
	return Address{
		addressType: AddressTypeByron,
		paymentPayload: AddressPayloadKeyHash{
			Hash: AddrKeyHash(addrHash),
		},
		byronAddressType: ByronAddressTypeRedeem,
		byronAddressAttr: attr,
	}, nil
}

func (a *Address) populateFromBytes(data []byte, allowTrailing bool) error {
	if len(data) == 0 {
		return errors.New("invalid address data: empty byte slice")
	}
	// Clear trailer and pointer state before decoding into a reused address.
	a.trailingBytes = nil
	a.pointerOutOfRange = ""
	// Extract header info
	header := data[0]
	a.addressType = (header & AddressHeaderTypeMask) >> 4
	a.networkId = header & AddressHeaderNetworkMask
	// Byron Addresses
	if a.addressType == AddressTypeByron {
		payloadField, err := byronAddressArrayField(data, 0, 2)
		if err != nil {
			return fmt.Errorf(
				"Address.populateFromBytes: byron address array field: %w",
				err,
			)
		}
		if len(payloadField) == 0 ||
			payloadField[0]&cbor.CborTypeMask != cbor.CborTypeTag {
			return errors.New(
				"invalid Byron address data: payload is not tag 24",
			)
		}
		tagNumber, tagHeaderSize, err := addressCBORArgument(
			payloadField,
			payloadField[0]&0x1f,
		)
		if err != nil || tagNumber != 24 || tagHeaderSize >= len(payloadField) {
			return errors.New(
				"invalid Byron address data: payload is not tag 24",
			)
		}
		byteString := payloadField[tagHeaderSize:]
		if byteString[0]&cbor.CborTypeMask != cbor.CborTypeByteString ||
			byteString[0]&0x1f == 31 {
			return errors.New(
				"invalid Byron address data: tag 24 content must be a definite byte string",
			)
		}
		var rawAddr byronAddress
		byronLen, err := cbor.Decode(data, &rawAddr)
		if err != nil {
			return fmt.Errorf(
				"Address.populateFromBytes: decode byronAddress: %w",
				err,
			)
		}
		payloadBytes, ok := rawAddr.Payload.Content.([]byte)
		if !ok || rawAddr.Payload.Number != 24 {
			return errors.New(
				"invalid Byron address data: unexpected payload content",
			)
		}
		payloadChecksum := crc32.ChecksumIEEE(payloadBytes)
		if rawAddr.Checksum != payloadChecksum {
			return errors.New(
				"invalid Byron address data: checksum does not match",
			)
		}
		if err := requireByronAddressArrayLength(data, "Byron address", 2); err != nil {
			return fmt.Errorf(
				"Address.populateFromBytes: require byron address array length: %w",
				err,
			)
		}
		var byronAddr byronAddressPayload
		if err := requireByronAddressArrayLength(payloadBytes, "Byron address payload", 3); err != nil {
			return fmt.Errorf(
				"Address.populateFromBytes: require byron address array length: %w",
				err,
			)
		}
		typeRaw, err := byronAddressArrayField(payloadBytes, 2, 3)
		if err != nil {
			return fmt.Errorf(
				"Address.populateFromBytes: byron address array field: %w",
				err,
			)
		}
		if _, err := cbor.Decode(payloadBytes, &byronAddr); err != nil {
			return fmt.Errorf(
				"Address.populateFromBytes: decode byronAddressPayload: %w",
				err,
			)
		}
		if byronAddr.AddrType > 0xff || len(typeRaw) != 1 ||
			typeRaw[0] != byte(byronAddr.AddrType) ||
			(byronAddr.AddrType != ByronAddressTypePubkey && byronAddr.AddrType != ByronAddressTypeRedeem) {
			return fmt.Errorf(
				"invalid Byron address type: %d",
				byronAddr.AddrType,
			)
		}
		if len(byronAddr.Hash) != AddressHashSize {
			return errors.New(
				"invalid Byron address data: hash is not expected length",
			)
		}
		a.byronAddressType = byronAddr.AddrType
		a.byronAddressAttr = byronAddr.Attr
		a.paymentPayload = AddressPayloadKeyHash{
			Hash: AddrKeyHash(NewBlake2b224(byronAddr.Hash)),
		}
		if byronLen < len(data) {
			return fmt.Errorf(
				"invalid address data: %d unexpected trailing byte(s)",
				len(data)-byronLen,
			)
		}
		return nil
	}
	// Validate network ID for non-Byron addresses
	if a.networkId != AddressNetworkTestnet &&
		a.networkId != AddressNetworkMainnet {
		return fmt.Errorf("invalid network ID: %d", a.networkId)
	}
	// Validate that the address type is one of the known CIP-0019 types.
	// Types 9-13 are reserved and must be rejected rather than silently
	// decoding as an address with no payment/staking payload
	switch a.addressType {
	case AddressTypeKeyKey,
		AddressTypeScriptKey,
		AddressTypeKeyScript,
		AddressTypeScriptScript,
		AddressTypeKeyPointer,
		AddressTypeScriptPointer,
		AddressTypeKeyNone,
		AddressTypeScriptNone,
		AddressTypeNoneKey,
		AddressTypeNoneScript:
		// Known address type
	default:
		return fmt.Errorf("invalid address type: %d", a.addressType)
	}
	// Payment payload
	payload := data[1:]
	switch a.addressType {
	case AddressTypeKeyKey,
		AddressTypeKeyScript,
		AddressTypeKeyPointer,
		AddressTypeKeyNone:
		if len(payload) < AddressHashSize {
			return errors.New("invalid payment payload: key hash too small")
		}
		a.paymentPayload = AddressPayloadKeyHash{
			Hash: AddrKeyHash(payload[0:AddressHashSize]),
		}
		payload = payload[AddressHashSize:]
	case AddressTypeScriptKey,
		AddressTypeScriptScript,
		AddressTypeScriptPointer,
		AddressTypeScriptNone:
		if len(payload) < AddressHashSize {
			return errors.New("invalid payment payload: script hash too small")
		}
		a.paymentPayload = AddressPayloadScriptHash{
			Hash: ScriptHash(payload[0:AddressHashSize]),
		}
		payload = payload[AddressHashSize:]
	}
	// Staking payload
	switch a.addressType {
	case AddressTypeKeyKey, AddressTypeScriptKey, AddressTypeNoneKey:
		if len(payload) < AddressHashSize {
			return errors.New("invalid staking payload: key hash too small")
		}
		a.stakingPayload = AddressPayloadKeyHash{
			Hash: AddrKeyHash(payload[0:AddressHashSize]),
		}
		payload = payload[AddressHashSize:]
	case AddressTypeKeyScript, AddressTypeScriptScript, AddressTypeNoneScript:
		if len(payload) < AddressHashSize {
			return errors.New("invalid staking payload: script hash too small")
		}
		a.stakingPayload = AddressPayloadScriptHash{
			Hash: ScriptHash(payload[0:AddressHashSize]),
		}
		payload = payload[AddressHashSize:]
	case AddressTypeKeyPointer, AddressTypeScriptPointer:
		var tmpPointer AddressPayloadPointer
		// Pointer strictness does not follow allowTrailing. Every decoder
		// version below 9 reaches decodePtrLenient: below 7 through
		// fromCborBackwardsBothAddr and at 7 and 8 through
		// fromCborRigorousBothAddr True, which is Babbage. Decoding therefore
		// normalizes in every era, and the eras that need decodePtr call
		// CheckAddressPointerInRange on the result.
		n, outOfRange, err := tmpPointer.decode(payload)
		if err != nil {
			return fmt.Errorf(
				"Address.populateFromBytes: decode AddressPayloadPointer: %w",
				err,
			)
		}
		a.pointerOutOfRange = outOfRange
		a.stakingPayload = tmpPointer
		payload = payload[n:]
	}
	// A well-formed address of a given type has an exact, computable length,
	// so nothing should remain in payload at this point. Prior to Babbage the
	// reference decoder does not require the address buffer to be fully
	// consumed: below decoder version 7 fromCborBothAddr uses
	// fromCborBackwardsBothAddr, which decodes with decodeAddrStateLenientT
	// True True and keeps only the consumed prefix
	// (cardano-ledger libs/cardano-ledger-core/src/Cardano/Ledger/Address.hs).
	// The unconsumed bytes are recorded here rather than returned by Bytes(),
	// matching that crop, and the eras that do require full consumption reject
	// them at their own decode: Babbage onward for a transaction output, and
	// every era for a reward account, whose decodeAccountAddressT calls
	// ensureBufIsConsumed with no version gate.
	if len(payload) > 0 {
		if !allowTrailing {
			return fmt.Errorf(
				"invalid address data: %d unexpected trailing byte(s)",
				len(payload),
			)
		}
		a.trailingBytes = slices.Clone(payload)
	}
	return nil
}

func requireByronAddressArrayLength(
	raw []byte,
	name string,
	expected int,
) error {
	length, _, indefinite := cbor.ArrayInfo(raw)
	if indefinite || length != expected {
		return fmt.Errorf(
			"%s must be a definite-length array of %d fields",
			name,
			expected,
		)
	}
	return nil
}

func byronAddressArrayField(raw []byte, index, expected int) ([]byte, error) {
	length, headerSize, indefinite := cbor.ArrayInfo(raw)
	if indefinite || length != expected || index < 0 || index >= length {
		return nil, errors.New("invalid Byron address payload array")
	}
	pos := int(headerSize)
	for field := 0; field < length; field++ {
		start := pos
		var err error
		pos, err = addressCBORItemEnd(raw, pos, 0)
		if err != nil {
			return nil, fmt.Errorf(
				"byronAddressArrayField: address cbor item end: %w",
				err,
			)
		}
		if field == index {
			if pos != len(raw) && field == length-1 {
				return nil, errors.New(
					"byron address payload has trailing CBOR data",
				)
			}
			return raw[start:pos], nil
		}
	}
	return nil, errors.New("missing Byron address payload field")
}

func addressCBORItemEnd(raw []byte, pos, depth int) (int, error) {
	if depth > cbor.MaxNestedLevels || pos >= len(raw) {
		return 0, errors.New("invalid Byron address CBOR item")
	}
	first := raw[pos]
	major, additional := first>>5, first&0x1f
	if additional == 31 {
		return 0, errors.New("indefinite-length Byron address item")
	}
	arg, headLen, err := addressCBORArgument(raw[pos:], additional)
	if err != nil {
		return 0, err
	}
	pos += headLen
	switch major {
	case 0, 1, 7:
		return pos, nil
	case 2, 3:
		// pos is inside raw, so the remaining length fits int and its
		// conversion to uint64 cannot overflow.
		if arg > uint64(len(raw)-pos) { //nolint:gosec
			return 0, errors.New("truncated Byron address CBOR string")
		}
		// arg is bounded by the remaining slice length, so it fits int.
		return pos + int(arg), nil //nolint:gosec
	case 4, 5:
		count := arg
		if major == 5 {
			count *= 2
		}
		for i := uint64(0); i < count; i++ {
			pos, err = addressCBORItemEnd(raw, pos, depth+1)
			if err != nil {
				return 0, err
			}
		}
		return pos, nil
	case 6:
		return addressCBORItemEnd(raw, pos, depth+1)
	default:
		return 0, errors.New("invalid Byron address CBOR major type")
	}
}

func addressCBORArgument(raw []byte, additional byte) (uint64, int, error) {
	switch {
	case additional < 24:
		return uint64(additional), 1, nil
	case additional == 24 && len(raw) >= 2:
		return uint64(raw[1]), 2, nil
	case additional == 25 && len(raw) >= 3:
		return uint64(raw[1])<<8 | uint64(raw[2]), 3, nil
	case additional == 26 && len(raw) >= 5:
		var value uint64
		for _, b := range raw[1:5] {
			value = value<<8 | uint64(b)
		}
		return value, 5, nil
	case additional == 27 && len(raw) >= 9:
		var value uint64
		for _, b := range raw[1:9] {
			value = value<<8 | uint64(b)
		}
		return value, 9, nil
	default:
		return 0, 0, errors.New("invalid Byron address CBOR argument")
	}
}

func validateByronAddressAttributeWire(raw []byte) error {
	length, headerSize, indefinite := cbor.MapInfo(raw)
	if indefinite || length < 0 {
		return errors.New("byron address attributes must be a definite map")
	}
	pos := int(headerSize)
	var previousKey uint64
	for i := 0; i < length; i++ {
		keyStart := pos
		if keyStart >= len(raw) || raw[keyStart]&cbor.CborTypeMask != 0 {
			return fmt.Errorf(
				"byron address attribute key %d must be an unsigned integer",
				i,
			)
		}
		var err error
		pos, err = addressCBORItemEnd(raw, pos, 0)
		if err != nil {
			return fmt.Errorf(
				"validateByronAddressAttributeWire: address cbor item end: %w",
				err,
			)
		}
		var key uint64
		if consumed, err := cbor.Decode(raw[keyStart:pos], &key); err != nil ||
			consumed != pos-keyStart ||
			key > 0xff {
			return fmt.Errorf(
				"byron address attribute key %d is not a Word8",
				i,
			)
		}
		if i > 0 && key <= previousKey {
			return errors.New("byron address attribute keys must be strictly ascending")
		}
		previousKey = key
		valueStart := pos
		pos, err = addressCBORItemEnd(raw, pos, 0)
		if err != nil {
			return fmt.Errorf(
				"validateByronAddressAttributeWire: address cbor item end: %w",
				err,
			)
		}
		valueRaw := raw[valueStart:pos]
		if len(valueRaw) == 0 ||
			valueRaw[0]&cbor.CborTypeMask != cbor.CborTypeByteString ||
			valueRaw[0]&0x1f == 31 {
			return fmt.Errorf(
				"byron address attribute %d must be a definite byte string",
				key,
			)
		}
	}
	if pos != len(raw) {
		return errors.New("byron address attributes have trailing CBOR data")
	}
	return nil
}

// CheckAddressFullyConsumed rejects an address whose encoding carried bytes
// past its payload. From decoder version 7 (Babbage) fromCborBothAddr selects
// fromCborRigorousBothAddr, whose decodeAddrStateLenientT reaches
// "unless isLenient $ ensureBufIsConsumed" (cardano-ledger
// libs/cardano-ledger-core/src/Cardano/Ledger/Address.hs), so an output
// address from Babbage onward must be rejected where Shelley through Alonzo
// crop it.
func CheckAddressFullyConsumed(a Address) error {
	if n := len(a.trailingBytes); n > 0 {
		return fmt.Errorf(
			"invalid address data: %d unexpected trailing byte(s)",
			n,
		)
	}
	return nil
}

// CheckOutputAddress rejects a reward address used as a transaction output
// address. cardano-ledger decodes an output address as a payment address,
// Shelley or Byron, and its decoder refuses the reward address headers.
func CheckOutputAddress(a Address) error {
	switch a.Type() {
	case AddressTypeNoneKey, AddressTypeNoneScript:
		return fmt.Errorf(
			"%w: reward address type %d is not a valid output address",
			ErrDecodeNotAccepted,
			a.Type(),
		)
	default:
		return nil
	}
}

// CheckAccountAddress enforces the AccountAddress wire shape used by
// governance proposal return accounts.
func CheckAccountAddress(a Address) error {
	if err := CheckAddressFullyConsumed(a); err != nil {
		return fmt.Errorf(
			"CheckAccountAddress: check address fully consumed: %w",
			err,
		)
	}
	switch a.Type() {
	case AddressTypeNoneKey, AddressTypeNoneScript:
		return nil
	default:
		return fmt.Errorf("invalid account address type %d", a.Type())
	}
}

// CheckAddressPointerInRange rejects a pointer address whose slot, transaction
// index or certificate index is wider than cardano-ledger's Ptr allows. From
// decoder version 9 (Conway) fromCborBothAddr selects
// fromCborRigorousBothAddr False, whose decodeStakeReference uses decodePtr;
// versions 7 and 8 (Babbage) pass True and reach decodePtrLenient, which
// normalizes such a pointer to all zeros instead
// (cardano-ledger libs/cardano-ledger-core/src/Cardano/Ledger/Address.hs).
// Conway reuses the Babbage output type, so the two eras are separated at their
// own decoders rather than at this one.
func CheckAddressPointerInRange(a Address) error {
	if a.pointerOutOfRange == "" {
		return nil
	}
	return fmt.Errorf(
		"%w: %s",
		ErrAddressPointerOutOfRange,
		a.pointerOutOfRange,
	)
}

// TrailingBytes returns the bytes that followed the address payload and were
// not consumed by it. They are dropped from Bytes(), as the reference drops
// them below decoder version 7, and are non-empty only for an address that a
// stricter era has to reject.
func (a Address) TrailingBytes() []byte {
	return slices.Clone(a.trailingBytes)
}

func (a *Address) UnmarshalCBOR(data []byte) error {
	// Try to unwrap as bytestring (Shelley and forward)
	tmpData := []byte{}
	if _, err := cbor.Decode(data, &tmpData); err == nil {
		err := a.populateFromBytes(tmpData, false)
		if err != nil {
			return fmt.Errorf(
				"Address.UnmarshalCBOR: populate from bytes: %w",
				err,
			)
		}
	} else {
		// Probably a Byron address
		if err := a.populateFromBytes(data, false); err != nil {
			return fmt.Errorf(
				"Address.UnmarshalCBOR: populate from bytes: %w",
				err,
			)
		}
	}
	return nil
}

func (a *Address) MarshalCBOR() ([]byte, error) {
	addrBytes, err := a.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get address bytes: %w", err)
	}
	return cbor.Encode(addrBytes)
}

func (a Address) ToPlutusData() data.PlutusData {
	if a.addressType == AddressTypeByron {
		// There is no PlutusData representation for Byron addresses
		return nil
	}
	// Stake-only address
	if a.paymentPayload == nil && a.stakingPayload != nil {
		switch p := a.stakingPayload.(type) {
		case AddressPayloadKeyHash:
			return data.NewConstr(
				0,
				data.NewByteString(p.Hash.Bytes()),
			)
		case AddressPayloadScriptHash:
			return data.NewConstr(
				1,
				data.NewByteString(p.Hash.Bytes()),
			)
		}
	}
	// Build payment part
	var paymentPd data.PlutusData
	switch p := a.paymentPayload.(type) {
	case AddressPayloadKeyHash:
		paymentPd = data.NewConstr(
			0,
			data.NewByteString(p.Hash.Bytes()),
		)
	case AddressPayloadScriptHash:
		paymentPd = data.NewConstr(
			1,
			data.NewByteString(p.Hash.Bytes()),
		)
	}
	// Build stake part
	var stakePd data.PlutusData
	if a.stakingPayload == nil {
		stakePd = data.NewConstr(1)
	} else {
		switch p := a.stakingPayload.(type) {
		case AddressPayloadKeyHash:
			tmpCred := &Credential{
				CredType:   CredentialTypeAddrKeyHash,
				Credential: NewBlake2b224(p.Hash.Bytes()),
			}
			stakePd = data.NewConstr(
				0,
				data.NewConstr(
					0,
					tmpCred.ToPlutusData(),
				),
			)
		case AddressPayloadScriptHash:
			tmpCred := &Credential{
				CredType:   CredentialTypeScriptHash,
				Credential: NewBlake2b224(p.Hash.Bytes()),
			}
			stakePd = data.NewConstr(
				0,
				data.NewConstr(
					0,
					tmpCred.ToPlutusData(),
				),
			)
		case AddressPayloadPointer:
			stakePd = data.NewConstr(
				0,
				data.NewConstr(
					1,
					data.NewInteger(
						new(big.Int).SetUint64(p.Slot),
					),
					data.NewInteger(
						new(big.Int).SetUint64(p.TxIndex),
					),
					data.NewInteger(
						new(big.Int).SetUint64(p.CertIndex),
					),
				),
			)
		default:
			panic(fmt.Sprintf("unsupported staking payload type: %T", p))
		}
	}
	return data.NewConstr(
		0,
		paymentPd,
		stakePd,
	)
}

func (a Address) NetworkId() uint {
	if a.addressType == AddressTypeByron {
		// Use Shelley network ID convention
		if a.byronAddressAttr.Network == nil {
			// Return mainnet if no network ID is present in address
			return AddressNetworkMainnet
		}
		// Return testnet, since the convention says we only include network ID on testnets
		return AddressNetworkTestnet
	} else {
		return uint(a.networkId)
	}
}

func (a Address) Type() uint8 {
	return a.addressType
}

func (a Address) ByronType() uint64 {
	return a.byronAddressType
}

// PaymentAddress returns the enterprise address for the payment credential.
// Byron and reward addresses do not contain a Shelley payment credential and
// return nil. Pointer addresses retain their payment credential.
func (a Address) PaymentAddress() *Address {
	var addrType uint8
	switch a.addressType {
	case AddressTypeKeyKey, AddressTypeKeyScript, AddressTypeKeyPointer,
		AddressTypeKeyNone:
		addrType = AddressTypeKeyNone
	case AddressTypeScriptKey,
		AddressTypeScriptScript,
		AddressTypeScriptPointer,
		AddressTypeScriptNone:
		addrType = AddressTypeScriptNone
	default:
		// Unsupported address type
		return nil
	}
	newAddr := &Address{
		addressType:    addrType,
		networkId:      a.networkId,
		paymentPayload: a.paymentPayload,
	}
	return newAddr
}

// PaymentKeyHash returns a new Blake2b224 hash of the payment key
func (a Address) PaymentKeyHash() Blake2b224 {
	if a.paymentPayload == nil {
		// Return empty hash
		return Blake2b224([AddressHashSize]byte{})
	}
	switch p := a.paymentPayload.(type) {
	case AddressPayloadKeyHash:
		return p.Hash
	case AddressPayloadScriptHash:
		return p.Hash
	default:
		// Return empty hash
		return Blake2b224([AddressHashSize]byte{})
	}
}

// PaymentPayload returns the payment payload
func (a Address) PayloadPayload() AddressPayload {
	return a.paymentPayload
}

// StakeAddress returns the reward address for the staking credential.
// Byron, enterprise and pointer addresses return nil; a pointer cannot be
// resolved to a staking credential without ledger state.
func (a Address) StakeAddress() *Address {
	var addrType uint8
	switch a.addressType {
	case AddressTypeKeyKey, AddressTypeScriptKey, AddressTypeNoneKey:
		addrType = AddressTypeNoneKey
	case AddressTypeKeyScript, AddressTypeScriptScript, AddressTypeNoneScript:
		addrType = AddressTypeNoneScript
	default:
		// Unsupported address type
		return nil
	}
	newAddr := &Address{
		addressType:    addrType,
		networkId:      a.networkId,
		stakingPayload: a.stakingPayload,
	}
	return newAddr
}

// StakeKeyHash returns a new Blake2b224 hash of the stake key
func (a Address) StakeKeyHash() Blake2b224 {
	if a.stakingPayload == nil {
		// Return empty hash
		return Blake2b224([AddressHashSize]byte{})
	}
	switch p := a.stakingPayload.(type) {
	case AddressPayloadKeyHash:
		return p.Hash
	case AddressPayloadScriptHash:
		return p.Hash
	default:
		// Return empty hash
		return Blake2b224([AddressHashSize]byte{})
	}
}

// StakingPayload returns the staking payload
func (a Address) StakingPayload() AddressPayload {
	return a.stakingPayload
}

// StakeCredential returns the key or script credential carried by the
// address's staking payload. Pointer and absent staking payloads do not contain
// a credential.
func (a *Address) StakeCredential() (Credential, bool) {
	if a == nil {
		return Credential{}, false
	}
	switch payload := a.stakingPayload.(type) {
	case AddressPayloadKeyHash:
		return Credential{
			CredType:   CredentialTypeAddrKeyHash,
			Credential: NewBlake2b224(payload.Hash.Bytes()),
		}, true
	case AddressPayloadScriptHash:
		return Credential{
			CredType:   CredentialTypeScriptHash,
			Credential: NewBlake2b224(payload.Hash.Bytes()),
		}, true
	default:
		return Credential{}, false
	}
}

// RewardAccountCredential returns the credential carried by a valid reward
// account address. Withdrawal map keys are restricted to the two CIP-0019
// reward-account forms (key and script) and must use their exact 29-byte wire
// representation.
func (a *Address) RewardAccountCredential() (Credential, error) {
	if a == nil {
		return Credential{}, errors.New("nil withdrawal address")
	}
	var wantType uint = CredentialTypeAddrKeyHash
	switch a.addressType {
	case AddressTypeNoneKey:
	case AddressTypeNoneScript:
		wantType = CredentialTypeScriptHash
	default:
		return Credential{}, fmt.Errorf(
			"withdrawal address type %d is not a reward account",
			a.addressType,
		)
	}
	if a.networkId != AddressNetworkTestnet &&
		a.networkId != AddressNetworkMainnet {
		return Credential{}, fmt.Errorf(
			"withdrawal address has invalid network ID %d",
			a.networkId,
		)
	}
	raw, err := a.Bytes()
	if err != nil {
		return Credential{}, fmt.Errorf("encode withdrawal address: %w", err)
	}
	if len(raw) != 1+AddressHashSize {
		return Credential{}, fmt.Errorf(
			"withdrawal address has invalid length %d, want %d",
			len(raw),
			1+AddressHashSize,
		)
	}
	if len(a.trailingBytes) > 0 {
		return Credential{}, fmt.Errorf(
			"withdrawal address has %d unconsumed trailing byte(s)",
			len(a.trailingBytes),
		)
	}
	credential, ok := a.StakeCredential()
	if !ok || credential.CredType != wantType {
		return Credential{}, errors.New(
			"withdrawal address credential does not match its header",
		)
	}
	return credential, nil
}

// ValidateWithdrawalAddresses validates every withdrawal map key and rejects
// semantically duplicate reward accounts even when their CBOR encodings differ.
func ValidateWithdrawalAddresses[T any](withdrawals map[*Address]T) error {
	seen := make(map[string]struct{}, len(withdrawals))
	for addr := range withdrawals {
		if addr == nil {
			return errors.New("withdrawal address cannot be nil")
		}
		if _, err := addr.RewardAccountCredential(); err != nil {
			return fmt.Errorf("invalid withdrawal address: %w", err)
		}
		raw, err := addr.Bytes()
		if err != nil {
			return fmt.Errorf("encode withdrawal address: %w", err)
		}
		key := string(raw)
		if _, ok := seen[key]; ok {
			return errors.New("duplicate withdrawal reward account")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func (a Address) ByronAttr() ByronAddressAttributes {
	return a.byronAddressAttr
}

func (a Address) generateHRP() string {
	var ret string
	if a.addressType == AddressTypeNoneKey ||
		a.addressType == AddressTypeNoneScript {
		ret = "stake"
	} else {
		ret = "addr"
	}
	// Add test_ suffix if not mainnet
	if a.networkId != AddressNetworkMainnet {
		ret += "_test"
	}
	return ret
}

// Bytes returns the underlying bytes for the address
func (a Address) Bytes() ([]byte, error) {
	if a.addressType == AddressTypeByron {
		tmpPayload := []any{
			a.paymentPayload.(AddressPayloadKeyHash).Hash.Bytes(),
			a.byronAddressAttr,
			a.byronAddressType,
		}
		rawPayload, err := cbor.Encode(tmpPayload)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to encode Byron address payload: %w",
				err,
			)
		}
		tmpData := []any{
			cbor.Tag{
				Number:  24,
				Content: rawPayload,
			},
			crc32.ChecksumIEEE(rawPayload),
		}
		ret, err := cbor.Encode(tmpData)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to encode Byron address data: %w",
				err,
			)
		}
		return ret, nil
	}

	var paymentPayload []byte
	if a.paymentPayload != nil {
		switch p := a.paymentPayload.(type) {
		case AddressPayloadKeyHash:
			paymentPayload = p.Hash.Bytes()
		case AddressPayloadScriptHash:
			paymentPayload = p.Hash.Bytes()
		}
	}

	var stakingPayload []byte
	if a.stakingPayload != nil {
		switch p := a.stakingPayload.(type) {
		case AddressPayloadKeyHash:
			stakingPayload = p.Hash.Bytes()
		case AddressPayloadScriptHash:
			stakingPayload = p.Hash.Bytes()
		case AddressPayloadPointer:
			stakingPayload = p.encode()
		}
	}

	// Trailing bytes are deliberately not re-emitted: the reference keeps
	// only the consumed prefix for the eras that accept them.
	ret := make([]byte, 1+len(paymentPayload)+len(stakingPayload))
	ret[0] = (a.addressType << 4) | (a.networkId & AddressHeaderNetworkMask)
	offset := 1 + copy(ret[1:], paymentPayload)
	copy(ret[offset:], stakingPayload)
	return ret, nil
}

// String returns the bech32-encoded version of the address
func (a Address) String() string {
	data, err := a.Bytes()
	if err != nil {
		panic(fmt.Sprintf("failed to get address bytes: %v", err))
	}
	if a.addressType == AddressTypeByron {
		// Encode data to base58
		encoded := base58.Encode(data)
		return encoded
	} else {
		// Convert data to base32 and encode as bech32
		convData, err := bech32.ConvertBits(data, 8, 5, true)
		if err != nil {
			panic(fmt.Sprintf("unexpected error converting data to base32: %s", err))
		}
		// Generate human readable part of address for output
		hrp := a.generateHRP()
		encoded, err := bech32.Encode(hrp, convData)
		if err != nil {
			panic(fmt.Sprintf("unexpected error encoding data as bech32: %s", err))
		}
		return encoded
	}
}

func (a Address) MarshalJSON() ([]byte, error) {
	return []byte(`"` + a.String() + `"`), nil
}

func (a Address) MarshalText() ([]byte, error) {
	return []byte(a.String()), nil
}

func (a *Address) UnmarshalText(text []byte) error {
	parsed, err := NewAddress(string(text))
	if err != nil {
		return fmt.Errorf("Address.UnmarshalText: new address: %w", err)
	}
	*a = parsed
	return nil
}

type byronAddress struct {
	cbor.StructAsArray
	Payload  cbor.Tag
	Checksum uint32
}

type byronAddressPayload struct {
	cbor.StructAsArray
	Hash     []byte
	Attr     ByronAddressAttributes
	AddrType uint64
}

type ByronAddressAttributes struct {
	cbor.DecodeStoreCbor
	Payload []byte
	Network *uint32
	// Unparsed holds the attribute keys this decoder does not interpret,
	// mapped to their raw values. The reference updater returns Nothing for
	// every key other than 1 and 2
	// (cardano-ledger
	// eras/byron/ledger/impl/src/Cardano/Chain/Common/AddrAttributes.hs:121-143),
	// and decCBORAttributes retains those keys in attrRemain, which
	// encCBORAttributes writes back
	// (.../Common/Attributes.hs:213-234). The attribute map is hashed into the
	// Byron address root, so an unknown key that is dropped rather than
	// carried through changes the address it belongs to.
	Unparsed map[uint8][]byte
}

func (a *ByronAddressAttributes) UnmarshalCBOR(data []byte) error {
	// decCBORAttributes decodes the whole map as Map Word8 LByteString before
	// interpreting any key, so an unrecognised key is data rather than an
	// error.
	if err := validateByronAddressAttributeWire(data); err != nil {
		return fmt.Errorf(
			"ByronAddressAttributes.UnmarshalCBOR: validate byron address attribute wire: %w",
			err,
		)
	}
	var tmpData map[uint8][]byte
	if _, err := cbor.Decode(data, &tmpData); err != nil {
		return fmt.Errorf(
			"ByronAddressAttributes.UnmarshalCBOR: decode CBOR map: %w",
			err,
		)
	}
	a.SetCbor(data)
	a.Payload = nil
	a.Network = nil
	a.Unparsed = nil
	for key, value := range tmpData {
		switch key {
		case byronAddressAttrDerivationPath:
			// The reference runs decodeFull over this value, which cannot
			// succeed on an empty one, and an empty value would also be
			// dropped by MarshalCBOR and so break the round trip.
			if len(value) == 0 {
				return errors.New(
					"invalid Byron address attributes: empty derivation path",
				)
			}
			var payload []byte
			consumed, err := cbor.Decode(value, &payload)
			if err != nil || consumed != len(value) {
				return errors.New("invalid Byron address derivation path CBOR")
			}
			canonical, err := cbor.Encode(payload)
			if err != nil || !bytes.Equal(canonical, value) {
				return errors.New(
					"non-canonical Byron address derivation path CBOR",
				)
			}
			a.Payload = value
		case byronAddressAttrNetworkMagic:
			if len(value) == 0 {
				return errors.New(
					"invalid Byron address attributes: empty network magic",
				)
			}
			var tmpNetwork uint32
			consumed, err := cbor.Decode(value, &tmpNetwork)
			if err != nil {
				return fmt.Errorf(
					"ByronAddressAttributes.UnmarshalCBOR: cbor decode: %w",
					err,
				)
			}
			if consumed != len(value) {
				return errors.New("trailing Byron address network magic CBOR")
			}
			canonical, err := cbor.Encode(tmpNetwork)
			if err != nil || !bytes.Equal(canonical, value) {
				return errors.New(
					"non-canonical Byron address network magic CBOR",
				)
			}
			a.Network = &tmpNetwork
		default:
			if a.Unparsed == nil {
				a.Unparsed = make(map[uint8][]byte)
			}
			a.Unparsed[key] = value
		}
	}
	return nil
}

// ExtraSize returns the size the ledger limits on a bootstrap output
// address: the length of the decoded derivation path byte string plus the
// summed length of the unknown attribute values. Map framing, keys and the
// network magic are not counted (cardano-ledger
// libs/cardano-ledger-core/src/Cardano/Ledger/Address.hs
// bootstrapAddressAttrsSize, and unknownAttributesLength in
// eras/byron/ledger/impl/src/Cardano/Chain/Common/Attributes.hs).
//
// Payload holds the CBOR encoding of the derivation path byte string, as it
// appears in the attribute map. A Payload that is not a single byte string
// cannot come from a decoded address and is counted by its raw length.
func (a ByronAddressAttributes) ExtraSize() int {
	size := 0
	if len(a.Payload) > 0 {
		var decoded []byte
		consumed, err := cbor.Decode(a.Payload, &decoded)
		if err == nil && consumed == len(a.Payload) {
			size += len(decoded)
		} else {
			size += len(a.Payload)
		}
	}
	for _, value := range a.Unparsed {
		size += len(value)
	}
	return size
}

func (a ByronAddressAttributes) MarshalCBOR() ([]byte, error) {
	for key := range a.Unparsed {
		if key == byronAddressAttrDerivationPath ||
			key == byronAddressAttrNetworkMagic {
			return nil, fmt.Errorf(
				"byron address attribute %d is both parsed and unparsed",
				key,
			)
		}
	}
	if data := a.Cbor(); data != nil {
		return data, nil
	}
	tmpData := make(map[uint8][]byte, len(a.Unparsed)+2)
	for key, value := range a.Unparsed {
		tmpData[key] = value
	}
	if len(a.Payload) > 0 {
		tmpData[byronAddressAttrDerivationPath] = a.Payload
	}
	if a.Network != nil {
		networkRaw, err := cbor.Encode(a.Network)
		if err != nil {
			return nil, fmt.Errorf(
				"ByronAddressAttributes.MarshalCBOR: cbor encode: %w",
				err,
			)
		}
		tmpData[byronAddressAttrNetworkMagic] = networkRaw
	}
	return cbor.Encode(tmpData)
}

type AddressPayload interface {
	isAddressPayload()
}

type AddressPayloadKeyHash struct {
	Hash AddrKeyHash
}

func (AddressPayloadKeyHash) isAddressPayload() {}

type AddressPayloadScriptHash struct {
	Hash ScriptHash
}

func (AddressPayloadScriptHash) isAddressPayload() {}

type AddressPayloadPointer struct {
	Slot      uint64
	TxIndex   uint64
	CertIndex uint64
}

func (AddressPayloadPointer) isAddressPayload() {}

// Bounds on the three components of a pointer address, from cardano-ledger's
// Ptr, which is "Ptr !SlotNo32 !TxIx !CertIx" over "newtype SlotNo32 = SlotNo32
// Word32", "newtype TxIx = TxIx Word16" and "newtype CertIx = CertIx Word16"
// (libs/cardano-ledger-core/src/Cardano/Ledger/Credential.hs). The components
// are not the same width: the slot is 32 bits and both indices are 16.
const (
	addressPointerSlotMax  = uint64(math.MaxUint32)
	addressPointerIndexMax = uint64(math.MaxUint16)

	// Maximum number of 7-bit groups each component may occupy under decodePtr.
	// decodeVariableLengthWord32 and decodeVariableLengthWord16 accept at most
	// five and three groups respectively and fail with "too many bytes." on a
	// sixth or fourth
	// (libs/cardano-ledger-core/src/Cardano/Ledger/Address.hs).
	addressPointerSlotGroups  = 5
	addressPointerIndexGroups = 3
)

// ErrAddressPointerOutOfRange reports a pointer address whose slot, transaction
// index or certificate index is wider than cardano-ledger's Ptr allows. It is
// returned by CheckAddressPointerInRange, not by decoding, because every era
// below decoder version 9 accepts such a pointer in normalized form.
var ErrAddressPointerOutOfRange = errors.New(
	"invalid pointer address: component out of range",
)

// readAddressPointerVarUint reads one big-endian 7-bit variable-length natural,
// stopping after the first byte whose continuation bit is clear, and reports how
// many groups it consumed. It mirrors decode7BitVarLength in cardano-ledger,
// including the silent wrap of its accumulator: decodeVariableLengthWord64 is
// "fix (decode7BitVarLength name buf) 0", so it has no group cap and an
// encoding past ten groups shifts its leading groups away. A lenient decode has
// to reproduce that wrapped value rather than reject it, because the chain
// already accepted whatever the reference produced.
func readAddressPointerVarUint(
	data []byte,
	offset int,
) (uint64, int, int, error) {
	var ret uint64
	groups := 0
	for offset < len(data) {
		byt := data[offset]
		offset++
		groups++
		ret = (ret << 7) | uint64(byt&0x7F)
		if (byt & 0x80) == 0 {
			return ret, offset, groups, nil
		}
	}
	return 0, offset, groups, io.ErrUnexpectedEOF
}

// decode reads a StakePointer from the bytes following an address's payment
// credential. It returns the number of bytes consumed and the name of the first
// component that decodePtr would have rejected, which is empty when decodePtr
// would have accepted the encoding.
//
// The decode itself is always lenient, reproducing decodePtrLenient: the
// components are read as wrapping Word64s and then passed through
// mkPtrNormalized, which clamps all three to zero when any one of them does not
// fit its Ptr field. Only decoder version 9 onward substitutes decodePtr, so its
// narrower rule is reported here and applied by CheckAddressPointerInRange at
// the era's own decoder.
func (a *AddressPayloadPointer) decode(data []byte) (int, string, error) {
	var offset int
	var outOfRange string
	read := func(name string, maxGroups int, maxValue uint64) (uint64, error) {
		val, next, groups, err := readAddressPointerVarUint(data, offset)
		offset = next
		if err != nil {
			return 0, err
		}
		// decodePtr caps the group count and, in the final group only, requires
		// the spare high bits of the first byte to be clear. That check admits
		// exactly the first-group values that keep the result inside the
		// component's width, so a group cap plus one range test reproduces it.
		// Below the cap no wrap is possible, so the range test reads a value
		// the reference computed the same way.
		if outOfRange == "" && (groups > maxGroups || val > maxValue) {
			outOfRange = name
		}
		return val, nil
	}
	slot, err := read("slot", addressPointerSlotGroups, addressPointerSlotMax)
	if err != nil {
		return 0, "", fmt.Errorf("AddressPayloadPointer.decode: read: %w", err)
	}
	txIndex, err := read(
		"transaction index",
		addressPointerIndexGroups,
		addressPointerIndexMax,
	)
	if err != nil {
		return 0, "", fmt.Errorf("AddressPayloadPointer.decode: read: %w", err)
	}
	certIndex, err := read(
		"certificate index",
		addressPointerIndexGroups,
		addressPointerIndexMax,
	)
	if err != nil {
		return 0, "", fmt.Errorf("AddressPayloadPointer.decode: read: %w", err)
	}
	if slot > addressPointerSlotMax ||
		txIndex > addressPointerIndexMax ||
		certIndex > addressPointerIndexMax {
		// mkPtrNormalized clamps every component to zero when any one of them
		// does not fit, because the result is a dangling pointer regardless.
		slot, txIndex, certIndex = 0, 0, 0
	}
	a.Slot, a.TxIndex, a.CertIndex = slot, txIndex, certIndex
	return offset, outOfRange, nil
}

func (a AddressPayloadPointer) encode() []byte {
	writeVarUint := func(dst []byte, val uint64) int {
		var tmp [10]byte
		i := len(tmp) - 1
		tmp[i] = byte(val & 0x7F)
		val /= 128
		for val > 0 {
			i--
			//nolint:gosec // masked to 7 bits, always fits byte
			tmp[i] = byte((val & 0x7F) | 0x80)
			val /= 128
		}
		return copy(dst, tmp[i:])
	}
	ret := make([]byte, 0, 30)
	ret = ret[:cap(ret)]
	offset := writeVarUint(ret, a.Slot)
	offset += writeVarUint(ret[offset:], a.TxIndex)
	offset += writeVarUint(ret[offset:], a.CertIndex)
	return ret[:offset]
}
