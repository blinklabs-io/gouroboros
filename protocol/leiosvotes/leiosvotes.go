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

package leiosvotes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/protocol"
)

const (
	ProtocolName        = "leios-votes"
	ProtocolId   uint16 = 20
)

const (
	MaxRequestNextCount     uint64 = 1000
	DefaultRequestNextCount uint64 = 1000
	MaxPipelineLimit               = 100
	DefaultPipelineLimit           = 1
	DefaultTimeout                 = 60 * time.Second
	// MaxVoteMessageBytes is the largest encoded Vote message a client
	// admits. A vote holds a 32-byte hash, an unsigned integer and a 48-byte
	// signature, so a Vote message is at most 134 bytes even with
	// every CBOR head in its longest form. The limit leaves headroom above
	// that and refuses votes padded further, such as with indefinite-length
	// chunks.
	MaxVoteMessageBytes = 256
	// PendingReceiveBytes bounds the encoded votes a client holds received
	// but not yet taken by its consumer, independent of the receive queue's
	// length. A slow consumer holds the peer back at this budget, before the
	// next vote is decoded, rather than letting the queue grow.
	PendingReceiveBytes = 16 * 1024
)

const (
	// maxClientRequestBytes is the longest message a client sends:
	// VotesRequestNext with a 9-byte count.
	maxClientRequestBytes = 11
	// clientBusyMessageBytes is the client's Busy pending-message limit. The
	// framework applies it to each received vote and to the requests queued
	// while the server holds agency: one per pipelined request, plus Done.
	clientBusyMessageBytes = max(
		MaxVoteMessageBytes,
		(MaxPipelineLimit+1)*maxClientRequestBytes,
	)
)

var (
	StateIdle = protocol.NewState(1, "Idle")
	StateBusy = protocol.NewState(2, "Busy")
	StateDone = protocol.NewState(3, "Done")
)

var StateMap = protocol.StateMap{
	StateIdle: protocol.StateMapEntry{
		Agency: protocol.AgencyClient,
		Transitions: []protocol.StateTransition{
			{
				MsgType:   MessageTypeVotesRequestNext,
				NewState:  StateBusy,
				MatchFunc: matchRequestNext,
			},
			{
				MsgType:  MessageTypeDone,
				NewState: StateDone,
			},
		},
	},
	StateBusy: protocol.StateMapEntry{
		Agency: protocol.AgencyServer,
		// A client sends its next request before the previous batch is
		// delivered (CIP-0164 protocol pipelining), so a server accepts
		// VotesRequestNext here and answers it once the batch returns the
		// state to Idle.
		PipelinedMessageTypes: []uint8{MessageTypeVotesRequestNext},
		Transitions: []protocol.StateTransition{
			{
				MsgType:   MessageTypeVote,
				NewState:  StateBusy,
				MatchFunc: matchVoteWithMorePending,
			},
			{
				MsgType:   MessageTypeVote,
				NewState:  StateIdle,
				MatchFunc: matchFinalVote,
			},
		},
	},
	StateDone: protocol.StateMapEntry{
		Agency: protocol.AgencyNone,
	},
}

type stateContext struct {
	tokens uint64
}

func matchRequestNext(ctx any, msg protocol.Message) bool {
	stateCtx, ok := ctx.(*stateContext)
	if !ok {
		return false
	}
	req, ok := msg.(*MsgVotesRequestNext)
	if !ok || req.Count == 0 || req.Count > MaxRequestNextCount {
		return false
	}
	stateCtx.tokens = req.Count
	return true
}

func matchVoteWithMorePending(ctx any, msg protocol.Message) bool {
	stateCtx, ok := ctx.(*stateContext)
	if !ok || msg.Type() != MessageTypeVote || stateCtx.tokens <= 1 {
		return false
	}
	stateCtx.tokens--
	return true
}

func matchFinalVote(ctx any, msg protocol.Message) bool {
	stateCtx, ok := ctx.(*stateContext)
	if !ok || msg.Type() != MessageTypeVote || stateCtx.tokens != 1 {
		return false
	}
	stateCtx.tokens = 0
	return true
}

type LeiosVotes struct {
	Client *Client
	Server *Server
}

type Config struct {
	// PipelineLimit is how many requests Sync keeps outstanding, up to
	// protocol.SendQueueSize.
	PipelineLimit    int
	RequestNextCount uint64
	RequestNextFunc  RequestNextFunc
	Timeout          time.Duration
	VoteFunc         VoteFunc
}

