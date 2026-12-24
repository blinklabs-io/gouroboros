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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/blinklabs-io/gouroboros/ledger"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

// ErrPipelineStopped is returned when trying to submit to a stopped pipeline.
var ErrPipelineStopped = errors.New("pipeline is stopped")

// ErrPipelineNotStarted is returned when trying to use a pipeline that hasn't been started.
var ErrPipelineNotStarted = errors.New("pipeline not started")

// ErrWaitForDrainInApplyFunc is returned by WaitForDrain when it is called
// with an item's ApplyContext before Stop: the blocks it would wait for can
// only complete after the calling ApplyFunc returns.
var ErrWaitForDrainInApplyFunc = errors.New(
	"pipeline: WaitForDrain from ApplyFunc cannot wait for its own runner",
)

// ErrRawCborBudgetExceeded is returned when one block's retained full CBOR
// copies cannot fit within the pipeline byte budget.
var ErrRawCborBudgetExceeded = errors.New(
	"pipeline: raw CBOR byte budget exceeded",
)

// ErrMissingVerifyConfigProvider indicates missing ordered ledger state.
var ErrMissingVerifyConfigProvider = errors.New(
	"ordered verification config provider is required",
)

// ErrInvalidPipelineMode indicates incompatible processing modes or callbacks.
var ErrInvalidPipelineMode = errors.New(
	"incompatible pipeline mode configuration",
)

// ValidatesPeerBlocks reports whether this pipeline performs authoritative
// ordered validation. Offline preparation modes must not consume peer blocks.
func (p *BlockPipeline) ValidatesPeerBlocks() bool {
	return p != nil && !p.config.TrustedDecodeOnly && !p.config.HeaderOnly
}

func (p *BlockPipeline) validateOrdered(
	ctx context.Context,
	item *BlockItem,
) error {
	config, err := p.config.VerifyConfigProvider(ctx, item)
	if err != nil {
		return fmt.Errorf(
			"BlockPipeline.validateOrdered: verify config provider: %w",
			err,
		)
	}
	if flag := validationBypassFlag(config); flag != "" {
		return &ValidationBypassError{Flag: flag}
	}
	// Only blocks received over node-to-client may carry inlined EB
	// transactions, whatever the provider returned.
	config.AllowCertifiedBlockInlinedTransactions = item.NodeToClient()
	if item.Block().Era().Id != ledger.EraIdByron {
		if config.LedgerState == nil {
			return errors.New("ordered validation requires ledger state")
		}
		if config.ProtocolParameters == nil {
			return errors.New("ordered validation requires protocol parameters")
		}
	}
	if err := p.validateKesLifetime(item.Block(), config); err != nil {
		return fmt.Errorf(
			"BlockPipeline.validateOrdered: validate kes lifetime: %w",
			err,
		)
	}
	return ledger.VerifyBlockState(item.Block(), config)
}

// validateKesLifetime applies the genesis MaxKesEvolutions bound that
// block-local validation cannot, since the bound comes from chain state.
// kes.VerifySignedKES only bounds the evolution by the key depth.
func (p *BlockPipeline) validateKesLifetime(
	block ledger.Block,
	config lcommon.VerifyConfig,
) error {
	if block.Era().Id == ledger.EraIdByron {
		return nil
	}
	header := block.Header()
	if config.MaxKesEvolutions == 0 {
		return lcommon.NewValidationError(
			lcommon.ValidationErrorTypeConfiguration,
			"MaxKesEvolutions is required for KES evolution validation",
			map[string]any{
				"slot":         header.SlotNumber(),
				"block_number": header.BlockNumber(),
				"era":          header.Era(),
			},
			nil,
		)
	}
	_, _, kesPeriod, err := ledger.ExtractKesFields(header)
	if err != nil {
		return fmt.Errorf(
			"BlockPipeline.validateKesLifetime: ledger extract kes fields: %w",
			err,
		)
	}
	if _, err := ledger.ValidateKesPeriod(
		kesPeriod,
		header.SlotNumber(),
		p.config.SlotsPerKesPeriod,
		config.MaxKesEvolutions,
	); err != nil {
		return lcommon.NewValidationError(
			lcommon.ValidationErrorTypeKES,
			"KES period outside operational certificate validity",
			map[string]any{
				"slot":                 header.SlotNumber(),
				"block_number":         header.BlockNumber(),
				"era":                  header.Era(),
				"kes_period":           kesPeriod,
				"slots_per_kes_period": p.config.SlotsPerKesPeriod,
				"max_kes_evolutions":   config.MaxKesEvolutions,
			},
			err,
		)
	}
	return nil
}

// ErrMissingEta0Provider is returned when validation is enabled but no Eta0Provider is configured.
var ErrMissingEta0Provider = errors.New(
	"pipeline: validation enabled but Eta0Provider not configured",
)

// ErrMissingBlockTypeResolver is returned when normal processing cannot bind
// a signed block header to the authoritative active era before typed decode.
var ErrMissingBlockTypeResolver = errors.New(
	"pipeline: block type resolver not configured",
)

// ErrInvalidSlotsPerKesPeriod is returned when validation cannot calculate a
// KES period because its configured slot interval is zero.
var ErrInvalidSlotsPerKesPeriod = errors.New(
	"pipeline: SlotsPerKesPeriod must be greater than zero",
)

// ErrMissingChainContextValidator is returned when ordered application lacks
// an authoritative chain-context validator.
var ErrMissingChainContextValidator = errors.New(
	"pipeline: chain-context validator not configured",
)

