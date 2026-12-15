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

// Package chainsync implements the Ouroboros chain-sync protocol
package chainsync

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/pipeline"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

// ErrPipelineValidationRequired rejects pipelines that cannot validate peer blocks.
var ErrPipelineValidationRequired = errors.New(
	"peer block delivery requires a validating pipeline",
)

// Protocol identifiers
const (
	ProtocolName         = "chain-sync"
	ProtocolIdNtN uint16 = 2
	ProtocolIdNtC uint16 = 5
)

var (
	stateIdle      = protocol.NewState(1, "Idle")
	stateCanAwait  = protocol.NewState(2, "CanAwait")
	stateMustReply = protocol.NewState(3, "MustReply")
	stateIntersect = protocol.NewState(4, "Intersect")
	stateDone      = protocol.NewState(5, "Done")
)

// Shared transitions used by both N2N and N2C state maps.
var (
	idleTransitions = []protocol.StateTransition{
		{
			MsgType:  MessageTypeRequestNext,
			NewState: stateCanAwait,
		},
		{
			MsgType:  MessageTypeFindIntersect,
			NewState: stateIntersect,
		},
		{
			MsgType:  MessageTypeDone,
			NewState: stateDone,
		},
	}
	canAwaitTransitions = []protocol.StateTransition{
		{
			MsgType:  MessageTypeAwaitReply,
			NewState: stateMustReply,
		},
		{
			MsgType:  MessageTypeRollForward,
			NewState: stateIdle,
		},
		{
			MsgType:  MessageTypeRollBackward,
			NewState: stateIdle,
		},
	}
	intersectTransitions = []protocol.StateTransition{
		{
			MsgType:  MessageTypeIntersectFound,
			NewState: stateIdle,
		},
		{
			MsgType:  MessageTypeIntersectNotFound,
			NewState: stateIdle,
		},
	}
	mustReplyTransitions = []protocol.StateTransition{
		{
			MsgType:  MessageTypeRollForward,
			NewState: stateIdle,
		},
		{
			MsgType:  MessageTypeRollBackward,
			NewState: stateIdle,
		},
	}
)

// MustReplyTimeoutFunc returns a random timeout in [MustReplyTimeoutMin, MustReplyTimeoutMax)
// per Ouroboros Network Specification Table 3.8.
func MustReplyTimeoutFunc() time.Duration {
	rangeMs := MustReplyTimeoutMax.Milliseconds() - MustReplyTimeoutMin.Milliseconds()
	return MustReplyTimeoutMin + time.Duration(
		//nolint:gosec // Random timeout is required by the protocol.
		rand.Int64N(rangeMs),
	)*time.Millisecond
}

// StateMapNtN is the N2N ChainSync state machine with timeouts per spec Table 3.8.
var StateMapNtN = protocol.StateMap{
	stateIdle: protocol.StateMapEntry{
		Agency:                   protocol.AgencyClient,
		PendingMessageByteLimit:  SmallMaxPendingMessageBytes,
		PendingReceiveByteBudget: MaxPendingMessageBytes,
		Timeout:                  IdleTimeout,
		Transitions:              idleTransitions,
	},
	stateCanAwait: protocol.StateMapEntry{
		Agency:                   protocol.AgencyServer,
		PendingMessageByteLimit:  SmallMaxPendingMessageBytes,
		PendingReceiveByteBudget: MaxPendingMessageBytes,
		Timeout:                  CanAwaitTimeout,
		Transitions:              canAwaitTransitions,
		AllowPipelinedSend:       true,
		PipelinedMessageTypes:    []uint8{MessageTypeRequestNext},
	},
	stateIntersect: protocol.StateMapEntry{
		Agency:                   protocol.AgencyServer,
		PendingMessageByteLimit:  SmallMaxPendingMessageBytes,
		PendingReceiveByteBudget: MaxPendingMessageBytes,
		Timeout:                  IntersectTimeout,
		Transitions:              intersectTransitions,
	},
	stateMustReply: protocol.StateMapEntry{
		Agency:                   protocol.AgencyServer,
		PendingMessageByteLimit:  SmallMaxPendingMessageBytes,
		PendingReceiveByteBudget: MaxPendingMessageBytes,
		TimeoutFunc:              MustReplyTimeoutFunc,
		Transitions:              mustReplyTransitions,
		// A client pipelines RequestNext against its own view of CanAwait,
		// which lags the server's: the server may already have sent
		// AwaitReply when the request arrives.
		PipelinedMessageTypes: []uint8{MessageTypeRequestNext},
	},
	stateDone: protocol.StateMapEntry{
		Agency:                   protocol.AgencyNone,
		PendingMessageByteLimit:  SmallMaxPendingMessageBytes,
		PendingReceiveByteBudget: MaxPendingMessageBytes,
	},
}

