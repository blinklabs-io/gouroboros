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

package script

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"sync"

	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
)

// Era transaction type values avoid importing the ledger era packages here.
const (
	eraIdAlonzo = 4
	eraIdConway = 6
)

type ScriptContext interface {
	isScriptContext()
	ToPlutusData() (data.PlutusData, error)
}

type ScriptContextV1V2 struct {
	TxInfo  TxInfo
	Purpose ScriptPurpose
}

func (ScriptContextV1V2) isScriptContext() {}

func (s ScriptContextV1V2) ToPlutusData() (data.PlutusData, error) {
	txInfo, err := s.TxInfo.ToPlutusData()
	if err != nil {
		return nil, fmt.Errorf("ScriptContextV1V2.ToPlutusData: tx info: %w", err)
	}
	return data.NewConstr(
		0,
		txInfo,
		WithWrappedTransactionId{
			s.Purpose,
		}.ToPlutusData(),
	), nil
}

func NewScriptContextV1V2(
	txInfo TxInfo,
	purpose ScriptPurpose,
) ScriptContext {
	return ScriptContextV1V2{
		TxInfo:  txInfo,
		Purpose: purpose,
	}
}

type ScriptContextV3 struct {
	TxInfo     TxInfo
	Redeemer   Redeemer
	ScriptInfo ScriptInfo
}

func (ScriptContextV3) isScriptContext() {}

func (s ScriptContextV3) ToPlutusData() (data.PlutusData, error) {
	txInfo, err := s.TxInfo.ToPlutusData()
	if err != nil {
		return nil, fmt.Errorf("ScriptContextV3.ToPlutusData: tx info: %w", err)
	}
	scriptInfo, err := s.ScriptInfo.ToPlutusData()
	if err != nil {
		return nil, fmt.Errorf(
			"ScriptContextV3.ToPlutusData: script info: %w",
			err,
		)
	}
	return data.NewConstr(
		0,
		txInfo,
		s.Redeemer.ToPlutusData(),
		scriptInfo,
	), nil
}

func NewScriptContextV3(
	txInfo TxInfo,
	redeemer Redeemer,
	purpose ScriptPurpose,
) ScriptContext {
	// Normalize the redeemer here rather than trusting every caller to do
	// it. Decode preserves each container's definite/indefinite-length
	// choice so a decoded value re-encodes to its original bytes, but
	// cardano-ledger carries no such fidelity into script-visible data: it
	// rebuilds those values, which is equivalent to the package default
	// encoding. A redeemer handed to a script straight from the wire can
	// therefore serialise to different bytes than the reference
	// implementation produces for the same semantic value, and a script
	// that hashes or compares SerialiseData output -- a one-shot mint
	// checking an asset name against blake2b_256 of its seed TxOutRef, for
	// example -- then diverges from the rest of the network. The redeemers
	// map inside TxInfo is normalized where it is built; this covers the
	// copy the V3 context carries alongside it.
	redeemer.Data = data.NormalizeShared(redeemer.Data)
	return ScriptContextV3{
		TxInfo:     txInfo,
		Redeemer:   redeemer,
		ScriptInfo: purpose.ToScriptInfo(),
	}
}

type TxInfo interface {
	isTxInfo()
	ToPlutusData() (data.PlutusData, error)
}

// CachedTxInfo is a TxInfo whose PlutusData conversion is computed once and
// shared by every script context built from it. A transaction's TxInfo is the
// same for each of its redeemers; only the purpose differs, so building the
// contexts from one CachedTxInfo converts the TxInfo once per transaction
// rather than once per redeemer. The returned PlutusData must be treated as
// read-only. It is safe for concurrent use.
type CachedTxInfo struct {
	inner TxInfo
	once  sync.Once
	data  data.PlutusData
	err   error
}

func (*CachedTxInfo) isTxInfo() {}

// NewCachedTxInfo wraps txInfo so that its ToPlutusData conversion runs at
// most once. Wrapping an already cached TxInfo returns it unchanged.
func NewCachedTxInfo(txInfo TxInfo) *CachedTxInfo {
	if cached, ok := txInfo.(*CachedTxInfo); ok {
		return cached
	}
	return &CachedTxInfo{inner: txInfo}
}

// Unwrap returns the TxInfo being cached.
func (c *CachedTxInfo) Unwrap() TxInfo {
	return c.inner
}

func (c *CachedTxInfo) ToPlutusData() (data.PlutusData, error) {
	c.once.Do(func() {
		c.data, c.err = c.inner.ToPlutusData()
	})
	return c.data, c.err
}

type TxInfoV1 struct {
	Inputs       []ResolvedInput
	Outputs      []lcommon.TransactionOutput
	Fee          *big.Int
	Mint         lcommon.MultiAsset[lcommon.MultiAssetTypeMint]
	Certificates []lcommon.Certificate
	Withdrawals  Pairs[*lcommon.Address, *big.Int]
	ValidRange   TimeRange
	Signatories  []lcommon.Blake2b224
	Data         KeyValuePairs[lcommon.Blake2b256, data.PlutusData]
	Redeemers    KeyValuePairs[ScriptPurpose, Redeemer]
	Id           lcommon.Blake2b256
	// Deprecated: ProtocolMajor has no effect. The txInfoMint rendering matches
	// cardano-ledger at every protocol version, so nothing reads this field. It
	// is retained only so existing callers that assign it keep compiling, and
	// will be removed in a future release.
	ProtocolMajor uint
}

func (TxInfoV1) isTxInfo() {}

