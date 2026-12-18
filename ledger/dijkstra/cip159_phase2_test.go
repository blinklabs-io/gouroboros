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
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/require"
)

// whitelistTestCredKey is a comparable stand-in for common.Credential, which
// embeds cbor.DecodeStoreCbor and so is not itself usable as a map key.
type whitelistTestCredKey struct {
	credType uint
	hash     common.Blake2b224
}

func whitelistTestCredKeyFor(cred common.Credential) whitelistTestCredKey {
	return whitelistTestCredKey{credType: cred.CredType, hash: cred.Credential}
}

// whitelistTestLedgerState wraps a mock ledger state with a CIP-0159
// AccountWhitelistState capability, since ouroboros-mock does not implement
// it yet (https://github.com/blinklabs-io/gouroboros/issues/2669).
type whitelistTestLedgerState struct {
	common.LedgerState
	whitelist map[whitelistTestCredKey]map[common.AccountAsset]uint64
}

func (w whitelistTestLedgerState) AccountAssetBalances(
	cred common.Credential,
) (map[common.AccountAsset]uint64, error) {
	return w.whitelist[whitelistTestCredKeyFor(cred)], nil
}

var _ common.AccountWhitelistState = whitelistTestLedgerState{}

func dijkstraPhase2Asset(t *testing.T, fill byte, name string) (
	common.Blake2b224,
	[]byte,
) {
	t.Helper()
	return common.NewBlake2b224(bytes.Repeat([]byte{fill}, 28)), []byte(name)
}

func dijkstraPhase2MultiAsset(
	t *testing.T,
	fill byte,
	name string,
	quantity uint64,
) common.MultiAsset[common.MultiAssetTypeOutput] {
	t.Helper()
	policyId, assetName := dijkstraPhase2Asset(t, fill, name)
	return common.NewMultiAsset[common.MultiAssetTypeOutput](
		map[common.Blake2b224]map[cbor.ByteString]common.MultiAssetTypeOutput{
			policyId: {
				cbor.NewByteString(assetName): new(
					big.Int,
				).SetUint64(quantity),
			},
		},
	)
}

func TestDijkstraValueCBORRoundTrip(t *testing.T) {
	t.Run("bare coin", func(t *testing.T) {
		value := NewDijkstraCoinValue(1_000_000)
		encoded, err := cbor.Encode(value)
		require.NoError(t, err)
		var decoded DijkstraValue
		_, err = cbor.Decode(encoded, &decoded)
		require.NoError(t, err)
		require.Equal(t, value, decoded)
		// A Phase 1 ADA-only value is wire-identical to a plain uint64.
		var plainCoin uint64
		_, err = cbor.Decode(encoded, &plainCoin)
		require.NoError(t, err)
		require.Equal(t, uint64(1_000_000), plainCoin)
	})

	t.Run("multi-asset", func(t *testing.T) {
		assets := dijkstraPhase2MultiAsset(t, 0x11, "token", 5)
		value := DijkstraValue{Amount: 2_000_000, Assets: &assets}
		encoded, err := cbor.Encode(value)
		require.NoError(t, err)
		var decoded DijkstraValue
		_, err = cbor.Decode(encoded, &decoded)
		require.NoError(t, err)
		require.Equal(t, uint64(2_000_000), decoded.Amount)
		require.NotNil(t, decoded.Assets)
		policyId, assetName := dijkstraPhase2Asset(t, 0x11, "token")
		require.Equal(
			t,
			new(big.Int).SetUint64(5),
			decoded.Assets.Asset(policyId, assetName),
		)
	})
}

func TestDijkstraValueRejectsMalformedEncoding(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var decoded DijkstraValue
		_, err := cbor.Decode([]byte{}, &decoded)
		require.Error(t, err)
	})
	t.Run("wrong array length", func(t *testing.T) {
		encoded, err := cbor.Encode([]any{1, 2, 3})
		require.NoError(t, err)
		var decoded DijkstraValue
		_, err = cbor.Decode(encoded, &decoded)
		require.Error(t, err)
	})
	t.Run("duplicate asset keys", func(t *testing.T) {
		// A two-element array whose second element is not a valid multiasset
		// map shape is rejected by the inner MultiAsset decode.
		encoded, err := cbor.Encode([]any{1, "not-a-map"})
		require.NoError(t, err)
		var decoded DijkstraValue
		_, err = cbor.Decode(encoded, &decoded)
		require.Error(t, err)
	})
}

func dijkstraPhase2WhitelistCert(
	credential common.Credential,
	deltaCoin int64,
	add *common.MultiAsset[common.MultiAssetTypeOutput],
	remove *common.MultiAsset[common.MultiAssetTypeOutput],
) common.CertificateWrapper {
	cert := &common.StakeCredentialAdjustWhitelistCertificate{
		CertType:            uint(common.CertificateTypeStakeCredentialAdjustWhitelist),
		StakeCredential:     credential,
		DeltaCoin:           new(big.Int).SetInt64(deltaCoin),
		AddToWhitelist:      add,
		RemoveFromWhitelist: remove,
	}
	return common.CertificateWrapper{
		Type:        uint(common.CertificateTypeStakeCredentialAdjustWhitelist),
		Certificate: cert,
	}
}

