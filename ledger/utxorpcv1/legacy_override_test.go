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

package utxorpcv1_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
)

var (
	errOverride    = errors.New("override failed")
	overrideMarker = []byte("override")
)

// Each wrapper embeds a ledger type, which promotes its UtxorpcV1Alpha, and
// overrides only the legacy Utxorpc method.

type shelleyOutputWrapper struct {
	shelley.ShelleyTransactionOutput
	fail bool
}

func (o shelleyOutputWrapper) Utxorpc() (*v1alpha.TxOutput, error) {
	if o.fail {
		return nil, errOverride
	}
	return &v1alpha.TxOutput{Address: overrideMarker}, nil
}

type maryOutputWrapper struct {
	mary.MaryTransactionOutput
	fail bool
}

func (o maryOutputWrapper) Utxorpc() (*v1alpha.TxOutput, error) {
	if o.fail {
		return nil, errOverride
	}
	return &v1alpha.TxOutput{Address: overrideMarker}, nil
}

type inputWrapper struct {
	shelley.ShelleyTransactionInput
	fail bool
}

func (i inputWrapper) Utxorpc() (*v1alpha.TxInput, error) {
	if i.fail {
		return nil, errOverride
	}
	return &v1alpha.TxInput{TxHash: overrideMarker}, nil
}

type certWrapper struct {
	common.StakeRegistrationCertificate
	fail bool
}

func (c certWrapper) Utxorpc() (*v1alpha.Certificate, error) {
	if c.fail {
		return nil, errOverride
	}
	return &v1alpha.Certificate{
		Certificate: &v1alpha.Certificate_StakeRegistration{
			StakeRegistration: &v1alpha.StakeCredential{
				StakeCredential: &v1alpha.StakeCredential_AddrKeyHash{
					AddrKeyHash: overrideMarker,
				},
			},
		},
	}, nil
}

// failKind selects which nested values of a wrappedBodyTx return an error from
// their Utxorpc override.
type failKind int

const (
	failNone failKind = iota
	failInput
	failRefInput
	failOutput
	failCertificate
	failCollateral
	failCollateralReturn
	failEverything
)

func (k failKind) fails(which failKind) bool {
	return k == failEverything || k == which
}

// wrappedBodyTx is a transaction whose inputs, reference inputs, outputs,
// collateral and certificates are the wrappers above.
type wrappedBodyTx struct {
	externalTx
	inputs     []common.TransactionInput
	refInputs  []common.TransactionInput
	outputs    []common.TransactionOutput
	collateral []common.TransactionInput
	colReturn  common.TransactionOutput
	certs      []common.Certificate
}

func (t *wrappedBodyTx) Inputs() []common.TransactionInput { return t.inputs }

func (t *wrappedBodyTx) ReferenceInputs() []common.TransactionInput {
	return t.refInputs
}

func (t *wrappedBodyTx) Outputs() []common.TransactionOutput { return t.outputs }

func (t *wrappedBodyTx) Collateral() []common.TransactionInput {
	return t.collateral
}

func (t *wrappedBodyTx) CollateralReturn() common.TransactionOutput {
	return t.colReturn
}

func (t *wrappedBodyTx) Certificates() []common.Certificate { return t.certs }

func newWrappedTx(t *testing.T, fail failKind) *wrappedBodyTx {
	t.Helper()
	addr, err := common.NewAddress(
		"addr1qytna5k2fq9ler0fuk45j7zfwv7t2zwhp777nvdjqqfr5tz8ztpwnk8zq5ngetcz5k5mckgkajnygtsra9aej2h3ek5seupmvd",
	)
	require.NoError(t, err)
	out := shelley.ShelleyTransactionOutput{
		OutputAddress: addr,
		OutputAmount:  5,
	}
	maryOut := mary.MaryTransactionOutput{
		OutputAddress: addr,
		OutputAmount:  mary.MaryTransactionOutputValue{Amount: 6},
	}
	return &wrappedBodyTx{
		externalTx: externalTx{utxorpcCalls: new(int)},
		inputs: []common.TransactionInput{
			inputWrapper{fail: fail.fails(failInput)},
		},
		refInputs: []common.TransactionInput{
			inputWrapper{fail: fail.fails(failRefInput)},
		},
		outputs: []common.TransactionOutput{
			shelleyOutputWrapper{
				ShelleyTransactionOutput: out,
				fail:                     fail.fails(failOutput),
			},
			maryOutputWrapper{
				MaryTransactionOutput: maryOut,
				fail:                  fail.fails(failOutput),
			},
		},
		collateral: []common.TransactionInput{
			inputWrapper{fail: fail.fails(failCollateral)},
		},
		colReturn: shelleyOutputWrapper{
			ShelleyTransactionOutput: out,
			fail:                     fail.fails(failCollateralReturn),
		},
		certs: []common.Certificate{
			certWrapper{fail: fail.fails(failCertificate)},
		},
	}
}

