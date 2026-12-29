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

// Tests for the Shelley POOL rule (poolTransition in
// eras/shelley/impl/src/Cardano/Ledger/Shelley/Rules/Pool.hs). They live in
// package ledger_test rather than shelley_test because the rule's predicates
// are gated on protocol version and have to be exercised with the real
// protocol parameters of the eras that carry those versions.

package ledger_test

import (
	"bytes"
	"errors"
	"strings"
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
	mockledger "github.com/blinklabs-io/ouroboros-mock/ledger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// epochLedgerState adds the EpochState capability to a ledger state.
type epochLedgerState struct {
	common.LedgerState
	epoch uint64
	err   error
}

func (s epochLedgerState) EpochForSlot(uint64) (uint64, error) {
	return s.epoch, s.err
}

var _ common.EpochState = epochLedgerState{}

// bareLedgerState exposes only the LedgerState methods, so a state that
// implements more, such as the mock's EpochState, is seen as lacking it.
type bareLedgerState struct {
	common.LedgerState
}

type futurePoolLedgerState struct {
	common.LedgerState
	lookup func(common.Blake2b256) (bool, common.PoolKeyHash, error)
}

func (s futurePoolLedgerState) IsFutureVrfKeyInUse(
	hash common.Blake2b256,
) (bool, common.PoolKeyHash, error) {
	if s.lookup == nil {
		return false, common.PoolKeyHash{}, nil
	}
	return s.lookup(hash)
}

func withFuturePoolState(ls common.LedgerState) common.LedgerState {
	return futurePoolLedgerState{LedgerState: ls}
}

func poolKeyHash(b byte) common.PoolKeyHash {
	return common.NewBlake2b224(bytes.Repeat([]byte{b}, common.Blake2b224Size))
}

func vrfKeyHash(b byte) common.VrfKeyHash {
	return common.NewBlake2b256(bytes.Repeat([]byte{b}, common.Blake2b256Size))
}

// maryPparams returns Mary protocol parameters (major version 4) with the given
// minPoolCost.
func maryPparams(minPoolCost uint64) *mary.MaryProtocolParameters {
	pparams := mockledger.NewMockMaryProtocolParams()
	pparams.ProtocolMajor = 4
	pparams.MinPoolCost = minPoolCost
	return &pparams
}

// alonzoPparams returns Alonzo protocol parameters (major version 5, the first
// version at which the reward account network id is validated).
func alonzoPparams(minPoolCost uint64) *alonzo.AlonzoProtocolParameters {
	pparams := mockledger.NewMockAlonzoProtocolParams()
	pparams.ProtocolMajor = 5
	pparams.MinPoolCost = minPoolCost
	return &pparams
}

// conwayPparams returns Conway protocol parameters with the given major version
// and minPoolCost.
func conwayPparams(
	major uint,
	minPoolCost uint64,
) *conway.ConwayProtocolParameters {
	pparams := mockledger.NewMockConwayProtocolParams()
	pparams.ProtocolVersion.Major = major
	pparams.MinPoolCost = minPoolCost
	return &pparams
}

// decodePoolRegCertWire builds a pool registration certificate by encoding the
// wire form and decoding it, so that the reward account keeps its address
// header byte. rewardAccountNetworkId is the low nibble of that header, and
// metadata is the pool_metadata entry or nil.
func decodePoolRegCertWire(
	t *testing.T,
	operator common.PoolKeyHash,
	vrf common.VrfKeyHash,
	cost uint64,
	rewardAccountNetworkId byte,
	metadata any,
) *common.PoolRegistrationCertificate {
	t.Helper()
	rewardAccount := make([]byte, common.Blake2b224Size+1)
	// 0xe0 is the reward-address header for a key-hash stake credential.
	rewardAccount[0] = 0xe0 | (rewardAccountNetworkId & 0x0F)
	for i := 1; i < len(rewardAccount); i++ {
		rewardAccount[i] = 0x07
	}
	wire, err := cbor.Encode([]any{
		uint(common.CertificateTypePoolRegistration),
		operator,
		vrf,
		uint64(1_000_000),
		cost,
		common.NewGenesisRat(0, 1),
		rewardAccount,
		[]common.AddrKeyHash{poolKeyHash(0x09)},
		[]common.PoolRelay{},
		metadata,
	})
	require.NoError(t, err)
	cert := &common.PoolRegistrationCertificate{}
	require.NoError(t, cert.UnmarshalCBOR(wire))
	require.Equal(t, operator, cert.Operator)
	require.Equal(t, cost, cert.Cost)
	netId, known := cert.RewardAccountNetworkId()
	require.True(t, known)
	require.Equal(t, uint(rewardAccountNetworkId&0x0F), netId)
	return cert
}

// poolRegCertWire builds a pool registration certificate with no
// pool_metadata entry.
func poolRegCertWire(
	t *testing.T,
	operator common.PoolKeyHash,
	vrf common.VrfKeyHash,
	cost uint64,
	rewardAccountNetworkId byte,
) *common.PoolRegistrationCertificate {
	t.Helper()
	return decodePoolRegCertWire(
		t,
		operator,
		vrf,
		cost,
		rewardAccountNetworkId,
		nil,
	)
}

func poolRetirementCert(
	poolKeyHash common.PoolKeyHash,
	epoch uint64,
) *common.PoolRetirementCertificate {
	return &common.PoolRetirementCertificate{
		CertType:    uint(common.CertificateTypePoolRetirement),
		PoolKeyHash: poolKeyHash,
		Epoch:       epoch,
	}
}

func poolCertTx(certs ...common.Certificate) *shelley.ShelleyTransaction {
	wrapped := make([]common.CertificateWrapper, 0, len(certs))
	for _, cert := range certs {
		wrapped = append(
			wrapped,
			common.CertificateWrapper{
				Type:        cert.Type(),
				Certificate: cert,
			},
		)
	}
	return &shelley.ShelleyTransaction{
		Body: shelley.ShelleyTransactionBody{
			TxCertificates: wrapped,
		},
	}
}

// TestUtxoValidatePoolCertificatesCostTooLow covers StakePoolCostTooLowPOOL.
func TestUtxoValidatePoolCertificatesCostTooLow(t *testing.T) {
	ls := mockledger.NewLedgerStateBuilder().
		WithNetworkId(common.AddressNetworkMainnet).
		Build()
	pparams := maryPparams(340_000_000)

	t.Run("cost below minimum is rejected", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			poolKeyHash(0x01),
			vrfKeyHash(0x02),
			339_999_999,
			common.AddressNetworkMainnet,
		)
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			pparams,
		)
		var target shelley.StakePoolCostTooLowError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, poolKeyHash(0x01), target.PoolKeyHash)
		assert.Equal(t, uint64(339_999_999), target.Supplied)
		assert.Equal(t, uint64(340_000_000), target.Min)
	})

	accepted := map[string]uint64{
		"cost equal to minimum": 340_000_000,
		"cost above minimum":    500_000_000,
	}
	for name, cost := range accepted {
		t.Run(name+" is accepted", func(t *testing.T) {
			cert := poolRegCertWire(
				t,
				poolKeyHash(0x01),
				vrfKeyHash(0x02),
				cost,
				common.AddressNetworkMainnet,
			)
			require.NoError(t, shelley.UtxoValidatePoolCertificates(
				poolCertTx(cert),
				0,
				ls,
				pparams,
			))
		})
	}

	t.Run("zero minimum accepts a zero cost", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			poolKeyHash(0x01),
			vrfKeyHash(0x02),
			0,
			common.AddressNetworkMainnet,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			maryPparams(0),
		))
	})

	// StakePoolCostTooLowPOOL is unconditional in the reference, so it has to
	// bind in Shelley and Allegra too. Those eras share
	// ShelleyProtocolParameters, whose minPoolCost is PParamUpdate key 16 in
	// eras/shelley/impl/src/Cardano/Ledger/Shelley/PParams.hs.
	t.Run("shelley enforces its minimum", func(t *testing.T) {
		shelleyPparams := mockledger.NewMockShelleyProtocolParams()
		shelleyPparams.MinPoolCost = 340_000_000
		cert := poolRegCertWire(
			t,
			poolKeyHash(0x01),
			vrfKeyHash(0x02),
			339_999_999,
			common.AddressNetworkMainnet,
		)
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			&shelleyPparams,
		)
		var target shelley.StakePoolCostTooLowError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, uint64(339_999_999), target.Supplied)
		assert.Equal(t, uint64(340_000_000), target.Min)
	})

	t.Run("shelley accepts its minimum", func(t *testing.T) {
		shelleyPparams := mockledger.NewMockShelleyProtocolParams()
		shelleyPparams.MinPoolCost = 340_000_000
		cert := poolRegCertWire(
			t,
			poolKeyHash(0x01),
			vrfKeyHash(0x02),
			340_000_000,
			common.AddressNetworkMainnet,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			&shelleyPparams,
		))
	})
}