// ErrMissingApplyFunc is returned when ordered validation has no authoritative
// state commit function.
var ErrMissingApplyFunc = errors.New(
	"pipeline: apply function not configured",
)

// ErrBlockValidationRequired is returned when a non-decode-only pipeline has
// no block-local validation workers.
var ErrBlockValidationRequired = errors.New(
	"pipeline: block-local validation is required",
)

// ErrTrustedDecodeOnlyApply is returned when trusted decode-only mode is
// combined with an ApplyFunc.
var ErrTrustedDecodeOnlyApply = errors.New(
	"pipeline: trusted decode-only mode cannot apply blocks",
)

// ErrTrustedDecodeOnlyValidation is returned when trusted decode-only mode is
// combined with validation workers.
var ErrTrustedDecodeOnlyValidation = errors.New(
	"pipeline: trusted decode-only mode cannot run validation workers",
)

// ErrTrustedDecodeOnlyChainContext is returned when trusted decode-only mode
// is combined with a chain-context validator.
var ErrTrustedDecodeOnlyChainContext = errors.New(
	"pipeline: trusted decode-only mode cannot validate chain context",
)

// ErrTrustedDecodeOnlyBlockTypeResolver is returned when trusted decode-only
// mode is combined with an authoritative block type resolver.
var ErrTrustedDecodeOnlyBlockTypeResolver = errors.New(
	"pipeline: trusted decode-only mode cannot resolve authoritative block types",
)

// TrustedDecodeOnlyChainContextError identifies an invalid trusted decode-only
// configuration that also supplies a chain-context validator.
type TrustedDecodeOnlyChainContextError struct{}

func (*TrustedDecodeOnlyChainContextError) Error() string {
	return ErrTrustedDecodeOnlyChainContext.Error()
}

func (*TrustedDecodeOnlyChainContextError) Unwrap() error {
	return ErrTrustedDecodeOnlyChainContext
}

// ErrBodyHashValidationRequired is returned when a normal pipeline attempts
// to skip block body binding during decode.
var ErrBodyHashValidationRequired = errors.New(
	"pipeline: body hash validation is required",
)

// ErrValidationBypassConfigured is returned when normal mode configures a
// block-validation bypass.
var ErrValidationBypassConfigured = errors.New(
	"pipeline: block-validation bypass configured",
)

// ValidationBypassError identifies the VerifyConfig flag that would bypass a
// required normal-mode validation.
type ValidationBypassError struct {
	Flag string
}

func (e *ValidationBypassError) Error() string {
	return fmt.Sprintf(
		"%s: VerifyConfig.%s",
		ErrValidationBypassConfigured,
		e.Flag,
	)
}

func (*ValidationBypassError) Unwrap() error {
	return ErrValidationBypassConfigured
}

func validationBypassFlag(config lcommon.VerifyConfig) string {
	switch {
	case config.SkipHeaderValidation:
		return "SkipHeaderValidation"
	case config.SkipBodyHashValidation:
		return "SkipBodyHashValidation"
	case config.SkipTransactionValidation:
		return "SkipTransactionValidation"
	case config.SkipStakePoolValidation:
		return "SkipStakePoolValidation"
	case config.SkipBlockLimitsValidation:
		return "SkipBlockLimitsValidation"
	case config.SkipKesEvolutionsValidation:
		return "SkipKesEvolutionsValidation"
	default:
		return ""
	}
}

// closedResultsChan is a closed channel returned by Results() before Start() is called.
// This prevents callers from blocking indefinitely on a nil channel.
var closedResultsChan = func() <-chan *BlockItem {
	ch := make(chan *BlockItem)
	close(ch)
	return ch
}()

// newNotStartedErrorsChan creates a fresh channel that yields ErrPipelineNotStarted once.
// Each call creates a new channel to ensure all callers receive the error.
func newNotStartedErrorsChan() <-chan error {
	ch := make(chan error, 1)
	ch <- ErrPipelineNotStarted
	close(ch)
	return ch
}

