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
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/utxorpc/go-codegen/utxorpc/v1/cardano"
	v1alpha "github.com/utxorpc/go-codegen/utxorpc/v1alpha/cardano"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// The package re-decodes these v1alpha messages as v1, which silently drops or
// misreads any field whose wire form differs. A go-codegen update that changes
// one must fail here.
func TestTranscodedMessagesAreWireCompatible(t *testing.T) {
	t.Parallel()
	// Renamed fields that keep their number, type and meaning.
	renamed := []string{"Asset.output_coin", "NativeScript.script_pubkey"}
	// Fields the package converts itself or clears before re-decoding.
	rebuilt := []string{
		"Asset.mint_coin",
		"Multiasset.redeemer",
		"GovernanceAction.info_action",
		"ParameterChangeAction.protocol_param_update",
	}
	seen := map[protoreflect.FullName]bool{}
	var check func(t *testing.T, old, current protoreflect.MessageDescriptor)
	check = func(t *testing.T, old, current protoreflect.MessageDescriptor) {
		if seen[old.FullName()] {
			return
		}
		seen[old.FullName()] = true
		for i := range old.Fields().Len() {
			a := old.Fields().Get(i)
			name := string(old.Name()) + "." + string(a.Name())
			if slices.Contains(rebuilt, name) {
				continue
			}
			b := current.Fields().ByNumber(a.Number())
			require.NotNil(t, b, name)
			if !slices.Contains(renamed, name) {
				assert.Equal(t, a.Name(), b.Name(), name)
			}
			assert.Equal(t, a.Kind(), b.Kind(), name)
			assert.Equal(t, a.Cardinality(), b.Cardinality(), name)
			if a.Message() != nil && b.Message() != nil {
				check(t, a.Message(), b.Message())
			}
		}
	}
	for _, pair := range [][2]proto.Message{
		{&v1alpha.TxInput{}, &v1.TxInput{}},
		{&v1alpha.TxOutput{}, &v1.TxOutput{}},
		{&v1alpha.Collateral{}, &v1.Collateral{}},
		{&v1alpha.Withdrawal{}, &v1.Withdrawal{}},
		{&v1alpha.Certificate{}, &v1.Certificate{}},
		{&v1alpha.Metadata{}, &v1.Metadata{}},
		{&v1alpha.Script{}, &v1.Script{}},
		{&v1alpha.PlutusData{}, &v1.PlutusData{}},
		{&v1alpha.BigInt{}, &v1.BigInt{}},
		{&v1alpha.RationalNumber{}, &v1.RationalNumber{}},
		{&v1alpha.StakeCredential{}, &v1.StakeCredential{}},
		{&v1alpha.GovernanceActionProposal{}, &v1.GovernanceActionProposal{}},
		{&v1alpha.GovernanceActionId{}, &v1.GovernanceActionId{}},
		{&v1alpha.PParams{}, &v1.PParams{}},
	} {
		check(
			t,
			pair[0].ProtoReflect().Descriptor(),
			pair[1].ProtoReflect().Descriptor(),
		)
	}
}