// TestUtxoValidatePoolCertificatesWrongNetwork covers WrongNetworkPOOL and its
// hardforkAlonzoValidatePoolAccountAddressNetID gate.
func TestUtxoValidatePoolCertificatesWrongNetwork(t *testing.T) {
	ls := mockledger.NewLedgerStateBuilder().
		WithNetworkId(common.AddressNetworkMainnet).
		Build()
	mismatched := func(t *testing.T) *common.PoolRegistrationCertificate {
		return poolRegCertWire(
			t,
			poolKeyHash(0x01),
			vrfKeyHash(0x02),
			340_000_000,
			common.AddressNetworkTestnet,
		)
	}

	t.Run("rejected at major version 5", func(t *testing.T) {
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(mismatched(t)),
			0,
			ls,
			alonzoPparams(340_000_000),
		)
		var target shelley.WrongNetworkPoolError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, poolKeyHash(0x01), target.PoolKeyHash)
		assert.Equal(t, uint(common.AddressNetworkTestnet), target.Supplied)
		assert.Equal(t, uint(common.AddressNetworkMainnet), target.Expected)
	})

	t.Run("not checked at major version 4", func(t *testing.T) {
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(mismatched(t)),
			0,
			ls,
			maryPparams(340_000_000),
		))
	})

	t.Run("matching network is accepted", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			poolKeyHash(0x01),
			vrfKeyHash(0x02),
			340_000_000,
			common.AddressNetworkMainnet,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			conwayPparams(common.ProtocolVersionConway, 340_000_000),
		))
	})

	t.Run("no header byte skips the check", func(t *testing.T) {
		// A certificate that was not decoded from a wire reward account
		// carries no network id, so the check has nothing to compare.
		cert := &common.PoolRegistrationCertificate{
			CertType:      uint(common.CertificateTypePoolRegistration),
			Operator:      poolKeyHash(0x01),
			VrfKeyHash:    vrfKeyHash(0x02),
			Cost:          340_000_000,
			Margin:        common.NewGenesisRat(0, 1),
			RewardAccount: poolKeyHash(0x07),
		}
		_, known := cert.RewardAccountNetworkId()
		require.False(t, known)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			conwayPparams(common.ProtocolVersionConway, 340_000_000),
		))
	})
}

