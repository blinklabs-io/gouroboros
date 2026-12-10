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

// Package blockfetch implements the Ouroboros Block Fetch mini-protocol.
// It provides client and server implementations for requesting and serving
// blocks over the network according to the Cardano Ouroboros specification.
package blockfetch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/blinklabs-io/gouroboros/connection"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/muxer"
	"github.com/blinklabs-io/gouroboros/pipeline"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

// ErrPipelineValidationRequired rejects pipelines that cannot validate peer blocks.
var ErrPipelineValidationRequired = errors.New(
	"peer block delivery requires a validating pipeline",
)

// ProtocolName is the name of the Block Fetch protocol.
const ProtocolName = "block-fetch"

// ProtocolId is the unique protocol identifier for Block Fetch.
const ProtocolId uint16 = 3

// StateIdle represents the Idle state in the Block Fetch protocol.
var StateIdle = protocol.NewState(1, "Idle")

// StateBusy represents the Busy state in the Block Fetch protocol.
var StateBusy = protocol.NewState(2, "Busy")

// StateStreaming represents the Streaming state in the Block Fetch protocol.
var StateStreaming = protocol.NewState(3, "Streaming")

// StateDone represents the Done state in the Block Fetch protocol.
var StateDone = protocol.NewState(4, "Done")

// StateMap defines the state transitions and agency for the Block Fetch protocol.
var StateMap = protocol.StateMap{
	StateIdle: protocol.StateMapEntry{
		Agency:                  protocol.AgencyClient,
		PendingMessageByteLimit: IdleMaxPendingMessageBytes,
		Transitions: []protocol.StateTransition{
			{
				MsgType:  MessageTypeRequestRange,
				NewState: StateBusy,
			},
			{
				MsgType:  MessageTypeClientDone,
				NewState: StateDone,
			},
		},
	},
	StateBusy: protocol.StateMapEntry{
		Agency:                  protocol.AgencyServer,
		PendingMessageByteLimit: BusyMaxPendingMessageBytes,
		Timeout:                 BusyTimeout, // Timeout for server to start batch or respond no blocks
		PipelinedMessageTypes:   []uint8{MessageTypeRequestRange},
		Transitions: []protocol.StateTransition{
			{
				MsgType:  MessageTypeStartBatch,
				NewState: StateStreaming,
			},
			{
				MsgType:  MessageTypeNoBlocks,
				NewState: StateIdle,
			},
		},
	},
	StateStreaming: protocol.StateMapEntry{
		Agency:                  protocol.AgencyServer,
		PendingMessageByteLimit: StreamingMaxPendingMessageBytes,
		Timeout:                 StreamingTimeout, // Timeout for server to send next block in batch
		PipelinedMessageTypes:   []uint8{MessageTypeRequestRange},
		Transitions: []protocol.StateTransition{
			{
				MsgType:  MessageTypeBlock,
				NewState: StateStreaming,
			},
			{
				MsgType:  MessageTypeBatchDone,
				NewState: StateIdle,
			},
		},
	},
	StateDone: protocol.StateMapEntry{
		Agency: protocol.AgencyNone,
	},
}

// BlockFetch provides a combined client and server for the Block Fetch protocol.
type BlockFetch struct {
	Client *Client // Block Fetch client
	Server *Server // Block Fetch server
}