type CallbackContext struct {
	ConnectionId connection.ConnectionId
	// ConnectionDoneChan is closed when the owning connection begins shutdown.
	// It is nil when the protocol has no owning connection.
	ConnectionDoneChan <-chan any
	Client             *Client
	Server             *Server
	// ctx is returned by Context.
	ctx context.Context
}

// Context returns the context of this callback. A callback that stops its
// own protocol, or closes its own connection, passes it to that Stop or
// Close: the call then signals shutdown and returns without waiting for the
// goroutine running the callback. It carries no deadline and is never
// cancelled. It is context.Background for a CallbackContext that the package
// did not build.
func (c CallbackContext) Context() context.Context {
	if c.ctx == nil {
		return context.Background()
	}
	return c.ctx
}

// withOwner returns c with the context of a callback that p runs.
func (c CallbackContext) withOwner(p *protocol.Protocol) CallbackContext {
	c.ctx = p.CallbackContext()
	return c
}

type (
	RequestNextFunc func(CallbackContext, uint64) ([]Vote, error)
	VoteFunc        func(CallbackContext, Vote) error
)

// New returns a LeiosVotes protocol. It returns an error if cfg is invalid.
func New(
	protoOptions protocol.ProtocolOptions,
	cfg *Config,
) (*LeiosVotes, error) {
	cfg, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	client, err := NewClient(protoOptions, cfg)
	if err != nil {
		return nil, err
	}
	server, err := NewServer(protoOptions, cfg)
	if err != nil {
		return nil, err
	}
	return &LeiosVotes{Client: client, Server: server}, nil
}

type LeiosVotesOptionFunc func(*Config)

func normalizeConfig(cfg *Config) (*Config, error) {
	if cfg == nil {
		tmpCfg := defaultConfig()
		return &tmpCfg, nil
	}
	ret := *cfg
	if ret.PipelineLimit == 0 {
		ret.PipelineLimit = DefaultPipelineLimit
	}
	if ret.RequestNextCount == 0 {
		ret.RequestNextCount = DefaultRequestNextCount
	}
	if ret.Timeout == 0 {
		ret.Timeout = DefaultTimeout
	}
	if err := ret.validate(); err != nil {
		return nil, fmt.Errorf("invalid LeiosVotes configuration: %w", err)
	}
	return &ret, nil
}

// NewConfig returns a new LeiosVotes config object with the provided options.
// It returns an error if the resulting configuration is invalid.
func NewConfig(options ...LeiosVotesOptionFunc) (Config, error) {
	c := defaultConfig()
	for _, option := range options {
		option(&c)
	}
	if err := c.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid LeiosVotes configuration: %w", err)
	}
	return c, nil
}

// defaultConfig returns a Config holding the default values, which are valid
// by construction.
func defaultConfig() Config {
	return Config{
		PipelineLimit:    DefaultPipelineLimit,
		RequestNextCount: DefaultRequestNextCount,
		Timeout:          DefaultTimeout,
	}
}

func (c *Config) validate() error {
	if c.PipelineLimit < 0 {
		return fmt.Errorf(
			"PipelineLimit %d must be non-negative",
			c.PipelineLimit,
		)
	}
	if c.PipelineLimit > MaxPipelineLimit {
		return fmt.Errorf(
			"PipelineLimit %d exceeds maximum allowed %d",
			c.PipelineLimit,
			MaxPipelineLimit,
		)
	}
	if c.RequestNextCount == 0 {
		return errors.New("RequestNextCount must be positive")
	}
	if c.RequestNextCount > MaxRequestNextCount {
		return fmt.Errorf(
			"RequestNextCount %d exceeds maximum allowed %d",
			c.RequestNextCount,
			MaxRequestNextCount,
		)
	}
	if c.Timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	return nil
}

func WithPipelineLimit(limit int) LeiosVotesOptionFunc {
	return func(c *Config) {
		c.PipelineLimit = limit
	}
}

func WithRequestNextCount(count uint64) LeiosVotesOptionFunc {
	return func(c *Config) {
		c.RequestNextCount = count
	}
}

func WithRequestNextFunc(
	requestNextFunc RequestNextFunc,
) LeiosVotesOptionFunc {
	return func(c *Config) {
		c.RequestNextFunc = requestNextFunc
	}
}

func WithTimeout(timeout time.Duration) LeiosVotesOptionFunc {
	return func(c *Config) {
		c.Timeout = timeout
	}
}

func WithVoteFunc(voteFunc VoteFunc) LeiosVotesOptionFunc {
	return func(c *Config) {
		c.VoteFunc = voteFunc
	}
}