// StateMapNtC is the N2C ChainSync state machine with no timeouts and no size
// limits per spec Section 3.7.5: "There are no size-limits nor timeouts".
var StateMapNtC = protocol.StateMap{
	stateIdle: protocol.StateMapEntry{
		PendingReceiveByteBudget: PendingReceiveBytesNtC,
		Agency:                   protocol.AgencyClient,
		Transitions:              idleTransitions,
	},
	stateCanAwait: protocol.StateMapEntry{
		PendingReceiveByteBudget: PendingReceiveBytesNtC,
		Agency:                   protocol.AgencyServer,
		Transitions:              canAwaitTransitions,
		AllowPipelinedSend:       true,
		PipelinedMessageTypes:    []uint8{MessageTypeRequestNext},
	},
	stateIntersect: protocol.StateMapEntry{
		PendingReceiveByteBudget: PendingReceiveBytesNtC,
		Agency:                   protocol.AgencyServer,
		Transitions:              intersectTransitions,
	},
	stateMustReply: protocol.StateMapEntry{
		PendingReceiveByteBudget: PendingReceiveBytesNtC,
		Agency:                   protocol.AgencyServer,
		Transitions:              mustReplyTransitions,
		PipelinedMessageTypes:    []uint8{MessageTypeRequestNext},
	},
	stateDone: protocol.StateMapEntry{
		PendingReceiveByteBudget: PendingReceiveBytesNtC,
		Agency:                   protocol.AgencyNone,
	},
}

// StateMap is a copy of StateMapNtN for backward compatibility.
var StateMap = StateMapNtN.Copy()

// ChainSync is a wrapper object that holds the client and server instances
type ChainSync struct {
	Client *Client
	Server *Server
}

// Config is used to configure the ChainSync protocol instance
type Config struct {
	AwaitReplyFunc      AwaitReplyFunc
	IntersectFoundFunc  IntersectFoundFunc
	RollBackwardFunc    RollBackwardFunc
	RollForwardFunc     RollForwardFunc
	RollForwardRawFunc  RollForwardRawFunc
	FindIntersectFunc   FindIntersectFunc
	RequestNextFunc     RequestNextFunc
	IntersectTimeout    time.Duration
	IdleTimeout         time.Duration
	BlockTimeout        time.Duration
	PipelineLimit       int
	RecvQueueSize       int
	SkipBlockValidation bool // Skip block validation during parsing
	// PostQuantum sizes the node-to-node ingress budget for post-quantum
	// headers of about 27.5 KB instead of the specification's 462 KB, which
	// fits fewer than seventeen of them and so stalls a pipelined sync.
	PostQuantum bool
	// ByronSlotsPerEpoch sets the non-mainnet Byron epoch length used when
	// converting Byron headers to ChainSync points. Connections apply a non-zero
	// value to both ChainSync and BlockFetch. Zero uses the legacy value.
	ByronSlotsPerEpoch uint64

	// Pipeline enables block processing through a shared pipeline. Do not share
	// one pipeline across peers: each roll-forward waits for its ordered fence,
	// limiting this client to one in-flight block and allowing one peer's invalid
	// block to stop work submitted by other clients. Configure buffer sizes when
	// creating the pipeline. The client does not read the pipeline's Results;
	// reading them is optional, and an unread Results channel does not delay
	// roll-forwards.
	Pipeline *pipeline.BlockPipeline

	// PipelineBufferSize is reserved for future use.
	// Currently, buffer sizes are configured when creating the BlockPipeline.
	PipelineBufferSize int

	// PipelineDrainTimeout is the timeout for draining the pipeline before rollback.
	// If zero, defaults to DefaultPipelineDrainTimeout.
	PipelineDrainTimeout time.Duration
}

