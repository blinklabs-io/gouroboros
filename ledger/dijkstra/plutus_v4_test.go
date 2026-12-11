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
	"errors"
	"math/big"
	"slices"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/blinklabs-io/plutigo/builtin"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/stretchr/testify/require"
)

type dijkstraV4TestCredentialKey struct {
	cbor.StructAsArray
	Type uint
	Hash common.Blake2b224
}

func requireDijkstraV4Constr(
	t *testing.T,
	value data.PlutusData,
	tag uint64,
	fieldCount int,
) *data.Constr {
	t.Helper()
	constr, ok := value.(*data.Constr)
	require.True(t, ok, "expected constructor, got %T", value)
	require.Equal(t, new(big.Int).SetUint64(tag), constr.Tag)
	require.Len(t, constr.Fields(), fieldCount)
	return constr
}

func requireDijkstraV4Integer(
	t *testing.T,
	value data.PlutusData,
	want int64,
) {
	t.Helper()
	integer, ok := value.(*data.Integer)
	require.True(t, ok, "expected integer, got %T", value)
	require.Equal(t, big.NewInt(want), integer.Inner)
}

func requireDijkstraV4Bytes(
	t *testing.T,
	value data.PlutusData,
	want []byte,
) {
	t.Helper()
	encoded, ok := value.(*data.ByteString)
	require.True(t, ok, "expected byte string, got %T", value)
	require.Equal(t, want, encoded.Inner)
}

func requireDijkstraV4List(
	t *testing.T,
	value data.PlutusData,
	length int,
) *data.List {
	t.Helper()
	list, ok := value.(*data.List)
	require.True(t, ok, "expected list, got %T", value)
	require.Len(t, list.Items(), length)
	return list
}

func requireDijkstraV4Map(
	t *testing.T,
	value data.PlutusData,
	length int,
) *data.Map {
	t.Helper()
	dataMap, ok := value.(*data.Map)
	require.True(t, ok, "expected map, got %T", value)
	require.Len(t, dataMap.Pairs(), length)
	return dataMap
}

// requireDijkstraV4AdaValue asserts that value is a CIP-0159 Phase 2 Value
// (a one-entry map from the empty policy ID to a one-entry map from the
// empty asset name to an integer) carrying exactly want lovelace and no
// native assets.
func requireDijkstraV4AdaValue(
	t *testing.T,
	value data.PlutusData,
	want int64,
) {
	t.Helper()
	valueMap := requireDijkstraV4Map(t, value, 1)
	requireDijkstraV4Bytes(t, valueMap.Pairs()[0][0], []byte{})
	assetMap := requireDijkstraV4Map(t, valueMap.Pairs()[0][1], 1)
	requireDijkstraV4Bytes(t, assetMap.Pairs()[0][0], []byte{})
	requireDijkstraV4Integer(t, assetMap.Pairs()[0][1], want)
}

func dijkstraV4TestLedgerState() common.LedgerState {
	return mockledger.NewLedgerStateBuilder().
		WithSlotToTime(func(slot uint64) (time.Time, error) {
			return time.UnixMilli(int64(slot)*1000 + 500), nil
		}).
		Build()
}

func dijkstraV4TestLevel(
	t *testing.T,
	tx *DijkstraTransaction,
) dijkstraScriptLevel {
	t.Helper()
	levels, _, err := dijkstraScriptLevels(tx, dijkstraV4TestLedgerState())
	require.NoError(t, err)
	require.Len(t, levels, 1)
	return levels[0]
}

func dijkstraRequiredGuardsOrderScript(
	t *testing.T,
	scriptCredential common.Credential,
	keyCredential common.Credential,
) common.PlutusV4Script {
	t.Helper()
	return dijkstraTxInfoMapOrderScript(t, 12, scriptCredential, keyCredential)
}