// mintWithZeroAda renders txInfoMint for PlutusV1/V2 as cardano-ledger does:
// transMintValue m = transCoinToValue zero <> transMultiAsset m. That prepends a
// zero-lovelace ada entry ({"":{"":0}}), even when nothing is minted.
//
// This applies at every protocol version. cardano-ledger's transMintValue takes
// no protocol version and has no branch, and Alonzo, Babbage and Conway all
// route their V1/V2 txInfo through that one function. Gating it on PV10 made
// every pre-Plomin script that inspects txInfoMint see a mint field one entry
// short, so its execution cost diverged from the node that produced the block.
//
// PlutusV3 differs: Conway defines its own transMintValue as
// PV3.UnsafeMintValue . PV1.getValue . transMultiAsset, dropping the ada entry
// because V3 uses the MintValue representation. TxInfoV3 therefore keeps
// t.Mint.ToPlutusData().
func mintWithZeroAda(
	mint lcommon.MultiAsset[lcommon.MultiAssetTypeMint],
) data.PlutusData {
	mintData := mint.ToPlutusData()
	mintMap, ok := mintData.(*data.Map)
	if !ok {
		return mintData
	}
	adaEntry := [2]data.PlutusData{
		data.NewByteString(nil),
		data.NewMap([][2]data.PlutusData{
			{data.NewByteString(nil), data.NewInteger(big.NewInt(0))},
		}),
	}
	pairs := make([][2]data.PlutusData, 0, 1+len(mintMap.Pairs()))
	pairs = append(pairs, adaEntry)
	pairs = append(pairs, mintMap.Pairs()...)
	return data.NewMap(pairs)
}

// ToPlutusData converts the TxInfo to PlutusData. The conversion cannot fail
// for this type; the error is part of the TxInfo interface.
func (t TxInfoV1) ToPlutusData() (data.PlutusData, error) {
	return t.plutusData(), nil
}

func (t TxInfoV1) plutusData() data.PlutusData {
	tmpDataItems := make([]data.PlutusData, len(t.Data))
	for i, item := range t.Data {
		tmpDataItems[i] = data.NewConstr(
			0,
			item.Key.ToPlutusData(),
			item.Value,
		)
	}
	return data.NewConstr(
		0,
		WithOptionDatum{
			WithZeroAdaAsset{
				WithWrappedTransactionId{
					t.Inputs,
				},
			},
		}.ToPlutusData(),
		WithOptionDatum{
			WithZeroAdaAsset{
				t.Outputs,
			},
		}.ToPlutusData(),
		WithZeroAdaAsset{
			Value{
				CoinBigInt: t.Fee,
			},
		}.ToPlutusData(),
		mintWithZeroAda(t.Mint),
		WithPartialCertificates{
			t.Certificates,
		}.ToPlutusData(),
		WithWrappedStakeCredential{
			t.Withdrawals,
		}.ToPlutusData(),
		t.ValidRange.ToPlutusData(),
		toPlutusData(t.Signatories),
		data.NewList(
			tmpDataItems...,
		),
		data.NewConstr(
			0,
			data.NewByteString(t.Id.Bytes()),
		),
	)
}

// NewTxInfoV1FromTransaction builds a Plutus V1 TxInfo. strictValidityUpperBound
// selects the era-dependent encoding of a finite validity-interval upper bound:
// pass true in the Conway era or later (EXCLUSIVE upper bound in all cases) and
// false in Alonzo/Babbage (CLOSED upper bound for an upper-only interval). See
// the TimeRange.strictUpperBound documentation and cardano-ledger#3043.
func NewTxInfoV1FromTransaction(
	slotState lcommon.SlotState,
	tx lcommon.Transaction,
	resolvedInputs []lcommon.Utxo,
	strictValidityUpperBound bool,
	protocolVersionMajor uint,
) (TxInfoV1, error) {
	if err := CheckPlutusV1V3Features(tx); err != nil {
		return TxInfoV1{}, fmt.Errorf(
			"NewTxInfoV1FromTransaction: check plutus v1 v3 features: %w",
			err,
		)
	}
	validityRange, err := validityRangeInfo(
		slotState,
		tx,
		strictValidityUpperBound,
	)
	if err != nil {
		return TxInfoV1{}, fmt.Errorf(
			"NewTxInfoV1FromTransaction: validity range info: %w",
			err,
		)
	}
	assetMint := tx.AssetMint()
	if assetMint == nil {
		assetMint = &lcommon.MultiAsset[lcommon.MultiAssetTypeMint]{}
	}
	inputs := SortInputs(tx.Inputs())
	withdrawals := withdrawalsInfo(tx.Withdrawals())
	plutusWithdrawals := plutusV1V2WithdrawalsInfo(tx.Withdrawals())
	witnessDatums := buildWitnessDatums(tx.Witnesses())
	certs := tx.Certificates()
	redeemers, err := redeemersInfo(
		tx.Witnesses(),
		scriptPurposeBuilder(
			resolvedInputs,
			inputs,
			*assetMint,
			certs,
			withdrawals,
			nil,
			nil,
			witnessDatums,
			protocolVersionMajor,
		),
	)
	if err != nil {
		return TxInfoV1{}, fmt.Errorf(
			"NewTxInfoV1FromTransaction: redeemers info: %w",
			err,
		)
	}
	tmpData := dataInfo(tx.Witnesses())
	filterByron := tx.Type() == eraIdAlonzo
	contextInputs, err := contextInputsForPlutus(
		expandInputs(inputs, resolvedInputs), filterByron,
	)
	if err != nil {
		return TxInfoV1{}, fmt.Errorf(
			"NewTxInfoV1FromTransaction: context inputs for plutus: %w",
			err,
		)
	}
	if tx.Type() > eraIdAlonzo {
		_, err = contextInputsForPlutus(
			expandInputs(SortInputs(tx.ReferenceInputs()), resolvedInputs),
			false,
		)
		if err != nil {
			return TxInfoV1{}, fmt.Errorf(
				"NewTxInfoV1FromTransaction: context inputs for plutus: %w",
				err,
			)
		}
	}
	contextOutputs, err := contextOutputsForPlutus(tx.Outputs(), filterByron)
	if err != nil {
		return TxInfoV1{}, fmt.Errorf(
			"NewTxInfoV1FromTransaction: context outputs for plutus: %w",
			err,
		)
	}
	ret := TxInfoV1{
		Inputs:       contextInputs,
		Outputs:      contextOutputs,
		Fee:          tx.Fee(),
		Mint:         *assetMint,
		ValidRange:   validityRange,
		Certificates: certs,
		Withdrawals:  plutusWithdrawals.ToPairs(),
		Signatories:  signatoriesInfo(tx.RequiredSigners()),
		Redeemers:    redeemers,
		Data:         tmpData,
		Id:           tx.Id(),
	}
	return ret, nil
}

