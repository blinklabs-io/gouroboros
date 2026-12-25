package dijkstra

import (
	"bytes"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/stretchr/testify/require"
)

func TestDijkstraTransactionBodyMarshalRejectsDuplicateSetMembers(t *testing.T) {
	t.Parallel()
	inputA := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	inputB := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		1,
	)
	inputs := func(dup bool) []shelley.ShelleyTransactionInput {
		if dup {
			return []shelley.ShelleyTransactionInput{inputA, inputA}
		}
		return []shelley.ShelleyTransactionInput{inputA, inputB}
	}
	keyHashes := func(dup bool) []common.Blake2b224 {
		a := common.NewBlake2b224(make([]byte, 28))
		if dup {
			return []common.Blake2b224{a, a}
		}
		return []common.Blake2b224{a, common.NewBlake2b224(append(make([]byte, 27), 1))}
	}
	cases := []struct {
		name   string
		mutate func(b *DijkstraTransactionBody, dup bool)
	}{
		{"inputs", func(b *DijkstraTransactionBody, dup bool) {
			b.TxInputs = conway.NewConwayTransactionInputSet(inputs(dup))
		}},
		{"collateral", func(b *DijkstraTransactionBody, dup bool) {
			b.TxCollateral = cbor.NewSetType(inputs(dup), true)
		}},
		{"reference inputs", func(b *DijkstraTransactionBody, dup bool) {
			b.TxReferenceInputs = cbor.NewSetType(inputs(dup), true)
		}},
		{"guard credentials", func(b *DijkstraTransactionBody, dup bool) {
			a := common.Credential{
				CredType:   common.CredentialTypeAddrKeyHash,
				Credential: common.NewBlake2b224(make([]byte, 28)),
			}
			other := common.Credential{
				CredType:   common.CredentialTypeAddrKeyHash,
				Credential: common.NewBlake2b224(append(make([]byte, 27), 1)),
			}
			creds := []common.Credential{a, other}
			if dup {
				creds = []common.Credential{a, a}
			}
			b.TxGuards = &DijkstraGuards{Credentials: creds}
		}},
		{"guard key hashes", func(b *DijkstraTransactionBody, dup bool) {
			b.TxGuards = &DijkstraGuards{KeyHashes: keyHashes(dup)}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			valid := DijkstraTransactionBody{}
			valid.TxInputs = conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{inputA},
			)
			tc.mutate(&valid, false)
			encoded, err := valid.MarshalCBOR()
			require.NoError(t, err)
			var decoded DijkstraTransactionBody
			_, err = cbor.Decode(encoded, &decoded)
			require.NoError(t, err)

			bad := DijkstraTransactionBody{}
			bad.TxInputs = conway.NewConwayTransactionInputSet(
				[]shelley.ShelleyTransactionInput{inputA},
			)
			tc.mutate(&bad, true)
			_, err = bad.MarshalCBOR()
			require.ErrorContains(t, err, "duplicate member in set")
		})
	}
}

func TestDijkstraTransactionBodyMarshalRejectsDuplicateProposalsSubTransactionsCertificates(t *testing.T) {
	t.Parallel()
	t.Run("proposal procedures", func(t *testing.T) {
		t.Parallel()
		b := DijkstraTransactionBody{}
		b.TxProposalProcedures = []DijkstraProposalProcedure{{}, {}}
		_, err := b.MarshalCBOR()
		require.ErrorContains(t, err, "duplicate member in set")
	})
	t.Run("sub transactions", func(t *testing.T) {
		t.Parallel()
		sub := DijkstraSubTransaction{}
		b := DijkstraTransactionBody{}
		b.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{sub, sub},
			true,
		)
		_, err := b.MarshalCBOR()
		require.ErrorContains(t, err, "duplicate member in set")
	})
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
		b := DijkstraTransactionBody{}
		b.TxCertificates = []common.CertificateWrapper{cert(), cert()}
		_, err := b.MarshalCBOR()
		var dup common.DuplicateCertificateError
		require.ErrorAs(t, err, &dup)
	})
}

