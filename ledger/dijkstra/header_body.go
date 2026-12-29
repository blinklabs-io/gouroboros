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

package dijkstra

import (
	"errors"
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/pqcrypto"
)

// cborTypeUnsignedInt is CBOR major type 0.
const cborTypeUnsignedInt uint8 = 0x00

// DijkstraEbAnnouncement is the eb_announcement a ranking block carries in its
// header body:
//
//	eb_announcement = [eb_hash : hash32, eb_size : uint .size 4]
type DijkstraEbAnnouncement struct {
	cbor.DecodeStoreCbor
	EbHash common.Blake2b256
	EbSize uint32
}

func (a *DijkstraEbAnnouncement) UnmarshalCBOR(data []byte) error {
	if err := rejectIndefiniteByteStrings(data, nil); err != nil {
		return fmt.Errorf("decode eb_announcement: %w", err)
	}
	var pair []cbor.RawMessage
	if _, err := cbor.Decode(data, &pair); err != nil {
		return fmt.Errorf("decode eb_announcement: %w", err)
	}
	if len(pair) != 2 {
		return fmt.Errorf(
			"invalid eb_announcement: expected 2 elements, got %d",
			len(pair),
		)
	}
	// A CBOR array of small integers also decodes into []byte, and null or
	// undefined into an integer as zero, so check the major types first.
	if len(pair[0]) == 0 ||
		pair[0][0]&cbor.CborTypeMask != cbor.CborTypeByteString {
		return errors.New("invalid eb_hash: not a CBOR byte string")
	}
	if len(pair[1]) == 0 ||
		pair[1][0]&cbor.CborTypeMask != cborTypeUnsignedInt {
		return errors.New("invalid eb_size: not a CBOR unsigned integer")
	}
	var hashBytes []byte
	if _, err := cbor.Decode(pair[0], &hashBytes); err != nil {
		return fmt.Errorf("invalid eb_hash: %w", err)
	}
	if len(hashBytes) != common.Blake2b256Size {
		return fmt.Errorf(
			"invalid eb_hash: expected %d bytes, got %d",
			common.Blake2b256Size,
			len(hashBytes),
		)
	}
	var size uint64
	if _, err := cbor.Decode(pair[1], &size); err != nil {
		return fmt.Errorf("invalid eb_size: %w", err)
	}
	if size > maxLeiosAnnouncedEbSize {
		return fmt.Errorf(
			"invalid eb_size: %d exceeds uint32: %w",
			size,
			common.ErrDecodeBoundExceeded,
		)
	}
	a.EbHash = common.NewBlake2b256(hashBytes)
	a.EbSize = uint32(size) // #nosec G115 -- bounded above
	a.SetCbor(data)
	return nil
}

func (a DijkstraEbAnnouncement) MarshalCBOR() ([]byte, error) {
	if raw := a.Cbor(); raw != nil {
		return raw, nil
	}
	return cbor.Encode([]any{a.EbHash[:], a.EbSize})
}

// DijkstraBlockHeaderBody is the twelve-field Dijkstra header_body: the ten
// Babbage fields followed by block_body_contains_leios_cert and
// eb_announcement. The decoded bytes are retained because the KES signature
// covers them.
type DijkstraBlockHeaderBody struct {
	babbage.BabbageBlockHeaderBody
	LeiosCertified bool
	// EbAnnouncement is nil when the field is CBOR null.
	EbAnnouncement *DijkstraEbAnnouncement
}

func (b *DijkstraBlockHeaderBody) UnmarshalCBOR(data []byte) error {
	praos, extension, err := decodeDijkstraHeaderBody(data, true)
	if err != nil {
		return fmt.Errorf(
			"DijkstraBlockHeaderBody.UnmarshalCBOR: decode dijkstra header body: %w",
			err,
		)
	}
	if len(extension) != 2 {
		return errors.New("unexpected Dijkstra block header body: no Leios fields")
	}
	var announcement *DijkstraEbAnnouncement
	if !isCborNull(extension[1]) {
		announcement = &DijkstraEbAnnouncement{}
		if err := announcement.UnmarshalCBOR(extension[1]); err != nil {
			return fmt.Errorf(
				"DijkstraBlockHeaderBody.UnmarshalCBOR: decode DijkstraEbAnnouncement: %w",
				err,
			)
		}
	}
	b.BabbageBlockHeaderBody = praos
	b.LeiosCertified = extension[0][0] == 0xf5
	b.EbAnnouncement = announcement
	return nil
}

