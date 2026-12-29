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

package ledger

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/byron"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
)

const (
	ApplyTxErrorUtxowFailure = 0

	// LEDGER incomplete withdrawals failure tags.
	ShelleyLedgerIncompleteWithdrawals = 3
	ConwayLedgerUtxowFailure           = 1
	ConwayLedgerIncompleteWithdrawals  = 9

	// Shelley UTXOW failure tags (also used by Allegra and Mary)
	ShelleyUtxowInvalidWitnesses           = 0
	ShelleyUtxowMissingVKeyWitnesses       = 1
	ShelleyUtxowMissingScriptWitnesses     = 2
	ShelleyUtxowScriptWitnessNotValidating = 3
	ShelleyUtxowUtxoFailure                = 4
	ShelleyUtxowMIRInsufficientGenesisSigs = 5
	ShelleyUtxowMissingTxBodyMetadataHash  = 6
	ShelleyUtxowMissingTxMetadata          = 7
	ShelleyUtxowConflictingMetadataHash    = 8
	ShelleyUtxowInvalidMetadata            = 9
	ShelleyUtxowExtraneousScriptWitnesses  = 10

	// Babbage UTXOW failure tags
	BabbageUtxowAlonzoInBabbage             = 1
	BabbageUtxowUtxoFailure                 = 2
	BabbageUtxowMalformedScriptWitnesses    = 3
	BabbageUtxowMalformedReferenceScripts   = 4
	BabbageUtxowScriptIntegrityHashMismatch = 5

	// Alonzo UTXOW failure tags (wrapped by Babbage tag 1)
	AlonzoUtxowShelleyInAlonzo              = 0
	AlonzoUtxowMissingRedeemers             = 1
	AlonzoUtxowMissingRequiredDatums        = 2
	AlonzoUtxowNotAllowedSupplementalDatums = 3
	AlonzoUtxowPPViewHashesDontMatch        = 4
	AlonzoUtxowUnspendableUTxONoDatumHash   = 6
	AlonzoUtxowExtraRedeemers               = 7
	AlonzoUtxowScriptIntegrityHashMismatch  = 8

	// Legacy constant for backward compatibility
	UTXOWFailureUtxoFailure = 2

	// Babbage UTXO failure tags
	BabbageUtxoAlonzoInBabbage          = 1
	BabbageUtxoIncorrectTotalCollateral = 2
	BabbageUtxoOutputTooSmallUTxO       = 3
	BabbageUtxoNonDisjointRefInputs     = 4

	// Conway UTXOW failure tags (flat enumeration - no wrapping)
	ConwayUtxowUtxoFailure                  = 0
	ConwayUtxowInvalidWitnesses             = 1
	ConwayUtxowMissingVKeyWitnesses         = 2
	ConwayUtxowMissingScriptWitnesses       = 3
	ConwayUtxowScriptWitnessNotValidating   = 4
	ConwayUtxowMissingTxBodyMetadataHash    = 5
	ConwayUtxowMissingTxMetadata            = 6
	ConwayUtxowConflictingMetadataHash      = 7
	ConwayUtxowInvalidMetadata              = 8
	ConwayUtxowExtraneousScriptWitnesses    = 9
	ConwayUtxowMissingRedeemers             = 10
	ConwayUtxowMissingRequiredDatums        = 11
	ConwayUtxowNotAllowedSupplementalDatums = 12
	ConwayUtxowPPViewHashesDontMatch        = 13
	ConwayUtxowUnspendableUTxONoDatumHash   = 14
	ConwayUtxowExtraRedeemers               = 15
	ConwayUtxowMalformedScriptWitnesses     = 16
	ConwayUtxowMalformedReferenceScripts    = 17
	ConwayUtxowScriptIntegrityHashMismatch  = 18

	// Dijkstra-only UTXOW failure tags. Dijkstra's UTXOW predicate
	// failure (DijkstraUtxowPredFailure) shares Conway's tags 0-18
	// unchanged and adds two new constructors for guarded-subtransaction
	// validation (confirmed against cardano-ledger
	// eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/Rules/Utxow.hs,
	// EncCBOR/DecCBOR instances).
	DijkstraUtxowMissingRequiredGuards = 19
	DijkstraUtxowMalformedGuardDatums  = 20

	// Conway UTXO failure tags (renumbered from Babbage)
	ConwayUtxoUtxosFailure                = 0
	ConwayUtxoBadInputsUTxO               = 1
	ConwayUtxoOutsideValidityIntervalUTxO = 2
	ConwayUtxoMaxTxSizeUTxO               = 3
	ConwayUtxoInputSetEmptyUTxO           = 4
	ConwayUtxoFeeTooSmallUTxO             = 5
	ConwayUtxoValueNotConservedUTxO       = 6
	ConwayUtxoWrongNetwork                = 7
	ConwayUtxoWrongNetworkWithdrawal      = 8
	ConwayUtxoOutputTooSmallUTxO          = 9
	ConwayUtxoOutputBootAddrAttrsTooBig   = 10
	ConwayUtxoOutputTooBigUTxO            = 11
	ConwayUtxoInsufficientCollateral      = 12
	ConwayUtxoScriptsNotPaidUTxO          = 13
	ConwayUtxoExUnitsTooBigUTxO           = 14
	ConwayUtxoCollateralContainsNonADA    = 15
	ConwayUtxoWrongNetworkInTxBody        = 16
	ConwayUtxoOutsideForecast             = 17
	ConwayUtxoTooManyCollateralInputs     = 18
	ConwayUtxoNoCollateralInputs          = 19
	ConwayUtxoIncorrectTotalCollateral    = 20
	ConwayUtxoBabbageOutputTooSmallUTxO   = 21
	ConwayUtxoBabbageNonDisjointRefInputs = 22

	// Dijkstra UTXO failure tags. Dijkstra shares Conway's tags 0-7
	// (UtxosFailure through WrongNetwork) unchanged; tag 8
	// (WrongNetworkWithdrawal) has no Dijkstra equivalent, see below.
	// Its Utxo.hs does NOT carry forward a separate OutputTooSmallUTxO
	// constructor at tag 9 the way Conway does: everything from
	// OutputBootAddrAttrsTooBig onward is shifted down by one tag versus
	// Conway's numbering (cardano-ledger
	// eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/Rules/Utxo.hs).
	// Reusing Conway's map/constants here would misdecode a Dijkstra
	// OutputBootAddrAttrsTooBig (tag 9) as OutputTooSmallUTxO, a Dijkstra
	// OutputTooBigUTxO (tag 10) as OutputBootAddrAttrsTooBig, and so on.
	DijkstraUtxoOutputBootAddrAttrsTooBig = 9
	DijkstraUtxoOutputTooBigUTxO          = 10
	DijkstraUtxoInsufficientCollateral    = 11
	DijkstraUtxoScriptsNotPaidUTxO        = 12
	DijkstraUtxoExUnitsTooBigUTxO         = 13
	DijkstraUtxoCollateralContainsNonADA  = 14
	DijkstraUtxoWrongNetworkInTxBody      = 15
	DijkstraUtxoOutsideForecast           = 16
	DijkstraUtxoTooManyCollateralInputs   = 17
	DijkstraUtxoNoCollateralInputs        = 18

	// Dijkstra-only UTXO failure tags 19-23 (confirmed against
	// cardano-ledger eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/
	// Rules/Utxo.hs, EncCBOR/DecCBOR instances for
	// DijkstraUtxoPredFailure at cardano-ledger-dijkstra 0.5.0.0). There
	// is no constructor at tag 24.
	DijkstraUtxoIncorrectTotalCollateral      = 19
	DijkstraUtxoBabbageOutputTooSmallUTxO     = 20
	DijkstraUtxoBabbageNonDisjointRefInputs   = 21
	DijkstraUtxoPtrPresentInCollateralReturn  = 22
	DijkstraUtxoValueNotConservedInLegacyMode = 23

	UtxoFailureFromAlonzo = 1

	UtxoFailureBadInputsUtxo               = 0
	UtxoFailureOutsideValidityIntervalUtxo = 1
	UtxoFailureMaxTxSizeUtxo               = 2
	UtxoFailureInputSetEmpty               = 3
	UtxoFailureFeeTooSmallUtxo             = 4
	UtxoFailureValueNotConservedUtxo       = 5
	UtxoFailureOutputTooSmallUtxo          = 6
	UtxoFailureUtxosFailure                = 7
	UtxoFailureWrongNetwork                = 8
	UtxoFailureWrongNetworkWithdrawal      = 9
	UtxoFailureOutputBootAddrAttrsTooBig   = 10
	UtxoFailureTriesToForgeAda             = 11
	UtxoFailureInsufficientCollateral      = 12
	UtxoFailureWrongNetworkInTxBody        = 17
	UtxoFailureOutsideForecast             = 18
	UtxoFailureTooManyCollateralInputs     = 19
	UtxoFailureNoCollateralInputs          = 20
)

// Era-specific constants for errors that differ between Cardano eras
const (
	// Allegra/Mary era error constants (Shelley has no equivalent tag)
	UtxoFailureOutputTooBigUtxoAllegraMary = 12

	// Alonzo era error constants
	UtxoFailureOutputTooBigUtxoAlonzo         = 12
	UtxoFailureScriptsNotPaidUtxoAlonzo       = 14
	UtxoFailureExUnitsTooBigUtxoAlonzo        = 15
	UtxoFailureCollateralContainsNonAdaAlonzo = 16

	// Babbage era error constants (same as Alonzo for these errors)
	UtxoFailureOutputTooBigUtxoBabbage         = 12
	UtxoFailureScriptsNotPaidUtxoBabbage       = 14
	UtxoFailureExUnitsTooBigUtxoBabbage        = 15
	UtxoFailureCollateralContainsNonAdaBabbage = 16

	// Conway era error constants
	UtxoFailureOutputTooBigUtxoConway         = 11
	UtxoFailureScriptsNotPaidUtxoConway       = 13
	UtxoFailureExUnitsTooBigUtxoConway        = 14
	UtxoFailureCollateralContainsNonAdaConway = 15
)

// Helper type to make the code a little cleaner
type NewErrorFromCborFunc func([]byte) (error, error)