// dijkstraTxInfoMapOrderScript builds a script that fails unless the TxInfo
// field at fieldIndex is a map whose first two keys are first and second.
func dijkstraTxInfoMapOrderScript(
	t *testing.T,
	fieldIndex int,
	first common.Credential,
	second common.Credential,
) common.PlutusV4Script {
	t.Helper()
	scriptCredential, keyCredential := first, second
	// unMapData exposes the ordered pairs that AssocMap.toList observes.
	applyBuiltin := func(
		fn builtin.DefaultFunction,
		args ...syn.Term[syn.DeBruijn],
	) syn.Term[syn.DeBruijn] {
		var term syn.Term[syn.DeBruijn] = &syn.Builtin{DefaultFunction: fn}
		forces := 0
		switch fn {
		case builtin.SndPair, builtin.FstPair:
			forces = 2
		case builtin.HeadList, builtin.TailList, builtin.IfThenElse:
			forces = 1
		}
		for range forces {
			term = &syn.Force[syn.DeBruijn]{Term: term}
		}
		for _, arg := range args {
			term = &syn.Apply[syn.DeBruijn]{Function: term, Argument: arg}
		}
		return term
	}
	context := syn.Term[syn.DeBruijn](
		&syn.Var[syn.DeBruijn]{Name: 1},
	)
	// ScriptContext and TxInfo are list-encoded in Plutus V4.
	contextFields := applyBuiltin(builtin.UnListData, context)
	txInfo := applyBuiltin(builtin.HeadList, contextFields)
	txInfoFields := applyBuiltin(builtin.UnListData, txInfo)
	requiredGuards := txInfoFields
	for range fieldIndex {
		requiredGuards = applyBuiltin(builtin.TailList, requiredGuards)
	}
	requiredGuards = applyBuiltin(builtin.HeadList, requiredGuards)
	entries := applyBuiltin(builtin.UnMapData, requiredGuards)
	firstEntry := applyBuiltin(builtin.HeadList, entries)
	secondEntry := applyBuiltin(
		builtin.HeadList,
		applyBuiltin(builtin.TailList, entries),
	)
	firstKey := applyBuiltin(builtin.FstPair, firstEntry)
	secondKey := applyBuiltin(builtin.FstPair, secondEntry)
	firstMatches := applyBuiltin(
		builtin.EqualsData,
		firstKey,
		&syn.Constant{Con: &syn.Data{Inner: scriptCredential.ToPlutusData()}},
	)
	secondMatches := applyBuiltin(
		builtin.EqualsData,
		secondKey,
		&syn.Constant{Con: &syn.Data{Inner: keyCredential.ToPlutusData()}},
	)
	unit := &syn.Constant{Con: &syn.Unit{}}
	failure := &syn.Error{}
	secondCheck := applyBuiltin(
		builtin.IfThenElse,
		secondMatches,
		&syn.Delay[syn.DeBruijn]{Term: unit},
		&syn.Delay[syn.DeBruijn]{Term: failure},
	)
	secondCheck = &syn.Force[syn.DeBruijn]{Term: secondCheck}
	term := applyBuiltin(
		builtin.IfThenElse,
		firstMatches,
		&syn.Delay[syn.DeBruijn]{Term: secondCheck},
		&syn.Delay[syn.DeBruijn]{Term: failure},
	)
	term = &syn.Force[syn.DeBruijn]{Term: term}
	flat, err := syn.Encode(&syn.Program[syn.DeBruijn]{
		Version: lang.LanguageVersion{1, 1, 0},
		Term:    &syn.Lambda[syn.DeBruijn]{Body: term},
	})
	require.NoError(t, err)
	wrapper, err := cbor.Encode(flat)
	require.NoError(t, err)
	return common.PlutusV4Script(wrapper)
}

func TestDijkstraRequiredTopLevelGuardsV4CredentialOrder(t *testing.T) {
	credential := func(credentialType uint, hashByte byte) common.Credential {
		var hash common.CredentialHash
		copy(hash[:], bytes.Repeat([]byte{hashByte}, len(hash)))
		return common.Credential{CredType: credentialType, Credential: hash}
	}
	keyLow := credential(common.CredentialTypeAddrKeyHash, 0x41)
	scriptLow := credential(common.CredentialTypeScriptHash, 0x41)
	keyHigh := credential(common.CredentialTypeAddrKeyHash, 0x42)
	scriptHigh := credential(common.CredentialTypeScriptHash, 0x42)
	required := DijkstraRequiredTopLevelGuards{
		&keyHigh:    nil,
		&scriptHigh: {Data: data.NewInteger(big.NewInt(8))},
		&keyLow:     nil,
		&scriptLow:  {Data: data.NewInteger(big.NewInt(7))},
	}
	want := []common.Credential{scriptLow, scriptHigh, keyLow, keyHigh}
	for _, test := range []struct {
		name string
		body common.TransactionBody
	}{
		{
			name: "top-level transaction body",
			body: &DijkstraTransactionBody{
				TxRequiredTopLevelGuards: required,
			},
		},
		{
			name: "subtransaction body",
			body: &DijkstraSubTransactionBody{
				TxRequiredTopLevelGuards: required,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, _, requiredGuards, err := dijkstraBodyFieldsV4(test.body)
			require.NoError(t, err)
			dataMap := requireDijkstraV4Map(t, requiredGuards, len(want))
			for idx := range want {
				require.True(t, dataMap.Pairs()[idx][0].Equal(
					want[idx].ToPlutusData(),
				), "credential at index %d", idx)
			}
		})
	}
}

