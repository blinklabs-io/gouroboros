package conway_test

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

func TestConwayTransactionBodyMarshalRejectsDuplicateSetMembers(t *testing.T) {
	t.Parallel()
	inputA := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	inputB := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		1,
	)
	signer := common.NewBlake2b224(make([]byte, 28))
	inputs := func(items ...shelley.ShelleyTransactionInput) []shelley.ShelleyTransactionInput {
		return items
	}
	cases := []struct {
		name   string
		mutate func(b *conway.ConwayTransactionBody, dup bool)
	}{
		{"inputs", func(b *conway.ConwayTransactionBody, dup bool) {
			items := inputs(inputA, inputB)
			if dup {
				items = inputs(inputA, inputA)
			}
			b.TxInputs = conway.NewConwayTransactionInputSet(items)
		}},
		{"collateral", func(b *conway.ConwayTransactionBody, dup bool) {
			items := inputs(inputA, inputB)
			if dup {
				items = inputs(inputA, inputA)
			}
			b.TxCollateral = cbor.NewSetType(items, true)
		}},
		{"reference inputs", func(b *conway.ConwayTransactionBody, dup bool) {
			items := inputs(inputA, inputB)
			if dup {
				items = inputs(inputA, inputA)
			}
			b.TxReferenceInputs = cbor.NewSetType(items, true)
		}},
		{"required signers", func(b *conway.ConwayTransactionBody, dup bool) {
			items := []common.Blake2b224{signer, common.NewBlake2b224(append(make([]byte, 27), 1))}
			if dup {
				items = []common.Blake2b224{signer, signer}
			}
			b.TxRequiredSigners = cbor.NewSetType(items, true)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			valid := conway.ConwayTransactionBody{}
			valid.TxInputs = conway.NewConwayTransactionInputSet(inputs(inputA))
			tc.mutate(&valid, false)
			encoded, err := valid.MarshalCBOR()
			require.NoError(t, err)
			var decoded conway.ConwayTransactionBody
			_, err = cbor.Decode(encoded, &decoded)
			require.NoError(t, err)

			bad := conway.ConwayTransactionBody{}
			bad.TxInputs = conway.NewConwayTransactionInputSet(inputs(inputA))
			tc.mutate(&bad, true)
			_, err = bad.MarshalCBOR()
			require.ErrorContains(t, err, "duplicate member in set")
		})
	}
}

func TestConwayTransactionBodyMarshalRejectsDuplicateCertificates(t *testing.T) {
	t.Parallel()
	t.Run("certificates", func(t *testing.T) {
		t.Parallel()
		cert := func() common.CertificateWrapper {
			return common.CertificateWrapper{
				Type: uint(common.CertificateTypeRegistration),
				Certificate: &common.RegistrationCertificate{
					CertType: uint(common.CertificateTypeRegistration),
					StakeCredential: common.Credential{
						CredType:   common.CredentialTypeAddrKeyHash,
						Credential: common.NewBlake2b224(make([]byte, 28)),
					},
					Amount: 2_000_000,
				},
			}
		}
		b := conway.ConwayTransactionBody{}
		b.TxCertificates = []common.CertificateWrapper{cert(), cert()}
		_, err := b.MarshalCBOR()
		var dup common.DuplicateCertificateError
		require.ErrorAs(t, err, &dup)
	})
}

func TestConwayTransactionBodyMarshalRejectsDuplicateProposalProcedures(t *testing.T) {
	t.Parallel()
	b := conway.ConwayTransactionBody{}
	b.TxProposalProcedures = []conway.ConwayProposalProcedure{{}, {}}
	_, err := b.MarshalCBOR()
	require.ErrorContains(t, err, "duplicate member in set")
}