// Protocol limits per Ouroboros Network Specification
const (
	MaxPipelineLimit            = 100    // Max pipelined requests
	MaxRecvQueueSize            = 100    // Max receive queue size (messages)
	DefaultPipelineLimit        = 75     // Default pipeline limit
	DefaultRecvQueueSize        = 75     // Default queue size
	MaxPendingMessageBytes      = 462000 // NtN mux ingress buffer per spec Table 3.15 (462KB)
	DefaultPipelineDrainTimeout = 30 * time.Second
)

// PostQuantumMaxPendingMessageBytes is the node-to-node ingress budget with
// Config.PostQuantum set: a full pipeline of MaxPipelineLimit headers of up to
// 32 KiB each, with the same 10% allowance as the specification's figure.
const PostQuantumMaxPendingMessageBytes = MaxPipelineLimit * 32 * 1024 * 11 / 10

// stateMapNtN returns a copy of StateMapNtN, with the ingress budget raised
// for post-quantum headers when postQuantum is set.
func stateMapNtN(postQuantum bool) protocol.StateMap {
	stateMap := StateMapNtN.Copy()
	if !postQuantum {
		return stateMap
	}
	for state, entry := range stateMap {
		if entry.PendingReceiveByteBudget > 0 {
			entry.PendingReceiveByteBudget = PostQuantumMaxPendingMessageBytes
			stateMap[state] = entry
		}
	}
	return stateMap
}

// SmallMaxPendingMessageBytes is the node-to-node size limit of every
// chain-sync state, which bounds each message received in it. The
// specification's chain-sync size table and the reference's
// byteLimitsChainSync both give 65535 bytes. MaxPendingMessageBytes, the
// ingress queue, is a separate and larger limit.
const SmallMaxPendingMessageBytes = 65535

// PendingReceiveBytesNtC is the most received, not yet handled, node-to-client
// ChainSync message bytes a connection holds. The reference node-to-client
// policy has no limit, so this is an implementation bound, not a
// specification value, and it is not a message size limit: a message past
// it still arrives, alone, and the peer waits behind it. It is sized for a
// full default receive queue (DefaultRecvQueueSize messages) of
// maximum-size blocks, so a consumer that keeps up never waits on it.
const PendingReceiveBytesNtC = 8 * 1024 * 1024

// Protocol state timeout constants per Ouroboros Network Specification (Table 3.8).
//
// The server waits in MustReply until it has a new block, so a short MustReply
// bound disconnects honest peers during a streak of empty slots, and a random
// pick keeps every peer from timing out at once.
const (
	IdleTimeout         = 3673 * time.Second  // Timeout for client to send next request
	CanAwaitTimeout     = 10 * time.Second    // Timeout for server to provide next block or await
	IntersectTimeout    = 10 * time.Second    // Timeout for server to respond to intersect request
	MustReplyTimeoutMin = 601 * time.Second   // Minimum random timeout for MustReply state
	MustReplyTimeoutMax = 911 * time.Second   // Maximum random timeout for MustReply state
	MustReplyTimeout    = MustReplyTimeoutMax // Fixed timeout for backward compatibility
)

