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

// Package byron provides Ouroboros BFT (Byzantine Fault Tolerant) consensus
// implementation for the Byron era.
//
// Byron uses a simpler consensus mechanism than Praos:
//   - Leader schedule is deterministic based on genesis delegates
//   - Uses Ed25519 signatures (not KES)
//   - No VRF for randomness
//   - Round-robin style slot leadership among delegates
package byron

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"time"

	ledgerbyron "github.com/blinklabs-io/gouroboros/ledger/byron"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// ByronConfig contains Byron-specific consensus configuration.
// Parameters should be loaded from Byron genesis configuration.
type ByronConfig struct {
	ProtocolMagic    uint32
	SlotsPerEpoch    uint64
	SlotDuration     time.Duration
	SecurityParam    uint64
	NumGenesisKeys   int
	GenesisKeyHashes [][]byte // Hashes of genesis delegate keys
	// GenesisDelegations maps each genesis verification-key hash to the
	// verification-key hash of its currently active block-signing delegate.
	// NewByronConfigFromGenesis initializes this from the genesis heavy
	// delegation certificates. Callers that track later Byron delegation
	// updates must replace entries with their active ledger view.
	GenesisDelegations map[common.Blake2b224]common.Blake2b224
	// GenesisDelegationEpochs records each heavy certificate's original omega.
	GenesisDelegationEpochs map[common.Blake2b224]uint64
	// PBFTSignatureThreshold is an optional ratio; zero values use the Byron
	// default of 22/100.
	PBFTSignatureThresholdNumerator   uint64
	PBFTSignatureThresholdDenominator uint64
	TxFeePolicy                       ByronTxFeePolicy
	// EndSlot is the first slot after Byron, the start of the next era,
	// taken from the era history once it is known. While it is nil every
	// slot is treated as a Byron slot.
	EndSlot *uint64
}

// ErrSlotAfterByron reports a slot at or past the end of the Byron era,
// whose epoch the Byron epoch length does not determine.
var ErrSlotAfterByron = errors.New("slot is after the Byron era")

// ByronTxFeePolicy contains the transaction fee policy parameters.
// Byron uses a linear fee formula: fee = (summand + multiplier * txSize) / 10^9
// The values are stored as integers scaled by 10^9 for precision.
type ByronTxFeePolicy struct {
	// Summand is the base fee component (scaled by 10^9)
	Summand int64
	// Multiplier is the per-byte fee component (scaled by 10^9)
	Multiplier int64
}

// ByronFeeDivisor is the divisor used in the Byron fee calculation.
// Fee values in genesis are scaled by this factor (10^9).
// The summand represents base fee in lovelace * 10^9.
// The multiplier represents per-byte fee in lovelace * 10^9.
const ByronFeeDivisor = 1_000_000_000 // 10^9

// CalculateMinFee calculates the minimum required fee for a Byron transaction
// of the given size in bytes. Returns the fee in lovelace, saturating at
// MaxUint64 when the exact fee cannot fit in uint64.
//
// The Byron fee formula is: fee = ceiling((summand + multiplier * txSize) / 10^9)
func (p *ByronTxFeePolicy) CalculateMinFee(txSizeBytes uint64) uint64 {
	if p.Summand == 0 && p.Multiplier == 0 {
		return 0 // No fee policy configured
	}

	// Reject negative policy fields - fee parameters should never be negative
	// This also avoids undefined behavior when negating math.MinInt64
	if p.Summand < 0 || p.Multiplier < 0 {
		return 0
	}

	high, low := bits.Mul64(uint64(p.Multiplier), txSizeBytes)
	var carry uint64
	low, carry = bits.Add64(low, uint64(p.Summand), 0)
	high += carry

	divisor := uint64(ByronFeeDivisor)
	if high >= divisor {
		return math.MaxUint64
	}
	fee, remainder := bits.Div64(high, low, divisor)
	if remainder != 0 && fee < math.MaxUint64 {
		fee++
	}
	return fee
}

// CalculateMinFee calculates the minimum required fee for a Byron transaction
// of the given size in bytes using this config's fee policy.
func (c *ByronConfig) CalculateMinFee(txSizeBytes uint64) uint64 {
	return c.TxFeePolicy.CalculateMinFee(txSizeBytes)
}