// decodeDijkstraHeaderBody decodes a header_body for both DijkstraBlockHeader
// and DijkstraBlockHeaderBody, so the two accept the same bodies. It returns
// the Babbage fields, with the wire bytes retained because the KES signature
// covers them, and the Leios extension as received, which is nil for a
// ten-field body. requireLeios refuses the ten-field body.
func decodeDijkstraHeaderBody(
	wireBody []byte,
	requireLeios bool,
) (babbage.BabbageBlockHeaderBody, []cbor.RawMessage, error) {
	var body babbage.BabbageBlockHeaderBody
	cborData, err := wireDefiniteForm(wireBody)
	if err != nil {
		return body, nil, fmt.Errorf(
			"decodeDijkstraHeaderBody: definite length form: %w",
			err,
		)
	}
	count, headSize, indefinite := cbor.ArrayInfo(cborData)
	if indefinite || headSize == 0 {
		return body, nil, errors.New("unexpected Dijkstra block header body")
	}
	cursor, err := cbor.NewImmutableCursor(cborData[headSize:])
	if err != nil {
		return body, nil, fmt.Errorf("decode Dijkstra header fields: %w", err)
	}
	var bodyElems [dijkstraHeaderBodyFieldCount][]byte
	switch {
	case count == dijkstraHeaderBodyFieldCount:
	case count == babbageHeaderBodyFieldCount && !requireLeios:
	case requireLeios:
		return body, nil, fmt.Errorf(
			"unexpected Dijkstra block header body: expected %d fields, got %d",
			dijkstraHeaderBodyFieldCount,
			count,
		)
	default:
		return body, nil, fmt.Errorf(
			"unexpected Dijkstra block header body: expected %d or %d fields, got %d",
			babbageHeaderBodyFieldCount,
			dijkstraHeaderBodyFieldCount,
			count,
		)
	}
	for i := 0; i < count; i++ {
		_, bodyElems[i], err = cursor.DecodeRawView()
		if err != nil {
			return body, nil, fmt.Errorf(
				"decode Dijkstra header field %d: %w",
				i,
				err,
			)
		}
	}
	if cursor.Position() != len(cborData)-int(headSize) {
		return body, nil, errors.New("trailing data after Dijkstra header body")
	}
	if count == dijkstraHeaderBodyFieldCount {
		ext := []cbor.RawMessage{
			bodyElems[babbageHeaderBodyFieldCount],
			bodyElems[babbageHeaderBodyFieldCount+1],
		}
		if err := validateLeiosHeaderExtension(ext); err != nil {
			return body, nil, fmt.Errorf(
				"decodeDijkstraHeaderBody: validate leios header extension: %w",
				err,
			)
		}
	}
	var babbageElems [babbageHeaderBodyFieldCount][]byte
	copy(babbageElems[:], bodyElems[:babbageHeaderBodyFieldCount])
	body, err = babbage.DecodeHeaderBodyFields(babbageElems, wireBody)
	if err != nil {
		return body, nil, fmt.Errorf("decode Babbage header fields: %w", err)
	}
	// vrf_cert = [bytes .size 64, bytes .size 80]; the Babbage decoder checks
	// only the proof. An empty output belongs to a header that carries no VRF
	// certificate, key and proof included; validation decides whether a
	// network accepts one.
	emptyCertificate := len(body.VrfKey) == 0 &&
		len(body.VrfResult.Proof) == 0
	if (!emptyCertificate || len(body.VrfResult.Output) != 0) &&
		len(body.VrfResult.Output) != vrfOutputSize &&
		len(body.VrfResult.Output) != pqcrypto.VRFOutputSize {
		return body, nil, fmt.Errorf(
			"VRF output must be %d or %d bytes, got %d",
			vrfOutputSize,
			pqcrypto.VRFOutputSize,
			len(body.VrfResult.Output),
		)
	}
	// The KES signature covers the original body bytes, not the ten-field
	// re-encoding the Babbage decoder saw -- see
	// ledger.extractOriginalBodyCbor.
	body.SetCbor(wireBody)
	if count != dijkstraHeaderBodyFieldCount {
		return body, nil, nil
	}
	// The extension is retained as received, like the signed body.
	wireElems := []cbor.RawMessage{
		bodyElems[babbageHeaderBodyFieldCount],
		bodyElems[babbageHeaderBodyFieldCount+1],
	}
	if len(cborData) > 0 && &cborData[0] != &wireBody[0] {
		wireElems = nil
		if _, err := cbor.Decode(wireBody, &wireElems); err != nil {
			return body, nil, fmt.Errorf(
				"decodeDijkstraHeaderBody: decode CBOR array: %w",
				err,
			)
		}
		if len(wireElems) != dijkstraHeaderBodyFieldCount {
			return body, nil, errors.New(
				"unexpected Dijkstra block header body",
			)
		}
		wireElems = wireElems[babbageHeaderBodyFieldCount:]
	}
	return body, wireElems, nil
}

func (b DijkstraBlockHeaderBody) MarshalCBOR() ([]byte, error) {
	// Cbor is promoted from the embedded Babbage body, which may hold the
	// ten-field bytes it was decoded from; only twelve-field bytes are ours.
	if raw := b.Cbor(); raw != nil && isDijkstraHeaderBodyCbor(raw) {
		return raw, nil
	}
	praosCbor, err := cbor.Encode(&b.BabbageBlockHeaderBody)
	if err != nil {
		return nil, fmt.Errorf(
			"DijkstraBlockHeaderBody.MarshalCBOR: encode babbage.BabbageBlockHeaderBody: %w",
			err,
		)
	}
	var fields []cbor.RawMessage
	if _, err := cbor.Decode(praosCbor, &fields); err != nil {
		return nil, fmt.Errorf(
			"DijkstraBlockHeaderBody.MarshalCBOR: decode CBOR array: %w",
			err,
		)
	}
	if len(fields) != babbageHeaderBodyFieldCount {
		return nil, errors.New("unexpected Babbage block header body shape")
	}
	out := make([]any, 0, dijkstraHeaderBodyFieldCount)
	for _, field := range fields {
		out = append(out, field)
	}
	out = append(out, b.LeiosCertified)
	if b.EbAnnouncement != nil {
		return cbor.Encode(append(out, b.EbAnnouncement))
	}
	return cbor.Encode(append(out, nil))
}

// isDijkstraHeaderBodyCbor reports whether raw is a twelve-element array.
func isDijkstraHeaderBodyCbor(raw []byte) bool {
	count, _, indefinite := cbor.ArrayInfo(raw)
	if !indefinite {
		return count == dijkstraHeaderBodyFieldCount
	}
	var fields []cbor.RawMessage
	if _, err := cbor.Decode(raw, &fields); err != nil {
		return false
	}
	return len(fields) == dijkstraHeaderBodyFieldCount
}