// BlockPipeline orchestrates the block processing pipeline.
type BlockPipeline struct {
	config PipelineConfig

	// Stages
	decodeStage   *DecodeStage
	validateStage *ValidateStage
	applyStage    *ApplyStage

	// Worker pools and runners
	decodePool   *StageWorkerPool
	validatePool *StageWorkerPool
	applyRunner  *ApplyStageRunner

	// Channels
	submitChan    chan *BlockItem
	decodedChan   chan *BlockItem
	validatedChan chan *BlockItem
	resultsQueue  chan *BlockItem
	resultsChan   chan *BlockItem
	drainResults  chan chan []*BlockItem
	errorsChan    chan error
	resultsDone   chan struct{}

	// applyCtx is the context every submitted item's ApplyContext returns.
	// Its value under applyMarkerKey is this pipeline.
	applyCtx context.Context

	// losslessResults is set by Start: WithLosslessResults, or a pipeline
	// without an ApplyFunc, whose only output is Results.
	losslessResults bool

	// Metrics
	metrics *PipelineMetrics

	// State
	sequenceCounter   atomic.Uint64
	completedSequence atomic.Uint64
	ctx               context.Context
	cancel            context.CancelFunc
	started           atomic.Bool
	stopping          atomic.Bool
	stopped           atomic.Bool
	wg                sync.WaitGroup
	// mu serializes Start with requestStop and guards teardownStarted and
	// stopRequestedClosed. What Start sets up is read without mu once started
	// is true.
	mu sync.Mutex
	// teardownStarted is set, under mu, by the first Stop after Start, or by
	// the watcher once the context given to Start has ended; that call starts
	// the teardown goroutine, which closes teardownDone.
	teardownStarted bool
	teardownDone    chan struct{}
	// stopRequested is closed, under mu, by the first Stop after Start; it
	// ends the watch on the context given to Start. watcherDone is closed
	// when that watcher returns.
	stopRequested       chan struct{}
	stopRequestedClosed bool
	watcherDone         chan struct{}

	// fatalErrMu guards fatalErr.
	fatalErrMu sync.RWMutex
	fatalErr   error
	// submitGate serializes successful submissions and Fence boundaries.
	// Its channel form lets Fence stop waiting when its context is canceled.
	submitGate chan struct{}
	// completionMu guards completionChan. completedSequence is atomic and is
	// stored before the channel is closed, so a waiter that checks it and
	// takes the channel under completionMu cannot miss an advance.
	completionMu   sync.Mutex
	completionChan chan struct{}
	// rawBudgetMu guards rawBytesInUse and rawBytesFreed.
	rawBudgetMu   sync.Mutex
	rawBytesInUse uint64
	rawBytesFreed chan struct{}
	// activeItemsMu guards activeItems.
	activeItemsMu sync.Mutex
	activeItems   map[*BlockItem]struct{}
	// Test hooks must be installed before Start. They make blocked Submit/Fence
	// interleavings deterministic without changing production behavior.
	testSubmitLocked func()
	// testRawBudgetWait is called immediately before Submit waits for retained
	// CBOR budget. It is nil in production.
	testRawBudgetWait func()
	// testSubmitReady is called after Submit's cancellation and stopping checks,
	// immediately before its enqueue select. It is nil in production and lets
	// tests synchronize cancellation at the backpressure boundary.
	testSubmitReady   func()
	testFenceBoundary func(uint64)
	testProcessedFunc func(uint64)
	testResultHandoff func(*BlockItem)
}

// applyMarkerKey is the context key under which an item's ApplyContext
// carries the pipeline whose ApplyFunc is handling it.
type applyMarkerKey struct{}

// calledFromApplyFunc reports whether ctx is, or derives from, the
// ApplyContext of an item of this pipeline: the caller may be this
// pipeline's apply runner, so it must not wait for that runner.
func (p *BlockPipeline) calledFromApplyFunc(ctx context.Context) bool {
	return ctx.Value(applyMarkerKey{}) == p
}

// NewBlockPipeline creates a new BlockPipeline using functional options.
// Use With* options to customize the pipeline configuration.
//
// Example:
//
//	p := NewBlockPipeline(
//	    WithDecodeWorkers(4),
//	    WithTrustedDecodeOnly(),
//	)
func NewBlockPipeline(opts ...PipelineOption) *BlockPipeline {
	config := DefaultPipelineConfig()
	for _, opt := range opts {
		opt(&config)
	}
	p := &BlockPipeline{
		config:        config,
		metrics:       NewPipelineMetrics(config.MetricsWindowSize),
		submitGate:    make(chan struct{}, 1),
		rawBytesFreed: make(chan struct{}),
		activeItems:   make(map[*BlockItem]struct{}),
	}
	p.applyCtx = context.WithValue(context.Background(), applyMarkerKey{}, p)
	p.teardownDone = make(chan struct{})
	p.submitGate <- struct{}{}
	return p
}

func (p *BlockPipeline) maxRawCborBytes() uint64 {
	if p.config.MaxRawCborBytes == 0 {
		return DefaultMaxRawCborBytes
	}
	return p.config.MaxRawCborBytes
}

func (p *BlockPipeline) reserveRawCborBytes(
	ctx context.Context,
	bytes uint64,
) error {
	limit := p.maxRawCborBytes()
	if bytes > limit {
		return fmt.Errorf(
			"%w: block requires %d bytes (limit %d)",
			ErrRawCborBudgetExceeded,
			bytes,
			limit,
		)
	}
	for {
		p.rawBudgetMu.Lock()
		if p.rawBytesInUse <= limit && bytes <= limit-p.rawBytesInUse {
			p.rawBytesInUse += bytes
			p.rawBudgetMu.Unlock()
			return nil
		}
		freed := p.rawBytesFreed
		if freed == nil {
			freed = make(chan struct{})
			p.rawBytesFreed = freed
		}
		p.rawBudgetMu.Unlock()
		if p.testRawBudgetWait != nil {
			p.testRawBudgetWait()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.ctx.Done():
			return ErrPipelineStopped
		case <-freed:
		}
	}
}

func (p *BlockPipeline) releaseRawCborBytes(bytes uint64) {
	if bytes == 0 {
		return
	}
	p.rawBudgetMu.Lock()
	if bytes >= p.rawBytesInUse {
		p.rawBytesInUse = 0
	} else {
		p.rawBytesInUse -= bytes
	}
	if p.rawBytesFreed != nil {
		close(p.rawBytesFreed)
	}
	p.rawBytesFreed = make(chan struct{})
	p.rawBudgetMu.Unlock()
}

func (p *BlockPipeline) trackItem(item *BlockItem, retainedBytes uint64) {
	p.activeItemsMu.Lock()
	if p.activeItems == nil {
		p.activeItems = make(map[*BlockItem]struct{})
	}
	p.activeItems[item] = struct{}{}
	p.activeItemsMu.Unlock()
	item.setReleaseFunc(retainedBytes, func(bytes uint64) {
		p.activeItemsMu.Lock()
		delete(p.activeItems, item)
		p.activeItemsMu.Unlock()
		p.releaseRawCborBytes(bytes)
	})
}

func (p *BlockPipeline) markItemDelivered(item *BlockItem) {
	item.releaseReservation()
}

