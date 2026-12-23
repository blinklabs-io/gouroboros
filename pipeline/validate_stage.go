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
	"fmt"
	"sync"
	"time"

	"github.com/blinklabs-io/gouroboros/ledger"
	ledgerbyron "github.com/blinklabs-io/gouroboros/ledger/byron"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// Eta0Provider is a function that returns the epoch nonce (eta0) for a given slot.
// This allows dynamic lookup of the correct nonce for each block's epoch,
// which is essential for VRF validation across epoch boundaries.
//
// Parameters:
//   - slot: The slot number of the block being validated
//
// Returns:
//   - string: The epoch nonce in hex format (64 hex characters = 32 bytes)
//   - error: An error if the nonce cannot be determined for the given slot
type Eta0Provider func(slot uint64) (string, error)

// ValidateStageConfig holds configuration for the validate stage.
type ValidateStageConfig struct {
	// Eta0Provider dynamically provides the epoch nonce for each block's slot.
	// This is required for VRF validation since the epoch nonce changes every epoch.
	// For simple test cases, use StaticEta0Provider to wrap a constant value.
	Eta0Provider Eta0Provider
	// SlotsPerKesPeriod is the number of slots per KES period.
	SlotsPerKesPeriod uint64
	// ByronSlotsPerEpoch overrides the legacy Byron epoch length when
	// validating slots on a non-mainnet network. Zero keeps legacy behavior.
	ByronSlotsPerEpoch uint64
	// VerifyConfig contains verification options.
	VerifyConfig common.VerifyConfig
	// BlockLocal restricts verification to cryptography and body integrity.
	BlockLocal bool
}

// StaticEta0Provider returns an Eta0Provider that always returns the same nonce.
// This is useful for tests or scenarios where all blocks are from the same epoch.
func StaticEta0Provider(eta0 string) Eta0Provider {
	return func(slot uint64) (string, error) {
		return eta0, nil
	}
}

// ValidateStage validates decoded blocks using VerifyBlock's block-local
// checks. It is not a complete chain-context consensus gate by itself.
type ValidateStage struct {
	config ValidateStageConfig
}

// NewValidateStage creates a new ValidateStage with the given configuration.
func NewValidateStage(config ValidateStageConfig) *ValidateStage {
	return &ValidateStage{
		config: config,
	}
}

// Name returns the stage name.
func (s *ValidateStage) Name() string {
	return "validate"
}

// Process validates the block in the item.
func (s *ValidateStage) Process(ctx context.Context, item *BlockItem) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	// Skip validation if decode failed - the decode stage already reported
	// the error, so return nil to avoid generating a spurious duplicate error.
	if !item.IsDecoded() {
		return nil
	}

	start := time.Now()

	block := item.Block()
	slot := block.SlotNumber()
	isByron := block.Era().Id == ledgerbyron.EraIdByron
	if isByron {
		var err error
		slot, err = ledgerbyron.SlotNumberFromHeader(
			block,
			s.config.ByronSlotsPerEpoch,
		)
		if err != nil {
			duration := time.Since(start)
			convertErr := fmt.Errorf("convert Byron block slot: %w", err)
			item.SetValidation(false, "", convertErr, duration)
			return convertErr
		}
	}

	eta0 := ""
	if !isByron || !s.config.BlockLocal {
		if s.config.Eta0Provider == nil {
			duration := time.Since(start)
			configErr := fmt.Errorf(
				"eta0 provider not configured for slot %d",
				slot,
			)
			item.SetValidation(false, "", configErr, duration)
			return configErr
		}

		providedEta0, err := s.config.Eta0Provider(slot)
		if err != nil {
			duration := time.Since(start)
			providerErr := fmt.Errorf(
				"eta0 provider error for slot %d: %w",
				slot,
				err,
			)
			item.SetValidation(false, "", providerErr, duration)
			return providerErr
		}
		eta0 = providedEta0
	}

	verify := ledger.VerifyBlock
	if s.config.BlockLocal {
		verifyLocal := ledger.VerifyBlockLocal
		if item.NodeToClient() {
			verifyLocal = ledger.VerifyBlockLocalNodeToClient
		}
		verify = func(block ledger.Block, eta0 string, slots uint64,
			_ common.VerifyConfig,
		) (bool, string, uint64, uint64, error) {
			return verifyLocal(block, eta0, slots)
		}
	}
	verifyConfig := s.config.VerifyConfig
	verifyConfig.AllowCertifiedBlockInlinedTransactions = item.NodeToClient()
	isValid, vrfOutput, _, _, err := verify(
		block,
		eta0,
		s.config.SlotsPerKesPeriod,
		verifyConfig,
	)

	duration := time.Since(start)

	if err != nil {
		item.SetValidation(false, "", err, duration)
		return fmt.Errorf("ValidateStage.Process: verify: %w", err)
	}

	if !isValid {
		validationErr := fmt.Errorf("block validation failed at slot %d", slot)
		item.SetValidation(false, vrfOutput, validationErr, duration)
		return validationErr
	}

	item.SetValidation(true, vrfOutput, nil, duration)
	return nil
}