// TestUtxoValidatePoolCertificatesVrfKeyHash covers
// VRFKeyHashAlreadyRegistered and its hardforkConwayDisallowDuplicatedVRFKeys
// gate.
func TestUtxoValidatePoolCertificatesVrfKeyHash(t *testing.T) {
	registeringPool := poolKeyHash(0x01)
	otherPool := poolKeyHash(0x02)
	sharedVrf := vrfKeyHash(0x03)
	pparams := conwayPparams(common.ProtocolVersionVanRossem, 0)

	inUseBy := func(owner common.PoolKeyHash) common.LedgerState {
		current := &common.PoolRegistrationCertificate{
			CertType:   uint(common.CertificateTypePoolRegistration),
			Operator:   owner,
			VrfKeyHash: sharedVrf,
			Margin:     common.NewGenesisRat(0, 1),
		}
		return withFuturePoolState(mockledger.NewLedgerStateBuilder().
			WithNetworkId(common.AddressNetworkMainnet).
			WithPools([]*common.PoolRegistrationCertificate{current}).
			WithVrfKeyInUseFunc(
				func(
					hash common.Blake2b256,
				) (bool, common.PoolKeyHash, error) {
					if hash == sharedVrf {
						return true, owner, nil
					}
					return false, common.PoolKeyHash{}, nil
				},
			).
			Build())
	}

	t.Run("another pool's VRF key hash is rejected", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			inUseBy(otherPool),
			pparams,
		)
		var target shelley.VrfKeyHashAlreadyRegisteredError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, registeringPool, target.PoolKeyHash)
		assert.Equal(t, sharedVrf, target.VrfKeyHash)
		assert.Equal(t, otherPool, target.RegisteredBy)
	})

	t.Run("not checked at major version 10", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			inUseBy(otherPool),
			conwayPparams(common.ProtocolVersionPlomin, 0),
		))
	})

	t.Run("re-registering with its own VRF key hash", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			inUseBy(registeringPool),
			pparams,
		))
	})

	t.Run("unused VRF key hash is accepted", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			registeringPool,
			vrfKeyHash(0x04),
			0,
			common.AddressNetworkMainnet,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			inUseBy(otherPool),
			pparams,
		))
	})

	t.Run("two pools claiming one VRF key hash in one tx", func(t *testing.T) {
		first := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		second := poolRegCertWire(
			t,
			otherPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		ls := withFuturePoolState(mockledger.NewLedgerStateBuilder().
			WithNetworkId(common.AddressNetworkMainnet).
			Build())
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(first, second),
			0,
			ls,
			pparams,
		)
		var target shelley.VrfKeyHashAlreadyRegisteredError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, otherPool, target.PoolKeyHash)
		assert.Equal(t, registeringPool, target.RegisteredBy)
	})

	t.Run("one pool re-registering twice in one tx", func(t *testing.T) {
		first := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		second := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		ls := withFuturePoolState(mockledger.NewLedgerStateBuilder().
			WithNetworkId(common.AddressNetworkMainnet).
			Build())
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(first, second),
			0,
			ls,
			pparams,
		))
	})

	t.Run(
		"existing pool cannot re-register twice with one pending VRF key",
		func(t *testing.T) {
			currentVrf := vrfKeyHash(0x04)
			current := &common.PoolRegistrationCertificate{
				CertType:   uint(common.CertificateTypePoolRegistration),
				Operator:   registeringPool,
				VrfKeyHash: currentVrf,
				Margin:     common.NewGenesisRat(0, 1),
			}
			pending := poolRegCertWire(
				t,
				registeringPool,
				sharedVrf,
				0,
				common.AddressNetworkMainnet,
			)
			ls := withFuturePoolState(mockledger.NewLedgerStateBuilder().
				WithNetworkId(common.AddressNetworkMainnet).
				WithPools([]*common.PoolRegistrationCertificate{current}).
				WithVrfKeyInUseFunc(func(
					hash common.Blake2b256,
				) (bool, common.PoolKeyHash, error) {
					return hash == currentVrf, registeringPool, nil
				}).
				Build())
			err := shelley.UtxoValidatePoolCertificates(
				poolCertTx(pending, pending), 0, ls, pparams,
			)
			var target shelley.VrfKeyHashAlreadyRegisteredError
			require.ErrorAs(t, err, &target)
			assert.Equal(t, registeringPool, target.PoolKeyHash)
			assert.Equal(t, sharedVrf, target.VrfKeyHash)
			assert.Equal(t, registeringPool, target.RegisteredBy)
		},
	)

	t.Run("VRF lookup error propagates", func(t *testing.T) {
		wantErr := errors.New("vrf lookup failed")
		ls := withFuturePoolState(mockledger.NewLedgerStateBuilder().
			WithNetworkId(common.AddressNetworkMainnet).
			WithVrfKeyInUseFunc(
				func(
					common.Blake2b256,
				) (bool, common.PoolKeyHash, error) {
					return false, common.PoolKeyHash{}, wantErr
				},
			).
			Build())
		cert := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			pparams,
		)
		require.ErrorIs(t, err, wantErr)
	})

	t.Run("missing future pool state fails closed", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			registeringPool,
			vrfKeyHash(0x04),
			0,
			common.AddressNetworkMainnet,
		)
		ls := mockledger.NewLedgerStateBuilder().
			WithNetworkId(common.AddressNetworkMainnet).
			Build()
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert), 0, ls, pparams,
		)
		var target common.FuturePoolParametersStateUnavailableError
		require.ErrorAs(t, err, &target)
	})

	t.Run("future VRF key reservation is rejected", func(t *testing.T) {
		cert := poolRegCertWire(
			t,
			registeringPool,
			sharedVrf,
			0,
			common.AddressNetworkMainnet,
		)
		ls := futurePoolLedgerState{
			LedgerState: mockledger.NewLedgerStateBuilder().
				WithNetworkId(common.AddressNetworkMainnet).
				Build(),
			lookup: func(common.Blake2b256) (bool, common.PoolKeyHash, error) {
				return true, otherPool, nil
			},
		}
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert), 0, ls, pparams,
		)
		var target shelley.VrfKeyHashAlreadyRegisteredError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, otherPool, target.RegisteredBy)
	})

	t.Run(
		"own future VRF key differs from current and is rejected",
		func(t *testing.T) {
			currentVrf := vrfKeyHash(0x04)
			current := &common.PoolRegistrationCertificate{
				Operator:   registeringPool,
				VrfKeyHash: currentVrf,
			}
			cert := poolRegCertWire(
				t,
				registeringPool,
				sharedVrf,
				0,
				common.AddressNetworkMainnet,
			)
			ls := futurePoolLedgerState{
				LedgerState: mockledger.NewLedgerStateBuilder().
					WithNetworkId(common.AddressNetworkMainnet).
					WithPoolCurrentState(func(
						operator common.PoolKeyHash,
					) (*common.PoolRegistrationCertificate, *uint64, error) {
						if operator == registeringPool {
							return current, nil, nil
						}
						return nil, nil, nil
					}).
					Build(),
				lookup: func(common.Blake2b256) (bool, common.PoolKeyHash, error) {
					return true, registeringPool, nil
				},
			}
			err := shelley.UtxoValidatePoolCertificates(
				poolCertTx(cert), 0, ls, pparams,
			)
			var target shelley.VrfKeyHashAlreadyRegisteredError
			require.ErrorAs(t, err, &target)
			assert.Equal(t, registeringPool, target.RegisteredBy)
		},
	)

	currentVrf := vrfKeyHash(0x04)
	replacementVrf := vrfKeyHash(0x05)
	inheritedFutureState := func() common.LedgerState {
		current := &common.PoolRegistrationCertificate{
			Operator:   registeringPool,
			VrfKeyHash: currentVrf,
		}
		return futurePoolLedgerState{
			LedgerState: mockledger.NewLedgerStateBuilder().
				WithNetworkId(common.AddressNetworkMainnet).
				WithPoolCurrentState(func(
					operator common.PoolKeyHash,
				) (*common.PoolRegistrationCertificate, *uint64, error) {
					if operator == registeringPool {
						return current, nil, nil
					}
					return nil, nil, nil
				}).
				WithVrfKeyInUseFunc(func(
					key common.Blake2b256,
				) (bool, common.PoolKeyHash, error) {
					if key == currentVrf {
						return true, registeringPool, nil
					}
					return false, common.PoolKeyHash{}, nil
				}).
				Build(),
			lookup: func(
				key common.Blake2b256,
			) (bool, common.PoolKeyHash, error) {
				if key == sharedVrf {
					return true, registeringPool, nil
				}
				return false, common.PoolKeyHash{}, nil
			},
		}
	}
	unreservedFutureState := func() common.LedgerState {
		state := inheritedFutureState().(futurePoolLedgerState)
		state.lookup = func(
			common.Blake2b256,
		) (bool, common.PoolKeyHash, error) {
			return false, common.PoolKeyHash{}, nil
		}
		return state
	}
	registration := func(pool common.PoolKeyHash, vrf common.VrfKeyHash) common.Certificate {
		return poolRegCertWire(
			t,
			pool,
			vrf,
			0,
			common.AddressNetworkMainnet,
		)
	}

	t.Run(
		"later re-registration releases prior transaction key",
		func(t *testing.T) {
			reserve := registration(registeringPool, sharedVrf)
			replace := registration(registeringPool, replacementVrf)
			claimReleased := registration(otherPool, sharedVrf)
			require.NoError(t, shelley.UtxoValidatePoolCertificates(
				poolCertTx(reserve, replace, claimReleased),
				0,
				unreservedFutureState(),
				pparams,
			))
		},
	)

	t.Run("new pool retains active key", func(t *testing.T) {
		activate := registration(registeringPool, currentVrf)
		repeat := registration(registeringPool, currentVrf)
		update := registration(registeringPool, replacementVrf)
		claimActive := registration(otherPool, currentVrf)
		state := withFuturePoolState(mockledger.NewLedgerStateBuilder().
			WithNetworkId(common.AddressNetworkMainnet).
			Build())
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(activate, repeat, update, claimActive),
			0,
			state,
			pparams,
		)
		var target shelley.VrfKeyHashAlreadyRegisteredError
		require.ErrorAs(t, err, &target)
		require.Equal(t, registeringPool, target.RegisteredBy)
	})

	t.Run(
		"re-registration can restore inherited future key in one tx",
		func(t *testing.T) {
			replace := registration(registeringPool, replacementVrf)
			restore := registration(registeringPool, sharedVrf)
			require.NoError(t, shelley.UtxoValidatePoolCertificates(
				poolCertTx(replace, restore),
				0,
				inheritedFutureState(),
				pparams,
			))
		},
	)
}

