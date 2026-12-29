// Copyright 2024 Cardano Foundation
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

// This file is taken almost verbatim (including comments) from
// https://github.com/cardano-foundation/cardano-ibc-incubator

package ledger

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/allegra"
	"github.com/blinklabs-io/gouroboros/ledger/alonzo"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/byron"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/dijkstra"
	"github.com/blinklabs-io/gouroboros/ledger/leios"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
	"github.com/blinklabs-io/gouroboros/vrf"
)

// These single values name the first protocol major associated with each era.
// A header's protocol major advertises the producer's capabilities and does
// not identify the era of an ambiguous header shape.
const (
	HeaderBodyLengthShelleyLike = 15
	HeaderBodyLengthBabbageLike = 10
	// HeaderBodyLengthDijkstraLeiosLike is the Dijkstra/Leios-extended header
	// body: Babbage's 10 fields plus block_body_contains_leios_cert and
	// eb_references_announcement (cardano-ledger eras/dijkstra/impl/cddl/data/
	// dijkstra.cddl header_body; see ledger/dijkstra.DijkstraBlockHeader).
	// No other era has this shape. Offset 9 is header_version_info, whose
	// first element is the issuer's highest supported major protocol version
	// in the position and wire format of protocol_version.
	HeaderBodyLengthDijkstraLeiosLike = 12
	ProtoMajorShelley                 = 2
	ProtoMajorAllegra                 = 3
	ProtoMajorMary                    = 4
	ProtoMajorAlonzo                  = 5
	ProtoMajorBabbage                 = 7
	ProtoMajorConway                  = 9
	ProtoMajorDijkstra                = 12
)

// ErrAmbiguousBlockType is returned when a header shape is shared by several
// eras. Callers must retain the hard-fork envelope discriminator or use their
// authoritative hard-fork schedule to select the decoder.
var ErrAmbiguousBlockType = errors.New("ambiguous block type")

// AmbiguousBlockTypeError describes a header shape that cannot identify its
// exact era. ProtocolMajor is retained as diagnostic input and must not be
// used as an era discriminator.
type AmbiguousBlockTypeError struct {
	HeaderBodyLength int
	ProtocolMajor    uint64
}

func (e *AmbiguousBlockTypeError) Error() string {
	return fmt.Sprintf(
		"%v: %d-field header with producer protocol major %d requires hard-fork context",
		ErrAmbiguousBlockType,
		e.HeaderBodyLength,
		e.ProtocolMajor,
	)
}

// Unwrap supports errors.Is with ErrAmbiguousBlockType.
func (e *AmbiguousBlockTypeError) Unwrap() error {
	return ErrAmbiguousBlockType
}

func eraAtLeast(era common.Era, min common.Era) bool {
	currentOrder, ok := eraOrder(era)
	if !ok {
		return false
	}
	minOrder, ok := eraOrder(min)
	return ok && currentOrder >= minOrder
}

// validateConwayHeaderProtocolVersion applies the Conway BBODY rule that a
// mainnet header's major protocol version is at most one above the version
// in force. The network comes from the ledger state, so the rule is skipped
// without one, as it is for parameters of another era.
func validateConwayHeaderProtocolVersion(
	block Block,
	protocolParameters common.ProtocolParameters,
	ledgerState common.LedgerState,
) error {
	conwayBlock, ok := block.(*conway.ConwayBlock)
	if !ok || conwayBlock.BlockHeader == nil || ledgerState == nil {
		return nil
	}
	pparams, ok := protocolParameters.(*conway.ConwayProtocolParameters)
	if !ok || pparams == nil {
		return nil
	}
	header := conwayBlock.BlockHeader
	if err := conway.ValidateHeaderProtocolVersion(
		header,
		pparams,
		ledgerState.NetworkId(),
	); err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"Conway header protocol version too high",
			map[string]any{
				"slot":         header.SlotNumber(),
				"block_number": header.BlockNumber(),
			},
			err,
		)
	}
	return nil
}

// validateDijkstraBlockBodyHash validates a Dijkstra block's body hash. The
// block is [header, block_body] and the header's block_body_hash is blake2b256
// over the block_body CBOR (confirmed against live prototype-2026w27 blocks),
// unlike the pre-Dijkstra segwit hash of concatenated per-segment hashes.
func validateDijkstraBlockBodyHash(
	rawCbor []byte,
	expectedBodyHash common.Blake2b256,
) error {
	var raw []cbor.RawMessage
	if _, err := cbor.Decode(rawCbor, &raw); err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeBodyHash,
			"failed to decode Dijkstra block CBOR for body hash validation",
			map[string]any{"era": dijkstra.EraNameDijkstra},
			err,
		)
	}
	if len(raw) != 2 {
		return common.NewValidationError(
			common.ValidationErrorTypeBodyHash,
			"invalid Dijkstra block CBOR structure for body hash validation",
			map[string]any{
				"era":           dijkstra.EraNameDijkstra,
				"expected":      2,
				"actual_length": len(raw),
			},
			nil,
		)
	}
	return compareDijkstraBlockBodyHash(
		common.Blake2b256Hash(raw[1]),
		expectedBodyHash,
	)
}

func compareDijkstraBlockBodyHash(
	actualBodyHash, expectedBodyHash common.Blake2b256,
) error {
	if subtle.ConstantTimeCompare(actualBodyHash[:], expectedBodyHash[:]) != 1 {
		return common.NewValidationError(
			common.ValidationErrorTypeBodyHash,
			dijkstra.EraNameDijkstra+" block body hash mismatch during parsing",
			map[string]any{
				"era":           dijkstra.EraNameDijkstra,
				"expected_hash": expectedBodyHash.String(),
				"actual_hash":   actualBodyHash.String(),
			},
			nil,
		)
	}
	return nil
}

// validateDijkstraLeiosHeader applies the Dijkstra header rules that need the
// protocol parameters in force: the header version floor, the announced
// endorser block size bound and, for a header that sets its certificate flag,
// the announcement and certification-delay rules against its predecessor.
// Without protocol parameters it checks nothing; the block-body rules still
// require them for any certified block. Parameters of another era are a
// configuration error even for an uncertified block, because the version floor
// and size bound are read from them. The size and certificate rules are those
// of leiosHeaderChecks in ouroboros-consensus 5cc95f4c.
func validateDijkstraLeiosHeader(
	block Block,
	protocolParameters common.ProtocolParameters,
	ledgerState common.LedgerState,
) error {
	dijkstraBlock, ok := block.(*dijkstra.DijkstraBlock)
	if !ok || dijkstraBlock.BlockHeader == nil || protocolParameters == nil {
		return nil
	}
	header := dijkstraBlock.BlockHeader
	pparams, ok := protocolParameters.(*dijkstra.DijkstraProtocolParameters)
	if !ok {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"Dijkstra header validation requires Dijkstra protocol parameters",
			map[string]any{"block_era": dijkstra.EraNameDijkstra},
			nil,
		)
	}
	details := map[string]any{
		"slot":         header.SlotNumber(),
		"block_number": header.BlockNumber(),
	}
	if err := dijkstra.ValidateHeaderProtocolVersion(
		header,
		pparams,
	); err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"Dijkstra header protocol version too low",
			details,
			err,
		)
	}
	if err := dijkstra.ValidateLeiosAnnouncementSize(
		header,
		pparams,
	); err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"Dijkstra header announces an oversized endorser block",
			details,
			err,
		)
	}
	if certified, _ := header.LeiosCertified(); !certified {
		return nil
	}
	state, ok := common.UnwrapLedgerState(ledgerState).(common.DijkstraLeiosHeaderState)
	if !ok {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"Dijkstra Leios certified header validation requires header state",
			map[string]any{"has_ledger_state": ledgerState != nil},
			nil,
		)
	}
	context, err := state.DijkstraLeiosHeaderContext(header)
	if err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"failed to resolve Dijkstra Leios header state",
			details,
			err,
		)
	}
	if predecessor, typed := context.Predecessor.(*dijkstra.DijkstraBlockHeader); typed &&
		predecessor == nil {
		// A typed nil is the chain origin, as an untyped nil is
		context.Predecessor = nil
	}
	if context.Predecessor != nil {
		var predecessorHash common.Blake2b256
		switch common.DijkstraHeaderHashEncodingFor(ledgerState) {
		case common.DijkstraHeaderHashBodyAndSignature:
			predecessorHash = context.Predecessor.Hash()
		case common.DijkstraHeaderHashFullCbor:
			legacy, ok := context.Predecessor.(interface {
				LegacyHash() common.Blake2b256
			})
			if !ok {
				return common.NewValidationError(
					common.ValidationErrorTypeConfiguration,
					"legacy Dijkstra header identity requires a legacy-capable predecessor",
					details,
					nil,
				)
			}
			predecessorHash = legacy.LegacyHash()
		default:
			return common.NewValidationError(
				common.ValidationErrorTypeConfiguration,
				"unsupported Dijkstra header hash encoding",
				details,
				nil,
			)
		}
		prevHash := header.PrevHash()
		if subtle.ConstantTimeCompare(predecessorHash[:], prevHash[:]) != 1 {
			return common.NewValidationError(
				common.ValidationErrorTypeConfiguration,
				"Dijkstra Leios header state returned a header that is not the predecessor",
				map[string]any{
					"prev_hash":        prevHash.String(),
					"predecessor_hash": predecessorHash.String(),
				},
				nil,
			)
		}
	}
	if err := dijkstra.ValidateLeiosCertificateTiming(
		header,
		context.Predecessor,
		pparams,
		context.SlotLength,
	); err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"invalid Dijkstra Leios certificate timing",
			details,
			err,
		)
	}
	return nil
}