// StrictValidityUpperBoundForTransaction reports whether the transaction's
// era uses an exclusive upper validity bound in Plutus script contexts.
func StrictValidityUpperBoundForTransaction(tx lcommon.Transaction) bool {
	return tx.Type() >= eraIdConway
}

type TxInfoV2 struct {
	Inputs          []ResolvedInput
	ReferenceInputs []ResolvedInput
	Outputs         []lcommon.TransactionOutput
	Fee             *big.Int
	Mint            lcommon.MultiAsset[lcommon.MultiAssetTypeMint]
	Certificates    []lcommon.Certificate
	Withdrawals     KeyValuePairs[*lcommon.Address, *big.Int]
	ValidRange      TimeRange
	Signatories     []lcommon.Blake2b224
	Redeemers       KeyValuePairs[ScriptPurpose, Redeemer]
	Data            KeyValuePairs[lcommon.Blake2b256, data.PlutusData]
	Id              lcommon.Blake2b256
	// Deprecated: ProtocolMajor has no effect. The txInfoMint rendering matches
	// cardano-ledger at every protocol version, so nothing reads this field. It
	// is retained only so existing callers that assign it keep compiling, and
	// will be removed in a future release.
	ProtocolMajor uint
}

func (TxInfoV2) isTxInfo() {}

// ToPlutusData converts the TxInfo to PlutusData. The conversion cannot fail
// for this type; the error is part of the TxInfo interface.
func (t TxInfoV2) ToPlutusData() (data.PlutusData, error) {
	return t.plutusData(), nil
}

func (t TxInfoV2) plutusData() data.PlutusData {
	return data.NewConstr(
		0,
		WithZeroAdaAsset{
			WithWrappedTransactionId{
				t.Inputs,
			},
		}.ToPlutusData(),
		WithZeroAdaAsset{
			WithWrappedTransactionId{
				t.ReferenceInputs,
			},
		}.ToPlutusData(),
		WithZeroAdaAsset{
			t.Outputs,
		}.ToPlutusData(),
		WithZeroAdaAsset{
			Value{
				CoinBigInt: t.Fee,
			},
		}.ToPlutusData(),
		mintWithZeroAda(t.Mint),
		WithPartialCertificates{
			t.Certificates,
		}.ToPlutusData(),
		WithWrappedStakeCredential{
			t.Withdrawals,
		}.ToPlutusData(),
		t.ValidRange.ToPlutusData(),
		toPlutusData(t.Signatories),
		WithWrappedTransactionId{
			t.Redeemers,
		}.ToPlutusData(),
		t.Data.ToPlutusData(),
		data.NewConstr(
			0,
			data.NewByteString(t.Id.Bytes()),
		),
	)
}

// NewTxInfoV2FromTransaction builds a Plutus V2 TxInfo. strictValidityUpperBound
// selects the era-dependent encoding of a finite validity-interval upper bound:
// pass true in the Conway era or later (EXCLUSIVE upper bound in all cases) and
// false in Babbage (CLOSED upper bound for an upper-only interval). See the
// TimeRange.strictUpperBound documentation and cardano-ledger#3043.
func NewTxInfoV2FromTransaction(
	slotState lcommon.SlotState,
	tx lcommon.Transaction,
	resolvedInputs []lcommon.Utxo,
	strictValidityUpperBound bool,
	protocolVersionMajor uint,
) (TxInfoV2, error) {
	if err := CheckPlutusV1V3Features(tx); err != nil {
		return TxInfoV2{}, fmt.Errorf(
			"NewTxInfoV2FromTransaction: check plutus v1 v3 features: %w",
			err,
		)
	}
	validityRange, err := validityRangeInfo(
		slotState,
		tx,
		strictValidityUpperBound,
	)
	if err != nil {
		return TxInfoV2{}, fmt.Errorf(
			"NewTxInfoV2FromTransaction: validity range info: %w",
			err,
		)
	}
	assetMint := tx.AssetMint()
	if assetMint == nil {
		assetMint = &lcommon.MultiAsset[lcommon.MultiAssetTypeMint]{}
	}
	inputs := SortInputs(tx.Inputs())
	withdrawals := withdrawalsInfo(tx.Withdrawals())
	plutusWithdrawals := plutusV1V2WithdrawalsInfo(tx.Withdrawals())
	witnessDatums := buildWitnessDatums(tx.Witnesses())
	certs := tx.Certificates()
	redeemers, err := redeemersInfo(
		tx.Witnesses(),
		scriptPurposeBuilder(
			resolvedInputs,
			inputs,
			*assetMint,
			certs,
			withdrawals,
			nil, // votes
			nil, // proposalProcedures
			witnessDatums,
			protocolVersionMajor,
		),
	)
	if err != nil {
		return TxInfoV2{}, fmt.Errorf(
			"NewTxInfoV2FromTransaction: redeemers info: %w",
			err,
		)
	}
	tmpData := dataInfo(tx.Witnesses())
	contextInputs, err := contextInputsForPlutus(
		expandInputs(inputs, resolvedInputs), false,
	)
	if err != nil {
		return TxInfoV2{}, fmt.Errorf(
			"NewTxInfoV2FromTransaction: context inputs for plutus: %w",
			err,
		)
	}
	contextReferenceInputs, err := contextInputsForPlutus(
		expandInputs(SortInputs(tx.ReferenceInputs()), resolvedInputs), false,
	)
	if err != nil {
		return TxInfoV2{}, fmt.Errorf(
			"NewTxInfoV2FromTransaction: context inputs for plutus: %w",
			err,
		)
	}
	contextOutputs, err := contextOutputsForPlutus(tx.Outputs(), false)
	if err != nil {
		return TxInfoV2{}, fmt.Errorf(
			"NewTxInfoV2FromTransaction: context outputs for plutus: %w",
			err,
		)
	}
	ret := TxInfoV2{
		Inputs:          contextInputs,
		ReferenceInputs: contextReferenceInputs,
		Outputs:         contextOutputs,
		Fee:             tx.Fee(),
		Mint:            *assetMint,
		ValidRange:      validityRange,
		Certificates:    certs,
		Withdrawals:     plutusWithdrawals,
		Signatories:     signatoriesInfo(tx.RequiredSigners()),
		Redeemers:       redeemers,
		Data:            tmpData,
		Id:              tx.Id(),
	}
	return ret, nil
}