// getEraSpecificUtxoFailureConstants returns the correct error constants
// for the given era. It returns an error for any era it does not
// explicitly recognize instead of silently guessing another era's
// constructor numbering, since a wrong guess would misdecode the failure
// payload (Conway, for example, completely renumbered these tags).
func getEraSpecificUtxoFailureConstants(
	eraId uint8,
) (map[int]any, int, int, int, int, error) {
	baseMap := map[int]any{
		UtxoFailureBadInputsUtxo:               &BadInputsUtxo{},
		UtxoFailureOutsideValidityIntervalUtxo: &OutsideValidityIntervalUtxo{},
		UtxoFailureMaxTxSizeUtxo:               &MaxTxSizeUtxo{},
		UtxoFailureInputSetEmpty:               &InputSetEmptyUtxo{},
		UtxoFailureFeeTooSmallUtxo:             &FeeTooSmallUtxo{},
		UtxoFailureValueNotConservedUtxo:       &ValueNotConservedUtxo{},
		UtxoFailureOutputTooSmallUtxo:          &OutputTooSmallUtxo{},
		UtxoFailureUtxosFailure:                &UtxosFailure{},
		UtxoFailureWrongNetwork:                &WrongNetwork{},
		UtxoFailureWrongNetworkWithdrawal:      &WrongNetworkWithdrawal{},
		UtxoFailureOutputBootAddrAttrsTooBig:   &OutputBootAddrAttrsTooBig{},
		UtxoFailureTriesToForgeAda:             &TriesToForgeADA{},
		UtxoFailureInsufficientCollateral:      &InsufficientCollateral{},
		UtxoFailureWrongNetworkInTxBody:        &WrongNetworkInTxBody{},
		UtxoFailureOutsideForecast:             &OutsideForecast{},
		UtxoFailureTooManyCollateralInputs:     &TooManyCollateralInputs{},
		UtxoFailureNoCollateralInputs:          &NoCollateralInputs{},
	}

	switch eraId {
	case EraIdAlonzo:
		baseMap[UtxoFailureOutputTooBigUtxoAlonzo] = &OutputTooBigUtxo{}
		baseMap[UtxoFailureScriptsNotPaidUtxoAlonzo] = &ScriptsNotPaidUtxo{}
		baseMap[UtxoFailureExUnitsTooBigUtxoAlonzo] = &ExUnitsTooBigUtxo{}
		baseMap[UtxoFailureCollateralContainsNonAdaAlonzo] = &CollateralContainsNonADA{}
		return baseMap, UtxoFailureOutputTooBigUtxoAlonzo, UtxoFailureScriptsNotPaidUtxoAlonzo, UtxoFailureExUnitsTooBigUtxoAlonzo, UtxoFailureCollateralContainsNonAdaAlonzo, nil
	case EraIdBabbage:
		baseMap[UtxoFailureOutputTooBigUtxoBabbage] = &OutputTooBigUtxo{}
		baseMap[UtxoFailureScriptsNotPaidUtxoBabbage] = &ScriptsNotPaidUtxo{}
		baseMap[UtxoFailureExUnitsTooBigUtxoBabbage] = &ExUnitsTooBigUtxo{}
		baseMap[UtxoFailureCollateralContainsNonAdaBabbage] = &CollateralContainsNonADA{}
		return baseMap, UtxoFailureOutputTooBigUtxoBabbage, UtxoFailureScriptsNotPaidUtxoBabbage, UtxoFailureExUnitsTooBigUtxoBabbage, UtxoFailureCollateralContainsNonAdaBabbage, nil
	case EraIdConway:
		// Conway completely renumbered UTXO failure tags - use
		// Conway-specific map.
		conwayMap := map[int]any{
			ConwayUtxoUtxosFailure:                &UtxosFailure{},
			ConwayUtxoBadInputsUTxO:               &BadInputsUtxo{},
			ConwayUtxoOutsideValidityIntervalUTxO: &OutsideValidityIntervalUtxo{},
			ConwayUtxoMaxTxSizeUTxO:               &MaxTxSizeUtxo{},
			ConwayUtxoInputSetEmptyUTxO:           &InputSetEmptyUtxo{},
			ConwayUtxoFeeTooSmallUTxO:             &FeeTooSmallUtxo{},
			ConwayUtxoValueNotConservedUTxO:       &ValueNotConservedUtxo{},
			ConwayUtxoWrongNetwork:                &WrongNetwork{},
			ConwayUtxoWrongNetworkWithdrawal:      &WrongNetworkWithdrawal{},
			ConwayUtxoOutputTooSmallUTxO:          &OutputTooSmallUtxo{},
			ConwayUtxoOutputBootAddrAttrsTooBig:   &OutputBootAddrAttrsTooBig{},
			ConwayUtxoOutputTooBigUTxO:            &OutputTooBigUtxo{},
			ConwayUtxoInsufficientCollateral:      &InsufficientCollateral{},
			ConwayUtxoScriptsNotPaidUTxO:          &ScriptsNotPaidUtxo{},
			ConwayUtxoExUnitsTooBigUTxO:           &ExUnitsTooBigUtxo{},
			ConwayUtxoCollateralContainsNonADA:    &CollateralContainsNonADA{},
			ConwayUtxoWrongNetworkInTxBody:        &WrongNetworkInTxBody{},
			ConwayUtxoOutsideForecast:             &OutsideForecast{},
			ConwayUtxoTooManyCollateralInputs:     &TooManyCollateralInputs{},
			ConwayUtxoNoCollateralInputs:          &NoCollateralInputs{},
			ConwayUtxoIncorrectTotalCollateral:    &IncorrectTotalCollateralField{},
			ConwayUtxoBabbageOutputTooSmallUTxO:   &BabbageOutputTooSmallUTxO{},
			ConwayUtxoBabbageNonDisjointRefInputs: &BabbageNonDisjointRefInputs{},
		}
		return conwayMap, ConwayUtxoOutputTooBigUTxO, ConwayUtxoScriptsNotPaidUTxO, ConwayUtxoExUnitsTooBigUTxO, ConwayUtxoCollateralContainsNonADA, nil
	case EraIdDijkstra:
		// Dijkstra reuses Conway's tags 0-7 (UtxosFailure through
		// WrongNetwork) verbatim, but its Utxo.hs does not
		// carry forward a distinct OutputTooSmallUTxO constructor at
		// tag 9 the way Conway does: everything from
		// OutputBootAddrAttrsTooBig onward is shifted down by one tag
		// versus Conway (cardano-ledger
		// eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/Rules/Utxo.hs).
		// Aliasing this to Conway's map/constants would misdecode a
		// Dijkstra OutputBootAddrAttrsTooBig (tag 9) as
		// OutputTooSmallUTxO, a Dijkstra OutputTooBigUTxO (tag 10) as
		// OutputBootAddrAttrsTooBig, and so on. Tags 19-23 (beyond
		// NoCollateralInputs at 18) are confirmed against
		// cardano-ledger's EncCBOR/DecCBOR instances for
		// DijkstraUtxoPredFailure: 19=IncorrectTotalCollateralField,
		// 20=BabbageOutputTooSmallUTxO, 21=BabbageNonDisjointRefInputs
		// (all three reuse the existing Babbage/Conway Go types below,
		// since their field layout is unchanged in Dijkstra),
		// 22=PtrPresentInCollateralReturn (new: the collateral return
		// output uses a pointer-address stake reference, which Dijkstra
		// disallows), and 23=ValueNotConservedInLegacyMode (new: a
		// legacy-mode top-level transaction does not self-balance;
		// cardano-ledger-dijkstra 0.4.0.0 and later). Tag 24 does not
		// exist: cardano-ledger-dijkstra 0.3.0.0 alone had a UTXO
		// constructor there, removed in 0.4.0.0 (CHANGELOG), so it falls
		// through to `Invalid n` and is left unmapped here instead of
		// being invented. Tag 8
		// (ConwayUtxoWrongNetworkWithdrawal) is likewise absent from
		// Dijkstra's encCBOR/decCBOR: the constructor list jumps
		// directly from WrongNetwork at tag 7 to
		// OutputBootAddrAttrsTooBig at tag 9, so tag 8 also falls
		// through to `Invalid n` there and must not be mapped to
		// WrongNetworkWithdrawal here.
		dijkstraMap := map[int]any{
			ConwayUtxoUtxosFailure:                    &UtxosFailure{},
			ConwayUtxoBadInputsUTxO:                   &BadInputsUtxo{},
			ConwayUtxoOutsideValidityIntervalUTxO:     &OutsideValidityIntervalUtxo{},
			ConwayUtxoMaxTxSizeUTxO:                   &MaxTxSizeUtxo{},
			ConwayUtxoInputSetEmptyUTxO:               &InputSetEmptyUtxo{},
			ConwayUtxoFeeTooSmallUTxO:                 &FeeTooSmallUtxo{},
			ConwayUtxoValueNotConservedUTxO:           &ValueNotConservedUtxo{},
			ConwayUtxoWrongNetwork:                    &WrongNetwork{},
			DijkstraUtxoOutputBootAddrAttrsTooBig:     &OutputBootAddrAttrsTooBig{},
			DijkstraUtxoOutputTooBigUTxO:              &OutputTooBigUtxo{},
			DijkstraUtxoInsufficientCollateral:        &InsufficientCollateral{},
			DijkstraUtxoScriptsNotPaidUTxO:            &ScriptsNotPaidUtxo{},
			DijkstraUtxoExUnitsTooBigUTxO:             &ExUnitsTooBigUtxo{},
			DijkstraUtxoCollateralContainsNonADA:      &CollateralContainsNonADA{},
			DijkstraUtxoWrongNetworkInTxBody:          &WrongNetworkInTxBody{},
			DijkstraUtxoOutsideForecast:               &OutsideForecast{},
			DijkstraUtxoTooManyCollateralInputs:       &TooManyCollateralInputs{},
			DijkstraUtxoNoCollateralInputs:            &NoCollateralInputs{},
			DijkstraUtxoIncorrectTotalCollateral:      &IncorrectTotalCollateralField{},
			DijkstraUtxoBabbageOutputTooSmallUTxO:     &BabbageOutputTooSmallUTxO{},
			DijkstraUtxoBabbageNonDisjointRefInputs:   &BabbageNonDisjointRefInputs{},
			DijkstraUtxoPtrPresentInCollateralReturn:  &PtrPresentInCollateralReturn{},
			DijkstraUtxoValueNotConservedInLegacyMode: &ValueNotConservedInLegacyMode{},
		}
		return dijkstraMap,
			DijkstraUtxoOutputTooBigUTxO,
			DijkstraUtxoScriptsNotPaidUTxO,
			DijkstraUtxoExUnitsTooBigUTxO,
			DijkstraUtxoCollateralContainsNonADA,
			nil
	case EraIdShelley:
		// Shelley predates Plutus scripts and collateral entirely, so
		// baseMap (which includes the collateral-related tags added
		// for Alonzo's UTXO failure enumeration:
		// UtxoFailureInsufficientCollateral (12),
		// UtxoFailureWrongNetworkInTxBody (17),
		// UtxoFailureOutsideForecast (18),
		// UtxoFailureTooManyCollateralInputs (19), and
		// UtxoFailureNoCollateralInputs (20)) is NOT correct here: tag
		// 12 doesn't exist at all in Shelley, so decoding it as
		// InsufficientCollateral would misdecode a genuinely
		// unknown/malformed tag as a real (and wrong) failure kind.
		// The authoritative Shelley Utxo.hs constructor list is tags
		// 0-10 only (BadInputsUtxo through OutputBootAddrAttrsTooBig):
		// tag 11 is NOT TriesToForgeADA in Shelley (unlike the
		// Alonzo+/baseMap numbering, where TriesToForgeAda legitimately
		// occupies tag 11), so it's deliberately excluded here too.
		// Allegra/Mary additionally define OutputTooBigUTxO at tag 12
		// (also not TriesToForgeADA at tag 11), so they cannot share
		// this map either; see the EraIdAllegra, EraIdMary case below.
		// Use an explicit map literal (rather than filtering baseMap
		// procedurally) so the set of valid Shelley tags is easy to
		// audit here.
		shelleyMap := map[int]any{
			UtxoFailureBadInputsUtxo:               &BadInputsUtxo{},
			UtxoFailureOutsideValidityIntervalUtxo: &ExpiredUtxo{},
			UtxoFailureMaxTxSizeUtxo:               &MaxTxSizeUtxo{},
			UtxoFailureInputSetEmpty:               &InputSetEmptyUtxo{},
			UtxoFailureFeeTooSmallUtxo:             &FeeTooSmallUtxo{},
			UtxoFailureValueNotConservedUtxo:       &ValueNotConservedUtxo{},
			UtxoFailureOutputTooSmallUtxo:          &OutputTooSmallUtxo{},
			UtxoFailureUtxosFailure:                &UtxosFailure{},
			UtxoFailureWrongNetwork:                &WrongNetwork{},
			UtxoFailureWrongNetworkWithdrawal:      &WrongNetworkWithdrawal{},
			UtxoFailureOutputBootAddrAttrsTooBig:   &OutputBootAddrAttrsTooBig{},
		}
		return shelleyMap, 0, 0, 0, 0, nil
	case EraIdAllegra, EraIdMary:
		// Allegra and Mary share Shelley's tags 0-10 but additionally
		// define OutputTooBigUTxO at tag 12 (tag 11 is not
		// TriesToForgeADA in Allegra/Mary either, so it's excluded the
		// same as in Shelley). Sharing Shelley's map here would report
		// a genuine Allegra/Mary tag 12 (OutputTooBigUTxO) as unknown.
		allegraMaryMap := map[int]any{
			UtxoFailureBadInputsUtxo:               &BadInputsUtxo{},
			UtxoFailureOutsideValidityIntervalUtxo: &OutsideValidityIntervalUtxo{},
			UtxoFailureMaxTxSizeUtxo:               &MaxTxSizeUtxo{},
			UtxoFailureInputSetEmpty:               &InputSetEmptyUtxo{},
			UtxoFailureFeeTooSmallUtxo:             &FeeTooSmallUtxo{},
			UtxoFailureValueNotConservedUtxo:       &ValueNotConservedUtxo{},
			UtxoFailureOutputTooSmallUtxo:          &OutputTooSmallUtxo{},
			UtxoFailureUtxosFailure:                &UtxosFailure{},
			UtxoFailureWrongNetwork:                &WrongNetwork{},
			UtxoFailureWrongNetworkWithdrawal:      &WrongNetworkWithdrawal{},
			UtxoFailureOutputBootAddrAttrsTooBig:   &OutputBootAddrAttrsTooBig{},
			UtxoFailureOutputTooBigUtxoAllegraMary: &OutputTooBigUtxo{},
		}
		return allegraMaryMap, UtxoFailureOutputTooBigUtxoAllegraMary, 0, 0, 0, nil
	default:
		// Byron and any future/unrecognized era: don't guess at another
		// era's constructor numbering. The caller surfaces this as an
		// UnknownUtxoFailureError instead of silently misdecoding using
		// Babbage's tag numbers.
		return nil, 0, 0, 0, 0, fmt.Errorf(
			"getEraSpecificUtxoFailureConstants: unrecognized era id %d",
			eraId,
		)
	}
}

func NewGenericErrorFromCbor(cborData []byte) (error, error) {
	if err := checkRejectionBudget(cborData); err != nil {
		return nil, fmt.Errorf(
			"NewGenericErrorFromCbor: check rejection budget: %w",
			err,
		)
	}
	newErr := &GenericError{}
	if _, err := cbor.DecodeStrict(cborData, newErr); err != nil {
		return nil, fmt.Errorf(
			"NewGenericErrorFromCbor: decode GenericError: %w",
			err,
		)
	}
	return newErr, nil
}

type GenericError struct {
	Value any
	Cbor  []byte
}

func (e *GenericError) UnmarshalCBOR(data []byte) error {
	if err := checkRejectionBudget(data); err != nil {
		return fmt.Errorf(
			"GenericError.UnmarshalCBOR: check rejection budget: %w",
			err,
		)
	}
	// NOTE: rejection payloads come from the peer, so the collection counts
	// are bounded by the strict mode before any entry is materialized.
	var tmpValue cbor.Value
	if _, err := cbor.DecodeStrict(data, &tmpValue); err != nil {
		return fmt.Errorf(
			"GenericError.UnmarshalCBOR: decode cbor.Value: %w",
			err,
		)
	}
	e.Value = tmpValue.Value()
	e.Cbor = data
	return nil
}

func (e *GenericError) Error() string {
	return fmt.Sprintf("GenericError (%v)", e.Value)
}

// UnknownApplyTxFailureError preserves the era, constructor tag, and raw CBOR
// for a LEDGER-level (or Dijkstra MEMPOOL-level) ApplyTxError
// failure that this era-aware decoder does not recognize. It is returned
// instead of silently decoding the failure as a GenericError, which would
// otherwise discard the tag/era context needed to diagnose a
// forward-incompatible or malformed constructor.
type UnknownApplyTxFailureError struct {
	Era         uint8
	FailureType int
	Cbor        []byte
}

func (e *UnknownApplyTxFailureError) Error() string {
	return fmt.Sprintf(
		"UnknownApplyTxFailureError (Era %d, FailureType %d)",
		e.Era,
		e.FailureType,
	)
}

// UnknownUtxowFailureError preserves the era, the raw UTXOW failure
// constructor tag, and the raw CBOR bytes for a UTXOW failure that this
// era-aware decoder does not recognize. This covers both an unrecognized
// era (where we don't know the constructor numbering at all) and a known
// era with an unrecognized constructor tag. It is returned instead of
// silently guessing another era's constructor numbering (e.g. Babbage) or
// decoding as a GenericError, both of which lose the tag/era context
// needed to diagnose a forward-incompatible or malformed constructor.
type UnknownUtxowFailureError struct {
	Era         uint8
	FailureType int
	Cbor        []byte
}

func (e *UnknownUtxowFailureError) Error() string {
	return fmt.Sprintf(
		"UnknownUtxowFailureError (Era %d, FailureType %d)",
		e.Era,
		e.FailureType,
	)
}

// UnknownUtxoFailureError preserves the era, the raw UTXO failure
// constructor tag, and the raw CBOR bytes for a UTXO failure that this
// era-aware decoder does not recognize. This covers both an unrecognized
// era (where we don't know the constructor numbering at all) and a known
// era with an unrecognized constructor tag. It is returned instead of
// silently guessing another era's constructor numbering (e.g. Babbage) or
// decoding as a GenericError, both of which lose the tag/era context
// needed to diagnose a forward-incompatible or malformed constructor.
type UnknownUtxoFailureError struct {
	Era         uint8
	FailureType int
	Cbor        []byte
}

func (e *UnknownUtxoFailureError) Error() string {
	return fmt.Sprintf(
		"UnknownUtxoFailureError (Era %d, FailureType %d)",
		e.Era,
		e.FailureType,
	)
}

func NewEraMismatchErrorFromCbor(cborData []byte) (error, error) {
	if err := checkRejectionBudget(cborData); err != nil {
		return nil, fmt.Errorf(
			"NewEraMismatchErrorFromCbor: check rejection budget: %w",
			err,
		)
	}
	newErr := &EraMismatch{}
	if _, err := cbor.Decode(cborData, newErr); err != nil {
		return nil, fmt.Errorf(
			"NewEraMismatchErrorFromCbor: decode EraMismatch: %w",
			err,
		)
	}
	return newErr, nil
}

// EraInfo identifies one era in a Cardano EraMismatch by its position in
// the CardanoEras list and its canonical name. Wire-encoded as
// [eraIndex_uint8, eraName_text] — the N-ary-sum encoding produced by
// Haskell's encodeNS in
// Ouroboros.Consensus.HardFork.Combinator.Serialisation.Common.
//
// Indices follow CardanoEras position: 0=Byron, 1=Shelley, 2=Allegra,
// 3=Mary, 4=Alonzo, 5=Babbage, 6=Conway. Names match the strings emitted
// by singleEraName in the Haskell node ("Byron", "Shelley", "Allegra",
// "Mary", "Alonzo", "Babbage", "Conway").
type EraInfo struct {
	cbor.StructAsArray
	Index uint8
	Name  string
}

// EraMismatch is the canonical wire encoding of the Cardano HardFork
// Combinator's era-mismatch error. Wire format:
//
//	[2,                                 -- listLen 2 (matches encodeListLen 2)
//	 [2, otherEraIndex, "OtherEra"],    -- N-ary sum of the offered era
//	 [2, ledgerEraIndex, "LedgerEra"]]  -- N-ary sum of the ledger era
//
// Produced by Haskell's encodeEitherMismatch (Left case) for
// HardForkApplyTxErrWrongEra (in tx-submission MsgRejectTx Reason) and
// for QueryResultEraMismatch (in local-state-query results). The Right
// case (era-specific apply-tx-error or in-era query result) uses listLen
// 1 with a different payload and is handled by the era-specific decoders
// (e.g. ShelleyTxValidationError).
type EraMismatch struct {
	cbor.StructAsArray
	OtherEra  EraInfo // era of the offered tx/query/header
	LedgerEra EraInfo // era the ledger is currently in
}

func (e *EraMismatch) Error() string {
	return fmt.Sprintf(
		"The era of the node and the tx do not match. The node is running in the %s era, but the transaction is for the %s era.",
		e.LedgerEra.Name,
		e.OtherEra.Name,
	)
}

// MarshalCBOR encodes the EraMismatch as canonical wire bytes (see the
// type doc for the format). Defining this method makes *EraMismatch
// satisfy the localtxsubmission.CborRejectReason interface, so the
// tx-submission server places the structured CBOR directly in
// MsgRejectTx.Reason instead of falling back to encoding Error() as a
// CBOR text string.
//
// The method-less shadow type avoids infinite recursion: cbor.Encode of e
// would otherwise re-enter MarshalCBOR.
func (e *EraMismatch) MarshalCBOR() ([]byte, error) {
	if e == nil {
		return nil, errors.New("cannot encode nil EraMismatch")
	}
	type tEraMismatch EraMismatch
	return cbor.Encode((*tEraMismatch)(e))
}

