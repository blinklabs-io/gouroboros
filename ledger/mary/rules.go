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

package mary

import (
	"errors"
	"math"
	"math/big"

	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
)

const (
	maxTransactionOutputValueSize = 4000
)

var utxoValidationRuleDescriptors = []common.UtxoValidationRuleDescriptor{
	{Id: common.UtxoValidationRuleMetadata, Validator: UtxoValidateMetadata},
	{
		Id:        common.UtxoValidationRuleRequiredVKeyWitnesses,
		Validator: UtxoValidateRequiredVKeyWitnesses,
	},
	{
		Id:        common.UtxoValidationRuleSignatures,
		Validator: UtxoValidateSignatures,
	},
	{
		Id:        common.UtxoValidationRuleProtocolParameterUpdates,
		Validator: UtxoValidateProtocolParameterUpdates,
	},
	{
		Id:        common.UtxoValidationRuleOutsideValidityInterval,
		Validator: UtxoValidateOutsideValidityIntervalUtxo,
	},
	{
		Id:        common.UtxoValidationRuleInputSetEmpty,
		Validator: UtxoValidateInputSetEmptyUtxo,
	},
	{
		Id:        common.UtxoValidationRuleNoDuplicateInputs,
		Validator: UtxoValidateNoDuplicateInputs,
	},
	{
		Id:        common.UtxoValidationRuleFeeTooSmall,
		Validator: UtxoValidateFeeTooSmallUtxo,
	},
	{
		Id:        common.UtxoValidationRuleBadInputs,
		Validator: UtxoValidateBadInputsUtxo,
	},
	{
		Id:        common.UtxoValidationRuleScriptWitnesses,
		Validator: UtxoValidateScriptWitnesses,
	},
	{
		Id:        common.UtxoValidationRuleWrongNetwork,
		Validator: UtxoValidateWrongNetwork,
	},
	{
		Id:        common.UtxoValidationRuleWrongNetworkWithdrawal,
		Validator: UtxoValidateWrongNetworkWithdrawal,
	},
	{
		Id:        common.UtxoValidationRuleValueNotConserved,
		Validator: UtxoValidateValueNotConservedUtxo,
	},
	{
		Id:        common.UtxoValidationRuleOutputTooSmall,
		Validator: UtxoValidateOutputTooSmallUtxo,
	},
	{
		Id:        common.UtxoValidationRuleOutputTooBig,
		Validator: UtxoValidateOutputTooBigUtxo,
	},
	{
		Id:        common.UtxoValidationRuleOutputBootAddrAttrsTooBig,
		Validator: UtxoValidateOutputBootAddrAttrsTooBig,
	},
	{
		Id:        common.UtxoValidationRuleMaxTxSize,
		Validator: UtxoValidateMaxTxSizeUtxo,
	},
	{
		Id:        common.UtxoValidationRuleNativeScripts,
		Validator: UtxoValidateNativeScripts,
	},
	{
		Id:        common.UtxoValidationRuleDelegation,
		Validator: UtxoValidateDelegation,
	},
	{
		Id:        common.UtxoValidationRuleMIRGenesisQuorum,
		Validator: UtxoValidateMIRGenesisQuorum,
	},
	{
		Id:        common.UtxoValidationRuleWithdrawals,
		Validator: UtxoValidateWithdrawals,
	},
	{
		Id:        common.UtxoValidationRulePoolCertificates,
		Validator: UtxoValidatePoolCertificates,
	},
}

// UtxoValidationRuleDescriptors returns the authoritative ordered rule
// descriptors. The returned slice is a defensive copy and may be modified by
// callers without changing package state.
func UtxoValidationRuleDescriptors() []common.UtxoValidationRuleDescriptor {
	return append(
		[]common.UtxoValidationRuleDescriptor(nil),
		utxoValidationRuleDescriptors...,
	)
}

// UtxoValidationRules is initialized from the authoritative descriptors. It
// remains mutable for compatibility; mutations are not reflected by
// UtxoValidationRuleDescriptors.
var UtxoValidationRules = common.MustUtxoValidationRulesFromDescriptors(
	utxoValidationRuleDescriptors,
)

func UtxoValidateRequiredVKeyWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateRequiredVKeyWitnesses(tx, slot, ls, pp)
}

func UtxoValidateProtocolParameterUpdates(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateProtocolParameterUpdates(tx, slot, ls, pp)
}

