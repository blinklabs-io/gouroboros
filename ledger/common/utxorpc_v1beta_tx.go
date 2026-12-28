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
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	"github.com/blinklabs-io/plutigo/data"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
)

// The v1beta Cardano messages share their wire format with v1alpha, except
// where the schemas differ. Each conversion here builds the v1alpha form and
// re-decodes it as v1beta, then sets the fields that differ explicitly:
//
//   - a minted asset carries its quantity in Asset.quantity, where v1alpha
//     used Asset.mint_coin;
//   - redeemers are listed in WitnessSet.redeemers, where v1alpha attached
//     the mint redeemer to its Multiasset (v1beta has no such field);
//   - the info governance action is an empty message, where v1alpha carried
//     the action type as a number;
//   - transactions list their votes, witnesses carry bootstrap witnesses, and
//     outputs carry their original CBOR, none of which v1alpha has.
//
// The Leios and Peras fields, the guard and direct deposit fields of Dijkstra
// transactions, and the pool Leios BLS key have no v1beta field and are left
// unset. A guard redeemer has no v1beta purpose, so it is left out of the
// witness set.

// BlockToUtxorpcV1Beta converts a block. The header timestamp is left unset,
// as it depends on the network's slot configuration. It does not call
// UtxorpcV1Beta on block, so BlockUtxorpcV1Beta implementations can use it as
// their base.
func BlockToUtxorpcV1Beta(block Block) (*v1beta.Block, error) {
	var txs []*v1beta.Tx
	for _, t := range block.Transactions() {
		tx, err := ConvertTransactionToUtxorpcV1Beta(t)
		if err != nil {
			return nil, fmt.Errorf("block transaction: %w", err)
		}
		txs = append(txs, tx)
	}
	return &v1beta.Block{
		Header: &v1beta.BlockHeader{
			Hash:   block.Hash().Bytes(),
			Height: block.BlockNumber(),
			Slot:   block.SlotNumber(),
		},
		Body: &v1beta.BlockBody{Tx: txs},
	}, nil
}

// TransactionToUtxorpcV1Beta converts a transaction, including its witnesses
// and auxiliary data. It does not call UtxorpcV1Beta on tx, so
// TransactionUtxorpcV1Beta implementations can use it as their base.
func TransactionToUtxorpcV1Beta(tx Transaction) (*v1beta.Tx, error) {
	ret, err := transactionToUtxorpcV1Beta(
		tx,
		tx.Witnesses(),
		tx.Metadata(),
		tx.AuxiliaryData(),
	)
	if err != nil {
		return nil, fmt.Errorf("transaction: %w", err)
	}
	ret.Successful = tx.IsValid()
	return ret, nil
}

// TransactionBodyToUtxorpcV1Beta converts a transaction body alone: the result
// has no witnesses or auxiliary data. It does not call UtxorpcV1Beta on tx.
func TransactionBodyToUtxorpcV1Beta(tx TransactionBody) (*v1beta.Tx, error) {
	ret, err := transactionToUtxorpcV1Beta(tx, nil, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("transaction body: %w", err)
	}
	return ret, nil
}

// TransactionOutputToUtxorpcV1Beta converts a transaction output through its
// UtxorpcV1Alpha conversion and adds its original CBOR. It does not call
// UtxorpcV1Beta on output.
func TransactionOutputToUtxorpcV1Beta(
	output TransactionOutput,
) (*v1beta.TxOutput, error) {
	ret, err := utxorpcproto.TranscodeResult[v1beta.TxOutput](
		ConvertTransactionOutputToUtxorpcV1Alpha(output),
	)
	if err != nil {
		return nil, err
	}
	completeOutputV1Beta(ret, output)
	return ret, nil
}

// completeOutputV1Beta sets the original CBOR of an output, when it was
// decoded, which v1alpha has no field for.
func completeOutputV1Beta(dst *v1beta.TxOutput, src TransactionOutput) {
	if raw := src.Cbor(); len(raw) > 0 {
		dst.OriginalCbor = bytes.Clone(raw)
	}
}