// SlotToEpoch converts a Byron slot number to an epoch number. It returns
// zero if the configured epoch length is zero or the slot is at or past
// EndSlot. Use SlotToEpochChecked to distinguish those errors from epoch
// zero.
func (c *ByronConfig) SlotToEpoch(slot uint64) uint64 {
	epoch, err := c.SlotToEpochChecked(slot)
	if err != nil {
		return 0
	}
	return epoch
}

// SlotToEpochChecked converts a Byron slot number to an epoch number. It
// returns ErrSlotAfterByron for a slot at or past EndSlot: later eras have
// other epoch lengths, so converting such a slot needs the era history.
func (c *ByronConfig) SlotToEpochChecked(slot uint64) (uint64, error) {
	if c.SlotsPerEpoch == 0 {
		return 0, errors.New("byron slots per epoch is zero")
	}
	if c.EndSlot != nil && slot >= *c.EndSlot {
		return 0, fmt.Errorf(
			"%w: slot %d, Byron ends at slot %d",
			ErrSlotAfterByron,
			slot,
			*c.EndSlot,
		)
	}
	return slot / c.SlotsPerEpoch, nil
}

// EpochFirstSlot returns the first slot of an epoch, or zero if the configured
// epoch length is zero or the result overflows. Use EpochFirstSlotChecked to
// distinguish those errors from epoch zero.
func (c *ByronConfig) EpochFirstSlot(epoch uint64) uint64 {
	slot, err := c.EpochFirstSlotChecked(epoch)
	if err != nil {
		return 0
	}
	return slot
}

// EpochFirstSlotChecked returns the first absolute slot of an epoch, or an
// error when the configured epoch length is zero or the result overflows.
func (c *ByronConfig) EpochFirstSlotChecked(epoch uint64) (uint64, error) {
	return ledgerbyron.SlotNumberFromEpochAndSlot(epoch, 0, c.SlotsPerEpoch)
}

// IsEpochBoundarySlot returns true if the slot is at an epoch boundary.
func (c *ByronConfig) IsEpochBoundarySlot(slot uint64) bool {
	if c.SlotsPerEpoch == 0 {
		return false
	}
	return slot%c.SlotsPerEpoch == 0
}

// SlotLeader returns the index and key hash of the expected slot leader for a given slot.
// Byron uses OBFT round-robin assignment: leader_index = slot % numDelegates.
// Returns the delegate index and key hash, or (-1, nil) if no delegates are configured.
func (c *ByronConfig) SlotLeader(slot uint64) (int, []byte) {
	if len(c.GenesisKeyHashes) == 0 {
		return -1, nil
	}
	// #nosec G115 -- len() is always non-negative and fits in int
	index := int(slot % uint64(len(c.GenesisKeyHashes)))
	return index, c.GenesisKeyHashes[index]
}

