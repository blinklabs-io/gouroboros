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

package ledger_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/byron"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/stretchr/testify/require"
)

func TestVerifyBlockStateEnforcesByronMaxTxSize(t *testing.T) {
	t.Parallel()

	input := byron.ByronTransactionInput{TxId: common.Blake2b256{0x31}}
	tx, address := signedByronStateTransaction(
		t,
		common.ByronAddressTypePubkey,
		input,
		9,
	)
	txSize := uint64(len(tx.Cbor()))
	config := func(maxTxSize uint64) common.VerifyConfig {
		cfg := byronStateConfig(byronStateWithInput(input, address, 10))
		cfg.ByronSizeLimits = &common.ByronSizeLimits{MaxTxSize: maxTxSize}
		return cfg
	}

	err := ledger.VerifyBlockState(byronStateBlock(tx), config(txSize-1))
	require.ErrorContains(t, err, "exceeds maximum")
	require.NoError(
		t,
		ledger.VerifyBlockState(byronStateBlock(tx), config(txSize)),
	)
}

func TestVerifyBlockStateRequiresByronSizeLimits(t *testing.T) {
	t.Parallel()

	input := byron.ByronTransactionInput{TxId: common.Blake2b256{0x32}}
	tx, address := signedByronStateTransaction(
		t,
		common.ByronAddressTypePubkey,
		input,
		9,
	)
	cfg := byronStateConfig(byronStateWithInput(input, address, 10))
	cfg.ByronSizeLimits = nil

	err := ledger.VerifyBlockState(byronStateBlock(tx), cfg)
	require.ErrorContains(t, err, "size limits")

	cfg.SkipTransactionValidation = true
	cfg.SkipBlockLimitsValidation = false
	block := byronStateBlock(tx)
	block.SetCbor(make([]byte, 100))
	err = ledger.VerifyBlockState(block, cfg)
	require.ErrorContains(t, err, "size limits")
}

func TestVerifyBlockStateEnforcesByronMaxBlockAndHeaderSize(t *testing.T) {
	t.Parallel()

	const blockSize, headerSize = 1000, 400
	config := func(limits common.ByronSizeLimits) common.VerifyConfig {
		return common.VerifyConfig{
			ByronSizeLimits:           &limits,
			SkipTransactionValidation: true,
			SkipStakePoolValidation:   true,
		}
	}
	block := func() *byron.ByronMainBlock {
		b := byronStateBlock()
		b.SetCbor(make([]byte, blockSize))
		b.BlockHeader.SetCbor(make([]byte, headerSize))
		return b
	}

	require.NoError(t, ledger.VerifyBlockState(
		block(),
		config(common.ByronSizeLimits{
			MaxBlockSize:  blockSize,
			MaxHeaderSize: headerSize,
		}),
	))
	err := ledger.VerifyBlockState(
		block(),
		config(common.ByronSizeLimits{
			MaxBlockSize:  blockSize - 1,
			MaxHeaderSize: headerSize,
		}),
	)
	require.ErrorIs(t, err, common.ErrBlockSizeTooBig)
	err = ledger.VerifyBlockState(
		block(),
		config(common.ByronSizeLimits{
			MaxBlockSize:  blockSize,
			MaxHeaderSize: headerSize - 1,
		}),
	)
	require.ErrorIs(t, err, common.ErrBlockHeaderSizeTooBig)
}

func TestByronValueConservationCountsOutputsPastWord16Prefix(t *testing.T) {
	t.Parallel()

	// Only outputs 0 through 65535 become UTxOs, but every output in the
	// body is paid for.
	const prefix = 1 << 16
	input := byron.ByronTransactionInput{TxId: common.Blake2b256{0x33}}
	tx, address := signedByronStateTransaction(
		t,
		common.ByronAddressTypePubkey,
		input,
		1,
	)
	for len(tx.Body.TxOutputs) < prefix {
		tx.Body.TxOutputs = append(tx.Body.TxOutputs, tx.Body.TxOutputs[0])
	}
	// One lovelace of fee.
	state := byronStateWithInput(input, address, prefix+1)
	policy := common.ByronTxFeePolicy{Summand: 1_000_000_000}

	require.NoError(t, tx.ValidateAgainstUtxo(
		byronStateProtocolMagic,
		state,
		&policy,
		&byronStateSizeLimits,
	))

	tail := tx.Body.TxOutputs[0]
	tail.OutputAmount = 2
	tx.Body.TxOutputs = append(tx.Body.TxOutputs, tail)
	require.Len(t, tx.Produced(), prefix)
	err := tx.ValidateAgainstUtxo(
		byronStateProtocolMagic,
		state,
		&policy,
		&byronStateSizeLimits,
	)
	require.ErrorContains(t, err, "exceeds input value")
}
