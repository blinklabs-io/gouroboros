// Copyright 2023 Blink Labs Software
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

package localtxmonitor

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/protocol"
)

type testDefinition struct {
	CborHex     string
	Message     protocol.Message
	MessageType uint
}

var tests = []testDefinition{
	{
		CborHex:     "8100",
		MessageType: MessageTypeDone,
		Message:     NewMsgDone(),
	},
	{
		CborHex:     "8101",
		MessageType: MessageTypeAcquire,
		Message:     NewMsgAcquire(),
	},
	{
		CborHex:     "82021904d2",
		MessageType: MessageTypeAcquired,
		Message:     NewMsgAcquired(1234),
	},
	{
		CborHex:     "8103",
		Message:     NewMsgRelease(),
		MessageType: MessageTypeRelease,
	},
	{
		CborHex:     "8105",
		MessageType: MessageTypeNextTx,
		Message:     NewMsgNextTx(),
	},
	{
		CborHex:     "8106",
		MessageType: MessageTypeReplyNextTx,
		Message:     NewMsgReplyNextTx(0, nil),
	},
	{
		CborHex:     fmt.Sprintf("82068205d81844%x", uint32(0xDEADBEEF)),
		MessageType: MessageTypeReplyNextTx,
		Message:     NewMsgReplyNextTx(5, []byte{0xDE, 0xAD, 0xBE, 0xEF}),
	},
	{
		CborHex:     "82078206" + "5820" + strings.Repeat("de", 32),
		MessageType: MessageTypeHasTx,
		Message:     NewMsgHasTxForEra(6, bytes.Repeat([]byte{0xDE}, 32)),
	},
	{
		CborHex:     "8208f5",
		MessageType: MessageTypeReplyHasTx,
		Message:     NewMsgReplyHasTx(true),
	},
	{
		CborHex:     "8109",
		MessageType: MessageTypeGetSizes,
		Message:     NewMsgGetSizes(),
	},
	{
		// [10, [1234, 2345, 3456]]
		CborHex:     "820a831904d2190929190d80",
		MessageType: MessageTypeReplyGetSizes,
		Message:     NewMsgReplyGetSizes(1234, 2345, 3456),
	},
	{
		CborHex:     "810b",
		MessageType: MessageTypeGetMeasures,
		Message:     NewMsgGetMeasures(),
	},
	{
		// [12, 2, {"transaction_bytes": [100, 1000]}]
		CborHex: "830c02a171" +
			hex.EncodeToString([]byte(MeasureTransactionBytes)) +
			"8218641903e8",
		MessageType: MessageTypeReplyGetMeasures,
		Message: NewMsgReplyGetMeasures(
			2,
			map[string]MeasureSizeAndCapacity{
				MeasureTransactionBytes: {Size: 100, Capacity: 1000},
			},
		),
	},
}

func TestDecode(t *testing.T) {
	for _, test := range tests {
		cborData, err := hex.DecodeString(test.CborHex)
		if err != nil {
			t.Fatalf("failed to decode CBOR hex: %s", err)
		}
		msg, err := NewMsgFromCbor(test.MessageType, cborData)
		if err != nil {
			t.Fatalf("failed to decode CBOR: %s", err)
		}
		// Set the raw CBOR so the comparison should succeed
		test.Message.SetCbor(cborData)
		if !reflect.DeepEqual(msg, test.Message) {
			t.Fatalf(
				"CBOR did not decode to expected message object\n  got: %#v\n  wanted: %#v",
				msg,
				test.Message,
			)
		}
	}
}

func TestEncode(t *testing.T) {
	for _, test := range tests {
		cborData, err := cbor.Encode(test.Message)
		if err != nil {
			t.Fatalf("failed to encode message to CBOR: %s", err)
		}
		cborHex := hex.EncodeToString(cborData)
		if cborHex != test.CborHex {
			t.Fatalf(
				"message did not encode to expected CBOR\n  got: %s\n  wanted: %s",
				cborHex,
				test.CborHex,
			)
		}
	}
}

