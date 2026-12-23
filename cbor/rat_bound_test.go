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

package cbor_test

import (
	"math/big"
	"math/rand"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/stretchr/testify/require"
)

func ratCbor(t *testing.T, num, denom *big.Int) []byte {
	t.Helper()
	numCbor, err := cbor.Encode(num)
	require.NoError(t, err)
	denomCbor, err := cbor.Encode(denom)
	require.NoError(t, err)
	data := []byte{0xd8, 0x1e, 0x82}
	data = append(data, numCbor...)
	return append(data, denomCbor...)
}

// fibonacciPair returns consecutive Fibonacci numbers, which are coprime and
// make every step of the Euclidean algorithm a quotient of one.
func fibonacciPair(bits int) (*big.Int, *big.Int) {
	a, b := big.NewInt(1), big.NewInt(1)
	for b.BitLen() < bits {
		a, b = b, new(big.Int).Add(a, b)
	}
	return a, b
}

func TestRatAcceptsOnlyBoundedReducedForm(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(7))
	// A common factor far wider than any reduced form is still reducible.
	factor := new(big.Int).Rand(rng, new(big.Int).Lsh(big.NewInt(1), 80*1024))
	factor.SetBit(factor, 80*1024, 1)
	fibNum, fibDenom := fibonacciPair(1074)
	for name, pair := range map[string][2]*big.Int{
		"word64":           {big.NewInt(1), big.NewInt(3)},
		"negative":         {big.NewInt(-7), big.NewInt(21)},
		"negative denom":   {big.NewInt(7), big.NewInt(-21)},
		"zero":             {big.NewInt(0), big.NewInt(5)},
		"float64 range":    {fibNum, fibDenom},
		"scaled":           {new(big.Int).Mul(factor, big.NewInt(1)), new(big.Int).Mul(factor, big.NewInt(2))},
		"scaled fibonacci": {new(big.Int).Mul(factor, fibNum), new(big.Int).Mul(factor, fibDenom)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var r cbor.Rat
			_, err := cbor.Decode(ratCbor(t, pair[0], pair[1]), &r)
			require.NoError(t, err)
			require.Zero(t, r.Cmp(new(big.Rat).SetFrac(pair[0], pair[1])))
		})
	}
	bigNum, bigDenom := fibonacciPair(8192)
	random := new(big.Int).Rand(rng, new(big.Int).Lsh(big.NewInt(1), 1<<20))
	for name, pair := range map[string][2]*big.Int{
		"wide reduced form": {bigNum, bigDenom},
		"wide numerator":    {random, big.NewInt(1)},
		"wide denominator":  {big.NewInt(1), random},
		"scaled wide": {
			new(big.Int).Mul(factor, bigNum),
			new(big.Int).Mul(factor, bigDenom),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var r cbor.Rat
			_, err := cbor.Decode(ratCbor(t, pair[0], pair[1]), &r)
			require.ErrorContains(t, err, "exceeds 4096 bits")
		})
	}
}
