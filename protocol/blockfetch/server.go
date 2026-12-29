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

package blockfetch

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/protocol"
)

// Server implements the Block Fetch protocol server, which serves blocks to clients.
type Server struct {
	proto *protocol.Protocol // current instance; replaced on restart
	// protocolMu guards proto and stopped.
	protocolMu      sync.RWMutex
	config          *Config                  // Protocol configuration
	callbackContext CallbackContext          // Callback context for server
	protoOptions    protocol.ProtocolOptions // Protocol options
	// stopped is set by Stop under protocolMu. initProtocol checks it under
	// the same lock, so a restart racing with Stop installs no new instance.
	stopped bool
}

// NewServer creates a new Block Fetch protocol server with the given options and configuration.
func NewServer(protoOptions protocol.ProtocolOptions, cfg *Config) *Server {
	s := &Server{
		config: cfg,
		// Save this for re-use later
		protoOptions: protoOptions,
	}
	s.callbackContext = CallbackContext{
		Server:       s,
		ConnectionId: protoOptions.ConnectionId,
	}
	s.initProtocol()
	return s
}

func (s *Server) initProtocol() bool {
	stateMap := serverStateMap(s.config)
	protoConfig := protocol.ProtocolConfig{
		Name:                ProtocolName,
		ProtocolId:          ProtocolId,
		Muxer:               s.protoOptions.Muxer,
		Logger:              s.protoOptions.Logger,
		ErrorChan:           s.protoOptions.ErrorChan,
		Mode:                s.protoOptions.Mode,
		Role:                protocol.ProtocolRoleServer,
		MessageHandlerFunc:  s.messageHandler,
		MessageFromCborFunc: NewMsgFromCbor,
		StateMap:            stateMap,
		InitialState:        StateIdle,
	}
	if s.config != nil {
		protoConfig.RecvQueueSize = s.config.RecvQueueSize
		protoConfig.IngressLimit = s.config.IngressLimit
	}
	p := protocol.New(protoConfig)
	s.protocolMu.Lock()
	if s.stopped {
		s.protocolMu.Unlock()
		return false
	}
	s.proto = p
	s.protocolMu.Unlock()
	return true
}

// serverStateMap returns an instance-owned state map so server timeout
// configuration cannot mutate the package defaults or affect another server.
func serverStateMap(cfg *Config) protocol.StateMap {
	stateMap := StateMap.Copy()
	if cfg == nil {
		return stateMap
	}
	if cfg.CompressionEnabled {
		enableCompressedTransition(stateMap)
	}
	if entry, ok := stateMap[StateBusy]; ok {
		entry.Timeout = cfg.BatchStartTimeout
		stateMap[StateBusy] = entry
	}
	if entry, ok := stateMap[StateStreaming]; ok {
		entry.Timeout = cfg.BlockTimeout
		stateMap[StateStreaming] = entry
	}
	return stateMap
}

func (s *Server) ProtocolInstance() *protocol.Protocol {
	s.protocolMu.RLock()
	defer s.protocolMu.RUnlock()
	return s.proto
}

// Stop stops the server. A restart that is in progress when Stop is called
// does not start a new protocol instance.
//
// Stop signals shutdown at once. When ctx is the Context of a
// CallbackContext this server passed to a callback, Stop returns without
// waiting, since the goroutine running the callback is one it would wait
// for. Otherwise it waits until the protocol's goroutines have returned, or
// until ctx is done, in which case it returns ctx.Err() and shutdown still
// proceeds.
func (s *Server) Stop(ctx context.Context) error {
	s.protocolMu.Lock()
	s.stopped = true
	p := s.proto
	s.protocolMu.Unlock()
	return p.Stop(ctx)
}

// NoBlocks sends a NoBlocks message to the client, indicating no blocks are available.
func (s *Server) NoBlocks() error {
	p := s.ProtocolInstance()
	p.Logger().
		Debug("calling NoBlocks()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "server",
			"connection_id", s.callbackContext.ConnectionId.String(),
		)
	msg := NewMsgNoBlocks()
	return p.SendMessage(msg)
}

// StartBatch sends a StartBatch message to the client, indicating the start of a batch.
func (s *Server) StartBatch() error {
	p := s.ProtocolInstance()
	p.Logger().
		Debug("calling StartBatch()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "server",
			"connection_id", s.callbackContext.ConnectionId.String(),
		)
	msg := NewMsgStartBatch()
	return p.SendMessage(msg)
}

// Block sends a Block message to the client with the given block type and data.
func (s *Server) Block(blockType uint, blockData []byte) error {
	p := s.ProtocolInstance()
	p.Logger().
		Debug(
			fmt.Sprintf("calling Block(blockType: %+x, blockData: %x)", blockType, blockData),
			"component", "network",
			"protocol", ProtocolName,
			"role", "server",
			"connection_id", s.callbackContext.ConnectionId.String(),
		)
	wrappedBlock := WrappedBlock{
		Type:     blockType,
		RawBlock: blockData,
	}
	wrappedBlockData, err := cbor.Encode(&wrappedBlock)
	if err != nil {
		return fmt.Errorf("Server.Block: encode WrappedBlock: %w", err)
	}
	if s.config != nil && s.config.CompressionEnabled {
		msg, err := compressBlocks(wrappedBlockData)
		if err != nil {
			return fmt.Errorf("Server.Block: compress blocks: %w", err)
		}
		return p.SendMessage(msg)
	}
	msg := NewMsgBlock(wrappedBlockData)
	return p.SendMessage(msg)
}

// BatchDone sends a BatchDone message to the client, indicating the end of a batch.
func (s *Server) BatchDone() error {
	p := s.ProtocolInstance()
	p.Logger().
		Debug("calling BatchDone()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "server",
			"connection_id", s.callbackContext.ConnectionId.String(),
		)
	msg := NewMsgBatchDone()
	return p.SendMessage(msg)
}

// messageHandler handles incoming protocol messages for the server.
func (s *Server) messageHandler(msg protocol.Message) error {
	var err error
	switch msg.Type() {
	case MessageTypeRequestRange:
		err = s.handleRequestRange(msg)
	case MessageTypeClientDone:
		s.handleClientDone()
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

// handleRequestRange handles the RequestRange message from the client.
func (s *Server) handleRequestRange(msg protocol.Message) error {
	if p := s.ProtocolInstance(); p != nil {
		p.Logger().
			Debug("request range",
				"component", "network",
				"protocol", ProtocolName,
				"role", "server",
				"connection_id", s.callbackContext.ConnectionId.String(),
			)
	}
	if s.config == nil || s.config.RequestRangeFunc == nil {
		return errors.New(
			"received block-fetch RequestRange message but no callback function is defined",
		)
	}
	msgRequestRange := msg.(*MsgRequestRange)
	return s.config.RequestRangeFunc(
		s.callbackContext.withOwner(s.ProtocolInstance()),
		msgRequestRange.Start,
		msgRequestRange.End,
	)
}

// handleClientDone handles the ClientDone message from the client and restarts the protocol.
func (s *Server) handleClientDone() {
	if p := s.ProtocolInstance(); p != nil {
		p.Logger().
			Debug("client done",
				"component", "network",
				"protocol", ProtocolName,
				"role", "server",
				"connection_id", s.callbackContext.ConnectionId.String(),
			)
	}
	// Restart protocol
	old := s.ProtocolInstance()
	_ = old.StopForRestart(old.CallbackContext())
	if !s.initProtocol() {
		old.CancelRestart()
		return
	}
	s.Start()
}
