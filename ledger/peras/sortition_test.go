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

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
)

// With one expected seat and the voter holding all non-persistent stake,
// lambda is 1 and e^-1 is about 0.3679. Each case is worked by hand from the
// reference algorithm: the seat count is the index of the first threshold
// order[i] that reaches e^-lambda, where order[0] = p/lambda and
// order[i+1] = k_i*order[i]/lambda.
func TestNumSeatsReferenceAlgorithm(t *testing.T) {
	t.Parallel()
	one := big.NewRat(1, 1)
	cases := []struct {
		name  string
		p     *big.Rat
		seats uint64
	}{
		{"above e^-1", big.NewRat(9, 10), 0},
		{"order 1 reaches", big.NewRat(1, 4), 1},
		{"order 2 reaches", big.NewRat(1, 10), 2},
		// order[2] is 4p with k = 2 and 6p with k = 3, so the reference's
		// fixed-point enumeration from 2 in unit steps yields 3 seats
		// where factorials would yield 2.
		{"unit-step enumeration", big.NewRat(7, 100), 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.seats, numSeats(1, one, one, tc.p))
		})
	}
}

func TestNumSeatsZeroCases(t *testing.T) {
	t.Parallel()
	one := big.NewRat(1, 1)
	p := big.NewRat(1, 10)
	assert.Equal(t, uint64(0), numSeats(1, one, new(big.Rat), p))
	// lambda underflows the fixed-point resolution.
	tiny := new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Exp(
		big.NewInt(10), big.NewInt(40), nil))
	assert.Equal(t, uint64(0), numSeats(1, one, tiny, p))
	assert.Equal(t, uint64(0), numSeats(0, one, one, p))
}

// For lambda up to one, more stake never means fewer seats for a fixed
// output. Beyond that the reference's unit-step enumeration stops the
// series growing as it should, so no monotonicity is asserted there.
func TestNumSeatsGrowsWithStake(t *testing.T) {
	t.Parallel()
	total := big.NewRat(100, 1)
	p := big.NewRat(1, 5)
	var prev uint64
	for stake := int64(1); stake <= 10; stake++ {
		got := numSeats(10, total, big.NewRat(stake, 1), p)
		assert.GreaterOrEqual(t, got, prev, "stake %d", stake)
		prev = got
	}
	assert.Greater(t, prev, uint64(0))
}