func (p *BlockPipeline) releaseActiveItems() {
	p.activeItemsMu.Lock()
	items := make([]*BlockItem, 0, len(p.activeItems))
	for item := range p.activeItems {
		items = append(items, item)
	}
	p.activeItemsMu.Unlock()
	for _, item := range items {
		item.Release()
	}
}

func (p *BlockPipeline) lockSubmit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.ctx.Err() != nil {
		return p.stoppedError()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return p.stoppedError()
	case <-p.submitGate:
	}

	if err := ctx.Err(); err != nil {
		p.unlockSubmit()
		return err
	}
	if p.ctx.Err() != nil {
		p.unlockSubmit()
		return p.stoppedError()
	}
	return nil
}

func (p *BlockPipeline) unlockSubmit() {
	p.submitGate <- struct{}{}
}

// waitForPendingCapacity applies backpressure before Submit assigns a sequence.
// One additional accepted sequence is allowed beyond the pending limit so the
// missing earliest sequence can be in flight while MaxPendingBlocks later
// sequences wait in ApplyStage.
func (p *BlockPipeline) waitForPendingCapacity(ctx context.Context) error {
	if p.config.MaxPendingBlocks <= 0 {
		return nil
	}
	maxPending := uint64(p.config.MaxPendingBlocks)
	for {
		p.completionMu.Lock()
		submitted := p.sequenceCounter.Load()
		completed := p.completedSequence.Load()
		if submitted <= completed || submitted-completed <= maxPending {
			p.completionMu.Unlock()
			return nil
		}
		completionChan := p.completionChan
		p.completionMu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.ctx.Done():
			return p.stoppedError()
		case <-completionChan:
		}
	}
}

// Start starts the pipeline processing.
func (p *BlockPipeline) Start(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.stopping.Load() || p.stopped.Load() {
		return ErrPipelineStopped
	}

	if p.started.Load() {
		return nil // Already started
	}

	// Validate configuration.
	trustedDecodeOnly := p.config.TrustedDecodeOnly
	headerOnly := p.config.HeaderOnly
	validationEnabled := p.config.ValidateWorkers > 0
	if headerOnly && (trustedDecodeOnly || p.config.ApplyFunc != nil ||
		p.config.ChainContextValidator != nil || p.config.VerifyConfigProvider != nil) {
		return ErrInvalidPipelineMode
	}
	if trustedDecodeOnly {
		if p.config.ApplyFunc != nil {
			return ErrTrustedDecodeOnlyApply
		}
		if validationEnabled {
			return ErrTrustedDecodeOnlyValidation
		}
		if p.config.ChainContextValidator != nil {
			return &TrustedDecodeOnlyChainContextError{}
		}
		if p.config.BlockTypeResolver != nil {
			return ErrTrustedDecodeOnlyBlockTypeResolver
		}
	} else {
		if !validationEnabled {
			return ErrBlockValidationRequired
		}
		if p.config.Eta0Provider == nil {
			return ErrMissingEta0Provider
		}
		if !headerOnly && p.config.ChainContextValidator == nil {
			return ErrMissingChainContextValidator
		}
		if !headerOnly && p.config.ApplyFunc == nil {
			return ErrMissingApplyFunc
		}
		if p.config.SkipBodyHashValidation {
			return ErrBodyHashValidationRequired
		}
		if flag := validationBypassFlag(p.config.VerifyConfig); !headerOnly && flag != "" {
			return &ValidationBypassError{Flag: flag}
		}
		if p.config.SlotsPerKesPeriod == 0 {
			return ErrInvalidSlotsPerKesPeriod
		}
		if p.config.BlockTypeResolver == nil {
			return ErrMissingBlockTypeResolver
		}
		if !headerOnly && p.config.VerifyConfigProvider == nil {
			return ErrMissingVerifyConfigProvider
		}
	}

	p.losslessResults = p.config.LosslessResults || p.config.ApplyFunc == nil

	// Create cancellable context
	p.ctx, p.cancel = context.WithCancel(ctx)

	// Create channels
	bufSize := p.config.PrefetchBufferSize
	p.submitChan = make(chan *BlockItem, bufSize)
	p.decodedChan = make(chan *BlockItem, bufSize)
	p.resultsQueue = make(chan *BlockItem, bufSize)
	p.resultsChan = make(chan *BlockItem)
	p.drainResults = make(chan chan []*BlockItem)
	p.resultsDone = make(chan struct{})
	p.errorsChan = make(chan error, bufSize)

	// Create decode stage
	p.decodeStage = NewDecodeStage(p.config.SkipBodyHashValidation)
	p.decodeStage.SetBlockTypeResolver(p.config.BlockTypeResolver)
	p.applyStage = NewApplyStage(p.config.ApplyFunc, p.config.MaxPendingBlocks)
	p.applyStage.SetChainContextValidator(p.config.ChainContextValidator)
	p.applyStage.setTrustedDecodeOnly(trustedDecodeOnly)
	p.applyStage.headerOnly = headerOnly
	if !trustedDecodeOnly && !headerOnly {
		p.applyStage.orderedValidator = p.validateOrdered
	}
	// When validation is enabled, require items to have actually passed
	// validation before apply; ValidationError alone cannot distinguish
	// "passed" from "never ran"
	p.applyStage.SetRequireValidation(validationEnabled)

	// Create decode worker pool
	p.decodePool = NewStageWorkerPool(StageWorkerPoolConfig{
		Stage:         p.decodeStage,
		NumWorkers:    p.config.DecodeWorkers,
		Input:         p.submitChan,
		Output:        p.decodedChan,
		Errors:        p.errorsChan,
		RecordMetrics: DecodeMetricsRecorder(p.metrics),
	})

	// Determine input channel for apply stage
	var applyInput <-chan *BlockItem

	if validationEnabled {
		// Create validation stage
		p.validatedChan = make(chan *BlockItem, bufSize)
		p.validateStage = NewValidateStage(ValidateStageConfig{
			BlockLocal:        true,
			Eta0Provider:      p.config.Eta0Provider,
			SlotsPerKesPeriod: p.config.SlotsPerKesPeriod,
		})
		p.validatePool = NewStageWorkerPool(StageWorkerPoolConfig{
			Stage:         p.validateStage,
			NumWorkers:    p.config.ValidateWorkers,
			Input:         p.decodedChan,
			Output:        p.validatedChan,
			Errors:        p.errorsChan,
			RecordMetrics: ValidateMetricsRecorder(p.metrics),
			ShouldRecord:  RecordIfDecoded,
		})
		applyInput = p.validatedChan
	} else {
		// Skip validation - decoded blocks go directly to apply
		applyInput = p.decodedChan
	}

	p.applyRunner = NewApplyStageRunner(
		p.applyStage,
		applyInput,
		p.resultsQueue,
		p.errorsChan,
		bufSize, // Deprecated: pendingQueueSize is no longer used (kept for API compatibility)
	)
	p.applyRunner.SetMetrics(p.metrics)
	p.completionMu.Lock()
	p.completionChan = make(chan struct{})
	p.completedSequence.Store(0)
	p.completionMu.Unlock()
	processedFunc := p.markProcessed
	if p.testProcessedFunc != nil {
		processedFunc = p.testProcessedFunc
	}
	p.applyRunner.SetProcessedFunc(processedFunc)
	p.applyRunner.setFatalErrorFunc(p.setFatalError)
	p.applyRunner.setFatalFunc(p.cancel)

	// Start all stages
	// Note: p.ctx is derived from the passed ctx via context.WithCancel above
	p.decodePool.Start(p.ctx) //nolint:contextcheck
	if validationEnabled {
		p.validatePool.Start(p.ctx) //nolint:contextcheck
	}
	p.applyRunner.Start(p.ctx) //nolint:contextcheck
	go p.forwardResults()
	p.watcherDone = make(chan struct{})
	p.stopRequested = make(chan struct{})
	go p.watchParentCancel(ctx)

	// Start metrics collection goroutine
	p.wg.Add(1)
	go p.metricsCollector()

	p.started.Store(true)
	return nil
}

