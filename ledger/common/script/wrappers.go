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

package script

import (
	"fmt"
	"math/big"
	"reflect"

	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
)

// ToPlutusData is an interface that represents types that support serialization to PlutusData when building a ScriptContext
type ToPlutusData interface {
	ToPlutusData() data.PlutusData
}

type Option[T any] struct {
	Value any
}

func (o Option[T]) ToPlutusData() data.PlutusData {
	if o.Value == nil {
		return data.NewConstr(1)
	}
	return data.NewConstr(
		0,
		toPlutusData(o.Value),
	)
}

type Pairs[T1 any, T2 any] []Pair[T1, T2]

type Pair[T1 any, T2 any] struct {
	T1 T1
	T2 T2
}

type KeyValuePairs[K any, V any] []KeyValuePair[K, V]

func (k KeyValuePairs[K, V]) ToPairs() Pairs[K, V] {
	ret := make(Pairs[K, V], len(k))
	for i := range k {
		ret[i] = Pair[K, V]{
			T1: k[i].Key,
			T2: k[i].Value,
		}
	}
	return ret
}

// ToPlutusData converts the pairs to a PlutusData map. It returns an error
// when a key or value cannot be converted, such as a proposal purpose carrying
// an unrepresentable cost model.
func (k KeyValuePairs[K, V]) ToPlutusData() (data.PlutusData, error) {
	pairs := make([][2]data.PlutusData, len(k))
	for i, tmpPair := range k {
		key, err := toPlutusDataErr(tmpPair.Key)
		if err != nil {
			return nil, fmt.Errorf("KeyValuePairs.ToPlutusData: key %d: %w", i, err)
		}
		value, err := toPlutusDataErr(tmpPair.Value)
		if err != nil {
			return nil, fmt.Errorf(
				"KeyValuePairs.ToPlutusData: value %d: %w",
				i,
				err,
			)
		}
		pairs[i] = [2]data.PlutusData{key, value}
	}
	return data.NewMap(pairs), nil
}

type KeyValuePair[K any, V any] struct {
	Key   K
	Value V
}

// fallibleToPlutusData is implemented by values whose PlutusData conversion
// can fail, such as a proposal procedure carrying an unrepresentable cost
// model.
type fallibleToPlutusData interface {
	ToPlutusData() (data.PlutusData, error)
}

// toPlutusData converts a value whose conversion cannot fail, such as a
// credential, an address or a plain list of them. It panics on an unsupported
// type, which is a programming error; any container that can hold a value
// with a fallible conversion must use toPlutusDataErr instead.
func toPlutusData(val any) data.PlutusData {
	pd, err := toPlutusDataErr(val)
	if err != nil {
		panic(err.Error())
	}
	return pd
}

// toPlutusDataErr converts val, returning the error from any element whose
// conversion fails.
func toPlutusDataErr(val any) (data.PlutusData, error) {
	if pd, ok := val.(ToPlutusData); ok {
		return pd.ToPlutusData(), nil
	}
	if pd, ok := val.(fallibleToPlutusData); ok {
		return pd.ToPlutusData()
	}
	switch v := val.(type) {
	case bool:
		if v {
			return data.NewConstr(1), nil
		}
		return data.NewConstr(0), nil
	case int64:
		return data.NewInteger(new(big.Int).SetInt64(v)), nil
	case uint64:
		return data.NewInteger(new(big.Int).SetUint64(v)), nil
	case *big.Int:
		if v == nil {
			return data.NewInteger(new(big.Int)), nil
		}
		return data.NewInteger(new(big.Int).Set(v)), nil
	case []ToPlutusData:
		tmpItems := make([]data.PlutusData, len(v))
		for i, item := range v {
			tmpItems[i] = item.ToPlutusData()
		}
		return data.NewList(tmpItems...), nil
	case []byte:
		return data.NewByteString(v), nil
	case data.PlutusData:
		return v, nil
	default:
		rv := reflect.ValueOf(v)
		// nolint:exhaustive
		switch rv.Kind() {
		case reflect.Slice:
			tmpItems := make([]data.PlutusData, rv.Len())
			for i := range rv.Len() {
				item := rv.Index(i)
				var err error
				tmpItems[i], err = toPlutusDataErr(item.Interface())
				if err != nil {
					return nil, fmt.Errorf("item %d: %w", i, err)
				}
			}
			return data.NewList(tmpItems...), nil
		case reflect.Map:
			tmpPairs := make([][2]data.PlutusData, rv.Len())
			for i, k := range rv.MapKeys() {
				v := rv.MapIndex(k)
				key, err := toPlutusDataErr(k.Interface())
				if err != nil {
					return nil, fmt.Errorf("map key: %w", err)
				}
				value, err := toPlutusDataErr(v.Interface())
				if err != nil {
					return nil, fmt.Errorf("map value: %w", err)
				}
				tmpPairs[i] = [2]data.PlutusData{key, value}
			}
			return data.NewMap(tmpPairs), nil
		default:
			return nil, fmt.Errorf("unsupported type: %T", v)
		}
	}
}