// registeredPoolLedgerState returns a ledger state in which pool 0x01 is
// registered.
func registeredPoolLedgerState() (
	common.PoolKeyHash,
	*mockledger.MockLedgerState,
) {
	registered := poolKeyHash(0x01)
	cert := common.PoolRegistrationCertificate{
		CertType: uint(common.CertificateTypePoolRegistration),
		Operator: registered,
		Margin:   common.NewGenesisRat(0, 1),
	}
	ls := mockledger.NewLedgerStateBuilder().
		WithNetworkId(common.AddressNetworkMainnet).
		WithPools([]*common.PoolRegistrationCertificate{&cert}).
		Build()
	return registered, ls
}

// TestUtxoValidatePoolCertificatesRetirementRegistered covers
// StakePoolNotRegisteredOnKeyPOOL.
func TestUtxoValidatePoolCertificatesRetirementRegistered(t *testing.T) {
	registered, base := registeredPoolLedgerState()
	ls := epochLedgerState{LedgerState: base, epoch: 0}
	unregistered := poolKeyHash(0x02)
	pparams := conwayPparams(common.ProtocolVersionConway, 0)

	t.Run("retiring an unregistered pool is rejected", func(t *testing.T) {
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(poolRetirementCert(unregistered, 5)),
			0,
			ls,
			pparams,
		)
		var target shelley.StakePoolNotRegisteredOnKeyError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, unregistered, target.PoolKeyHash)
	})

	t.Run("retiring a registered pool is accepted", func(t *testing.T) {
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(poolRetirementCert(registered, 5)),
			0,
			ls,
			pparams,
		))
	})

	t.Run("registered earlier in the same tx", func(t *testing.T) {
		reg := poolRegCertWire(
			t,
			unregistered,
			vrfKeyHash(0x03),
			0,
			common.AddressNetworkMainnet,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(reg, poolRetirementCert(unregistered, 5)),
			0,
			ls,
			pparams,
		))
	})

	t.Run("retirement does not unregister within the tx", func(t *testing.T) {
		// poolTransition's RetirePool branch only inserts into psRetiring;
		// the pool stays in psStakePools until POOLREAP.
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(
				poolRetirementCert(registered, 5),
				poolRetirementCert(registered, 6),
			),
			0,
			ls,
			pparams,
		))
	})
}

func TestUtxoValidateDelegationPoolRetirementKeepsPoolRegistered(
	t *testing.T,
) {
	pool := poolKeyHash(0x04)
	stake := common.Credential{
		CredType:   common.CredentialTypeAddrKeyHash,
		Credential: common.Blake2b224Hash([]byte("delegation-stake")),
	}
	ls := mockledger.NewLedgerStateBuilder().
		WithStakeCredentialRegistered(stake.Credential, true).
		Build()
	pparams := maryPparams(0)
	registration := poolRegCertWire(
		t,
		pool,
		vrfKeyHash(0x05),
		0,
		common.AddressNetworkMainnet,
	)
	delegation := &common.StakeDelegationCertificate{
		CertType:        uint(common.CertificateTypeStakeDelegation),
		StakeCredential: &stake,
		PoolKeyHash:     pool,
	}

	// poolTransition retains a retired pool in psStakePools until POOLREAP.
	require.NoError(t, shelley.UtxoValidateDelegation(
		poolCertTx(
			registration,
			poolRetirementCert(pool, 5),
			delegation,
		),
		0,
		ls,
		pparams,
	))
}

