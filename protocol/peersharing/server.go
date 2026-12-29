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

package peersharing

import (
	"context"
	"fmt"
	"sync"

	"github.com/blinklabs-io/gouroboros/protocol"
)

// Server implements the PeerSharing server
type Server struct {
	proto *protocol.Protocol // current instance; replaced on restart, guarded by protocolMu
	// protocolMu guards proto and stopped.
	protocolMu      sync.RWMutex
	config          *Config
	callbackContext CallbackContext
	protoOptions    protocol.ProtocolOptions
	// stopped is set by Stop under protocolMu. initProtocol checks it under
	// the same lock, so a restart racing with Stop installs no new instance.
	stopped bool
}

// NewServer returns a new PeerSharing server object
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
	protoConfig := protocol.ProtocolConfig{
		Name:                ProtocolName,
		ProtocolId:          ProtocolId,
		Muxer:               s.protoOptions.Muxer,
		Logger:              s.protoOptions.Logger,
		ErrorChan:           s.protoOptions.ErrorChan,
		Mode:                s.protoOptions.Mode,
		Role:                protocol.ProtocolRoleServer,
		MessageHandlerFunc:  s.handleMessage,
		MessageFromCborFunc: NewMsgFromCbor,
		StateMap:            StateMap,
		InitialState:        stateIdle,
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

func (s *Server) handleMessage(msg protocol.Message) error {
	proto := s.ProtocolInstance()
	var err error
	switch msg.Type() {
	case MessageTypeShareRequest:
		err = s.handleShareRequest(proto, msg)
	case MessageTypeDone:
		s.handleDone(proto)
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

func (s *Server) handleShareRequest(
	proto *protocol.Protocol,
	msg protocol.Message,
) error {
	proto.Logger().
		Debug("share request",
			"component", "network",
			"protocol", ProtocolName,
			"role", "server",
			"connection_id", s.callbackContext.ConnectionId.String(),
			"local_disabled", s.config != nil && s.config.LocalDisabled,
			"remote_disabled", s.config != nil && s.config.RemoteDisabled,
		)
	// The negotiated mode is NoPeerSharing when either side advertised it,
	// and RemoteDisabled carries that outcome, so a peer that advertised
	// NoPeerSharing and asks anyway is not given peers either.
	if s.config != nil && (s.config.LocalDisabled || s.config.RemoteDisabled) {
		proto.Logger().
			Debug("peer sharing request violates negotiated mode",
				"component", "network",
				"protocol", ProtocolName,
				"role", "server",
				"connection_id", s.callbackContext.ConnectionId.String(),
			)
		// A peer that sends ShareRequest when NoPeerSharing was negotiated
		// is not following the handshake negotiation. Still answer with an empty
		// response so an invalid optional request cannot tear down the bearer.
		return proto.SendMessage(NewMsgSharePeers([]PeerAddress{}))
	}
	if s.config == nil || s.config.ShareRequestFunc == nil {
		// Peer sharing is optional. Keep the protocol in its normal request /
		// response cycle when the application has no peer source configured.
		return proto.SendMessage(NewMsgSharePeers([]PeerAddress{}))
	}
	msgShareRequest := msg.(*MsgShareRequest)
	peers, err := s.config.ShareRequestFunc(
		s.callbackContext.withOwner(s.ProtocolInstance()),
		int(msgShareRequest.Amount),
	)
	if err != nil {
		return fmt.Errorf(
			"Server.handleShareRequest: run share request callback: %w",
			err,
		)
	}
	// Clamp the callback's result twice over. A reply larger than the
	// requested count is a protocol violation the remote is entitled to
	// reject, and one that encodes past MaxPendingMessageBytes would fail
	// this protocol on its own outbound queue check and drop the bearer.
	if maxPeers := min(int(msgShareRequest.Amount), MaxSharedPeers); len(
		peers,
	) > maxPeers {
		proto.Logger().
			Debug("truncating peer sharing response",
				"component", "network",
				"protocol", ProtocolName,
				"role", "server",
				"connection_id", s.callbackContext.ConnectionId.String(),
				"requested", msgShareRequest.Amount,
				"available", len(peers),
				"sent", maxPeers,
			)
		peers = peers[:maxPeers]
	}
	msgResp := NewMsgSharePeers(peers)
	if err := proto.SendMessage(msgResp); err != nil {
		return fmt.Errorf("Server.handleShareRequest: send message: %w", err)
	}
	return nil
}

func (s *Server) handleDone(proto *protocol.Protocol) {
	proto.Logger().
		Debug("done",
			"component", "network",
			"protocol", ProtocolName,
			"role", "server",
			"connection_id", s.callbackContext.ConnectionId.String(),
		)
	// Restart protocol
	_ = proto.StopForRestart(proto.CallbackContext())
	if !s.initProtocol() {
		proto.CancelRestart()
		return
	}
	s.Start()
}
