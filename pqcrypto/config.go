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

	once   sync.Once
	params *VRFParams
}

// Active reports whether post-quantum validation is on. It is safe to call
// on a nil Config.
func (c *Config) Active() bool {
	return c != nil && c.Enabled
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
	return err == nil && obj.Alg != AlgSum6KESFNDSA512
}

// IsSignaturePublicKeyObject reports whether b is a well-formed public key
// object of a signature scheme.
func IsSignaturePublicKeyObject(b []byte) bool {
	obj, err := DecodeAs(b, KindPublicKey)
	return err == nil && obj.Alg != AlgLaV128FS
}