// TestUtxoValidatePoolCertificatesRetirementEpoch covers
// StakePoolRetirementWrongEpochPOOL and the EpochState capability.
func TestUtxoValidatePoolCertificatesRetirementEpoch(t *testing.T) {
	registered, base := registeredPoolLedgerState()
	pparams := conwayPparams(common.ProtocolVersionConway, 0)
	// The Conway mock protocol parameters use the mainnet eMax of 18.
	require.Equal(t, uint(18), pparams.MaxEpoch)
	const currentEpoch = uint64(100)
	const limitEpoch = currentEpoch + 18
	withEpoch := epochLedgerState{LedgerState: base, epoch: currentEpoch}
	withoutEpoch := bareLedgerState{LedgerState: base}

	accepted := map[string]uint64{
		"first allowed epoch": currentEpoch + 1,
		"mid range":           currentEpoch + 9,
		"last allowed epoch":  limitEpoch,
	}
	for name, epoch := range accepted {
		t.Run(name+" is accepted", func(t *testing.T) {
			require.NoError(t, shelley.UtxoValidatePoolCertificates(
				poolCertTx(poolRetirementCert(registered, epoch)),
				0,
				withEpoch,
				pparams,
			))
		})
	}

	rejected := map[string]uint64{
		"current epoch":      currentEpoch,
		"past epoch":         currentEpoch - 1,
		"epoch zero":         0,
		"one beyond eMax":    limitEpoch + 1,
		"far beyond eMax":    currentEpoch + 1_000,
		"maximum uint epoch": ^uint64(0),
	}
	for name, epoch := range rejected {
		t.Run(name+" is rejected", func(t *testing.T) {
			err := shelley.UtxoValidatePoolCertificates(
				poolCertTx(poolRetirementCert(registered, epoch)),
				0,
				withEpoch,
				pparams,
			)
			var target shelley.StakePoolRetirementWrongEpochError
			require.ErrorAs(t, err, &target)
			assert.Equal(t, registered, target.PoolKeyHash)
			assert.Equal(t, epoch, target.Supplied)
			assert.Equal(t, currentEpoch, target.CurrentEpoch)
			assert.Equal(t, uint64(limitEpoch), target.LimitEpoch)
		})
	}

	t.Run("no EpochState fails closed", func(t *testing.T) {
		_, ok := any(withoutEpoch).(common.EpochState)
		require.False(t, ok)
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(poolRetirementCert(registered, limitEpoch+1)),
			0,
			withoutEpoch,
			pparams,
		)
		var target common.EpochStateUnavailableError
		require.ErrorAs(t, err, &target)
	})

	t.Run("epoch zero is rejected without EpochState", func(t *testing.T) {
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(poolRetirementCert(registered, 0)),
			0,
			withoutEpoch,
			pparams,
		)
		var target shelley.StakePoolRetirementWrongEpochError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, uint64(0), target.Supplied)
	})

	t.Run("EpochState error propagates", func(t *testing.T) {
		wantErr := errors.New("epoch lookup failed")
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(poolRetirementCert(registered, currentEpoch+1)),
			0,
			epochLedgerState{LedgerState: base, err: wantErr},
			pparams,
		)
		require.ErrorIs(t, err, wantErr)
	})

	t.Run("saturating eMax leaves the bound vacuous", func(t *testing.T) {
		// The overflow has to come from the epoch, not from eMax: eMax is
		// a uint, so ^uint(0) does not overflow a uint64 sum on a 32-bit
		// build and the clamp would never be reached there. A near-maximum
		// current epoch plus a small eMax wraps on every word size.
		saturating := conwayPparams(common.ProtocolVersionConway, 0)
		saturating.MaxEpoch = 2
		nearMax := epochLedgerState{
			LedgerState: base,
			epoch:       ^uint64(0) - 1,
		}
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(poolRetirementCert(registered, ^uint64(0))),
			0,
			nearMax,
			saturating,
		))
	})
}

// TestUtxoValidatePoolCertificatesPhase2Invalid confirms a phase-2-invalid
// transaction is left alone. ledgerTransition in
// eras/alonzo/impl/src/Cardano/Ledger/Alonzo/Rules/Ledger.hs runs DELEGS, and
// so DELPL and POOL, only when isPhase2ValidTxL is Phase2Valid, so the
// certificates of an invalid transaction are never applied and the POOL
// predicates never see them.
func TestUtxoValidatePoolCertificatesPhase2Invalid(t *testing.T) {
	ls := mockledger.NewLedgerStateBuilder().
		WithNetworkId(common.AddressNetworkMainnet).
		Build()
	pparams := conwayPparams(common.ProtocolVersionConway, 340_000_000)
	// Violates StakePoolCostTooLowPOOL and, on this mainnet ledger state,
	// WrongNetworkPOOL as well.
	bad := poolRegCertWire(
		t,
		poolKeyHash(0x01),
		vrfKeyHash(0x02),
		1,
		common.AddressNetworkTestnet,
	)
	body := alonzo.AlonzoTransactionBody{
		TxCertificates: []common.CertificateWrapper{
			{Type: bad.Type(), Certificate: bad},
		},
	}

	t.Run("phase-2-invalid is not rejected", func(t *testing.T) {
		tx := &alonzo.AlonzoTransaction{Body: body, TxIsValid: false}
		require.False(t, tx.IsValid())
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			tx,
			0,
			ls,
			pparams,
		))
	})

	// The same certificate in a phase-2-valid transaction must still be
	// rejected, so the subtest above cannot pass for the wrong reason.
	t.Run("phase-2-valid is still rejected", func(t *testing.T) {
		tx := &alonzo.AlonzoTransaction{Body: body, TxIsValid: true}
		require.True(t, tx.IsValid())
		require.Error(t, shelley.UtxoValidatePoolCertificates(
			tx,
			0,
			ls,
			pparams,
		))
	})
}

