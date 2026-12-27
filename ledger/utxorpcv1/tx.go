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
	"math/big"
	"slices"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

// BlockToUtxorpc converts a block and its transactions.
func BlockToUtxorpc(block common.Block) (*v1.Block, error) {
	var txs []*v1.Tx
	for _, t := range block.Transactions() {
		tx, err := TransactionToUtxorpc(t)
		if err != nil {
			return nil, fmt.Errorf("block transaction: %w", err)
		}
		txs = append(txs, tx)
	}
	return &v1.Block{
		Header: &v1.BlockHeader{
			Hash:   block.Hash().Bytes(),
			Height: block.BlockNumber(),
			Slot:   block.SlotNumber(),
		},
		Body: &v1.BlockBody{Tx: txs},
	}, nil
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
	); err != nil {
		return nil, fmt.Errorf("transaction: %w", err)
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
	if err := setScript(ret, output); err != nil {
		return nil, err
	}
	return ret, nil
}

// setScript replaces the reference script, which the v1alpha conversion omits
// when v1alpha cannot express it.
func setScript(dst *v1.TxOutput, src common.TransactionOutput) error {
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
		if err := setScript(ret.GetOutputs()[i], output); err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
	}
	if ret.Certificates, err = transcodeAll[v1.Certificate](
		old.GetCertificates(),
	); err != nil {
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
		if err := setScript(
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
			&v1.VKeyWitness{Vkey: w.Vkey, Signature: w.Signature},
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
			OriginalCbor: value.Data.Cbor(),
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
	accounts := make(map[*common.Address]uint64, len(deposits))
	for raw, coin := range deposits {
		account, err := common.NewAddressFromBytes(raw.Bytes())
		if err != nil {
			return fmt.Errorf("direct deposit account: %w", err)
		}
		accounts[&account] = coin
	}
	for _, account := range common.SortRewardAccountAddresses(accounts) {
		raw, err := account.Bytes()
		if err != nil {
			return fmt.Errorf("direct deposit account: %w", err)
		}
		coin, err := bigInt(new(big.Int).SetUint64(accounts[account]))
		if err != nil {
			return err
		}
		ret.DirectDeposits = append(
			ret.DirectDeposits,
			&v1.DirectDeposit{RewardAccount: raw, Coin: coin},
		)
	}
	return nil
}
