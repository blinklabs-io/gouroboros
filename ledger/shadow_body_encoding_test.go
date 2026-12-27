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

package ledger_test

import (
	"fmt"
	"io/fs"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/ouroboros-mock/fixtures"
	"github.com/stretchr/testify/require"
)

// genericBody encodes a constructed body through the reflective shadow type,
// repeating the steps each era's MarshalCBOR takes around that encoding.
func genericBody(t *testing.T, body common.TransactionBody) []byte {
	t.Helper()
	required := []uint{0, 1, 2}
	var conwayBody *conway.ConwayTransactionBody
	switch b := body.(type) {
	case *shelley.ShelleyTransactionBody:
		tmp := *b
		tmp.TxCertificates = common.PreConwayCertificates(tmp.TxCertificates)
		body = &tmp
	case *allegra.AllegraTransactionBody:
		tmp := *b
		tmp.TxCertificates = common.PreConwayCertificates(tmp.TxCertificates)
		body = &tmp
	case *mary.MaryTransactionBody:
		tmp := *b
		tmp.TxCertificates = common.PreConwayCertificates(tmp.TxCertificates)
		body = &tmp
	case *alonzo.AlonzoTransactionBody:
		tmp := *b
		tmp.TxCertificates = common.PreConwayCertificates(tmp.TxCertificates)
		body = &tmp
	case *babbage.BabbageTransactionBody:
		tmp := *b
		tmp.TxCertificates = common.PreConwayCertificates(tmp.TxCertificates)
		body = &tmp
	case *conway.ConwayTransactionBody:
		conwayBody = b
	case *dijkstra.DijkstraSubTransactionBody:
		required = []uint{0, 1}
	}
	ret, err := common.EncodeTransactionBodyWithValidityIntervalUpperBound(
		body,
		required...,
	)
	require.NoError(t, err)
	if conwayBody == nil {
		return ret
	}
	// Conway then writes its certificates and proposals as tagged sets.
	fields, _, err := cbor.DecodeRawMap[uint](ret)
	require.NoError(t, err)
	require.NotNil(t, fields)
	if fields == nil {
		return ret
	}
	if len(conwayBody.TxCertificates) > 0 {
		set := cbor.NewSetType(conwayBody.TxCertificates, true)
		fields[4], err = cbor.Encode(&set)
		require.NoError(t, err)
	}
	if len(conwayBody.TxProposalProcedures) > 0 {
		set := cbor.NewSetType(conwayBody.TxProposalProcedures, true)
		fields[20], err = cbor.Encode(&set)
		require.NoError(t, err)
	}
	ret, err = cbor.Encode(fields)
	require.NoError(t, err)
	return ret
}

func requireGenericBody(t *testing.T, body common.TransactionBody) {
	t.Helper()
	marshaler, ok := body.(interface{ MarshalCBOR() ([]byte, error) })
	require.True(t, ok, "%T", body)
	got, err := marshaler.MarshalCBOR()
	require.NoError(t, err, "%T", body)
	require.Equal(t, genericBody(t, body), got, "%T", body)
}

