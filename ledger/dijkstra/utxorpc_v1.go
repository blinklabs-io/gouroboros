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

package dijkstra

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

// UtxorpcV1 converts the output to the utxorpc v1 Cardano type.
func (o DijkstraTransactionOutput) UtxorpcV1() (*v1.TxOutput, error) {
	return common.TransactionOutputToUtxorpcV1(&o)
}

// UtxorpcV1 converts the block to the utxorpc v1 Cardano type, including its
// Leios and Peras fields.
func (b *DijkstraBlock) UtxorpcV1() (*v1.Block, error) {
	ret, err := common.BlockToUtxorpcV1(b)
	if err != nil {
		return nil, err
	}
	if err := setBlockFieldsUtxorpcV1(ret, b); err != nil {
		return nil, fmt.Errorf("block: %w", err)
	}
	return ret, nil
}

// setBlockFieldsUtxorpcV1 sets the Leios and Peras fields of a block.
func setBlockFieldsUtxorpcV1(dst *v1.Block, b *DijkstraBlock) error {
	if h := b.BlockHeader; h != nil {
		dst.Header.BodyContainsLeiosCertificate, _ = h.LeiosCertified()
		if hash, size, ok := h.LeiosAnnouncement(); ok {
			if size > math.MaxUint32 {
				return errors.New("endorser block size exceeds uint32 range")
			}
			dst.Header.EndorserBlockAnnouncement = &v1.EndorserBlockAnnouncement{
				ReferencesHash: hash.Bytes(),
				ReferencesSize: uint32(size),
			}
		}
	}
	if c := b.BlockBody.LeiosCertificate; c != nil {
		dst.Body.LeiosCertificate = &v1.LeiosCertificate{
			Signers:   bytes.Clone(c.Signers),
			Signature: bytes.Clone(c.AggregatedSignature),
		}
	}
	dst.Body.PerasCertificate = bytes.Clone(b.BlockBody.PerasCertificate)
	return nil
}

// UtxorpcV1 converts the transaction to the utxorpc v1 Cardano type,
// including its Dijkstra body fields, witnesses and sub-transactions.
func (t DijkstraTransaction) UtxorpcV1() (*v1.Tx, error) {
	ret, err := common.TransactionToUtxorpcV1(&t)
	if err != nil {
		return nil, err
	}
	if err := setTransactionFieldsUtxorpcV1(ret, &t.Body, true); err != nil {
		return nil, err
	}
	return ret, nil
}

// UtxorpcV1 converts the transaction body to the utxorpc v1 Cardano type,
// including its Dijkstra fields and the bodies of its sub-transactions. The
// result carries no witnesses or auxiliary data.
func (b *DijkstraTransactionBody) UtxorpcV1() (*v1.Tx, error) {
	ret, err := common.TransactionBodyToUtxorpcV1(b)
	if err != nil {
		return nil, err
	}
	if err := setTransactionFieldsUtxorpcV1(ret, b, false); err != nil {
		return nil, err
	}
	return ret, nil
}

// UtxorpcV1 converts the sub-transaction body to the utxorpc v1 Cardano type,
// including its Dijkstra fields.
func (b *DijkstraSubTransactionBody) UtxorpcV1() (*v1.Tx, error) {
	ret, err := common.TransactionBodyToUtxorpcV1(b)
	if err != nil {
		return nil, err
	}
	if err := setBodyFieldsUtxorpcV1(
		ret.GetCommon(),
		b.TxGuards,
		b.TxRequiredTopLevelGuards,
		b.TxDirectDeposits,
		b.TxAccountBalanceIntervals,
	); err != nil {
		return nil, fmt.Errorf("sub-transaction body: %w", err)
	}
	return ret, nil
}

