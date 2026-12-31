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

package pqcrypto

import (
	"errors"
	"sync"

	"github.com/blinklabs-io/gouroboros/kes"
)

// ErrNotEnabled is returned when a post-quantum object appears on a network
// that has not enabled post-quantum cryptography.
var ErrNotEnabled = errors.New(
	"pqcrypto: post-quantum objects are not enabled on this network",
)

// ErrLegacyRejected is returned when a classical Ed25519, Byron bootstrap,
// Ed25519 KES or ECVRF value appears on a network that has enabled
// post-quantum cryptography.
var ErrLegacyRejected = errors.New(
	"pqcrypto: classical cryptography is rejected on this network",
)

// Config is the per-network post-quantum setting. A nil *Config, or one with
// Enabled false, leaves a network on classical cryptography exactly as
// before. With Enabled true, validation accepts only pqcrypto objects.
//
// A Config is shared by reference and must not be copied after first use,
// because it memoizes the LaV public setup expanded from VRFSeed.
type Config struct {
	// Enabled turns post-quantum validation on.
	Enabled bool
	// VRFSeed is the seed of the LaV public setup every VRF key on the
	// network shares. A network fixes it in genesis.
	VRFSeed [VRFSeedSize]byte
	// KES names the KES scheme every header on the network is signed with.
	// The zero value selects AlgSum6KESFNDSA512.
	KES AlgID

	// OpCertReuse selects the operational certificate reuse header form: the
	// issuer is a pool key hash, and the certificate's cold key and signature
	// travel only in the header that introduces the certificate on a chain.
	// It has effect only while Enabled is true.
	OpCertReuse bool

	// PlutusBuiltins is the network's switch for the CIP-0206 prototype
	// Plutus builtins verifyMlDsaSignature and verifySlhDsaSignature, which
	// no released ledger language or protocol version exposes. It opens them
	// to PlutusV3 and PlutusV4 scripts. It is a network rule that every
	// node must agree on, because it changes which scripts are valid, and
	// it has effect only while Enabled is true.
	PlutusBuiltins bool

	once   sync.Once
	params *VRFParams
}

// Active reports whether post-quantum validation is on. It is safe to call
// on a nil Config.
func (c *Config) Active() bool {
	return c != nil && c.Enabled
}

// KESAlgorithm returns the identifier of the KES signature objects the
// network accepts. It is safe to call on a nil Config.
func (c *Config) KESAlgorithm() AlgID {
	if c == nil || c.KES == 0 {
		return AlgSum6KESFNDSA512
	}
	return c.KES
}

// KESScheme returns the KES scheme the network selects.
func (c *Config) KESScheme() kes.SumScheme {
	scheme, _ := KESSchemeOf(c.KESAlgorithm())
	return scheme
}

// OpCertReuseActive reports whether headers use the operational certificate
// reuse form. It is safe to call on a nil Config.
func (c *Config) OpCertReuseActive() bool {
	return c.Active() && c.OpCertReuse
}

// PlutusBuiltinsActive reports whether Plutus scripts may use the CIP-0206
// prototype builtins. It is safe to call on a nil Config.
func (c *Config) PlutusBuiltinsActive() bool {
	return c.Active() && c.PlutusBuiltins
}

// VRFParams returns the LaV public setup for VRFSeed, expanding it on first
// use. It returns nil for a nil Config.
func (c *Config) VRFParams() *VRFParams {
	if c == nil {
		return nil
	}
	c.once.Do(func() { c.params = NewVRFParams(c.VRFSeed) })
	return c.params
}

// IsObject reports whether b is a well-formed versioned object of any kind.
func IsObject(b []byte) bool {
	_, err := Decode(b)
	return err == nil
}

// IsSignatureObject reports whether b is a well-formed signature object of
// a signature scheme: any pqcrypto signature that is not a KES signature.
func IsSignatureObject(b []byte) bool {
	obj, err := DecodeAs(b, KindSignature)
	if err != nil {
		return false
	}
	_, isKES := KESSchemeOf(obj.Alg)
	return !isKES
}

// IsSignaturePublicKeyObject reports whether b is a well-formed public key
// object of a signature scheme.
func IsSignaturePublicKeyObject(b []byte) bool {
	obj, err := DecodeAs(b, KindPublicKey)
	return err == nil && obj.Alg != AlgLaV128FS
}