func TestDijkstraRequiredTopLevelGuardsV4AssocMapToList(t *testing.T) {
	var hash common.CredentialHash
	copy(hash[:], bytes.Repeat([]byte{0x42}, len(hash)))
	keyCredential := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: hash,
	}
	scriptCredential := common.Credential{
		CredType:   common.CredentialTypeScriptHash,
		Credential: hash,
	}
	required := DijkstraRequiredTopLevelGuards{
		&keyCredential:    nil,
		&scriptCredential: {Data: data.NewInteger(big.NewInt(7))},
	}
	observer := dijkstraRequiredGuardsOrderScript(
		t,
		scriptCredential,
		keyCredential,
	)
	evalContext, err := cek.NewEvalContext(
		lang.LanguageVersionV4,
		cek.ProtoVersion{Major: MinProtocolVersionDijkstra},
		dijkstraGuardTestPParams().CostModels[3],
	)
	require.NoError(t, err)
	for _, test := range []struct {
		name           string
		tx             *DijkstraTransaction
		subtransaction bool
	}{
		{
			name: "top-level body",
			tx: &DijkstraTransaction{Body: DijkstraTransactionBody{
				TxRequiredTopLevelGuards: required,
			}},
		},
		{
			name:           "subtransaction body",
			subtransaction: true,
			tx: &DijkstraTransaction{Body: DijkstraTransactionBody{
				TxSubTransactions: cbor.NewSetType(
					[]DijkstraSubTransaction{{Body: DijkstraSubTransactionBody{
						TxRequiredTopLevelGuards: required,
					}}},
					false,
				),
			}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			levels, _, err := dijkstraScriptLevels(
				test.tx,
				dijkstraV4TestLedgerState(),
			)
			require.NoError(t, err)
			level := levels[len(levels)-1]
			if test.subtransaction {
				level = levels[0]
			}
			context, err := dijkstraPlutusV4Context(
				level,
				script.ScriptPurposeGuarding{Guard: scriptCredential},
				common.RedeemerKey{Tag: common.RedeemerTagGuarding},
				common.RedeemerValue{Data: common.Datum{
					Data: data.NewInteger(big.NewInt(9)),
				}},
			)
			require.NoError(t, err)
			_, err = observer.Evaluate(
				context,
				common.ExUnits{Memory: 10_000_000, Steps: 10_000_000},
				evalContext,
			)
			require.NoError(t, err)
		})
	}
}

func TestDijkstraWithdrawalsV4FollowCredentialOrder(t *testing.T) {
	hash := bytes.Repeat([]byte{0x42}, common.AddressHashSize)
	scriptAddress, err := common.NewAddressFromParts(
		common.AddressTypeNoneScript,
		common.AddressNetworkTestnet,
		nil,
		hash,
	)
	require.NoError(t, err)
	keyAddress, err := common.NewAddressFromParts(
		common.AddressTypeNoneKey,
		common.AddressNetworkTestnet,
		nil,
		hash,
	)
	require.NoError(t, err)
	withdrawals := map[*common.Address]*big.Int{
		&scriptAddress: big.NewInt(1),
		&keyAddress:    big.NewInt(2),
	}

	withdrawalsData, err := dijkstraWithdrawalsV4(withdrawals)
	require.NoError(t, err)
	withdrawalMap := requireDijkstraV4Map(t, withdrawalsData, 2)
	first := requireDijkstraV4Constr(t, withdrawalMap.Pairs()[0][0], 1, 1)
	requireDijkstraV4Bytes(t, first.Fields()[0], hash)
	requireDijkstraV4Integer(t, withdrawalMap.Pairs()[0][1], 1)
	second := requireDijkstraV4Constr(t, withdrawalMap.Pairs()[1][0], 0, 1)
	requireDijkstraV4Bytes(t, second.Fields()[0], hash)
	requireDijkstraV4Integer(t, withdrawalMap.Pairs()[1][1], 2)
}

func TestDijkstraRewardPurposeUsesCredentialOrder(t *testing.T) {
	hash := bytes.Repeat([]byte{0x42}, common.AddressHashSize)
	scriptAddress, err := common.NewAddressFromParts(
		common.AddressTypeNoneScript,
		common.AddressNetworkTestnet,
		nil,
		hash,
	)
	require.NoError(t, err)
	keyAddress, err := common.NewAddressFromParts(
		common.AddressTypeNoneKey,
		common.AddressNetworkTestnet,
		nil,
		hash,
	)
	require.NoError(t, err)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxWithdrawals: map[*common.Address]DijkstraValue{
				&scriptAddress: NewDijkstraCoinValue(1),
				&keyAddress:    NewDijkstraCoinValue(2),
			},
		},
		TxIsValid: true,
	}
	level := dijkstraV4TestLevel(t, tx)
	purposes := dijkstraRequiredScriptPurposes(level)
	require.Len(t, purposes, 1)
	require.Equal(t, common.RedeemerKey{
		Tag:   common.RedeemerTagReward,
		Index: 0,
	}, purposes[0].key)
}