type TxInfoV3 struct {
	Inputs                []ResolvedInput
	ReferenceInputs       []ResolvedInput
	Outputs               []lcommon.TransactionOutput
	Fee                   *big.Int
	Mint                  lcommon.MultiAsset[lcommon.MultiAssetTypeMint]
	Certificates          []lcommon.Certificate
	Withdrawals           KeyValuePairs[*lcommon.Address, *big.Int]
	ValidRange            TimeRange
	Signatories           []lcommon.Blake2b224
	Redeemers             KeyValuePairs[ScriptPurpose, Redeemer]
	Data                  KeyValuePairs[lcommon.Blake2b256, data.PlutusData]
	Id                    lcommon.Blake2b256
	Votes                 KeyValuePairs[*lcommon.Voter, KeyValuePairs[*lcommon.GovActionId, lcommon.VotingProcedure]]
	ProposalProcedures    []lcommon.ProposalProcedure
	CurrentTreasuryAmount Option[*big.Int]
	TreasuryDonation      Option[*big.Int]
	ProtocolVersionMajor  uint
}

func (TxInfoV3) isTxInfo() {}

func (t TxInfoV3) ToPlutusData() (data.PlutusData, error) {
	redeemers, err := redeemersToPlutusData(t.Redeemers)
	if err != nil {
		return nil, fmt.Errorf("TxInfoV3.ToPlutusData: redeemers: %w", err)
	}
	proposals := make([]data.PlutusData, len(t.ProposalProcedures))
	for i, proposal := range t.ProposalProcedures {
		proposals[i], err = proposal.ToPlutusData()
		if err != nil {
			return nil, fmt.Errorf(
				"TxInfoV3.ToPlutusData: proposal procedure %d: %w",
				i,
				err,
			)
		}
	}
	return data.NewConstr(
		0,
		toPlutusData(t.Inputs),
		toPlutusData(t.ReferenceInputs),
		toPlutusData(t.Outputs),
		toPlutusData(t.Fee),
		t.Mint.ToPlutusData(),
		certificatesToPlutusData(t.Certificates, t.ProtocolVersionMajor),
		toPlutusData(t.Withdrawals),
		t.ValidRange.ToPlutusData(),
		toPlutusData(t.Signatories),
		redeemers,
		t.Data.ToPlutusData(),
		data.NewByteString(t.Id.Bytes()),
		t.Votes.ToPlutusData(),
		data.NewList(proposals...),
		t.CurrentTreasuryAmount.ToPlutusData(),
		t.TreasuryDonation.ToPlutusData(),
	), nil
}

// redeemersToPlutusData encodes the redeemers map. A purpose that cannot be
// converted, such as a proposal carrying an unrepresentable cost model, is
// reported rather than replaced.
func redeemersToPlutusData(
	redeemers KeyValuePairs[ScriptPurpose, Redeemer],
) (data.PlutusData, error) {
	pairs := make([][2]data.PlutusData, len(redeemers))
	for i, item := range redeemers {
		key, err := item.Key.ToPlutusData()
		if err != nil {
			return nil, fmt.Errorf("redeemer %d purpose: %w", i, err)
		}
		pairs[i] = [2]data.PlutusData{key, item.Value.ToPlutusData()}
	}
	return data.NewMap(pairs), nil
}

func NewTxInfoV3FromTransaction(
	slotState lcommon.SlotState,
	tx lcommon.Transaction,
	resolvedInputs []lcommon.Utxo,
	protocolVersionMajor uint,
) (TxInfoV3, error) {
	if err := CheckPlutusV1V3Features(tx); err != nil {
		return TxInfoV3{}, fmt.Errorf(
			"NewTxInfoV3FromTransaction: check plutus v1 v3 features: %w",
			err,
		)
	}
	major := protocolVersionMajor
	// Plutus V3 only exists in the Conway era and later, where cardano-ledger
	// always uses an EXCLUSIVE (strict) validity-interval upper bound.
	validityRange, err := validityRangeInfo(slotState, tx, true)
	if err != nil {
		return TxInfoV3{}, fmt.Errorf(
			"NewTxInfoV3FromTransaction: validity range info: %w",
			err,
		)
	}
	assetMint := tx.AssetMint()
	if assetMint == nil {
		assetMint = &lcommon.MultiAsset[lcommon.MultiAssetTypeMint]{}
	}
	inputs := SortInputs(tx.Inputs())
	withdrawals := withdrawalsInfo(tx.Withdrawals())
	votes := votingInfo(tx.VotingProcedures())
	proposalProcedures := tx.ProposalProcedures()
	for i, proposal := range proposalProcedures {
		if _, err := proposal.ToPlutusData(); err != nil {
			return TxInfoV3{}, fmt.Errorf("proposal procedure %d: %w", i, err)
		}
	}
	witnessDatums := buildWitnessDatums(tx.Witnesses())
	redeemers, err := redeemersInfo(
		tx.Witnesses(),
		scriptPurposeBuilder(
			resolvedInputs,
			inputs,
			*assetMint,
			tx.Certificates(),
			withdrawals,
			votes,
			proposalProcedures,
			witnessDatums,
			major,
		),
	)
	if err != nil {
		return TxInfoV3{}, fmt.Errorf(
			"NewTxInfoV3FromTransaction: redeemers info: %w",
			err,
		)
	}
	tmpData := dataInfo(tx.Witnesses())
	contextInputs, err := contextInputsForPlutus(
		expandInputs(inputs, resolvedInputs), false,
	)
	if err != nil {
		return TxInfoV3{}, fmt.Errorf(
			"NewTxInfoV3FromTransaction: context inputs for plutus: %w",
			err,
		)
	}
	contextReferenceInputs, err := contextInputsForPlutus(
		expandInputs(SortInputs(tx.ReferenceInputs()), resolvedInputs), false,
	)
	if err != nil {
		return TxInfoV3{}, fmt.Errorf(
			"NewTxInfoV3FromTransaction: context inputs for plutus: %w",
			err,
		)
	}
	contextOutputs, err := contextOutputsForPlutus(tx.Outputs(), false)
	if err != nil {
		return TxInfoV3{}, fmt.Errorf(
			"NewTxInfoV3FromTransaction: context outputs for plutus: %w",
			err,
		)
	}
	ret := TxInfoV3{
		Inputs:               contextInputs,
		ReferenceInputs:      contextReferenceInputs,
		Outputs:              contextOutputs,
		Fee:                  tx.Fee(),
		Mint:                 *assetMint,
		ValidRange:           validityRange,
		Certificates:         tx.Certificates(),
		Withdrawals:          withdrawals,
		Signatories:          signatoriesInfo(tx.RequiredSigners()),
		Redeemers:            redeemers,
		Data:                 tmpData,
		Id:                   tx.Id(),
		Votes:                votes,
		ProposalProcedures:   proposalProcedures,
		ProtocolVersionMajor: major,
	}
	if lcommon.TransactionCurrentTreasuryValuePresent(tx) {
		amt := tx.CurrentTreasuryValue()
		ret.CurrentTreasuryAmount.Value = amt
	}
	if amt := tx.Donation(); amt != nil && amt.Sign() > 0 {
		ret.TreasuryDonation.Value = amt
	}
	return ret, nil
}