// Config holds configuration options for the Block Fetch protocol.
type Config struct {
	// WriteRecorder opts into bounded connection-write observations for
	// client range requests. Nil leaves recording disabled.
	WriteRecorder *muxer.WriteRecorder
	// ReceiveRecorder opts into bounded body receipt and decode observations.
	// Nil leaves recording disabled.
	ReceiveRecorder *ReceiveRecorder
	// CompressionEnabled opts into network-wide experimental CIP-0150 at
	// Dijkstra protocol versions. All peers must use compatible settings.
	CompressionEnabled  bool
	BlockFunc           BlockFunc               // Callback for decoded blocks
	BlockRawFunc        BlockRawFunc            // Callback for raw block data
	BatchDoneFunc       BatchDoneFunc           // Callback when a batch is done
	RangeDoneFunc       RangeDoneFunc           // Callback when a pipelined range request completes
	RequestRangeFunc    RequestRangeFunc        // Callback for range requests
	BatchStartTimeout   time.Duration           // Timeout for starting a batch
	BlockTimeout        time.Duration           // Timeout for receiving a block
	RecvQueueSize       int                     // Size of the receive queue
	SkipBlockValidation bool                    // Skip block validation during parsing
	Pipeline            *pipeline.BlockPipeline // Pipeline enables the block processing pipeline for batch operations
	// RequestPipelining allows the client to keep more than one
	// MsgRequestRange outstanding through Client.RequestRange. This is
	// protocol request pipelining and is unrelated to Pipeline above, which
	// is a processing pipeline for blocks that have already been received.
	RequestPipelining bool
	// MaxInFlightBytes bounds the total expected size of the range requests
	// a pipelining client keeps outstanding. Zero means
	// DefaultMaxInFlightBytes.
	MaxInFlightBytes uint64
	// MaxBlocksPerRange bounds the number of blocks accepted for one range.
	// Zero uses DefaultMaxBlocksPerRange.
	MaxBlocksPerRange uint64
	// MaxRangeBytes bounds the cumulative complete encoded MsgBlock bytes
	// accepted for one range. Zero uses DefaultMaxRangeBytes.
	MaxRangeBytes uint64
	// RangeTimeout bounds one range from admission through completion. Zero
	// uses DefaultRangeTimeout.
	RangeTimeout time.Duration
	// ByronSlotsPerEpoch selects the Byron epoch length used when correlating
	// fetched blocks with protocol points. Connections apply a non-zero value
	// to both BlockFetch and ChainSync. Zero uses the legacy value.
	ByronSlotsPerEpoch uint64
	// IngressLimit overrides the base number of block-fetch payload bytes
	// the muxer may hold before delivering them to the protocol. Zero uses
	// the protocol's default ingress limit.
	IngressLimit int
	// BlockPreDecodeFunc, when set, receives each block the client gets,
	// with its type and raw CBOR, before the client decodes it or submits it
	// to the pipeline. A non-nil error fails the request, and the block is
	// neither decoded nor delivered.
	BlockPreDecodeFunc BlockPreDecodeFunc
}

// MaxRecvQueueSize is the maximum allowed receive queue size (messages).
const MaxRecvQueueSize = 512

// DefaultRecvQueueSize is the default receive queue size.
const DefaultRecvQueueSize = 384

// StreamingMaxPendingMessageBytes is the maximum allowed pending message bytes when in the Streaming state
const StreamingMaxPendingMessageBytes = 2500000

// IdleMaxPendingMessageBytes is the maximum allowed pending message bytes
// in the Idle state. Only control messages (MsgRequestRange, MsgClientDone)
// are sent in this state, so the limit can be small.
const IdleMaxPendingMessageBytes = 65535

// PipelinedIdleMaxPendingMessageBytes is the pending message byte limit used
// for the Idle state by a client with RequestPipelining enabled. With more
// than one request outstanding, the peer's MsgBlock for the next request can
// arrive while the local state machine is momentarily back in Idle, between
// the previous MsgBatchDone and the deferred transition for the next
// MsgRequestRange. The Idle limit therefore has to admit a block, for the
// same reason BusyMaxPendingMessageBytes does.
const PipelinedIdleMaxPendingMessageBytes = StreamingMaxPendingMessageBytes

// BusyMaxPendingMessageBytes is the maximum allowed pending message bytes
// in the Busy state. This must match StreamingMaxPendingMessageBytes because
// MsgBlock can arrive while the protocol state machine is still in Busy
// (before recvLoop processes MsgStartBatch to transition to Streaming),
// creating a race between muxerRecvLoop limit checks and state transitions.
const BusyMaxPendingMessageBytes = StreamingMaxPendingMessageBytes

// DefaultRequestExpectedBytes is one maximum-size mainnet block body
// (maxBlockBodySize = 88 KiB), the unit DefaultMaxInFlightBytes is sized in.
// A range request without an estimate is not assumed to be this size; see
// RangeRequest.ExpectedBytes.
const DefaultRequestExpectedBytes uint64 = 88 * 1024