func TestDijkstraTxInfoV4ReleasedSchema(t *testing.T) {
	var policy common.Blake2b224
	copy(policy[:], bytes.Repeat([]byte{0x31}, len(policy)))
	mint := common.NewMultiAsset(
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			policy: {
				cbor.NewByteString([]byte("asset")): big.NewInt(23),
			},
		},
	)
	guard := common.Credential{
		CredType: common.CredentialTypeScriptHash,
	}
	copy(guard.Credential[:], bytes.Repeat([]byte{0x42}, len(guard.Credential)))
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxFee:                   777,
			TxValidityIntervalStart: 2,
			TxMint:                  &mint,
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guard},
			},
			TxCurrentTreasuryValue: 33,
			TxDonation:             44,
		},
		TxIsValid: true,
	}
	tx.Body.SetValidityIntervalUpperBound(7)

	txInfoData, err := dijkstraTxInfoV4(dijkstraV4TestLevel(t, tx))
	require.NoError(t, err)
	txInfo := requireDijkstraV4List(t, txInfoData, 19)

	requireDijkstraV4Bytes(t, txInfo.Items()[0], tx.Id().Bytes())
	requireDijkstraV4Constr(t, txInfo.Items()[1], 1, 0)
	requireDijkstraV4List(t, txInfo.Items()[2], 0)
	requireDijkstraV4List(t, txInfo.Items()[3], 0)
	requireDijkstraV4List(t, txInfo.Items()[4], 0)
	require.True(t, mint.ToPlutusData().Equal(txInfo.Items()[5]))
	requireDijkstraV4List(t, txInfo.Items()[6], 0)
	requireDijkstraV4Map(t, txInfo.Items()[7], 0)
	requireDijkstraV4Map(t, txInfo.Items()[8], 0)
	requireDijkstraV4Map(t, txInfo.Items()[9], 0)

	validRange := requireDijkstraV4List(t, txInfo.Items()[10], 2)
	lower := requireDijkstraV4Constr(t, validRange.Items()[0], 0, 1)
	requireDijkstraV4Integer(t, lower.Fields()[0], 2500)
	upper := requireDijkstraV4Constr(t, validRange.Items()[1], 0, 1)
	requireDijkstraV4Integer(t, upper.Fields()[0], 7500)

	guards := requireDijkstraV4List(t, txInfo.Items()[11], 1)
	require.True(t, guard.ToPlutusData().Equal(guards.Items()[0]))
	requireDijkstraV4Map(t, txInfo.Items()[12], 0)
	requireDijkstraV4Map(t, txInfo.Items()[13], 0)
	requireDijkstraV4Map(t, txInfo.Items()[14], 0)
	requireDijkstraV4Map(t, txInfo.Items()[15], 0)
	requireDijkstraV4List(t, txInfo.Items()[16], 0)
	treasury := requireDijkstraV4Constr(t, txInfo.Items()[17], 0, 1)
	requireDijkstraV4Integer(t, treasury.Fields()[0], 33)
	requireDijkstraV4Integer(t, txInfo.Items()[18], 44)
}

func TestDijkstraTxInfoV4POSIXTimeRange(t *testing.T) {
	testCases := []struct {
		name          string
		start         uint64
		upper         uint64
		explicitLower bool
		hasUpper      bool
		wantLower     *int64
		wantUpper     *int64
	}{
		{name: "unbounded"},
		{name: "lower", start: 3, wantLower: new(int64)},
		{
			name:          "explicit zero lower",
			explicitLower: true,
			wantLower:     new(int64),
		},
		{name: "upper", upper: 9, hasUpper: true, wantUpper: new(int64)},
		{
			name:      "explicit zero upper",
			hasUpper:  true,
			wantUpper: new(int64),
		},
		{
			name:      "bounded",
			start:     4,
			upper:     11,
			hasUpper:  true,
			wantLower: new(int64),
			wantUpper: new(int64),
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tx := &DijkstraTransaction{TxIsValid: true}
			tx.Body.TxValidityIntervalStart = testCase.start
			if testCase.explicitLower {
				bodyCbor, err := cbor.Encode(map[uint]uint64{8: 0})
				require.NoError(t, err)
				tx.Body.SetCbor(bodyCbor)
			}
			if testCase.hasUpper {
				tx.Body.SetValidityIntervalUpperBound(testCase.upper)
			}
			if testCase.wantLower != nil {
				*testCase.wantLower = int64(testCase.start)*1000 + 500
			}
			if testCase.wantUpper != nil {
				*testCase.wantUpper = int64(testCase.upper)*1000 + 500
			}

			txInfoData, err := dijkstraTxInfoV4(dijkstraV4TestLevel(t, tx))
			require.NoError(t, err)
			txInfo := requireDijkstraV4List(t, txInfoData, 19)
			validRange := requireDijkstraV4List(t, txInfo.Items()[10], 2)
			for idx, want := range []*int64{
				testCase.wantLower,
				testCase.wantUpper,
			} {
				if want == nil {
					requireDijkstraV4Constr(t, validRange.Items()[idx], 1, 0)
					continue
				}
				bound := requireDijkstraV4Constr(
					t,
					validRange.Items()[idx],
					0,
					1,
				)
				requireDijkstraV4Integer(t, bound.Fields()[0], *want)
			}
		})
	}
}

