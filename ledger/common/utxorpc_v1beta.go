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
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1beta "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
)

// The interfaces below are optional extensions of Block, Transaction,
// TransactionBody, TransactionInput, TransactionOutput, Certificate and
// ProtocolParameters, like their UtxorpcV1Alpha and UtxorpcV1 counterparts.
// The base interfaces only carry the legacy Utxorpc method, so adding
// UtxorpcV1Beta to them would break every external implementation. Every
// ledger type in this module satisfies the matching extension interface; a
// consumer holding a base interface value reaches the explicit conversion with
// a type assertion:
//
//	if b, ok := block.(common.BlockUtxorpcV1Beta); ok {
//		pb, err := b.UtxorpcV1Beta()
//		...
//	}
//
// There is no extension interface for parameter change governance actions:
// the v1beta parameter change action carries a PParams message, which the
// v1alpha conversion of the action already produces.

// BlockUtxorpcV1Beta converts a Block to the utxorpc v1beta Cardano type.
type BlockUtxorpcV1Beta interface {
	UtxorpcV1Beta() (*v1beta.Block, error)
}

// TransactionUtxorpcV1Beta converts a Transaction to the utxorpc v1beta
// Cardano type.
type TransactionUtxorpcV1Beta interface {
	UtxorpcV1Beta() (*v1beta.Tx, error)
}

// TransactionBodyUtxorpcV1Beta converts a TransactionBody to the utxorpc
// v1beta Cardano type. The result carries no witnesses or auxiliary data.
type TransactionBodyUtxorpcV1Beta interface {
	UtxorpcV1Beta() (*v1beta.Tx, error)
}

// TransactionInputUtxorpcV1Beta converts a TransactionInput to the utxorpc
// v1beta Cardano type.
type TransactionInputUtxorpcV1Beta interface {
	UtxorpcV1Beta() (*v1beta.TxInput, error)
}

// TransactionOutputUtxorpcV1Beta converts a TransactionOutput to the utxorpc
// v1beta Cardano type.
type TransactionOutputUtxorpcV1Beta interface {
	UtxorpcV1Beta() (*v1beta.TxOutput, error)
}

// CertificateUtxorpcV1Beta converts a Certificate to the utxorpc v1beta
// Cardano type.
type CertificateUtxorpcV1Beta interface {
	UtxorpcV1Beta() (*v1beta.Certificate, error)
}

// ProtocolParametersUtxorpcV1Beta converts ProtocolParameters to the utxorpc
// v1beta Cardano type.
type ProtocolParametersUtxorpcV1Beta interface {
	UtxorpcV1Beta() (*v1beta.PParams, error)
}

// ConvertBlockToUtxorpcV1Beta converts block with UtxorpcV1Beta when it
// implements BlockUtxorpcV1Beta, and with BlockToUtxorpcV1Beta otherwise (for
// example an external Block implementation).
func ConvertBlockToUtxorpcV1Beta(block Block) (*v1beta.Block, error) {
	if c, ok := block.(BlockUtxorpcV1Beta); ok {
		return c.UtxorpcV1Beta()
	}
	return BlockToUtxorpcV1Beta(block)
}

// ConvertTransactionToUtxorpcV1Beta converts tx with UtxorpcV1Beta when it
// implements TransactionUtxorpcV1Beta, and with TransactionToUtxorpcV1Beta
// otherwise.
func ConvertTransactionToUtxorpcV1Beta(tx Transaction) (*v1beta.Tx, error) {
	if c, ok := tx.(TransactionUtxorpcV1Beta); ok {
		return c.UtxorpcV1Beta()
	}
	return TransactionToUtxorpcV1Beta(tx)
}

// ConvertTransactionOutputToUtxorpcV1Beta converts output with UtxorpcV1Beta
// when it implements TransactionOutputUtxorpcV1Beta, and with
// TransactionOutputToUtxorpcV1Beta otherwise.
func ConvertTransactionOutputToUtxorpcV1Beta(
	output TransactionOutput,
) (*v1beta.TxOutput, error) {
	if c, ok := output.(TransactionOutputUtxorpcV1Beta); ok {
		return c.UtxorpcV1Beta()
	}
	return TransactionOutputToUtxorpcV1Beta(output)
}

// ConvertProtocolParametersToUtxorpcV1Beta converts params with UtxorpcV1Beta
// when it implements ProtocolParametersUtxorpcV1Beta, and with
// ProtocolParametersToUtxorpcV1Beta otherwise.
func ConvertProtocolParametersToUtxorpcV1Beta(
	params ProtocolParameters,
) (*v1beta.PParams, error) {
	if c, ok := params.(ProtocolParametersUtxorpcV1Beta); ok {
		return c.UtxorpcV1Beta()
	}
	return ProtocolParametersToUtxorpcV1Beta(params)
}

func convertCertificateToUtxorpcV1Beta(
	cert Certificate,
) (*v1beta.Certificate, error) {
	if c, ok := cert.(CertificateUtxorpcV1Beta); ok {
		return c.UtxorpcV1Beta()
	}
	return utxorpcproto.TranscodeResult[v1beta.Certificate](
		convertCertificateToUtxorpcV1Alpha(cert),
	)
}

// ProtocolParametersToUtxorpcV1Beta converts protocol parameters through their
// UtxorpcV1Alpha conversion, or the legacy Utxorpc method when they have none,
// which has the same wire format in v1beta. It does not call UtxorpcV1Beta, so
// ProtocolParametersUtxorpcV1Beta implementations can use it as their base.
func ProtocolParametersToUtxorpcV1Beta(
	params ProtocolParameters,
) (*v1beta.PParams, error) {
	old, err := convertProtocolParametersToUtxorpcV1Alpha(params)
	if err != nil {
		return nil, fmt.Errorf("protocol parameters: %w", err)
	}
	return utxorpcproto.Transcode[v1beta.PParams](old)
}