// DefaultMaxInFlightBytes is the default bound on the total expected size of
// outstanding pipelined range requests. It matches the ingress allowance
// cardano-node sizes for block-fetch in blockFetchProtocolLimits:
// blockFetchPipeliningMax (100) times the maximum block body size (88 KiB).
const DefaultMaxInFlightBytes uint64 = 100 * DefaultRequestExpectedBytes

// DefaultMaxBlocksPerRange admits one inclusive Cardano security window: the
// caller's starting block plus the default number of pending blocks.
const DefaultMaxBlocksPerRange uint64 = pipeline.DefaultMaxPendingBlocks + 1

// DefaultMaxRangeBytes admits DefaultMaxBlocksPerRange maximum-size mainnet
// block bodies, with the same 10% allowance used by the block-fetch ingress
// limit.
const DefaultMaxRangeBytes uint64 = DefaultMaxBlocksPerRange * DefaultRequestExpectedBytes * 11 / 10

// DefaultRangeTimeout admits the batch-start timeout, a full streaming timeout
// for every block allowed by DefaultMaxBlocksPerRange, and the final BatchDone.
const DefaultRangeTimeout = BusyTimeout +
	time.Duration(DefaultMaxBlocksPerRange+1)*StreamingTimeout

// IngressLimit is the base limit on block-fetch payload, in bytes, the muxer
// holds for a client between reading it from the connection and the protocol
// taking it: the reference implementation's blockFetchProtocolLimits, the
// larger of ten 2,097,154-byte blocks and 100 blocks of 90,112 bytes, plus its
// 10% safety margin. A client raises its limit above this while its
// estimated outstanding requests may draw more (see Client.RequestRange),
// so a well-behaved peer never reaches it, and a peer sending more than was
// asked for fails the connection instead of being buffered without bound.
// While an unestimated request is outstanding, ingress past the limit
// instead pauses the connection's reads until the client catches up (see
// RangeRequest.ExpectedBytes).
const IngressLimit = 10 * 2_097_154 * 11 / 10

// BusyTimeout is the timeout for the server to start a batch or respond no
// blocks: the reference implementation's longWait, and the NewConfig default
// for Config.BatchStartTimeout.
const BusyTimeout = 60 * time.Second

// StreamingTimeout is the timeout for the server to send the next block in a
// batch: the reference implementation's longWait, and the NewConfig default
// for Config.BlockTimeout.
const StreamingTimeout = 60 * time.Second