func TestDijkstraBodyFieldsV4AccountBalanceIntervals(t *testing.T) {
	var hash1, hash2 common.Blake2b224
	hash1[0] = 1
	hash2[0] = 2
	cred1 := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: hash1,
	}
	cred2 := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: hash2,
	}
	addr1 := dijkstraRewardAddressForCredential(t, cred1)
	addr2 := dijkstraRewardAddressForCredential(t, cred2)
	lower := uint64(10)
	upper := uint64(20)
	exact := uint64(30)
	body := &DijkstraTransactionBody{
		TxBalanceIntervals: DijkstraAccountBalanceIntervals{
			// Inserted out of sorted order to confirm the output is sorted
			// by credential rather than by map iteration order.
			dijkstraIntervalKey(t, addr2): {Exact: &exact},
			dijkstraIntervalKey(t, addr1): {
				LowerBound: &lower,
				UpperBound: &upper,
			},
		},
	}
	_, balanceIntervals, _, _, err := dijkstraBodyFieldsV4(body)
	require.NoError(t, err)
	dataMap := requireDijkstraV4Map(t, balanceIntervals, 2)
	firstKey := requireDijkstraV4Constr(t, dataMap.Pairs()[0][0], 0, 1)
	requireDijkstraV4Bytes(t, firstKey.Fields()[0], cred1.Credential.Bytes())
	both := requireDijkstraV4Constr(t, dataMap.Pairs()[0][1], 2, 2)
	requireDijkstraV4Integer(t, both.Fields()[0], 10)
	requireDijkstraV4Integer(t, both.Fields()[1], 20)
	secondKey := requireDijkstraV4Constr(t, dataMap.Pairs()[1][0], 0, 1)
	requireDijkstraV4Bytes(t, secondKey.Fields()[0], cred2.Credential.Bytes())
	exactField := requireDijkstraV4Constr(t, dataMap.Pairs()[1][1], 3, 1)
	requireDijkstraV4Integer(t, exactField.Fields()[0], 30)
}

func TestDijkstraBodyFieldsV4AccountBalanceIntervalBoundShapes(t *testing.T) {
	guard := dijkstraRewardAddressForCredential(t, testGuardCredential())
	guardKey := dijkstraIntervalKey(t, guard)
	lower := uint64(7)
	upper := uint64(9)
	tests := []struct {
		name     string
		interval *DijkstraAccountBalanceInterval
		wantTag  uint64
	}{
		{
			name:     "lower only",
			interval: &DijkstraAccountBalanceInterval{LowerBound: &lower},
			wantTag:  0,
		},
		{
			name:     "upper only",
			interval: &DijkstraAccountBalanceInterval{UpperBound: &upper},
			wantTag:  1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := &DijkstraSubTransactionBody{
				TxAccountBalanceIntervals: DijkstraAccountBalanceIntervals{
					guardKey: test.interval,
				},
			}
			_, balanceIntervals, _, _, err := dijkstraBodyFieldsV4(body)
			require.NoError(t, err)
			dataMap := requireDijkstraV4Map(t, balanceIntervals, 1)
			requireDijkstraV4Constr(t, dataMap.Pairs()[0][1], test.wantTag, 1)
		})
	}
}

func TestDijkstraBodyFieldsV4RequiredTopLevelGuards(t *testing.T) {
	guard := testGuardCredential()
	tests := []struct {
		name  string
		datum *common.Datum
	}{
		{name: "no datum"},
		{
			name:  "with datum",
			datum: &common.Datum{Data: data.NewInteger(big.NewInt(7))},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := &DijkstraSubTransactionBody{
				TxRequiredTopLevelGuards: DijkstraRequiredTopLevelGuards{
					&guard: test.datum,
				},
			}
			_, _, _, requiredGuards, err := dijkstraBodyFieldsV4(body)
			require.NoError(t, err)
			dataMap := requireDijkstraV4Map(t, requiredGuards, 1)
			if test.datum == nil {
				requireDijkstraV4Constr(t, dataMap.Pairs()[0][1], 1, 0)
				return
			}
			present := requireDijkstraV4Constr(t, dataMap.Pairs()[0][1], 0, 1)
			requireDijkstraV4Integer(t, present.Fields()[0], 7)
		})
	}
	t.Run("transaction body", func(t *testing.T) {
		body := &DijkstraTransactionBody{
			TxRequiredTopLevelGuards: DijkstraRequiredTopLevelGuards{
				&guard: {Data: data.NewInteger(big.NewInt(9))},
			},
		}
		_, _, _, requiredGuards, err := dijkstraBodyFieldsV4(body)
		require.NoError(t, err)
		dataMap := requireDijkstraV4Map(t, requiredGuards, 1)
		present := requireDijkstraV4Constr(t, dataMap.Pairs()[0][1], 0, 1)
		requireDijkstraV4Integer(t, present.Fields()[0], 9)
	})
}