func TestTransactionBodyEncodingMatchesEncodeGenericOnFixtures(t *testing.T) {
	t.Parallel()
	seen := map[string]int{}
	check := func(body common.TransactionBody) {
		requireGenericBody(t, body)
		seen[fmt.Sprintf("%T", body)]++
	}
	for _, block := range shadowFixtureBlocks(t) {
		for _, tx := range block.Transactions() {
			// Each body is a copy with its stored bytes cleared, so that
			// MarshalCBOR encodes the fields.
			switch v := tx.(type) {
			case *shelley.ShelleyTransaction:
				body := v.Body
				body.SetCbor(nil)
				check(&body)
			case *allegra.AllegraTransaction:
				body := v.Body
				body.SetCbor(nil)
				check(&body)
			case *mary.MaryTransaction:
				body := v.Body
				body.SetCbor(nil)
				check(&body)
			case *alonzo.AlonzoTransaction:
				body := v.Body
				body.SetCbor(nil)
				check(&body)
			case *babbage.BabbageTransaction:
				body := v.Body
				body.SetCbor(nil)
				check(&body)
			case *conway.ConwayTransaction:
				body := v.Body
				body.SetCbor(nil)
				check(&body)
			}
		}
	}
	// The golden blocks have no Dijkstra entry, so take its GenTx.
	data, err := fs.ReadFile(
		fixtures.EmbeddedFixtures(),
		"upstream/ouroboros-consensus/ouroboros-consensus-cardano/golden/"+
			"cardano/CardanoNodeToNodeVersion2/GenTx_Dijkstra",
	)
	require.NoError(t, err)
	var genTx struct {
		cbor.StructAsArray
		Era uint
		Tx  cbor.Tag
	}
	_, err = cbor.Decode(data, &genTx)
	require.NoError(t, err)
	wire, ok := genTx.Tx.Content.([]byte)
	require.True(t, ok)
	tx, err := dijkstra.NewDijkstraTransactionFromCbor(wire)
	require.NoError(t, err)
	dijkstraBody := tx.Body
	dijkstraBody.SetCbor(nil)
	check(&dijkstraBody)
	for _, name := range []string{
		"*dijkstra.DijkstraTransactionBody",
		"*shelley.ShelleyTransactionBody",
		"*allegra.AllegraTransactionBody",
		"*mary.MaryTransactionBody",
		"*alonzo.AlonzoTransactionBody",
		"*babbage.BabbageTransactionBody",
		"*conway.ConwayTransactionBody",
	} {
		require.Positive(t, seen[name], name)
	}
}

// Constructed bodies cover the explicit zero values and certificate rewrites
// that the fixtures do not, and the Dijkstra sub-transaction body.
func TestTransactionBodyEncodingMatchesEncodeGenericConstructed(t *testing.T) {
	t.Parallel()
	pool := &common.PoolRegistrationCertificate{
		CertType:   uint(common.CertificateTypePoolRegistration),
		Margin:     common.NewGenesisRat(1, 3),
		PoolOwners: []common.AddrKeyHash{{}},
	}
	require.NoError(t, pool.SetRewardAccountCredential(
		common.Credential{},
		common.AddressNetworkTestnet,
	))
	certificates := []common.CertificateWrapper{{
		Type:        uint(common.CertificateTypePoolRegistration),
		Certificate: pool,
	}}
	networkId := uint8(0)
	var lowerBound uint64
	hash := common.Blake2b256{1}
	bodies := []common.TransactionBody{
		&shelley.ShelleyTransactionBody{
			TxFee: 1, TxCertificates: certificates, TxAuxDataHash: &hash,
		},
		&allegra.AllegraTransactionBody{
			TxFee: 1, TxCertificates: certificates, TxAuxDataHash: &hash,
		},
		&mary.MaryTransactionBody{
			TxFee: 1, TxCertificates: certificates,
			TxValidityIntervalStart: &lowerBound,
		},
		&alonzo.AlonzoTransactionBody{
			TxFee: 1, TxCertificates: certificates, TxScriptDataHash: &hash,
		},
		&babbage.BabbageTransactionBody{
			TxFee: 1, TxCertificates: certificates, TxTotalCollateral: 2,
		},
		&conway.ConwayTransactionBody{
			TxFee: 1, TxCertificates: certificates, TxNetworkId: &networkId,
			TxDonation: 2,
		},
		&dijkstra.DijkstraTransactionBody{
			TxFee: 1, TxCertificates: certificates, TxNetworkId: &networkId,
			TxDonation: 2,
		},
		&dijkstra.DijkstraSubTransactionBody{
			Ttl: 5, TxCertificates: certificates, TxNetworkId: &networkId,
			TxDonation: 2,
		},
	}
	for _, body := range bodies {
		requireGenericBody(t, body)
	}
}