// UtxoValidateOutputTooBigUtxo ensures that transaction output values are not too large
func UtxoValidateOutputTooBigUtxo(
	tx common.Transaction,
	slot uint64,
	_ common.LedgerState,
	_ common.ProtocolParameters,
) error {
	badOutputs := []common.TransactionOutput{}
	for _, txOutput := range tx.Outputs() {
		tmpOutput, ok := txOutput.(*MaryTransactionOutput)
		if !ok {
			return errors.New("transaction output is not expected type")
		}
		outputValSize, err := tmpOutput.OutputAmount.LedgerSerializedSize()
		if err != nil {
			return err
		}
		if outputValSize <= maxTransactionOutputValueSize {
			continue
		}
		badOutputs = append(badOutputs, tmpOutput)
	}
	if len(badOutputs) == 0 {
		return nil
	}
	return OutputTooBigUtxoError{
		Outputs: badOutputs,
	}
}

func UtxoValidateOutsideValidityIntervalUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return allegra.UtxoValidateOutsideValidityIntervalUtxo(tx, slot, ls, pp)
}

func UtxoValidateInputSetEmptyUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateInputSetEmptyUtxo(tx, slot, ls, pp)
}

// UtxoValidateScriptWitnesses checks that every required script is provided.
func UtxoValidateScriptWitnesses(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateScriptWitnesses(tx, slot, ls, pp)
}

func UtxoValidateNoDuplicateInputs(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateNoDuplicateInputs(tx, slot, ls, pp)
}

func UtxoValidateFeeTooSmallUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	minFee, err := MinFeeTx(tx, pp)
	if err != nil {
		return err
	}
	minFeeBigInt := new(big.Int).SetUint64(minFee)
	fee := tx.Fee()
	if fee == nil {
		fee = new(big.Int)
	}
	if fee.Cmp(minFeeBigInt) >= 0 {
		return nil
	}
	return shelley.FeeTooSmallUtxoError{
		Provided: fee,
		Min:      minFeeBigInt,
	}
}

func UtxoValidateBadInputsUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateBadInputsUtxo(tx, slot, ls, pp)
}

func UtxoValidateWrongNetwork(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateWrongNetwork(tx, slot, ls, pp)
}

func UtxoValidateWrongNetworkWithdrawal(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateWrongNetworkWithdrawal(tx, slot, ls, pp)
}

func UtxoValidateValueNotConservedUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*MaryProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	// Calculate consumed value
	// consumed = value from input(s) + withdrawals + refunds
	consumedValue := new(big.Int)
	for _, tmpInput := range tx.Inputs() {
		tmpUtxo, err := ls.UtxoById(tmpInput)
		// Ignore errors fetching the UTxO and exclude it from calculations
		if err != nil {
			continue
		}
		if amount := tmpUtxo.Output.Amount(); amount != nil {
			consumedValue.Add(consumedValue, amount)
		}
	}
	for _, tmpWithdrawalAmount := range tx.Withdrawals() {
		if tmpWithdrawalAmount != nil {
			consumedValue.Add(consumedValue, tmpWithdrawalAmount)
		}
	}
	seenPoolRegistrations := make(map[common.PoolKeyHash]struct{})
	type stakeCredentialKey struct {
		credType uint
		hash     string
	}
	keyForCredential := func(cred common.Credential) stakeCredentialKey {
		return stakeCredentialKey{
			credType: cred.CredType,
			hash:     string(cred.Credential[:]),
		}
	}
	stakeRegistered := make(map[stakeCredentialKey]bool)
	stakeDeposits := make(map[stakeCredentialKey]uint64)
	for _, cert := range tx.Certificates() {
		switch tmpCert := cert.(type) {
		case *common.StakeDeregistrationCertificate:
			cred := tmpCert.StakeCredential
			key := keyForCredential(cred)
			registered, ok := stakeRegistered[key]
			if !ok {
				registered = ls.IsStakeCredentialRegistered(cred)
				if registered {
					deposit, err := common.StakeCredentialDepositOrDefault(
						ls,
						cred,
						uint64(tmpPparams.KeyDeposit),
					)
					if err != nil {
						return err
					}
					stakeDeposits[key] = deposit
				}
			}
			if registered {
				consumedValue.Add(
					consumedValue,
					new(big.Int).SetUint64(stakeDeposits[key]),
				)
				// Only a registration earlier in this transaction is used up by
				// its deregistration. A credential registered before the
				// transaction is refunded its recorded deposit every time it
				// is deregistered (shelleyTotalRefundsTxCerts). The certificate
				// rules reject a repeated deregistration in a transaction they
				// check.
				delete(stakeRegistered, key)
				delete(stakeDeposits, key)
			}
		case *common.StakeRegistrationCertificate:
			key := keyForCredential(tmpCert.StakeCredential)
			stakeRegistered[key] = true
			stakeDeposits[key] = uint64(tmpPparams.KeyDeposit)
			// Note: PoolRetirementCertificate does NOT refund the deposit as part of the transaction.
			// Pool deposits are refunded to the reward account at the end of the retiring epoch.
		}
	}
	// Calculate produced value
	// produced = value from output(s) + fee + deposits
	producedValue := new(big.Int)
	for _, tmpOutput := range tx.Outputs() {
		if amount := tmpOutput.Amount(); amount != nil {
			producedValue.Add(producedValue, amount)
		}
	}
	if fee := tx.Fee(); fee != nil {
		producedValue.Add(producedValue, fee)
	}
	for _, cert := range tx.Certificates() {
		switch tmpCert := cert.(type) {
		case *common.PoolRegistrationCertificate:
			operator := common.Blake2b224(tmpCert.Operator)
			if _, seen := seenPoolRegistrations[operator]; seen {
				continue
			}
			seenPoolRegistrations[operator] = struct{}{}
			depositDue, err := common.PoolRegistrationDepositDue(
				ls, slot, operator,
			)
			if err != nil {
				return err
			}
			if depositDue {
				producedValue.Add(producedValue, new(big.Int).SetUint64(uint64(tmpPparams.PoolDeposit)))
			}
		case *common.StakeRegistrationCertificate:
			producedValue.Add(producedValue, new(big.Int).SetUint64(uint64(tmpPparams.KeyDeposit)))
		}
	}
	if consumedValue.Cmp(producedValue) != 0 {
		return shelley.ValueNotConservedUtxoError{
			Consumed: consumedValue,
			Produced: producedValue,
		}
	}

	// Multi-asset value conservation check
	// For each policy and asset: consumed + minted == produced
	type assetKey struct {
		policy common.Blake2b224
		asset  string
	}

	consumedAssets := make(map[assetKey]*big.Int)
	producedAssets := make(map[assetKey]*big.Int)

	// Collect consumed multi-assets from inputs
	for _, tmpInput := range tx.Inputs() {
		tmpUtxo, err := ls.UtxoById(tmpInput)
		if err != nil {
			continue
		}
		if assets := tmpUtxo.Output.Assets(); assets != nil {
			assets.RangeUnordered(func(
				policy common.Blake2b224,
				assetName []byte,
				amount common.MultiAssetTypeOutput,
			) bool {
				if amount == nil {
					return true
				}
				key := assetKey{policy: policy, asset: string(assetName)}
				if consumedAssets[key] == nil {
					consumedAssets[key] = new(big.Int)
				}
				consumedAssets[key].Add(consumedAssets[key], amount)
				return true
			})
		}
	}

	// Add minted/burned assets to consumed (positive for mint, negative for burn)
	if mint := tx.AssetMint(); mint != nil {
		mint.RangeUnordered(func(
			policy common.Blake2b224,
			assetName []byte,
			amount common.MultiAssetTypeOutput,
		) bool {
			if amount == nil {
				return true
			}
			key := assetKey{policy: policy, asset: string(assetName)}
			if consumedAssets[key] == nil {
				consumedAssets[key] = new(big.Int)
			}
			consumedAssets[key].Add(consumedAssets[key], amount)
			return true
		})
	}

	// Collect produced multi-assets from outputs
	for _, tmpOutput := range tx.Outputs() {
		if assets := tmpOutput.Assets(); assets != nil {
			assets.RangeUnordered(func(
				policy common.Blake2b224,
				assetName []byte,
				amount common.MultiAssetTypeOutput,
			) bool {
				if amount == nil {
					return true
				}
				key := assetKey{policy: policy, asset: string(assetName)}
				if producedAssets[key] == nil {
					producedAssets[key] = new(big.Int)
				}
				producedAssets[key].Add(producedAssets[key], amount)
				return true
			})
		}
	}

	// Check that all consumed assets match produced assets without building
	// an intermediate union set of keys.
	zero := new(big.Int)
	for key, consumed := range consumedAssets {
		produced := producedAssets[key]
		if produced == nil {
			produced = zero
		}
		if consumed.Cmp(produced) != 0 {
			return shelley.ValueNotConservedUtxoError{
				Consumed: consumed,
				Produced: produced,
			}
		}
		delete(producedAssets, key)
	}
	for _, produced := range producedAssets {
		if produced.Cmp(zero) != 0 {
			return shelley.ValueNotConservedUtxoError{
				Consumed: zero,
				Produced: produced,
			}
		}
	}

	return nil
}

