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

package conway

import (
	"fmt"

	"github.com/blinklabs-io/gouroboros/internal/cbortags"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// The rules below list the positions of the Conway CDDL where cardano-ledger
// decodes a tag: sets (258), embedded CBOR (24), rationals (30), the
// auxiliary data map (259), and the contents of Plutus data and metadata,
// whose own decoders govern their tags. A tag anywhere else, including the
// self-describe tag 55799 and a bignum in place of an unsigned integer, does
// not decode there.

const tagAuxiliaryData = 259

var (
	conwayTagRuleOutput = cbortags.MapOrArray(
		cbortags.Fields(map[uint64]cbortags.Rule{
			2: cbortags.ByKind(map[uint64]cbortags.Rule{
				1: cbortags.Tuple(
					cbortags.NoTags,
					cbortags.OptionalTag(cbortags.TagCbor, cbortags.NoTags),
				),
			}),
			3: cbortags.OptionalTag(cbortags.TagCbor, cbortags.NoTags),
		}),
		cbortags.NoTags,
	)

	conwayTagRuleCertificate = cbortags.ByKind(map[uint64]cbortags.Rule{
		// pool_registration: margin is a unit interval, owners a set.
		3: cbortags.Tuple(
			cbortags.NoTags, cbortags.NoTags, cbortags.NoTags,
			cbortags.NoTags, cbortags.NoTags,
			cbortags.Rational,
			cbortags.NoTags,
			cbortags.Set(cbortags.NoTags),
		),
	})

	conwayTagRuleProtocolParameterUpdate = cbortags.Fields(
		map[uint64]cbortags.Rule{
			9:  cbortags.Rational,
			10: cbortags.Rational,
			11: cbortags.Rational,
			19: cbortags.Tuple(cbortags.Rational, cbortags.Rational),
			25: cbortags.ArrayOf(cbortags.Rational),
			26: cbortags.ArrayOf(cbortags.Rational),
			33: cbortags.Rational,
		},
	)

	conwayTagRuleGovAction = cbortags.ByKind(map[uint64]cbortags.Rule{
		0: cbortags.Tuple(
			cbortags.NoTags, cbortags.NoTags,
			conwayTagRuleProtocolParameterUpdate,
		),
		4: cbortags.Tuple(
			cbortags.NoTags, cbortags.NoTags,
			cbortags.Set(cbortags.NoTags),
			cbortags.NoTags,
			cbortags.Rational,
		),
	})

	conwayTagRuleBody = cbortags.Fields(map[uint64]cbortags.Rule{
		0:  cbortags.Set(cbortags.NoTags),
		1:  cbortags.ArrayOf(conwayTagRuleOutput),
		4:  cbortags.Set(conwayTagRuleCertificate),
		13: cbortags.Set(cbortags.NoTags),
		14: cbortags.Set(cbortags.NoTags),
		16: conwayTagRuleOutput,
		18: cbortags.Set(cbortags.NoTags),
		20: cbortags.Set(cbortags.Tuple(
			cbortags.NoTags, cbortags.NoTags, conwayTagRuleGovAction,
		)),
	})

	conwayTagRuleWitnessSet = cbortags.Fields(map[uint64]cbortags.Rule{
		0: cbortags.Set(cbortags.NoTags),
		1: cbortags.Set(cbortags.NoTags),
		2: cbortags.Set(cbortags.NoTags),
		3: cbortags.Set(cbortags.NoTags),
		4: cbortags.Set(cbortags.Any),
		5: cbortags.MapOrArray(
			cbortags.MapOf(
				cbortags.NoTags,
				cbortags.Tuple(cbortags.Any, cbortags.NoTags),
			),
			cbortags.ArrayOf(cbortags.Tuple(
				cbortags.NoTags, cbortags.NoTags, cbortags.Any,
			)),
		),
		6: cbortags.Set(cbortags.NoTags),
		7: cbortags.Set(cbortags.NoTags),
	})

	conwayTagRuleAuxiliaryData = cbortags.OptionalTag(
		tagAuxiliaryData, cbortags.Any,
	)

	// The body and witness set check their own contents when they decode,
	// so the enclosing transaction and block only refuse a tag in front of
	// them, which the typed decoder would drop before they see it.
	conwayTagRuleTransactionWithValidity = cbortags.Tuple(
		cbortags.Untagged,
		cbortags.Untagged,
		cbortags.NoTags,
		conwayTagRuleAuxiliaryData,
	)

	// A transaction without the validity flag holds its auxiliary data third.
	conwayTagRuleTransactionWithoutValidity = cbortags.Tuple(
		cbortags.Untagged,
		cbortags.Untagged,
		conwayTagRuleAuxiliaryData,
	)

	conwayTagRuleBlock = cbortags.Tuple(
		cbortags.Untagged,
		cbortags.ArrayOf(cbortags.Untagged),
		cbortags.ArrayOf(cbortags.Untagged),
		cbortags.MapOf(cbortags.NoTags, conwayTagRuleAuxiliaryData),
		cbortags.NoTags,
	)
)

// conwayTagRuleTransaction checks a transaction by its component count,
// whatever length encoding the array uses.
var conwayTagRuleTransaction = cbortags.ByCount(
	map[int]cbortags.Rule{3: conwayTagRuleTransactionWithoutValidity},
	conwayTagRuleTransactionWithValidity,
)

// rejectLeadingTag refuses data that starts with a tag. The typed decoder
// drops tag 55799 before calling a type's UnmarshalCBOR, so a top-level
// decode entry point has to look at the bytes itself.
func rejectLeadingTag(data []byte) error {
	if len(data) > 0 && data[0]>>5 == 6 {
		return fmt.Errorf(
			"%w: item must not start with a CBOR tag",
			common.ErrDecodeNotAccepted,
		)
	}
	return nil
}