// TestDijkstraBodyFieldsV4RejectsMalformedDirectlyConstructedMaps proves
// dijkstraBodyFieldsV4 validates a directly constructed
// DijkstraAccountBalanceIntervals/DijkstraRequiredTopLevelGuards rather than
// panicking or silently emitting invalid Plutus data for it. Decoding a
// transaction from CBOR can never produce these states (UnmarshalCBOR
// already rejects them), but nothing stops a caller from building one of
// these exported map types by hand.
func TestDijkstraBodyFieldsV4RejectsMalformedDirectlyConstructedMaps(
	t *testing.T,
) {
	guardCredential := testGuardCredential()
	guard := dijkstraRewardAddressForCredential(t, guardCredential)
	guardKey := dijkstraIntervalKey(t, guard)
	unsupported := guardCredential
	unsupported.CredType = 2
	lower := uint64(1)

	t.Run("balance intervals: non-reward address", func(t *testing.T) {
		paymentAddress, err := common.NewAddressFromParts(
			common.AddressTypeKeyKey,
			common.AddressNetworkTestnet,
			bytes.Repeat([]byte{0x44}, common.AddressHashSize),
			bytes.Repeat([]byte{0x45}, common.AddressHashSize),
		)
		require.NoError(t, err)
		body := &DijkstraTransactionBody{
			TxBalanceIntervals: DijkstraAccountBalanceIntervals{
				dijkstraIntervalKey(t, &paymentAddress): {LowerBound: &lower},
			},
		}
		_, _, _, _, err = dijkstraBodyFieldsV4(body)
		require.ErrorContains(t, err, "reward account")
	})

	t.Run("balance intervals: nil interval", func(t *testing.T) {
		body := &DijkstraTransactionBody{
			TxBalanceIntervals: DijkstraAccountBalanceIntervals{guardKey: nil},
		}
		_, _, _, _, err := dijkstraBodyFieldsV4(body)
		require.ErrorContains(t, err, "nil interval")
	})

	t.Run("balance intervals: all-nil bounds", func(t *testing.T) {
		body := &DijkstraTransactionBody{
			TxBalanceIntervals: DijkstraAccountBalanceIntervals{
				guardKey: {},
			},
		}
		_, _, _, _, err := dijkstraBodyFieldsV4(body)
		require.ErrorContains(t, err, "requires a lower or upper bound")
	})

	t.Run(
		"required top-level guards: unsupported credential type",
		func(t *testing.T) {
			body := &DijkstraSubTransactionBody{
				TxRequiredTopLevelGuards: DijkstraRequiredTopLevelGuards{
					&unsupported: nil,
				},
			}
			_, _, _, _, err := dijkstraBodyFieldsV4(body)
			require.ErrorContains(t, err, "unsupported credential type")
		},
	)

	t.Run(
		"required top-level guards: datum missing Plutus data",
		func(t *testing.T) {
			body := &DijkstraSubTransactionBody{
				TxRequiredTopLevelGuards: DijkstraRequiredTopLevelGuards{
					&guardCredential: {},
				},
			}
			_, _, _, _, err := dijkstraBodyFieldsV4(body)
			require.ErrorContains(t, err, "missing Plutus data")
		},
	)
}

func TestDijkstraTxInfoV4SubTxIndex(t *testing.T) {
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxSubTransactions: cbor.NewSetType(
				[]DijkstraSubTransaction{{}, {}},
				true,
			),
		},
		TxIsValid: true,
	}
	levels, _, err := dijkstraScriptLevels(tx, dijkstraV4TestLedgerState())
	require.NoError(t, err)
	require.Len(t, levels, 3)
	for idx, level := range levels {
		infoData, err := dijkstraTxInfoV4(level)
		require.NoError(t, err)
		info := requireDijkstraV4List(t, infoData, 19)
		if idx == len(levels)-1 {
			requireDijkstraV4Constr(t, info.Items()[1], 1, 0)
			continue
		}
		subTxIx := requireDijkstraV4Constr(t, info.Items()[1], 0, 1)
		requireDijkstraV4Integer(t, subTxIx.Fields()[0], int64(idx))
	}
}

