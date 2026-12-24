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

package peras

import "math/big"

// Local sortition follows the reference implementation, which computes in
// a fixed-point type with 34 decimal digits whose multiplication, division
// and conversion from a rational all round toward negative infinity.

var fixedScale = new(big.Int).Exp(big.NewInt(10), big.NewInt(34), nil)

// sortitionMaxTerms bounds the Taylor expansion, as in the reference.
const sortitionMaxTerms = 1000

// floorDiv divides rounding toward negative infinity. b must be positive.
func floorDiv(a, b *big.Int) *big.Int {
	// DivMod is Euclidean, which equals floor division for b > 0.
	q, _ := new(big.Int).DivMod(a, b, new(big.Int))
	return q
}

func fixedFromRat(r *big.Rat) *big.Int {
	return floorDiv(new(big.Int).Mul(r.Num(), fixedScale), r.Denom())
}

func fixedMul(a, b *big.Int) *big.Int {
	return floorDiv(new(big.Int).Mul(a, b), fixedScale)
}

func fixedDiv(a, b *big.Int) *big.Int {
	return floorDiv(new(big.Int).Mul(a, fixedScale), b)
}

// numSeats returns how many non-persistent seats local sortition grants a
// voter with the given stake and normalized VRF output. nonPersistentSize
// is the target number of non-persistent seats and totalStake the stake of
// all non-persistent candidates.
func numSeats(
	nonPersistentSize uint64,
	totalStake, voterStake, normalized *big.Rat,
) uint64 {
	if voterStake.Sign() <= 0 {
		return 0
	}
	expected := new(big.Rat).SetInt(new(big.Int).SetUint64(nonPersistentSize))
	expected.Mul(expected, voterStake)
	expected.Quo(expected, totalStake)
	lambda := fixedFromRat(expected)
	if lambda.Sign() <= 0 {
		return 0
	}
	// orders[0] = vrf/lambda; orders[i+1] = k_i*orders[i]/lambda. The
	// reference enumerates k_i from the fixed-point literal 2 in steps of
	// the type's smallest unit, so k_i is 2 plus i units, not 2+i.
	order := fixedDiv(fixedFromRat(normalized), lambda)
	two := new(big.Int).Mul(big.NewInt(2), fixedScale)
	bound := new(big.Int).Mul(big.NewInt(3), fixedScale)
	x := new(big.Int).Neg(lambda)
	err := new(big.Int).Set(x)
	acc := new(big.Int).Set(fixedScale)
	divisor := new(big.Int).Set(fixedScale)
	terms := 0
	for index := uint64(0); ; index++ {
		// Decide order against e^-lambda, advancing the shared series.
		for {
			if terms == sortitionMaxTerms {
				return index
			}
			divisor = new(big.Int).Add(divisor, fixedScale)
			acc = new(big.Int).Add(acc, err)
			err = fixedDiv(fixedMul(err, x), divisor)
			errorTerm := new(big.Int).Abs(fixedMul(err, bound))
			terms++
			if order.Cmp(new(big.Int).Add(acc, errorTerm)) >= 0 {
				return index
			}
			if order.Cmp(new(big.Int).Sub(acc, errorTerm)) < 0 {
				break
			}
		}
		k := new(big.Int).Add(two, new(big.Int).SetUint64(index))
		order = fixedDiv(fixedMul(k, order), lambda)
	}
}