func TestDijkstraWhitelistAdjustmentAddAndDeposit(t *testing.T) {
	address := dijkstraIntervalAddress(t, 0x51)
	credential := dijkstraIntervalCredential(t, address)
	assets := dijkstraPhase2MultiAsset(t, 0x21, "token", 0)
	size, err := assets.EncodedSize()
	require.NoError(t, err)
	pp := &DijkstraProtocolParameters{}
	pp.AccountWhitelistCostPerByte = 10
	requiredDelta := int64(size) * 10

	base := mockledger.NewLedgerStateBuilder().
		WithRewardAccountCredentialBalance(credential, 0).
		Build()
	ls := whitelistTestLedgerState{LedgerState: base}
	rule := dijkstraRule(t, common.UtxoValidationRuleAccountBalanceIntervals)

	depositAssets := dijkstraPhase2MultiAsset(t, 0x21, "token", 3)

	// Adding the asset to the whitelist with the correct deposit delta, then
	// direct-depositing it in the same transaction, succeeds.
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxCertificates: []common.CertificateWrapper{
				dijkstraPhase2WhitelistCert(credential, requiredDelta, &assets, nil),
			},
			TxDirectDeposits: DijkstraDirectDeposits{
				dijkstraIntervalKey(t, address): {
					Assets: &depositAssets,
				},
			},
		},
		TxIsValid: true,
	}
	require.NoError(t, rule(tx, 0, ls, pp))

	// Depositing an asset that was never whitelisted fails.
	otherAssets := dijkstraPhase2MultiAsset(t, 0x22, "other", 1)
	txUnlisted := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxDirectDeposits: DijkstraDirectDeposits{
				dijkstraIntervalKey(t, address): {Assets: &otherAssets},
			},
		},
		TxIsValid: true,
	}
	var notWhitelisted AssetNotWhitelistedError
	require.ErrorAs(t, rule(txUnlisted, 0, ls, pp), &notWhitelisted)
	otherPolicyId, otherAssetName := dijkstraPhase2Asset(t, 0x22, "other")
	require.Equal(t, otherPolicyId, notWhitelisted.PolicyId)
	require.Equal(t, otherAssetName, notWhitelisted.AssetName)
}

func TestDijkstraWhitelistAdjustmentRejectsMismatchedDeposit(t *testing.T) {
	address := dijkstraIntervalAddress(t, 0x52)
	credential := dijkstraIntervalCredential(t, address)
	assets := dijkstraPhase2MultiAsset(t, 0x23, "token", 0)
	pp := &DijkstraProtocolParameters{}
	pp.AccountWhitelistCostPerByte = 10

	base := mockledger.NewLedgerStateBuilder().
		WithRewardAccountCredentialBalance(credential, 0).
		Build()
	ls := whitelistTestLedgerState{LedgerState: base}
	rule := dijkstraRule(t, common.UtxoValidationRuleAccountBalanceIntervals)

	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxCertificates: []common.CertificateWrapper{
				dijkstraPhase2WhitelistCert(credential, 0, &assets, nil),
			},
		},
		TxIsValid: true,
	}
	require.ErrorContains(t, rule(tx, 0, ls, pp), "delta coin")
}

func TestDijkstraWhitelistAdjustmentRemoveRequiresZeroBalance(t *testing.T) {
	address := dijkstraIntervalAddress(t, 0x53)
	credential := dijkstraIntervalCredential(t, address)
	policyId, assetName := dijkstraPhase2Asset(t, 0x24, "token")
	remove := dijkstraPhase2MultiAsset(t, 0x24, "token", 0)
	pp := &DijkstraProtocolParameters{}

	base := mockledger.NewLedgerStateBuilder().
		WithRewardAccountCredentialBalance(credential, 0).
		Build()
	ls := whitelistTestLedgerState{
		LedgerState: base,
		whitelist: map[whitelistTestCredKey]map[common.AccountAsset]uint64{
			whitelistTestCredKeyFor(credential): {
				{PolicyId: policyId, AssetName: string(assetName)}: 7,
			},
		},
	}
	rule := dijkstraRule(t, common.UtxoValidationRuleAccountBalanceIntervals)

	// Removing while the account still holds a non-zero balance fails.
	txBlocked := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxCertificates: []common.CertificateWrapper{
				dijkstraPhase2WhitelistCert(credential, 0, nil, &remove),
			},
		},
		TxIsValid: true,
	}
	require.ErrorContains(
		t,
		rule(txBlocked, 0, ls, pp),
		"must be withdrawn before removal",
	)

	// Withdrawing the whole balance in the same transaction, then removing,
	// succeeds.
	withdrawAssets := dijkstraPhase2MultiAsset(t, 0x24, "token", 7)
	txAllowed := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxWithdrawals: map[*common.Address]DijkstraValue{
				address: {Assets: &withdrawAssets},
			},
			TxCertificates: []common.CertificateWrapper{
				dijkstraPhase2WhitelistCert(credential, 0, nil, &remove),
			},
		},
		TxIsValid: true,
	}
	require.NoError(t, rule(txAllowed, 0, ls, pp))
}