type Coin int64

func (c Coin) ToPlutusData() data.PlutusData {
	return data.NewInteger(new(big.Int).SetInt64(int64(c)))
}

type PositiveCoin uint64

func (c PositiveCoin) ToPlutusData() data.PlutusData {
	return data.NewInteger(new(big.Int).SetUint64(uint64(c)))
}

type Value struct {
	Coin         uint64
	CoinBigInt   *big.Int
	AssetsMint   *lcommon.MultiAsset[lcommon.MultiAssetTypeMint]
	AssetsOutput *lcommon.MultiAsset[lcommon.MultiAssetTypeOutput]
}

type ResolvedInput lcommon.Utxo

func (r ResolvedInput) ToPlutusData() data.PlutusData {
	return data.NewConstr(
		0,
		r.Id.ToPlutusData(),
		r.Output.ToPlutusData(),
	)
}

// Equals reports whether this resolved input's underlying UTxO reference
// identifies the same input as other, compared by (TxId, Index) rather than
// by formatting both sides through String(): this is the single place that
// definition lives, used by every input-resolution loop that runs once per
// input or redeemer per transaction during ledger validation, where the
// allocation cost of a String()-based comparison compounds quickly.
func (r ResolvedInput) Equals(other lcommon.TransactionInput) bool {
	return r.Id.Id() == other.Id() && r.Id.Index() == other.Index()
}

type Redeemer struct {
	Tag     lcommon.RedeemerTag
	Index   uint32
	Data    data.PlutusData
	ExUnits lcommon.ExUnits
}

func (r Redeemer) ToPlutusData() data.PlutusData {
	return r.Data
}

type WithWrappedTransactionId struct {
	Value any
}

func (w WithWrappedTransactionId) ToPlutusData() data.PlutusData {
	switch v := w.Value.(type) {
	case []lcommon.Utxo:
		tmpItems := make([]data.PlutusData, len(v))
		for i := range v {
			tmpItems[i] = WithWrappedTransactionId{
				v[i],
			}.ToPlutusData()
		}
		return data.NewList(tmpItems...)
	case lcommon.Utxo:
		// TxInInfo = Constr 0 [TxOutRef, TxOut]
		// TxOutRef (V2) = Constr 0 [TxId, Integer]
		// TxId (V2) = Constr 0 [ByteString]
		return data.NewConstr(
			0,
			data.NewConstr( // TxOutRef
				0,
				data.NewConstr( // TxId (wrapped for V2)
					0,
					data.NewByteString(v.Id.Id().Bytes()),
				),
				data.NewInteger( // output index
					new(big.Int).SetUint64(uint64(v.Id.Index())),
				),
			),
			v.Output.ToPlutusData(),
		)
	case []ResolvedInput:
		tmpItems := make([]data.PlutusData, len(v))
		for i := range v {
			tmpItems[i] = WithWrappedTransactionId{
				v[i],
			}.ToPlutusData()
		}
		return data.NewList(tmpItems...)
	case ResolvedInput:
		// TxInInfo = Constr 0 [TxOutRef, TxOut]
		// TxOutRef (V2) = Constr 0 [TxId, Integer]
		// TxId (V2) = Constr 0 [ByteString]
		return data.NewConstr(
			0,
			data.NewConstr( // TxOutRef
				0,
				data.NewConstr( // TxId (wrapped for V2)
					0,
					data.NewByteString(v.Id.Id().Bytes()),
				),
				data.NewInteger( // output index
					new(big.Int).SetUint64(uint64(v.Id.Index())),
				),
			),
			v.Output.ToPlutusData(),
		)
	case lcommon.TransactionInput:
		return data.NewConstr(
			0,
			data.NewConstr(
				0,
				data.NewByteString(
					v.Id().Bytes(),
				),
			),
			data.NewInteger(
				new(big.Int).SetUint64(uint64(v.Index())),
			),
		)
	case KeyValuePairs[ScriptPurpose, Redeemer]:
		tmpPairs := make([][2]data.PlutusData, len(v))
		for i := range v {
			tmpPairs[i] = [2]data.PlutusData{
				WithWrappedTransactionId{
					v[i].Key,
				}.ToPlutusData(),
				v[i].Value.ToPlutusData(),
			}
		}
		return data.NewMap(tmpPairs)
	case ScriptPurpose:
		// NOTE: This is a _small_ abuse of the 'WithWrappedTransactionId'. We know the wrapped
		// is needed for V1 and V2, and it also appears that for V1 and V2, the certifying
		// purpose mustn't include the certificate index. So, we also short-circuit it here.
		switch p := v.(type) {
		case ScriptPurposeMinting:
			return p.plutusData()
		case ScriptPurposeSpending:
			return data.NewConstr(
				1,
				WithWrappedTransactionId{
					p.Input.Id,
				}.ToPlutusData(),
			)
		case ScriptPurposeRewarding:
			return data.NewConstr(
				2,
				WithWrappedStakeCredential{
					p.StakeCredential,
				}.ToPlutusData(),
			)
		case ScriptPurposeCertifying:
			return data.NewConstr(
				3,
				WithPartialCertificates{
					p.Certificate,
				}.ToPlutusData(),
			)
		case ScriptPurposeGuarding:
			return p.plutusData()
		default:
			panic(fmt.Sprintf("unsupported type: %T", p))
		}
	default:
		panic(fmt.Sprintf("unsupported type: %T", v))
	}
}