// setTransactionFieldsUtxorpcV1 sets the Dijkstra fields of a transaction and
// converts its sub-transactions, with their witnesses and auxiliary data when
// withWitnesses is set.
func setTransactionFieldsUtxorpcV1(
	ret *v1.Tx,
	body *DijkstraTransactionBody,
	withWitnesses bool,
) error {
	if err := setBodyFieldsUtxorpcV1(
		ret.GetCommon(),
		body.TxGuards,
		body.TxRequiredTopLevelGuards,
		body.TxDirectDeposits,
		body.TxBalanceIntervals,
	); err != nil {
		return fmt.Errorf("transaction: %w", err)
	}
	var err error
	if ret.StartingAccountBalanceIntervals, err = accountBalanceIntervalsUtxorpcV1(
		body.TxStartingBalanceIntervals,
	); err != nil {
		return fmt.Errorf("transaction starting balance intervals: %w", err)
	}
	subTxs := body.TxSubTransactions.Items()
	for i := range subTxs {
		sub := &subTxs[i]
		var (
			witnesses common.TransactionWitnessSet
			metadata  common.TransactionMetadatum
			aux       common.AuxiliaryData
		)
		if withWitnesses {
			witnesses = sub.WitnessSet
			metadata = sub.TxMetadata
			aux = sub.AuxiliaryData()
		}
		converted, _, err := common.TransactionCommonToUtxorpcV1(
			&sub.Body,
			witnesses,
			metadata,
			aux,
		)
		if err != nil {
			return fmt.Errorf("sub-transaction %d: %w", i, err)
		}
		if err := setBodyFieldsUtxorpcV1(
			converted,
			sub.Body.TxGuards,
			sub.Body.TxRequiredTopLevelGuards,
			sub.Body.TxDirectDeposits,
			sub.Body.TxAccountBalanceIntervals,
		); err != nil {
			return fmt.Errorf("sub-transaction %d: %w", i, err)
		}
		ret.SubTransactions = append(ret.SubTransactions, converted)
	}
	return nil
}

// setBodyFieldsUtxorpcV1 sets the fields of a transaction or sub-transaction
// body that have no v1alpha form.
func setBodyFieldsUtxorpcV1(
	ret *v1.TxCommon,
	guards *DijkstraGuards,
	required DijkstraRequiredTopLevelGuards,
	deposits DijkstraDirectDeposits,
	intervals DijkstraAccountBalanceIntervals,
) error {
	// Body key 14 replaces the key-hash signers already set, as it can also
	// hold script credentials.
	ret.Guards = nil
	if guards != nil {
		credentials := guards.Credentials
		for _, hash := range guards.KeyHashes {
			credentials = append(credentials, common.Credential{
				CredType:   common.CredentialTypeAddrKeyHash,
				Credential: hash,
			})
		}
		for _, c := range credentials {
			guard, err := c.UtxorpcV1()
			if err != nil {
				return err
			}
			ret.Guards = append(ret.Guards, guard)
		}
	}
	keys := make([]*common.Credential, 0, len(required))
	for c := range required {
		if c == nil {
			return errors.New("required top-level guard has a nil credential")
		}
		keys = append(keys, c)
	}
	// cardano-ledger orders script credentials before key credentials.
	slices.SortFunc(keys, func(a, b *common.Credential) int {
		if c := cmp.Compare(b.CredType, a.CredType); c != 0 {
			return c
		}
		return bytes.Compare(a.Credential[:], b.Credential[:])
	})
	for _, key := range keys {
		credential, err := key.UtxorpcV1()
		if err != nil {
			return err
		}
		guard := &v1.RequiredTopLevelGuard{Credential: credential}
		if datum := required[key]; datum != nil {
			if guard.Datum, err = common.PlutusDataToUtxorpcV1(
				datum.Data,
			); err != nil {
				return fmt.Errorf("required guard datum: %w", err)
			}
		}
		ret.RequiredTopLevelGuards = append(ret.RequiredTopLevelGuards, guard)
	}
	if err := byRewardAccount(
		deposits,
		func(account []byte, coin uint64) error {
			converted, err := common.BigIntToUtxorpcV1BigInt(
				new(big.Int).SetUint64(coin),
			)
			if err != nil {
				return err
			}
			ret.DirectDeposits = append(
				ret.DirectDeposits,
				&v1.DirectDeposit{RewardAccount: account, Coin: converted},
			)
			return nil
		},
	); err != nil {
		return fmt.Errorf("direct deposits: %w", err)
	}
	var err error
	if ret.AccountBalanceIntervals, err = accountBalanceIntervalsUtxorpcV1(
		intervals,
	); err != nil {
		return fmt.Errorf("account balance intervals: %w", err)
	}
	return nil
}