func TestDijkstraPlutusV4GuardingSubTxIndex(t *testing.T) {
	guard := common.Credential{
		CredType: common.CredentialTypeScriptHash,
	}
	copy(guard.Credential[:], bytes.Repeat([]byte{0x51}, len(guard.Credential)))
	otherGuard := common.Credential{
		CredType: common.CredentialTypeScriptHash,
	}
	copy(
		otherGuard.Credential[:],
		bytes.Repeat([]byte{0x52}, len(otherGuard.Credential)),
	)
	requiredGuards := DijkstraRequiredTopLevelGuards{
		&guard:      &common.Datum{Data: data.NewInteger(big.NewInt(123))},
		&otherGuard: &common.Datum{Data: data.NewInteger(big.NewInt(456))},
	}
	var policy common.Blake2b224
	copy(policy[:], bytes.Repeat([]byte{0x53}, len(policy)))
	subMint := common.NewMultiAsset(
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			policy: {cbor.NewByteString([]byte("shared")): big.NewInt(5)},
		},
	)
	topMint := common.NewMultiAsset(
		map[common.Blake2b224]map[cbor.ByteString]*big.Int{
			policy: {cbor.NewByteString([]byte("shared")): big.NewInt(-3)},
		},
	)
	subBody := DijkstraSubTransactionBody{
		TxValidityIntervalStart: 3,
		TxMint:                  &subMint,
		TxGuards: &DijkstraGuards{
			Credentials: []common.Credential{guard},
		},
		TxRequiredTopLevelGuards: requiredGuards,
		TxDonation:               5,
	}
	subBody.SetValidityIntervalUpperBound(8)
	subBody2 := subBody
	subBody2.TxDonation = 6
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxValidityIntervalStart: 2,
			TxMint:                  &topMint,
			TxGuards: &DijkstraGuards{
				Credentials: []common.Credential{guard},
			},
			TxDonation: 7,
			TxSubTransactions: cbor.NewSetType(
				[]DijkstraSubTransaction{
					{Body: subBody},
					{Body: subBody2},
				},
				false,
			),
		},
		TxIsValid: true,
	}
	tx.Body.SetValidityIntervalUpperBound(10)
	levels, _, err := dijkstraScriptLevels(tx, dijkstraV4TestLedgerState())
	require.NoError(t, err)
	require.Len(t, levels, 3)
	purpose := script.ScriptPurposeGuarding{Guard: guard}
	key := common.RedeemerKey{Tag: common.RedeemerTagGuarding, Index: 0}
	redeemer := common.RedeemerValue{
		Data: common.Datum{Data: data.NewInteger(big.NewInt(91))},
	}

	topContextData, err := dijkstraPlutusV4Context(
		levels[len(levels)-1],
		purpose,
		key,
		redeemer,
	)
	require.NoError(t, err)
	topContext := requireDijkstraV4List(t, topContextData, 4)
	requireDijkstraV4Integer(t, topContext.Items()[1], 91)
	requireDijkstraV4Bytes(
		t,
		topContext.Items()[3],
		purpose.ScriptHash().Bytes(),
	)
	topTxInfo := requireDijkstraV4List(t, topContext.Items()[0], 19)
	requireDijkstraV4Constr(t, topTxInfo.Items()[1], 1, 0)
	topScriptInfo := requireDijkstraV4Constr(t, topContext.Items()[2], 6, 2)
	requireDijkstraV4Integer(t, topScriptInfo.Fields()[0], 0)
	justTop := requireDijkstraV4Constr(t, topScriptInfo.Fields()[1], 0, 1)
	topInfo := requireDijkstraV4List(t, justTop.Fields()[0], 4)

	subTxInfos := requireDijkstraV4List(t, topInfo.Items()[0], 2)
	subTxIds := make([][]byte, 0, 2)
	for idx, item := range subTxInfos.Items() {
		info := requireDijkstraV4List(t, item, 19)
		subTxIx := requireDijkstraV4Constr(t, info.Items()[1], 0, 1)
		requireDijkstraV4Integer(t, subTxIx.Fields()[0], int64(idx))
		id, ok := info.Items()[0].(*data.ByteString)
		require.True(t, ok)
		subTxIds = append(subTxIds, id.Inner)
	}
	// Both sub-transactions name the executing guard with a datum.
	datums := requireDijkstraV4Map(t, topInfo.Items()[1], 2)
	sortedIds := [][]byte{subTxIds[0], subTxIds[1]}
	slices.SortFunc(sortedIds, bytes.Compare)
	for idx, pair := range datums.Pairs() {
		requireDijkstraV4Bytes(t, pair[0], sortedIds[idx])
		requireDijkstraV4Integer(t, pair[1], 123)
	}
	requireDijkstraV4Map(t, topInfo.Items()[2], 0)

	simplified := requireDijkstraV4List(t, topInfo.Items()[3], 18)
	ids := requireDijkstraV4List(t, simplified.Items()[0], 3)
	requireDijkstraV4Bytes(t, ids.Items()[0], subTxIds[0])
	requireDijkstraV4Bytes(t, ids.Items()[1], subTxIds[1])
	requireDijkstraV4Bytes(t, ids.Items()[2], tx.Id().Bytes())
	for _, idx := range []int{1, 2, 3, 6} {
		requireDijkstraV4List(t, simplified.Items()[idx], 0)
	}
	mints := requireDijkstraV4Map(t, simplified.Items()[4], 1)
	requireDijkstraV4Bytes(t, mints.Pairs()[0][0], policy.Bytes())
	minted := requireDijkstraV4Map(t, mints.Pairs()[0][1], 1)
	requireDijkstraV4Integer(t, minted.Pairs()[0][1], 10)
	burns := requireDijkstraV4Map(t, simplified.Items()[5], 1)
	burned := requireDijkstraV4Map(t, burns.Pairs()[0][1], 1)
	requireDijkstraV4Integer(t, burned.Pairs()[0][1], -3)
	requireDijkstraV4Map(t, simplified.Items()[7], 0)
	requireDijkstraV4Map(t, simplified.Items()[8], 0)
	// The batch validity range is the intersection of every level's range.
	validRange := requireDijkstraV4List(t, simplified.Items()[9], 2)
	lower := requireDijkstraV4Constr(t, validRange.Items()[0], 0, 1)
	requireDijkstraV4Integer(t, lower.Fields()[0], 3500)
	upper := requireDijkstraV4Constr(t, validRange.Items()[1], 0, 1)
	requireDijkstraV4Integer(t, upper.Fields()[0], 8500)
	requireDijkstraV4List(t, simplified.Items()[10], 3)
	requiredGuardList := requireDijkstraV4List(t, simplified.Items()[11], 2)
	require.True(t, guard.ToPlutusData().Equal(requiredGuardList.Items()[0]))
	require.True(
		t,
		otherGuard.ToPlutusData().Equal(requiredGuardList.Items()[1]),
	)
	requireDijkstraV4List(t, simplified.Items()[12], 0)
	requireDijkstraV4Map(t, simplified.Items()[13], 0)
	requireDijkstraV4Map(t, simplified.Items()[14], 0)
	requireDijkstraV4List(t, simplified.Items()[15], 0)
	requireDijkstraV4Constr(t, simplified.Items()[16], 1, 0)
	requireDijkstraV4Integer(t, simplified.Items()[17], 18)

	for idx, level := range levels[:2] {
		subContextData, err := dijkstraPlutusV4Context(
			level,
			purpose,
			key,
			redeemer,
		)
		require.NoError(t, err)
		subContext := requireDijkstraV4List(t, subContextData, 4)
		subTxInfo := requireDijkstraV4List(t, subContext.Items()[0], 19)
		subTxIx := requireDijkstraV4Constr(t, subTxInfo.Items()[1], 0, 1)
		requireDijkstraV4Integer(t, subTxIx.Fields()[0], int64(idx))
		subScriptInfo := requireDijkstraV4Constr(t, subContext.Items()[2], 6, 2)
		requireDijkstraV4Constr(t, subScriptInfo.Fields()[1], 1, 0)
	}
}