type WithWrappedStakeCredential struct {
	Value any
}

func (w WithWrappedStakeCredential) ToPlutusData() data.PlutusData {
	switch v := w.Value.(type) {
	case KeyValuePairs[*lcommon.Address, *big.Int]:
		tmpPairs := make([][2]data.PlutusData, len(v))
		for i := range v {
			tmpPairs[i] = [2]data.PlutusData{
				data.NewConstr(
					0,
					v[i].Key.ToPlutusData(),
				),
				toPlutusData(v[i].Value),
			}
		}
		return data.NewMap(tmpPairs)
	case KeyValuePairs[*lcommon.Address, uint64]:
		tmpPairs := make([][2]data.PlutusData, len(v))
		for i := range v {
			tmpPairs[i] = [2]data.PlutusData{
				data.NewConstr(
					0,
					v[i].Key.ToPlutusData(),
				),
				toPlutusData(v[i].Value),
			}
		}
		return data.NewMap(tmpPairs)
	case Pairs[*lcommon.Address, *big.Int]:
		// V1 withdrawals: List of tuples, each tuple is Constr(0, StakingCredential, Integer)
		tmpItems := make([]data.PlutusData, len(v))
		for i := range v {
			tmpItems[i] = data.NewConstr(
				0,
				data.NewConstr(
					0,
					v[i].T1.ToPlutusData(),
				),
				toPlutusData(v[i].T2),
			)
		}
		return data.NewList(tmpItems...)
	case Pairs[*lcommon.Address, uint64]:
		// V1 withdrawals: List of tuples, each tuple is Constr(0, StakingCredential, Integer)
		tmpItems := make([]data.PlutusData, len(v))
		for i := range v {
			tmpItems[i] = data.NewConstr(
				0,
				data.NewConstr(
					0,
					v[i].T1.ToPlutusData(),
				),
				toPlutusData(v[i].T2),
			)
		}
		return data.NewList(tmpItems...)
	case lcommon.Credential:
		return data.NewConstr(
			0,
			v.ToPlutusData(),
		)
	case *lcommon.Credential:
		if v == nil {
			return nil
		}
		return data.NewConstr(
			0,
			v.ToPlutusData(),
		)
	default:
		panic(fmt.Sprintf("unsupported type: %T", v))
	}
}

type WithOptionDatum struct {
	Value any
}