// pendingResult is a committed result waiting for the Results reader, with
// the CBOR bytes it retains.
type pendingResult struct {
	item  *BlockItem
	bytes uint64
}

// forwardResults moves committed results from the apply runner to the Results
// reader. It is always ready to receive from resultsQueue, so the runner, and
// therefore Fence and WaitForDrain, never wait for a reader. This follows
// ouroboros-consensus, where ChainDB followers pull and a slow or absent
// follower never holds back chain selection.
//
// Without a chain database behind it, a lagging reader cannot be served from
// storage, so undelivered results are bounded instead: at most
// PrefetchBufferSize items retaining at most MaxRawCborBytes. A result moves
// from the admission budget to this bound when the runner hands it over, so
// unread results never block Submit. Past either bound the oldest undelivered
// result is dropped, which keeps the most recent commit available to a late
// reader.
func (p *BlockPipeline) forwardResults() {
	defer close(p.resultsDone)
	defer close(p.resultsChan)
	maxItems := max(p.config.PrefetchBufferSize, 1)
	maxBytes := p.maxRawCborBytes()
	lossless := p.losslessResults
	// stopping is set once the pipeline context ends. Lossless mode then stops
	// holding the runner back, so Stop never waits for a reader that is gone.
	stopping := false
	done := p.ctx.Done()
	var pending []pendingResult
	var pendingBytes uint64
	pop := func() pendingResult {
		head := pending[0]
		pending[0] = pendingResult{}
		pending = pending[1:]
		pendingBytes -= head.bytes
		return head
	}
	accept := func(item *BlockItem) {
		// Read the size before returning the admission reservation, which
		// zeroes it.
		bytes := item.retainedBytes()
		p.markItemDelivered(item)
		pending = append(pending, pendingResult{item: item, bytes: bytes})
		pendingBytes += bytes
		// In lossless mode the receive case below is disabled while the queue
		// is full, so nothing is dropped before Stop begins.
		if lossless && !stopping {
			return
		}
		// The newest result always stays: admission already bounded its size
		// by MaxRawCborBytes.
		for len(pending) > maxItems ||
			(len(pending) > 1 && pendingBytes > maxBytes) {
			pop().item.Release()
			p.metrics.RecordResultDropped()
		}
	}
	for {
		// A nil channel disables the send case while nothing is pending.
		var out chan<- *BlockItem
		var head *BlockItem
		if len(pending) > 0 {
			out = p.resultsChan
			head = pending[0].item
		}
		// In lossless mode a full queue stops taking results, so the runner
		// waits for the reader instead of a result being dropped.
		in := p.resultsQueue
		if lossless && !stopping && len(pending) > 0 &&
			(len(pending) >= maxItems || pendingBytes >= maxBytes) {
			in = nil
		}
		select {
		case <-done:
			stopping = true
			done = nil
		case item, ok := <-in:
			if !ok {
				for len(pending) > 0 {
					pop().item.Release()
				}
				return
			}
			accept(item)
		case out <- head:
			pop()
			if p.testResultHandoff != nil {
				p.testResultHandoff(head)
			}
		case request := <-p.drainResults:
			// Include results the runner has already queued.
		queued:
			for {
				select {
				case item, ok := <-p.resultsQueue:
					if !ok {
						break queued
					}
					accept(item)
				default:
					break queued
				}
			}
			results := make([]*BlockItem, 0, len(pending))
			for len(pending) > 0 {
				results = append(results, pop().item)
			}
			request <- results
		}
	}
}