// UtxoValidateOutputTooSmallUtxo rejects outputs whose value is pointwise less
// than the minimum coin. An output carrying a positive asset quantity is never
// pointwise less, so outputs without a positive asset quantity are compared on
// coin.
func UtxoValidateOutputTooSmallUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	// Checked here so that the wrong parameters are reported even when no
	// output reaches MinCoinTxOut.
	if _, ok := pp.(*MaryProtocolParameters); !ok {
		return errors.New("pparams are not expected type")
	}
	var badOutputs []common.TransactionOutput
	for _, tmpOutput := range tx.Outputs() {
		if outputHasPositiveAsset(tmpOutput) {
			continue
		}
		minCoin, err := MinCoinTxOut(tmpOutput, pp)
		if err != nil {
			return err
		}
		amount := tmpOutput.Amount()
		if amount == nil {
			amount = new(big.Int)
		}
		if amount.Cmp(new(big.Int).SetUint64(minCoin)) < 0 {
			badOutputs = append(badOutputs, tmpOutput)
		}
	}
	if len(badOutputs) == 0 {
		return nil
	}
	return shelley.OutputTooSmallUtxoError{
		Outputs: badOutputs,
	}
}

func outputHasPositiveAsset(output common.TransactionOutput) bool {
	assets := output.Assets()
	if assets == nil {
		return false
	}
	found := false
	assets.RangeUnordered(func(
		_ common.Blake2b224,
		_ []byte,
		quantity common.MultiAssetTypeOutput,
	) bool {
		found = quantity != nil && quantity.Sign() > 0
		return !found
	})
	return found
}

func UtxoValidateOutputBootAddrAttrsTooBig(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateOutputBootAddrAttrsTooBig(tx, slot, ls, pp)
}

func UtxoValidateMaxTxSizeUtxo(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	tmpPparams, ok := pp.(*MaryProtocolParameters)
	if !ok {
		return errors.New("pparams are not expected type")
	}
	txSize, sizeErr := common.TxSize(tx)
	if sizeErr != nil {
		return sizeErr
	}
	if uint(txSize) <= tmpPparams.MaxTxSize {
		return nil
	}
	return shelley.MaxTxSizeUtxoError{
		TxSize:    uint(txSize),
		MaxTxSize: tmpPparams.MaxTxSize,
	}
}

// MinFeeTx calculates the minimum required fee for a transaction based on
// protocol parameters and the transaction size measured by
// common.TxSizeForFee.
func MinFeeTx(
	tx common.Transaction,
	pparams common.ProtocolParameters,
) (uint64, error) {
	tmpPparams, ok := pparams.(*MaryProtocolParameters)
	if !ok {
		return 0, errors.New("pparams are not expected type")
	}
	txSize, err := common.TxSizeForFee(tx)
	if err != nil {
		return 0, err
	}
	minFee, err := common.CalculateMinFee(
		txSize,
		tmpPparams.MinFeeA,
		tmpPparams.MinFeeB,
	)
	if err != nil {
		return 0, err
	}
	return minFee, nil
}

// Mary prices an output by scaling minUTxOValue, the cost of a Shelley-sized
// entry, by the size of the output's value in 8-byte words. These are
// heap-word estimates and are not derived from the CBOR encoding.
//
// Reference: scaledMinDeposit in
// eras/mary/impl/src/Cardano/Ledger/Mary/TxOut.hs, and size and
// representationSize in eras/mary/impl/src/Cardano/Ledger/Mary/Value.hs.
const (
	// utxoEntrySizeWithoutVal is 6 + txoutLenNoVal(14) + txinLen(7). The
	// reference adds a coinSize of 0.
	utxoEntrySizeWithoutVal = 27
	// valueRepOverhead is repOverhead: 4 + adaWords(1) + numberMulAssets(1).
	valueRepOverhead = 6
	// wordLength is the word size the estimate is expressed in.
	wordLength = 8
	// policyIdSize is the ADDRHASH length used by representationSize.
	policyIdSize = 28
	// assetTripleSize is the abcRegion cost of one (policy, name, quantity)
	// triple.
	assetTripleSize = 12
)