// Callback context
type CallbackContext struct {
	ConnectionId connection.ConnectionId
	// ConnectionDoneChan is closed when the owning connection begins shutdown.
	// It is distinct from the current protocol instance's DoneChan and is nil
	// when the protocol was constructed without an owning connection.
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

// Callback function types
type (
	// AwaitReplyFunc observes the protocol's at-tip response. It runs on the
	// ChainSync receive path, ordered after every preceding chain update.
	AwaitReplyFunc func(CallbackContext) error
	// IntersectFoundFunc observes the server-accepted local intersection and its
	// advertised tip before the client asks for the next chain update.
	IntersectFoundFunc func(CallbackContext, pcommon.Point, Tip) error
	RollBackwardFunc   func(CallbackContext, pcommon.Point, Tip) error
	RollForwardFunc    func(CallbackContext, uint, any, Tip) error
	RollForwardRawFunc func(CallbackContext, uint, []byte, Tip) error
)

type (
	FindIntersectFunc func(CallbackContext, []pcommon.Point) (pcommon.Point, Tip, error)
	// RequestNextFunc answers one MsgRequestNext on the server. It may send
	// its reply (RollForward, RollBackward, or AwaitReply followed by either)
	// before returning or after, from another goroutine. A pipelined
	// RequestNext is not passed to RequestNextFunc until the server has
	// answered the previous one and returned to Idle.
	RequestNextFunc func(CallbackContext) error
)

// New returns a new ChainSync object
func New(protoOptions protocol.ProtocolOptions, cfg *Config) *ChainSync {
	c := &ChainSync{
		Client: NewClient(protoOptions, cfg),
		Server: NewServer(protoOptions, cfg),
	}
	return c
}

// ChainSyncOptionFunc represents a function used to modify the ChainSync protocol config
type ChainSyncOptionFunc func(*Config)

// NewConfig returns a new ChainSync config object with the provided options
func NewConfig(options ...ChainSyncOptionFunc) Config {
	c := Config{
		PipelineLimit:    DefaultPipelineLimit,
		RecvQueueSize:    DefaultRecvQueueSize,
		IntersectTimeout: IntersectTimeout,
		// MustReply spec timeout is random(135s, 269s). We use the max
		// as the application-level default since preview/preprod can
		// have gaps up to ~240s between blocks.
		BlockTimeout: MustReplyTimeoutMax,
	}
	// Apply provided options functions
	for _, option := range options {
		option(&c)
	}

	// Validate configuration against protocol limits
	if err := c.validate(); err != nil {
		panic("invalid ChainSync configuration: " + err.Error())
	}

	return c
}

// validate checks that the configuration values are within protocol limits
func (c *Config) validate() error {
	if c.Pipeline != nil && !c.Pipeline.ValidatesPeerBlocks() {
		return ErrPipelineValidationRequired
	}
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
	if c.RecvQueueSize < 0 {
		return fmt.Errorf(
			"RecvQueueSize %d must be non-negative",
			c.RecvQueueSize,
		)
	}
	if c.RecvQueueSize > MaxRecvQueueSize {
		return fmt.Errorf(
			"RecvQueueSize %d exceeds maximum allowed %d",
			c.RecvQueueSize,
			MaxRecvQueueSize,
		)
	}
	if c.PipelineBufferSize < 0 {
		return fmt.Errorf(
			"PipelineBufferSize %d must be non-negative",
			c.PipelineBufferSize,
		)
	}
	if c.PipelineDrainTimeout < 0 {
		return fmt.Errorf(
			"PipelineDrainTimeout %v must be non-negative",
			c.PipelineDrainTimeout,
		)
	}
	return nil
}

// WithAwaitReplyFunc specifies the callback invoked for an AwaitReply.
func WithAwaitReplyFunc(awaitReplyFunc AwaitReplyFunc) ChainSyncOptionFunc {
	return func(c *Config) {
		c.AwaitReplyFunc = awaitReplyFunc
	}
}

// WithIntersectFoundFunc specifies the callback invoked for IntersectFound.
func WithIntersectFoundFunc(
	intersectFoundFunc IntersectFoundFunc,
) ChainSyncOptionFunc {
	return func(c *Config) {
		c.IntersectFoundFunc = intersectFoundFunc
	}
}

// WithRollBackwardFunc specifies the RollBackward callback function
func WithRollBackwardFunc(
	rollBackwardFunc RollBackwardFunc,
) ChainSyncOptionFunc {
	return func(c *Config) {
		c.RollBackwardFunc = rollBackwardFunc
	}
}

// WithRollForwardFunc specifies the RollForward callback function. This will provided a parsed header or block
func WithRollForwardFunc(rollForwardFunc RollForwardFunc) ChainSyncOptionFunc {
	return func(c *Config) {
		c.RollForwardFunc = rollForwardFunc
	}
}

// WithRollForwardRawFunc specifies the RollForwardRaw callback function. This will provide the raw header or block
func WithRollForwardRawFunc(
	rollForwardRawFunc RollForwardRawFunc,
) ChainSyncOptionFunc {
	return func(c *Config) {
		c.RollForwardRawFunc = rollForwardRawFunc
	}
}

// WithFindIntersectFunc specifies the FindIntersect callback function
func WithFindIntersectFunc(
	findIntersectFunc FindIntersectFunc,
) ChainSyncOptionFunc {
	return func(c *Config) {
		c.FindIntersectFunc = findIntersectFunc
	}
}

// WithRequestNextFunc specifies the RequestNext callback function
func WithRequestNextFunc(requestNextFunc RequestNextFunc) ChainSyncOptionFunc {
	return func(c *Config) {
		c.RequestNextFunc = requestNextFunc
	}
}

// WithIntersectTimeout specifies the timeout for intersect operations
func WithIntersectTimeout(timeout time.Duration) ChainSyncOptionFunc {
	return func(c *Config) {
		c.IntersectTimeout = timeout
	}
}

// WithIdleTimeout specifies the timeout for the Idle state (client agency).
// A non-zero value overrides the protocol default. This is primarily useful
// for the server side where the client may take a long time to send the next
// request.
func WithIdleTimeout(timeout time.Duration) ChainSyncOptionFunc {
	return func(c *Config) {
		c.IdleTimeout = timeout
	}
}

// WithBlockTimeout specifies the timeout for block fetch operations
func WithBlockTimeout(timeout time.Duration) ChainSyncOptionFunc {
	return func(c *Config) {
		c.BlockTimeout = timeout
	}
}

// WithPostQuantum sizes node-to-node ingress for post-quantum headers.
func WithPostQuantum() ChainSyncOptionFunc {
	return func(c *Config) {
		c.PostQuantum = true
	}
}

// WithByronSlotsPerEpoch sets the Byron epoch length used for ChainSync points.
// Zero selects the legacy mainnet value.
func WithByronSlotsPerEpoch(slotsPerEpoch uint64) ChainSyncOptionFunc {
	return func(c *Config) {
		c.ByronSlotsPerEpoch = slotsPerEpoch
	}
}

// WithPipelineLimit specifies the maximum number of block requests to
// pipeline. The client pipelines fewer near the server's tip: one per block it
// is behind, so at the tip a single request is outstanding.
func WithPipelineLimit(limit int) ChainSyncOptionFunc {
	return func(c *Config) {
		if limit < 0 {
			panic(
				fmt.Sprintf(
					"PipelineLimit %d must be non-negative",
					limit,
				),
			)
		}
		if limit > MaxPipelineLimit {
			panic(
				fmt.Sprintf(
					"PipelineLimit %d exceeds maximum %d",
					limit,
					MaxPipelineLimit,
				),
			)
		}
		c.PipelineLimit = limit
	}
}

// WithRecvQueueSize specifies the size of the received messages queue
func WithRecvQueueSize(size int) ChainSyncOptionFunc {
	return func(c *Config) {
		if size < 0 {
			panic(
				fmt.Sprintf(
					"RecvQueueSize %d must be non-negative",
					size,
				),
			)
		}
		if size > MaxRecvQueueSize {
			panic(
				fmt.Sprintf(
					"RecvQueueSize %d exceeds maximum %d",
					size,
					MaxRecvQueueSize,
				),
			)
		}
		c.RecvQueueSize = size
	}
}

// WithPipeline sets the block processing pipeline for parallel block handling.
// TrustedDecodeOnly and HeaderOnly pipelines are rejected because they do not
// perform authoritative ordered ledger validation.
func WithPipeline(p *pipeline.BlockPipeline) ChainSyncOptionFunc {
	return func(c *Config) {
		c.Pipeline = p
	}
}

// WithPipelineBufferSize sets the prefetch buffer size when pipeline is enabled.
func WithPipelineBufferSize(size int) ChainSyncOptionFunc {
	return func(c *Config) {
		if size < 0 {
			panic(
				fmt.Sprintf(
					"PipelineBufferSize %d must be non-negative",
					size,
				),
			)
		}
		c.PipelineBufferSize = size
	}
}

// WithPipelineDrainTimeout sets the timeout for draining the pipeline before rollback.
func WithPipelineDrainTimeout(timeout time.Duration) ChainSyncOptionFunc {
	return func(c *Config) {
		if timeout < 0 {
			panic(
				fmt.Sprintf(
					"PipelineDrainTimeout %v must be non-negative",
					timeout,
				),
			)
		}
		c.PipelineDrainTimeout = timeout
	}
}