// inlinedCertRb returns block as a CertRB that carries its EB's transactions,
// if config allows such blocks (node-to-client only).
func inlinedCertRb(
	block Block,
	config common.VerifyConfig,
) (*dijkstra.DijkstraBlock, bool) {
	if !config.AllowCertifiedBlockInlinedTransactions {
		return nil, false
	}
	dijkstraBlock, ok := block.(*dijkstra.DijkstraBlock)
	if !ok || !dijkstraBlock.HasInlinedCertifiedTransactions() {
		return nil, false
	}
	return dijkstraBlock, true
}

// inlinedCertRbOnChainBody returns the body the header signs for a CertRB that
// carries its EB's transactions: the body without them. For any other block
// it returns nil, as the body in the block's own CBOR is the signed one.
func inlinedCertRbOnChainBody(
	block Block,
	config common.VerifyConfig,
) ([]byte, error) {
	certRb, ok := inlinedCertRb(block, config)
	if !ok {
		return nil, nil
	}
	return certRb.OnChainBlockBodyCbor()
}

// blockBodySize returns the size of the block body the header signs:
// onChainBody when set, otherwise the body in rawCbor.
func blockBodySize(rawCbor, onChainBody []byte) (uint64, error) {
	if onChainBody != nil {
		return uint64(len(onChainBody)), nil
	}
	return common.BlockBodySizeFromCbor(rawCbor)
}

// leiosAnnouncingSlot returns the slot of the block before a CertRB, which is
// the RB that announced the CertRB's EB. The EB's transactions are validated
// at that slot: they are applied right after the announcing RB, and the
// ledger only ticks forward to the CertRB's slot once they have been applied.
func leiosAnnouncingSlot(
	header *dijkstra.DijkstraBlockHeader,
	ledgerState common.LedgerState,
) (uint64, error) {
	state, ok := common.UnwrapLedgerState(ledgerState).(common.DijkstraLeiosHeaderState)
	if !ok {
		return 0, errors.New(
			"ledger state does not provide the Dijkstra Leios header state",
		)
	}
	context, err := state.DijkstraLeiosHeaderContext(header)
	if err != nil {
		return 0, fmt.Errorf("resolve Dijkstra Leios header state: %w", err)
	}
	if predecessor, typed := context.Predecessor.(*dijkstra.DijkstraBlockHeader); context.Predecessor == nil ||
		(typed && predecessor == nil) {
		return 0, errors.New("CertRB has no announcing block")
	}
	return context.Predecessor.SlotNumber(), nil
}

// validateDijkstraBlockCertificatesWith validates a Dijkstra block's
// certificates. When allowInlined is set, it accepts a CertRB carrying its
// EB's transactions, as sent over node-to-client.
func validateDijkstraBlockCertificatesWith(
	block Block,
	protocolParameters common.ProtocolParameters,
	ledgerState common.LedgerState,
	allowInlined bool,
) error {
	dijkstraBlock, ok := block.(*dijkstra.DijkstraBlock)
	if !ok {
		return nil
	}
	if dijkstraBlock.BlockHeader != nil &&
		len(dijkstraBlock.BlockHeader.LeiosHeaderExtension) > 0 {
		if _, ok := dijkstraBlock.BlockHeader.LeiosCertified(); !ok {
			return common.NewValidationError(
				common.ValidationErrorTypeProtocol,
				"invalid Dijkstra Leios certified flag in block header",
				nil,
				nil,
			)
		}
	}
	validateBody := dijkstra.ValidateLeiosBlockBody
	if allowInlined {
		validateBody = dijkstra.ValidateLeiosBlockBodyNodeToClient
	}
	if err := validateBody(dijkstraBlock); err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"invalid Dijkstra block body",
			nil,
			err,
		)
	}
	hasCertificate := dijkstraBlock.BlockBody.LeiosCertificate != nil
	if !hasCertificate {
		return nil
	}
	pparams, ok := protocolParameters.(*dijkstra.DijkstraProtocolParameters)
	if !ok {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"Dijkstra Leios certificate validation requires "+
				"Dijkstra protocol parameters",
			map[string]any{
				"has_protocol_parameters": protocolParameters != nil,
				"block_era":               dijkstra.EraNameDijkstra,
			},
			nil,
		)
	}
	if pparams.LeiosCommitteeSize == 0 {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"Dijkstra Leios certificate validation requires a non-zero committee size",
			map[string]any{"committee_size": pparams.LeiosCommitteeSize},
			nil,
		)
	}
	if pparams.LeiosQuorumStakeThreshold == nil ||
		pparams.LeiosQuorumStakeThreshold.Rat == nil {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"Dijkstra Leios certificate validation requires a quorum threshold",
			nil,
			nil,
		)
	}
	// The exact bitfield length depends on the seated committee, which can
	// be smaller than LeiosCommitteeSize, so only its upper bound is checked
	// before the committee is looked up.
	if err := validateLeiosCertificateShape(
		dijkstraBlock.BlockBody.LeiosCertificate,
		pparams.LeiosCommitteeSize,
	); err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"invalid Dijkstra Leios certificate",
			map[string]any{
				"committee_size": pparams.LeiosCommitteeSize,
			},
			err,
		)
	}
	state, ok := common.UnwrapLedgerState(ledgerState).(common.DijkstraLeiosCertificateState)
	if !ok {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"Dijkstra Leios certificate validation requires committee state",
			map[string]any{"has_ledger_state": ledgerState != nil},
			nil,
		)
	}
	context, err := state.DijkstraLeiosCertificateContext(
		dijkstraBlock.Header(),
	)
	if err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"failed to resolve Dijkstra Leios certificate state",
			nil,
			err,
		)
	}
	keyAge, err := state.DijkstraLeiosKeyAgeContext(dijkstraBlock.Header())
	if err != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"failed to resolve Dijkstra Leios voting key age",
			nil,
			err,
		)
	}
	context.KeyAge = keyAge
	if err := leios.VerifyDijkstraCertificateForMessage(
		dijkstraBlock.BlockBody.LeiosCertificate.Signers,
		dijkstraBlock.BlockBody.LeiosCertificate.AggregatedSignature,
		pparams.LeiosCommitteeSize,
		pparams.LeiosQuorumStakeThreshold.Rat,
		context,
		common.DijkstraBlsProofDomainFor(ledgerState),
		common.DijkstraLeiosCertificateMessageFor(ledgerState),
	); err != nil {
		var configErr *common.ValidationError
		if errors.As(err, &configErr) &&
			configErr.Type == common.ValidationErrorTypeConfiguration {
			return err
		}
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"invalid Dijkstra Leios certificate",
			map[string]any{"committee_size": pparams.LeiosCommitteeSize},
			err,
		)
	}
	return nil
}

// validateLeiosCertificateShape checks what a certificate's shape allows
// without the committee: the signature size, and a signer bitfield no longer
// than a committee of committeeSize seats needs.
func validateLeiosCertificateShape(
	cert *dijkstra.DijkstraLeiosCertificate,
	committeeSize uint16,
) error {
	if err := common.ValidateLeiosSignature(
		"DijkstraLeiosCertificate: AggregatedSignature",
		cert.AggregatedSignature,
	); err != nil {
		return fmt.Errorf(
			"validateLeiosCertificateShape: common validate leios signature: %w",
			err,
		)
	}
	maxSize := common.LeiosSignerBitfieldSize(uint64(committeeSize))
	if uint64(len(cert.Signers)) > maxSize {
		return fmt.Errorf(
			"leios signer bitfield of %d bytes exceeds %d for committee size %d",
			len(cert.Signers),
			maxSize,
			committeeSize,
		)
	}
	return nil
}

func eraOrder(era common.Era) (int, bool) {
	switch era {
	case byron.EraByron:
		return 0, true
	case shelley.EraShelley:
		return 1, true
	case allegra.EraAllegra:
		return 2, true
	case mary.EraMary:
		return 3, true
	case alonzo.EraAlonzo:
		return 4, true
	case babbage.EraBabbage:
		return 5, true
	case conway.EraConway:
		return 6, true
	case dijkstra.EraDijkstra:
		return 7, true
	default:
		return 0, false
	}
}

