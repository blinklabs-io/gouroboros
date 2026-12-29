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
	"math/big"

	"github.com/blinklabs-io/gouroboros/ledger/internal/utxorpcproto"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
)

// The interfaces below are optional extensions of Block, Transaction,
// TransactionBody, TransactionInput, TransactionOutput, Certificate and
// ProtocolParameters, like their UtxorpcV1Alpha counterparts. The base
// interfaces only carry the legacy Utxorpc method, so adding UtxorpcV1 to them
// would break every external implementation. Every ledger type in this module
// satisfies the matching extension interface; a consumer holding a base
// interface value reaches the explicit conversion with a type assertion:
//
//	if b, ok := block.(common.BlockUtxorpcV1); ok {
//		pb, err := b.UtxorpcV1()
//		...
//	}

// BlockUtxorpcV1 converts a Block to the utxorpc v1 Cardano type.
type BlockUtxorpcV1 interface {
	UtxorpcV1() (*v1.Block, error)
}

// TransactionUtxorpcV1 converts a Transaction to the utxorpc v1 Cardano type.
type TransactionUtxorpcV1 interface {
	UtxorpcV1() (*v1.Tx, error)
}

// TransactionBodyUtxorpcV1 converts a TransactionBody to the utxorpc v1
// Cardano type. The result carries no witnesses or auxiliary data.
type TransactionBodyUtxorpcV1 interface {
	UtxorpcV1() (*v1.Tx, error)
}

// TransactionInputUtxorpcV1 converts a TransactionInput to the utxorpc v1
// Cardano type.
type TransactionInputUtxorpcV1 interface {
	UtxorpcV1() (*v1.TxInput, error)
}

// TransactionOutputUtxorpcV1 converts a TransactionOutput to the utxorpc v1
// Cardano type.
type TransactionOutputUtxorpcV1 interface {
	UtxorpcV1() (*v1.TxOutput, error)
}

// CertificateUtxorpcV1 converts a Certificate to the utxorpc v1 Cardano type.
type CertificateUtxorpcV1 interface {
	UtxorpcV1() (*v1.Certificate, error)
}

// ProtocolParametersUtxorpcV1 converts ProtocolParameters to the utxorpc v1
// Cardano type.
type ProtocolParametersUtxorpcV1 interface {
	UtxorpcV1() (*v1.PParams, error)
}

// ParameterChangeGovActionUtxorpcV1 is implemented by the era parameter change
// actions, whose parameter update types live outside this package.
type ParameterChangeGovActionUtxorpcV1 interface {
	ProtocolParamUpdateUtxorpcV1() (*v1.PParamsUpdate, error)
}

// ConvertBlockToUtxorpcV1 converts block with UtxorpcV1 when it implements
// BlockUtxorpcV1, and with BlockToUtxorpcV1 otherwise (for example an external
// Block implementation).
func ConvertBlockToUtxorpcV1(block Block) (*v1.Block, error) {
	if c, ok := block.(BlockUtxorpcV1); ok {
		return c.UtxorpcV1()
	}
	return BlockToUtxorpcV1(block)
}

// ConvertTransactionToUtxorpcV1 converts tx with UtxorpcV1 when it implements
// TransactionUtxorpcV1, and with TransactionToUtxorpcV1 otherwise.
func ConvertTransactionToUtxorpcV1(tx Transaction) (*v1.Tx, error) {
	if c, ok := tx.(TransactionUtxorpcV1); ok {
		return c.UtxorpcV1()
	}
	return TransactionToUtxorpcV1(tx)
}

// ConvertTransactionOutputToUtxorpcV1 converts output with UtxorpcV1 when it
// implements TransactionOutputUtxorpcV1, and with TransactionOutputToUtxorpcV1
// otherwise.
func ConvertTransactionOutputToUtxorpcV1(
	output TransactionOutput,
) (*v1.TxOutput, error) {
	if c, ok := output.(TransactionOutputUtxorpcV1); ok {
		return c.UtxorpcV1()
	}
	return TransactionOutputToUtxorpcV1(output)
}

// ConvertProtocolParametersToUtxorpcV1 converts params with UtxorpcV1 when it
// implements ProtocolParametersUtxorpcV1, and with
// ProtocolParametersToUtxorpcV1 otherwise.
func ConvertProtocolParametersToUtxorpcV1(
	params ProtocolParameters,
) (*v1.PParams, error) {
	if c, ok := params.(ProtocolParametersUtxorpcV1); ok {
		return c.UtxorpcV1()
	}
	return ProtocolParametersToUtxorpcV1(params)
}

func convertCertificateToUtxorpcV1(cert Certificate) (*v1.Certificate, error) {
	if c, ok := cert.(CertificateUtxorpcV1); ok {
		return c.UtxorpcV1()
	}
	old, err := convertCertificateToUtxorpcV1Alpha(cert)
	if err != nil {
		return nil, err
	}
	return utxorpcproto.Transcode[v1.Certificate](old)
}

// ProtocolParametersToUtxorpcV1 converts protocol parameters through their
// UtxorpcV1Alpha conversion, or the legacy Utxorpc method when they have none.
// It does not call UtxorpcV1, so ProtocolParametersUtxorpcV1 implementations
// can use it as their base. Era-specific fields are left to the caller.
func ProtocolParametersToUtxorpcV1(
	params ProtocolParameters,
) (*v1.PParams, error) {
	old, err := convertProtocolParametersToUtxorpcV1Alpha(params)
	if err != nil {
		return nil, fmt.Errorf("protocol parameters: %w", err)
	}
	return utxorpcproto.Transcode[v1.PParams](old)
}

// BigIntToUtxorpcV1BigInt converts a big integer to the utxorpc v1 form.
func BigIntToUtxorpcV1BigInt(v *big.Int) (*v1.BigInt, error) {
	return utxorpcproto.Transcode[v1.BigInt](BigIntToUtxorpcBigInt(v))
}