// Helper function to try to parse CBOR as various error types
func NewTxSubmitErrorFromCbor(cborData []byte) (error, error) {
	if err := checkRejectionBudget(cborData); err != nil {
		return nil, fmt.Errorf(
			"NewTxSubmitErrorFromCbor: check rejection budget: %w",
			err,
		)
	}
	for _, newErrFunc := range []NewErrorFromCborFunc{
		NewEraMismatchErrorFromCbor,
		NewShelleyTxValidationErrorFromCbor,
		// This should always be last in the list as a fallback
		NewGenericErrorFromCbor,
	} {
		newErr, err := newErrFunc(cborData)
		if err == nil {
			return newErr, nil
		}
	}
	return nil, errors.New("failed to parse error as any known types")
}

func NewShelleyTxValidationErrorFromCbor(cborData []byte) (error, error) {
	if err := checkRejectionBudget(cborData); err != nil {
		return nil, fmt.Errorf(
			"NewShelleyTxValidationErrorFromCbor: check rejection budget: %w",
			err,
		)
	}
	newErr := &ShelleyTxValidationError{}
	if _, err := cbor.Decode(cborData, newErr); err != nil {
		return nil, fmt.Errorf(
			"NewShelleyTxValidationErrorFromCbor: decode ShelleyTxValidationError: %w",
			err,
		)
	}
	return newErr, nil
}

type ShelleyTxValidationError struct {
	Era uint8
	Err ApplyTxError
}

func (e *ShelleyTxValidationError) UnmarshalCBOR(data []byte) error {
	if err := checkRejectionBudget(data); err != nil {
		return fmt.Errorf(
			"ShelleyTxValidationError.UnmarshalCBOR: check rejection budget: %w",
			err,
		)
	}
	var tmpData struct {
		cbor.StructAsArray
		Inner struct {
			cbor.StructAsArray
			Era          uint8
			ApplyTxError cbor.RawMessage
		}
	}
	if _, err := cbor.Decode(data, &tmpData); err != nil {
		return fmt.Errorf(
			"ShelleyTxValidationError.UnmarshalCBOR: cbor decode: %w",
			err,
		)
	}
	e.Era = tmpData.Inner.Era
	// Decode ApplyTxError with era context using wrapper
	applyErr := &ApplyTxError{}
	applyErr.era = tmpData.Inner.Era
	if _, err := cbor.Decode(tmpData.Inner.ApplyTxError, applyErr); err != nil {
		return fmt.Errorf(
			"ShelleyTxValidationError.UnmarshalCBOR: decode ApplyTxError: %w",
			err,
		)
	}
	e.Err = *applyErr
	return nil
}

func (e *ShelleyTxValidationError) Error() string {
	return fmt.Sprintf(
		"ShelleyTxValidationError ShelleyBasedEra%s (%s)",
		GetEraById(e.Era).Name,
		e.Err.Error(),
	)
}

type ApplyTxError struct {
	cbor.StructAsArray
	Failures []error
	era      uint8 // Era context for era-aware decoding (private, not CBOR-encoded)
}

func (e *ApplyTxError) UnmarshalCBOR(data []byte) error {
	if err := checkRejectionBudget(data); err != nil {
		return fmt.Errorf(
			"ApplyTxError.UnmarshalCBOR: check rejection budget: %w",
			err,
		)
	}
	var tmpData []cbor.RawMessage
	if _, err := cbor.Decode(data, &tmpData); err != nil {
		return fmt.Errorf(
			"ApplyTxError.UnmarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	for _, failure := range tmpData {
		failureType, err := cbor.DecodeIdFromList(failure)
		if err != nil {
			return fmt.Errorf(
				"ApplyTxError.UnmarshalCBOR: cbor decode id from list: %w",
				err,
			)
		}
		var newErr error
		switch {
		case e.era == EraIdDijkstra:
			newErr, err = decodeDijkstraMempoolFailure(failure, failureType)
			if err != nil {
				return fmt.Errorf(
					"ApplyTxError.UnmarshalCBOR: decode dijkstra mempool failure: %w",
					err,
				)
			}
		case isLedgerUtxowFailure(e.era, failureType):
			tmpFailure, err := decodeFailureFields(failure, "ApplyTxError")
			if err != nil {
				return fmt.Errorf(
					"ApplyTxError.UnmarshalCBOR: decode failure fields: %w",
					err,
				)
			}
			if len(tmpFailure) < 2 {
				return fmt.Errorf(
					"ApplyTxError UtxowFailure: expected at least 2 elements, got %d",
					len(tmpFailure),
				)
			}
			// Use era-aware UTXOW failure decoding
			utxowErr := &UtxowFailure{era: e.era}
			if _, err := cbor.Decode(tmpFailure[1], utxowErr); err != nil {
				return fmt.Errorf(
					"ApplyTxError.UnmarshalCBOR: decode UtxowFailure: %w",
					err,
				)
			}
			newErr = utxowErr
		case isLedgerIncompleteWithdrawalsFailure(e.era, failureType):
			incorrectWithdrawals := &IncorrectWithdrawals{}
			if _, err := cbor.Decode(failure, incorrectWithdrawals); err != nil {
				return fmt.Errorf(
					"ApplyTxError.UnmarshalCBOR: decode IncorrectWithdrawals: %w",
					err,
				)
			}
			newErr = incorrectWithdrawals
		default:
			// Unrecognized LEDGER-level failure constructor: preserve
			// the era, tag, and raw bytes instead of silently decoding
			// as an opaque GenericError.
			newErr = &UnknownApplyTxFailureError{
				Era:         e.era,
				FailureType: failureType,
				Cbor:        failure,
			}
		}
		e.Failures = append(e.Failures, newErr)
	}
	return nil
}

// Dijkstra ApplyTxError contains MEMPOOL failures, not LEDGER failures.
// Only MEMPOOL LedgerFailure (1) -> LEDGER UtxowFailure (1) reaches UTXOW.
func decodeDijkstraMempoolFailure(
	raw cbor.RawMessage,
	tag int,
) (error, error) {
	unknown := &UnknownApplyTxFailureError{
		Era: EraIdDijkstra, FailureType: tag, Cbor: raw,
	}
	if tag != 1 {
		return unknown, nil
	}
	fields, err := decodeFailureFields(raw, "dijkstra MEMPOOL LedgerFailure")
	if err != nil {
		return nil, fmt.Errorf(
			"decodeDijkstraMempoolFailure: decode failure fields: %w",
			err,
		)
	}
	if len(fields) != 2 {
		return nil, errors.New(
			"dijkstra MEMPOOL LedgerFailure: expected 2 elements",
		)
	}
	ledgerTag, err := cbor.DecodeIdFromList(fields[1])
	if err != nil {
		return nil, fmt.Errorf(
			"decodeDijkstraMempoolFailure: cbor decode id from list: %w",
			err,
		)
	}
	if ledgerTag != 1 {
		// Preserve the complete MEMPOOL envelope for unhandled LEDGER tags.
		return unknown, nil
	}
	ledgerFields, err := decodeFailureFields(
		fields[1],
		"dijkstra LEDGER failure",
	)
	if err != nil {
		return nil, fmt.Errorf(
			"decodeDijkstraMempoolFailure: decode failure fields: %w",
			err,
		)
	}
	if len(ledgerFields) != 2 {
		return nil, errors.New(
			"dijkstra LEDGER UtxowFailure: expected 2 elements",
		)
	}
	utxow := &UtxowFailure{era: EraIdDijkstra}
	if _, err := cbor.Decode(ledgerFields[1], utxow); err != nil {
		return nil, fmt.Errorf(
			"decodeDijkstraMempoolFailure: decode UtxowFailure: %w",
			err,
		)
	}
	return utxow, nil
}

func isLedgerUtxowFailure(era uint8, failureType int) bool {
	if era == EraIdConway {
		// Conway LEDGER renumbers UtxowFailure from 0 to 1.
		return failureType == 1
	}
	return failureType == ApplyTxErrorUtxowFailure
}

func isLedgerIncompleteWithdrawalsFailure(era uint8, failureType int) bool {
	if era == EraIdConway {
		return failureType == ConwayLedgerIncompleteWithdrawals
	}
	return failureType == ShelleyLedgerIncompleteWithdrawals
}

func (e *ApplyTxError) Error() string {
	var sb strings.Builder
	sb.WriteString("ApplyTxError ([")
	for idx, failure := range e.Failures {
		sb.WriteString(failure.Error())
		if idx < (len(e.Failures) - 1) {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

type UtxowFailure struct {
	cbor.StructAsArray
	Err error
	era uint8 // Era context for era-aware decoding (private, not CBOR-encoded)
}

func (e *UtxowFailure) UnmarshalCBOR(data []byte) error {
	tmpFailure, count, err := decodeFailureHead(data, "UtxowFailure")
	if err != nil {
		return fmt.Errorf(
			"UtxowFailure.UnmarshalCBOR: decode failure head: %w",
			err,
		)
	}
	err = e.unmarshalFields(data, tmpFailure)
	return checkFailureFieldLimit("UtxowFailure", count, e.Err, err)
}

func (e *UtxowFailure) unmarshalFields(
	data []byte,
	tmpFailure []cbor.RawMessage,
) error {
	if len(tmpFailure) < 1 {
		return errors.New("UtxowFailure: expected at least 1 element")
	}
	failureType, err := cbor.DecodeIdFromList(data)
	if err != nil {
		return fmt.Errorf(
			"UtxowFailure.unmarshalFields: cbor decode id from list: %w",
			err,
		)
	}

	// Use era-aware decoding (oldest to newest)
	switch e.era {
	case EraIdShelley, EraIdAllegra, EraIdMary:
		// Shelley, Allegra, and Mary share the same UTXOW failure structure
		return e.unmarshalShelley(data, tmpFailure, failureType)
	case EraIdAlonzo:
		// Alonzo wraps Shelley failures in tag 0, adds Plutus-related tags
		return e.unmarshalAlonzo(data, tmpFailure, failureType)
	case EraIdBabbage:
		// Babbage wraps Alonzo failures in tag 1, adds Babbage-specific tags
		return e.unmarshalBabbage(data, tmpFailure, failureType)
	case EraIdConway:
		// Conway uses flat enumeration (no wrapping).
		return e.unmarshalConway(data, tmpFailure, failureType)
	case EraIdDijkstra:
		// Dijkstra's UTXOW predicate failure (DijkstraUtxowPredFailure,
		// cardano-ledger
		// eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/Rules/Utxow.hs)
		// shares Conway's flat enumeration for tags 0-18 unchanged, but
		// adds two Dijkstra-only constructors at tags 19 and 20 for
		// guarded-subtransaction validation that Conway doesn't have.
		// Falling back to unmarshalConway here would misreport those two
		// as UnknownUtxowFailureError, so Dijkstra gets its own decoder.
		return e.unmarshalDijkstra(data, tmpFailure, failureType)
	default:
		// Unknown era (Byron or a future era this decoder doesn't yet
		// know about): we don't know this era's UTXOW constructor
		// numbering, so don't guess by decoding as Babbage.
		e.Err = &UnknownUtxowFailureError{
			Era:         e.era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
}

// unmarshalShelley handles Shelley, Allegra, and Mary era UTXOW failures.
// These eras share the same UTXOW failure structure (direct tags, no wrapping).
func (e *UtxowFailure) unmarshalShelley(
	data []byte,
	tmpFailure []cbor.RawMessage,
	failureType int,
) error {
	switch failureType {
	case ShelleyUtxowUtxoFailure:
		// UTXO failures - use era-aware UtxoFailure
		if len(tmpFailure) < 2 {
			return errors.New(
				"UtxowFailure (Shelley): UTXO failure missing payload",
			)
		}
		utxoErr := &UtxoFailure{}
		if err := utxoErr.unmarshalPayload(tmpFailure[1], e.era); err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalShelley: decode UtxoFailure: %w",
				err,
			)
		}
		e.Err = utxoErr
		return nil
	case ShelleyUtxowInvalidWitnesses,
		ShelleyUtxowMissingVKeyWitnesses,
		ShelleyUtxowMissingScriptWitnesses,
		ShelleyUtxowScriptWitnessNotValidating,
		ShelleyUtxowMIRInsufficientGenesisSigs,
		ShelleyUtxowMissingTxBodyMetadataHash,
		ShelleyUtxowMissingTxMetadata,
		ShelleyUtxowConflictingMetadataHash,
		ShelleyUtxowInvalidMetadata,
		ShelleyUtxowExtraneousScriptWitnesses:
		leaf, err := decodeShelleyUtxowLeaf(failureType, tmpFailure)
		if err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalShelley: decode shelley utxow leaf: %w",
				err,
			)
		}
		e.Err = leaf
		return nil
	default:
		e.Err = &UnknownUtxowFailureError{
			Era:         e.era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
}

// unmarshalAlonzo handles Alonzo era UTXOW failures.
// Alonzo wraps Shelley failures in tag 0 and adds Plutus-related tags.
func (e *UtxowFailure) unmarshalAlonzo(
	data []byte,
	tmpFailure []cbor.RawMessage,
	failureType int,
) error {
	if len(tmpFailure) < 2 {
		return errors.New("UtxowFailure (Alonzo): expected at least 2 elements")
	}
	if failureType == AlonzoUtxowShelleyInAlonzo {
		// Shelley UTXOW failures wrapped in Alonzo
		shelleyErr := &ShelleyUtxowFailure{}
		if err := shelleyErr.unmarshalCBORWithEra(tmpFailure[1], e.era); err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalAlonzo: decode ShelleyUtxowFailure: %w",
				err,
			)
		}
		e.Err = shelleyErr
		return nil
	}
	leaf, ok, err := decodeAlonzoUtxowLeaf(tmpFailure, failureType)
	if err != nil {
		return fmt.Errorf(
			"UtxowFailure.unmarshalAlonzo: decode alonzo utxow leaf: %w",
			err,
		)
	}
	if !ok {
		e.Err = &UnknownUtxowFailureError{
			Era:         e.era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
	e.Err = leaf
	return nil
}

// unmarshalBabbage handles Babbage era UTXOW failures.
// Babbage wraps Alonzo failures in tag 1 and adds Babbage-specific tags.
func (e *UtxowFailure) unmarshalBabbage(
	data []byte,
	tmpFailure []cbor.RawMessage,
	failureType int,
) error {
	if len(tmpFailure) < 2 {
		return errors.New(
			"UtxowFailure (Babbage): expected at least 2 elements",
		)
	}
	switch failureType {
	case BabbageUtxowAlonzoInBabbage:
		// Alonzo UTXOW failures wrapped in Babbage
		alonzoErr := &AlonzoUtxowFailure{}
		if err := alonzoErr.unmarshalCBORWithEra(tmpFailure[1], e.era); err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalBabbage: decode AlonzoUtxowFailure: %w",
				err,
			)
		}
		e.Err = alonzoErr
		return nil
	case BabbageUtxowUtxoFailure:
		// UTXO failures (may be Babbage-specific or wrapped Alonzo)
		babbageErr := &BabbageUtxoFailure{}
		if err := babbageErr.unmarshalPayload(tmpFailure[1], e.era); err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalBabbage: decode BabbageUtxoFailure: %w",
				err,
			)
		}
		e.Err = babbageErr
		return nil
	}
	leaf, ok, err := decodeBabbageUtxowLeaf(tmpFailure, failureType)
	if err != nil {
		return fmt.Errorf(
			"UtxowFailure.unmarshalBabbage: decode babbage utxow leaf: %w",
			err,
		)
	}
	if !ok {
		e.Err = &UnknownUtxowFailureError{
			Era:         e.era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
	e.Err = leaf
	return nil
}

func (e *UtxowFailure) unmarshalConway(
	data []byte,
	tmpFailure []cbor.RawMessage,
	failureType int,
) error {
	var newErr error
	switch failureType {
	case ConwayUtxowUtxoFailure:
		// UTXO failures use Conway's renumbered tags
		newErr = &UtxoFailure{}
	case ConwayUtxowInvalidWitnesses:
		newErr = &InvalidWitnessesUTXOW{}
	case ConwayUtxowMissingVKeyWitnesses:
		newErr = &MissingVKeyWitnessesUTXOW{}
	case ConwayUtxowMissingScriptWitnesses:
		newErr = &MissingScriptWitnessesUTXOW{}
	case ConwayUtxowScriptWitnessNotValidating:
		newErr = &ScriptWitnessNotValidatingUTXOW{}
	case ConwayUtxowMissingTxBodyMetadataHash:
		newErr = &MissingTxBodyMetadataHash{}
	case ConwayUtxowMissingTxMetadata:
		newErr = &MissingTxMetadata{}
	case ConwayUtxowConflictingMetadataHash:
		newErr = &ConflictingMetadataHash{}
	case ConwayUtxowInvalidMetadata:
		newErr = &InvalidMetadata{}
		// InvalidMetadata has no payload
		e.Err = newErr
		return nil
	case ConwayUtxowExtraneousScriptWitnesses:
		newErr = &ExtraneousScriptWitnessesUTXOW{}
	case ConwayUtxowMissingRedeemers:
		newErr = &MissingRedeemers{}
	case ConwayUtxowMissingRequiredDatums:
		newErr = &MissingRequiredDatums{}
	case ConwayUtxowNotAllowedSupplementalDatums:
		newErr = &NotAllowedSupplementalDatums{}
	case ConwayUtxowPPViewHashesDontMatch:
		newErr = &PPViewHashesDontMatch{}
	case ConwayUtxowUnspendableUTxONoDatumHash:
		newErr = &UnspendableUTxONoDatumHash{}
	case ConwayUtxowExtraRedeemers:
		newErr = &ExtraRedeemers{}
	case ConwayUtxowMalformedScriptWitnesses:
		newErr = &MalformedScriptWitnesses{}
	case ConwayUtxowMalformedReferenceScripts:
		newErr = &MalformedReferenceScripts{}
	case ConwayUtxowScriptIntegrityHashMismatch:
		// Complex structure - use generic
		if tmpErr, err := NewGenericErrorFromCbor(data); err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalConway: new generic error from cbor: %w",
				err,
			)
		} else {
			newErr = tmpErr
		}
		e.Err = newErr
		return nil
	default:
		e.Err = &UnknownUtxowFailureError{
			Era:         e.era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
	if failureType == ConwayUtxowUtxoFailure && len(tmpFailure) < 2 {
		return errors.New("UtxowFailure (Conway): UTXO failure missing payload")
	}
	if len(tmpFailure) >= 2 {
		if failureType == ConwayUtxowUtxoFailure {
			utxoErr := &UtxoFailure{}
			if err := utxoErr.unmarshalPayload(tmpFailure[1], e.era); err != nil {
				return fmt.Errorf(
					"UtxowFailure.unmarshalConway: decode UtxoFailure: %w",
					err,
				)
			}
			e.Err = utxoErr
			return nil
		}
		if _, err := cbor.Decode(tmpFailure[1], newErr); err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalConway: cbor decode: %w",
				err,
			)
		}
	}
	e.Err = newErr
	return nil
}