// DetermineBlockType determines a block type only when the header has a shape
// unique to one era. Shared Shelley-like and Babbage-like shapes return
// ErrAmbiguousBlockType because the producer protocol major is not an era
// discriminator.
func DetermineBlockType(headerCbor []byte) (uint, error) {
	var header any
	if _, err := cbor.Decode(headerCbor, &header); err != nil {
		return 0, fmt.Errorf("decode header error: %w", err)
	}
	h, ok := header.([]any)
	if !ok || len(h) != 2 {
		return 0, errors.New("invalid header structure")
	}
	body, ok := h[0].([]any)
	if !ok {
		return 0, errors.New("invalid header body")
	}
	lenBody := len(body)
	switch lenBody {
	case HeaderBodyLengthShelleyLike:
		protoMajor, ok := body[13].(uint64)
		if !ok {
			return 0, errors.New("invalid proto major")
		}
		return 0, &AmbiguousBlockTypeError{
			HeaderBodyLength: lenBody,
			ProtocolMajor:    protoMajor,
		}
	case HeaderBodyLengthBabbageLike:
		protoMajor, err := praosHeaderProtoMajor(body)
		if err != nil {
			return 0, fmt.Errorf(
				"DetermineBlockType: praos header proto major: %w",
				err,
			)
		}
		return 0, &AmbiguousBlockTypeError{
			HeaderBodyLength: lenBody,
			ProtocolMajor:    protoMajor,
		}
	case HeaderBodyLengthDijkstraLeiosLike:
		// Only Dijkstra has this shape, so the shape decides the era. The
		// major is the issuer's highest supported version, not the era's:
		// Dijkstra's BBODY rule requires it to be at least the ledger's
		// current major, with no ceiling beyond its uint .size 4 encoding.
		// A producer ready for the next hard fork announces a major above
		// Dijkstra's range, and a pre-Dijkstra major is no valid block.
		protoMajor, err := praosHeaderProtoMajor(body)
		if err != nil {
			return 0, fmt.Errorf(
				"DetermineBlockType: praos header proto major: %w",
				err,
			)
		}
		if protoMajor < dijkstra.MinProtocolVersionDijkstra ||
			protoMajor > math.MaxUint32 {
			return 0, fmt.Errorf(
				"unknown proto major %d for 12-field header",
				protoMajor,
			)
		}
		return BlockTypeDijkstra, nil
	default:
		return 0, fmt.Errorf("unknown header body length %d", lenBody)
	}
}

// praosHeaderProtoMajor reads the major version at offset 9 of a Praos header
// body: protocol_version through Conway, header_version_info in Dijkstra.
func praosHeaderProtoMajor(body []any) (uint64, error) {
	if len(body) <= 9 {
		return 0, errors.New("header body too short for proto version field")
	}
	protoVersion, ok := body[9].([]any)
	if !ok || len(protoVersion) < 1 {
		return 0, errors.New("invalid proto version")
	}
	protoMajor, ok := protoVersion[0].(uint64)
	if !ok {
		return 0, errors.New("invalid proto major")
	}
	return protoMajor, nil
}

// extractOriginalBodyCbor returns the original CBOR bytes for the block
// header body. Each body type stores its raw CBOR at decode time via
// DecodeStoreCbor, so we just retrieve it here. This is critical for KES
// signature verification because the signature is computed over the original
// CBOR encoding, not a re-encoded version.
func extractOriginalBodyCbor(header BlockHeader) ([]byte, error) {
	switch h := header.(type) {
	case *shelley.ShelleyBlockHeader:
		return h.Body.Cbor(), nil
	case *allegra.AllegraBlockHeader:
		return h.Body.Cbor(), nil
	case *mary.MaryBlockHeader:
		return h.Body.Cbor(), nil
	case *alonzo.AlonzoBlockHeader:
		return h.Body.Cbor(), nil
	case *babbage.BabbageBlockHeader:
		return h.Body.Cbor(), nil
	case *conway.ConwayBlockHeader:
		return h.Body.Cbor(), nil
	case *dijkstra.DijkstraBlockHeader:
		return h.Body.Cbor(), nil
	default:
		return nil, fmt.Errorf(
			"unsupported header type for body CBOR extraction: %T",
			header,
		)
	}
}

// headerPoolKeyHash returns the pool that issued header: the hash of the
// issuer verification key, or the issuer field itself in the operational
// certificate reuse form, where a header may carry no key.
func headerPoolKeyHash(header BlockHeader) (common.Blake2b224, error) {
	switch h := header.(type) {
	case *babbage.BabbageBlockHeader:
		return h.Body.PoolKeyHash(), nil
	case *conway.ConwayBlockHeader:
		return h.Body.PoolKeyHash(), nil
	case *dijkstra.DijkstraBlockHeader:
		return h.Body.PoolKeyHash(), nil
	}
	issuerVkey, _, err := extractHeaderFields(header)
	if err != nil {
		return common.Blake2b224{}, err
	}
	return common.Blake2b224Hash(issuerVkey), nil
}

func extractHeaderFields(
	header BlockHeader,
) (issuerVkey, vrfKey []byte, err error) {
	switch h := header.(type) {
	case *shelley.ShelleyBlockHeader:
		return h.Body.IssuerVkey[:], h.Body.VrfKey, nil
	case *allegra.AllegraBlockHeader:
		return h.Body.IssuerVkey[:], h.Body.VrfKey, nil
	case *mary.MaryBlockHeader:
		return h.Body.IssuerVkey[:], h.Body.VrfKey, nil
	case *alonzo.AlonzoBlockHeader:
		return h.Body.IssuerVkey[:], h.Body.VrfKey, nil
	case *babbage.BabbageBlockHeader:
		return h.Body.IssuerVkeyBytes(), h.Body.VrfKey, nil
	case *conway.ConwayBlockHeader:
		return h.Body.IssuerVkeyBytes(), h.Body.VrfKey, nil
	case *dijkstra.DijkstraBlockHeader:
		return h.Body.IssuerVkeyBytes(), h.Body.VrfKey, nil
	default:
		return nil, nil, common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"unsupported block type for stake pool validation",
			map[string]any{
				"block_type":   fmt.Sprintf("%T", header),
				"slot":         header.SlotNumber(),
				"block_number": header.BlockNumber(),
			},
			nil,
		)
	}
}

// blockLevelLimits extracts the block-wide maximum body size, maximum
// header size, and (for Alonzo+) maximum execution-unit budget from the
// era-specific protocol parameters. There is no shared getter across eras
// for these fields (each era owns its own concrete ProtocolParameters
// struct), so this mirrors the same type-assertion pattern the era's own
// UtxoValidateMaxTxSizeUtxo/UtxoValidateExUnitsTooBigUtxo per-transaction
// rules use. allegra.AllegraProtocolParameters is a type alias for
// shelley.ShelleyProtocolParameters, so it is covered by the Shelley case.
//
// ProtocolParameters is a public single-method interface, so callers may
// pass an implementation that isn't one of the era's concrete pparams
// structs (e.g. a mock or custom type). This fails closed: an unrecognized
// type returns an error rather than silently disabling block-wide limit
// enforcement, matching the per-era per-transaction rules' own
// "pparams are not the expected type" convention. Callers that legitimately
// don't want block-limit enforcement (e.g. because they pass a mock
// ProtocolParameters unrelated to block limits) must opt out explicitly via
// VerifyConfig.SkipBlockLimitsValidation rather than relying on an
// unrecognized type to silently disable the check.
func blockLevelLimits(
	pp common.ProtocolParameters,
) (
	maxBodySize, maxHeaderSize uint64,
	maxExUnits common.ExUnits,
	hasMaxExUnits bool,
	err error,
) {
	switch p := pp.(type) {
	case *shelley.ShelleyProtocolParameters:
		return uint64(p.MaxBlockBodySize),
			uint64(p.MaxBlockHeaderSize),
			common.ExUnits{},
			false,
			nil
	case *mary.MaryProtocolParameters:
		return uint64(p.MaxBlockBodySize),
			uint64(p.MaxBlockHeaderSize),
			common.ExUnits{},
			false,
			nil
	case *alonzo.AlonzoProtocolParameters:
		return uint64(p.MaxBlockBodySize),
			uint64(p.MaxBlockHeaderSize),
			p.MaxBlockExUnits,
			true,
			nil
	case *babbage.BabbageProtocolParameters:
		return uint64(p.MaxBlockBodySize),
			uint64(p.MaxBlockHeaderSize),
			p.MaxBlockExUnits,
			true,
			nil
	case *conway.ConwayProtocolParameters:
		return uint64(p.MaxBlockBodySize),
			uint64(p.MaxBlockHeaderSize),
			p.MaxBlockExUnits,
			true,
			nil
	case *dijkstra.DijkstraProtocolParameters:
		return uint64(p.MaxBlockBodySize),
			uint64(p.MaxBlockHeaderSize),
			p.MaxBlockExUnits,
			true,
			nil
	default:
		return 0, 0, common.ExUnits{}, false, fmt.Errorf(
			"unsupported protocol parameters type %T for block-limit validation",
			pp,
		)
	}
}

// leiosClosureExUnitsOverLimit sums the ExUnits of a CertRB's EB transactions
// and reports if they exceed maxEndorserBlockExUnits. A zero limit counts as
// unset, so it never reports. If the sum fails, it reports false; the
// per-transaction rules catch bad redeemers.
func leiosClosureExUnitsOverLimit(
	block *dijkstra.DijkstraBlock,
	pparams *dijkstra.DijkstraProtocolParameters,
) (common.ExUnits, bool) {
	if pparams.MaxEndorserBlockExUnits == (common.ExUnits{}) {
		return common.ExUnits{}, false
	}
	total, err := sumBlockExUnits(block.Transactions())
	if err != nil {
		return common.ExUnits{}, false
	}
	limit := pparams.MaxEndorserBlockExUnits
	return total, total.Memory > limit.Memory || total.Steps > limit.Steps
}