func (w WithOptionDatum) ToPlutusData() data.PlutusData {
	switch v := w.Value.(type) {
	case WithZeroAdaAsset:
		switch v2 := v.Value.(type) {
		case []lcommon.TransactionOutput:
			tmpItems := make([]data.PlutusData, len(v2))
			for i := range v2 {
				tmpItems[i] = WithOptionDatum{WithZeroAdaAsset{v2[i]}}.ToPlutusData()
			}
			return data.NewList(tmpItems...)
		case lcommon.TransactionOutput:
			// We need to assign to a var to call ToPlutusData() with pointer receiver below
			addr := v2.Address()
			var datumHash Option[*lcommon.Blake2b256]
			if tmp := v2.DatumHash(); tmp != nil {
				datumHash.Value = tmp
			}
			return data.NewConstr(
				0,
				addr.ToPlutusData(),
				WithZeroAdaAsset{
					Value{
						CoinBigInt:   v2.Amount(),
						AssetsOutput: v2.Assets(),
					},
				}.ToPlutusData(),
				datumHash.ToPlutusData(),
			)
		case WithWrappedTransactionId:
			switch v3 := v2.Value.(type) {
			case []ResolvedInput:
				tmpItems := make([]data.PlutusData, len(v3))
				for i := range v3 {
					tmpItems[i] = WithOptionDatum{
						WithZeroAdaAsset{
							WithWrappedTransactionId{
								v3[i],
							},
						},
					}.ToPlutusData()
				}
				return data.NewList(tmpItems...)
			case ResolvedInput:
				return data.NewConstr(
					0,
					WithWrappedTransactionId{v3.Id}.ToPlutusData(),
					WithOptionDatum{WithZeroAdaAsset{v3.Output}}.ToPlutusData(),
				)
			default:
				panic(fmt.Sprintf("unsupported type: %T", v3))
			}
		default:
			panic(fmt.Sprintf("unsupported type: %T", v2))
		}
	default:
		panic(fmt.Sprintf("unsupported type: %T", v))
	}
}

type WithZeroAdaAsset struct {
	Value any
}

func (w WithZeroAdaAsset) ToPlutusData() data.PlutusData {
	switch v := w.Value.(type) {
	case Value:
		// For mint-only Values (txInfoMint), don't add ADA entry since you cannot mint ADA.
		// For output Values, always include ADA entry (even if 0).
		isMintOnly := v.AssetsMint != nil && v.AssetsOutput == nil

		// Pre-calculate total capacity and extract pairs once
		totalCap := 0
		if !isMintOnly {
			totalCap = 1 // ADA entry
		}
		var assetsOutputPairs, assetsMintPairs [][2]data.PlutusData
		if v.AssetsOutput != nil {
			assetsOutputPairs = v.AssetsOutput.ToPlutusData().(*data.Map).Pairs()
			totalCap += len(assetsOutputPairs)
		}
		if v.AssetsMint != nil {
			assetsMintPairs = v.AssetsMint.ToPlutusData().(*data.Map).Pairs()
			totalCap += len(assetsMintPairs)
		}

		// Allocate once with calculated capacity
		tmpPairs := make([][2]data.PlutusData, 0, totalCap)
		if !isMintOnly {
			if v.CoinBigInt != nil {
				tmpPairs = append(tmpPairs, coinBigIntToPlutusDataMapPair(v.CoinBigInt))
			} else {
				tmpPairs = append(tmpPairs, coinToPlutusDataMapPair(v.Coin))
			}
		}
		if assetsOutputPairs != nil {
			tmpPairs = append(tmpPairs, assetsOutputPairs...)
		}
		if assetsMintPairs != nil {
			tmpPairs = append(tmpPairs, assetsMintPairs...)
		}
		return data.NewMap(
			tmpPairs,
		)
	case uint64:
		return data.NewMap(
			[][2]data.PlutusData{coinToPlutusDataMapPair(v)},
		)
	case []lcommon.TransactionOutput:
		tmpItems := make([]data.PlutusData, len(v))
		for i := range v {
			tmpItems[i] = WithZeroAdaAsset{
				v[i],
			}.ToPlutusData()
		}
		return data.NewList(tmpItems...)
	case lcommon.TransactionOutput:
		// We need to assign to a var to call ToPlutusData() with pointer receiver below
		addr := v.Address()
		datumOption := data.NewConstr(0)
		if tmp := v.Datum(); tmp != nil {
			// Normalize, not Clone: Clone preserves the wire's
			// definite/indefinite array encoding, so a definite-encoded inline
			// datum would reach the script with bytes the reference
			// implementation never produces (it rebuilds script-visible values
			// fresh). A script that hashes or compares serialiseData of this
			// datum then diverges from cardano-ledger. Matches the inline-datum
			// handling in BabbageTransactionOutput.ToPlutusData.
			datumOption = data.NewConstr(
				2,
				data.NormalizeShared(tmp.Data),
			)
		} else if tmp := v.DatumHash(); tmp != nil {
			datumOption = data.NewConstr(
				1,
				tmp.ToPlutusData(),
			)
		}
		scriptRef := data.NewConstr(1)
		if tmp := v.ScriptRef(); tmp != nil {
			scriptRef = data.NewConstr(
				0,
				data.NewByteString(tmp.Hash().Bytes()),
			)
		}
		return data.NewConstr(
			0,
			addr.ToPlutusData(),
			WithZeroAdaAsset{
				Value{
					CoinBigInt:   v.Amount(),
					AssetsOutput: v.Assets(),
				},
			}.ToPlutusData(),
			datumOption,
			scriptRef,
		)
	case WithWrappedTransactionId:
		switch v2 := v.Value.(type) {
		case []ResolvedInput:
			tmpItems := make([]data.PlutusData, len(v2))
			for i := range v2 {
				tmpItems[i] = WithZeroAdaAsset{
					WithWrappedTransactionId{
						v2[i],
					},
				}.ToPlutusData()
			}
			return data.NewList(tmpItems...)
		case ResolvedInput:
			return data.NewConstr(
				0,
				WithWrappedTransactionId{
					v2.Id,
				}.ToPlutusData(),
				WithZeroAdaAsset{
					v2.Output,
				}.ToPlutusData(),
			)
		default:
			panic(fmt.Sprintf("unsupported type: %T", v2))
		}
	default:
		panic(fmt.Sprintf("unsupported type: %T", v))
	}
}