// byRewardAccount calls f for each entry of a reward-account keyed map, in the
// order cardano-ledger serializes the map.
func byRewardAccount[M ~map[cbor.ByteString]V, V any](
	m M,
	f func(account []byte, value V) error,
) error {
	accounts := make(map[*common.Address]V, len(m))
	for raw, value := range m {
		account, err := common.NewAddressFromBytes(raw.Bytes())
		if err != nil {
			return fmt.Errorf("reward account: %w", err)
		}
		accounts[&account] = value
	}
	for _, account := range common.SortRewardAccountAddresses(accounts) {
		raw, err := account.Bytes()
		if err != nil {
			return fmt.Errorf("reward account: %w", err)
		}
		if err := f(raw, accounts[account]); err != nil {
			return err
		}
	}
	return nil
}

// accountBalanceIntervalsUtxorpcV1 converts the account balance intervals of
// body key 26 or 27.
func accountBalanceIntervalsUtxorpcV1(
	intervals DijkstraAccountBalanceIntervals,
) ([]*v1.AccountBalanceInterval, error) {
	var ret []*v1.AccountBalanceInterval
	err := byRewardAccount(
		intervals,
		func(
			account []byte,
			interval *DijkstraAccountBalanceInterval,
		) error {
			converted, err := accountBalanceIntervalUtxorpcV1(interval)
			if err != nil {
				return err
			}
			converted.RewardAccount = account
			ret = append(ret, converted)
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	return ret, nil
}

func accountBalanceIntervalUtxorpcV1(
	interval *DijkstraAccountBalanceInterval,
) (*v1.AccountBalanceInterval, error) {
	if interval == nil {
		return nil, errors.New("account balance interval is nil")
	}
	if interval.Exact != nil {
		exact, err := optionalBigIntUtxorpcV1(interval.Exact)
		if err != nil {
			return nil, err
		}
		return &v1.AccountBalanceInterval{
			Interval: &v1.AccountBalanceInterval_Exact{Exact: exact},
		}, nil
	}
	if interval.LowerBound == nil && interval.UpperBound == nil {
		return nil, errors.New(
			"account balance interval requires a lower or upper bound",
		)
	}
	lower, err := optionalBigIntUtxorpcV1(interval.LowerBound)
	if err != nil {
		return nil, err
	}
	upper, err := optionalBigIntUtxorpcV1(interval.UpperBound)
	if err != nil {
		return nil, err
	}
	return &v1.AccountBalanceInterval{
		Interval: &v1.AccountBalanceInterval_Range{
			Range: &v1.AccountBalanceRange{
				InclusiveLowerBound: lower,
				ExclusiveUpperBound: upper,
			},
		},
	}, nil
}

func optionalBigIntUtxorpcV1(v *uint64) (*v1.BigInt, error) {
	if v == nil {
		return nil, nil
	}
	return common.BigIntToUtxorpcV1BigInt(new(big.Int).SetUint64(*v))
}

func rationalUtxorpcV1(r *cbor.Rat) (*v1.RationalNumber, error) {
	if r == nil || r.Rat == nil {
		return nil, nil
	}
	return utxorpcproto.TranscodeResult[v1.RationalNumber](
		common.ToUtxorpcRationalNumber(r.Rat),
	)
}

func exUnitsUtxorpcV1(v *common.ExUnits) (*v1.ExUnits, error) {
	if v == nil {
		return nil, nil
	}
	if v.Memory < 0 || v.Steps < 0 {
		return nil, errors.New("invalid execution unit values")
	}
	return &v1.ExUnits{
		Memory: uint64(v.Memory),
		Steps:  uint64(v.Steps),
	}, nil
}

// UtxorpcV1 converts the protocol parameters to the utxorpc v1 Cardano type,
// including the Dijkstra parameters.
func (p *DijkstraProtocolParameters) UtxorpcV1() (*v1.PParams, error) {
	ret, err := common.ProtocolParametersToUtxorpcV1(p)
	if err != nil {
		return nil, err
	}
	ret.MaxRefScriptSizePerBlock = utxorpcproto.Widen(&p.MaxRefScriptSizePerBlock)
	ret.MaxRefScriptSizePerTx = utxorpcproto.Widen(&p.MaxRefScriptSizePerTx)
	ret.RefScriptCostStride = utxorpcproto.Widen(&p.RefScriptCostStride)
	ret.LeiosAnnouncementPeriodLength = utxorpcproto.Widen(
		&p.LeiosAnnouncementPeriodLength,
	)
	ret.LeiosVotePeriodLength = utxorpcproto.Widen(&p.LeiosVotePeriodLength)
	ret.LeiosDiffusionPeriodLength = utxorpcproto.Widen(
		&p.LeiosDiffusionPeriodLength,
	)
	ret.LeiosCommitteeSize = utxorpcproto.Widen32(&p.LeiosCommitteeSize)
	ret.MaxEndorserBlockReferencesSize = utxorpcproto.Widen(
		&p.MaxEndorserBlockReferencesSize,
	)
	ret.MaxEndorserBlockTxsSize = utxorpcproto.Widen(&p.MaxEndorserBlockTxsSize)
	ret.MaxRefScriptSizePerEndorserBlock = utxorpcproto.Widen(
		&p.MaxRefScriptSizePerEndorserBlock,
	)
	ret.PerasMinCandidateBlockAge = utxorpcproto.Widen(
		&p.PerasMinCandidateBlockAge,
	)
	ret.PerasCertBoost = utxorpcproto.Widen32(&p.PerasCertBoost)
	ret.PerasTargetCommitteeSize = utxorpcproto.Widen32(
		&p.PerasTargetCommitteeSize,
	)
	ret.PerasBootstrapRound = utxorpcproto.Widen(p.PerasBootstrapRound)
	if ret.MaxEndorserBlockExecutionUnits, err = exUnitsUtxorpcV1(
		&p.MaxEndorserBlockExUnits,
	); err != nil {
		return nil, err
	}
	for _, r := range []struct {
		src *cbor.Rat
		dst **v1.RationalNumber
	}{
		{p.RefScriptCostMultiplier, &ret.RefScriptCostMultiplier},
		{p.MaxPledgeLeverage, &ret.MaxPledgeLeverage},
		{p.MinPoolMargin, &ret.MinPoolMargin},
		{p.LeiosQuorumStakeThreshold, &ret.LeiosQuorumStakeThreshold},
		{p.PerasHealingFactor, &ret.PerasHealingFactor},
		{
			p.PerasQuorumThresholdSafetyMargin,
			&ret.PerasQuorumThresholdSafetyMargin,
		},
	} {
		if *r.dst, err = rationalUtxorpcV1(r.src); err != nil {
			return nil, err
		}
	}
	perAsset := p.RefInputsCostPerMultiAssetByte
	if perAsset == 0 {
		perAsset = p.RefInputsCostPerMultiAssetPolicy //nolint:staticcheck // accepted alias
	}
	if ret.RefInputsCostPerMultiAssetPolicy, err = optionalBigIntUtxorpcV1(
		&perAsset,
	); err != nil {
		return nil, err
	}
	if ret.RefInputsCostPerDatumByte, err = optionalBigIntUtxorpcV1(
		&p.RefInputsCostPerDatumByte,
	); err != nil {
		return nil, err
	}
	return ret, nil
}

// ProtocolParamUpdateUtxorpcV1 converts the proposed parameter update to the
// utxorpc v1 Cardano type, including the parameters Dijkstra adds.
func (a *DijkstraParameterChangeGovAction) ProtocolParamUpdateUtxorpcV1() (
	*v1.PParamsUpdate,
	error,
) {
	if a == nil {
		return nil, nil
	}
	u := &a.ParamUpdate
	ret, err := u.conwayUpdate().UtxorpcV1PParamsUpdate()
	if err != nil {
		return nil, err
	}
	ret.MaxRefScriptSizePerBlock = utxorpcproto.Widen(u.MaxRefScriptSizePerBlock)
	ret.MaxRefScriptSizePerTx = utxorpcproto.Widen(u.MaxRefScriptSizePerTx)
	ret.RefScriptCostStride = utxorpcproto.Widen(u.RefScriptCostStride)
	ret.LeiosAnnouncementPeriodLength = utxorpcproto.Widen(
		u.LeiosAnnouncementPeriodLength,
	)
	ret.LeiosVotePeriodLength = utxorpcproto.Widen(u.LeiosVotePeriodLength)
	ret.LeiosDiffusionPeriodLength = utxorpcproto.Widen(
		u.LeiosDiffusionPeriodLength,
	)
	ret.LeiosCommitteeSize = utxorpcproto.Widen32(u.LeiosCommitteeSize)
	ret.MaxEndorserBlockReferencesSize = utxorpcproto.Widen(
		u.MaxEndorserBlockReferencesSize,
	)
	ret.MaxEndorserBlockTxsSize = utxorpcproto.Widen(u.MaxEndorserBlockTxsSize)
	ret.MaxRefScriptSizePerEndorserBlock = utxorpcproto.Widen(
		u.MaxRefScriptSizePerEndorserBlock,
	)
	ret.PerasMinCandidateBlockAge = utxorpcproto.Widen(
		u.PerasMinCandidateBlockAge,
	)
	ret.PerasCertBoost = utxorpcproto.Widen32(u.PerasCertBoost)
	ret.PerasTargetCommitteeSize = utxorpcproto.Widen32(
		u.PerasTargetCommitteeSize,
	)
	if ret.MaxEndorserBlockExecutionUnits, err = exUnitsUtxorpcV1(
		u.MaxEndorserBlockExUnits,
	); err != nil {
		return nil, err
	}
	for _, r := range []struct {
		src *cbor.Rat
		dst **v1.RationalNumber
	}{
		{u.RefScriptCostMultiplier, &ret.RefScriptCostMultiplier},
		{u.MinPoolMargin, &ret.MinPoolMargin},
		{u.LeiosQuorumStakeThreshold, &ret.LeiosQuorumStakeThreshold},
		{u.PerasHealingFactor, &ret.PerasHealingFactor},
		{
			u.PerasQuorumThresholdSafetyMargin,
			&ret.PerasQuorumThresholdSafetyMargin,
		},
	} {
		if *r.dst, err = rationalUtxorpcV1(r.src); err != nil {
			return nil, err
		}
	}
	// A present but unset leverage or bootstrap round removes the value.
	leverage, err := rationalUtxorpcV1(u.MaxPledgeLeverage)
	if err != nil {
		return nil, err
	}
	switch {
	case leverage != nil:
		ret.MaxPledgeLeverage = &v1.MaxPledgeLeverageUpdate{
			Update: &v1.MaxPledgeLeverageUpdate_Leverage{Leverage: leverage},
		}
	case u.MaxPledgeLeverageSet:
		ret.MaxPledgeLeverage = &v1.MaxPledgeLeverageUpdate{
			Update: &v1.MaxPledgeLeverageUpdate_NoLimit{NoLimit: true},
		}
	}
	switch {
	case u.PerasBootstrapRound != nil:
		ret.PerasBootstrapRound = &v1.PerasBootstrapRoundUpdate{
			Update: &v1.PerasBootstrapRoundUpdate_Round{
				Round: uint64(*u.PerasBootstrapRound),
			},
		}
	case u.PerasBootstrapRoundSet:
		ret.PerasBootstrapRound = &v1.PerasBootstrapRoundUpdate{
			Update: &v1.PerasBootstrapRoundUpdate_Unset{Unset: true},
		}
	}
	perAsset := u.RefInputsCostPerMultiAssetByte
	if perAsset == nil {
		perAsset = u.RefInputsCostPerMultiAssetPolicy //nolint:staticcheck // accepted alias
	}
	if ret.RefInputsCostPerMultiAssetPolicy, err = optionalBigIntUtxorpcV1(
		perAsset,
	); err != nil {
		return nil, err
	}
	if ret.RefInputsCostPerDatumByte, err = optionalBigIntUtxorpcV1(
		u.RefInputsCostPerDatumByte,
	); err != nil {
		return nil, err
	}
	return ret, nil
}