// sumBlockExUnits sums the ExUnits (memory, steps) across every redeemer in
// every transaction level in the block. This reuses the same
// TransactionWitnessRedeemers mechanism that each era's per-transaction
// UtxoValidateExUnitsTooBigUtxo rule sums over, so the block-wide total is
// computed from the same source of truth as the per-transaction check.
func sumBlockExUnits(txs []common.Transaction) (common.ExUnits, error) {
	var totalMemory, totalSteps int64
	for _, tx := range txs {
		subtransactionWitnessSets := common.SubTransactionWitnessSetsFromTransaction(
			tx,
		)
		for i := 0; i <= len(subtransactionWitnessSets); i++ {
			var witnesses common.TransactionWitnessSet
			if i == 0 {
				witnesses = tx.Witnesses()
			} else {
				witnesses = subtransactionWitnessSets[i-1]
			}
			if witnesses == nil {
				continue
			}
			redeemers := witnesses.Redeemers()
			if redeemers == nil {
				continue
			}
			for _, value := range redeemers.Iter() {
				// Execution units are non-negative by protocol definition even
				// though ExUnits stores them as signed int64. Reject a negative
				// Memory or Steps before it is added to the running total: a
				// malformed redeemer with a negative value would otherwise
				// reduce the block-wide sum and could mask a budget that
				// actually exceeds ppMaxBlockExUnits.
				if value.ExUnits.Memory < 0 {
					return common.ExUnits{}, fmt.Errorf(
						"negative execution-unit memory in redeemer: %d",
						value.ExUnits.Memory,
					)
				}
				if value.ExUnits.Steps < 0 {
					return common.ExUnits{}, fmt.Errorf(
						"negative execution-unit steps in redeemer: %d",
						value.ExUnits.Steps,
					)
				}
				var ok bool
				totalMemory, ok = common.AddInt64Checked(
					totalMemory,
					value.ExUnits.Memory,
				)
				if !ok {
					return common.ExUnits{}, errors.New(
						"block total execution-unit memory overflow",
					)
				}
				totalSteps, ok = common.AddInt64Checked(
					totalSteps,
					value.ExUnits.Steps,
				)
				if !ok {
					return common.ExUnits{}, errors.New(
						"block total execution-unit steps overflow",
					)
				}
			}
		}
	}
	return common.ExUnits{Memory: totalMemory, Steps: totalSteps}, nil
}

// verifyPQVrf verifies a LaV certificate against the key object. A TPraos
// header, which also carries an ECVRF nonce certificate, is rejected.
func verifyPQVrf(
	cfg *pqcrypto.Config,
	isTPraos bool,
	vrfKey []byte,
	result common.VrfResult,
	msg []byte,
) (bool, error) {
	if isTPraos {
		return false, fmt.Errorf(
			"TPraos header: %w", pqcrypto.ErrLegacyRejected,
		)
	}
	if !isPQVrfCertificate(vrfKey, result) {
		return false, fmt.Errorf(
			"VRF certificate is not a LaV object: %w",
			pqcrypto.ErrLegacyRejected,
		)
	}
	return cfg.VRFParams().Verify(vrfKey, msg, result.Output, result.Proof)
}

func isPQVrfCertificate(vrfKey []byte, result common.VrfResult) bool {
	key, err := pqcrypto.DecodeAs(vrfKey, pqcrypto.KindPublicKey)
	if err != nil || key.Alg != pqcrypto.AlgLaV128FS {
		return false
	}
	proof, err := pqcrypto.DecodeAs(result.Proof, pqcrypto.KindVRFProof)
	return err == nil && proof.Alg == pqcrypto.AlgLaV128FS &&
		len(result.Output) == pqcrypto.VRFOutputSize
}

func verifyNonceVrf(
	result common.VrfResult,
	vrfKey []byte,
	slot uint64,
	eta0 common.Nonce,
) error {
	message, err := vrf.MkSeedTPraosFromNonce(slot, eta0, vrf.SeedEta())
	if err != nil {
		return fmt.Errorf("construct nonce VRF input: %w", err)
	}
	valid, err := vrf.Verify(vrfKey, result.Proof, result.Output, message)
	if err != nil {
		return fmt.Errorf("verify nonce VRF proof: %w", err)
	}
	if !valid {
		return errors.New("nonce VRF output mismatch")
	}
	return nil
}

// verifyBlockTransactions validates txs in order, each against ls plus the
// effects of the transactions before it, and returns the index of the first
// transaction that fails.
func verifyBlockTransactions(
	txs []common.Transaction,
	slot uint64,
	ls common.LedgerState,
	pp common.ProtocolParameters,
	rules []common.UtxoValidationRuleFunc,
) (int, error) {
	blockState := common.NewBlockLedgerStateAt(ls, slot)
	for idx, tx := range txs {
		err := common.VerifyTransaction(tx, slot, blockState, pp, rules)
		if err != nil {
			return idx, fmt.Errorf(
				"verifyBlockTransactions: common verify transaction: %w",
				err,
			)
		}
		if err := blockState.ApplyTransaction(tx, pp); err != nil {
			return idx, fmt.Errorf("apply transaction: %w", err)
		}
	}
	return 0, nil
}

// VerifyBlock performs block-local structural, cryptographic, and ledger
// validation. It checks data available from the block and supplied verification
// config, including body hash, leader and nonce VRF proofs, the operational
// certificate's cold-key signature, KES signature, transactions, and optional
// issuer membership in the active leader distribution.
//
// The header's KES period must lie in [c0, c0+config.MaxKesEvolutions), where
// c0 is the operational certificate's start period. MaxKesEvolutions is
// required: when it is zero and config.SkipKesEvolutionsValidation is false,
// VerifyBlock returns a configuration error.
//
// Transaction validation requires config.LedgerState to be the ledger state
// before this block: the state after the previous block, with no transaction
// of this block applied. VerifyBlock validates each transaction against that
// state plus the effects of the block's earlier transactions (see
// common.BlockLedgerState); a phase-2-invalid transaction contributes only
// its collateral. It never writes to config.LedgerState, so the caller
// applies the block itself once it is accepted.
//
// For a Shelley-through-Alonzo block, unless config.SkipStakePoolValidation is
// set, VerifyBlock classifies the slot with config.TPraosOverlay, using its
// ActiveSlotCoeff: an active overlay slot admits only the scheduled genesis
// delegate and its VRF key, and a non-active overlay slot admits no block.
//
// VerifyBlock is not full chain-context consensus validation. It does not
// receive the previous header, active stake distribution, or operational
// certificate sequence state, so callers must combine it with chain-state
// validation before using a block as a production consensus decision.
func VerifyBlock(
	block Block,
	eta0Hex string,
	slotsPerKesPeriod uint64,
	config common.VerifyConfig,
) (bool, string, uint64, uint64, error) {
	return verifyBlock(block, eta0Hex, slotsPerKesPeriod, config, false)
}

// VerifyBlockLocal checks body integrity and the header cryptography that does
// not require chain state or protocol parameters. Byron blocks have no Praos
// VRF or KES evidence, so their local check validates the body proof; their
// OBFT/PBFT signature and delegation rules remain chain-context checks.
// Success does not certify transaction validity, block limits, pool
// registration, certificates, or the Dijkstra header rules that depend on
// protocol parameters.
func VerifyBlockLocal(
	block Block,
	eta0Hex string,
	slotsPerKesPeriod uint64,
) (bool, string, uint64, uint64, error) {
	return verifyBlock(block, eta0Hex, slotsPerKesPeriod,
		common.VerifyConfig{}, true)
}

// VerifyBlockLocalNodeToClient is VerifyBlockLocal for a block received over
// node-to-client, where a CertRB carries its EB's transactions (see
// common.VerifyConfig.AllowCertifiedBlockInlinedTransactions).
func VerifyBlockLocalNodeToClient(
	block Block,
	eta0Hex string,
	slotsPerKesPeriod uint64,
) (bool, string, uint64, uint64, error) {
	return verifyBlock(block, eta0Hex, slotsPerKesPeriod,
		common.VerifyConfig{AllowCertifiedBlockInlinedTransactions: true}, true)
}