func TestDijkstraAddressV4BasePaymentCredentials(t *testing.T) {
	paymentHash := bytes.Repeat([]byte{0x61}, common.AddressHashSize)
	stakingHash := bytes.Repeat([]byte{0x72}, common.AddressHashSize)
	testCases := []struct {
		name        string
		addressType uint8
		paymentTag  uint64
		stakingTag  uint64
	}{
		{name: "key-key", addressType: common.AddressTypeKeyKey},
		{
			name:        "script-key",
			addressType: common.AddressTypeScriptKey,
			paymentTag:  1,
		},
		{
			name:        "key-script",
			addressType: common.AddressTypeKeyScript,
			stakingTag:  1,
		},
		{
			name:        "script-script",
			addressType: common.AddressTypeScriptScript,
			paymentTag:  1,
			stakingTag:  1,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			address, err := common.NewAddressFromParts(
				testCase.addressType,
				common.AddressNetworkMainnet,
				paymentHash,
				stakingHash,
			)
			require.NoError(t, err)
			encoded, err := dijkstraAddressV4(address)
			require.NoError(t, err)
			addressData := requireDijkstraV4List(t, encoded, 2)
			payment := requireDijkstraV4Constr(
				t,
				addressData.Items()[0],
				testCase.paymentTag,
				1,
			)
			requireDijkstraV4Bytes(t, payment.Fields()[0], paymentHash)
			stakeOption := requireDijkstraV4Constr(
				t,
				addressData.Items()[1],
				0,
				1,
			)
			stake := requireDijkstraV4Constr(
				t,
				stakeOption.Fields()[0],
				testCase.stakingTag,
				1,
			)
			requireDijkstraV4Bytes(t, stake.Fields()[0], stakingHash)
		})
	}
}

func TestOutsideForecastChecksInvalidSubTransaction(t *testing.T) {
	const upper uint64 = 84
	state := mockledger.NewLedgerStateBuilder().WithSlotToTime(
		func(slot uint64) (time.Time, error) {
			if slot == upper {
				return time.Time{}, errors.New("outside forecast")
			}
			return time.Time{}, nil
		},
	).Build()
	key := common.RedeemerKey{Tag: common.RedeemerTagSpend}
	subBody := DijkstraSubTransactionBody{}
	subBody.SetValidityIntervalUpperBound(upper)
	tx := &DijkstraTransaction{
		Body: DijkstraTransactionBody{
			TxSubTransactions: cbor.NewSetType([]DijkstraSubTransaction{{
				Body: subBody,
				WitnessSet: DijkstraTransactionWitnessSet{
					WsRedeemers: DijkstraRedeemers{
						Redeemers: map[common.RedeemerKey]common.RedeemerValue{
							key: {},
						},
					},
				},
			}}, false),
		},
		TxIsValid: false,
	}
	err := common.ValidateOutsideForecast(
		tx,
		1,
		state,
		common.OutsideForecastTypeDijkstra,
	)
	var outsideForecast *common.OutsideForecastError
	require.ErrorAs(t, err, &outsideForecast)
	if outsideForecast == nil {
		return
	}
	require.Equal(t, upper, outsideForecast.Slot)
}