func TestDijkstraSubTransactionBodyMarshalRejectsDuplicateSetMembers(t *testing.T) {
	t.Parallel()
	input := shelley.MustNewShelleyTransactionInput(
		"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
		0,
	)
	dup := []shelley.ShelleyTransactionInput{input, input}
	t.Run("inputs", func(t *testing.T) {
		t.Parallel()
		b := DijkstraSubTransactionBody{}
		b.TxInputs = conway.NewConwayTransactionInputSet(dup)
		_, err := b.MarshalCBOR()
		require.ErrorContains(t, err, "duplicate member in set")
	})
	t.Run("reference inputs", func(t *testing.T) {
		t.Parallel()
		b := DijkstraSubTransactionBody{}
		b.TxReferenceInputs = cbor.NewSetType(dup, true)
		_, err := b.MarshalCBOR()
		require.ErrorContains(t, err, "duplicate member in set")
	})
	t.Run("proposal procedures", func(t *testing.T) {
		t.Parallel()
		b := DijkstraSubTransactionBody{}
		b.TxProposalProcedures = []DijkstraProposalProcedure{{}, {}}
		_, err := b.MarshalCBOR()
		require.ErrorContains(t, err, "duplicate member in set")
	})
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
		b := DijkstraSubTransactionBody{}
		b.TxCertificates = []common.CertificateWrapper{cert(), cert()}
		_, err := b.MarshalCBOR()
		var dupErr common.DuplicateCertificateError
		require.ErrorAs(t, err, &dupErr)
	})
	t.Run("valid body round trips", func(t *testing.T) {
		t.Parallel()
		other := shelley.MustNewShelleyTransactionInput(
			"d228b482a1aae768e4a796380f49e021d9c21f70d3c12cb186b188dedfc0ee22",
			1,
		)
		b := DijkstraSubTransactionBody{}
		b.TxInputs = conway.NewConwayTransactionInputSet(
			[]shelley.ShelleyTransactionInput{input, other},
		)
		b.TxReferenceInputs = cbor.NewSetType(
			[]shelley.ShelleyTransactionInput{input, other},
			true,
		)
		encoded, err := b.MarshalCBOR()
		require.NoError(t, err)
		var decoded DijkstraSubTransactionBody
		require.NoError(t, decoded.UnmarshalCBOR(encoded))
	})
}

func TestDijkstraTransactionBodyMarshalRejectsDuplicateSubTransactionBodyIDs(
	t *testing.T,
) {
	t.Parallel()
	witnessesFor := func(signature []byte) map[uint]any {
		return map[uint]any{
			0: cbor.NewSetType([]common.VkeyWitness{{
				Vkey: make([]byte, 32), Signature: signature,
			}}, true),
		}
	}
	subBody := map[uint]any{
		0: cbor.NewSetType([]shelley.ShelleyTransactionInput{}, true),
		1: []any{},
		3: uint64(10),
	}
	decodeSub := func(witnesses map[uint]any) DijkstraSubTransaction {
		raw, err := cbor.Encode([]any{subBody, witnesses, nil})
		require.NoError(t, err)
		var sub DijkstraSubTransaction
		require.NoError(t, sub.UnmarshalCBOR(raw))
		return sub
	}
	first := decodeSub(witnessesFor(make([]byte, 64)))
	// Same body, different witnesses: not equal as set members, but the same
	// sub-transaction body ID.
	second := decodeSub(witnessesFor(bytes.Repeat([]byte{1}, 64)))
	require.Equal(t, first.Body.Id(), second.Body.Id())

	for _, tagged := range []bool{false, true} {
		name := "untagged"
		if tagged {
			name = "tagged"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := DijkstraTransactionBody{}
			b.TxSubTransactions = cbor.NewSetType(
				[]DijkstraSubTransaction{first, second},
				tagged,
			)
			_, err := b.MarshalCBOR()
			require.ErrorContains(
				t,
				err,
				"duplicate Dijkstra sub-transaction body",
			)
		})
	}
	t.Run("distinct bodies round trip", func(t *testing.T) {
		t.Parallel()
		otherBody := map[uint]any{
			0: cbor.NewSetType([]shelley.ShelleyTransactionInput{}, true),
			1: []any{},
			3: uint64(11),
		}
		raw, err := cbor.Encode(
			[]any{otherBody, witnessesFor(make([]byte, 64)), nil},
		)
		require.NoError(t, err)
		var other DijkstraSubTransaction
		require.NoError(t, other.UnmarshalCBOR(raw))
		require.NotEqual(t, first.Body.Id(), other.Body.Id())
		b := DijkstraTransactionBody{}
		b.TxSubTransactions = cbor.NewSetType(
			[]DijkstraSubTransaction{first, other},
			true,
		)
		encoded, err := b.MarshalCBOR()
		require.NoError(t, err)
		var decoded DijkstraTransactionBody
		require.NoError(t, decoded.UnmarshalCBOR(encoded))
	})
}