// Submit submits a new block for processing.
// This method is safe to call concurrently with Stop.
// The context allows callers to handle timeouts or cancellations when the
// pipeline is full and applying backpressure.
func (p *BlockPipeline) Submit(
	ctx context.Context,
	blockType uint,
	rawCbor []byte,
	tip pcommon.Tip,
) error {
	return p.submit(ctx, blockType, rawCbor, tip, false)
}

// SubmitNodeToClient is for a block received over node-to-client LocalChainSync.
// A CertRB also carries its EB's transactions,
// so the pipeline decodes and validates the block with
// common.VerifyConfig.AllowCertifiedBlockInlinedTransactions set.
func (p *BlockPipeline) SubmitNodeToClient(
	ctx context.Context,
	blockType uint,
	rawCbor []byte,
	tip pcommon.Tip,
) error {
	return p.submit(ctx, blockType, rawCbor, tip, true)
}

func (p *BlockPipeline) submit(
	ctx context.Context,
	blockType uint,
	rawCbor []byte,
	tip pcommon.Tip,
	nodeToClient bool,
) error {
	// Early checks for common cases (before acquiring lock)
	if !p.started.Load() {
		return ErrPipelineNotStarted
	}
	rawBytes := uint64(len(rawCbor))
	retainedBytes := saturatingDouble(rawBytes)
	if err := p.reserveRawCborBytes(ctx, retainedBytes); err != nil {
		return fmt.Errorf(
			"BlockPipeline.submit: reserve raw cbor bytes: %w",
			err,
		)
	}
	reservationOwned := true
	defer func() {
		if reservationOwned {
			p.releaseRawCborBytes(retainedBytes)
		}
	}()

	// The gate prevents Stop from closing submitChan while a submission is in
	// flight. It also serializes the enqueue and sequence commit, so canceled
	// submissions cannot leave a sequence gap that would block ordered apply.
	if err := p.lockSubmit(ctx); err != nil {
		return fmt.Errorf("BlockPipeline.submit: lock submit: %w", err)
	}
	defer p.unlockSubmit()
	if p.testSubmitLocked != nil {
		p.testSubmitLocked()
	}
	if err := p.waitForPendingCapacity(ctx); err != nil {
		return fmt.Errorf(
			"BlockPipeline.submit: wait for pending capacity: %w",
			err,
		)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.ctx.Err() != nil || p.stopping.Load() || p.stopped.Load() {
		return p.stoppedError()
	}

	// Commit a sequence number only after its item was successfully enqueued.
	// Keeping the provisional ID under submitGate makes successful IDs unique and
	// contiguous in queue order, while canceled or backpressured submissions do
	// not create positions that Fence must wait for.
	sequence := p.sequenceCounter.Load()
	reserved := true
	item := NewBlockItem(blockType, rawCbor, tip, sequence)
	item.nodeToClient = nodeToClient
	item.applyCtx = p.applyCtx
	p.trackItem(item, retainedBytes)
	reservationOwned = false
	defer func() {
		if reserved {
			item.Release()
		}
	}()

	// Preserve cancellation precedence over an immediately writable input.
	// These checks are repeated under submitGate so cancellation that occurred
	// while acquiring the gate cannot lose a ready select tie to the enqueue.
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.ctx.Err() != nil {
		return p.stoppedError()
	}
	// Check stopping under the gate to ensure we don't race with Stop. This
	// follows the context checks so caller cancellation keeps precedence.
	if p.stopping.Load() || p.stopped.Load() {
		return p.stoppedError()
	}
	if p.testSubmitReady != nil {
		p.testSubmitReady()
	}

	select {
	case p.submitChan <- item:
		reserved = false
		p.sequenceCounter.Add(1)
		p.metrics.RecordSubmit()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return p.stoppedError()
	}
}

func saturatingDouble(value uint64) uint64 {
	if value > ^uint64(0)/2 {
		return ^uint64(0)
	}
	return value * 2
}

// Fence waits until every block submitted before the fence is installed has
// completed ordered processing. It does not wait for blocks submitted after
// the fence, allowing callers to establish an exact ordering boundary without
// draining later work.
func (p *BlockPipeline) Fence(ctx context.Context) error {
	if !p.started.Load() {
		return ErrPipelineNotStarted
	}

	// The gate excludes in-flight submissions while we capture the sequence
	// boundary. Submit commits each sequence number under this gate only after
	// enqueue, so every position at or below target is waitable.
	if err := p.lockSubmit(ctx); err != nil {
		return fmt.Errorf("BlockPipeline.Fence: lock submit: %w", err)
	}
	if p.stopping.Load() || p.stopped.Load() {
		p.unlockSubmit()
		return p.stoppedError()
	}
	target := p.sequenceCounter.Load()
	p.unlockSubmit()
	if p.testFenceBoundary != nil {
		p.testFenceBoundary(target)
	}
	if target == 0 {
		return nil
	}

	for {
		if p.completedSequence.Load() >= target {
			return nil
		}
		p.completionMu.Lock()
		if p.completedSequence.Load() >= target {
			p.completionMu.Unlock()
			return nil
		}
		completionChan := p.completionChan
		p.completionMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.ctx.Done():
			return p.stoppedError()
		case <-completionChan:
		}
	}
}