// TestUtxoValidatePoolCertificatesNoCertificates confirms the rule is inert for
// transactions without pool certificates.
func TestUtxoValidatePoolCertificatesNoCertificates(t *testing.T) {
	ls := mockledger.NewLedgerStateBuilder().Build()
	pparams := conwayPparams(common.ProtocolVersionConway, 0)
	stakeCert := &common.StakeRegistrationCertificate{
		CertType:        uint(common.CertificateTypeStakeRegistration),
		StakeCredential: common.Credential{},
	}

	t.Run("no certificates at all", func(t *testing.T) {
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(),
			0,
			ls,
			pparams,
		))
	})

	t.Run("only non-pool certificates", func(t *testing.T) {
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(stakeCert),
			0,
			ls,
			pparams,
		))
	})

	t.Run("unusable pparams without pool certificates", func(t *testing.T) {
		// A transaction the POOL transition would never see must not be
		// rejected for protocol parameters the rule cannot read.
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(stakeCert),
			0,
			ls,
			nil,
		))
	})
}

// TestUtxoValidatePoolCertificatesWrongPparams confirms the rule rejects a
// protocol parameter set that cannot answer the POOL queries, rather than
// silently skipping every predicate.
func TestUtxoValidatePoolCertificatesWrongPparams(t *testing.T) {
	ls := mockledger.NewLedgerStateBuilder().Build()
	cert := poolRegCertWire(
		t,
		poolKeyHash(0x01),
		vrfKeyHash(0x02),
		0,
		common.AddressNetworkTestnet,
	)
	err := shelley.UtxoValidatePoolCertificates(
		poolCertTx(cert),
		0,
		ls,
		nil,
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pparams are not expected type")
}

// TestPoolMetadataURLBoundThroughPoolRule proves the metadata URL bound is
// enforced for constructed certificates by every production-era POOL entry.
// Wire decoding is covered separately because it reaches the bound through
// PoolMetadata.UnmarshalCBOR.
func TestPoolMetadataURLBoundThroughPoolRule(t *testing.T) {
	const maxURLLength = 128
	eras := []struct {
		name string
		rule common.UtxoValidationRuleFunc
	}{
		{name: "shelley", rule: shelley.UtxoValidatePoolCertificates},
		{name: "allegra", rule: allegra.UtxoValidatePoolCertificates},
		{name: "mary", rule: mary.UtxoValidatePoolCertificates},
		{name: "alonzo", rule: alonzo.UtxoValidatePoolCertificates},
		{name: "babbage", rule: babbage.UtxoValidatePoolCertificates},
		{name: "conway", rule: conway.UtxoValidatePoolCertificates},
		{name: "dijkstra", rule: conway.UtxoValidatePoolCertificates},
	}
	ls := mockledger.NewLedgerStateBuilder().Build()

	for _, era := range eras {
		for _, test := range []struct {
			name          string
			protocolMajor uint
			urlLength     int
			wantErr       bool
		}{
			{
				name:          "pre-Conway maximum",
				protocolMajor: common.ProtocolVersionBabbage,
				urlLength:     64,
			},
			{
				name:          "pre-Conway over maximum",
				protocolMajor: common.ProtocolVersionBabbage,
				urlLength:     65,
				wantErr:       true,
			},
			{
				name:          "Conway maximum",
				protocolMajor: common.ProtocolVersionConway,
				urlLength:     maxURLLength,
			},
			{
				name:          "Conway over maximum",
				protocolMajor: common.ProtocolVersionConway,
				urlLength:     maxURLLength + 1,
				wantErr:       true,
			},
		} {
			t.Run(era.name+"/"+test.name, func(t *testing.T) {
				cert := &common.PoolRegistrationCertificate{
					Operator:   poolKeyHash(0x01),
					VrfKeyHash: vrfKeyHash(0x02),
					PoolMetadata: &common.PoolMetadata{
						Url: strings.Repeat("a", test.urlLength),
					},
				}
				pparams := conwayPparams(test.protocolMajor, 0)
				err := era.rule(poolCertTx(cert), 0, ls, pparams)
				if test.wantErr {
					require.ErrorIs(t, err, common.ErrPoolMetadataURLTooLong)
					return
				}
				require.NoError(t, err)
			})
		}
	}
}

// TestPoolRuleInEveryEraRuleSet proves the Shelley POOL rule is reachable from
// the production rule set of every era that inherits it. Rules/Pool.hs in
// eras/allegra, eras/mary, eras/alonzo, eras/babbage, eras/conway and
// eras/dijkstra all reuse Shelley.poolTransition, so none of them may omit it.
func TestPoolRuleInEveryEraRuleSet(t *testing.T) {
	eras := []struct {
		name        string
		rules       []common.UtxoValidationRuleFunc
		descriptors func() []common.UtxoValidationRuleDescriptor
		want        common.UtxoValidationRuleFunc
	}{
		{
			"shelley",
			shelley.UtxoValidationRules,
			shelley.UtxoValidationRuleDescriptors,
			shelley.UtxoValidatePoolCertificates,
		},
		{
			"allegra",
			allegra.UtxoValidationRules,
			allegra.UtxoValidationRuleDescriptors,
			allegra.UtxoValidatePoolCertificates,
		},
		{
			"mary",
			mary.UtxoValidationRules,
			mary.UtxoValidationRuleDescriptors,
			mary.UtxoValidatePoolCertificates,
		},
		{
			"alonzo",
			alonzo.UtxoValidationRules,
			alonzo.UtxoValidationRuleDescriptors,
			alonzo.UtxoValidatePoolCertificates,
		},
		{
			"babbage",
			babbage.UtxoValidationRules,
			babbage.UtxoValidationRuleDescriptors,
			babbage.UtxoValidatePoolCertificates,
		},
		{
			"conway",
			conway.UtxoValidationRules,
			conway.UtxoValidationRuleDescriptors,
			conway.UtxoValidatePoolCertificates,
		},
		{
			"dijkstra",
			dijkstra.UtxoValidationRules,
			dijkstra.UtxoValidationRuleDescriptors,
			conway.UtxoValidatePoolCertificates,
		},
	}
	ls := mockledger.NewLedgerStateBuilder().
		WithNetworkId(common.AddressNetworkMainnet).
		Build()
	pparams := conwayPparams(common.ProtocolVersionConway, 340_000_000)
	tooCheap := poolRegCertWire(
		t,
		poolKeyHash(0x01),
		vrfKeyHash(0x02),
		339_999_999,
		common.AddressNetworkMainnet,
	)
	for _, era := range eras {
		t.Run(era.name, func(t *testing.T) {
			found := false
			for _, descriptor := range era.descriptors() {
				if descriptor.Id == common.UtxoValidationRulePoolCertificates {
					found = true
					break
				}
			}
			assert.True(
				t,
				found,
				"%s UtxoValidationRules is missing the POOL rule",
				era.name,
			)
			// Membership alone would still pass if the era's wrapper
			// stopped delegating to the Shelley rule, so drive the entry
			// that is actually registered and require it to reject.
			var target shelley.StakePoolCostTooLowError
			require.ErrorAs(
				t,
				era.want(poolCertTx(tooCheap), 0, ls, pparams),
				&target,
				"%s POOL rule entry does not apply the Shelley predicates",
				era.name,
			)
		})
	}
}

// TestPoolRulePparamsWiring proves every era's protocol parameter type answers
// the POOL rule's parameter queries. A type that failed to implement the
// interface would make the rule return "pparams are not expected type" for that
// era's blocks.
//
// The seven cases cover five distinct method sets: Allegra aliases Shelley's
// type, and Dijkstra promotes Conway's methods through embedding.
func TestPoolRulePparamsWiring(t *testing.T) {
	tests := []struct {
		name            string
		pparams         common.ProtocolParameters
		wantMajor       uint
		wantMinPoolCost uint64
		wantMaxEpoch    uint64
	}{
		{
			// AllegraProtocolParameters is a type alias of
			// ShelleyProtocolParameters, so these two cases exercise the
			// same methods and differ only in the major version.
			name: "shelley",
			pparams: &shelley.ShelleyProtocolParameters{
				ProtocolMajor: common.ProtocolVersionShelley,
				MaxEpoch:      18,
				MinPoolCost:   340_000_000,
			},
			wantMajor:       common.ProtocolVersionShelley,
			wantMinPoolCost: 340_000_000,
			wantMaxEpoch:    18,
		},
		{
			name: "allegra",
			pparams: &allegra.AllegraProtocolParameters{
				ProtocolMajor: common.ProtocolVersionAllegra,
				MaxEpoch:      18,
				MinPoolCost:   340_000_000,
			},
			wantMajor:       common.ProtocolVersionAllegra,
			wantMinPoolCost: 340_000_000,
			wantMaxEpoch:    18,
		},
		{
			name: "mary",
			pparams: &mary.MaryProtocolParameters{
				ProtocolMajor: common.ProtocolVersionMary,
				MaxEpoch:      18,
				MinPoolCost:   340_000_000,
			},
			wantMajor:       common.ProtocolVersionMary,
			wantMinPoolCost: 340_000_000,
			wantMaxEpoch:    18,
		},
		{
			name: "alonzo",
			pparams: &alonzo.AlonzoProtocolParameters{
				ProtocolMajor: common.ProtocolVersionAlonzo,
				MaxEpoch:      18,
				MinPoolCost:   340_000_000,
			},
			wantMajor:       common.ProtocolVersionAlonzo,
			wantMinPoolCost: 340_000_000,
			wantMaxEpoch:    18,
		},
		{
			name: "babbage",
			pparams: &babbage.BabbageProtocolParameters{
				ProtocolMajor: common.ProtocolVersionBabbage,
				MaxEpoch:      18,
				MinPoolCost:   340_000_000,
			},
			wantMajor:       common.ProtocolVersionBabbage,
			wantMinPoolCost: 340_000_000,
			wantMaxEpoch:    18,
		},
		{
			name: "conway",
			pparams: &conway.ConwayProtocolParameters{
				ProtocolVersion: common.ProtocolParametersProtocolVersion{
					Major: common.ProtocolVersionPlomin,
				},
				MaxEpoch:    18,
				MinPoolCost: 340_000_000,
			},
			wantMajor:       common.ProtocolVersionPlomin,
			wantMinPoolCost: 340_000_000,
			wantMaxEpoch:    18,
		},
		{
			name: "dijkstra",
			pparams: &dijkstra.DijkstraProtocolParameters{
				ConwayProtocolParameters: conway.ConwayProtocolParameters{
					ProtocolVersion: common.ProtocolParametersProtocolVersion{
						Major: common.ProtocolVersionDijkstra,
					},
					MaxEpoch:    18,
					MinPoolCost: 340_000_000,
				},
			},
			wantMajor:       common.ProtocolVersionDijkstra,
			wantMinPoolCost: 340_000_000,
			wantMaxEpoch:    18,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			poolPparams, ok := test.pparams.(common.PoolRuleProtocolParameters)
			require.True(
				t,
				ok,
				"%s protocol parameters do not implement PoolRuleProtocolParameters",
				test.name,
			)
			assert.Equal(
				t,
				test.wantMajor,
				poolPparams.ProtocolMajorVersion(),
			)
			assert.Equal(
				t,
				test.wantMinPoolCost,
				poolPparams.MinPoolCostValue(),
			)
			assert.Equal(
				t,
				test.wantMaxEpoch,
				poolPparams.PoolRetirementMaxEpoch(),
			)
		})
	}
}