// unmarshalDijkstra handles Dijkstra era UTXOW failures. Dijkstra's
// DijkstraUtxowPredFailure shares Conway's flat enumeration for tags 0-18
// unchanged (cardano-ledger
// eras/dijkstra/impl/src/Cardano/Ledger/Dijkstra/Rules/Utxow.hs), so those
// are delegated to unmarshalConway; tags 19 and 20 are Dijkstra-only
// additions for guarded-subtransaction validation that Conway doesn't have.
func (e *UtxowFailure) unmarshalDijkstra(
	data []byte,
	tmpFailure []cbor.RawMessage,
	failureType int,
) error {
	var newErr error
	switch failureType {
	case DijkstraUtxowMissingRequiredGuards:
		newErr = &MissingRequiredGuards{}
	case DijkstraUtxowMalformedGuardDatums:
		newErr = &MalformedGuardDatums{}
	default:
		// Tags 0-18 are shared with Conway's flat enumeration; any
		// failureType not handled above (including truly unknown tags)
		// falls through to unmarshalConway, whose default case already
		// produces UnknownUtxowFailureError with the correct era.
		return e.unmarshalConway(data, tmpFailure, failureType)
	}
	if len(tmpFailure) >= 2 {
		if _, err := cbor.Decode(tmpFailure[1], newErr); err != nil {
			return fmt.Errorf(
				"UtxowFailure.unmarshalDijkstra: cbor decode: %w",
				err,
			)
		}
	}
	e.Err = newErr
	return nil
}

func (e *UtxowFailure) Error() string {
	return fmt.Sprintf("UtxowFailure (%s)", e.Err)
}

// MissingRequiredGuards represents guard credentials that subtransactions
// require but that are absent from the top-level guard set. Dijkstra-only
// (UTXOW constructor tag 19); introduced for guarded-subtransaction
// validation.
// Upstream: DijkstraUtxowPredFailure.MissingRequiredGuards
//
//	(NonEmptySet (Credential Guard))
//
// CBOR (constructor payload only, tag already stripped by the caller):
//
//	[credential, ...]
type MissingRequiredGuards = dijkstra.MissingRequiredGuards

// MalformedGuardDatums represents guard credentials whose datum presence in
// requiredTopLevelGuards is inconsistent. Dijkstra-only (UTXOW constructor
// tag 20); introduced for guarded-subtransaction validation.
// Upstream: DijkstraUtxowPredFailure.MalformedGuardDatums
//
//	(NonEmptySet (Credential Guard))
//
// CBOR (constructor payload only, tag already stripped by the caller):
//
//	[credential, ...]
type MalformedGuardDatums = dijkstra.MalformedGuardDatums

type UtxoFailure struct {
	cbor.StructAsArray
	Era uint8
	Err error
}

func (e *UtxoFailure) UnmarshalCBOR(data []byte) error {
	var tmpData struct {
		cbor.StructAsArray
		Era uint8
		Err cbor.RawMessage
	}
	if _, err := cbor.Decode(data, &tmpData); err != nil {
		return fmt.Errorf("UtxoFailure.UnmarshalCBOR: cbor decode: %w", err)
	}
	return e.unmarshalPayload(tmpData.Err, tmpData.Era)
}

// unmarshalPayload decodes the bare UTXO predicate failure payload used by
// nested UTXOW constructors. The public UtxoFailure CBOR form includes the
// era wrapper; nested ledger errors carry that context in their parent.
func (e *UtxoFailure) unmarshalPayload(data []byte, era uint8) error {
	e.Era = era

	// Extract the raw constructor tag. A failure here means data
	// is structurally malformed (e.g. a CBOR string/map where a
	// constructor-tagged list was expected), which is a genuine decode
	// error, not an unknown-failure case: UnknownUtxoFailureError is
	// reserved for when tag extraction succeeds but the resulting tag
	// isn't present in the era's map. Propagate idErr instead of masking
	// it behind a placeholder tag.
	failureType, idErr := cbor.DecodeIdFromList(data)
	if idErr != nil {
		return fmt.Errorf(
			"UtxoFailure: failed to extract constructor tag: %w",
			idErr,
		)
	}

	errorMap, _, _, _, _, mapErr := getEraSpecificUtxoFailureConstants(
		era,
	)
	if mapErr != nil {
		// Unrecognized era: we don't know this era's constructor
		// numbering, so don't guess at another era's (e.g. Babbage's).
		// mapErr is deliberately not propagated: it's turned into a
		// typed UnknownUtxoFailureError value instead of a hard decode
		// failure.
		e.Err = &UnknownUtxoFailureError{
			Era:         era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil //nolint:nilerr
	}

	var newErr any
	var err error
	if kind, nested, ok := mismatchUtxoFailureKind(
		era,
		failureType,
	); ok {
		newErr, err = decodeMismatchUtxoFailure(
			data,
			era,
			failureType,
			kind,
			nested,
		)
	} else {
		newErr, err = cbor.DecodeById(data, errorMap)
	}
	if err != nil {
		if _, known := errorMap[failureType]; known {
			// Recognized constructor tag whose payload we couldn't
			// decode: a real decode failure, not an unknown-failure
			// case, so propagate it instead of masking it.
			return err
		}
		// Known era, unrecognized constructor tag: preserve the tag
		// instead of silently decoding as an opaque GenericError. err
		// is deliberately not propagated for the same reason as above.
		e.Err = &UnknownUtxoFailureError{
			Era:         era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil //nolint:nilerr
	}
	e.Err = newErr.(error)
	return nil
}

// UTXO failures whose payload is a cardano-ledger Mismatch.
const (
	mismatchMaxTxSize = iota
	mismatchFeeTooSmall
	mismatchValueNotConserved
	mismatchWrongNetworkInTxBody
	mismatchTooManyCollateralInputs
	mismatchExUnitsTooBig
	mismatchExpired
	mismatchValueNotConservedLegacy
)

// mismatchUtxoFailureKind reports whether the era's UTXO failure tag
// carries a Mismatch that decodeMismatchUtxoFailure must decode, and
// whether the era may send it as the nested [tag, [supplied, expected]].
//
// Shelley..Babbage and Dijkstra encode the Mismatch with `To m`, a nested
// list (Shelley/Rules/Utxo.hs, Alonzo/Rules/Utxo.hs, Dijkstra/Rules/Utxo.hs;
// BaseTypes.hs encCBOR Mismatch). Conway uses `ToGroup`, the flat form, and
// needs this path for ValueNotConservedUTxO, whose values may be
// [coin, multiasset], and for ExUnitsTooBigUTxO, whose values are ExUnits.
// Shelley tag 1 is ExpiredUTxO (Shelley/Rules/Utxo.hs:238); Allegra on use
// that tag for OutsideValidityIntervalUTxO.
func mismatchUtxoFailureKind(era uint8, tag int) (int, bool, bool) {
	switch era {
	case EraIdShelley, EraIdAllegra, EraIdMary, EraIdAlonzo, EraIdBabbage:
		if era == EraIdShelley &&
			tag == UtxoFailureOutsideValidityIntervalUtxo {
			return mismatchExpired, true, true
		}
		switch tag {
		case UtxoFailureMaxTxSizeUtxo:
			return mismatchMaxTxSize, true, true
		case UtxoFailureFeeTooSmallUtxo:
			return mismatchFeeTooSmall, true, true
		case UtxoFailureValueNotConservedUtxo:
			return mismatchValueNotConserved, true, true
		}
		if era == EraIdAlonzo || era == EraIdBabbage {
			switch tag {
			case UtxoFailureWrongNetworkInTxBody:
				return mismatchWrongNetworkInTxBody, true, true
			case UtxoFailureTooManyCollateralInputs:
				return mismatchTooManyCollateralInputs, true, true
			case UtxoFailureExUnitsTooBigUtxoAlonzo:
				return mismatchExUnitsTooBig, true, true
			}
		}
	case EraIdConway:
		switch tag {
		case ConwayUtxoValueNotConservedUTxO:
			return mismatchValueNotConserved, false, true
		case ConwayUtxoExUnitsTooBigUTxO:
			return mismatchExUnitsTooBig, false, true
		}
	case EraIdDijkstra:
		switch tag {
		case ConwayUtxoMaxTxSizeUTxO:
			return mismatchMaxTxSize, true, true
		case ConwayUtxoFeeTooSmallUTxO:
			return mismatchFeeTooSmall, true, true
		case ConwayUtxoValueNotConservedUTxO:
			return mismatchValueNotConserved, true, true
		case DijkstraUtxoWrongNetworkInTxBody:
			return mismatchWrongNetworkInTxBody, true, true
		case DijkstraUtxoTooManyCollateralInputs:
			return mismatchTooManyCollateralInputs, true, true
		case DijkstraUtxoExUnitsTooBigUTxO:
			return mismatchExUnitsTooBig, true, true
		case DijkstraUtxoValueNotConservedInLegacyMode:
			return mismatchValueNotConservedLegacy, true, true
		}
	}
	return 0, false, false
}

// decodeMismatchUtxoFailure decodes a UTXO failure carrying a Mismatch.
// The nested form is [tag, [supplied, expected]]. The flat form is
// [tag, a, b] with a and b in the struct field order, as sent by Conway
// and by nodes before the nested encoding. The outer array length tells
// the two apart; nestedOK is false for eras that never send the nested
// form.
func decodeMismatchUtxoFailure(
	data []byte,
	era uint8,
	tag int,
	kind int,
	nestedOK bool,
) (error, error) {
	items, err := decodeFailureFields(data, "UtxoFailure")
	if err != nil {
		return nil, fmt.Errorf(
			"decodeMismatchUtxoFailure: decode failure fields: %w",
			err,
		)
	}
	var first, second cbor.RawMessage
	nested := false
	switch {
	case len(items) == 2 && nestedOK:
		pair, err := decodeFailureFields(items[1], "UtxoFailure mismatch")
		if err != nil {
			return nil, fmt.Errorf(
				"decodeMismatchUtxoFailure: decode failure fields: %w",
				err,
			)
		}
		if len(pair) != 2 {
			return nil, fmt.Errorf(
				"UtxoFailure tag %d: expected 2-element mismatch, got %d",
				tag,
				len(pair),
			)
		}
		first, second = pair[0], pair[1]
		nested = true
	case len(items) == 3:
		first, second = items[1], items[2]
	default:
		return nil, fmt.Errorf(
			"UtxoFailure tag %d: unexpected %d elements",
			tag,
			len(items),
		)
	}
	var base UtxoFailureErrorBase
	if _, err := cbor.Decode(items[0], &base.Type); err != nil {
		return nil, fmt.Errorf(
			"decodeMismatchUtxoFailure: cbor decode: %w",
			err,
		)
	}
	// The struct fields of these types are [expected, supplied], except
	// MaxTxSizeUtxo, ValueNotConservedUtxo, ValueNotConservedInLegacyMode
	// and ExpiredUtxo, which are [supplied, expected] like the Mismatch
	// itself.
	swap := nested &&
		(kind == mismatchFeeTooSmall ||
			kind == mismatchWrongNetworkInTxBody ||
			kind == mismatchTooManyCollateralInputs ||
			kind == mismatchExUnitsTooBig)
	if swap {
		first, second = second, first
	}
	switch kind {
	case mismatchValueNotConserved, mismatchValueNotConservedLegacy:
		// Shelley and Allegra values are a bare coin.
		multiAsset := era != EraIdShelley && era != EraIdAllegra
		consumed, consumedAssets, err := decodeFailureValue(
			first,
			multiAsset,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"decodeMismatchUtxoFailure: decode failure value: %w",
				err,
			)
		}
		produced, producedAssets, err := decodeFailureValue(
			second,
			multiAsset,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"decodeMismatchUtxoFailure: decode failure value: %w",
				err,
			)
		}
		if kind == mismatchValueNotConservedLegacy {
			return &ValueNotConservedInLegacyMode{
				UtxoFailureErrorBase: base,
				Consumed:             consumed,
				Produced:             produced,
				ConsumedAssets:       consumedAssets,
				ProducedAssets:       producedAssets,
			}, nil
		}
		return &ValueNotConservedUtxo{
			UtxoFailureErrorBase: base,
			Consumed:             consumed,
			Produced:             produced,
			ConsumedAssets:       consumedAssets,
			ProducedAssets:       producedAssets,
		}, nil
	case mismatchExUnitsTooBig:
		ret := &ExUnitsTooBigUtxo{UtxoFailureErrorBase: base}
		return ret, decodeMismatchPair(
			first, second, &ret.MaxAllowed, &ret.Supplied,
		)
	case mismatchExpired:
		ret := &ExpiredUtxo{UtxoFailureErrorBase: base}
		return ret, decodeMismatchPair(
			first, second, &ret.Ttl, &ret.Slot,
		)
	case mismatchMaxTxSize:
		ret := &MaxTxSizeUtxo{UtxoFailureErrorBase: base}
		return ret, decodeMismatchPair(
			first, second, &ret.ActualSize, &ret.MaxSize,
		)
	case mismatchFeeTooSmall:
		ret := &FeeTooSmallUtxo{UtxoFailureErrorBase: base}
		return ret, decodeMismatchPair(
			first, second, &ret.MinimumFee, &ret.SuppliedFee,
		)
	case mismatchWrongNetworkInTxBody:
		ret := &WrongNetworkInTxBody{UtxoFailureErrorBase: base}
		return ret, decodeMismatchPair(
			first, second, &ret.ActualNetworkId, &ret.TransactionNetworkId,
		)
	case mismatchTooManyCollateralInputs:
		ret := &TooManyCollateralInputs{UtxoFailureErrorBase: base}
		return ret, decodeMismatchPair(
			first, second, &ret.MaxAllowed, &ret.Supplied,
		)
	}
	return nil, fmt.Errorf("UtxoFailure: unexpected tag %d", tag)
}