func TestMsgHasTxDecodesHardForkTransactionId(t *testing.T) {
	wire, err := hex.DecodeString(
		"82078206" + "5820" + strings.Repeat("de", 32),
	)
	if err != nil {
		t.Fatalf("failed to decode CBOR hex: %s", err)
	}
	msg, err := NewMsgFromCbor(MessageTypeHasTx, wire)
	if err != nil {
		t.Fatalf("failed to decode cardano-node MsgHasTx: %s", err)
	}
	msgHasTx := msg.(*MsgHasTx)
	if msgHasTx.EraId != 6 {
		t.Fatalf("decoded unexpected era ID: %d", msgHasTx.EraId)
	}
	if !bytes.Equal(msgHasTx.TxId, bytes.Repeat([]byte{0xDE}, 32)) {
		t.Fatalf("decoded unexpected transaction ID: %x", msgHasTx.TxId)
	}
}

// TestMsgHasTxRejectsUntaggedTransactionId checks that a HasTx request
// carrying a bare transaction ID, without the hard-fork era wrapper, is
// refused.
func TestMsgHasTxRejectsUntaggedTransactionId(t *testing.T) {
	wire, err := hex.DecodeString("8207" + "5820" + strings.Repeat("de", 32))
	if err != nil {
		t.Fatalf("failed to decode CBOR hex: %s", err)
	}
	msg, err := NewMsgFromCbor(MessageTypeHasTx, wire)
	if err == nil {
		t.Fatalf("decoded untagged MsgHasTx: %#v", msg)
	}
}

func TestMsgHasTxRequiresEra(t *testing.T) {
	_, err := cbor.Encode(NewMsgHasTx(bytes.Repeat([]byte{0xDE}, 32)))
	if !errors.Is(err, errHasTxEraRequired) {
		t.Fatalf("expected missing era error, got: %v", err)
	}
}

func TestServerNilConfigAcquireReturnsError(t *testing.T) {
	server := NewServer(protocol.ProtocolOptions{
		ConnectionId: connection.ConnectionId{
			LocalAddr:  &net.TCPAddr{},
			RemoteAddr: &net.TCPAddr{},
		},
	}, nil)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("handleAcquire panicked: %v", r)
		}
	}()
	if err := server.handleAcquire(); err == nil {
		t.Fatal("expected missing callback error")
	}
}

func TestNewMsgFromCborUnknownType(t *testing.T) {
	msg, err := NewMsgFromCbor(999, []byte{0x80})
	if err == nil {
		t.Fatal("expected error for unknown message type")
	}
	if msg != nil {
		t.Fatalf("expected nil message, got %#v", msg)
	}
	if !strings.Contains(err.Error(), ProtocolName) {
		t.Fatalf("expected error to contain protocol name, got: %v", err)
	}
	if !strings.Contains(err.Error(), "999") {
		t.Fatalf("expected error to contain unknown message type, got: %v", err)
	}
}

// TestMsgReplyGetMeasuresDecodesNodeMeasures decodes a reply laid out as
// the reference node encodes it: four measures, keys in Haskell Text order.
func TestMsgReplyGetMeasuresDecodesNodeMeasures(t *testing.T) {
	cborData, err := hex.DecodeString(
		"830c01a4" +
			"6f65785f756e6974735f6d656d6f7279821a0006e5af1a08954400" +
			"6e65785f756e6974735f7374657073821a087f60501b00000009502f9000" +
			"777265666572656e63655f736372697074735f6279746573" +
			"82001a00200000" +
			"717472616e73616374696f6e5f6279746573821910e11a0002c000",
	)
	if err != nil {
		t.Fatalf("failed to decode CBOR hex: %s", err)
	}
	msg, err := NewMsgFromCbor(MessageTypeReplyGetMeasures, cborData)
	if err != nil {
		t.Fatalf("failed to decode CBOR: %s", err)
	}
	reply, ok := msg.(*MsgReplyGetMeasures)
	if !ok {
		t.Fatalf("decoded %T, wanted *MsgReplyGetMeasures", msg)
	}
	want := map[string]MeasureSizeAndCapacity{
		MeasureTransactionBytes:      {Size: 4321, Capacity: 180224},
		MeasureExUnitsMemory:         {Size: 452015, Capacity: 144000000},
		MeasureExUnitsSteps:          {Size: 142565456, Capacity: 40000000000},
		MeasureReferenceScriptsBytes: {Size: 0, Capacity: 2097152},
	}
	if reply.TxCount != 1 || !reflect.DeepEqual(reply.Measures, want) {
		t.Fatalf(
			"got %d %#v, wanted 1 %#v",
			reply.TxCount,
			reply.Measures,
			want,
		)
	}
}