// poolRegCertWireWithMetadata builds a pool registration certificate carrying a
// pool_metadata entry whose hash is hashLen bytes long.
func poolRegCertWireWithMetadata(
	t *testing.T,
	operator common.PoolKeyHash,
	vrf common.VrfKeyHash,
	hashLen int,
) *common.PoolRegistrationCertificate {
	t.Helper()
	cert := decodePoolRegCertWire(
		t,
		operator,
		vrf,
		340_000_000,
		common.AddressNetworkMainnet,
		[]any{
			"https://example.com/pool.json",
			bytes.Repeat([]byte{0x05}, hashLen),
		},
	)
	require.NotNil(t, cert.PoolMetadata)
	require.Len(t, cert.PoolMetadata.Hash, hashLen)
	return cert
}

// TestUtxoValidatePoolCertificatesMetadataHashTooBig covers
// PoolMedataHashTooBig.
// The hash is an unbounded byte string on the wire, so the bound is a rule
// predicate: it applies from major protocol version 5 and rejects only hashes
// longer than 32 bytes.
func TestUtxoValidatePoolCertificatesMetadataHashTooBig(t *testing.T) {
	ls := mockledger.NewLedgerStateBuilder().
		WithNetworkId(common.AddressNetworkMainnet).
		Build()

	t.Run(
		"oversized hash is rejected from major version 5",
		func(t *testing.T) {
			cert := poolRegCertWireWithMetadata(
				t,
				poolKeyHash(0x01),
				vrfKeyHash(0x02),
				common.Blake2b256Size+1,
			)
			err := shelley.UtxoValidatePoolCertificates(
				poolCertTx(cert),
				0,
				ls,
				alonzoPparams(340_000_000),
			)
			var target shelley.PoolMetadataHashTooBigError
			require.ErrorAs(t, err, &target)
			assert.Equal(t, poolKeyHash(0x01), target.PoolKeyHash)
			assert.Equal(t, common.Blake2b256Size+1, target.Supplied)
			assert.Equal(t, common.Blake2b256Size, target.Max)
		},
	)

	t.Run("oversized hash is accepted at major version 4", func(t *testing.T) {
		cert := poolRegCertWireWithMetadata(
			t,
			poolKeyHash(0x01),
			vrfKeyHash(0x02),
			common.Blake2b256Size+1,
		)
		require.NoError(t, shelley.UtxoValidatePoolCertificates(
			poolCertTx(cert),
			0,
			ls,
			maryPparams(340_000_000),
		))
	})

	accepted := map[string]int{
		"two byte hash": 2,
		"32 byte hash":  common.Blake2b256Size,
	}
	for name, hashLen := range accepted {
		t.Run(name+" is accepted", func(t *testing.T) {
			cert := poolRegCertWireWithMetadata(
				t,
				poolKeyHash(0x01),
				vrfKeyHash(0x02),
				hashLen,
			)
			require.NoError(t, shelley.UtxoValidatePoolCertificates(
				poolCertTx(cert),
				0,
				ls,
				alonzoPparams(340_000_000),
			))
		})
	}
}