// CallbackContext provides context for Block Fetch callbacks.
type CallbackContext struct {
	ConnectionId connection.ConnectionId // Connection ID
	Client       *Client                 // Client instance (if applicable)
	Server       *Server                 // Server instance (if applicable)
	// RequestId identifies the client range request that produced this
	// callback. Requests are numbered from 1 in the order they were sent,
	// and block-fetch responses are ordered, so this attributes each block
	// and completion to the MsgRequestRange that asked for it. It is zero
	// for server-side callbacks.
	RequestId uint64
	// RequestToken is the RangeRequest.Token of the request that produced
	// this callback, reported for every block of the range and for the
	// RangeDoneFunc call that completes it. It is opaque to the client, not
	// sent on the wire and not checked for uniqueness. It is zero for
	// server-side callbacks, for requests made without a token and for
	// ranges requested through GetBlockRange or GetBlock.
	RequestToken uint64
	// ReceiveObservationID joins this body callback to a ReceiveRecord. It is
	// zero when receive recording is disabled or for non-body callbacks.
	ReceiveObservationID uint64
	// ReceivedAt is the outer Block message's receipt before the receive queue
	// and this client's block decoder. It is zero without receive recording.
	ReceivedAt time.Time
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

// BlockFunc is a callback for handling decoded blocks.
type BlockFunc func(CallbackContext, uint, ledger.Block) error

// BlockRawFunc is a callback for handling raw block data.
type BlockRawFunc func(CallbackContext, uint, []byte) error

// BlockPreDecodeFunc is a callback that can refuse a received block, from
// its type and raw CBOR, before the client decodes it. See
// Config.BlockPreDecodeFunc.
type BlockPreDecodeFunc func(CallbackContext, uint, []byte) error

// BatchDoneFunc is a callback invoked when a batch is complete. It is not
// used for requests made through Client.RequestRange, which report
// completion through RangeDoneFunc instead.
type BatchDoneFunc func(CallbackContext) error

// RangeDoneFunc is a callback invoked exactly once for each request for which
// Client.RequestRange returned an id, and never for a call that returned an
// error. It can run before RequestRange returns. The error is nil when the
// peer completed the batch, and otherwise reports why the request will not be
// completed: the range was unavailable, the peer violated the protocol, or the
// protocol shut down with the request still outstanding.
type RangeDoneFunc func(CallbackContext, error) error

// RequestRangeFunc is a callback for handling block range requests.
type RequestRangeFunc func(CallbackContext, pcommon.Point, pcommon.Point) error

// New creates a new BlockFetch instance with the given protocol options and configuration.
func New(protoOptions protocol.ProtocolOptions, cfg *Config) *BlockFetch {
	b := &BlockFetch{
		Client: NewClient(protoOptions, cfg),
		Server: NewServer(protoOptions, cfg),
	}
	return b
}

// BlockFetchOptionFunc is a function that modifies a BlockFetch Config.
type BlockFetchOptionFunc func(*Config)

// NewConfig creates a new Config for Block Fetch, applying any provided option functions.
// It returns an error if the resulting configuration is invalid.
func NewConfig(options ...BlockFetchOptionFunc) (Config, error) {
	c := Config{
		BatchStartTimeout: BusyTimeout,
		BlockTimeout:      StreamingTimeout,
		RecvQueueSize:     DefaultRecvQueueSize,
		MaxInFlightBytes:  DefaultMaxInFlightBytes,
		MaxBlocksPerRange: DefaultMaxBlocksPerRange,
		MaxRangeBytes:     DefaultMaxRangeBytes,
		RangeTimeout:      DefaultRangeTimeout,
	}
	// Apply provided options functions
	for _, option := range options {
		option(&c)
	}

	// Validate configuration against protocol limits
	if err := c.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid BlockFetch configuration: %w", err)
	}

	return c, nil
}