// ValidatePlutusV3ReferenceInputs applies the PV11+ Plutus V3 restriction to
// the language that actually executes, rather than to every script available
// through a witness or reference input.
func ValidatePlutusV3ReferenceInputs(
	tx lcommon.Transaction,
	protocolVersionMajor uint,
) error {
	if tx == nil || protocolVersionMajor < lcommon.ProtocolVersionVanRossem {
		return nil
	}
	inputs := make(map[transactionInputKey]struct{}, len(tx.Inputs()))
	for _, input := range tx.Inputs() {
		inputs[transactionInputKey{txID: input.Id(), index: input.Index()}] = struct{}{}
	}
	for _, input := range tx.ReferenceInputs() {
		key := transactionInputKey{txID: input.Id(), index: input.Index()}
		if _, exists := inputs[key]; exists {
			return fmt.Errorf(
				"plutus V3 reference input %s is also a regular input",
				input.String(),
			)
		}
	}
	return nil
}

type transactionInputKey struct {
	txID  lcommon.Blake2b256
	index uint32
}

type TimeRange struct {
	lowerBound        uint64
	upperBound        uint64
	lowerBoundPresent bool
	upperBoundPresent bool
	// strictUpperBound selects cardano-ledger's ERA-DEPENDENT encoding of a
	// finite validity-interval upper bound (invalidHereafter).
	//
	// Conway and later eras (Conway.transValidityInterval, cardano-ledger#3043)
	// always use `strictUpperBound` — an EXCLUSIVE upper bound — for a finite
	// upper bound, whether or not a lower bound is present:
	//   UpperBound (Finite t) False
	//
	// Pre-Conway eras (Alonzo/Babbage transVITime) use `PV1.to` for an
	// upper-only interval, which is a CLOSED/INCLUSIVE upper bound
	//   UpperBound (Finite t) True
	// but already use `strictUpperBound` (exclusive) when BOTH bounds are
	// present. cardano-ledger#3043 could not change this pre-Conway behavior
	// because it would alter historical on-chain script validation, so the
	// corrected exclusive bound was gated to the Conway era.
	//
	// Set strictUpperBound = true when building a Plutus context in the Conway
	// era or later, false for Alonzo/Babbage. Plutus V3 only exists in Conway
	// and later, so V3 contexts always set this true.
	strictUpperBound bool
}

func (t TimeRange) ToPlutusData() data.PlutusData {
	bound := func(
		value uint64,
		present bool,
		isLower bool,
		closed bool,
	) data.PlutusData {
		if present {
			return data.NewConstr(
				0,
				data.NewConstr(
					1,
					data.NewInteger(
						new(big.Int).SetUint64(value),
					),
				),
				toPlutusData(closed),
			)
		} else {
			var constrType uint64
			if !isLower {
				constrType = 2
			}
			return data.NewConstr(
				0,
				data.NewConstr(constrType),
				// NOTE: Infinite bounds are always exclusive, by convention.
				toPlutusData(true),
			)
		}
	}
	return data.NewConstr(
		0,
		bound(
			t.lowerBound,
			t.lowerBoundPresent,
			true,
			true,
		),
		bound(
			t.upperBound,
			t.upperBoundPresent,
			false,
			// Closure of a finite upper bound, matching cardano-ledger's
			// ERA-DEPENDENT translation (see the strictUpperBound field):
			//   - both bounds present (lowerBoundPresent): EXCLUSIVE (false)
			//     in every era (transVITime / transValidityInterval both use
			//     strictUpperBound for a two-sided interval).
			//   - upper-only interval (no lower bound): EXCLUSIVE (false) in
			//     Conway and later (Conway.transValidityInterval,
			//     cardano-ledger#3043), INCLUSIVE (true) in Alonzo/Babbage
			//     (transVITime uses PV1.to).
			// i.e. closed iff it is an upper-only, pre-Conway interval.
			!t.lowerBoundPresent && !t.strictUpperBound,
		),
	)
}