func TestDijkstraBodiesMarshalRejectDuplicateWithdrawalAccounts(t *testing.T) {
	t.Parallel()
	newAccount := func(t *testing.T, last byte) *common.Address {
		t.Helper()
		raw := make([]byte, 29)
		raw[0] = 0xe0
		raw[28] = last
		addr, err := common.NewAddressFromBytes(raw)
		require.NoError(t, err)
		return &addr
	}
	t.Run("transaction body", func(t *testing.T) {
		t.Parallel()
		valid := DijkstraTransactionBody{
			TxWithdrawals: map[*common.Address]uint64{
				newAccount(t, 1): 1,
				newAccount(t, 2): 2,
			},
		}
		encoded, err := valid.MarshalCBOR()
		require.NoError(t, err)
		var decoded DijkstraTransactionBody
		require.NoError(t, decoded.UnmarshalCBOR(encoded))

		dup := DijkstraTransactionBody{
			TxWithdrawals: map[*common.Address]uint64{
				newAccount(t, 1): 1,
				newAccount(t, 1): 2,
			},
		}
		_, err = dup.MarshalCBOR()
		require.ErrorContains(t, err, "duplicate withdrawal reward account")
	})
	t.Run("sub transaction body", func(t *testing.T) {
		t.Parallel()
		valid := DijkstraSubTransactionBody{
			TxWithdrawals: map[*common.Address]uint64{
				newAccount(t, 1): 1,
				newAccount(t, 2): 2,
			},
		}
		encoded, err := valid.MarshalCBOR()
		require.NoError(t, err)
		var decoded DijkstraSubTransactionBody
		require.NoError(t, decoded.UnmarshalCBOR(encoded))

		dup := DijkstraSubTransactionBody{
			TxWithdrawals: map[*common.Address]uint64{
				newAccount(t, 1): 1,
				newAccount(t, 1): 2,
			},
		}
		_, err = dup.MarshalCBOR()
		require.ErrorContains(t, err, "duplicate withdrawal reward account")
	})
}

func TestDijkstraBodiesMarshalValueFormAndTypedNilCertificates(t *testing.T) {
	t.Parallel()
	valueCert := func(last byte) common.CertificateWrapper {
		return common.CertificateWrapper{
			Type: uint(common.CertificateTypeRegistration),
			Certificate: common.RegistrationCertificate{
				CertType: uint(common.CertificateTypeRegistration),
				StakeCredential: common.Credential{
					CredType: common.CredentialTypeAddrKeyHash,
					Credential: common.NewBlake2b224(
						append(make([]byte, 27), last),
					),
				},
				Amount: 2_000_000,
			},
		}
	}
	typedNil := common.CertificateWrapper{
		Type:        uint(common.CertificateTypeRegistration),
		Certificate: (*common.RegistrationCertificate)(nil),
	}
	certs := []common.CertificateWrapper{valueCert(1), valueCert(2)}
	t.Run("transaction body", func(t *testing.T) {
		t.Parallel()
		b := DijkstraTransactionBody{TxCertificates: certs}
		_, err := b.MarshalCBOR()
		require.NoError(t, err)
		bad := DijkstraTransactionBody{
			TxCertificates: []common.CertificateWrapper{valueCert(1), typedNil},
		}
		_, err = bad.MarshalCBOR()
		require.Error(t, err)
	})
	t.Run("sub transaction body", func(t *testing.T) {
		t.Parallel()
		b := DijkstraSubTransactionBody{TxCertificates: certs}
		_, err := b.MarshalCBOR()
		require.NoError(t, err)
		bad := DijkstraSubTransactionBody{
			TxCertificates: []common.CertificateWrapper{valueCert(1), typedNil},
		}
		_, err = bad.MarshalCBOR()
		require.Error(t, err)
	})
}
