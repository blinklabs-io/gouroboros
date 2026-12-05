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

package conway_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/stretchr/testify/assert"
)

// A credential hash's String method already returns hex, so %x would encode
// it a second time; the message must carry it in its single hex form.
func TestResignedCommitteeMemberErrorPrintsHashOnce(t *testing.T) {
	hash := common.NewBlake2b224(bytes.Repeat([]byte{0x8f}, 28))
	err := conway.ResignedCommitteeMemberError{
		ColdCredential: common.Credential{
			CredType:   common.CredentialTypeAddrKeyHash,
			Credential: hash,
		},
	}
	want := hex.EncodeToString(hash[:])
	assert.Contains(t, err.Error(), want)
	assert.NotContains(t, err.Error(), hex.EncodeToString([]byte(want)))
}