// epochFutureLedgerState provides both the epoch and the future pool
// parameter capabilities the POOL rule reads.
type epochFutureLedgerState struct {
	common.LedgerState
	epoch uint64
}

func (s epochFutureLedgerState) EpochForSlot(uint64) (uint64, error) {
	return s.epoch, nil
}

func (epochFutureLedgerState) IsFutureVrfKeyInUse(
	common.Blake2b256,
) (bool, common.PoolKeyHash, error) {
	return false, common.PoolKeyHash{}, nil
}

// TestUtxoValidatePoolCertificatesReRegistrationAfterReap covers POOL
// registration of a pool whose retirement POOLREAP has already applied. The
// reference treats it as a new pool, so its first registration is current at
// once and a later registration in the same transaction may repeat that VRF
// key hash.
func TestUtxoValidatePoolCertificatesReRegistrationAfterReap(t *testing.T) {
	t.Parallel()
	pool := poolKeyHash(0x01)
	oldVrf := vrfKeyHash(0x02)
	newVrf := vrfKeyHash(0x03)
	const currentEpoch = uint64(10)
	pparams := conwayPparams(common.ProtocolVersionVanRossem, 0)

	stateWith := func(retirement *uint64) common.LedgerState {
		old := &common.PoolRegistrationCertificate{
			CertType:   uint(common.CertificateTypePoolRegistration),
			Operator:   pool,
			VrfKeyHash: oldVrf,
			Margin:     common.NewGenesisRat(0, 1),
		}
		return epochFutureLedgerState{
			LedgerState: mockledger.NewLedgerStateBuilder().
				WithNetworkId(common.AddressNetworkMainnet).
				WithPoolCurrentState(func(
					operator common.PoolKeyHash,
				) (*common.PoolRegistrationCertificate, *uint64, error) {
					if operator == pool {
						return old, retirement, nil
					}
					return nil, nil, nil
				}).
				WithVrfKeyInUseFunc(func(
					hash common.Blake2b256,
				) (bool, common.PoolKeyHash, error) {
					if hash == oldVrf {
						return true, pool, nil
					}
					return false, common.PoolKeyHash{}, nil
				}).
				Build(),
			epoch: currentEpoch,
		}
	}
	register := func(t *testing.T) *common.PoolRegistrationCertificate {
		return poolRegCertWire(
			t, pool, newVrf, 0, common.AddressNetworkMainnet,
		)
	}
	validate := func(t *testing.T, ls common.LedgerState) error {
		return shelley.UtxoValidatePoolCertificates(
			poolCertTx(register(t), register(t)),
			0,
			ls,
			pparams,
		)
	}

	t.Run("reaped pool registers as new", func(t *testing.T) {
		t.Parallel()
		retired := currentEpoch
		require.NoError(t, validate(t, stateWith(&retired)))
	})

	t.Run("live pool keeps its current VRF key hash", func(t *testing.T) {
		t.Parallel()
		var target shelley.VrfKeyHashAlreadyRegisteredError
		require.ErrorAs(t, validate(t, stateWith(nil)), &target)
		assert.Equal(t, pool, target.RegisteredBy)
	})

	t.Run("pending retirement keeps its current VRF key hash", func(t *testing.T) {
		t.Parallel()
		retiring := currentEpoch + 1
		var target shelley.VrfKeyHashAlreadyRegisteredError
		require.ErrorAs(t, validate(t, stateWith(&retiring)), &target)
	})

	t.Run("parameter change keeps the reaped pool's new VRF key hash", func(t *testing.T) {
		t.Parallel()
		retired := currentEpoch
		other := poolKeyHash(0x04)
		err := shelley.UtxoValidatePoolCertificates(
			poolCertTx(
				register(t),
				poolRegCertWire(
					t, pool, vrfKeyHash(0x05), 0, common.AddressNetworkMainnet,
				),
				poolRegCertWire(
					t, other, newVrf, 0, common.AddressNetworkMainnet,
				),
			),
			0,
			stateWith(&retired),
			pparams,
		)
		var target shelley.VrfKeyHashAlreadyRegisteredError
		require.ErrorAs(t, err, &target)
		assert.Equal(t, other, target.PoolKeyHash)
		assert.Equal(t, pool, target.RegisteredBy)
	})
}
