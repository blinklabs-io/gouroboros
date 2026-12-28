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

package utxorpcv1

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
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

// BlockToUtxorpc converts a block and the transactions it carries. The
// timestamp is left unset, as it depends on the network's slot configuration.
func BlockToUtxorpc(block common.Block) (*v1.Block, error) {
	var txs []*v1.Tx
	for _, t := range block.Transactions() {
		tx, err := TransactionToUtxorpc(t)
		if err != nil {
			return nil, fmt.Errorf("block transaction: %w", err)
		}
		txs = append(txs, tx)
	}
	ret := &v1.Block{
		Header: &v1.BlockHeader{
			Hash:   block.Hash().Bytes(),
			Height: block.BlockNumber(),
			Slot:   block.SlotNumber(),
		},
		Body: &v1.BlockBody{Tx: txs},
	}
	if b, ok := block.(*dijkstra.DijkstraBlock); ok {
		if err := setDijkstraBlockFields(ret, b); err != nil {
			return nil, fmt.Errorf("block: %w", err)
		}
	}
	return ret, nil
}

// setDijkstraBlockFields sets the Leios and Peras fields of a Dijkstra block.
func setDijkstraBlockFields(dst *v1.Block, b *dijkstra.DijkstraBlock) error {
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

// TransactionToUtxorpc converts a transaction, including its witnesses,
// auxiliary data and, for Dijkstra, its sub-transactions.
func TransactionToUtxorpc(tx common.Transaction) (*v1.Tx, error) {
	body, collateral, err := txCommon(
		tx,
		tx.Witnesses(),
		tx.Metadata(),
		tx.AuxiliaryData(),
	)
	if err != nil {
		return nil, fmt.Errorf("transaction: %w", err)
	}
	fee, err := bigInt(tx.Fee())
	if err != nil {
		return nil, fmt.Errorf("transaction fee: %w", err)
	}
	ret := &v1.Tx{
		Common:     body,
		Collateral: collateral,
		Fee:        fee,
		Successful: tx.IsValid(),
	}
	var dijkstraTx *dijkstra.DijkstraTransaction
	switch t := tx.(type) {
	case *dijkstra.DijkstraTransaction:
		dijkstraTx = t
	case dijkstra.DijkstraTransaction:
		dijkstraTx = &t
	default:
		return ret, nil
	}
	if err := setDijkstraFields(
		body,
		dijkstraTx.Body.TxGuards,
		dijkstraTx.Body.TxRequiredTopLevelGuards,
		dijkstraTx.Body.TxDirectDeposits,
		dijkstraTx.Body.TxBalanceIntervals,
	); err != nil {
		return nil, fmt.Errorf("transaction: %w", err)
	}
	if ret.StartingAccountBalanceIntervals, err = accountBalanceIntervals(
		dijkstraTx.Body.TxStartingBalanceIntervals,
	); err != nil {
		return nil, fmt.Errorf("transaction starting balance intervals: %w", err)
	}
	subTxs := dijkstraTx.Body.TxSubTransactions.Items()
	for i := range subTxs {
		sub := &subTxs[i]
		converted, _, err := txCommon(
			&sub.Body,
			sub.WitnessSet,
			sub.TxMetadata,
			sub.AuxiliaryData(),
		)
		if err != nil {
			return nil, fmt.Errorf("sub-transaction %d: %w", i, err)
		}
		if err := setDijkstraFields(
			converted,
			sub.Body.TxGuards,
			sub.Body.TxRequiredTopLevelGuards,
			sub.Body.TxDirectDeposits,
			sub.Body.TxAccountBalanceIntervals,
		); err != nil {
			return nil, fmt.Errorf("sub-transaction %d: %w", i, err)
		}
		ret.SubTransactions = append(ret.SubTransactions, converted)
	}
	return ret, nil
}

// TransactionOutputToUtxorpc converts a transaction output.
func TransactionOutputToUtxorpc(
	output common.TransactionOutput,
) (*v1.TxOutput, error) {
	old, err := output.Utxorpc()
	if err != nil {
		return nil, err
	}
	ret, err := transcode[v1.TxOutput](old)
	if err != nil {
		return nil, err
	}
	if err := completeOutput(ret, output); err != nil {
		return nil, err
	}
	return ret, nil
}

// completeOutput sets the fields of an output that its v1alpha form lacks: the
// original CBOR, when the output was decoded, and the reference script, which
// the v1alpha conversion omits when v1alpha cannot express it.
func completeOutput(dst *v1.TxOutput, src common.TransactionOutput) error {
	if raw := src.Cbor(); len(raw) > 0 {
		dst.OriginalCbor = bytes.Clone(raw)
	}
	script := src.ScriptRef()
	if script == nil {
		return nil
	}
	converted, err := ScriptToUtxorpc(script)
	if err != nil {
		return fmt.Errorf("reference script: %w", err)
	}
	dst.Script = converted
	return nil
}

func bigInt(v *big.Int) (*v1.BigInt, error) {
	return transcode[v1.BigInt](common.BigIntToUtxorpcBigInt(v))
}

// txCommon converts the fields a transaction shares with a sub-transaction,
// and the collateral that only a transaction has.
func txCommon(
	tx common.TransactionBody,
	witnesses common.TransactionWitnessSet,
	metadata common.TransactionMetadatum,
	aux common.AuxiliaryData,
) (*v1.TxCommon, *v1.Collateral, error) {
	old, err := common.TransactionBodyToUtxorpc(tx)
	if err != nil {
		return nil, nil, fmt.Errorf("body: %w", err)
	}
	ret := &v1.TxCommon{Hash: old.GetHash()}
	if ret.Inputs, err = transcodeAll[v1.TxInput](old.GetInputs()); err != nil {
		return nil, nil, fmt.Errorf("inputs: %w", err)
	}
	if ret.ReferenceInputs, err = transcodeAll[v1.TxInput](
		old.GetReferenceInputs(),
	); err != nil {
		return nil, nil, fmt.Errorf("reference inputs: %w", err)
	}
	if ret.Outputs, err = transcodeAll[v1.TxOutput](
		old.GetOutputs(),
	); err != nil {
		return nil, nil, fmt.Errorf("outputs: %w", err)
	}
	for i, output := range tx.Outputs() {
		if err := completeOutput(ret.GetOutputs()[i], output); err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
	}
	if ret.Certificates, err = transcodeAll[v1.Certificate](
		old.GetCertificates(),
	); err != nil {
		return nil, nil, fmt.Errorf("certificates: %w", err)
	}
	if err := setBlsKeys(ret.GetCertificates(), tx.Certificates()); err != nil {
		return nil, nil, fmt.Errorf("certificates: %w", err)
	}
	if ret.Withdrawals, err = transcodeAll[v1.Withdrawal](
		old.GetWithdrawals(),
	); err != nil {
		return nil, nil, fmt.Errorf("withdrawals: %w", err)
	}
	if ret.Mint, err = mint(tx.AssetMint()); err != nil {
		return nil, nil, fmt.Errorf("mint: %w", err)
	}
	if ret.Proposals, err = proposals(
		tx.ProposalProcedures(),
		old,
	); err != nil {
		return nil, nil, fmt.Errorf("proposals: %w", err)
	}
	if ret.Votes, err = votes(tx.VotingProcedures()); err != nil {
		return nil, nil, fmt.Errorf("votes: %w", err)
	}
	if err := setBodyFields(ret, tx); err != nil {
		return nil, nil, err
	}
	for _, hash := range tx.RequiredSigners() {
		guard, err := stakeCredential(common.Credential{
			CredType:   common.CredentialTypeAddrKeyHash,
			Credential: hash,
		})
		if err != nil {
			return nil, nil, err
		}
		ret.Guards = append(ret.Guards, guard)
	}
	validity := &v1.TxValidity{}
	if start, ok := common.TransactionValidityIntervalLowerBound(tx); ok {
		validity.Start = &start
	}
	if ttl, ok := common.TransactionValidityIntervalUpperBound(tx); ok {
		validity.Ttl = &ttl
	}
	if validity.Start != nil || validity.Ttl != nil {
		ret.Validity = validity
	}
	collateral, err := transcode[v1.Collateral](old.GetCollateral())
	if err != nil {
		return nil, nil, fmt.Errorf("collateral: %w", err)
	}
	if output := tx.CollateralReturn(); output != nil {
		if err := completeOutput(
			collateral.GetCollateralReturn(),
			output,
		); err != nil {
			return nil, nil, fmt.Errorf("collateral return: %w", err)
		}
	}
	if ret.Witnesses, err = witnessSet(witnesses); err != nil {
		return nil, nil, fmt.Errorf("witness set: %w", err)
	}
	if ret.Auxiliary, err = auxData(metadata, aux); err != nil {
		return nil, nil, fmt.Errorf("auxiliary data: %w", err)
	}
	attachRedeemers(tx, ret)
	return ret, collateral, nil
}

// setBlsKeys sets the pool BLS key, which v1alpha has no field for, on each
// converted pool registration. certificates holds the ledger certificates in
// the order of converted.
func setBlsKeys(
	converted []*v1.Certificate,
	certificates []common.Certificate,
) error {
	if len(converted) != len(certificates) {
		return fmt.Errorf(
			"converted %d of %d certificates",
			len(converted),
			len(certificates),
		)
	}
	for i, c := range certificates {
		pool, ok := c.(*common.PoolRegistrationCertificate)
		if !ok || pool == nil || pool.LeiosKey == nil {
			continue
		}
		registration := converted[i].GetPoolRegistration()
		if registration == nil {
			return fmt.Errorf("certificate %d is not a pool registration", i)
		}
		registration.BlsKey = &v1.PoolBlsKey{
			BlsPubkey:          bytes.Clone(pool.LeiosKey.PublicKey),
			BlsPossessionProof: bytes.Clone(pool.LeiosKey.PossessionProof),
		}
	}
	return nil
}

// setBodyFields sets the optional body fields that v1alpha has no field for.
func setBodyFields(ret *v1.TxCommon, tx common.TransactionBody) error {
	if hash := tx.AuxDataHash(); hash != nil {
		ret.AuxiliaryDataHash = hash.Bytes()
	}
	if hash := tx.ScriptDataHash(); hash != nil {
		ret.ScriptDataHash = hash.Bytes()
	}
	if body, ok := tx.(interface{ NetworkId() *uint8 }); ok {
		if id := body.NetworkId(); id != nil {
			ret.NetworkId = new(uint32(*id))
		}
	}
	var err error
	if value := tx.CurrentTreasuryValue(); value != nil {
		if ret.TreasuryValue, err = bigInt(value); err != nil {
			return fmt.Errorf("treasury value: %w", err)
		}
	}
	// A donation is a positive coin when present, so zero means absent.
	if donation := tx.Donation(); donation != nil && donation.Sign() > 0 {
		if ret.TreasuryDonation, err = bigInt(donation); err != nil {
			return fmt.Errorf("treasury donation: %w", err)
		}
	}
	return nil
}

func mint(
	assets *common.MultiAsset[common.MultiAssetTypeMint],
) ([]*v1.Multiasset, error) {
	if assets == nil {
		return nil, nil
	}
	var ret []*v1.Multiasset
	for _, policy := range assets.Policies() {
		multiasset := &v1.Multiasset{PolicyId: policy.Bytes()}
		for _, name := range assets.Assets(policy) {
			quantity, err := bigInt(assets.Asset(policy, name))
			if err != nil {
				return nil, err
			}
			multiasset.Assets = append(
				multiasset.Assets,
				&v1.Asset{Name: name, Quantity: quantity},
			)
		}
		ret = append(ret, multiasset)
	}
	return ret, nil
}

func witnessSet(ws common.TransactionWitnessSet) (*v1.WitnessSet, error) {
	if ws == nil {
		return nil, nil
	}
	ret := &v1.WitnessSet{}
	for _, w := range ws.Vkey() {
		ret.Vkeywitness = append(
			ret.Vkeywitness,
			&v1.VKeyWitness{
				Vkey:      bytes.Clone(w.Vkey),
				Signature: bytes.Clone(w.Signature),
			},
		)
	}
	for _, w := range ws.Bootstrap() {
		ret.BootstrapWitnesses = append(
			ret.BootstrapWitnesses,
			&v1.BootstrapWitness{
				Vkey:       bytes.Clone(w.PublicKey),
				Signature:  bytes.Clone(w.Signature),
				ChainCode:  bytes.Clone(w.ChainCode),
				Attributes: bytes.Clone(w.Attributes),
			},
		)
	}
	for _, s := range common.WitnessSetScripts(ws) {
		script, err := ScriptToUtxorpc(s)
		if err != nil {
			return nil, fmt.Errorf("script: %w", err)
		}
		ret.Script = append(ret.Script, script)
	}
	for _, d := range ws.PlutusData() {
		datum, err := PlutusDataToUtxorpc(d.Data)
		if err != nil {
			return nil, fmt.Errorf("plutus data: %w", err)
		}
		ret.PlutusDatums = append(ret.PlutusDatums, datum)
	}
	if ws.Redeemers() == nil {
		return ret, nil
	}
	for key, value := range ws.Redeemers().Iter() {
		payload, err := PlutusDataToUtxorpc(value.Data.Data)
		if err != nil {
			return nil, fmt.Errorf("redeemer payload: %w", err)
		}
		if value.ExUnits.Memory < 0 || value.ExUnits.Steps < 0 {
			return nil, errors.New("redeemer execution units are negative")
		}
		ret.Redeemers = append(ret.Redeemers, &v1.Redeemer{
			Purpose: redeemerPurpose(key.Tag),
			Payload: payload,
			Index:   key.Index,
			ExUnits: &v1.ExUnits{
				Memory: uint64(value.ExUnits.Memory),
				Steps:  uint64(value.ExUnits.Steps),
			},
			OriginalCbor: bytes.Clone(value.Data.Cbor()),
		})
	}
	return ret, nil
}

func redeemerPurpose(tag common.RedeemerTag) v1.RedeemerPurpose {
	switch tag {
	case common.RedeemerTagSpend:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_SPEND
	case common.RedeemerTagMint:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_MINT
	case common.RedeemerTagCert:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_CERT
	case common.RedeemerTagReward:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_REWARD
	case common.RedeemerTagVoting:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_VOTE
	case common.RedeemerTagProposing:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_PROPOSE
	case common.RedeemerTagGuarding:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_GUARDING
	}
	return v1.RedeemerPurpose_REDEEMER_PURPOSE_UNSPECIFIED
}

// attachRedeemers also sets each spend, reward and certificate redeemer on the
// item it applies to. The other purposes have no per-item field in v1.
func attachRedeemers(tx common.TransactionBody, ret *v1.TxCommon) {
	sortedInputs := common.RedeemerInputOrder(tx.Inputs())
	for _, redeemer := range ret.GetWitnesses().GetRedeemers() {
		// Compared as uint64: int(Index) is negative on 32-bit builds for
		// indexes above the int32 range.
		idx := uint64(redeemer.GetIndex())
		inRange := func(n int) bool { return idx < uint64(n) } // #nosec G115 -- n is a length
		switch redeemer.GetPurpose() {
		case v1.RedeemerPurpose_REDEEMER_PURPOSE_SPEND:
			if inRange(len(sortedInputs)) {
				ret.Inputs[sortedInputs[idx]].Redeemer = redeemer
			}
		case v1.RedeemerPurpose_REDEEMER_PURPOSE_REWARD:
			if inRange(len(ret.GetWithdrawals())) {
				ret.Withdrawals[idx].Redeemer = redeemer
			}
		case v1.RedeemerPurpose_REDEEMER_PURPOSE_CERT:
			if inRange(len(ret.GetCertificates())) {
				ret.Certificates[idx].Redeemer = redeemer
			}
		case v1.RedeemerPurpose_REDEEMER_PURPOSE_UNSPECIFIED,
			v1.RedeemerPurpose_REDEEMER_PURPOSE_MINT,
			v1.RedeemerPurpose_REDEEMER_PURPOSE_VOTE,
			v1.RedeemerPurpose_REDEEMER_PURPOSE_PROPOSE,
			v1.RedeemerPurpose_REDEEMER_PURPOSE_GUARDING:
		}
	}
}

func auxData(
	metadata common.TransactionMetadatum,
	aux common.AuxiliaryData,
) (*v1.AuxData, error) {
	ret := &v1.AuxData{}
	old, err := common.MetadataToUtxorpc(metadata)
	if err != nil {
		return nil, err
	}
	if ret.Metadata, err = transcodeAll[v1.Metadata](old); err != nil {
		return nil, err
	}
	scripts, err := common.AuxiliaryDataScripts(aux)
	if err != nil {
		return nil, err
	}
	for _, s := range scripts {
		script, err := ScriptToUtxorpc(s)
		if err != nil {
			return nil, fmt.Errorf("script: %w", err)
		}
		ret.Scripts = append(ret.Scripts, script)
	}
	if len(ret.GetMetadata()) == 0 && len(ret.GetScripts()) == 0 {
		return nil, nil
	}
	return ret, nil
}

// proposals converts the proposal procedures. old holds their v1alpha form in
// the same order; only the info and parameter change actions differ in v1.
func proposals(
	procedures []common.ProposalProcedure,
	old *v1alpha.Tx,
) ([]*v1.GovernanceActionProposal, error) {
	var ret []*v1.GovernanceActionProposal
	for i, procedure := range procedures {
		proposal := old.GetProposals()[i]
		oldAction := proposal.GetGovAction()
		proposal.GovAction = nil
		converted, err := transcode[v1.GovernanceActionProposal](proposal)
		if err != nil {
			return nil, err
		}
		if converted.GovAction, err = govAction(
			procedure.GovAction(),
			oldAction,
		); err != nil {
			return nil, fmt.Errorf("governance action: %w", err)
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

// setDijkstraFields sets the fields of a Dijkstra transaction or
// sub-transaction body that have no v1alpha form.
func setDijkstraFields(
	ret *v1.TxCommon,
	guards *dijkstra.DijkstraGuards,
	required dijkstra.DijkstraRequiredTopLevelGuards,
	deposits dijkstra.DijkstraDirectDeposits,
	intervals dijkstra.DijkstraAccountBalanceIntervals,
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
			guard, err := stakeCredential(c)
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
		credential, err := stakeCredential(*key)
		if err != nil {
			return err
		}
		guard := &v1.RequiredTopLevelGuard{Credential: credential}
		if datum := required[key]; datum != nil {
			if guard.Datum, err = PlutusDataToUtxorpc(datum.Data); err != nil {
				return fmt.Errorf("required guard datum: %w", err)
			}
		}
		ret.RequiredTopLevelGuards = append(ret.RequiredTopLevelGuards, guard)
	}
	if err := byRewardAccount(
		deposits,
		func(account []byte, coin uint64) error {
			converted, err := bigInt(new(big.Int).SetUint64(coin))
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
	if ret.AccountBalanceIntervals, err = accountBalanceIntervals(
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

// accountBalanceIntervals converts the account balance intervals of body key
// 26 or 27.
func accountBalanceIntervals(
	intervals dijkstra.DijkstraAccountBalanceIntervals,
) ([]*v1.AccountBalanceInterval, error) {
	var ret []*v1.AccountBalanceInterval
	err := byRewardAccount(
		intervals,
		func(
			account []byte,
			interval *dijkstra.DijkstraAccountBalanceInterval,
		) error {
			converted, err := accountBalanceInterval(interval)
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

func accountBalanceInterval(
	interval *dijkstra.DijkstraAccountBalanceInterval,
) (*v1.AccountBalanceInterval, error) {
	if interval == nil {
		return nil, errors.New("account balance interval is nil")
	}
	coin := func(v *uint64) (*v1.BigInt, error) {
		if v == nil {
			return nil, nil
		}
		return bigInt(new(big.Int).SetUint64(*v))
	}
	if interval.Exact != nil {
		exact, err := coin(interval.Exact)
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
	lower, err := coin(interval.LowerBound)
	if err != nil {
		return nil, err
	}
	upper, err := coin(interval.UpperBound)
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