// NewByronConfigFromGenesis creates a ByronConfig from a ByronGenesis.
// This extracts and computes all necessary consensus parameters including:
//   - Protocol magic
//   - Slots per epoch (computed from security parameter K: 10 * K)
//   - Slot duration
//   - Security parameter (K)
//   - Genesis delegate key hashes (sorted for OBFT slot leader assignment)
func NewByronConfigFromGenesis(
	genesis *ledgerbyron.ByronGenesis,
) (ByronConfig, error) {
	if genesis.BlockVersionData.SlotDuration < 0 {
		return ByronConfig{}, fmt.Errorf(
			"invalid slot duration: %d (must be non-negative)",
			genesis.BlockVersionData.SlotDuration,
		)
	}
	maxSlotDurationMilliseconds := uint64(
		math.MaxInt64 / int64(time.Millisecond),
	)
	if uint64(
		genesis.BlockVersionData.SlotDuration,
	) > maxSlotDurationMilliseconds {
		return ByronConfig{}, fmt.Errorf(
			"invalid slot duration: %d milliseconds overflows time.Duration",
			genesis.BlockVersionData.SlotDuration,
		)
	}
	// Validate security parameter K
	if genesis.ProtocolConsts.K <= 0 {
		return ByronConfig{}, fmt.Errorf(
			"invalid security parameter K: %d (must be positive)",
			genesis.ProtocolConsts.K,
		)
	}
	if uint64(genesis.ProtocolConsts.K) > math.MaxUint64/10 {
		return ByronConfig{}, fmt.Errorf(
			"invalid security parameter K: %d overflows slots per epoch",
			genesis.ProtocolConsts.K,
		)
	}

	// Validate protocol magic fits in uint32
	// int64 cast: on 32-bit targets untyped math.MaxUint32 overflows int
	if genesis.ProtocolConsts.ProtocolMagic < 0 ||
		int64(genesis.ProtocolConsts.ProtocolMagic) > math.MaxUint32 {
		return ByronConfig{}, fmt.Errorf(
			"invalid protocol magic: %d (must be 0 to %d)",
			genesis.ProtocolConsts.ProtocolMagic,
			uint32(math.MaxUint32),
		)
	}
	// #nosec G115 -- ProtocolMagic is validated to fit in uint32 above
	protocolMagic := uint32(genesis.ProtocolConsts.ProtocolMagic)

	// Extract genesis delegate key hashes
	keyHashes, err := genesis.GenesisDelegateKeyHashes()
	if err != nil {
		return ByronConfig{}, fmt.Errorf(
			"NewByronConfigFromGenesis: genesis delegate key hashes: %w",
			err,
		)
	}

	// Convert to [][]byte for storage
	keyHashBytes := make([][]byte, len(keyHashes))
	for i, h := range keyHashes {
		keyHashBytes[i] = h.Bytes()
	}
	genesisDelegations := make(
		map[common.Blake2b224]common.Blake2b224,
		len(keyHashes),
	)
	genesisDelegationEpochs := make(
		map[common.Blake2b224]uint64,
		len(genesis.HeavyDelegation),
	)
	for _, hash := range keyHashes {
		genesisDelegations[hash] = hash
	}
	genesisValidator := NewHeaderValidator(ByronConfig{
		ProtocolMagic: protocolMagic,
	})
	genesisIssuers := make(map[common.Blake2b224]struct{}, len(keyHashes))
	for _, hash := range keyHashes {
		genesisIssuers[hash] = struct{}{}
	}
	heavyIssuers := make(
		map[common.Blake2b224]struct{},
		len(genesis.HeavyDelegation),
	)
	for genesisHashHex := range genesis.HeavyDelegation {
		genesisHashBytes, err := hex.DecodeString(genesisHashHex)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"decode genesis delegation key hash %q: %w",
				genesisHashHex,
				err,
			)
		}
		if len(genesisHashBytes) != common.Blake2b224Size {
			return ByronConfig{}, fmt.Errorf(
				"invalid genesis delegation key hash length for %q: got %d, expected %d",
				genesisHashHex,
				len(genesisHashBytes),
				common.Blake2b224Size,
			)
		}
		heavyIssuers[common.NewBlake2b224(genesisHashBytes)] = struct{}{}
	}
	for genesisHashHex, delegation := range genesis.HeavyDelegation {
		genesisHashBytes, err := hex.DecodeString(genesisHashHex)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"decode genesis delegation key hash %q: %w",
				genesisHashHex,
				err,
			)
		}
		if len(genesisHashBytes) != common.Blake2b224Size {
			return ByronConfig{}, fmt.Errorf(
				"invalid genesis delegation key hash length for %q: got %d, expected %d",
				genesisHashHex,
				len(genesisHashBytes),
				common.Blake2b224Size,
			)
		}
		genesisHash := common.NewBlake2b224(genesisHashBytes)
		if _, allowed := genesisIssuers[genesisHash]; !allowed {
			return ByronConfig{}, fmt.Errorf(
				"genesis heavy delegation issuer %s is not a boot stakeholder",
				genesisHash.String(),
			)
		}
		issuerKey, err := base64.StdEncoding.DecodeString(delegation.IssuerPk)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"decode issuer verification key for genesis key %s: %w",
				genesisHashHex,
				err,
			)
		}
		issuerHash, err := PBFTVerificationKeyHash(issuerKey)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"derive issuer verification key hash for genesis key %s: %w",
				genesisHashHex,
				err,
			)
		}
		if !bytes.Equal(issuerHash.Bytes(), genesisHashBytes) {
			return ByronConfig{}, fmt.Errorf(
				"issuer verification key hash mismatch for genesis key %s: got %s",
				genesisHashHex,
				issuerHash.String(),
			)
		}
		delegateKey, err := base64.StdEncoding.DecodeString(
			delegation.DelegatePk,
		)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"decode delegate verification key for genesis key %s: %w",
				genesisHashHex,
				err,
			)
		}
		delegateHash, err := PBFTVerificationKeyHash(delegateKey)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"derive delegate verification key hash for genesis key %s: %w",
				genesisHashHex,
				err,
			)
		}
		if _, isIssuer := heavyIssuers[delegateHash]; isIssuer {
			return ByronConfig{}, fmt.Errorf(
				"invalid Byron genesis heavy-certificate graph: "+
					"delegate %s is also an issuer",
				delegateHash.String(),
			)
		}
		if delegation.Omega < 0 || delegation.Omega > 1 {
			return ByronConfig{}, fmt.Errorf(
				"invalid genesis delegation omega for key %s: %d (expected 0 or 1)",
				genesisHashHex,
				delegation.Omega,
			)
		}
		certificateSignature, err := hex.DecodeString(delegation.Cert)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"decode delegation certificate signature for genesis key %s: %w",
				genesisHashHex,
				err,
			)
		}
		// The genesis file carries omega as a JSON number, so it never had
		// a wire encoding to preserve; encoding it here is correct.
		omegaCbor, err := ledgerbyron.EncodeDelegationEpoch(
			uint64(delegation.Omega),
		)
		if err != nil {
			return ByronConfig{}, fmt.Errorf(
				"encode delegation omega for genesis key %s: %w",
				genesisHashHex,
				err,
			)
		}
		if err := genesisValidator.validateDelegationCertSignature(
			issuerKey,
			delegateKey,
			certificateSignature,
			omegaCbor,
		); err != nil {
			return ByronConfig{}, fmt.Errorf(
				"validate delegation certificate for genesis key %s: %w",
				genesisHashHex,
				err,
			)
		}
		genesisDelegations[genesisHash] = delegateHash
		genesisDelegationEpochs[genesisHash] = uint64(delegation.Omega)
	}

	// Byron slots per epoch = 10 * K (security parameter)
	// This is the standard Byron formula
	// #nosec G115 -- K is validated to be non-negative above
	k := uint64(genesis.ProtocolConsts.K)
	slotsPerEpoch := 10 * k
	initialDelegationState, err := NewPBFTDelegationState(ByronConfig{
		ProtocolMagic:           protocolMagic,
		SecurityParam:           k,
		GenesisKeyHashes:        keyHashBytes,
		GenesisDelegations:      genesisDelegations,
		GenesisDelegationEpochs: genesisDelegationEpochs,
	})
	if err != nil {
		return ByronConfig{}, fmt.Errorf(
			"build Byron genesis delegation state: %w",
			err,
		)
	}
	activeGenesisDelegations := initialDelegationState.ActiveDelegations()

	// Slot duration is in milliseconds in the genesis file
	slotDuration := time.Duration(
		genesis.BlockVersionData.SlotDuration,
	) * time.Millisecond

	// Extract fee policy
	feePolicy := ByronTxFeePolicy{
		Summand:    genesis.BlockVersionData.TxFeePolicy.Summand,
		Multiplier: genesis.BlockVersionData.TxFeePolicy.Multiplier,
	}

	return ByronConfig{
		ProtocolMagic:           protocolMagic,
		SlotsPerEpoch:           slotsPerEpoch,
		SlotDuration:            slotDuration,
		SecurityParam:           k,
		NumGenesisKeys:          len(keyHashes),
		GenesisKeyHashes:        keyHashBytes,
		GenesisDelegations:      activeGenesisDelegations,
		GenesisDelegationEpochs: genesisDelegationEpochs,
		TxFeePolicy:             feePolicy,
	}, nil
}