func transactionToUtxorpcV1Beta(
	tx TransactionBody,
	witnesses TransactionWitnessSet,
	metadata TransactionMetadatum,
	aux AuxiliaryData,
) (*v1beta.Tx, error) {
	old, err := TransactionBodyToUtxorpc(tx)
	if err != nil {
		return nil, fmt.Errorf("body: %w", err)
	}
	ret := &v1beta.Tx{Hash: bytes.Clone(old.GetHash())}
	if ret.Inputs, err = utxorpcproto.TranscodeAll[v1beta.TxInput](
		old.GetInputs(),
	); err != nil {
		return nil, fmt.Errorf("inputs: %w", err)
	}
	if ret.ReferenceInputs, err = utxorpcproto.TranscodeAll[v1beta.TxInput](
		old.GetReferenceInputs(),
	); err != nil {
		return nil, fmt.Errorf("reference inputs: %w", err)
	}
	if ret.Outputs, err = utxorpcproto.TranscodeAll[v1beta.TxOutput](
		old.GetOutputs(),
	); err != nil {
		return nil, fmt.Errorf("outputs: %w", err)
	}
	for i, output := range tx.Outputs() {
		completeOutputV1Beta(ret.GetOutputs()[i], output)
	}
	for _, c := range tx.Certificates() {
		cert, err := convertCertificateToUtxorpcV1Beta(c)
		if err != nil {
			return nil, fmt.Errorf("certificates: %w", err)
		}
		ret.Certificates = append(ret.Certificates, cert)
	}
	if ret.Withdrawals, err = utxorpcproto.TranscodeAll[v1beta.Withdrawal](
		old.GetWithdrawals(),
	); err != nil {
		return nil, fmt.Errorf("withdrawals: %w", err)
	}
	if ret.Mint, err = mintToUtxorpcV1Beta(tx.AssetMint()); err != nil {
		return nil, fmt.Errorf("mint: %w", err)
	}
	if ret.Proposals, err = proposalsToUtxorpcV1Beta(
		old.GetProposals(),
	); err != nil {
		return nil, fmt.Errorf("proposals: %w", err)
	}
	votes, err := votesToUtxorpcV1(tx.VotingProcedures())
	if err != nil {
		return nil, fmt.Errorf("votes: %w", err)
	}
	if ret.Votes, err = utxorpcproto.TranscodeAll[v1beta.VoterVotes](
		votes,
	); err != nil {
		return nil, fmt.Errorf("votes: %w", err)
	}
	if ret.Collateral, err = utxorpcproto.Transcode[v1beta.Collateral](
		old.GetCollateral(),
	); err != nil {
		return nil, fmt.Errorf("collateral: %w", err)
	}
	if output := tx.CollateralReturn(); output != nil {
		completeOutputV1Beta(ret.GetCollateral().GetCollateralReturn(), output)
	}
	if ret.Fee, err = utxorpcproto.Transcode[v1beta.BigInt](
		old.GetFee(),
	); err != nil {
		return nil, fmt.Errorf("fee: %w", err)
	}
	if ret.Validity, err = utxorpcproto.Transcode[v1beta.TxValidity](
		old.GetValidity(),
	); err != nil {
		return nil, fmt.Errorf("validity: %w", err)
	}
	if ret.Witnesses, err = witnessSetToUtxorpcV1Beta(witnesses); err != nil {
		return nil, fmt.Errorf("witness set: %w", err)
	}
	oldAux, err := auxDataToUtxorpc(metadata, aux)
	if err != nil {
		return nil, fmt.Errorf("auxiliary data: %w", err)
	}
	if ret.Auxiliary, err = utxorpcproto.Transcode[v1beta.AuxData](
		oldAux,
	); err != nil {
		return nil, fmt.Errorf("auxiliary data: %w", err)
	}
	attachRedeemersV1Beta(tx, ret)
	return ret, nil
}