// SortInputs returns a sorted, deduplicated copy of the given inputs, ordered
// by (TxId, Index) in ascending byte order. This matches the canonical
// ordering required by the Cardano ledger spec for redeemer index mapping.
func SortInputs(inputs []lcommon.TransactionInput) []lcommon.TransactionInput {
	ret := make([]lcommon.TransactionInput, len(inputs))
	copy(ret, inputs)
	slices.SortFunc(
		ret,
		func(a, b lcommon.TransactionInput) int {
			// Compare TX ID
			x := bytes.Compare(a.Id().Bytes(), b.Id().Bytes())
			if x != 0 {
				return x
			}
			// Compare index
			if a.Index() < b.Index() {
				return -1
			} else if a.Index() > b.Index() {
				return 1
			}
			return 0
		},
	)
	if len(ret) < 2 {
		return ret
	}
	unique := 1
	for _, input := range ret[1:] {
		previous := ret[unique-1]
		if input.Id() == previous.Id() && input.Index() == previous.Index() {
			continue
		}
		ret[unique] = input
		unique++
	}
	return ret[:unique]
}

func expandInputs(
	inputs []lcommon.TransactionInput,
	resolvedInputs []lcommon.Utxo,
) []ResolvedInput {
	ret := make([]ResolvedInput, len(inputs))
	for i, input := range inputs {
		for _, resolvedInput := range resolvedInputs {
			// ResolvedInput.Equals compares by (TxId, Index) directly rather
			// than formatting both sides through String(): this loop is
			// O(inputs x resolvedInputs) per transaction.
			if ResolvedInput(resolvedInput).Equals(input) {
				ret[i] = ResolvedInput(resolvedInput)
				break
			}
		}
	}
	return ret
}

var errByronTxOutInPlutusContext = errors.New(
	"cannot represent a Byron TxOut in Plutus context",
)

func contextInputsForPlutus(
	inputs []ResolvedInput,
	filterByron bool,
) ([]ResolvedInput, error) {
	ret := make([]ResolvedInput, 0, len(inputs))
	for _, input := range inputs {
		if input.Output != nil &&
			input.Output.Address().Type() == lcommon.AddressTypeByron {
			if filterByron {
				continue
			}
			return nil, errByronTxOutInPlutusContext
		}
		ret = append(ret, input)
	}
	return ret, nil
}

func contextOutputsForPlutus(
	outputs []lcommon.TransactionOutput,
	filterByron bool,
) ([]lcommon.TransactionOutput, error) {
	ret := make([]lcommon.TransactionOutput, 0, len(outputs))
	for _, output := range outputs {
		if output != nil &&
			output.Address().Type() == lcommon.AddressTypeByron {
			if filterByron {
				continue
			}
			return nil, errByronTxOutInPlutusContext
		}
		ret = append(ret, output)
	}
	return ret, nil
}

func sortedRedeemerKeys(
	redeemers lcommon.TransactionWitnessRedeemers,
) []lcommon.RedeemerKey {
	if redeemers == nil {
		return []lcommon.RedeemerKey{}
	}
	ret := make([]lcommon.RedeemerKey, 0)
	for key := range redeemers.Iter() {
		ret = append(ret, key)
	}
	slices.SortFunc(ret, func(a, b lcommon.RedeemerKey) int {
		if a.Tag != b.Tag {
			return cmp.Compare(a.Tag, b.Tag)
		}
		return cmp.Compare(a.Index, b.Index)
	})
	return ret
}

func validityRangeInfo(
	slotState lcommon.SlotState,
	tx lcommon.Transaction,
	strictValidityUpperBound bool,
) (TimeRange, error) {
	var ret TimeRange
	ret.strictUpperBound = strictValidityUpperBound
	startSlot, lowerBoundPresent := lcommon.TransactionValidityIntervalLowerBound(
		tx,
	)
	endSlot, upperBoundPresent := lcommon.TransactionValidityIntervalUpperBound(
		tx,
	)
	ret.lowerBoundPresent = lowerBoundPresent
	ret.upperBoundPresent = upperBoundPresent
	if ret.lowerBoundPresent {
		startTime, err := slotState.SlotToTime(startSlot)
		if err != nil {
			return ret, fmt.Errorf("validityRangeInfo: slot to time: %w", err)
		}
		ret.lowerBound = uint64(startTime.UnixMilli()) // nolint:gosec
	}
	if ret.upperBoundPresent {
		endTime, err := slotState.SlotToTime(endSlot)
		if err != nil {
			return ret, fmt.Errorf("validityRangeInfo: slot to time: %w", err)
		}
		ret.upperBound = uint64(endTime.UnixMilli()) // nolint:gosec
	}
	return ret, nil
}

func withdrawalsInfo(
	withdrawals map[*lcommon.Address]*big.Int,
) KeyValuePairs[*lcommon.Address, *big.Int] {
	return withdrawalsInfoInOrder(
		withdrawals,
		SortWithdrawalAddresses(withdrawals),
	)
}

func plutusV1V2WithdrawalsInfo(
	withdrawals map[*lcommon.Address]*big.Int,
) KeyValuePairs[*lcommon.Address, *big.Int] {
	sorted := make([]*lcommon.Address, 0, len(withdrawals))
	for address := range withdrawals {
		sorted = append(sorted, address)
	}
	slices.SortFunc(sorted, func(a, b *lcommon.Address) int {
		aCredential, _ := a.StakeCredential()
		bCredential, _ := b.StakeCredential()
		if c := cmp.Compare(aCredential.CredType, bCredential.CredType); c != 0 {
			return c
		}
		return bytes.Compare(
			aCredential.Credential[:],
			bCredential.Credential[:],
		)
	})
	return withdrawalsInfoInOrder(withdrawals, sorted)
}

func withdrawalsInfoInOrder(
	withdrawals map[*lcommon.Address]*big.Int,
	sorted []*lcommon.Address,
) KeyValuePairs[*lcommon.Address, *big.Int] {
	ret := make(KeyValuePairs[*lcommon.Address, *big.Int], 0, len(withdrawals))
	for _, addr := range sorted {
		ret = append(ret, KeyValuePair[*lcommon.Address, *big.Int]{
			Key:   addr,
			Value: withdrawals[addr],
		})
	}
	return ret
}