func (p *BlockPipeline) setFatalError(err error) {
	p.fatalErrMu.Lock()
	if p.fatalErr == nil {
		p.fatalErr = err
	}
	p.fatalErrMu.Unlock()
}

func (p *BlockPipeline) stoppedError() error {
	p.fatalErrMu.RLock()
	err := p.fatalErr
	p.fatalErrMu.RUnlock()
	if err != nil {
		return err
	}
	return ErrPipelineStopped
}

func (p *BlockPipeline) markProcessed(sequence uint64) {
	p.completedSequence.Store(sequence)
	p.completionMu.Lock()
	close(p.completionChan)
	p.completionChan = make(chan struct{})
	p.completionMu.Unlock()
}

// Results returns a channel of successfully processed block items, in commit
// order. Consumers own received items and should call Release after use to
// clear their raw and decoded CBOR.
// If the pipeline has not been started, it returns a closed channel.
//
// With an ApplyFunc, results are observational by default and reading them is
// optional: committing, Fence and WaitForDrain never wait for a reader. With
// WithLosslessResults, and always in header-only and trusted decode-only
// modes, where Results is the only output, every committed block is delivered
// and committing waits for the reader instead of dropping results. The pipeline holds at most
// PrefetchBufferSize undelivered results, retaining at most MaxRawCborBytes of
// CBOR. A reader that stays within both bounds receives every result. When a
// new result would exceed either bound, the oldest undelivered result is
// dropped and counted in PipelineStats.ResultsDropped; a dropped result shows
// as a gap in SequenceNumber. Stop releases undelivered results, so delivery is
// not guaranteed after Stop begins. ApplyFunc remains the authoritative commit
// sink.
func (p *BlockPipeline) Results() <-chan *BlockItem {
	if !p.started.Load() {
		return closedResultsChan
	}
	return p.resultsChan
}

// Errors returns a channel of processing errors.
// If the pipeline has not been started, returns a channel that yields
// ErrPipelineNotStarted once and then closes.
func (p *BlockPipeline) Errors() <-chan error {
	if !p.started.Load() {
		return newNotStartedErrorsChan()
	}
	return p.errorsChan
}

// watchParentCancel tears the pipeline down when parent, the context given
// to Start, ends without Stop, so that its goroutines return and the items
// they held release their retained CBOR, as Go code expects of a context's
// end. A fatal processing error also cancels the pipeline context, but does
// not end parent: the pipeline then keeps its committed results for the
// Results consumer until Stop. Stop waits for the watcher to return.
func (p *BlockPipeline) watchParentCancel(parent context.Context) {
	defer close(p.watcherDone)
	select {
	case <-parent.Done():
	case <-p.stopRequested:
		return
	}
	p.requestStop(false)
}