func TestLegacyConversionHonorsUtxorpcOverrides(t *testing.T) {
	t.Parallel()
	legacy := map[string]func(common.Transaction) (*v1alpha.Tx, error){
		"TransactionBodyToUtxorpc": func(tx common.Transaction) (*v1alpha.Tx, error) {
			return common.TransactionBodyToUtxorpc(tx)
		},
		"TransactionToUtxorpc": common.TransactionToUtxorpc,
	}
	for name, convert := range legacy {
		t.Run(name+" custom value", func(t *testing.T) {
			t.Parallel()
			got, err := convert(newWrappedTx(t, failNone))
			require.NoError(t, err)
			require.Len(t, got.GetInputs(), 1)
			require.Equal(t, overrideMarker, got.GetInputs()[0].GetTxHash())
			require.Len(t, got.GetReferenceInputs(), 1)
			require.Equal(
				t,
				overrideMarker,
				got.GetReferenceInputs()[0].GetTxHash(),
			)
			require.Len(t, got.GetOutputs(), 2)
			for _, o := range got.GetOutputs() {
				require.Equal(t, overrideMarker, o.GetAddress())
			}
			require.Len(t, got.GetCertificates(), 1)
			require.Equal(
				t,
				overrideMarker,
				got.GetCertificates()[0].GetStakeRegistration().GetAddrKeyHash(),
			)
			require.Len(t, got.GetCollateral().GetCollateral(), 1)
			require.Equal(
				t,
				overrideMarker,
				got.GetCollateral().GetCollateral()[0].GetTxHash(),
			)
			require.Equal(
				t,
				overrideMarker,
				got.GetCollateral().GetCollateralReturn().GetAddress(),
			)
		})
		for _, kind := range []failKind{
			failInput, failRefInput, failOutput, failCertificate,
			failCollateral, failCollateralReturn,
		} {
			t.Run(fmt.Sprintf("%s error %d", name, kind), func(t *testing.T) {
				t.Parallel()
				_, err := convert(newWrappedTx(t, kind))
				require.ErrorIs(t, err, errOverride)
			})
		}
	}
}

// The explicit conversions prefer the promoted UtxorpcV1Alpha of a nested
// value, so a Utxorpc-only override is not consulted.
func TestExtensionConversionPrefersUtxorpcV1Alpha(t *testing.T) {
	t.Parallel()
	for name, convert := range map[string]func(common.Transaction) (*v1alpha.Tx, error){
		"TransactionBodyToUtxorpcV1Alpha": func(tx common.Transaction) (*v1alpha.Tx, error) {
			return common.TransactionBodyToUtxorpcV1Alpha(tx)
		},
		"TransactionToUtxorpcV1Alpha": common.TransactionToUtxorpcV1Alpha,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := convert(newWrappedTx(t, failEverything))
			require.NoError(t, err)
			require.Len(t, got.GetOutputs(), 2)
			for _, o := range got.GetOutputs() {
				require.NotEmpty(t, o.GetAddress())
				require.NotEqual(t, overrideMarker, o.GetAddress())
			}
			require.Len(t, got.GetCertificates(), 1)
			require.NotEqual(
				t,
				overrideMarker,
				got.GetCertificates()[0].GetStakeRegistration().GetAddrKeyHash(),
			)
		})
	}
}

func TestDijkstraOutputLegacyForwardsToUtxorpc(t *testing.T) {
	t.Parallel()
	addr, err := common.NewAddress(
		"addr1qytna5k2fq9ler0fuk45j7zfwv7t2zwhp777nvdjqqfr5tz8ztpwnk8zq5ngetcz5k5mckgkajnygtsra9aej2h3ek5seupmvd",
	)
	require.NoError(t, err)
	inner := shelley.ShelleyTransactionOutput{OutputAddress: addr}
	t.Run("custom value", func(t *testing.T) {
		t.Parallel()
		out := dijkstra.DijkstraTransactionOutput{
			Output: shelleyOutputWrapper{ShelleyTransactionOutput: inner},
		}
		got, err := out.Utxorpc()
		require.NoError(t, err)
		require.Equal(t, overrideMarker, got.GetAddress())
		alpha, err := out.UtxorpcV1Alpha()
		require.NoError(t, err)
		require.NotEqual(t, overrideMarker, alpha.GetAddress())
	})
	t.Run("error", func(t *testing.T) {
		t.Parallel()
		out := dijkstra.DijkstraTransactionOutput{
			Output: shelleyOutputWrapper{
				ShelleyTransactionOutput: inner,
				fail:                     true,
			},
		}
		_, err := out.Utxorpc()
		require.ErrorIs(t, err, errOverride)
	})
}