// ValidateStageWorkerPool runs multiple validate workers in parallel.
// Deprecated: Use StageWorkerPool with ValidateMetricsRecorder instead.
// This type is kept for backward compatibility.
type ValidateStageWorkerPool struct {
	stage      *ValidateStage
	numWorkers int
	input      <-chan *BlockItem
	output     chan<- *BlockItem
	errors     chan<- error
	metrics    *PipelineMetrics
	pool       *StageWorkerPool
	startOnce  sync.Once
}

// NewValidateStageWorkerPool creates a new worker pool for the validate stage.
//
// Parameters:
//   - stage: The validate stage to use for processing (required, panics if nil)
//   - numWorkers: Number of parallel workers; defaults to 1 if <= 0
//   - input: Channel to receive block items from (required for processing)
//   - output: Channel to send processed items to (required for forwarding)
//   - errors: Channel to send errors to; may be nil (errors will be dropped)
//
// Note: If input or output channels are nil, workers will block indefinitely
// when attempting to receive or send items.
//
// Deprecated: Use NewStageWorkerPool with ValidateMetricsRecorder instead.
func NewValidateStageWorkerPool(
	stage *ValidateStage,
	numWorkers int,
	input <-chan *BlockItem,
	output chan<- *BlockItem,
	errors chan<- error,
) *ValidateStageWorkerPool {
	if stage == nil {
		panic(ErrNilStage)
	}
	return &ValidateStageWorkerPool{
		stage:      stage,
		numWorkers: numWorkers,
		input:      input,
		output:     output,
		errors:     errors,
	}
}

// SetMetrics sets the metrics collector for the worker pool.
// Must be called before Start() to avoid data races.
func (p *ValidateStageWorkerPool) SetMetrics(metrics *PipelineMetrics) {
	p.metrics = metrics
}

// Start starts the worker pool. Call Stop to wait for completion.
// This method is idempotent - calling it multiple times has no effect.
func (p *ValidateStageWorkerPool) Start(ctx context.Context) {
	p.startOnce.Do(func() {
		// Create the underlying pool with metrics now that they've been set
		p.pool = NewStageWorkerPool(StageWorkerPoolConfig{
			Stage:         p.stage,
			NumWorkers:    p.numWorkers,
			Input:         p.input,
			Output:        p.output,
			Errors:        p.errors,
			RecordMetrics: ValidateMetricsRecorder(p.metrics),
			ShouldRecord:  RecordIfDecoded,
		})
		p.pool.Start(ctx)
	})
}

// Stop waits for all workers to complete.
func (p *ValidateStageWorkerPool) Stop() {
	if p.pool != nil {
		p.pool.Stop()
	}
}