func verifyBlock(
	block Block,
	eta0Hex string,
	slotsPerKesPeriod uint64,
	config common.VerifyConfig,
	localOnly bool,
) (bool, string, uint64, uint64, error) {
	vrfHex := ""
	if localOnly {
		switch block.(type) {
		case *byron.ByronMainBlock, *byron.ByronEpochBoundaryBlock:
			return verifyByronBlockLocal(block)
		}
	}

	// Decode eta0
	eta0, err := hex.DecodeString(eta0Hex)
	if err != nil {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"invalid eta0 parameter",
			map[string]any{
				"eta0_hex": eta0Hex,
			},
			err,
		)
	}

	// Get header
	header := block.Header()

	// Extract slot and block number from header
	slot := header.SlotNumber()
	blockNo := header.BlockNumber()
	era := header.Era()

	// VRF verification
	var vrfValid bool
	var kesValid bool
	var vrfResult common.VrfResult
	var nonceVrfResult common.VrfResult
	var vrfKey []byte
	var isTPraos bool
	switch h := block.Header().(type) {
	case *shelley.ShelleyBlockHeader:
		nonceVrfResult = h.Body.NonceVrf
		vrfResult = h.Body.LeaderVrf
		vrfKey = h.Body.VrfKey
		isTPraos = true
	case *allegra.AllegraBlockHeader:
		nonceVrfResult = h.Body.NonceVrf
		vrfResult = h.Body.LeaderVrf
		vrfKey = h.Body.VrfKey
		isTPraos = true
	case *mary.MaryBlockHeader:
		nonceVrfResult = h.Body.NonceVrf
		vrfResult = h.Body.LeaderVrf
		vrfKey = h.Body.VrfKey
		isTPraos = true
	case *alonzo.AlonzoBlockHeader:
		nonceVrfResult = h.Body.NonceVrf
		vrfResult = h.Body.LeaderVrf
		vrfKey = h.Body.VrfKey
		isTPraos = true
	case *babbage.BabbageBlockHeader:
		vrfResult = h.Body.VrfResult
		vrfKey = h.Body.VrfKey
	case *conway.ConwayBlockHeader:
		vrfResult = h.Body.VrfResult
		vrfKey = h.Body.VrfKey
	case *dijkstra.DijkstraBlockHeader:
		vrfResult = h.Body.VrfResult
		vrfKey = h.Body.VrfKey
	default:
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"unsupported block type for VRF verification",
			map[string]any{
				"block_type":   fmt.Sprintf("%T", block.Header()),
				"slot":         slot,
				"block_number": blockNo,
				"era":          era,
			},
			nil,
		)
	}

	// Verify VRF
	if slot > math.MaxInt64 {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"slot value exceeds maximum int64 value",
			map[string]any{
				"slot":         slot,
				"block_number": blockNo,
				"era":          era,
				"max_int64":    int64(math.MaxInt64), // int64 for 32-bit build
			},
			nil,
		)
	}
	// TPraos (Shelley-Alonzo) and CPraos (Babbage+) use different VRF
	// input constructions. TPraos applies an additional XOR with a seed
	// constant derived from mkNonceFromNumber. CPraos uses the raw
	// blake2b-256(slot || nonce) without any XOR step.
	//
	// For verifying the LeaderVrf (bheaderL), use seedL = mkNonceFromNumber(1).
	// For verifying the NonceVrf (bheaderEta), use seedEta = mkNonceFromNumber(0).
	// Verify the LeaderVrf here and the NonceVrf below.
	//
	// Ref: Cardano.Protocol.TPraos.Rules.Overlay.vrfChecks (TPraos)
	// Ref: Ouroboros.Consensus.Protocol.Praos.VRF.mkInputVRF (CPraos)
	if len(eta0) != 32 {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"eta0 must be exactly 32 bytes",
			map[string]any{
				"eta0_hex":     eta0Hex,
				"actual_len":   len(eta0),
				"expected_len": 32,
			},
			nil,
		)
	}
	// The 32-byte eta0 has no spelling for NeutralNonce.
	eta0Nonce := common.Nonce{Type: common.NonceTypeNonce}
	copy(eta0Nonce.Value[:], eta0)
	var vrfMsg []byte
	if isTPraos {
		vrfMsg, err = vrf.MkSeedTPraosFromNonce(slot, eta0Nonce, vrf.SeedL())
	} else {
		vrfMsg, err = vrf.MkInputVrfFromNonce(slot, eta0Nonce)
	}
	if err != nil {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"invalid VRF input parameters",
			map[string]any{
				"slot":         slot,
				"block_number": blockNo,
				"era":          era,
			},
			err,
		)
	}
	if config.VRFFree {
		// The leader schedule is public, so the header has no VRF
		// certificate. Exactly one representation is valid: an attached
		// certificate would be bytes the leader can choose freely.
		if isTPraos {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeVRF,
				"VRF-free validation requires a Praos header",
				map[string]any{"slot": slot, "block_number": blockNo},
				nil,
			)
		}
		if len(vrfKey) != 0 || len(vrfResult.Output) != 0 ||
			len(vrfResult.Proof) != 0 {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeVRF,
				"VRF-free header carries a VRF certificate",
				map[string]any{
					"slot":           slot,
					"block_number":   blockNo,
					"vrf_key_len":    len(vrfKey),
					"vrf_proof_len":  len(vrfResult.Proof),
					"vrf_output_len": len(vrfResult.Output),
				},
				nil,
			)
		}
		vrfValid = true
	} else if config.PQ.Active() {
		vrfValid, err = verifyPQVrf(
			config.PQ, isTPraos, vrfKey, vrfResult, vrfMsg,
		)
	} else {
		if pqcrypto.IsObject(vrfKey) || pqcrypto.IsObject(vrfResult.Proof) ||
			len(vrfResult.Output) == pqcrypto.VRFOutputSize {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeVRF,
				"post-quantum VRF rejected: not enabled on this network",
				map[string]any{"slot": slot, "block_number": blockNo},
				pqcrypto.ErrNotEnabled,
			)
		}
		vrfValid, err = vrf.Verify(
			vrfKey,
			vrfResult.Proof,
			vrfResult.Output,
			vrfMsg,
		)
	}
	if err != nil {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeVRF,
			"VRF verification failed",
			map[string]any{
				"slot":           slot,
				"block_number":   blockNo,
				"era":            era,
				"vrf_key_len":    len(vrfKey),
				"vrf_proof_len":  len(vrfResult.Proof),
				"vrf_output_len": len(vrfResult.Output),
			},
			err,
		)
	}

	if !vrfValid {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeVRF,
			"VRF output mismatch",
			map[string]any{
				"slot":           slot,
				"block_number":   blockNo,
				"era":            era,
				"vrf_output_len": len(vrfResult.Output),
				"vrf_proof_len":  len(vrfResult.Proof),
			},
			nil,
		)
	}
	if isTPraos {
		if err := verifyNonceVrf(
			nonceVrfResult,
			vrfKey,
			slot,
			eta0Nonce,
		); err != nil {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeVRF,
				"nonce VRF verification failed",
				map[string]any{
					"slot":             slot,
					"block_number":     blockNo,
					"era":              era,
					"nonce_vrf_len":    len(nonceVrfResult.Proof),
					"nonce_output_len": len(nonceVrfResult.Output),
				},
				err,
			)
		}
	}

	vrfHex = hex.EncodeToString(vrfResult.Output)

	// KES verification
	// Extract the original body CBOR from the stored header CBOR.
	// The header is encoded as [body, signature] in CBOR. We must use
	// the original body bytes (not re-encoded) because the KES signature
	// is computed over the exact original CBOR encoding.
	bodyCbor, err := extractOriginalBodyCbor(block.Header())
	if err != nil {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"failed to extract header body CBOR for KES verification",
			map[string]any{
				"slot":         slot,
				"block_number": blockNo,
				"era":          era,
			},
			err,
		)
	}
	if len(bodyCbor) == 0 {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"empty body CBOR from extractOriginalBodyCbor",
			map[string]any{
				"slot":         slot,
				"block_number": blockNo,
				"era":          era,
			},
			nil,
		)
	}
	// Operational certificate cold-key signature, before the KES check that
	// depends on it. The KES signature is verified against the hot vkey the
	// header itself carries, so on its own it proves only that whoever wrote
	// the header holds the matching KES secret -- not that the pool named by
	// IssuerVkey ever authorized that hot key. Without this check a header
	// naming a real pool, carrying an attacker's hot vkey and re-signed with
	// the attacker's KES key, passes every other test in VerifyBlock.
	//
	// The issuer vkey is the cold verification key: a registered pool's pool
	// id is the Blake2b-224 hash of exactly that key, so verifying against
	// header.IssuerVkey is verifying against the registered cold key.
	//
	// Counter monotonicity is not checked here: it needs the pool's last-seen
	// counter, which VerifyBlock does not receive. The max-KES-evolutions
	// bound below comes from config instead.
	//
	opCert, err := ExtractOpCertFromHeader(block.Header())
	if err != nil {
		return false, "", 0, 0, fmt.Errorf(
			"verifyBlock: extract op cert from header: %w",
			err,
		)
	}
	if opCert != nil && (opCert.Compact || config.PQ.OpCertReuseActive()) {
		poolKeyHash, err := headerPoolKeyHash(block.Header())
		if err != nil {
			return false, "", 0, 0, err
		}
		introduced, err := VerifyOpCertAuth(opCert, poolKeyHash, config.PQ)
		if err == nil && !introduced {
			// A reused certificate is authorized only by an ancestor on the
			// same chain, which only the caller can look up.
			if config.LookupIntroducedOpCert == nil {
				err = errors.New(
					"reused operational certificate has no ancestor lookup",
				)
			} else if !config.LookupIntroducedOpCert(
				poolKeyHash,
				opCert.KesVkey,
				opCert.IssueNumber,
				opCert.KesPeriod,
			) {
				err = errors.New(
					"no ancestor introduced the reused operational certificate",
				)
			}
		}
		if err != nil {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeOpCert,
				"operational certificate authorization invalid",
				map[string]any{
					"slot":              slot,
					"block_number":      blockNo,
					"era":               era,
					"opcert_counter":    opCert.IssueNumber,
					"opcert_kes_period": opCert.KesPeriod,
				},
				err,
			)
		}
	} else if opCert != nil {
		issuerVkey, _, err := extractHeaderFields(block.Header())
		if err != nil {
			return false, "", 0, 0, fmt.Errorf(
				"verifyBlock: extract header fields: %w",
				err,
			)
		}
		if err := VerifyOpCertSignatureWithConfig(
			opCert, issuerVkey, config.PQ,
		); err != nil {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeOpCert,
				"operational certificate cold signature invalid",
				map[string]any{
					"slot":               slot,
					"block_number":       blockNo,
					"era":                era,
					"opcert_counter":     opCert.IssueNumber,
					"opcert_kes_period":  opCert.KesPeriod,
					"issuer_vkey_len":    len(issuerVkey),
					"cold_signature_len": len(opCert.ColdSignature),
				},
				err,
			)
		}
	}

	signature, hotVkey, kesPeriod, err := ExtractKesFields(block.Header())
	if err != nil {
		return false, "", 0, 0, fmt.Errorf(
			"verifyBlock: extract kes fields: %w",
			err,
		)
	}

	if !localOnly && !config.SkipKesEvolutionsValidation {
		// kes.VerifySignedKES bounds the evolution only by the key depth, so
		// it accepts evolutions up to 63 where the Shelley genesis limit is
		// lower. The reference rejects kesPeriod >= opcertStart +
		// maxKESEvolutions and any period before the opcert start.
		if config.MaxKesEvolutions == 0 {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeConfiguration,
				"MaxKesEvolutions is required for KES evolution validation",
				map[string]any{
					"slot":         slot,
					"block_number": blockNo,
					"era":          era,
				},
				nil,
			)
		}
		if _, err := ValidateKesPeriod(
			kesPeriod,
			slot,
			slotsPerKesPeriod,
			config.MaxKesEvolutions,
		); err != nil {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeKES,
				"KES period outside operational certificate validity",
				map[string]any{
					"slot":                 slot,
					"block_number":         blockNo,
					"era":                  era,
					"kes_period":           kesPeriod,
					"slots_per_kes_period": slotsPerKesPeriod,
					"max_kes_evolutions":   config.MaxKesEvolutions,
				},
				err,
			)
		}
	}

	kesValid, err = VerifyKesComponentsWithConfig(
		bodyCbor,
		signature,
		hotVkey,
		kesPeriod,
		slot,
		slotsPerKesPeriod,
		config.PQ,
	)
	if err != nil {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeKES,
			"KES verification failed",
			map[string]any{
				"slot":                 slot,
				"block_number":         blockNo,
				"era":                  era,
				"kes_period":           kesPeriod,
				"slots_per_kes_period": slotsPerKesPeriod,
				"hot_vkey_len":         len(hotVkey),
				"signature_len":        len(signature),
				"body_cbor_len":        len(bodyCbor),
			},
			err,
		)
	}
	if !kesValid {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeKES,
			"KES signature invalid",
			map[string]any{
				"slot":         slot,
				"block_number": blockNo,
				"era":          era,
			},
			nil,
		)
	}

	// Verify the signed block body size and body hash for post-Byron blocks.
	// These local integrity checks are independent of protocol-parameter block
	// limits and share the explicit body-integrity validation bypass.
	expectedBodyHash := block.BlockBodyHash()
	if block.Era() != byron.EraByron && !config.SkipBodyHashValidation {
		rawCbor := block.Cbor()
		if len(rawCbor) == 0 {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeConfiguration,
				"block CBOR is required for body size verification",
				map[string]any{
					"slot":         slot,
					"block_number": blockNo,
					"era":          era,
				},
				nil,
			)
		}
		onChainBody, sizeErr := inlinedCertRbOnChainBody(block, config)
		var bodySize uint64
		if sizeErr == nil {
			bodySize, sizeErr = blockBodySize(rawCbor, onChainBody)
		}
		if sizeErr != nil {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeProtocol,
				"failed to calculate block body size",
				map[string]any{
					"slot":         slot,
					"block_number": blockNo,
					"era":          era,
				},
				sizeErr,
			)
		}
		declaredBodySize := block.BlockBodySize()
		if bodySize != declaredBodySize {
			return false, "", 0, 0, common.NewValidationError(
				common.ValidationErrorTypeProtocol,
				"block body size differs from signed header",
				map[string]any{
					"slot":               slot,
					"block_number":       blockNo,
					"era":                era,
					"body_size":          bodySize,
					"declared_body_size": declaredBodySize,
				},
				common.BlockBodySizeMismatchError{
					BlockBodySize:         bodySize,
					DeclaredBlockBodySize: declaredBodySize,
				},
			)
		}
		era := block.Era()
		eraName := era.Name
		if era == dijkstra.EraDijkstra {
			// A Dijkstra (prototype-2026w27) block is [header, block_body];
			// its block_body_hash is blake2b256 over the block_body CBOR, not
			// the pre-Dijkstra concatenation of per-segment hashes.
			var hashErr error
			if onChainBody != nil {
				// The header signs the body without the EB's transactions.
				hashErr = compareDijkstraBlockBodyHash(
					common.Blake2b256Hash(onChainBody),
					expectedBodyHash,
				)
			} else {
				hashErr = validateDijkstraBlockBodyHash(rawCbor, expectedBodyHash)
			}
			if err := hashErr; err != nil {
				return false, "", 0, 0, fmt.Errorf(
					"VerifyBlock: %w",
					err,
				)
			}
		} else {
			minLength := 4
			if eraAtLeast(era, alonzo.EraAlonzo) {
				minLength = 5
			}
			if err := common.ValidateBlockBodyHash(rawCbor, expectedBodyHash, eraName, minLength); err != nil {
				return false, "", 0, 0, fmt.Errorf(
					"VerifyBlock: %w",
					err,
				)
			}
		}
	}
	if localOnly {
		return true, vrfHex, blockNo, slot, nil
	}
	if err := VerifyBlockState(block, config); err != nil {
		return false, "", 0, 0, fmt.Errorf(
			"verifyBlock: verify block state: %w",
			err,
		)
	}
	return true, vrfHex, blockNo, slot, nil
}