// Stop stops the pipeline and waits until every goroutine it started has
// returned, every undelivered result has been released, and every retained
// CBOR reservation has been returned, or until ctx is done, in which case it
// returns ctx.Err() and the pipeline goes on stopping. It drains undelivered
// observational results while it waits, so shutdown does not depend on a
// Results consumer. Stop is safe to call more than once and from several
// goroutines; each call waits as described. After the context given to
// Start has ended the pipeline stops by itself; Stop then waits for that and
// returns nil.
//
// A call in progress of ApplyFunc cannot be interrupted, so Stop waits for it
// to return. An ApplyFunc that stops its own pipeline passes its item's
// ApplyContext: Stop then only requests the stop and returns nil at once,
// since the goroutine it would wait for is the one running ApplyFunc. The
// pipeline finishes stopping after ApplyFunc returns; a later Stop waits for
// that. Any other ctx, including the ApplyContext of another pipeline's item,
// waits.
func (p *BlockPipeline) Stop(ctx context.Context) error {
	if !p.requestStop(true) {
		return nil
	}
	if p.calledFromApplyFunc(ctx) {
		return nil
	}
	// watcherDone is nil for a pipeline that Start did not set up.
	for _, done := range []<-chan struct{}{p.teardownDone, p.watcherDone} {
		if done == nil {
			continue
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// requestStop starts the teardown once, and reports whether the pipeline was
// started. explicit is true for Stop and false for the watcher after the
// context given to Start has ended.
func (p *BlockPipeline) requestStop(explicit bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.started.Load() {
		return false
	}
	if explicit && p.stopRequested != nil && !p.stopRequestedClosed {
		p.stopRequestedClosed = true
		close(p.stopRequested)
	}
	if explicit {
		// Publish the explicit stop before canceling the pipeline context so
		// drain waiters can distinguish Stop from cancellation inherited from
		// Start. A Stop after the watcher's teardown publishes it too, so
		// Start refuses the pipeline and WaitForDrain sees the stop.
		p.stopping.Store(true)
	}
	if p.teardownStarted {
		return true
	}
	p.teardownStarted = true
	// Cancel before the teardown takes submitGate: Submit holds the gate
	// while blocked on a channel send and needs ctx.Done to unblock.
	p.cancel()
	go p.teardown(explicit)
	return true
}

// teardown joins the pipeline's goroutines and releases what they held. It
// runs once, on its own goroutine, so that a Stop that cannot wait for the
// apply runner need not. explicit is true when Stop started it.
func (p *BlockPipeline) teardown(explicit bool) {
	defer close(p.teardownDone)

	// Now acquire the gate to ensure no Submit() calls are in progress.
	// Any Submit() blocked on channel send will now return via ctx.Done().
	<-p.submitGate
	if explicit {
		p.stopped.Store(true)
	}
	// Close input channel to signal shutdown
	close(p.submitChan)
	p.unlockSubmit()

	// Wait for decode workers to finish
	p.decodePool.Stop()
	close(p.decodedChan)

	// Wait for validate workers to finish (if validation is enabled)
	if p.validatePool != nil {
		p.validatePool.Stop()
		close(p.validatedChan)
	}

	// The forwarder always accepts the runner's results, including the
	// committed prefix of a fatal failure, so the runner stops without a
	// Results reader. Closing the queue then makes the forwarder release
	// whatever is still undelivered.
	p.applyRunner.Stop()
	if p.resultsQueue != nil {
		close(p.resultsQueue)
		<-p.resultsDone
	}

	p.releaseActiveItems()

	// Close output channels
	close(p.errorsChan)

	// Wait for metrics collector
	p.wg.Wait()
}

// Stats returns the current pipeline statistics.
func (p *BlockPipeline) Stats() PipelineStats {
	return p.metrics.Stats()
}

// PendingCount returns an observational snapshot of the approximate number of
// items still being processed. It includes items in inter-stage channels and
// items buffered or active in the apply stage, but not work executing in other
// stages. It must not be used as a completion barrier; use Fence or
// WaitForDrain instead.
func (p *BlockPipeline) PendingCount() int {
	if !p.started.Load() {
		return 0
	}
	channelDepth := len(
		p.submitChan,
	) + len(
		p.decodedChan,
	) + len(
		p.validatedChan,
	)
	applyPending := 0
	if p.applyStage != nil {
		applyPending = p.applyStage.PendingCount()
	}
	return channelDepth + len(p.resultsQueue) + applyPending
}

// WaitForDrain blocks until every block accepted before the drain boundary has
// completed ordered processing, or the context is cancelled. This is useful
// before handling rollbacks to ensure no earlier block is applied afterward.
// Once Stop has begun, WaitForDrain succeeds without waiting for the boundary,
// but only after the apply runner has exited, so no ApplyFunc call is still
// committing when it returns.
//
// An ApplyFunc that calls WaitForDrain passes its item's ApplyContext, so the
// call never waits for the apply runner that is running it: during Stop it
// returns nil, and otherwise ErrWaitForDrainInApplyFunc, because the blocks
// it would wait for, its own included, complete only after ApplyFunc returns.
// Any other ctx waits until the drain completes or ctx is done.
func (p *BlockPipeline) WaitForDrain(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.started.Load() {
		return ErrPipelineNotStarted
	}
	// Preserve the historical lifecycle contract: explicit shutdown makes the
	// drain vacuous, including while Stop waits for the submission gate.
	if p.stopping.Load() || p.stopped.Load() {
		return p.drainDuringStop(ctx)
	}
	if p.calledFromApplyFunc(ctx) {
		return ErrWaitForDrainInApplyFunc
	}
	err := p.Fence(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if p.stopping.Load() || p.stopped.Load() {
		return p.drainDuringStop(ctx)
	}
	if p.ctx.Err() != nil {
		return p.stoppedError()
	}
	if err != nil {
		err = fmt.Errorf("BlockPipeline.WaitForDrain: fence: %w", err)
	}
	return err
}

// drainDuringStop is WaitForDrain once Stop has begun. A call from this
// pipeline's ApplyFunc returns at once: the runner it would wait for is the
// one running it, and after the call returns the runner commits nothing more,
// because the pipeline context is cancelled.
func (p *BlockPipeline) drainDuringStop(ctx context.Context) error {
	if p.calledFromApplyFunc(ctx) {
		return nil
	}
	return p.waitForApplyRunner(ctx)
}

// waitForApplyRunner waits for the apply runner to exit. Stop cancels the
// pipeline context before the runner returns, and an ApplyFunc call already
// under way still commits its block, so a drain that reported success as soon
// as Stop began would let a caller roll back state that block then changes.
func (p *BlockPipeline) waitForApplyRunner(ctx context.Context) error {
	p.applyRunner.mu.Lock()
	done := p.applyRunner.done
	p.applyRunner.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// metricsCollector collects metrics from processed items.
func (p *BlockPipeline) metricsCollector() {
	defer p.wg.Done()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			// Update queue depth
			depth := len(
				p.submitChan,
			) + len(
				p.decodedChan,
			) + len(
				p.validatedChan,
			)
			p.metrics.UpdateQueueDepth(depth)
		}
	}
}

// DrainResults reads all results that are ready for handoff without blocking.
// Ownership of every returned item transfers to the caller, which should call
// Release after use to clear its data. Useful for testing or cleanup.
func (p *BlockPipeline) DrainResults() []*BlockItem {
	var results []*BlockItem
	if p.drainResults == nil {
		return results
	}
	for {
		select {
		case item, ok := <-p.resultsChan:
			if !ok {
				return results
			}
			results = append(results, item)
		default:
			goto drainQueue
		}
	}

drainQueue:
	request := make(chan []*BlockItem, 1)
	select {
	case p.drainResults <- request:
		results = append(results, <-request...)
	case <-p.resultsDone:
	}
	return results
}

// DrainErrors reads all available errors without blocking.
// Useful for testing or cleanup.
func (p *BlockPipeline) DrainErrors() []error {
	var errs []error
	for {
		select {
		case err, ok := <-p.errorsChan:
			if !ok {
				return errs
			}
			errs = append(errs, err)
		default:
			return errs
		}
	}
}