type WithPartialCertificates struct {
	Value any
}

func (w WithPartialCertificates) ToPlutusData() data.PlutusData {
	switch v := w.Value.(type) {
	case []lcommon.Certificate:
		tmpItems := make([]data.PlutusData, len(v))
		for i := range v {
			tmpItems[i] = WithPartialCertificates{
				v[i],
			}.ToPlutusData()
		}
		return data.NewList(tmpItems...)
	case lcommon.Certificate:
		switch c := v.(type) {
		case *lcommon.StakeRegistrationCertificate:
			return data.NewConstr(
				0,
				WithWrappedStakeCredential{c.StakeCredential}.ToPlutusData(),
			)
		case *lcommon.RegistrationCertificate:
			return data.NewConstr(
				0,
				WithWrappedStakeCredential{c.StakeCredential}.ToPlutusData(),
			)
		case *lcommon.StakeDeregistrationCertificate:
			return data.NewConstr(
				1,
				WithWrappedStakeCredential{c.StakeCredential}.ToPlutusData(),
			)
		case *lcommon.DeregistrationCertificate:
			return data.NewConstr(
				1,
				WithWrappedStakeCredential{c.StakeCredential}.ToPlutusData(),
			)
		case *lcommon.StakeDelegationCertificate:
			return data.NewConstr(
				2,
				WithWrappedStakeCredential{c.StakeCredential}.ToPlutusData(),
				c.PoolKeyHash.ToPlutusData(),
			)
		case *lcommon.PoolRegistrationCertificate:
			return data.NewConstr(
				3,
				toPlutusData(c.Operator),
				toPlutusData(c.VrfKeyHash),
			)
		case *lcommon.PoolRetirementCertificate:
			return data.NewConstr(
				4,
				toPlutusData(c.PoolKeyHash),
				data.NewInteger(new(big.Int).SetUint64(c.Epoch)),
			)
		case *lcommon.GenesisKeyDelegationCertificate:
			return data.NewConstr(5)
		case *lcommon.MoveInstantaneousRewardsCertificate:
			return data.NewConstr(6)
		default:
			panic(fmt.Sprintf("unsupported type: %T", c))
		}
	default:
		panic(fmt.Sprintf("unsupported type: %T", v))
	}
}

func coinToPlutusDataMapPair(val uint64) [2]data.PlutusData {
	return [2]data.PlutusData{
		data.NewByteString(nil),
		data.NewMap(
			[][2]data.PlutusData{
				{
					data.NewByteString(nil),
					data.NewInteger(
						new(big.Int).SetUint64(val),
					),
				},
			},
		),
	}
}

func coinBigIntToPlutusDataMapPair(val *big.Int) [2]data.PlutusData {
	if val == nil {
		val = new(big.Int)
	}
	return [2]data.PlutusData{
		data.NewByteString(nil),
		data.NewMap(
			[][2]data.PlutusData{
				{
					data.NewByteString(nil),
					data.NewInteger(new(big.Int).Set(val)),
				},
			},
		),
	}
}