// isTPraosEra reports whether era's headers follow TPraos, the eras with a
// decentralization parameter and its overlay schedule.
func isTPraosEra(era common.Era) bool {
	switch era.Id {
	case shelley.EraShelley.Id, allegra.EraAllegra.Id, mary.EraMary.Id,
		alonzo.EraAlonzo.Id:
		return true
	}
	return false
}

// verifyTPraosOverlayIssuer applies the OVERLAY rule's slot classification
// (cardano-ledger Cardano/Protocol/TPraos/Rules/Overlay.hs): a non-active
// overlay slot admits no block, and an active one admits only the scheduled
// genesis delegate with its VRF key, whatever the stake distribution says. It
// reports true when the slot is an overlay slot and the issuer passed, so the
// pool distribution check does not apply.
func verifyTPraosOverlayIssuer(
	schedule *common.TPraosOverlaySchedule,
	slot uint64,
	issuer common.Blake2b224,
	vrfKey []byte,
) (bool, error) {
	if schedule == nil {
		return false, common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"TPraosOverlay is required for TPraos issuer validation",
			map[string]any{"block_slot": slot},
			nil,
		)
	}
	kind, delegation, err := schedule.Classify(slot)
	if err != nil {
		return false, common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"invalid TPraos overlay schedule",
			map[string]any{"block_slot": slot},
			err,
		)
	}
	switch kind {
	case common.OverlaySlotNonActive:
		return false, common.NewValidationError(
			common.ValidationErrorTypeStakePool,
			"block in a non-active overlay slot",
			map[string]any{"block_slot": slot},
			nil,
		)
	case common.OverlaySlotActive:
		if issuer != delegation.DelegateKeyHash {
			return false, common.NewValidationError(
				common.ValidationErrorTypeStakePool,
				"issuer is not the scheduled genesis delegate",
				map[string]any{
					"block_slot": slot,
					"issuer":     issuer.String(),
					"delegate":   delegation.DelegateKeyHash.String(),
				},
				nil,
			)
		}
		vrfKeyHash := common.Blake2b256Hash(vrfKey)
		if vrfKeyHash != delegation.VrfKeyHash {
			return false, common.NewValidationError(
				common.ValidationErrorTypeVRF,
				"VRF key does not match the scheduled genesis delegation",
				map[string]any{
					"block_slot":        slot,
					"block_vrf_hash":    vrfKeyHash.String(),
					"delegate_vrf_hash": delegation.VrfKeyHash.String(),
				},
				nil,
			)
		}
		return true, nil
	case common.OverlaySlotNone:
	}
	return false, nil
}

func verifyByronBlockLocal(
	block Block,
) (bool, string, uint64, uint64, error) {
	var err error
	switch typedBlock := block.(type) {
	case *byron.ByronMainBlock:
		err = typedBlock.ValidateBodyProof()
	case *byron.ByronEpochBoundaryBlock:
		err = typedBlock.ValidateBodyProof()
	default:
		err = fmt.Errorf("unsupported Byron block type %T", block)
	}
	if err != nil {
		return false, "", 0, 0, common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"Byron block body proof validation failed",
			map[string]any{"block_type": fmt.Sprintf("%T", block)},
			err,
		)
	}
	return true, "", block.BlockNumber(), block.SlotNumber(), nil
}

// verifyByronBlockSize enforces ppMaxBlockSize and ppMaxHeaderSize on a Byron
// main block (Cardano.Chain.Block.Validation updateBody and updateHeader).
func verifyByronBlockSize(
	block *byron.ByronMainBlock,
	limits *common.ByronSizeLimits,
	slot, blockNo uint64,
) error {
	blockSize := uint64(len(block.Cbor()))
	var headerSize uint64
	if block.BlockHeader != nil {
		headerSize = uint64(len(block.BlockHeader.Cbor()))
	}
	if blockSize == 0 && headerSize == 0 {
		return nil
	}
	if limits == nil {
		return common.NewValidationError(
			common.ValidationErrorTypeConfiguration,
			"Byron size limits are required for block-wide limits",
			map[string]any{
				"block_slot":   slot,
				"block_number": blockNo,
				"era":          byron.EraByron,
			},
			nil,
		)
	}
	if headerSize > limits.MaxHeaderSize {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"block header size exceeds protocol maximum",
			map[string]any{
				"block_slot":      slot,
				"block_number":    blockNo,
				"era":             byron.EraByron,
				"header_size":     headerSize,
				"max_header_size": limits.MaxHeaderSize,
			},
			common.BlockHeaderSizeTooBigError{
				HeaderSize:         headerSize,
				MaxBlockHeaderSize: limits.MaxHeaderSize,
			},
		)
	}
	if blockSize > limits.MaxBlockSize {
		return common.NewValidationError(
			common.ValidationErrorTypeProtocol,
			"block size exceeds protocol maximum",
			map[string]any{
				"block_slot":     slot,
				"block_number":   blockNo,
				"era":            byron.EraByron,
				"block_size":     blockSize,
				"max_block_size": limits.MaxBlockSize,
			},
			common.BlockSizeTooBigError{
				BlockSize:    blockSize,
				MaxBlockSize: limits.MaxBlockSize,
			},
		)
	}
	return nil
}