// mintToUtxorpcV1Beta converts the minted assets, whose quantity v1beta keeps
// in Asset.quantity.
func mintToUtxorpcV1Beta(
	assets *MultiAsset[MultiAssetTypeMint],
) ([]*v1beta.Multiasset, error) {
	if assets == nil {
		return nil, nil
	}
	var ret []*v1beta.Multiasset
	for _, policy := range assets.Policies() {
		multiasset := &v1beta.Multiasset{PolicyId: policy.Bytes()}
		for _, name := range assets.Assets(policy) {
			quantity, err := utxorpcproto.Transcode[v1beta.BigInt](
				BigIntToUtxorpcBigInt(assets.Asset(policy, name)),
			)
			if err != nil {
				return nil, err
			}
			multiasset.Assets = append(
				multiasset.Assets,
				&v1beta.Asset{Name: name, Quantity: quantity},
			)
		}
		ret = append(ret, multiasset)
	}
	return ret, nil
}

// proposalsToUtxorpcV1Beta converts the v1alpha proposals; only the info
// governance action differs. It clears the action of each proposal in old.
func proposalsToUtxorpcV1Beta(
	old []*v1alpha.GovernanceActionProposal,
) ([]*v1beta.GovernanceActionProposal, error) {
	var ret []*v1beta.GovernanceActionProposal
	for _, proposal := range old {
		oldAction := proposal.GetGovAction()
		proposal.GovAction = nil
		converted, err := utxorpcproto.Transcode[v1beta.GovernanceActionProposal](
			proposal,
		)
		if err != nil {
			return nil, err
		}
		if converted.GovAction, err = govActionToUtxorpcV1Beta(
			oldAction,
		); err != nil {
			return nil, fmt.Errorf("governance action: %w", err)
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

func govActionToUtxorpcV1Beta(
	old *v1alpha.GovernanceAction,
) (*v1beta.GovernanceAction, error) {
	if _, ok := old.GetGovernanceAction().(*v1alpha.GovernanceAction_InfoAction); ok {
		return &v1beta.GovernanceAction{
			GovernanceAction: &v1beta.GovernanceAction_InfoAction{
				InfoAction: &v1beta.InfoAction{},
			},
		}, nil
	}
	return utxorpcproto.Transcode[v1beta.GovernanceAction](old)
}

// witnessSetToUtxorpcV1Beta converts the witness set, adding the bootstrap
// witnesses and the redeemers of every purpose v1beta has.
func witnessSetToUtxorpcV1Beta(
	ws TransactionWitnessSet,
) (*v1beta.WitnessSet, error) {
	if ws == nil {
		return nil, nil
	}
	old, err := witnessSetToUtxorpc(ws)
	if err != nil {
		return nil, err
	}
	ret, err := utxorpcproto.Transcode[v1beta.WitnessSet](old)
	if err != nil {
		return nil, err
	}
	for _, w := range ws.Bootstrap() {
		ret.BootstrapWitnesses = append(
			ret.BootstrapWitnesses,
			&v1beta.BootstrapWitness{
				Vkey:       bytes.Clone(w.PublicKey),
				Signature:  bytes.Clone(w.Signature),
				ChainCode:  bytes.Clone(w.ChainCode),
				Attributes: bytes.Clone(w.Attributes),
			},
		)
	}
	if ws.Redeemers() == nil {
		return ret, nil
	}
	for key, value := range ws.Redeemers().Iter() {
		purpose, ok := redeemerPurposeToUtxorpcV1Beta(key.Tag)
		if !ok {
			continue
		}
		payload, err := plutusDataToUtxorpcV1Beta(value.Data.Data)
		if err != nil {
			return nil, fmt.Errorf("redeemer payload: %w", err)
		}
		if value.ExUnits.Memory < 0 || value.ExUnits.Steps < 0 {
			return nil, errors.New("redeemer execution units are negative")
		}
		ret.Redeemers = append(ret.Redeemers, &v1beta.Redeemer{
			Purpose: purpose,
			Payload: payload,
			Index:   key.Index,
			ExUnits: &v1beta.ExUnits{
				Memory: uint64(value.ExUnits.Memory),
				Steps:  uint64(value.ExUnits.Steps),
			},
			OriginalCbor: bytes.Clone(value.Data.Cbor()),
		})
	}
	return ret, nil
}

func plutusDataToUtxorpcV1Beta(
	pd data.PlutusData,
) (*v1beta.PlutusData, error) {
	return utxorpcproto.TranscodeResult[v1beta.PlutusData](
		PlutusDataToUtxorpc(pd),
	)
}

// redeemerPurposeToUtxorpcV1Beta maps a redeemer tag to its v1beta purpose.
// It reports false for the guarding tag, which v1beta has no purpose for.
func redeemerPurposeToUtxorpcV1Beta(
	tag RedeemerTag,
) (v1beta.RedeemerPurpose, bool) {
	switch tag {
	case RedeemerTagSpend:
		return v1beta.RedeemerPurpose_REDEEMER_PURPOSE_SPEND, true
	case RedeemerTagMint:
		return v1beta.RedeemerPurpose_REDEEMER_PURPOSE_MINT, true
	case RedeemerTagCert:
		return v1beta.RedeemerPurpose_REDEEMER_PURPOSE_CERT, true
	case RedeemerTagReward:
		return v1beta.RedeemerPurpose_REDEEMER_PURPOSE_REWARD, true
	case RedeemerTagVoting:
		return v1beta.RedeemerPurpose_REDEEMER_PURPOSE_VOTE, true
	case RedeemerTagProposing:
		return v1beta.RedeemerPurpose_REDEEMER_PURPOSE_PROPOSE, true
	case RedeemerTagGuarding:
	}
	return v1beta.RedeemerPurpose_REDEEMER_PURPOSE_UNSPECIFIED, false
}

// attachRedeemersV1Beta also sets each spend, reward and certificate redeemer
// on the item it applies to. The other purposes have no per-item field in
// v1beta.
func attachRedeemersV1Beta(tx TransactionBody, ret *v1beta.Tx) {
	sortedInputs := RedeemerInputOrder(tx.Inputs())
	for _, redeemer := range ret.GetWitnesses().GetRedeemers() {
		// Compared as uint64: int(Index) is negative on 32-bit builds for
		// indexes above the int32 range.
		idx := uint64(redeemer.GetIndex())
		inRange := func(n int) bool { return idx < uint64(n) } // #nosec G115 -- n is a length
		switch redeemer.GetPurpose() {
		case v1beta.RedeemerPurpose_REDEEMER_PURPOSE_SPEND:
			if inRange(len(sortedInputs)) {
				ret.Inputs[sortedInputs[idx]].Redeemer = redeemer
			}
		case v1beta.RedeemerPurpose_REDEEMER_PURPOSE_REWARD:
			if inRange(len(ret.GetWithdrawals())) {
				ret.Withdrawals[idx].Redeemer = redeemer
			}
		case v1beta.RedeemerPurpose_REDEEMER_PURPOSE_CERT:
			if inRange(len(ret.GetCertificates())) {
				ret.Certificates[idx].Redeemer = redeemer
			}
		case v1beta.RedeemerPurpose_REDEEMER_PURPOSE_UNSPECIFIED,
			v1beta.RedeemerPurpose_REDEEMER_PURPOSE_MINT,
			v1beta.RedeemerPurpose_REDEEMER_PURPOSE_VOTE,
			v1beta.RedeemerPurpose_REDEEMER_PURPOSE_PROPOSE:
		}
	}
}

// UtxorpcV1Beta returns nil: the base body holds no fields to convert. Bodies
// embedding it override the method.
func (b *TransactionBodyBase) UtxorpcV1Beta() (*v1beta.Tx, error) {
	return nil, nil
}