func dataInfo(
	witnessSet lcommon.TransactionWitnessSet,
) KeyValuePairs[lcommon.DatumHash, data.PlutusData] {
	var ret KeyValuePairs[lcommon.DatumHash, data.PlutusData]
	if witnessSet == nil {
		return ret
	}
	// Deduplicate by datum hash - same hash means same datum
	seen := make(map[lcommon.DatumHash]struct{})
	for _, datum := range witnessSet.PlutusData() {
		hash := datum.Hash()
		if _, found := seen[hash]; found {
			continue // Skip duplicates
		}
		seen[hash] = struct{}{}
		ret = append(
			ret,
			KeyValuePair[lcommon.DatumHash, data.PlutusData]{
				Key: hash,
				// Normalize: cardano-ledger rebuilds every script-visible value, so a
				// script always observes the encoding the Plutus encoder writes, never
				// the definite/indefinite-length choice this transaction was built
				// with. serialiseData exposes the difference.
				Value: data.NormalizeShared(datum.Data),
			},
		)
	}
	// Sort by datum hash
	slices.SortFunc(
		ret,
		func(a, b KeyValuePair[lcommon.DatumHash, data.PlutusData]) int {
			return bytes.Compare(a.Key.Bytes(), b.Key.Bytes())
		},
	)
	return ret
}

func buildWitnessDatums(
	witnessSet lcommon.TransactionWitnessSet,
) map[lcommon.Blake2b256]*lcommon.Datum {
	witnessDatums := make(map[lcommon.Blake2b256]*lcommon.Datum)
	if witnessSet == nil {
		return witnessDatums
	}
	plutusData := witnessSet.PlutusData()
	for i := range plutusData {
		datum := plutusData[i]
		witnessDatums[datum.Hash()] = &datum
	}
	return witnessDatums
}

func redeemersInfo(
	witnessSet lcommon.TransactionWitnessSet,
	toScriptPurpose toScriptPurposeFunc,
) (KeyValuePairs[ScriptPurpose, Redeemer], error) {
	if witnessSet == nil {
		return KeyValuePairs[ScriptPurpose, Redeemer]{}, nil
	}
	redeemers := witnessSet.Redeemers()
	if redeemers == nil {
		return KeyValuePairs[ScriptPurpose, Redeemer]{}, nil
	}
	redeemerKeys := sortedRedeemerKeys(redeemers)
	ret := make(KeyValuePairs[ScriptPurpose, Redeemer], 0, len(redeemerKeys))
	for _, key := range redeemerKeys {
		redeemerValue := redeemers.Value(uint(key.Index), key.Tag)
		purpose, err := toScriptPurpose(key)
		if err != nil {
			return nil, fmt.Errorf("redeemersInfo: to script purpose: %w", err)
		}
		ret = append(
			ret,
			KeyValuePair[ScriptPurpose, Redeemer]{
				Key: purpose,
				Value: Redeemer{
					Tag:     key.Tag,
					Index:   key.Index,
					Data:    data.NormalizeShared(redeemerValue.Data.Data),
					ExUnits: redeemerValue.ExUnits,
				},
			},
		)
	}
	return ret, nil
}

// signatoriesInfo renders txInfoSignatories. cardano-ledger holds
// reqSignerHashesTxBodyG as Set (KeyHash 'Witness) and translates it with
// transTxBodyReqSignerHashes = transKeyHash <$> Set.toList, which both sorts
// and deduplicates. Every era and every Plutus language version routes through
// that one function, so a transaction body that repeats a required signer
// still yields a single signatory. Emitting the repeat makes a validator that
// walks txInfoSignatories execute more reductions than the block producer's
// evaluator charged for, so its execution units exceed the declared budget and
// a canonical block is rejected.
func signatoriesInfo(
	requiredSigners []lcommon.Blake2b224,
) []lcommon.Blake2b224 {
	tmp := make([]lcommon.Blake2b224, len(requiredSigners))
	copy(tmp, requiredSigners)
	slices.SortFunc(
		tmp,
		func(a, b lcommon.Blake2b224) int {
			return bytes.Compare(a.Bytes(), b.Bytes())
		},
	)
	return slices.CompactFunc(
		tmp,
		func(a, b lcommon.Blake2b224) bool {
			return bytes.Equal(a.Bytes(), b.Bytes())
		},
	)
}

// VotingProceduresToPlutusData encodes voting procedures as the script
// context's votes map, with voters and governance action ids in the
// reference ledger's order.
func VotingProceduresToPlutusData(
	votingProcedures lcommon.VotingProcedures,
) data.PlutusData {
	return votingInfo(votingProcedures).ToPlutusData()
}

