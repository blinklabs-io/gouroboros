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
	utxorpc "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

// The interfaces below are optional extensions of Block, Transaction,
// TransactionBody, TransactionInput, TransactionOutput, Certificate and
// ProtocolParameters. The base interfaces only carry the legacy Utxorpc
// method, so adding UtxorpcV1Alpha to them would break every external
// implementation. Every ledger type in this module satisfies the matching
// extension interface; a consumer holding a base interface value reaches the
// explicit conversion with a type assertion:
//
//	if b, ok := block.(common.BlockUtxorpcV1Alpha); ok {
//		pb, err := b.UtxorpcV1Alpha()
//		...
//	}

// BlockUtxorpcV1Alpha converts a Block to the utxorpc v1alpha Cardano type.
type BlockUtxorpcV1Alpha interface {
	UtxorpcV1Alpha() (*utxorpc.Block, error)
}

// TransactionUtxorpcV1Alpha converts a Transaction to the utxorpc v1alpha
// Cardano type.
type TransactionUtxorpcV1Alpha interface {
	UtxorpcV1Alpha() (*utxorpc.Tx, error)
}

// TransactionBodyUtxorpcV1Alpha converts a TransactionBody to the utxorpc
// v1alpha Cardano type.
type TransactionBodyUtxorpcV1Alpha interface {
	UtxorpcV1Alpha() (*utxorpc.Tx, error)
}

// TransactionInputUtxorpcV1Alpha converts a TransactionInput to the utxorpc
// v1alpha Cardano type.
type TransactionInputUtxorpcV1Alpha interface {
	UtxorpcV1Alpha() (*utxorpc.TxInput, error)
}

// TransactionOutputUtxorpcV1Alpha converts a TransactionOutput to the utxorpc
// v1alpha Cardano type.
type TransactionOutputUtxorpcV1Alpha interface {
	UtxorpcV1Alpha() (*utxorpc.TxOutput, error)
}

// CertificateUtxorpcV1Alpha converts a Certificate to the utxorpc v1alpha
// Cardano type.
type CertificateUtxorpcV1Alpha interface {
	UtxorpcV1Alpha() (*utxorpc.Certificate, error)
}

// ProtocolParametersUtxorpcV1Alpha converts ProtocolParameters to the utxorpc
// v1alpha Cardano type.
type ProtocolParametersUtxorpcV1Alpha interface {
	UtxorpcV1Alpha() (*utxorpc.PParams, error)
}

// ConvertTransactionToUtxorpcV1Alpha converts tx with UtxorpcV1Alpha when it
// implements TransactionUtxorpcV1Alpha, and with the legacy Utxorpc method
// otherwise (for example an external Transaction implementation).
func ConvertTransactionToUtxorpcV1Alpha(tx Transaction) (*utxorpc.Tx, error) {
	if c, ok := tx.(TransactionUtxorpcV1Alpha); ok {
		return c.UtxorpcV1Alpha()
	}
	return tx.Utxorpc()
}

// ConvertTransactionOutputToUtxorpcV1Alpha converts output with
// UtxorpcV1Alpha when it implements TransactionOutputUtxorpcV1Alpha, and with
// the legacy Utxorpc method otherwise.
func ConvertTransactionOutputToUtxorpcV1Alpha(
	output TransactionOutput,
) (*utxorpc.TxOutput, error) {
	if c, ok := output.(TransactionOutputUtxorpcV1Alpha); ok {
		return c.UtxorpcV1Alpha()
	}
	return output.Utxorpc()
}

func convertTransactionInputToUtxorpcV1Alpha(
	input TransactionInput,
) (*utxorpc.TxInput, error) {
	if c, ok := input.(TransactionInputUtxorpcV1Alpha); ok {
		return c.UtxorpcV1Alpha()
	}
	return input.Utxorpc()
}

func convertCertificateToUtxorpcV1Alpha(
	cert Certificate,
) (*utxorpc.Certificate, error) {
	if c, ok := cert.(CertificateUtxorpcV1Alpha); ok {
		return c.UtxorpcV1Alpha()
	}
	return cert.Utxorpc()
}

func convertProtocolParametersToUtxorpcV1Alpha(
	params ProtocolParameters,
) (*utxorpc.PParams, error) {
	if c, ok := params.(ProtocolParametersUtxorpcV1Alpha); ok {
		return c.UtxorpcV1Alpha()
	}
	return params.Utxorpc()
}

// utxorpcDispatch selects how the nested inputs, outputs and certificates of a
// transaction convert to v1alpha messages.
type utxorpcDispatch struct {
	input  func(TransactionInput) (*utxorpc.TxInput, error)
	output func(TransactionOutput) (*utxorpc.TxOutput, error)
	cert   func(Certificate) (*utxorpc.Certificate, error)
}

// legacyUtxorpcDispatch calls the Utxorpc method of every nested value, as
// the legacy conversions did before the explicit methods existed. A value that
// embeds a ledger type and overrides only Utxorpc is therefore honored.
var legacyUtxorpcDispatch = utxorpcDispatch{
	input: func(i TransactionInput) (*utxorpc.TxInput, error) {
		return i.Utxorpc()
	},
	output: func(o TransactionOutput) (*utxorpc.TxOutput, error) {
		return o.Utxorpc()
	},
	cert: func(c Certificate) (*utxorpc.Certificate, error) {
		return c.Utxorpc()
	},
}

// extensionUtxorpcDispatch prefers the UtxorpcV1Alpha method of every nested
// value and falls back to Utxorpc.
var extensionUtxorpcDispatch = utxorpcDispatch{
	input:  convertTransactionInputToUtxorpcV1Alpha,
	output: ConvertTransactionOutputToUtxorpcV1Alpha,
	cert:   convertCertificateToUtxorpcV1Alpha,
}
