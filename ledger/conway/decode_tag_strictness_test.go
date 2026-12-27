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
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/internal/testdata"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/stretchr/testify/require"
)

const (
	tagTestInput   = "825820" + "0000000000000000000000000000000000000000000000000000000000000000" + "00"
	tagTestAddress = "581d60" + "11111111111111111111111111111111111111111111111111111111"
	tagTestReward  = "581de0" + "22222222222222222222222222222222222222222222222222222222"
	tagTestCred    = "8200581c" + "33333333333333333333333333333333333333333333333333333333"
	tagTestHash32  = "5820" + "4444444444444444444444444444444444444444444444444444444444444444"
	tagTestInputs  = "00" + "d90102" + "81" + tagTestInput
	tagTestOutputs = "01" + "81" + "82" + tagTestAddress + "1a000f4240"
	tagTestFee     = "02" + "1a000249f0"
	tagTestAnchor  = "82" + "60" + tagTestHash32
)

// tagTestBody builds a body map from encoded key and value pairs, which must
// already be in key order.
func tagTestBody(fields ...string) string {
	return fmt.Sprintf("%02x", 0xa0+len(fields)) + strings.Join(fields, "")
}

func tagTestTx(body, witnessSet, valid string) string {
	return "84" + body + witnessSet + valid + "f6"
}

func decodeTagTestTx(t *testing.T, txHex string) error {
	t.Helper()
	data, err := hex.DecodeString(txHex)
	require.NoError(t, err)
	_, err = conway.NewConwayTransactionFromCbor(data)
	return err
}

func TestConwayTransactionRejectsMisplacedTags(t *testing.T) {
	t.Parallel()
	defaultBody := tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee)
	withBody := func(fields ...string) string {
		return tagTestTx(tagTestBody(fields...), "a0", "f5")
	}
	certBody := func(cert string) string {
		return withBody(
			tagTestInputs, tagTestOutputs, tagTestFee, "04"+"81"+cert,
		)
	}
	for _, tc := range []struct {
		name string
		tx   string
	}{
		{
			name: "bignum fee",
			tx:   withBody(tagTestInputs, tagTestOutputs, "02c2430249f0"),
		},
		{
			name: "bignum donation",
			tx: withBody(
				tagTestInputs, tagTestOutputs, tagTestFee, "16c24101",
			),
		},
		{
			name: "bignum withdrawal amount",
			tx: withBody(
				tagTestInputs, tagTestOutputs, tagTestFee,
				"05a1"+tagTestReward+"c24101",
			),
		},
		{
			name: "bignum proposal deposit",
			tx: withBody(
				tagTestInputs, tagTestOutputs, tagTestFee,
				"14"+"81"+"84"+"c2431e8480"+tagTestReward+"8106"+tagTestAnchor,
			),
		},
		{
			name: "bignum registration certificate coin",
			tx:   certBody("8307" + tagTestCred + "c24101"),
		},
		{
			name: "bignum unregistration certificate coin",
			tx:   certBody("8308" + tagTestCred + "c24101"),
		},
		{
			name: "bignum DRep registration certificate coin",
			tx:   certBody("8410" + tagTestCred + "c24101" + "f6"),
		},
		{
			name: "bignum redeemer index",
			tx: tagTestTx(
				defaultBody, "a105"+"81"+"8400c24100"+"00"+"820000", "f5",
			),
		},
		{
			name: "self-describe body",
			tx:   tagTestTx("d9d9f7"+defaultBody, "a0", "f5"),
		},
		{
			name: "self-describe fee",
			tx:   withBody(tagTestInputs, tagTestOutputs, "02d9d9f71a000249f0"),
		},
		{
			name: "self-describe input set",
			tx: withBody(
				"00d9d9f7d9010281"+tagTestInput, tagTestOutputs, tagTestFee,
			),
		},
		{
			name: "self-describe witness set",
			tx:   tagTestTx(defaultBody, "d9d9f7a0", "f5"),
		},
		{
			name: "self-describe validity flag",
			tx:   tagTestTx(defaultBody, "a0", "d9d9f7f5"),
		},
		{
			name: "self-describe output address",
			tx: withBody(
				tagTestInputs,
				"018182d9d9f7"+tagTestAddress+"1a000f4240",
				tagTestFee,
			),
		},
		{
			name: "self-describe output coin",
			tx: withBody(
				tagTestInputs,
				"018182"+tagTestAddress+"d9d9f71a000f4240",
				tagTestFee,
			),
		},
		{
			name: "tag 99 fee",
			tx:   withBody(tagTestInputs, tagTestOutputs, "02d8631a000249f0"),
		},
		{
			name: "tag 99 outputs array",
			tx: withBody(
				tagTestInputs,
				"01d8638182"+tagTestAddress+"1a000f4240",
				tagTestFee,
			),
		},
		{
			name: "tag 99 output address",
			tx: withBody(
				tagTestInputs,
				"018182d863"+tagTestAddress+"1a000f4240",
				tagTestFee,
			),
		},
		{
			name: "tag 99 witness set",
			tx:   tagTestTx(defaultBody, "d863a0", "f5"),
		},
		{
			name: "tag 1 fee",
			tx:   withBody(tagTestInputs, tagTestOutputs, "02c11a000249f0"),
		},
		{
			name: "tag 258 outputs array",
			tx: withBody(
				tagTestInputs,
				"01d901028182"+tagTestAddress+"1a000f4240",
				tagTestFee,
			),
		},
		{
			name: "tag 24 datum hash option",
			tx: withBody(
				tagTestInputs,
				"0181a300"+tagTestAddress+"011a000f4240"+
					"028200d818"+tagTestHash32,
				tagTestFee,
			),
		},
		{
			name: "tag 30 input",
			tx: withBody(
				"0081d81e"+tagTestInput, tagTestOutputs, tagTestFee,
			),
		},
		{
			name: "tag 258 certificate member",
			tx:   certBody("d901028307" + tagTestCred + "01"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.ErrorIs(t, decodeTagTestTx(t, tc.tx), common.ErrDecodeNotAccepted)
		})
	}
}