func votingInfo(
	votingProcedures lcommon.VotingProcedures,
) KeyValuePairs[*lcommon.Voter, KeyValuePairs[*lcommon.GovActionId, lcommon.VotingProcedure]] {
	ret := make(
		KeyValuePairs[*lcommon.Voter, KeyValuePairs[*lcommon.GovActionId, lcommon.VotingProcedure]],
		0,
		len(votingProcedures),
	)
	for voter, voterData := range votingProcedures {
		voterPairs := make(
			KeyValuePairs[*lcommon.GovActionId, lcommon.VotingProcedure],
			0,
			len(votingProcedures),
		)
		for govActionId, votingProcedure := range voterData {
			voterPairs = append(
				voterPairs,
				KeyValuePair[*lcommon.GovActionId, lcommon.VotingProcedure]{
					Key:   govActionId,
					Value: votingProcedure,
				},
			)
		}
		// Sort voter pairs by gov action ID
		slices.SortFunc(
			voterPairs,
			func(a, b KeyValuePair[*lcommon.GovActionId, lcommon.VotingProcedure]) int {
				// Compare TX ID
				x := bytes.Compare(
					a.Key.TransactionId[:],
					b.Key.TransactionId[:],
				)
				if x != 0 {
					return x
				}
				// Compare index
				if a.Key.GovActionIdx < b.Key.GovActionIdx {
					return -1
				} else if a.Key.GovActionIdx > b.Key.GovActionIdx {
					return 1
				}
				return 0
			},
		)
		ret = append(
			ret,
			KeyValuePair[*lcommon.Voter, KeyValuePairs[*lcommon.GovActionId, lcommon.VotingProcedure]]{
				Key:   voter,
				Value: voterPairs,
			},
		)
	}
	// Sort by voter ID
	slices.SortFunc(
		ret,
		func(a, b KeyValuePair[*lcommon.Voter, KeyValuePairs[*lcommon.GovActionId, lcommon.VotingProcedure]]) int {
			voterTag := func(v *lcommon.Voter) int {
				switch v.Type {
				case lcommon.VoterTypeConstitutionalCommitteeHotScriptHash:
					return 0
				case lcommon.VoterTypeConstitutionalCommitteeHotKeyHash:
					return 1
				case lcommon.VoterTypeDRepScriptHash:
					return 2
				case lcommon.VoterTypeDRepKeyHash:
					return 3
				case lcommon.VoterTypeStakingPoolKeyHash:
					return 4
				}
				return -1
			}
			tagA := voterTag(a.Key)
			tagB := voterTag(b.Key)
			if tagA == tagB {
				return bytes.Compare(a.Key.Hash[:], b.Key.Hash[:])
			}
			if tagA < tagB {
				return -1
			}
			return 1
		},
	)
	return ret
}

func certificatesToPlutusData(
	certificates []lcommon.Certificate,
	protocolVersionMajor uint,
) data.PlutusData {
	tmpCerts := make([]data.PlutusData, len(certificates))
	for idx, cert := range certificates {
		tmpCerts[idx] = certificateToPlutusData(cert, protocolVersionMajor)
	}
	return data.NewList(tmpCerts...)
}

func certificateToPlutusData(
	certificate lcommon.Certificate,
	protocolVersionMajor uint,
) data.PlutusData {
	switch c := certificate.(type) {
	case *lcommon.StakeRegistrationCertificate:
		return data.NewConstr(
			0,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(1),
		)
	case *lcommon.RegistrationCertificate:
		deposit := Option[*big.Int]{Value: new(big.Int).SetUint64(c.Amount)}.ToPlutusData()
		if protocolVersionMajor == lcommon.ProtocolVersionConway {
			deposit = Option[*big.Int]{}.ToPlutusData()
		}
		return data.NewConstr(
			0,
			c.StakeCredential.ToPlutusData(),
			deposit,
		)
	case *lcommon.StakeDeregistrationCertificate:
		return data.NewConstr(
			1,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(1),
		)
	case *lcommon.DeregistrationCertificate:
		refund := Option[*big.Int]{Value: new(big.Int).SetUint64(c.Amount)}.ToPlutusData()
		if protocolVersionMajor == lcommon.ProtocolVersionConway {
			refund = Option[*big.Int]{}.ToPlutusData()
		}
		return data.NewConstr(
			1,
			c.StakeCredential.ToPlutusData(),
			refund,
		)
	case *lcommon.StakeDelegationCertificate:
		return data.NewConstr(
			2,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(
				0,
				c.PoolKeyHash.ToPlutusData(),
			),
		)
	case *lcommon.VoteDelegationCertificate:
		return data.NewConstr(
			2,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(
				1,
				c.Drep.ToPlutusData(),
			),
		)
	case *lcommon.StakeVoteDelegationCertificate:
		return data.NewConstr(
			2,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(
				2,
				toPlutusData(c.PoolKeyHash),
				c.Drep.ToPlutusData(),
			),
		)
	case *lcommon.StakeRegistrationDelegationCertificate:
		return data.NewConstr(
			3,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(
				0,
				toPlutusData(c.PoolKeyHash),
			),
			data.NewInteger(new(big.Int).SetUint64(c.Amount)),
		)
	case *lcommon.VoteRegistrationDelegationCertificate:
		return data.NewConstr(
			3,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(
				1,
				c.Drep.ToPlutusData(),
			),
			data.NewInteger(new(big.Int).SetUint64(c.Amount)),
		)
	case *lcommon.StakeVoteRegistrationDelegationCertificate:
		return data.NewConstr(
			3,
			c.StakeCredential.ToPlutusData(),
			data.NewConstr(
				2,
				c.PoolKeyHash.ToPlutusData(),
				c.Drep.ToPlutusData(),
			),
			data.NewInteger(new(big.Int).SetUint64(c.Amount)),
		)
	case *lcommon.RegistrationDrepCertificate:
		return data.NewConstr(
			4,
			c.DrepCredential.ToPlutusData(),
			data.NewInteger(new(big.Int).SetUint64(c.Amount)),
		)
	case *lcommon.UpdateDrepCertificate:
		return data.NewConstr(
			5,
			c.DrepCredential.ToPlutusData(),
		)
	case *lcommon.DeregistrationDrepCertificate:
		return data.NewConstr(
			6,
			c.DrepCredential.ToPlutusData(),
			data.NewInteger(new(big.Int).SetUint64(c.Amount)),
		)
	case *lcommon.PoolRegistrationCertificate:
		return data.NewConstr(
			7,
			toPlutusData(c.Operator),
			toPlutusData(c.VrfKeyHash),
		)
	case *lcommon.PoolRetirementCertificate:
		return data.NewConstr(
			8,
			toPlutusData(c.PoolKeyHash),
			data.NewInteger(new(big.Int).SetUint64(c.Epoch)),
		)
	case *lcommon.AuthCommitteeHotCertificate:
		return data.NewConstr(
			9,
			c.ColdCredential.ToPlutusData(),
			c.HotCredential.ToPlutusData(),
		)
	case *lcommon.ResignCommitteeColdCertificate:
		return data.NewConstr(
			10,
			c.ColdCredential.ToPlutusData(),
		)
	default:
		panic(
			fmt.Sprintf(
				"unsupported certificate type: %T",
				c,
			),
		)
	}
}