func decodeMismatchPair[T any](first, second cbor.RawMessage, a, b *T) error {
	if _, err := cbor.Decode(first, a); err != nil {
		return fmt.Errorf("decodeMismatchPair: cbor decode: %w", err)
	}
	_, err := cbor.Decode(second, b)
	return err
}

// decodeFailureValue decodes a ledger Value: a bare coin, or, when
// multiAsset is set (Mary on), [coin, multiasset] (Mary/Value.hs encCBOR
// MaryValue).
func decodeFailureValue(
	data cbor.RawMessage,
	multiAsset bool,
) (uint64, *common.MultiAsset[common.MultiAssetTypeOutput], error) {
	var coin uint64
	if _, err := cbor.Decode(data, &coin); err == nil || !multiAsset {
		return coin, nil, err
	}
	parts, err := decodeFailureFields(data, "value")
	if err != nil {
		return 0, nil, fmt.Errorf(
			"decodeFailureValue: decode failure fields: %w",
			err,
		)
	}
	if len(parts) != 2 {
		return 0, nil, fmt.Errorf(
			"value: expected [coin, multiasset], got %d elements",
			len(parts),
		)
	}
	if _, err := cbor.Decode(parts[0], &coin); err != nil {
		return 0, nil, fmt.Errorf("decodeFailureValue: cbor decode: %w", err)
	}
	var assets common.MultiAsset[common.MultiAssetTypeOutput]
	if _, err := cbor.Decode(parts[1], &assets); err != nil {
		return 0, nil, fmt.Errorf(
			"decodeFailureValue: decode common.MultiAsset[common.MultiAssetTypeOutput]: %w",
			err,
		)
	}
	return coin, &assets, nil
}

func (e *UtxoFailure) Error() string {
	// Dynamically determine era name using the era ID from the struct
	eraName := GetEraById(e.Era).Name
	return fmt.Sprintf("UtxoFailure (From%sUtxoFail (%s))", eraName, e.Err)
}

type UtxoFailureErrorBase struct {
	cbor.StructAsArray
	Type uint8
}

type BadInputsUtxo struct {
	UtxoFailureErrorBase
	Inputs []TxIn
}