func TestConwayTransactionAcceptsTagsTheLedgerAllows(t *testing.T) {
	t.Parallel()
	poolRegistration := "8a03" +
		"581c" + "55555555555555555555555555555555555555555555555555555555" +
		tagTestHash32 +
		"1a000f4240" + "1a000f4240" +
		"d81e820102" +
		tagTestReward +
		"d9010281" + "581c" + "55555555555555555555555555555555555555555555555555555555" +
		"80" + "f6"
	parameterChange := "8400f6" + "a10ad81e820102" + "f6"
	for _, tc := range []struct {
		name string
		tx   string
	}{
		{
			name: "tagged input set",
			tx: tagTestTx(
				tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee),
				"a0", "f5",
			),
		},
		{
			name: "untagged input set",
			tx: tagTestTx(
				tagTestBody("0081"+tagTestInput, tagTestOutputs, tagTestFee),
				"a0", "f5",
			),
		},
		{
			name: "inline datum and reference script",
			tx: tagTestTx(
				tagTestBody(
					tagTestInputs,
					"0181a400"+tagTestAddress+"011a000f4240"+
						"028201d81843c24100"+"03d81844820341"+"01",
					tagTestFee,
				),
				"a0", "f5",
			),
		},
		{
			name: "pool registration rational and owner set",
			tx: tagTestTx(
				tagTestBody(
					tagTestInputs, tagTestOutputs, tagTestFee,
					"04d9010281"+poolRegistration,
				),
				"a0", "f5",
			),
		},
		{
			name: "parameter change rational",
			tx: tagTestTx(
				tagTestBody(
					tagTestInputs, tagTestOutputs, tagTestFee,
					"14d9010281"+"84"+"1a000f4240"+tagTestReward+
						parameterChange+tagTestAnchor,
				),
				"a0", "f5",
			),
		},
		{
			name: "bignum rational components",
			tx: tagTestTx(
				tagTestBody(
					tagTestInputs, tagTestOutputs, tagTestFee,
					"14d9010281"+"84"+"1a000f4240"+tagTestReward+
						"8400f6"+"a10ad81e82c24101c24102"+"f6"+tagTestAnchor,
				),
				"a0", "f5",
			),
		},
		{
			name: "three-component transaction with tagged auxiliary data",
			tx: "83" + tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee) +
				"a0" + "d90103a0",
		},
		{
			name: "indefinite three-component transaction with tagged auxiliary data",
			tx: "9f" + tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee) +
				"a0" + "d90103a0" + "ff",
		},
		{
			name: "one-byte-length three-component transaction with tagged auxiliary data",
			tx: "9803" + tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee) +
				"a0" + "d90103a0",
		},
		{
			name: "bignum plutus data",
			tx: tagTestTx(
				tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee),
				"a104d9010281c249010000000000000000", "f5",
			),
		},
		{
			name: "bignum redeemer data",
			tx: tagTestTx(
				tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee),
				"a105818400"+"00"+"d87981c249010000000000000000"+"820000",
				"f5",
			),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, decodeTagTestTx(t, tc.tx))
		})
	}
}

func TestConwayBlockRejectsSelfDescribeTagOnTransactionParts(t *testing.T) {
	t.Parallel()
	blockCbor, err := hex.DecodeString(
		strings.TrimSpace(testdata.ConwayBlockHex),
	)
	require.NoError(t, err)
	_, err = conway.NewConwayBlockFromCbor(
		blockCbor,
		common.VerifyConfig{SkipBodyHashValidation: true},
	)
	require.NoError(t, err)
	for _, component := range []int{1, 2} {
		t.Run(fmt.Sprintf("component %d", component), func(t *testing.T) {
			t.Parallel()
			var components []cbor.RawMessage
			_, err := cbor.Decode(blockCbor, &components)
			require.NoError(t, err)
			var entries []cbor.RawMessage
			_, err = cbor.Decode(components[component], &entries)
			require.NoError(t, err)
			require.NotEmpty(t, entries)
			entries[0] = append([]byte{0xd9, 0xd9, 0xf7}, entries[0]...)
			components[component], err = cbor.Encode(entries)
			require.NoError(t, err)
			tagged, err := cbor.Encode(components)
			require.NoError(t, err)
			_, err = conway.NewConwayBlockFromCbor(
				tagged,
				common.VerifyConfig{SkipBodyHashValidation: true},
			)
			require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
		})
	}
}

func TestConwayDecodeRejectsSelfDescribeTagAtTopLevel(t *testing.T) {
	t.Parallel()
	body, err := hex.DecodeString(
		tagTestBody(tagTestInputs, tagTestOutputs, tagTestFee),
	)
	require.NoError(t, err)
	_, err = conway.NewConwayTransactionBodyFromCbor(body)
	require.NoError(t, err)
	selfDescribe := []byte{0xd9, 0xd9, 0xf7}
	_, err = conway.NewConwayTransactionBodyFromCbor(
		append(selfDescribe, body...),
	)
	require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
	tx := append([]byte{0x84}, body...)
	tx = append(tx, 0xa0, 0xf5, 0xf6)
	_, err = conway.NewConwayTransactionFromCbor(tx)
	require.NoError(t, err)
	_, err = conway.NewConwayTransactionFromCbor(append(selfDescribe, tx...))
	require.ErrorIs(t, err, common.ErrDecodeNotAccepted)
}
