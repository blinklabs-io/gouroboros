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
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

// BlockToUtxorpcV1 converts a block and the transactions it carries. The
// timestamp is left unset, as it depends on the network's slot configuration.
// It does not call UtxorpcV1 on block, so BlockUtxorpcV1 implementations can
// use it as their base; era-specific header and body fields are left to the
// caller.
func BlockToUtxorpcV1(block Block) (*v1.Block, error) {
	var txs []*v1.Tx
	for _, t := range block.Transactions() {
		tx, err := ConvertTransactionToUtxorpcV1(t)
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

// TransactionToUtxorpcV1 converts a transaction, including its witnesses and
// auxiliary data. It does not call UtxorpcV1 on tx, so TransactionUtxorpcV1
// implementations can use it as their base; era-specific fields are left to
// the caller.
func TransactionToUtxorpcV1(tx Transaction) (*v1.Tx, error) {
	body, collateral, err := TransactionCommonToUtxorpcV1(
		tx,
		tx.Witnesses(),
		tx.Metadata(),
		tx.AuxiliaryData(),
	)
	if err != nil {
		return nil, fmt.Errorf("transaction: %w", err)
	}
	fee, err := BigIntToUtxorpcV1BigInt(tx.Fee())
	if err != nil {
		return nil, fmt.Errorf("transaction fee: %w", err)
	}
	return &v1.Tx{
		Common:     body,
		Collateral: collateral,
		Fee:        fee,
		Successful: tx.IsValid(),
	}, nil
}

// TransactionBodyToUtxorpcV1 converts a transaction body alone: the result has
// no witnesses or auxiliary data. It does not call UtxorpcV1 on tx.
func TransactionBodyToUtxorpcV1(tx TransactionBody) (*v1.Tx, error) {
	body, collateral, err := TransactionCommonToUtxorpcV1(tx, nil, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("transaction body: %w", err)
	}
	fee, err := BigIntToUtxorpcV1BigInt(tx.Fee())
	if err != nil {
		return nil, fmt.Errorf("transaction fee: %w", err)
	}
	return &v1.Tx{Common: body, Collateral: collateral, Fee: fee}, nil
}

// TransactionOutputToUtxorpcV1 converts a transaction output through its
// UtxorpcV1Alpha conversion and completes the fields that form lacks. It does
// not call UtxorpcV1 on output.
func TransactionOutputToUtxorpcV1(
	output TransactionOutput,
) (*v1.TxOutput, error) {
	old, err := ConvertTransactionOutputToUtxorpcV1Alpha(output)
	if err != nil {
		return nil, err
	}
	ret, err := utxorpcproto.Transcode[v1.TxOutput](old)
	if err != nil {
		return nil, err
	}
	if err := completeOutputV1(ret, output); err != nil {
		return nil, err
	}
	return ret, nil
}

// completeOutputV1 sets the fields of an output that its v1alpha form lacks:
// the original CBOR, when the output was decoded, and the reference script,
// which the v1alpha conversion omits when v1alpha cannot express it.
func completeOutputV1(dst *v1.TxOutput, src TransactionOutput) error {
	if raw := src.Cbor(); len(raw) > 0 {
		dst.OriginalCbor = bytes.Clone(raw)
	}
	script := src.ScriptRef()
	if script == nil {
		return nil
	}
	converted, err := ScriptToUtxorpcV1(script)
	if err != nil {
		return fmt.Errorf("reference script: %w", err)
	}
	dst.Script = converted
	return nil
}

// TransactionCommonToUtxorpcV1 converts the fields a transaction shares with a
// Dijkstra sub-transaction, and the collateral that only a transaction has.
// Nil witnesses, metadata and auxiliary data convert to none.
func TransactionCommonToUtxorpcV1(
	tx TransactionBody,
	witnesses TransactionWitnessSet,
	metadata TransactionMetadatum,
	aux AuxiliaryData,
) (*v1.TxCommon, *v1.Collateral, error) {
	old, err := TransactionBodyToUtxorpc(tx)
	if err != nil {
		return nil, nil, fmt.Errorf("body: %w", err)
	}
	ret := &v1.TxCommon{Hash: old.GetHash()}
	if ret.Inputs, err = utxorpcproto.TranscodeAll[v1.TxInput](
		old.GetInputs(),
	); err != nil {
		return nil, nil, fmt.Errorf("inputs: %w", err)
	}
	if ret.ReferenceInputs, err = utxorpcproto.TranscodeAll[v1.TxInput](
		old.GetReferenceInputs(),
	); err != nil {
		return nil, nil, fmt.Errorf("reference inputs: %w", err)
	}
	if ret.Outputs, err = utxorpcproto.TranscodeAll[v1.TxOutput](
		old.GetOutputs(),
	); err != nil {
		return nil, nil, fmt.Errorf("outputs: %w", err)
	}
	for i, output := range tx.Outputs() {
		if err := completeOutputV1(ret.GetOutputs()[i], output); err != nil {
			return nil, nil, fmt.Errorf("output %d: %w", i, err)
		}
	}
	for _, c := range tx.Certificates() {
		cert, err := convertCertificateToUtxorpcV1(c)
		if err != nil {
			return nil, nil, fmt.Errorf("certificates: %w", err)
		}
		ret.Certificates = append(ret.Certificates, cert)
	}
	if ret.Withdrawals, err = utxorpcproto.TranscodeAll[v1.Withdrawal](
		old.GetWithdrawals(),
	); err != nil {
		return nil, nil, fmt.Errorf("withdrawals: %w", err)
	}
	if ret.Mint, err = mintToUtxorpcV1(tx.AssetMint()); err != nil {
		return nil, nil, fmt.Errorf("mint: %w", err)
	}
	if ret.Proposals, err = proposalsToUtxorpcV1(
		tx.ProposalProcedures(),
		old,
	); err != nil {
		return nil, nil, fmt.Errorf("proposals: %w", err)
	}
	if ret.Votes, err = votesToUtxorpcV1(tx.VotingProcedures()); err != nil {
		return nil, nil, fmt.Errorf("votes: %w", err)
	}
	if err := setBodyFieldsV1(ret, tx); err != nil {
		return nil, nil, err
	}
	for _, hash := range tx.RequiredSigners() {
		credential := Credential{
			CredType:   CredentialTypeAddrKeyHash,
			Credential: hash,
		}
		guard, err := credential.UtxorpcV1()
		if err != nil {
			return nil, nil, err
		}
		ret.Guards = append(ret.Guards, guard)
	}
	validity := &v1.TxValidity{}
	if start, ok := TransactionValidityIntervalLowerBound(tx); ok {
		validity.Start = &start
	}
	if ttl, ok := TransactionValidityIntervalUpperBound(tx); ok {
		validity.Ttl = &ttl
	}
	if validity.Start != nil || validity.Ttl != nil {
		ret.Validity = validity
	}
	collateral, err := utxorpcproto.Transcode[v1.Collateral](old.GetCollateral())
	if err != nil {
		return nil, nil, fmt.Errorf("collateral: %w", err)
	}
	if output := tx.CollateralReturn(); output != nil {
		if err := completeOutputV1(
			collateral.GetCollateralReturn(),
			output,
		); err != nil {
			return nil, nil, fmt.Errorf("collateral return: %w", err)
		}
	}
	if ret.Witnesses, err = witnessSetToUtxorpcV1(witnesses); err != nil {
		return nil, nil, fmt.Errorf("witness set: %w", err)
	}
	if ret.Auxiliary, err = auxDataToUtxorpcV1(metadata, aux); err != nil {
		return nil, nil, fmt.Errorf("auxiliary data: %w", err)
	}
	attachRedeemersV1(tx, ret)
	return ret, collateral, nil
}

// setBodyFieldsV1 sets the optional body fields that v1alpha has no field for.
func setBodyFieldsV1(ret *v1.TxCommon, tx TransactionBody) error {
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
		if ret.TreasuryValue, err = BigIntToUtxorpcV1BigInt(value); err != nil {
			return fmt.Errorf("treasury value: %w", err)
		}
	}
	// A donation is a positive coin when present, so zero means absent.
	if donation := tx.Donation(); donation != nil && donation.Sign() > 0 {
		if ret.TreasuryDonation, err = BigIntToUtxorpcV1BigInt(
			donation,
		); err != nil {
			return fmt.Errorf("treasury donation: %w", err)
		}
	}
	return nil
}

func mintToUtxorpcV1(
	assets *MultiAsset[MultiAssetTypeMint],
) ([]*v1.Multiasset, error) {
	if assets == nil {
		return nil, nil
	}
	var ret []*v1.Multiasset
	for _, policy := range assets.Policies() {
		multiasset := &v1.Multiasset{PolicyId: policy.Bytes()}
		for _, name := range assets.Assets(policy) {
			quantity, err := BigIntToUtxorpcV1BigInt(assets.Asset(policy, name))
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

func witnessSetToUtxorpcV1(ws TransactionWitnessSet) (*v1.WitnessSet, error) {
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
	for _, s := range WitnessSetScripts(ws) {
		script, err := ScriptToUtxorpcV1(s)
		if err != nil {
			return nil, fmt.Errorf("script: %w", err)
		}
		ret.Script = append(ret.Script, script)
	}
	for _, d := range ws.PlutusData() {
		datum, err := PlutusDataToUtxorpcV1(d.Data)
		if err != nil {
			return nil, fmt.Errorf("plutus data: %w", err)
		}
		ret.PlutusDatums = append(ret.PlutusDatums, datum)
	}
	if ws.Redeemers() == nil {
		return ret, nil
	}
	for key, value := range ws.Redeemers().Iter() {
		payload, err := PlutusDataToUtxorpcV1(value.Data.Data)
		if err != nil {
			return nil, fmt.Errorf("redeemer payload: %w", err)
		}
		if value.ExUnits.Memory < 0 || value.ExUnits.Steps < 0 {
			return nil, errors.New("redeemer execution units are negative")
		}
		ret.Redeemers = append(ret.Redeemers, &v1.Redeemer{
			Purpose: redeemerPurposeToUtxorpcV1(key.Tag),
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

func redeemerPurposeToUtxorpcV1(tag RedeemerTag) v1.RedeemerPurpose {
	switch tag {
	case RedeemerTagSpend:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_SPEND
	case RedeemerTagMint:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_MINT
	case RedeemerTagCert:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_CERT
	case RedeemerTagReward:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_REWARD
	case RedeemerTagVoting:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_VOTE
	case RedeemerTagProposing:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_PROPOSE
	case RedeemerTagGuarding:
		return v1.RedeemerPurpose_REDEEMER_PURPOSE_GUARDING
	}
	return v1.RedeemerPurpose_REDEEMER_PURPOSE_UNSPECIFIED
}

// attachRedeemersV1 also sets each spend, reward and certificate redeemer on
// the item it applies to. The other purposes have no per-item field in v1.
func attachRedeemersV1(tx TransactionBody, ret *v1.TxCommon) {
	sortedInputs := RedeemerInputOrder(tx.Inputs())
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

func auxDataToUtxorpcV1(
	metadata TransactionMetadatum,
	aux AuxiliaryData,
) (*v1.AuxData, error) {
	ret := &v1.AuxData{}
	old, err := MetadataToUtxorpc(metadata)
	if err != nil {
		return nil, err
	}
	if ret.Metadata, err = utxorpcproto.TranscodeAll[v1.Metadata](old); err != nil {
		return nil, err
	}
	scripts, err := AuxiliaryDataScripts(aux)
	if err != nil {
		return nil, err
	}
	for _, s := range scripts {
		script, err := ScriptToUtxorpcV1(s)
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

// proposalsToUtxorpcV1 converts the proposal procedures. old holds their
// v1alpha form in the same order; only the info and parameter change actions
// differ in v1.
func proposalsToUtxorpcV1(
	procedures []ProposalProcedure,
	old *v1alpha.Tx,
) ([]*v1.GovernanceActionProposal, error) {
	var ret []*v1.GovernanceActionProposal
	for i, procedure := range procedures {
		proposal := old.GetProposals()[i]
		oldAction := proposal.GetGovAction()
		proposal.GovAction = nil
		converted, err := utxorpcproto.Transcode[v1.GovernanceActionProposal](
			proposal,
		)
		if err != nil {
			return nil, err
		}
		if converted.GovAction, err = govActionToUtxorpcV1(
			procedure.GovAction(),
			oldAction,
		); err != nil {
			return nil, fmt.Errorf("governance action: %w", err)
		}
		ret = append(ret, converted)
	}
	return ret, nil
}

// UtxorpcV1 returns nil: the base body holds no fields to convert. Bodies
// embedding it override the method.
func (b *TransactionBodyBase) UtxorpcV1() (*v1.Tx, error) {
	return nil, nil
}