func (e *BadInputsUtxo) Error() string {
	var sb strings.Builder
	sb.WriteString("BadInputsUtxo ([")
	for idx, input := range e.Inputs {
		sb.WriteString(input.String())
		if idx < (len(e.Inputs) - 1) {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

type TxIn struct {
	cbor.StructAsArray
	Utxo cbor.ByteString
	TxIx uint8
}

func (e *TxIn) String() string {
	return fmt.Sprintf("TxIn (Utxo %s, TxIx %d)", e.Utxo, e.TxIx)
}

type OutsideValidityIntervalUtxo struct {
	UtxoFailureErrorBase
	ValidityInterval cbor.Value
	Slot             uint32
}

func (e *OutsideValidityIntervalUtxo) Error() string {
	value := e.ValidityInterval.Value()
	validityInterval, ok := value.([]any)
	if !ok {
		return fmt.Sprintf(
			"OutsideValidityIntervalUtxo (invalid ValidityInterval type %T, Slot %d)",
			value,
			e.Slot,
		)
	}
	if len(validityInterval) < 2 {
		return fmt.Sprintf(
			"OutsideValidityIntervalUtxo (invalid ValidityInterval length %d, Slot %d)",
			len(validityInterval),
			e.Slot,
		)
	}
	return fmt.Sprintf(
		"OutsideValidityIntervalUtxo (ValidityInterval { invalidBefore = %v, invalidHereafter = %v }, Slot %d)",
		validityInterval[0],
		validityInterval[1],
		e.Slot,
	)
}

type MaxTxSizeUtxo struct {
	UtxoFailureErrorBase
	ActualSize int
	MaxSize    int
}

func (e *MaxTxSizeUtxo) Error() string {
	return fmt.Sprintf(
		"MaxTxSizeUtxo (ActualSize %d, MaxSize %d)",
		e.ActualSize,
		e.MaxSize,
	)
}

type InputSetEmptyUtxo struct {
	UtxoFailureErrorBase
}

func (e *InputSetEmptyUtxo) Error() string {
	return "InputSetEmptyUtxo"
}

type FeeTooSmallUtxo struct {
	UtxoFailureErrorBase
	MinimumFee  uint64
	SuppliedFee uint64
}

func (e *FeeTooSmallUtxo) Error() string {
	return fmt.Sprintf(
		"FeeTooSmallUtxo (MinimumFee %d, SuppliedFee %d)",
		e.MinimumFee,
		e.SuppliedFee,
	)
}

type ValueNotConservedUtxo struct {
	UtxoFailureErrorBase
	Consumed uint64
	Produced uint64
	// ConsumedAssets and ProducedAssets hold the multi-asset part of the
	// values from Mary on; nil when the value is coin only. Consumed
	// and Produced always hold the coin part.
	ConsumedAssets *common.MultiAsset[common.MultiAssetTypeOutput] `cbor:"-"`
	ProducedAssets *common.MultiAsset[common.MultiAssetTypeOutput] `cbor:"-"`
}

func (e *ValueNotConservedUtxo) Error() string {
	if e.ConsumedAssets != nil || e.ProducedAssets != nil {
		return fmt.Sprintf(
			"ValueNotConservedUtxo (Consumed %d %s, Produced %d %s)",
			e.Consumed,
			e.ConsumedAssets.String(),
			e.Produced,
			e.ProducedAssets.String(),
		)
	}
	return fmt.Sprintf(
		"ValueNotConservedUtxo (Consumed %d, Produced %d)",
		e.Consumed,
		e.Produced,
	)
}

type OutputTooSmallUtxo struct {
	UtxoFailureErrorBase
	Outputs []TxOut
}

func (e *OutputTooSmallUtxo) Error() string {
	var sb strings.Builder
	sb.WriteString("OutputTooSmallUtxo ([")
	for idx, output := range e.Outputs {
		sb.WriteString(output.String())
		if idx < (len(e.Outputs) - 1) {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

type TxOut = common.TxOut

type UtxosFailure struct {
	UtxoFailureErrorBase
	Err GenericError
}

func (e *UtxosFailure) Error() string {
	return fmt.Sprintf("UtxosFailure (%s)", e.Err)
}

type WrongNetwork struct {
	UtxoFailureErrorBase
	ExpectedNetworkId int
	Addresses         cbor.Value
}

func (e *WrongNetwork) Error() string {
	return fmt.Sprintf(
		"WrongNetwork (ExpectedNetworkId %d, Addresses (%v))",
		e.ExpectedNetworkId,
		e.Addresses.Value(),
	)
}

type WrongNetworkWithdrawal struct {
	UtxoFailureErrorBase
	ExpectedNetworkId int
	RewardAccounts    cbor.Value
}

func (e *WrongNetworkWithdrawal) Error() string {
	return fmt.Sprintf(
		"WrongNetworkWithdrawal (ExpectedNetworkId %d, RewardAccounts (%v))",
		e.ExpectedNetworkId,
		e.RewardAccounts.Value(),
	)
}

// IncorrectWithdrawals represents withdrawal amounts that do not exactly match
// their reward account balances.
// CBOR: [tag, {account_address: [supplied_withdrawal, expected_balance]}]
type IncorrectWithdrawals struct {
	cbor.StructAsArray
	Type        uint8
	Withdrawals cbor.Value
}

func (e *IncorrectWithdrawals) Error() string {
	return fmt.Sprintf(
		"IncorrectWithdrawals (Withdrawals %v)",
		e.Withdrawals.Value(),
	)
}

type OutputBootAddrAttrsTooBig struct {
	UtxoFailureErrorBase
	Outputs []TxOut
}

func (e *OutputBootAddrAttrsTooBig) Error() string {
	var sb strings.Builder
	sb.WriteString("OutputBootAddrAttrsTooBig ([")
	for idx, output := range e.Outputs {
		sb.WriteString(output.String())
		if idx < (len(e.Outputs) - 1) {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

type TriesToForgeADA struct {
	UtxoFailureErrorBase
}

func (e *TriesToForgeADA) Error() string {
	return "TriesToForgeADA"
}

type OutputTooBigUtxo struct {
	UtxoFailureErrorBase
	Outputs []struct {
		ActualSize int
		MaxSize    int
		Output     TxOut
	}
}

func (e *OutputTooBigUtxo) Error() string {
	var sb strings.Builder
	sb.WriteString("OutputTooBigUtxo ([")
	for idx, output := range e.Outputs {
		sb.WriteString("(ActualSize ")
		sb.WriteString(strconv.Itoa(output.ActualSize))
		sb.WriteString(", MaxSize ")
		sb.WriteString(strconv.Itoa(output.MaxSize))
		sb.WriteString(", Output (")
		sb.WriteString(output.Output.String())
		sb.WriteString("))")
		if idx < (len(e.Outputs) - 1) {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

type InsufficientCollateral struct {
	UtxoFailureErrorBase
	BalanceComputed    uint64
	RequiredCollateral uint64
}

func (e *InsufficientCollateral) Error() string {
	return fmt.Sprintf(
		"InsufficientCollateral (BalanceComputed %d, RequiredCollateral %d)",
		e.BalanceComputed,
		e.RequiredCollateral,
	)
}

// ScriptsNotPaidUtxo represents the ScriptsNotPaidUTxO error from cardano-ledger.
// Haskell: ScriptsNotPaidUTxO !(UTxO era) where UTxO era = Map TxIn TxOut
// CBOR: [14, utxo_map] (Alonzo/Babbage), [13, utxo_map] (Conway),
// [12, utxo_map] (Dijkstra)
type ScriptsNotPaidUtxo struct {
	UtxoFailureErrorBase
	Utxos []common.Utxo // Each Utxo contains Id (input) and Output
}

func (e *ScriptsNotPaidUtxo) MarshalCBOR() ([]byte, error) {
	// The era-specific constructor index must be set explicitly by the
	// caller before marshaling. We used to default silently to Conway's
	// numbering when Type was unset, which would emit the wrong bytes
	// for Alonzo/Babbage callers that forgot to set it.
	if e.Type == 0 {
		return nil, errors.New(
			"ScriptsNotPaidUtxo: Type (era-specific constructor index) " +
				"must be set explicitly before marshaling; use one of " +
				"UtxoFailureScriptsNotPaidUtxoAlonzo/Babbage/Conway",
		)
	}
	validConstructors := []int{
		UtxoFailureScriptsNotPaidUtxoAlonzo,
		UtxoFailureScriptsNotPaidUtxoBabbage,
		UtxoFailureScriptsNotPaidUtxoConway,
		DijkstraUtxoScriptsNotPaidUTxO,
	}
	isValid := false
	for _, valid := range validConstructors {
		if int(e.Type) == valid {
			isValid = true
			break
		}
	}
	if !isValid {
		return nil, fmt.Errorf(
			"ScriptsNotPaidUtxo: invalid constructor index %d, expected one of %v",
			e.Type,
			validConstructors,
		)
	}
	constantToUse := int(e.Type)

	utxoMap := make(
		map[common.TransactionInput]common.TransactionOutput,
		len(e.Utxos),
	)
	for _, u := range e.Utxos {
		// Return error for nil entries instead of silently skipping
		if u.Id == nil || u.Output == nil {
			return nil, errors.New(
				"ScriptsNotPaidUtxo: cannot marshal UTxO with nil Id or Output",
			)
		}
		utxoMap[u.Id] = u.Output
	}
	arr := []any{constantToUse, utxoMap}
	return cbor.Encode(arr)
}

func (e *ScriptsNotPaidUtxo) UnmarshalCBOR(data []byte) error {
	type tScriptsNotPaidUtxo struct {
		cbor.StructAsArray
		ConstructorIdx uint64
		UtxoMapCbor    cbor.RawMessage
	}
	var tmp tScriptsNotPaidUtxo
	if _, err := cbor.Decode(data, &tmp); err != nil {
		return fmt.Errorf("failed to decode ScriptsNotPaidUtxo: %w", err)
	}

	// Check if the constructor index matches any valid era-specific constant
	validConstructors := []int{
		UtxoFailureScriptsNotPaidUtxoAlonzo,
		UtxoFailureScriptsNotPaidUtxoBabbage,
		UtxoFailureScriptsNotPaidUtxoConway,
		DijkstraUtxoScriptsNotPaidUTxO,
	}

	isValid := false
	for _, valid := range validConstructors {
		//nolint:gosec // Constants are within valid range for uint64
		if tmp.ConstructorIdx == uint64(valid) {
			isValid = true
			break
		}
	}

	if !isValid {
		return fmt.Errorf(
			"ScriptsNotPaidUtxo: expected one of constructor indices %v, got %d",
			validConstructors,
			tmp.ConstructorIdx,
		)
	}

	// Set the struct tag to match the decoded constructor
	// Bounds check to prevent integer overflow
	if tmp.ConstructorIdx > 255 {
		return fmt.Errorf(
			"ScriptsNotPaidUtxo: constructor index %d exceeds uint8 range (0-255)",
			tmp.ConstructorIdx,
		)
	}
	e.Type = uint8(tmp.ConstructorIdx)

	// For era-agnostic decoding, we need to handle the map structure carefully
	// Since we can't use cbor.RawMessage as map keys, we'll decode to a concrete type first
	// and then convert to era-agnostic types. Try different era input types until one works.

	// Try Shelley-family transaction inputs first (most common from Shelley onwards)
	var shelleyUtxoMap map[shelley.ShelleyTransactionInput]cbor.RawMessage
	if _, err := cbor.Decode(tmp.UtxoMapCbor, &shelleyUtxoMap); err == nil {
		// Successfully decoded as Shelley-family inputs
		e.Utxos = make([]common.Utxo, 0, len(shelleyUtxoMap))
		for input, outputCbor := range shelleyUtxoMap {
			// Decode output using era-agnostic function (handles all eras)
			output, err := NewTransactionOutputFromCbor(outputCbor)
			if err != nil {
				return fmt.Errorf(
					"failed to decode transaction output: %w",
					err,
				)
			}

			e.Utxos = append(e.Utxos, common.Utxo{
				Id:     input,
				Output: output,
			})
		}
		return nil
	}

	// Try Byron transaction inputs (for Byron era)
	var byronUtxoMap map[byron.ByronTransactionInput]cbor.RawMessage
	if _, err := cbor.Decode(tmp.UtxoMapCbor, &byronUtxoMap); err == nil {
		// Successfully decoded as Byron inputs
		e.Utxos = make([]common.Utxo, 0, len(byronUtxoMap))
		for input, outputCbor := range byronUtxoMap {
			// Decode output using era-agnostic function (handles all eras)
			output, err := NewTransactionOutputFromCbor(outputCbor)
			if err != nil {
				return fmt.Errorf(
					"failed to decode transaction output: %w",
					err,
				)
			}

			e.Utxos = append(e.Utxos, common.Utxo{
				Id:     input,
				Output: output,
			})
		}
		return nil
	}

	// If both failed, return an error
	return errors.New(
		"failed to decode UTxO map as either Shelley-family or Byron transaction inputs",
	)
}

func (e *ScriptsNotPaidUtxo) Error() string {
	return fmt.Sprintf("ScriptsNotPaidUtxo (%d UTxOs)", len(e.Utxos))
}

// ExUnitsTooBigUtxo represents the ExUnitsTooBigUTxO error from
// cardano-ledger, a Mismatch of ExUnits ([memory, steps] each).
// CBOR: [15, [supplied, expected]] (Alonzo/Babbage),
// [14, expected, supplied] (Conway), [13, [supplied, expected]] (Dijkstra)
type ExUnitsTooBigUtxo struct {
	UtxoFailureErrorBase
	MaxAllowed common.ExUnits
	Supplied   common.ExUnits
}

func (e *ExUnitsTooBigUtxo) Error() string {
	return fmt.Sprintf(
		"ExUnitsTooBigUtxo (MaxAllowed (mem %d, steps %d), Supplied (mem %d, steps %d))",
		e.MaxAllowed.Memory,
		e.MaxAllowed.Steps,
		e.Supplied.Memory,
		e.Supplied.Steps,
	)
}

// ExpiredUtxo represents the Shelley ExpiredUTxO error from cardano-ledger:
// the transaction's time to live is before the current slot. Allegra and
// later eras use OutsideValidityIntervalUtxo at the same tag.
// CBOR: [1, [ttl, slot]]; older nodes sent [1, ttl, slot]
type ExpiredUtxo struct {
	UtxoFailureErrorBase
	Ttl  uint64
	Slot uint64
}

func (e *ExpiredUtxo) Error() string {
	return fmt.Sprintf("ExpiredUtxo (TTL %d, Slot %d)", e.Ttl, e.Slot)
}

// ValueNotConservedInLegacyMode represents the Dijkstra-only
// ValueNotConservedInLegacyMode error from cardano-ledger: a legacy-mode
// top-level transaction does not self-balance. Fields follow
// ValueNotConservedUtxo.
// CBOR: [23, [supplied, expected]]
type ValueNotConservedInLegacyMode struct {
	UtxoFailureErrorBase
	Consumed       uint64
	Produced       uint64
	ConsumedAssets *common.MultiAsset[common.MultiAssetTypeOutput] `cbor:"-"`
	ProducedAssets *common.MultiAsset[common.MultiAssetTypeOutput] `cbor:"-"`
}

func (e *ValueNotConservedInLegacyMode) Error() string {
	if e.ConsumedAssets != nil || e.ProducedAssets != nil {
		return fmt.Sprintf(
			"ValueNotConservedInLegacyMode (Consumed %d %s, Produced %d %s)",
			e.Consumed,
			e.ConsumedAssets.String(),
			e.Produced,
			e.ProducedAssets.String(),
		)
	}
	return fmt.Sprintf(
		"ValueNotConservedInLegacyMode (Consumed %d, Produced %d)",
		e.Consumed,
		e.Produced,
	)
}

// CollateralContainsNonADA represents the CollateralContainsNonADA error from cardano-ledger.
// CBOR: [16, provided] (Alonzo/Babbage), [15, provided] (Conway),
// [14, provided] (Dijkstra)
type CollateralContainsNonADA struct {
	UtxoFailureErrorBase
	Provided cbor.Value
}

func (e *CollateralContainsNonADA) MarshalCBOR() ([]byte, error) {
	// The era-specific constructor index must be set explicitly by the
	// caller before marshaling. We used to default silently to Conway's
	// numbering when Type was unset, which would emit the wrong bytes
	// for Alonzo/Babbage callers that forgot to set it.
	if e.Type == 0 {
		return nil, errors.New(
			"CollateralContainsNonADA: Type (era-specific constructor " +
				"index) must be set explicitly before marshaling; use " +
				"one of UtxoFailureCollateralContainsNonAdaAlonzo/" +
				"Babbage/Conway",
		)
	}
	validConstructors := []int{
		UtxoFailureCollateralContainsNonAdaAlonzo,
		UtxoFailureCollateralContainsNonAdaBabbage,
		UtxoFailureCollateralContainsNonAdaConway,
		DijkstraUtxoCollateralContainsNonADA,
	}
	isValid := false
	for _, valid := range validConstructors {
		if int(e.Type) == valid {
			isValid = true
			break
		}
	}
	if !isValid {
		return nil, fmt.Errorf(
			"CollateralContainsNonADA: invalid constructor index %d, expected one of %v",
			e.Type,
			validConstructors,
		)
	}
	constantToUse := int(e.Type)
	arr := []any{constantToUse, e.Provided.Value()}
	return cbor.Encode(arr)
}

func (e *CollateralContainsNonADA) UnmarshalCBOR(data []byte) error {
	type tCollateralContainsNonADA struct {
		cbor.StructAsArray
		ConstructorIdx uint64
		Provided       cbor.Value
	}
	var tmp tCollateralContainsNonADA
	if _, err := cbor.Decode(data, &tmp); err != nil {
		return fmt.Errorf("failed to decode CollateralContainsNonADA: %w", err)
	}

	// Check if the constructor index matches any valid era-specific constant
	validConstructors := []int{
		UtxoFailureCollateralContainsNonAdaAlonzo,
		UtxoFailureCollateralContainsNonAdaBabbage,
		UtxoFailureCollateralContainsNonAdaConway,
		DijkstraUtxoCollateralContainsNonADA,
	}
	isValid := false
	for _, valid := range validConstructors {
		//nolint:gosec // G115: integer overflow conversion int -> uint64
		// Safe conversion since constants are small positive values (14, 15, 16)
		if tmp.ConstructorIdx == uint64(valid) {
			isValid = true
			break
		}
	}
	if !isValid {
		return fmt.Errorf(
			"CollateralContainsNonADA: expected one of constructor indices %v, got %d",
			validConstructors,
			tmp.ConstructorIdx,
		)
	}
	if tmp.ConstructorIdx > uint64(255) {
		return fmt.Errorf(
			"CollateralContainsNonADA: constructor index %d exceeds uint8 range (0-255)",
			tmp.ConstructorIdx,
		)
	}
	e.Type = uint8(tmp.ConstructorIdx)
	e.Provided = tmp.Provided
	return nil
}

func (e *CollateralContainsNonADA) Error() string {
	return fmt.Sprintf(
		"CollateralContainsNonADA (Provided %v)",
		e.Provided.Value(),
	)
}

type WrongNetworkInTxBody struct {
	UtxoFailureErrorBase
	ActualNetworkId      int
	TransactionNetworkId int
}

func (e *WrongNetworkInTxBody) Error() string {
	return fmt.Sprintf(
		"WrongNetworkInTxBody (ActualNetworkId %d, TransactionNetworkId %d)",
		e.ActualNetworkId,
		e.TransactionNetworkId,
	)
}

type OutsideForecast = common.OutsideForecastError

type TooManyCollateralInputs struct {
	UtxoFailureErrorBase
	MaxAllowed int
	Supplied   int
}

func (e *TooManyCollateralInputs) Error() string {
	return fmt.Sprintf(
		"TooManyCollateralInputs (MaxAllowed %d, Supplied %d)",
		e.MaxAllowed,
		e.Supplied,
	)
}

type NoCollateralInputs struct {
	UtxoFailureErrorBase
}

func (e *NoCollateralInputs) Error() string {
	return "NoCollateralInputs"
}

// =============================================================================
// Babbage UTXOW Predicate Failures
// =============================================================================

// MalformedScriptWitnesses represents scripts in witnesses that failed well-formedness validation
// CBOR: [3, [script_hash, ...]]
type MalformedScriptWitnesses struct {
	cbor.StructAsArray
	Type         uint8
	ScriptHashes []common.Blake2b224
}

func (e *MalformedScriptWitnesses) Error() string {
	var sb strings.Builder
	sb.WriteString("MalformedScriptWitnesses ([")
	for idx, hash := range e.ScriptHashes {
		sb.WriteString(hash.String())
		if idx < len(e.ScriptHashes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// MalformedReferenceScripts represents reference scripts that failed well-formedness validation
// CBOR: [4, [script_hash, ...]]
type MalformedReferenceScripts struct {
	cbor.StructAsArray
	Type         uint8
	ScriptHashes []common.Blake2b224
}

func (e *MalformedReferenceScripts) Error() string {
	var sb strings.Builder
	sb.WriteString("MalformedReferenceScripts ([")
	for idx, hash := range e.ScriptHashes {
		sb.WriteString(hash.String())
		if idx < len(e.ScriptHashes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// =============================================================================
// Babbage UTXO Predicate Failures
// =============================================================================

// IncorrectTotalCollateralField represents when the declared total collateral
// doesn't match the actual collateral balance
// CBOR: [2, delta_coin, coin]
type IncorrectTotalCollateralField struct {
	cbor.StructAsArray
	Type            uint8
	BalanceComputed int64  // DeltaCoin (can be negative)
	TotalCollateral uint64 // Coin (declared in tx body)
}

func (e *IncorrectTotalCollateralField) Error() string {
	return fmt.Sprintf(
		"IncorrectTotalCollateralField (BalanceComputed %d, TotalCollateral %d)",
		e.BalanceComputed,
		e.TotalCollateral,
	)
}

// BabbageOutputTooSmallUTxO represents outputs that don't meet minimum ADA requirement
// Different from Alonzo's OutputTooSmallUtxo - includes the minimum required amount
// CBOR: [3, [[txout, min_required], ...]]
type BabbageOutputTooSmallUTxO struct {
	cbor.StructAsArray
	Type    uint8
	Outputs []BabbageOutputTooSmallEntry
}

// BabbageOutputTooSmallEntry contains the output and its minimum required ADA
type BabbageOutputTooSmallEntry struct {
	cbor.StructAsArray
	Output      TxOut
	MinRequired uint64
}

func (e *BabbageOutputTooSmallUTxO) Error() string {
	var sb strings.Builder
	sb.WriteString("BabbageOutputTooSmallUTxO ([")
	for idx, entry := range e.Outputs {
		fmt.Fprintf(&sb, "(Output %s, MinRequired %d)",
			entry.Output.String(), entry.MinRequired)
		if idx < len(e.Outputs)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// BabbageNonDisjointRefInputs represents when reference inputs overlap with regular inputs
// CBOR: [4, [txin, ...]]
type BabbageNonDisjointRefInputs struct {
	cbor.StructAsArray
	Type   uint8
	Inputs []TxIn
}

func (e *BabbageNonDisjointRefInputs) Error() string {
	var sb strings.Builder
	sb.WriteString("BabbageNonDisjointRefInputs ([")
	for idx, input := range e.Inputs {
		sb.WriteString(input.String())
		if idx < len(e.Inputs)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// =============================================================================
// Dijkstra-only UTXO Predicate Failures
// =============================================================================

// PtrPresentInCollateralReturn represents the Dijkstra-only
// PtrPresentInCollateralReturn error from cardano-ledger: the collateral
// return output uses a pointer-address stake reference, which Dijkstra
// disallows.
// CBOR: [22, txout]
type PtrPresentInCollateralReturn = common.PtrPresentInCollateralReturn

// =============================================================================
// Alonzo UTXOW Predicate Failures (wrapped by Babbage)
// =============================================================================

// MissingRedeemers represents missing redeemers for script execution
// CBOR: [1, [[purpose, script_hash], ...]]
type MissingRedeemers struct {
	cbor.StructAsArray
	Type    uint8
	Missing []MissingRedeemerEntry
}

// MissingRedeemerEntry contains purpose and script hash for a missing redeemer
type MissingRedeemerEntry struct {
	cbor.StructAsArray
	Purpose    cbor.Value // PlutusPurpose as generic value
	ScriptHash common.Blake2b224
}

func (e *MissingRedeemers) Error() string {
	var sb strings.Builder
	sb.WriteString("MissingRedeemers ([")
	for idx, entry := range e.Missing {
		fmt.Fprintf(&sb, "(Purpose %v, ScriptHash %s)",
			entry.Purpose.Value(), entry.ScriptHash.String())
		if idx < len(e.Missing)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// MissingRequiredDatums represents required datums not provided in witness set
// CBOR: [2, [missing_hashes], [received_hashes]]
type MissingRequiredDatums struct {
	cbor.StructAsArray
	Type     uint8
	Missing  []common.Blake2b256
	Received []common.Blake2b256
}

func (e *MissingRequiredDatums) Error() string {
	return fmt.Sprintf(
		"MissingRequiredDatums (Missing %d datums, Received %d datums)",
		len(e.Missing),
		len(e.Received),
	)
}

// NotAllowedSupplementalDatums represents supplemental datums that aren't allowed
// CBOR: [3, [unallowed_hashes], [acceptable_hashes]]
type NotAllowedSupplementalDatums struct {
	cbor.StructAsArray
	Type       uint8
	Unallowed  []common.Blake2b256
	Acceptable []common.Blake2b256
}

func (e *NotAllowedSupplementalDatums) Error() string {
	return fmt.Sprintf(
		"NotAllowedSupplementalDatums (Unallowed %d datums, Acceptable %d datums)",
		len(e.Unallowed),
		len(e.Acceptable),
	)
}

// PPViewHashesDontMatch represents protocol parameter view hash mismatch.
// Alonzo and Babbage CBOR: [4, [declared, computed]], or the older flat
// [4, declared, computed]. Expected holds the first element, the script
// integrity hash declared in the transaction body (mismatchSupplied in the
// ledger's Mismatch); Computed holds the second, the hash the ledger computed
// (mismatchExpected). Each is StrictMaybe ScriptIntegrityHash: [] or [hash].
type PPViewHashesDontMatch struct {
	cbor.StructAsArray
	Type     uint8
	Expected cbor.Value // declared in the transaction body
	Computed cbor.Value // computed by the ledger
}

func (e *PPViewHashesDontMatch) Error() string {
	return fmt.Sprintf(
		"PPViewHashesDontMatch (Expected %v, Computed %v)",
		e.Expected.Value(),
		e.Computed.Value(),
	)
}

// UnspendableUTxONoDatumHash represents script-locked UTxOs missing datum hash
// CBOR: [6, [txin, ...]]
type UnspendableUTxONoDatumHash struct {
	cbor.StructAsArray
	Type   uint8
	Inputs []TxIn
}

func (e *UnspendableUTxONoDatumHash) Error() string {
	var sb strings.Builder
	sb.WriteString("UnspendableUTxONoDatumHash ([")
	for idx, input := range e.Inputs {
		sb.WriteString(input.String())
		if idx < len(e.Inputs)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// ExtraRedeemers represents redeemers provided for non-existent scripts
// CBOR: [7, [[tag, index], ...]]
type ExtraRedeemers struct {
	cbor.StructAsArray
	Type      uint8
	Redeemers []ExtraRedeemerEntry
}

// ExtraRedeemerEntry contains the tag and index of an extra redeemer
type ExtraRedeemerEntry struct {
	cbor.StructAsArray
	Tag   uint8 // 0=spend, 1=mint, 2=cert, 3=reward
	Index uint64
}

func (e *ExtraRedeemers) Error() string {
	var sb strings.Builder
	sb.WriteString("ExtraRedeemers ([")
	tagNames := []string{"Spend", "Mint", "Cert", "Reward"}
	for idx, entry := range e.Redeemers {
		tagName := "Unknown"
		if int(entry.Tag) < len(tagNames) {
			tagName = tagNames[entry.Tag]
		}
		fmt.Fprintf(&sb, "(%s, Index %d)", tagName, entry.Index)
		if idx < len(e.Redeemers)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// ShelleyUtxowFailure wraps Shelley-era UTXOW failures when encountered in Alonzo
// (and transitively in Babbage via AlonzoUtxowFailure)
type ShelleyUtxowFailure struct {
	cbor.StructAsArray
	Err error
}

func (e *ShelleyUtxowFailure) Error() string {
	return fmt.Sprintf("ShelleyInAlonzoUtxowPredFailure (%s)", e.Err)
}

func (e *ShelleyUtxowFailure) UnmarshalCBOR(data []byte) error {
	return e.unmarshalCBORWithEra(data, EraIdShelley)
}

func (e *ShelleyUtxowFailure) unmarshalCBORWithEra(
	data []byte,
	era uint8,
) error {
	tmpFailure, count, err := decodeFailureHead(data, "ShelleyUtxowFailure")
	if err != nil {
		return fmt.Errorf(
			"ShelleyUtxowFailure.unmarshalCBORWithEra: decode failure head: %w",
			err,
		)
	}
	err = e.unmarshalFields(data, tmpFailure, era)
	return checkFailureFieldLimit("ShelleyUtxowFailure", count, e.Err, err)
}

func (e *ShelleyUtxowFailure) unmarshalFields(
	data []byte,
	tmpFailure []cbor.RawMessage,
	era uint8,
) error {
	if len(tmpFailure) < 1 {
		return errors.New("ShelleyUtxowFailure: expected at least 1 element")
	}
	failureType, err := cbor.DecodeIdFromList(data)
	if err != nil {
		return fmt.Errorf(
			"ShelleyUtxowFailure.unmarshalFields: cbor decode id from list: %w",
			err,
		)
	}
	switch failureType {
	case ShelleyUtxowUtxoFailure:
		if len(tmpFailure) < 2 {
			return errors.New(
				"ShelleyUtxowFailure: expected at least 2 elements",
			)
		}
		if era == EraIdBabbage {
			utxoErr := &BabbageUtxoFailure{}
			if err := utxoErr.unmarshalPayload(tmpFailure[1], era); err != nil {
				return fmt.Errorf(
					"ShelleyUtxowFailure.unmarshalFields: decode BabbageUtxoFailure: %w",
					err,
				)
			}
			e.Err = utxoErr
			return nil
		}
		utxoErr := &UtxoFailure{}
		if err := utxoErr.unmarshalPayload(tmpFailure[1], era); err != nil {
			return fmt.Errorf(
				"ShelleyUtxowFailure.unmarshalFields: decode UtxoFailure: %w",
				err,
			)
		}
		e.Err = utxoErr
		return nil
	case ShelleyUtxowInvalidWitnesses,
		ShelleyUtxowMissingVKeyWitnesses,
		ShelleyUtxowMissingScriptWitnesses,
		ShelleyUtxowScriptWitnessNotValidating,
		ShelleyUtxowMIRInsufficientGenesisSigs,
		ShelleyUtxowMissingTxBodyMetadataHash,
		ShelleyUtxowMissingTxMetadata,
		ShelleyUtxowConflictingMetadataHash,
		ShelleyUtxowInvalidMetadata,
		ShelleyUtxowExtraneousScriptWitnesses:
		leaf, err := decodeShelleyUtxowLeaf(failureType, tmpFailure)
		if err != nil {
			return fmt.Errorf(
				"ShelleyUtxowFailure.unmarshalFields: decode shelley utxow leaf: %w",
				err,
			)
		}
		e.Err = leaf
		return nil
	default:
		e.Err = &UnknownUtxowFailureError{
			Era:         era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
}

// AlonzoUtxowFailure wraps Alonzo-era UTXOW failures when encountered in Babbage
type AlonzoUtxowFailure struct {
	cbor.StructAsArray
	Err error
}

func (e *AlonzoUtxowFailure) Error() string {
	return fmt.Sprintf("AlonzoInBabbageUtxowPredFailure (%s)", e.Err)
}

func (e *AlonzoUtxowFailure) UnmarshalCBOR(data []byte) error {
	return e.unmarshalCBORWithEra(data, EraIdAlonzo)
}

func (e *AlonzoUtxowFailure) unmarshalCBORWithEra(
	data []byte,
	era uint8,
) error {
	tmpFailure, count, err := decodeFailureHead(data, "AlonzoUtxowFailure")
	if err != nil {
		return fmt.Errorf(
			"AlonzoUtxowFailure.unmarshalCBORWithEra: decode failure head: %w",
			err,
		)
	}
	err = e.unmarshalFields(data, tmpFailure, era)
	return checkFailureFieldLimit("AlonzoUtxowFailure", count, e.Err, err)
}

func (e *AlonzoUtxowFailure) unmarshalFields(
	data []byte,
	tmpFailure []cbor.RawMessage,
	era uint8,
) error {
	if len(tmpFailure) < 2 {
		return errors.New("AlonzoUtxowFailure: expected at least 2 elements")
	}
	failureType, err := cbor.DecodeIdFromList(data)
	if err != nil {
		return fmt.Errorf(
			"AlonzoUtxowFailure.unmarshalFields: cbor decode id from list: %w",
			err,
		)
	}
	if failureType == AlonzoUtxowShelleyInAlonzo {
		// Shelley failures wrapped in Alonzo - use ShelleyUtxowFailure
		shelleyErr := &ShelleyUtxowFailure{}
		if err := shelleyErr.unmarshalCBORWithEra(tmpFailure[1], era); err != nil {
			return fmt.Errorf(
				"AlonzoUtxowFailure.unmarshalFields: decode ShelleyUtxowFailure: %w",
				err,
			)
		}
		e.Err = shelleyErr
		return nil
	}
	leaf, ok, err := decodeAlonzoUtxowLeaf(tmpFailure, failureType)
	if err != nil {
		return fmt.Errorf(
			"AlonzoUtxowFailure.unmarshalFields: decode alonzo utxow leaf: %w",
			err,
		)
	}
	if !ok {
		e.Err = &UnknownUtxowFailureError{
			Era:         era,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
	e.Err = leaf
	return nil
}

// BabbageUtxoFailure wraps Babbage-era UTXO failures
type BabbageUtxoFailure struct {
	cbor.StructAsArray
	Err error
}

func (e *BabbageUtxoFailure) Error() string {
	return fmt.Sprintf("BabbageUtxoFailure (%s)", e.Err)
}

func (e *BabbageUtxoFailure) UnmarshalCBOR(data []byte) error {
	return e.unmarshalPayload(data, EraIdBabbage)
}

func (e *BabbageUtxoFailure) unmarshalPayload(data []byte, era uint8) error {
	tmpFailure, count, err := decodeFailureHead(data, "BabbageUtxoFailure")
	if err != nil {
		return fmt.Errorf(
			"BabbageUtxoFailure.unmarshalPayload: decode failure head: %w",
			err,
		)
	}
	err = e.unmarshalFields(data, tmpFailure, era)
	return checkFailureFieldLimit("BabbageUtxoFailure", count, e.Err, err)
}

func (e *BabbageUtxoFailure) unmarshalFields(
	data []byte,
	tmpFailure []cbor.RawMessage,
	era uint8,
) error {
	if len(tmpFailure) < 2 {
		return errors.New("BabbageUtxoFailure: expected at least 2 elements")
	}
	failureType, err := cbor.DecodeIdFromList(data)
	if err != nil {
		return fmt.Errorf(
			"BabbageUtxoFailure.unmarshalFields: cbor decode id from list: %w",
			err,
		)
	}
	if failureType == BabbageUtxoAlonzoInBabbage {
		utxoErr := &UtxoFailure{}
		if err := utxoErr.unmarshalPayload(tmpFailure[1], era); err != nil {
			return fmt.Errorf(
				"BabbageUtxoFailure.unmarshalFields: decode UtxoFailure: %w",
				err,
			)
		}
		e.Err = utxoErr
		return nil
	}
	var newErr error
	switch failureType {
	case BabbageUtxoIncorrectTotalCollateral:
		newErr = &IncorrectTotalCollateralField{}
	case BabbageUtxoOutputTooSmallUTxO:
		newErr = &BabbageOutputTooSmallUTxO{}
	case BabbageUtxoNonDisjointRefInputs:
		newErr = &BabbageNonDisjointRefInputs{}
	default:
		e.Err = &UnknownUtxoFailureError{
			Era: era, FailureType: failureType, Cbor: data,
		}
		return nil
	}
	if _, err := cbor.Decode(data, newErr); err != nil {
		return fmt.Errorf(
			"BabbageUtxoFailure.unmarshalFields: cbor decode: %w",
			err,
		)
	}
	e.Err = newErr
	return nil
}

// =============================================================================
// Conway UTXOW Predicate Failures (Shelley-derived)
// =============================================================================

// InvalidWitnessesUTXOW represents invalid VKey witnesses
// CBOR: [1, [vkey, ...]]
type InvalidWitnessesUTXOW struct {
	cbor.StructAsArray
	Type  uint8
	VKeys []cbor.ByteString
}

func (e *InvalidWitnessesUTXOW) Error() string {
	return fmt.Sprintf(
		"InvalidWitnessesUTXOW (%d invalid witnesses)",
		len(e.VKeys),
	)
}

// MissingVKeyWitnessesUTXOW represents missing VKey witnesses
// CBOR: [2, [keyhash, ...]]
type MissingVKeyWitnessesUTXOW struct {
	cbor.StructAsArray
	Type      uint8
	KeyHashes []common.Blake2b224
}

func (e *MissingVKeyWitnessesUTXOW) Error() string {
	var sb strings.Builder
	sb.WriteString("MissingVKeyWitnessesUTXOW ([")
	for idx, hash := range e.KeyHashes {
		sb.WriteString(hash.String())
		if idx < len(e.KeyHashes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// MissingScriptWitnessesUTXOW represents missing script witnesses
// CBOR: [3, [scripthash, ...]]
type MissingScriptWitnessesUTXOW struct {
	cbor.StructAsArray
	Type         uint8
	ScriptHashes []common.Blake2b224
}

func (e *MissingScriptWitnessesUTXOW) Error() string {
	var sb strings.Builder
	sb.WriteString("MissingScriptWitnessesUTXOW ([")
	for idx, hash := range e.ScriptHashes {
		sb.WriteString(hash.String())
		if idx < len(e.ScriptHashes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// ScriptWitnessNotValidatingUTXOW represents scripts that failed validation
// CBOR: [4, [scripthash, ...]]
type ScriptWitnessNotValidatingUTXOW struct {
	cbor.StructAsArray
	Type         uint8
	ScriptHashes []common.Blake2b224
}

func (e *ScriptWitnessNotValidatingUTXOW) Error() string {
	var sb strings.Builder
	sb.WriteString("ScriptWitnessNotValidatingUTXOW ([")
	for idx, hash := range e.ScriptHashes {
		sb.WriteString(hash.String())
		if idx < len(e.ScriptHashes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// decodeShelleyUtxowLeaf decodes the Shelley UTXOW failures other than the
// UTXO failure at tag 4 (Shelley/Rules/Utxow.hs encCBOR
// ShelleyUtxowPredFailure). The payload is the bare constructor argument,
// not the whole failure list.
func decodeShelleyUtxowLeaf(
	failureType int,
	items []cbor.RawMessage,
) (error, error) {
	if failureType == ShelleyUtxowInvalidMetadata {
		// No payload
		return &InvalidMetadata{Type: uint8(failureType)}, nil
	}
	if len(items) < 2 {
		return nil, fmt.Errorf(
			"UTXOW failure tag %d: missing payload",
			failureType,
		)
	}
	switch failureType {
	case ShelleyUtxowInvalidWitnesses:
		ret := &InvalidWitnessesUTXOW{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.VKeys)
		return ret, err
	case ShelleyUtxowMissingVKeyWitnesses:
		ret := &MissingVKeyWitnessesUTXOW{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.KeyHashes)
		return ret, err
	case ShelleyUtxowMissingScriptWitnesses:
		ret := &MissingScriptWitnessesUTXOW{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.ScriptHashes)
		return ret, err
	case ShelleyUtxowScriptWitnessNotValidating:
		ret := &ScriptWitnessNotValidatingUTXOW{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.ScriptHashes)
		return ret, err
	case ShelleyUtxowMIRInsufficientGenesisSigs:
		ret := &MIRInsufficientGenesisSigsUTXOW{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.KeyHashes)
		return ret, err
	case ShelleyUtxowMissingTxBodyMetadataHash:
		ret := &MissingTxBodyMetadataHash{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.Hash)
		return ret, err
	case ShelleyUtxowMissingTxMetadata:
		ret := &MissingTxMetadata{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.Hash)
		return ret, err
	case ShelleyUtxowConflictingMetadataHash:
		// The Mismatch is [supplied, expected], the hash in the body and
		// the hash of the metadata; nodes before the Mismatch change sent
		// [8, body hash, metadata hash].
		first, second := items[1], cbor.RawMessage(nil)
		if len(items) == 3 {
			second = items[2]
		} else {
			pair, err := decodeFailureFields(items[1], "ConflictingMetadataHash")
			if err != nil {
				return nil, fmt.Errorf(
					"decodeShelleyUtxowLeaf: decode failure fields: %w",
					err,
				)
			}
			if len(pair) != 2 {
				return nil, fmt.Errorf(
					"ConflictingMetadataHash: expected 2-element mismatch, got %d",
					len(pair),
				)
			}
			first, second = pair[0], pair[1]
		}
		ret := &ConflictingMetadataHash{Type: uint8(failureType)}
		return ret, decodeMismatchPair(first, second, &ret.Found, &ret.Expected)
	case ShelleyUtxowExtraneousScriptWitnesses:
		ret := &ExtraneousScriptWitnessesUTXOW{Type: uint8(failureType)}
		_, err := cbor.Decode(items[1], &ret.ScriptHashes)
		return ret, err
	}
	return nil, fmt.Errorf("UTXOW failure: unexpected tag %d", failureType)
}

// MIRInsufficientGenesisSigsUTXOW represents a MIR certificate without enough
// genesis delegate signatures (Shelley through Babbage)
// CBOR: [5, [keyhash, ...]]
type MIRInsufficientGenesisSigsUTXOW struct {
	cbor.StructAsArray
	Type      uint8
	KeyHashes []common.Blake2b224
}

func (e *MIRInsufficientGenesisSigsUTXOW) Error() string {
	var sb strings.Builder
	sb.WriteString("MIRInsufficientGenesisSigsUTXOW ([")
	for idx, hash := range e.KeyHashes {
		sb.WriteString(hash.String())
		if idx < len(e.KeyHashes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// MissingTxBodyMetadataHash represents missing metadata hash in tx body
// CBOR: [6, auxdatahash] (Shelley to Babbage)
type MissingTxBodyMetadataHash struct {
	cbor.StructAsArray
	Type uint8
	Hash common.Blake2b256
}

func (e *MissingTxBodyMetadataHash) Error() string {
	return fmt.Sprintf("MissingTxBodyMetadataHash (%s)", e.Hash.String())
}

// MissingTxMetadata represents missing metadata when hash is present
// CBOR: [7, auxdatahash] (Shelley to Babbage)
type MissingTxMetadata struct {
	cbor.StructAsArray
	Type uint8
	Hash common.Blake2b256
}

func (e *MissingTxMetadata) Error() string {
	return fmt.Sprintf("MissingTxMetadata (%s)", e.Hash.String())
}

// ConflictingMetadataHash represents metadata hash mismatch
// CBOR: [8, [found, expected]] (Shelley to Babbage); Found is the hash in
// the body, Expected the hash of the metadata
type ConflictingMetadataHash struct {
	cbor.StructAsArray
	Type     uint8
	Expected common.Blake2b256
	Found    common.Blake2b256
}

func (e *ConflictingMetadataHash) Error() string {
	return fmt.Sprintf(
		"ConflictingMetadataHash (Expected %s, Found %s)",
		e.Expected.String(),
		e.Found.String(),
	)
}

// InvalidMetadata represents invalid metadata format
// CBOR: [9] (Shelley to Babbage)
type InvalidMetadata struct {
	cbor.StructAsArray
	Type uint8
}

func (e *InvalidMetadata) Error() string {
	return "InvalidMetadata"
}

// ExtraneousScriptWitnessesUTXOW represents unnecessary script witnesses
// CBOR: [10, [scripthash, ...]] (Shelley to Babbage)
type ExtraneousScriptWitnessesUTXOW struct {
	cbor.StructAsArray
	Type         uint8
	ScriptHashes []common.Blake2b224
}

func (e *ExtraneousScriptWitnessesUTXOW) Error() string {
	var sb strings.Builder
	sb.WriteString("ExtraneousScriptWitnessesUTXOW ([")
	for idx, hash := range e.ScriptHashes {
		sb.WriteString(hash.String())
		if idx < len(e.ScriptHashes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("])")
	return sb.String()
}

// =============================================================================
// Conway UTXOW Failure Decoder
// =============================================================================

// ConwayUtxowFailure handles Conway-era UTXOW failures (flat enumeration)
type ConwayUtxowFailure struct {
	cbor.StructAsArray
	Err error
}

func (e *ConwayUtxowFailure) Error() string {
	return fmt.Sprintf("ConwayUtxowFailure (%s)", e.Err)
}

func (e *ConwayUtxowFailure) UnmarshalCBOR(data []byte) error {
	tmpFailure, count, err := decodeFailureHead(data, "ConwayUtxowFailure")
	if err != nil {
		return fmt.Errorf(
			"ConwayUtxowFailure.UnmarshalCBOR: decode failure head: %w",
			err,
		)
	}
	err = e.unmarshalFields(data, tmpFailure)
	return checkFailureFieldLimit("ConwayUtxowFailure", count, e.Err, err)
}

func (e *ConwayUtxowFailure) unmarshalFields(
	data []byte,
	tmpFailure []cbor.RawMessage,
) error {
	if len(tmpFailure) < 1 {
		return errors.New("ConwayUtxowFailure: expected at least 1 element")
	}
	failureType, err := cbor.DecodeIdFromList(data)
	if err != nil {
		return fmt.Errorf(
			"ConwayUtxowFailure.unmarshalFields: cbor decode id from list: %w",
			err,
		)
	}
	var newErr error
	switch failureType {
	case ConwayUtxowUtxoFailure:
		// UTXO failures use Conway's renumbered tags
		utxoErr := &UtxoFailure{}
		if len(tmpFailure) < 2 {
			return errors.New(
				"ConwayUtxowFailure: expected at least 2 elements",
			)
		}
		if err := utxoErr.unmarshalPayload(tmpFailure[1], EraIdConway); err != nil {
			return fmt.Errorf(
				"ConwayUtxowFailure.unmarshalFields: decode UtxoFailure: %w",
				err,
			)
		}
		e.Err = utxoErr
		return nil
	case ConwayUtxowInvalidWitnesses:
		newErr = &InvalidWitnessesUTXOW{}
	case ConwayUtxowMissingVKeyWitnesses:
		newErr = &MissingVKeyWitnessesUTXOW{}
	case ConwayUtxowMissingScriptWitnesses:
		newErr = &MissingScriptWitnessesUTXOW{}
	case ConwayUtxowScriptWitnessNotValidating:
		newErr = &ScriptWitnessNotValidatingUTXOW{}
	case ConwayUtxowMissingTxBodyMetadataHash:
		newErr = &MissingTxBodyMetadataHash{}
	case ConwayUtxowMissingTxMetadata:
		newErr = &MissingTxMetadata{}
	case ConwayUtxowConflictingMetadataHash:
		newErr = &ConflictingMetadataHash{}
	case ConwayUtxowInvalidMetadata:
		newErr = &InvalidMetadata{}
		// InvalidMetadata has no payload, just return
		e.Err = newErr
		return nil
	case ConwayUtxowExtraneousScriptWitnesses:
		newErr = &ExtraneousScriptWitnessesUTXOW{}
	case ConwayUtxowMissingRedeemers:
		newErr = &MissingRedeemers{}
	case ConwayUtxowMissingRequiredDatums:
		newErr = &MissingRequiredDatums{}
	case ConwayUtxowNotAllowedSupplementalDatums:
		newErr = &NotAllowedSupplementalDatums{}
	case ConwayUtxowPPViewHashesDontMatch:
		newErr = &PPViewHashesDontMatch{}
	case ConwayUtxowUnspendableUTxONoDatumHash:
		newErr = &UnspendableUTxONoDatumHash{}
	case ConwayUtxowExtraRedeemers:
		newErr = &ExtraRedeemers{}
	case ConwayUtxowMalformedScriptWitnesses:
		newErr = &MalformedScriptWitnesses{}
	case ConwayUtxowMalformedReferenceScripts:
		newErr = &MalformedReferenceScripts{}
	case ConwayUtxowScriptIntegrityHashMismatch:
		// Complex structure - use generic
		if tmpErr, err := NewGenericErrorFromCbor(data); err != nil {
			return fmt.Errorf(
				"ConwayUtxowFailure.unmarshalFields: new generic error from cbor: %w",
				err,
			)
		} else {
			newErr = tmpErr
		}
		e.Err = newErr
		return nil
	default:
		e.Err = &UnknownUtxowFailureError{
			Era:         EraIdConway,
			FailureType: failureType,
			Cbor:        data,
		}
		return nil
	}
	if len(tmpFailure) >= 2 {
		if _, err := cbor.Decode(tmpFailure[1], newErr); err != nil {
			return fmt.Errorf(
				"ConwayUtxowFailure.unmarshalFields: cbor decode: %w",
				err,
			)
		}
	}
	e.Err = newErr
	return nil
}

// =============================================================================
// Alonzo and Babbage UTXOW leaf failures
// =============================================================================

// ScriptIntegrityHashMismatch is the computed script integrity hash not
// matching the one in the transaction body, Alonzo tag 8 and Babbage tag 5.
// CBOR: [tag, [declared, computed], preimage], where declared and computed
// are StrictMaybe ScriptIntegrityHash and preimage is StrictMaybe ByteString,
// each [] or [x]. Declared is the hash in the transaction body and Computed
// the hash the ledger computed; nil means absent. Preimage is the bytes the
// ledger hashed to get Computed, nil when absent. The type is decode only.
type ScriptIntegrityHashMismatch struct {
	Type     uint8
	Declared *common.Blake2b256
	Computed *common.Blake2b256
	Preimage []byte
}

func (e *ScriptIntegrityHashMismatch) Error() string {
	return fmt.Sprintf(
		"ScriptIntegrityHashMismatch (Declared %s, Computed %s)",
		optionalHashString(e.Declared),
		optionalHashString(e.Computed),
	)
}

func optionalHashString(h *common.Blake2b256) string {
	if h == nil {
		return "none"
	}
	return h.String()
}

// decodeAlonzoUtxowLeaf decodes the Alonzo UTXOW constructors other than
// the Shelley wrapper (tag 0). tmpFailure is the constructor's list:
// `Sum Con tag !> To x !> To y` puts the tag and each field in one flat
// list. ok is false for a tag it does not know.
//
// cardano-ledger-alonzo-1.18.0.0, Alonzo/Rules/Utxow.hs:179-188 (EncCBOR)
// and :200-215 (DecCBOR). Alonzo (protocol version 5-6) and Babbage (7-8)
// encode sets without the tag 258 that encodeSet adds from version 9
// (cardano-ledger-binary-1.10.1.0, Encoding/Encoder.hs:471-490), and
// Haskell encodes a NonEmptySet as the Set (cardano-data
// Data/Set/NonEmpty.hs, deriving newtype EncCBOR).
func decodeAlonzoUtxowLeaf(
	tmpFailure []cbor.RawMessage,
	failureType int,
) (error, bool, error) {
	switch failureType {
	case AlonzoUtxowMissingRedeemers:
		// [1, [[purpose, script_hash], ...]]
		ret := &MissingRedeemers{Type: AlonzoUtxowMissingRedeemers}
		err := decodeFailureLeaf(
			"MissingRedeemers", tmpFailure, &ret.Missing,
		)
		return ret, true, err
	case AlonzoUtxowMissingRequiredDatums:
		// [2, missing_datum_hashes, received_datum_hashes]
		ret := &MissingRequiredDatums{Type: AlonzoUtxowMissingRequiredDatums}
		err := decodeFailureLeaf(
			"MissingRequiredDatums", tmpFailure, &ret.Missing, &ret.Received,
		)
		return ret, true, err
	case AlonzoUtxowNotAllowedSupplementalDatums:
		// [3, unallowed_datum_hashes, acceptable_datum_hashes]
		ret := &NotAllowedSupplementalDatums{
			Type: AlonzoUtxowNotAllowedSupplementalDatums,
		}
		err := decodeFailureLeaf(
			"NotAllowedSupplementalDatums",
			tmpFailure,
			&ret.Unallowed,
			&ret.Acceptable,
		)
		return ret, true, err
	case AlonzoUtxowPPViewHashesDontMatch:
		ret, err := decodePPViewHashesDontMatch(tmpFailure)
		return ret, true, err
	case AlonzoUtxowUnspendableUTxONoDatumHash:
		// [6, [txin, ...]]
		ret := &UnspendableUTxONoDatumHash{
			Type: AlonzoUtxowUnspendableUTxONoDatumHash,
		}
		err := decodeFailureLeaf(
			"UnspendableUTxONoDatumHash", tmpFailure, &ret.Inputs,
		)
		return ret, true, err
	case AlonzoUtxowExtraRedeemers:
		// [7, [[purpose_tag, index], ...]]
		ret := &ExtraRedeemers{Type: AlonzoUtxowExtraRedeemers}
		err := decodeFailureLeaf(
			"ExtraRedeemers", tmpFailure, &ret.Redeemers,
		)
		return ret, true, err
	case AlonzoUtxowScriptIntegrityHashMismatch:
		ret, err := decodeScriptIntegrityHashMismatch(
			tmpFailure,
			AlonzoUtxowScriptIntegrityHashMismatch,
		)
		return ret, true, err
	}
	return nil, false, nil
}

// decodeBabbageUtxowLeaf decodes the Babbage UTXOW constructors that are
// neither the Alonzo wrapper (tag 1) nor the UTXO failure (tag 2).
// cardano-ledger-babbage-1.15.0.1, Babbage/Rules/Utxow.hs:164-172 (EncCBOR)
// and :183-191 (DecCBOR).
func decodeBabbageUtxowLeaf(
	tmpFailure []cbor.RawMessage,
	failureType int,
) (error, bool, error) {
	switch failureType {
	case BabbageUtxowMalformedScriptWitnesses:
		// [3, script_hashes]
		ret := &MalformedScriptWitnesses{
			Type: BabbageUtxowMalformedScriptWitnesses,
		}
		err := decodeFailureLeaf(
			"MalformedScriptWitnesses", tmpFailure, &ret.ScriptHashes,
		)
		return ret, true, err
	case BabbageUtxowMalformedReferenceScripts:
		// [4, script_hashes]
		ret := &MalformedReferenceScripts{
			Type: BabbageUtxowMalformedReferenceScripts,
		}
		err := decodeFailureLeaf(
			"MalformedReferenceScripts", tmpFailure, &ret.ScriptHashes,
		)
		return ret, true, err
	case BabbageUtxowScriptIntegrityHashMismatch:
		ret, err := decodeScriptIntegrityHashMismatch(
			tmpFailure,
			BabbageUtxowScriptIntegrityHashMismatch,
		)
		return ret, true, err
	}
	return nil, false, nil
}

// decodeFailureLeaf decodes the fields after the tag of a constructor into
// targets, one field each. A constructor has a fixed arity, so a list of any
// other length is rejected.
func decodeFailureLeaf(
	label string,
	tmpFailure []cbor.RawMessage,
	targets ...any,
) error {
	if len(tmpFailure) != len(targets)+1 {
		return fmt.Errorf(
			"%s: expected %d elements, got %d",
			label,
			len(targets)+1,
			len(tmpFailure),
		)
	}
	for idx, target := range targets {
		if _, err := cbor.Decode(tmpFailure[idx+1], target); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
	}
	return nil
}

// decodeMismatchFields returns the supplied and expected halves of a
// Mismatch-carrying constructor's fields. The current form is nested,
// [tag, [supplied, expected]] (cardano-ledger-core-1.23.0.0,
// BaseTypes.hs:861-866, `To m`). Alonzo before cardano-ledger-alonzo-1.12.0.0
// sent PPViewHashesDontMatch as the flat [tag, supplied, expected]
// (Alonzo/Rules/Utxow.hs `PPViewHashesDontMatch x y`, 1.10.0.0:193), so a
// list of three is accepted as well.
func decodeMismatchFields(
	label string,
	tmpFailure []cbor.RawMessage,
) (cbor.RawMessage, cbor.RawMessage, error) {
	switch len(tmpFailure) {
	case 2:
		pair, err := decodeFailureFields(tmpFailure[1], label+" mismatch")
		if err != nil {
			return nil, nil, fmt.Errorf(
				"decodeMismatchFields: decode failure fields: %w",
				err,
			)
		}
		if len(pair) != 2 {
			return nil, nil, fmt.Errorf(
				"%s: expected 2-element mismatch, got %d",
				label,
				len(pair),
			)
		}
		return pair[0], pair[1], nil
	case 3:
		return tmpFailure[1], tmpFailure[2], nil
	}
	return nil, nil, fmt.Errorf(
		"%s: expected 2 or 3 elements, got %d",
		label,
		len(tmpFailure),
	)
}

// decodePPViewHashesDontMatch decodes Alonzo and Babbage tag 4. Expected
// holds the first element of the Mismatch (mismatchSupplied, the hash in the
// transaction body) and Computed the second (mismatchExpected, the hash the
// ledger computed).
func decodePPViewHashesDontMatch(
	tmpFailure []cbor.RawMessage,
) (*PPViewHashesDontMatch, error) {
	first, second, err := decodeMismatchFields(
		"PPViewHashesDontMatch",
		tmpFailure,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"decodePPViewHashesDontMatch: decode mismatch fields: %w",
			err,
		)
	}
	ret := &PPViewHashesDontMatch{Type: AlonzoUtxowPPViewHashesDontMatch}
	if _, err := cbor.Decode(first, &ret.Expected); err != nil {
		return nil, fmt.Errorf(
			"decodePPViewHashesDontMatch: decode cbor.Value: %w",
			err,
		)
	}
	if _, err := cbor.Decode(second, &ret.Computed); err != nil {
		return nil, fmt.Errorf(
			"decodePPViewHashesDontMatch: decode cbor.Value: %w",
			err,
		)
	}
	return ret, nil
}

// decodeScriptIntegrityHashMismatch decodes Alonzo tag 8 and Babbage tag 5:
// [tag, [declared, computed], preimage]
// (Alonzo/Rules/Utxow.hs:188, Babbage/Rules/Utxow.hs:172).
func decodeScriptIntegrityHashMismatch(
	tmpFailure []cbor.RawMessage,
	tag uint8,
) (*ScriptIntegrityHashMismatch, error) {
	const label = "ScriptIntegrityHashMismatch"
	if len(tmpFailure) != 3 {
		return nil, fmt.Errorf(
			"%s: expected 3 elements, got %d",
			label,
			len(tmpFailure),
		)
	}
	pair, err := decodeFailureFields(tmpFailure[1], label+" mismatch")
	if err != nil {
		return nil, fmt.Errorf(
			"decodeScriptIntegrityHashMismatch: decode failure fields: %w",
			err,
		)
	}
	if len(pair) != 2 {
		return nil, fmt.Errorf(
			"%s: expected 2-element mismatch, got %d",
			label,
			len(pair),
		)
	}
	ret := &ScriptIntegrityHashMismatch{Type: tag}
	if ret.Declared, err = decodeStrictMaybe[common.Blake2b256](
		pair[0], label+" declared",
	); err != nil {
		return nil, err
	}
	if ret.Computed, err = decodeStrictMaybe[common.Blake2b256](
		pair[1], label+" computed",
	); err != nil {
		return nil, err
	}
	preimage, err := decodeStrictMaybe[[]byte](tmpFailure[2], label+" preimage")
	if err != nil {
		return nil, err
	}
	if preimage != nil {
		ret.Preimage = *preimage
	}
	return ret, nil
}

// decodeStrictMaybe decodes a StrictMaybe, [] for nothing and [x] for x,
// returning nil for nothing.
func decodeStrictMaybe[T any](data cbor.RawMessage, label string) (*T, error) {
	items, err := decodeFailureFields(data, label)
	if err != nil {
		return nil, fmt.Errorf(
			"decodeStrictMaybe: decode failure fields: %w",
			err,
		)
	}
	switch len(items) {
	case 0:
		return nil, nil
	case 1:
		ret := new(T)
		if _, err := cbor.Decode(items[0], ret); err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
		return ret, nil
	}
	return nil, fmt.Errorf(
		"%s: expected 0 or 1 elements, got %d",
		label,
		len(items),
	)
}