// valueSize implements size for a Mary value with at least one asset, in
// 8-byte words. Zero quantities are not counted: the reference drops them
// when it decodes an output, so a value holding only zero quantities is
// ada only. It returns false for a value with no non-zero quantity.
func valueSize(
	assets *common.MultiAsset[common.MultiAssetTypeOutput],
) (uint64, bool) {
	if assets == nil {
		return 0, false
	}
	numAssets := 0
	policies := make(map[common.Blake2b224]struct{})
	assetNames := make(map[string]struct{})
	assets.RangeUnordered(func(
		policyId common.Blake2b224,
		name []byte,
		quantity common.MultiAssetTypeOutput,
	) bool {
		if quantity == nil || quantity.Sign() == 0 {
			return true
		}
		policies[policyId] = struct{}{}
		numAssets++
		assetNames[string(name)] = struct{}{}
		return true
	})
	if numAssets == 0 {
		return 0, false
	}
	nameBytes := 0
	for name := range assetNames {
		nameBytes += len(name)
	}
	repSize := numAssets*assetTripleSize +
		len(policies)*policyIdSize +
		nameBytes
	words := (repSize + wordLength - 1) / wordLength
	return uint64(words + valueRepOverhead), true // #nosec G115
}

// MinCoinTxOut calculates the minimum coin for a transaction output.
//
// An output without assets needs exactly minUTxOValue. An output with assets
// needs max(minUTxOValue, (minUTxOValue / 27) * (27 + size of its value)), with
// the division rounding down.
func MinCoinTxOut(
	txOut common.TransactionOutput,
	pparams common.ProtocolParameters,
) (uint64, error) {
	tmpPparams, ok := pparams.(*MaryProtocolParameters)
	if !ok {
		return 0, errors.New("pparams are not expected type")
	}
	minUtxoValue := uint64(tmpPparams.MinUtxoValue)
	size, hasAssets := valueSize(txOut.Assets())
	if !hasAssets {
		return minUtxoValue, nil
	}
	entrySize := utxoEntrySizeWithoutVal + size
	coinsPerWord := minUtxoValue / utxoEntrySizeWithoutVal
	if coinsPerWord > math.MaxUint64/entrySize {
		return 0, errors.New("minimum UTxO value overflow")
	}
	return max(minUtxoValue, coinsPerWord*entrySize), nil
}

func UtxoValidateMetadata(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateMetadata(tx, slot, ls, pp)
}

func UtxoValidateDelegation(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateDelegation(tx, slot, ls, pp)
}

// UtxoValidateSignatures verifies vkey and bootstrap signatures present in the transaction.
func UtxoValidateSignatures(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateSignatures(tx, slot, ls, pp)
}

// UtxoValidateNativeScripts evaluates native scripts in the transaction.
func UtxoValidateNativeScripts(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return allegra.UtxoValidateNativeScripts(tx, slot, ls, pp)
}

// UtxoValidateWithdrawals validates withdrawals against ledger state.
func UtxoValidateWithdrawals(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateWithdrawals(tx, slot, ls, pp)
}

// UtxoValidatePoolCertificates applies the Shelley POOL rule, which this era
// inherits unchanged.
//
// Reference: eras/mary/impl/src/Cardano/Ledger/Mary/Rules/Pool.hs declares
// only the EraRuleFailure and EraRuleEvent instances and reuses
// Shelley.poolTransition.
func UtxoValidatePoolCertificates(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidatePoolCertificates(tx, slot, ls, pp)
}

// UtxoValidateMIRGenesisQuorum ensures a move instantaneous rewards
// certificate is authorized by a quorum of the current genesis delegates
func UtxoValidateMIRGenesisQuorum(
	tx common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
) error {
	return shelley.UtxoValidateMIRGenesisQuorum(tx, slot, ls, pp)
}