// VerifyBlockState checks the Dijkstra header rules, certificates, block
// limits and transactions against current ledger state, and the issuer against
// the active leader distribution supplied by config.LeaderPoolVrfKeyHash. For a
// Shelley-through-Alonzo block the issuer is first checked against
// config.TPraosOverlay: in an overlay slot the schedule decides and the leader
// distribution is not consulted.
// Callers must first verify the same immutable block with VerifyBlockLocal and
// serialize this check with application of preceding blocks.
func VerifyBlockState(block Block, config common.VerifyConfig) error {
	header := block.Header()
	slot := header.SlotNumber()
	blockNo := header.BlockNumber()
	era := header.Era()
	var blockTxs []common.Transaction
	var blockTxsLoaded bool
	// The block is immutable during validation, so each check can use the
	// same assembled transaction view.
	transactions := func() []common.Transaction {
		if !blockTxsLoaded {
			blockTxs = block.Transactions()
			blockTxsLoaded = true
		}
		return blockTxs
	}
	if err := validateDijkstraLeiosHeader(
		block,
		config.ProtocolParameters,
		config.LedgerState,
	); err != nil {
		return fmt.Errorf(
			"VerifyBlockState: validate dijkstra leios header: %w",
			err,
		)
	}
	if err := validateDijkstraBlockCertificatesWith(
		block,
		config.ProtocolParameters,
		config.LedgerState,
		config.AllowCertifiedBlockInlinedTransactions,
	); err != nil {
		return fmt.Errorf(
			"VerifyBlockState: validate dijkstra block certificates with: %w",
			err,
		)
	}
	if err := validateConwayHeaderProtocolVersion(
		block,
		config.ProtocolParameters,
		config.LedgerState,
	); err != nil {
		return fmt.Errorf(
			"VerifyBlockState: validate conway header protocol version: %w",
			err,
		)
	}
	// A CertRB with inlined EB transactions is checked against the RB
	// limits as it is on chain, without those transactions. Its EB's
	// transactions are applied at the announcing RB's slot.
	certRb, isInlinedCertRb := inlinedCertRb(block, config)
	txSlot := slot

	// Verify block-wide execution-unit budget (BBODY: sum of every
	// transaction's ExUnits must not exceed ppMaxBlockExUnits) and the block
	// body/header sizes against ppMaxBlockBodySize/ppMaxBlockHeaderSize (can be
	// skipped via config). Dijkstra header size is the signed body plus raw KES
	// signature, excluding the enclosing array; earlier eras use the exact
	// serialized header CBOR.
	//
	// This is intentionally independent of SkipTransactionValidation: it is
	// a block-local structural/resource check, not a per-transaction UTxO
	// rule, so it needs neither LedgerState nor a full per-transaction pass.
	// It runs before the per-transaction validation loop below so that an
	// oversized or over-budget block is rejected cheaply, without paying
	// the cost of fully validating (and potentially executing Plutus
	// scripts for) every transaction in a block that is doomed regardless.
	// It only runs when there is something to check (at least one
	// transaction, for the ExUnits budget, or the block's raw CBOR is
	// available, for the size checks). ProtocolParameters is required when
	// there is anything to check;
	// blockLevelLimits type-asserts config.ProtocolParameters to the era's
	// concrete pparams struct (there is no shared getter across eras, and
	// no other way to confirm it matches the block's actual era), mirroring
	// the same assumption the per-era rules make. An unrecognized
	// ProtocolParameters implementation is a hard configuration error (see
	// blockLevelLimits); callers who don't want block-limit enforcement must
	// opt out explicitly via config.SkipBlockLimitsValidation.
	if block.Era() != byron.EraByron && !config.SkipBlockLimitsValidation {
		var txs []common.Transaction
		if !isInlinedCertRb {
			txs = transactions()
		}
		rawBlockCbor := block.Cbor()
		headerCbor := header.Cbor()
		if len(txs) > 0 || len(rawBlockCbor) > 0 || len(headerCbor) > 0 ||
			isInlinedCertRb {
			if config.ProtocolParameters == nil {
				return common.NewValidationError(
					common.ValidationErrorTypeConfiguration,
					"protocol parameters are required for block-wide limits",
					map[string]any{
						"block_slot":   slot,
						"block_number": blockNo,
						"era":          era,
					},
					nil,
				)
			}
			maxBodySize, maxHeaderSize, maxExUnits, hasMaxExUnits, limitsErr := blockLevelLimits(
				config.ProtocolParameters,
			)
			if limitsErr != nil {
				return common.NewValidationError(
					common.ValidationErrorTypeConfiguration,
					"unable to determine block-wide limits from protocol parameters",
					map[string]any{
						"block_slot":   slot,
						"block_number": blockNo,
						"era":          era,
					},
					limitsErr,
				)
			}
			// Inlined EB transactions are limited by maxEndorserBlockTxsSize,
			// not the RB limits above.
			if isInlinedCertRb {
				pparams, ok := config.ProtocolParameters.(*dijkstra.DijkstraProtocolParameters)
				if !ok {
					return common.NewValidationError(
						common.ValidationErrorTypeConfiguration,
						"EB transaction size validation requires Dijkstra protocol parameters",
						map[string]any{
							"block_slot":   slot,
							"block_number": blockNo,
							"era":          era,
						},
						nil,
					)
				}
				if err := dijkstra.ValidateLeiosClosureSize(
					certRb,
					pparams,
				); err != nil {
					return common.NewValidationError(
						common.ValidationErrorTypeProtocol,
						"CertRB's inlined EB transactions exceed the protocol maximum",
						map[string]any{
							"block_slot":   slot,
							"block_number": blockNo,
							"era":          era,
						},
						err,
					)
				}
				// NOTE: logged, not rejected. The node doesn't check
				// maxEndorserBlockExUnits on an EB it receives, so rejecting
				// here could stop sync on a CertRB the node accepted.
				if total, over := leiosClosureExUnitsOverLimit(
					certRb,
					pparams,
				); over {
					slog.Warn(
						"CertRB's inlined EB transactions exceed maxEndorserBlockExUnits",
						"block_slot",
						slot,
						"block_number",
						blockNo,
						"block_hash",
						block.Hash().String(),
						"memory",
						total.Memory,
						"steps",
						total.Steps,
						"max_memory",
						pparams.MaxEndorserBlockExUnits.Memory,
						"max_steps",
						pparams.MaxEndorserBlockExUnits.Steps,
					)
				}
			}
			if hasMaxExUnits && len(txs) > 0 {
				totalExUnits, sumErr := sumBlockExUnits(txs)
				if sumErr != nil {
					return common.NewValidationError(
						common.ValidationErrorTypeTransaction,
						"failed to sum block execution units",
						map[string]any{
							"block_slot":   slot,
							"block_number": blockNo,
							"era":          era,
						},
						sumErr,
					)
				}
				if totalExUnits.Memory > maxExUnits.Memory ||
					totalExUnits.Steps > maxExUnits.Steps {
					return common.NewValidationError(
						common.ValidationErrorTypeProtocol,
						"block total execution units exceed protocol maximum",
						map[string]any{
							"block_slot":   slot,
							"block_number": blockNo,
							"era":          era,
							"total_memory": totalExUnits.Memory,
							"total_steps":  totalExUnits.Steps,
							"max_memory":   maxExUnits.Memory,
							"max_steps":    maxExUnits.Steps,
						},
						common.BlockExUnitsTooBigError{
							TotalExUnits:    totalExUnits,
							MaxBlockExUnits: maxExUnits,
						},
					)
				}
			}
			// Header size is independent of whether the full block's raw CBOR
			// (rawBlockCbor) is available, so this check must not be nested
			// inside the rawBlockCbor guard below.
			if len(headerCbor) > 0 && maxHeaderSize > 0 {
				headerSize := uint64(len(headerCbor))
				if sized, ok := header.(interface{ HeaderSize() uint64 }); ok {
					headerSize = sized.HeaderSize()
				}
				if headerSize > maxHeaderSize {
					return common.NewValidationError(
						common.ValidationErrorTypeProtocol,
						"block header size exceeds protocol maximum",
						map[string]any{
							"block_slot":      slot,
							"block_number":    blockNo,
							"era":             era,
							"header_size":     headerSize,
							"max_header_size": maxHeaderSize,
						},
						common.BlockHeaderSizeTooBigError{
							HeaderSize:         headerSize,
							MaxBlockHeaderSize: maxHeaderSize,
						},
					)
				}
			}
			// The body-size calculation requires the full raw block CBOR
			// (it sums the lengths of the top-level elements after the
			// header). It is gated on maxBodySize > 0 ("no limit") here,
			// not just at the comparison below, so it is never wastefully
			// computed when the limit is disabled.
			if len(rawBlockCbor) > 0 && maxBodySize > 0 {
				onChainBody, sizeErr := inlinedCertRbOnChainBody(block, config)
				var bodySize uint64
				if sizeErr == nil {
					bodySize, sizeErr = blockBodySize(rawBlockCbor, onChainBody)
				}
				if sizeErr != nil {
					return common.NewValidationError(
						common.ValidationErrorTypeProtocol,
						"failed to calculate block body size",
						map[string]any{
							"block_slot":   slot,
							"block_number": blockNo,
							"era":          era,
						},
						sizeErr,
					)
				}
				if bodySize > maxBodySize {
					return common.NewValidationError(
						common.ValidationErrorTypeProtocol,
						"block body size exceeds protocol maximum",
						map[string]any{
							"block_slot":    slot,
							"block_number":  blockNo,
							"era":           era,
							"body_size":     bodySize,
							"max_body_size": maxBodySize,
						},
						common.BlockBodySizeTooBigError{
							BlockBodySize:    bodySize,
							MaxBlockBodySize: maxBodySize,
						},
					)
				}
			}
		}
	}

	// Byron limits the whole block and its header, each as the exact size of
	// its serialized bytes, against the adopted protocol parameters.
	if mainBlock, ok := block.(*byron.ByronMainBlock); ok &&
		!config.SkipBlockLimitsValidation {
		if err := verifyByronBlockSize(
			mainBlock,
			config.ByronSizeLimits,
			slot,
			blockNo,
		); err != nil {
			return err
		}
	}

	// Verify transactions (can be skipped via config)
	// Byron requires LedgerState; Shelley-family eras require LedgerState and
	// ProtocolParameters.
	if block.Era() == byron.EraByron && !config.SkipTransactionValidation {
		if mainBlock, ok := block.(*byron.ByronMainBlock); ok {
			if len(mainBlock.Body.TxPayload) > 0 && config.LedgerState == nil {
				return common.NewValidationError(
					common.ValidationErrorTypeConfiguration,
					"ledger state is required for Byron transaction validation",
					map[string]any{
						"block_slot":   slot,
						"block_number": blockNo,
						"era":          era,
					},
					nil,
				)
			}
			blockState := common.NewBlockLedgerStateAt(
				config.LedgerState,
				slot,
			)
			for idx := range mainBlock.Body.TxPayload {
				tx := &mainBlock.Body.TxPayload[idx]
				if err := tx.ValidateAgainstUtxo(
					mainBlock.BlockHeader.ProtocolMagic,
					blockState,
					config.ByronTxFeePolicy,
					config.ByronSizeLimits,
				); err != nil {
					return common.NewValidationError(
						common.ValidationErrorTypeTransaction,
						"Byron block transaction validation failed",
						map[string]any{
							"block_slot":   slot,
							"block_number": blockNo,
							"transaction":  idx,
						},
						err,
					)
				}
				if err := blockState.ApplyTransaction(
					tx,
					config.ProtocolParameters,
				); err != nil {
					return common.NewValidationError(
						common.ValidationErrorTypeTransaction,
						"failed to apply Byron block transaction",
						map[string]any{
							"block_slot":   slot,
							"block_number": blockNo,
							"transaction":  idx,
						},
						err,
					)
				}
			}
		}
	}
	if block.Era() != byron.EraByron && !config.SkipTransactionValidation {
		var validationRules []common.UtxoValidationRuleFunc
		switch block.Era().Id {
		case shelley.EraShelley.Id:
			validationRules = shelley.UtxoValidationRules
		case allegra.EraAllegra.Id:
			validationRules = allegra.UtxoValidationRules
		case mary.EraMary.Id:
			validationRules = mary.UtxoValidationRules
		case alonzo.EraAlonzo.Id:
			validationRules = alonzo.UtxoValidationRules
		case babbage.EraBabbage.Id:
			validationRules = babbage.UtxoValidationRules
		case conway.EraConway.Id:
			validationRules = conway.UtxoValidationRules
		case dijkstra.EraDijkstra.Id:
			validationRules = dijkstra.UtxoValidationRules
		default:
			return fmt.Errorf(
				"VerifyBlock: unsupported era for transaction validation %s",
				block.Era().Name,
			)
		}
		if config.LedgerState == nil || config.ProtocolParameters == nil {
			return common.NewValidationError(
				common.ValidationErrorTypeConfiguration,
				"missing required config fields for transaction validation",
				map[string]any{
					"has_ledger_state":     config.LedgerState != nil,
					"has_protocol_params":  config.ProtocolParameters != nil,
					"skip_tx_validation":   config.SkipTransactionValidation,
					"skip_pool_validation": config.SkipStakePoolValidation,
				},
				nil,
			)
		}
		if certRb != nil {
			announcingSlot, err := leiosAnnouncingSlot(
				certRb.BlockHeader,
				config.LedgerState,
			)
			if err != nil {
				return common.NewValidationError(
					common.ValidationErrorTypeConfiguration,
					"failed to resolve the slot of the CertRB's announcing block",
					map[string]any{
						"block_slot":   slot,
						"block_number": blockNo,
					},
					err,
				)
			}
			txSlot = announcingSlot
		}
		if idx, err := verifyBlockTransactions(
			transactions(),
			txSlot,
			common.WithPQConfig(config.LedgerState, config.PQ),
			config.ProtocolParameters,
			validationRules,
		); err != nil {
			return common.NewValidationError(
				common.ValidationErrorTypeTransaction,
				"block transaction validation failed",
				map[string]any{
					"block_slot":   slot,
					"block_number": blockNo,
					"era":          era,
					"transaction":  idx,
				},
				err,
			)
		}
	}
	var refScriptSizeErr error
	if block.Era() != byron.EraByron && !isInlinedCertRb &&
		!config.SkipBlockLimitsValidation && len(transactions()) > 0 {
		switch block.(type) {
		case *conway.ConwayBlock:
			refScriptSizeErr = conway.ValidateRefScriptSizePerBlockTransactions(
				transactions(),
				config.ProtocolParameters,
				config.LedgerState,
			)
		case *dijkstra.DijkstraBlock:
			refScriptSizeErr = dijkstra.ValidateRefScriptSizePerBlockTransactions(
				transactions(),
				config.ProtocolParameters,
				config.LedgerState,
			)
		}
	}
	if refScriptSizeErr != nil {
		return common.NewValidationError(
			common.ValidationErrorTypeTransaction,
			"block reference-script size validation failed",
			map[string]any{
				"block_slot":   slot,
				"block_number": blockNo,
				"era":          era,
			},
			refScriptSizeErr,
		)
	}

	// Current registration can already reflect retirement or a VRF rotation
	// that has not yet reached the active leader snapshot.
	if block.Era() != byron.EraByron && !config.SkipStakePoolValidation {
		if config.LeaderPoolVrfKeyHash == nil {
			return common.NewValidationError(
				common.ValidationErrorTypeConfiguration,
				"LeaderPoolVrfKeyHash is required for issuer validation",
				nil,
				nil,
			)
		}

		_, blockVrfKey, err := extractHeaderFields(block.Header())
		if err != nil {
			return fmt.Errorf(
				"VerifyBlockState: extract header fields: %w",
				err,
			)
		}

		poolKeyHash, err := headerPoolKeyHash(block.Header())
		if err != nil {
			return err
		}

		if isTPraosEra(block.Era()) {
			overlaySlot, err := verifyTPraosOverlayIssuer(
				config.TPraosOverlay,
				slot,
				poolKeyHash,
				blockVrfKey,
			)
			if err != nil {
				return fmt.Errorf(
					"VerifyBlockState: verify t praos overlay issuer: %w",
					err,
				)
			}
			if overlaySlot {
				return nil
			}
		}

		snapshotVrfKeyHash, err := config.LeaderPoolVrfKeyHash(
			slot,
			poolKeyHash,
		)
		if err != nil {
			return common.NewValidationError(
				common.ValidationErrorTypeStakePool,
				"failed to query leader distribution",
				map[string]any{
					"pool_key_hash": poolKeyHash.String(),
					"block_slot":    slot,
					"block_number":  blockNo,
					"era":           era,
				},
				err,
			)
		}
		if snapshotVrfKeyHash == nil {
			return common.NewValidationError(
				common.ValidationErrorTypeStakePool,
				"pool is not in the active leader distribution",
				map[string]any{
					"pool_key_hash": poolKeyHash.String(),
					"block_slot":    slot,
					"block_number":  blockNo,
					"era":           era,
				},
				nil,
			)
		}

		expectedVrfKeyHash := common.Blake2b256Hash(blockVrfKey)
		if *snapshotVrfKeyHash != expectedVrfKeyHash {
			return common.NewValidationError(
				common.ValidationErrorTypeVRF,
				"VRF key mismatch for pool",
				map[string]any{
					"pool_key_hash":     poolKeyHash.String(),
					"snapshot_vrf_hash": snapshotVrfKeyHash.String(),
					"block_vrf_hash":    expectedVrfKeyHash.String(),
					"block_slot":        slot,
					"block_number":      blockNo,
					"era":               era,
				},
				nil,
			)
		}
	}

	return nil
}

type BlockHexCbor struct {
	cbor.StructAsArray
	Flag          int
	HeaderCbor    string
	Eta0          string
	Spk           int
	BlockBodyCbor string
}