// validate checks that the configuration values are within protocol limits.
func (c *Config) validate() error {
	if c.Pipeline != nil && !c.Pipeline.ValidatesPeerBlocks() {
		return ErrPipelineValidationRequired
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
	if c.RangeTimeout < 0 {
		return fmt.Errorf(
			"RangeTimeout %s must be non-negative",
			c.RangeTimeout,
		)
	}
	return nil
}

// WithCompressionEnabled enables experimental CIP-0150 block transfers.
func WithCompressionEnabled(enabled bool) BlockFetchOptionFunc {
	return func(c *Config) { c.CompressionEnabled = enabled }
}

// WithBlockFunc sets the BlockFunc callback in the Config.
func WithBlockFunc(blockFunc BlockFunc) BlockFetchOptionFunc {
	return func(c *Config) {
		c.BlockFunc = blockFunc
	}
}

// WithBlockRawFunc sets the BlockRawFunc callback in the Config.
func WithBlockRawFunc(blockRawFunc BlockRawFunc) BlockFetchOptionFunc {
	return func(c *Config) {
		c.BlockRawFunc = blockRawFunc
	}
}

// WithBlockPreDecodeFunc sets the BlockPreDecodeFunc callback in the Config.
func WithBlockPreDecodeFunc(
	blockPreDecodeFunc BlockPreDecodeFunc,
) BlockFetchOptionFunc {
	return func(c *Config) {
		c.BlockPreDecodeFunc = blockPreDecodeFunc
	}
}

// WithWriteRecorder enables bounded range-request connection-write recording.
// The recorder is shared safely across connections and client restarts.
func WithWriteRecorder(recorder *muxer.WriteRecorder) BlockFetchOptionFunc {
	return func(c *Config) { c.WriteRecorder = recorder }
}

// WithReceiveRecorder enables bounded body receipt and decode observations.
func WithReceiveRecorder(recorder *ReceiveRecorder) BlockFetchOptionFunc {
	return func(c *Config) { c.ReceiveRecorder = recorder }
}

// WithRangeDoneFunc sets the RangeDoneFunc callback in the Config.
func WithRangeDoneFunc(rangeDoneFunc RangeDoneFunc) BlockFetchOptionFunc {
	return func(c *Config) {
		c.RangeDoneFunc = rangeDoneFunc
	}
}

// WithRequestPipelining enables or disables client request pipelining, which
// allows Client.RequestRange to keep multiple MsgRequestRange outstanding.
func WithRequestPipelining(enabled bool) BlockFetchOptionFunc {
	return func(c *Config) {
		c.RequestPipelining = enabled
	}
}

// WithMaxInFlightBytes sets the bound on the total expected size of
// outstanding pipelined range requests. Zero selects
// DefaultMaxInFlightBytes.
func WithMaxInFlightBytes(maxBytes uint64) BlockFetchOptionFunc {
	return func(c *Config) {
		c.MaxInFlightBytes = maxBytes
	}
}

// WithMaxBlocksPerRange sets the cumulative block limit for one range. Zero
// selects DefaultMaxBlocksPerRange.
func WithMaxBlocksPerRange(maxBlocks uint64) BlockFetchOptionFunc {
	return func(c *Config) {
		c.MaxBlocksPerRange = maxBlocks
	}
}

// WithMaxRangeBytes sets the cumulative encoded-byte limit for one range.
// Zero selects DefaultMaxRangeBytes.
func WithMaxRangeBytes(maxBytes uint64) BlockFetchOptionFunc {
	return func(c *Config) {
		c.MaxRangeBytes = maxBytes
	}
}

// WithRangeTimeout sets the total lifetime limit for one range. Zero selects
// DefaultRangeTimeout.
func WithRangeTimeout(timeout time.Duration) BlockFetchOptionFunc {
	return func(c *Config) {
		c.RangeTimeout = timeout
	}
}

// WithIngressLimit sets the base block-fetch ingress limit in bytes.
// Zero selects the protocol's default limit.
func WithIngressLimit(limit int) BlockFetchOptionFunc {
	return func(c *Config) {
		c.IngressLimit = limit
	}
}

// WithByronSlotsPerEpoch sets the Byron epoch length used for block points.
// Zero selects the legacy mainnet value.
func WithByronSlotsPerEpoch(slotsPerEpoch uint64) BlockFetchOptionFunc {
	return func(c *Config) {
		c.ByronSlotsPerEpoch = slotsPerEpoch
	}
}

// WithBatchDoneFunc sets the BatchDoneFunc callback in the Config.
func WithBatchDoneFunc(batchDoneFunc BatchDoneFunc) BlockFetchOptionFunc {
	return func(c *Config) {
		c.BatchDoneFunc = batchDoneFunc
	}
}

// WithRequestRangeFunc sets the RequestRangeFunc callback in the Config.
func WithRequestRangeFunc(
	requestRangeFunc RequestRangeFunc,
) BlockFetchOptionFunc {
	return func(c *Config) {
		c.RequestRangeFunc = requestRangeFunc
	}
}

// WithBatchStartTimeout sets the batch start timeout in the Config.
func WithBatchStartTimeout(timeout time.Duration) BlockFetchOptionFunc {
	return func(c *Config) {
		c.BatchStartTimeout = timeout
	}
}

// WithBlockTimeout sets the block timeout in the Config.
func WithBlockTimeout(timeout time.Duration) BlockFetchOptionFunc {
	return func(c *Config) {
		c.BlockTimeout = timeout
	}
}

// WithRecvQueueSize specifies the size of the received messages queue in the Config.
// Validation is deferred to NewConfig; invalid values are caught there.
func WithRecvQueueSize(size int) BlockFetchOptionFunc {
	return func(c *Config) {
		c.RecvQueueSize = size
	}
}

// WithPipeline sets the block processing pipeline in the Config.
// When a pipeline is configured, received blocks are submitted to the pipeline
// for parallel decoding, validation, and ordered application instead of being
// processed synchronously through callbacks.
// TrustedDecodeOnly and HeaderOnly pipelines are rejected because they do not
// perform authoritative ordered ledger validation.
func WithPipeline(p *pipeline.BlockPipeline) BlockFetchOptionFunc {
	return func(c *Config) {
		c.Pipeline = p
	}
}
