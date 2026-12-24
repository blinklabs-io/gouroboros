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

package localstatequery

import (
	"errors"
	"fmt"
	"sync"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	lcommon "github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/protocol"
	pcommon "github.com/blinklabs-io/gouroboros/protocol/common"
)

const maxLocalStateQuerySetItems = 10_000

func validateLocalStateQuerySet[T any](items []T, name string) error {
	if len(items) > maxLocalStateQuerySetItems {
		return fmt.Errorf(
			"%s contains %d items; maximum is %d",
			name,
			len(items),
			maxLocalStateQuerySetItems,
		)
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		encoded, err := cbor.Encode(item)
		if err != nil {
			return fmt.Errorf("encode %s item: %w", name, err)
		}
		key := string(encoded)
		if _, exists := seen[key]; exists {
			return fmt.Errorf("%s contains duplicate item", name)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// Client implements the LocalStateQuery client
type Client struct {
	*protocol.Protocol
	config                        *Config
	callbackContext               CallbackContext
	enableGetChainBlockNo         bool
	enableGetChainPoint           bool
	enableGetRewardInfoPoolsBlock bool
	enableAcquireImmutableTip     bool
	enableGetLedgerPeerSnapshot   bool
	enableLedgerPeerKind          bool
	version                       uint16
	// busyMutex is held for each whole public call, serializing exchanges, and
	// guards acquired, implicitAcquired and currentEra. The receive goroutine
	// writes acquired and currentEra without it, while the holder is blocked
	// on acquireResultChan.
	busyMutex         sync.Mutex
	acquired          bool
	implicitAcquired  bool
	queryResultChan   chan []byte
	acquireResultChan chan error
	currentEra        int
	onceStart         sync.Once
}

// NewClient returns a new LocalStateQuery client object
func NewClient(protoOptions protocol.ProtocolOptions, cfg *Config) *Client {
	if cfg == nil {
		tmpCfg := NewConfig()
		cfg = &tmpCfg
	}
	c := &Client{
		config:            cfg,
		queryResultChan:   make(chan []byte),
		acquireResultChan: make(chan error),
		acquired:          false,
		currentEra:        -1,
	}
	c.callbackContext = CallbackContext{
		Client:       c,
		ConnectionId: protoOptions.ConnectionId,
	}
	// Update state map with timeouts
	stateMap := StateMap.Copy()
	if entry, ok := stateMap[stateAcquiring]; ok {
		entry.Timeout = c.config.AcquireTimeout
		stateMap[stateAcquiring] = entry
	}
	if entry, ok := stateMap[stateQuerying]; ok {
		entry.Timeout = c.config.QueryTimeout
		stateMap[stateQuerying] = entry
	}
	// Configure underlying Protocol
	protoConfig := protocol.ProtocolConfig{
		Name:                ProtocolName,
		ProtocolId:          ProtocolId,
		Muxer:               protoOptions.Muxer,
		Logger:              protoOptions.Logger,
		ErrorChan:           protoOptions.ErrorChan,
		Mode:                protoOptions.Mode,
		Role:                protocol.ProtocolRoleClient,
		MessageHandlerFunc:  c.messageHandler,
		MessageFromCborFunc: NewMsgFromCbor,
		StateMap:            stateMap,
		InitialState:        stateIdle,
		MaxReadBufferSize:   cfg.MaxReadBufferSize,
	}
	c.version = protoOptions.Version
	// Enable version-dependent features
	if (protoOptions.Version - protocol.ProtocolVersionNtCOffset) >= 10 {
		c.enableGetChainBlockNo = true
		c.enableGetChainPoint = true
	}
	if (protoOptions.Version - protocol.ProtocolVersionNtCOffset) >= 11 {
		c.enableGetRewardInfoPoolsBlock = true
	}
	if (protoOptions.Version - protocol.ProtocolVersionNtCOffset) >= 16 {
		c.enableAcquireImmutableTip = true
	}
	if (protoOptions.Version - protocol.ProtocolVersionNtCOffset) >= 19 {
		c.enableGetLedgerPeerSnapshot = true
	}
	if (protoOptions.Version - protocol.ProtocolVersionNtCOffset) >= 23 {
		c.enableLedgerPeerKind = true
	}
	c.Protocol = protocol.New(protoConfig)
	return c
}

func (c *Client) Start() {
	c.onceStart.Do(func() {
		c.Protocol.Logger().
			Debug("starting client protocol",
				"component", "network",
				"protocol", ProtocolName,
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
		c.Protocol.Start()
		// Start goroutine to cleanup resources on protocol shutdown
		go func() {
			<-c.DoneChan()
			close(c.queryResultChan)
			close(c.acquireResultChan)
		}()
	})
}

// Acquire starts the acquire process for the specified chain point
func (c *Client) Acquire(point *pcommon.Point) error {
	// Use volatile tip if no point provided
	if point == nil {
		return c.AcquireVolatileTip()
	}
	c.Protocol.Logger().
		Debug(
			fmt.Sprintf(
				"calling Acquire(point: {Slot: %d, Hash: %x})",
				point.Slot,
				point.Hash,
			),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	acquireTarget := AcquireSpecificPoint{
		Point: *point,
	}
	return c.acquire(acquireTarget)
}

func (c *Client) AcquireVolatileTip() error {
	c.Protocol.Logger().
		Debug(
			"calling AcquireVolatileTip",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	acquireTarget := AcquireVolatileTip{}
	return c.acquire(acquireTarget)
}

// AcquireImmutableTip acquires the ledger state at the tip of the immutable
// chain, which the node never rolls back. It returns
// ErrAcquireImmutableTipUnsupportedVersion, without sending anything, on a
// node-to-client protocol version before 16.
func (c *Client) AcquireImmutableTip() error {
	c.Protocol.Logger().
		Debug(
			"calling AcquireImmutableTip",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	acquireTarget := AcquireImmutableTip{}
	return c.acquire(acquireTarget)
}

// Release releases the previously acquired chain point. It returns
// ErrNotAcquired, without sending anything, when no state is acquired.
func (c *Client) Release() error {
	c.Protocol.Logger().
		Debug("calling Release()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	return c.release()
}

// GetCurrentEra returns the current era ID
func (c *Client) GetCurrentEra() (int, error) {
	c.Protocol.Logger().
		Debug("calling GetCurrentEra()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	return c.getCurrentEra()
}

// GetSystemStart returns the SystemStart value
func (c *Client) GetSystemStart() (*SystemStartResult, error) {
	c.Protocol.Logger().
		Debug("calling GetSystemStart()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	query := buildQuery(
		QueryTypeSystemStart,
	)
	var result SystemStartResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetSystemStart: run query: %w", err)
	}
	return &result, nil
}

// GetChainBlockNo returns the latest block number
func (c *Client) GetChainBlockNo() (int64, error) {
	c.Protocol.Logger().
		Debug("calling GetChainBlockNo()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	query := buildQuery(
		QueryTypeChainBlockNo,
	)
	result := []any{}
	if err := c.runQueryMaxItems(query, &result, 2); err != nil {
		return 0, fmt.Errorf(
			"Client.GetChainBlockNo: run query max items: %w",
			err,
		)
	}
	switch {
	case len(result) == 1 && result[0] == uint64(0):
		return 0, nil
	case len(result) == 2 && result[0] == uint64(1):
		blockNo, ok := result[1].(uint64)
		if !ok {
			return 0, errors.New("malformed chain block number result")
		}
		if blockNo > uint64(1<<63-1) {
			return 0, errors.New(
				"chain block number is outside int64 API range",
			)
		}
		return int64(blockNo), nil
	default:
		return 0, errors.New("malformed chain block number result")
	}
}

// GetChainPoint returns the current chain tip
func (c *Client) GetChainPoint() (*pcommon.Point, error) {
	c.Protocol.Logger().
		Debug("calling GetChainPoint()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	query := buildQuery(
		QueryTypeChainPoint,
	)
	var result pcommon.Point
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetChainPoint: run query: %w", err)
	}
	return &result, nil
}

// GetDebugLedgerConfig returns the node's hard-fork ledger configuration
// as the raw CBOR of the DebugLedgerConfig reply. It returns
// ErrQueryUnsupportedVersion, without sending anything, on a node-to-client
// protocol version before 20.
func (c *Client) GetDebugLedgerConfig() (cbor.RawMessage, error) {
	c.Protocol.Logger().
		Debug("calling GetDebugLedgerConfig()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !topLevelQuerySupported(QueryTypeDebugLedgerConfig, c.version) {
		return nil, unsupportedQueryError("DebugLedgerConfig", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	query := buildQuery(
		QueryTypeDebugLedgerConfig,
	)
	var result cbor.RawMessage
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetDebugLedgerConfig: run query: %w",
			err,
		)
	}
	return result, nil
}

// GetEraHistory returns the era history
func (c *Client) GetEraHistory() ([]EraHistoryResult, error) {
	c.Protocol.Logger().
		Debug("calling GetEraHistory()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	query := buildHardForkQuery(QueryTypeHardForkEraHistory)
	var result eraHistoryReply
	if err := c.runQuery(query, &result); err != nil {
		return []EraHistoryResult{}, fmt.Errorf(
			"Client.GetEraHistory: run query: %w",
			err,
		)
	}
	return result, nil
}

// GetEraStart returns the start of the era with the given index, or nil if
// that era has not started.
func (c *Client) GetEraStart(era uint) (*EraBound, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetEraStart(era: %d)", era),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	query := buildAnytimeQuery(era, QueryTypeAnytimeEraStart)
	var result EraStartResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetEraStart: run query: %w", err)
	}
	return result.Bound, nil
}

// GetEpochNo returns the current epoch number
func (c *Client) GetEpochNo() (int, error) {
	c.Protocol.Logger().
		Debug("calling GetEpochNo()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return 0, fmt.Errorf("Client.GetEpochNo: get current era: %w", err)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyEpochNo,
	)
	result := []int{}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return 0, fmt.Errorf("Client.GetEpochNo: run query max items: %w", err)
	}
	if len(result) == 0 {
		return 0, errors.New("empty epoch number result")
	}
	return result[0], nil
}

// GetNonMyopicMemberRewards returns the non-myopic member rewards for the
// given keys, each a stake amount or a staking credential. The keys are sent
// as the sorted set the node requires, and duplicates are collapsed.
func (c *Client) GetNonMyopicMemberRewards(
	keys []NonMyopicMemberRewardsKey,
) (*NonMyopicMemberRewardsResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetNonMyopicMemberRewards(keys: %+v)", keys),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	stakesSet, err := encodeNonMyopicMemberRewardsSet(keys)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetNonMyopicMemberRewards: encode CBOR array: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetNonMyopicMemberRewards: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyNonMyopicMemberRewards,
		cbor.RawMessage(stakesSet),
	)
	return runWrappedQuery[NonMyopicMemberRewardsResult](
		c,
		query,
		"non-myopic member rewards",
	)
}

// GetCurrentProtocolParams returns the set of protocol params that are currently in effect
func (c *Client) GetCurrentProtocolParams() (lcommon.ProtocolParameters, error) {
	c.Protocol.Logger().
		Debug("calling GetCurrentProtocolParams()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetCurrentProtocolParams: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyCurrentProtocolParams,
	)
	switch currentEra {
	case ledger.EraIdDijkstra:
		result := []ledger.DijkstraProtocolParameters{}
		if err := c.runQueryMaxItems(query, &result, 1); err != nil {
			return nil, fmt.Errorf(
				"Client.GetCurrentProtocolParams: run query max items: %w",
				err,
			)
		}
		if len(result) == 0 {
			return nil, errors.New(
				"empty result from Dijkstra protocol parameters query",
			)
		}
		return &result[0], nil
	case ledger.EraIdConway:
		result := []ledger.ConwayProtocolParameters{}
		if err := c.runQueryMaxItems(query, &result, 1); err != nil {
			return nil, fmt.Errorf(
				"Client.GetCurrentProtocolParams: run query max items: %w",
				err,
			)
		}
		if len(result) == 0 {
			return nil, errors.New(
				"empty result from Conway protocol parameters query",
			)
		}
		return &result[0], nil
	case ledger.EraIdBabbage:
		result := []ledger.BabbageProtocolParameters{}
		if err := c.runQueryMaxItems(query, &result, 1); err != nil {
			return nil, fmt.Errorf(
				"Client.GetCurrentProtocolParams: run query max items: %w",
				err,
			)
		}
		if len(result) == 0 {
			return nil, errors.New(
				"empty result from Babbage protocol parameters query",
			)
		}
		return &result[0], nil
	case ledger.EraIdAlonzo:
		result := []ledger.AlonzoProtocolParameters{}
		if err := c.runQueryMaxItems(query, &result, 1); err != nil {
			return nil, fmt.Errorf(
				"Client.GetCurrentProtocolParams: run query max items: %w",
				err,
			)
		}
		if len(result) == 0 {
			return nil, errors.New(
				"empty result from Alonzo protocol parameters query",
			)
		}
		return &result[0], nil
	case ledger.EraIdMary:
		result := []ledger.MaryProtocolParameters{}
		if err := c.runQueryMaxItems(query, &result, 1); err != nil {
			return nil, fmt.Errorf(
				"Client.GetCurrentProtocolParams: run query max items: %w",
				err,
			)
		}
		if len(result) == 0 {
			return nil, errors.New(
				"empty result from Mary protocol parameters query",
			)
		}
		return &result[0], nil
	case ledger.EraIdAllegra:
		result := []ledger.AllegraProtocolParameters{}
		if err := c.runQueryMaxItems(query, &result, 1); err != nil {
			return nil, fmt.Errorf(
				"Client.GetCurrentProtocolParams: run query max items: %w",
				err,
			)
		}
		if len(result) == 0 {
			return nil, errors.New(
				"empty result from Allegra protocol parameters query",
			)
		}
		return &result[0], nil
	case ledger.EraIdShelley:
		result := []ledger.ShelleyProtocolParameters{}
		if err := c.runQueryMaxItems(query, &result, 1); err != nil {
			return nil, fmt.Errorf(
				"Client.GetCurrentProtocolParams: run query max items: %w",
				err,
			)
		}
		if len(result) == 0 {
			return nil, errors.New(
				"empty result from Shelley protocol parameters query",
			)
		}
		return &result[0], nil
	default:
		return nil, fmt.Errorf("unknown era ID: %d", currentEra)
	}
}

// GetProposedProtocolParamsUpdates returns the set of proposed protocol params updates
func (c *Client) GetProposedProtocolParamsUpdates() (*ProposedProtocolParamsUpdatesResult, error) {
	c.Protocol.Logger().
		Debug("calling GetProposedProtocolParamsUpdates()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(
		QueryTypeShelleyProposedProtocolParamsUpdates,
		c.version,
	) {
		return nil, unsupportedQueryError(
			"GetProposedPParamsUpdates",
			c.version,
		)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetProposedProtocolParamsUpdates: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyProposedProtocolParamsUpdates,
	)
	var result ProposedProtocolParamsUpdatesResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetProposedProtocolParamsUpdates: run query: %w",
			err,
		)
	}
	return &result, nil
}

// GetStakeDistribution returns the stake distribution
func (c *Client) GetStakeDistribution() (*StakeDistributionResult, error) {
	c.Protocol.Logger().
		Debug("calling GetStakeDistribution()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyStakeDistribution, c.version) {
		return nil, unsupportedQueryError("GetStakeDistribution", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeDistribution: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakeDistribution,
	)
	var result StakeDistributionResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeDistribution: run query: %w",
			err,
		)
	}
	return &result, nil
}

// GetUTxOByAddress returns the UTxOs for a given list of ledger.Address structs
func (c *Client) GetUTxOByAddress(
	addrs []ledger.Address,
) (*UTxOsResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetUTxOByAddress(addrs: %+v)", addrs),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetUTxOByAddress: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyUtxoByAddress,
		eraFilterSet(addrs, currentEra),
	)
	var result UTxOsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetUTxOByAddress: run query: %w", err)
	}
	return &result, nil
}

// GetUTxOWhole returns the current UTxO set
func (c *Client) GetUTxOWhole() (*UTxOsResult, error) {
	c.Protocol.Logger().
		Debug("calling GetUTxOWhole()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetUTxOWhole: get current era: %w", err)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyUtxoWhole,
	)
	var result UTxOsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetUTxOWhole: run query: %w", err)
	}
	return &result, nil
}

// DebugEpochState returns the ledger's EpochState for the acquired point
// (Shelley sub-query 8). See [DebugEpochStateResult] for which parts are typed.
func (c *Client) DebugEpochState() (*DebugEpochStateResult, error) {
	c.Protocol.Logger().
		Debug("calling DebugEpochState()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.DebugEpochState: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyDebugEpochState,
	)
	return runWrappedQuery[DebugEpochStateResult](c, query, "epoch state")
}

func (c *Client) GetFilteredDelegationsAndRewardAccounts(
	creds []StakeCredential,
) (*FilteredDelegationsAndRewardAccountsResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetFilteredDelegationsAndRewardAccounts(creds: %+v)", creds),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(creds, "credentials"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetFilteredDelegationsAndRewardAccounts: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetFilteredDelegationsAndRewardAccounts: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyFilteredDelegationAndRewardAccounts,
		eraFilterSet(creds, currentEra),
	)
	var result FilteredDelegationsAndRewardAccountsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetFilteredDelegationsAndRewardAccounts: run query: %w",
			err,
		)
	}
	return &result, nil
}

// GetStakeDelegDeposits returns the deposits currently locked by the requested
// registered stake credentials.
func (c *Client) GetStakeDelegDeposits(
	creds []StakeCredential,
) (*StakeDelegDepositsResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetStakeDelegDeposits(creds: %+v)", creds),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(creds, "credentials"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeDelegDeposits: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeDelegDeposits: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakeDelegDeposits,
		cbor.NewSetType(creds, true),
	)
	var result StakeDelegDepositsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeDelegDeposits: run query: %w",
			err,
		)
	}
	return &result, nil
}

func (c *Client) GetGenesisConfig() (*GenesisConfigResult, error) {
	c.Protocol.Logger().
		Debug("calling GetGenesisConfig()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetGenesisConfig: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyGenesisConfig,
	)
	result := []GenesisConfigResult{}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return nil, fmt.Errorf(
			"Client.GetGenesisConfig: run query max items: %w",
			err,
		)
	}
	if len(result) == 0 {
		return nil, errors.New("empty result from genesis config query")
	}
	return &result[0], nil
}

// DebugNewEpochState returns the ledger's NewEpochState for the acquired point
// (Shelley sub-query 12). See [DebugNewEpochStateResult] for which parts are
// typed.
func (c *Client) DebugNewEpochState() (*DebugNewEpochStateResult, error) {
	c.Protocol.Logger().
		Debug("calling DebugNewEpochState()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.DebugNewEpochState: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyDebugNewEpochState,
	)
	return runWrappedQuery[DebugNewEpochStateResult](
		c,
		query,
		"new epoch state",
	)
}

// DebugChainDepState returns the consensus chain-dependent state for the
// acquired point (Shelley sub-query 13).
//
// Use this to read the authoritative on-chain operational-certificate counters
// the node enforces during block validation: [DebugChainDepStateResult]
// exposes OpCertCounters, a map from each block-issuer key hash (a stake pool's
// cold-key hash) to the highest operational-certificate issue number the chain
// has accepted for it. For the common case of just the counters, prefer
// [Client.GetOpCertCounters].
//
// The result also carries the last-applied slot and the evolving/candidate
// nonces and the epoch, previous epoch and lab nonces, so it can be combined
// with the slots-per-KES-period value from [Client.GetGenesisConfig] to derive
// KES-period-info for a pool's operational certificate.
//
// The decoder handles both the Praos (Babbage era and later, including Conway)
// and TPraos (Shelley through Alonzo) serialisations.
func (c *Client) DebugChainDepState() (*DebugChainDepStateResult, error) {
	c.Protocol.Logger().
		Debug("calling DebugChainDepState()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.DebugChainDepState: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyDebugChainDepState,
	)
	return runWrappedQuery[DebugChainDepStateResult](
		c,
		query,
		"chain dep state",
	)
}

// runWrappedQuery runs a query whose result the node sends inside the
// one-element array every QueryIfCurrent answer carries, and returns the
// element.
//
// Decoding the reply straight into T skips that layer and hands T's decoder the
// outer array, which fails with an error about the shape T expects one level
// down.
func runWrappedQuery[T any](c *Client, query any, name string) (*T, error) {
	result := []T{}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return nil, fmt.Errorf("runWrappedQuery: run query max items: %w", err)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("empty result from %s query", name)
	}
	return &result[0], nil
}

// GetOpCertCounters returns the authoritative on-chain operational-certificate
// issue-number counter the node enforces for each block issuer (a stake pool's
// cold-key hash). The value for a pool is the highest opcert issue number the
// chain has accepted; a block presenting a lower number is rejected.
//
// This is a typed convenience wrapper over [Client.DebugChainDepState] for the
// common case of reading only the counters. Use [DebugChainDepStateResult] via
// DebugChainDepState directly when the slot or nonce fields are also needed.
func (c *Client) GetOpCertCounters() (map[ledger.Blake2b224]uint64, error) {
	result, err := c.DebugChainDepState()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetOpCertCounters: debug chain dep state: %w",
			err,
		)
	}
	return result.OpCertCounters, nil
}

func (c *Client) GetRewardProvenance() (*RewardProvenanceResult, error) {
	c.Protocol.Logger().
		Debug("calling GetRewardProvenance()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetRewardProvenance: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyRewardProvenance,
	)
	var result RewardProvenanceResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetRewardProvenance: run query: %w", err)
	}
	return &result, nil
}

func (c *Client) GetUTxOByTxIn(
	txIns []ledger.TransactionInput,
) (*UTxOByTxInResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetUTxOByTxIn(txIns: %+v)", txIns),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetUTxOByTxIn: get current era: %w", err)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyUtxoByTxin,
		eraFilterSet(txIns, currentEra),
	)
	var result UTxOByTxInResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetUTxOByTxIn: run query: %w", err)
	}
	return &result, nil
}

func (c *Client) GetStakePools() (*StakePoolsResult, error) {
	c.Protocol.Logger().
		Debug("calling GetStakePools()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetStakePools: get current era: %w", err)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakePools,
	)
	var result StakePoolsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetStakePools: run query: %w", err)
	}
	return &result, nil
}

// GetAccountState returns the treasury and reserves of the acquired ledger
// state.
func (c *Client) GetAccountState() (*AccountStateResult, error) {
	c.Protocol.Logger().
		Debug("calling GetAccountState()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetAccountState: get current era: %w",
			err,
		)
	}
	// Every Shelley-based era answers it (queryChainAccountState in
	// ouroboros-consensus Shelley/Ledger/Query.hs); Byron has no such query.
	if currentEra < ledger.EraIdShelley {
		return nil, fmt.Errorf(
			"GetAccountState requires Shelley era or later (current era: %d)",
			currentEra,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyAccountState,
	)
	var result AccountStateResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetAccountState: run query: %w", err)
	}
	return &result, nil
}

func (c *Client) GetStakePoolParams(
	poolIds []ledger.PoolId,
) (*StakePoolParamsResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetStakePoolParams(poolIds: %+v)", poolIds),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakePoolParams: get current era: %w",
			err,
		)
	}
	poolSet, err := encodeCanonicalPoolIdSet(poolIds)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakePoolParams: encode CBOR array: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakePoolParams,
		cbor.RawMessage(poolSet),
	)
	var result StakePoolParamsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetStakePoolParams: run query: %w", err)
	}
	return &result, nil
}

func (c *Client) GetRewardInfoPools() (*RewardInfoPoolsResult, error) {
	c.Protocol.Logger().
		Debug("calling GetRewardInfoPools()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetRewardInfoPools: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyRewardInfoPools,
	)
	var result RewardInfoPoolsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetRewardInfoPools: run query: %w", err)
	}
	return &result, nil
}

func (c *Client) GetPoolState(poolIds []any) (*PoolStateResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetPoolState(poolIds: %+v)", poolIds),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(poolIds, "pool IDs"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetPoolState: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetPoolState: get current era: %w", err)
	}
	poolFilter, err := poolFilterQueryParam(poolIds)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetPoolState: pool filter query param: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyPoolState,
		poolFilter,
	)
	result := []PoolStateResult{}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return nil, fmt.Errorf(
			"Client.GetPoolState: run query max items: %w",
			err,
		)
	}
	if len(result) == 0 {
		return nil, errors.New("empty result from pool state query")
	}
	return &result[0], nil
}

// GetStakePoolState returns the state of the registered stake pools, Shelley
// sub-query 40, added in node-to-client protocol version 24.
//
// Passing no pool IDs asks about every pool. The delegators of each pool are
// only included when includeDelegators is set, as they make up most of the
// size of the reply.
func (c *Client) GetStakePoolState(
	poolIds []ledger.PoolId,
	includeDelegators bool,
) (*StakePoolStateResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf(
			"calling GetStakePoolState(poolIds: %+v, includeDelegators: %v)",
			poolIds,
			includeDelegators,
		),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyStakePoolState, c.version) {
		return nil, unsupportedQueryError("GetStakePoolState", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	poolSet, err := encodeStakePoolIdSet(poolIds)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakePoolState: encode CBOR array: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakePoolState: get current era: %w",
			err,
		)
	}
	// The pool filter is a StrictMaybe (Set PoolId), encoded as a list: an
	// empty list selects all pools (SNothing), while a single-element list
	// holding a tag-258 set restricts the reply to those pools (SJust).
	poolFilter := []any{}
	if poolSet != nil {
		poolFilter = append(poolFilter, cbor.RawMessage(poolSet))
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakePoolState,
		poolFilter,
		includeDelegators,
	)
	var result StakePoolStateResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetStakePoolState: run query: %w", err)
	}
	return &result, nil
}

// GetLeiosCommittee returns the Leios voting committees of the current and
// the next epoch. The query was added in node-to-client protocol version 24.
func (c *Client) GetLeiosCommittee() (*LeiosCommitteeResult, error) {
	c.Protocol.Logger().
		Debug("calling GetLeiosCommittee()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyLeiosCommittee, c.version) {
		return nil, unsupportedQueryError("GetLeiosCommittee", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetLeiosCommittee: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyLeiosCommittee,
	)
	var result LeiosCommitteeResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetLeiosCommittee: run query: %w", err)
	}
	return &result, nil
}

func (c *Client) GetStakeSnapshots(
	poolIds []any,
) (*StakeSnapshotsResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetStakeSnapshots(poolIds: %+v)", poolIds),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(poolIds, "pool IDs"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeSnapshots: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeSnapshots: get current era: %w",
			err,
		)
	}
	// GetStakeSnapshots takes a StrictMaybe (Set PoolId), encoded as a
	// list: an empty list selects all pools (SNothing), while a
	// single-element list holding a tag-258 set restricts the result to
	// those pools (SJust). See dingo issue #2917.
	poolFilter, err := poolFilterQueryParam(poolIds)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeSnapshots: pool filter query param: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakeSnapshots,
		poolFilter,
	)
	return runWrappedQuery[StakeSnapshotsResult](c, query, "stake snapshots")
}

func (c *Client) GetPoolDistr(poolIds []any) (*PoolDistrResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetPoolDistr(poolIds: %+v)", poolIds),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyPoolDistr, c.version) {
		return nil, unsupportedQueryError("GetPoolDistr", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(poolIds, "pool IDs"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetPoolDistr: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetPoolDistr: get current era: %w", err)
	}
	poolFilter, err := poolFilterQueryParam(poolIds)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetPoolDistr: pool filter query param: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyPoolDistr,
		poolFilter,
	)
	var result PoolDistrResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetPoolDistr: run query: %w", err)
	}
	return &result, nil
}

// poolFilterQueryParam encodes the StrictMaybe (Set PoolId) argument used by
// the filtered Shelley pool queries. An empty StrictMaybe requests all pools.
func poolFilterQueryParam[T any](poolIds []T) ([]any, error) {
	poolFilter := []any{}
	if len(poolIds) > 0 {
		poolSet, err := encodeCanonicalPoolIdSet(poolIds)
		if err != nil {
			return nil, fmt.Errorf(
				"poolFilterQueryParam: encode CBOR array: %w",
				err,
			)
		}
		poolFilter = append(poolFilter, cbor.RawMessage(poolSet))
	}
	return poolFilter, nil
}

// GetPoolDistr2 returns the ledger's pool stake distribution, which replaces
// GetPoolDistr from node-to-client protocol version 21.
//
// Passing no pool IDs asks about every pool. The reply carries each pool's
// total delegated stake and the total active stake across all pools, neither of
// which GetPoolDistr returned.
func (c *Client) GetPoolDistr2(
	poolIds []ledger.PoolId,
) (*PoolDistr2Result, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetPoolDistr2(poolIds: %+v)", poolIds),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyPoolDistr2, c.version) {
		return nil, unsupportedQueryError("GetPoolDistr2", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(poolIds, "pool IDs"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetPoolDistr2: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetPoolDistr2: get current era: %w", err)
	}
	// The pool filter is a StrictMaybe encoded as a list, so an empty list asks
	// about every pool rather than about none.
	poolFilter, err := poolFilterQueryParam(poolIds)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetPoolDistr2: pool filter query param: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyPoolDistr2,
		poolFilter,
	)
	var result StakeDistribution2Result
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetPoolDistr2: run query: %w", err)
	}
	return &result.Distribution, nil
}

// GetConstitution returns the current on-chain constitution (CIP-1694).
//
// Use this to read the constitution that governance actions are checked
// against: its metadata anchor (URL and hash of the constitution document)
// and the optional guardrails script hash that constrains protocol-parameter
// and treasury-withdrawal actions.
//
// Response: a [ConstitutionResult] with the anchor and optional guardrails
// script hash (nil when no guardrails script is set).
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetConstitution() (*ConstitutionResult, error) {
	c.Protocol.Logger().
		Debug("calling GetConstitution()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetConstitution: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetConstitution requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyConstitution,
	)
	// The constitution arrives inside the single-element era result wrapper.
	var result struct {
		cbor.StructAsArray
		Constitution ConstitutionResult
	}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return nil, fmt.Errorf(
			"Client.GetConstitution: run query max items: %w",
			err,
		)
	}
	return &result.Constitution, nil
}

// GetGovState returns the full governance state (CIP-1694).
//
// Use this as the one-shot snapshot of everything governance-related: the
// active proposals with their voting state, the constitutional committee, the
// constitution, the current/previous/scheduled protocol parameters, and the
// DRep pulsing state. Prefer the narrower queries ([Client.GetProposals],
// [Client.GetDRepState], [Client.GetCommitteeMembersState]) when you only need
// one piece, as this query returns and decodes considerably more data.
//
// Response: a [GovStateResult]. The protocol parameters are returned as raw
// CBOR because their shape is era-specific; the Committee, FuturePParams and
// DRepPulsingState fields have typed decoders on the result.
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetGovState() (*GovStateResult, error) {
	c.Protocol.Logger().
		Debug("calling GetGovState()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetGovState: get current era: %w", err)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetGovState requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyGovState,
	)
	// The state arrives inside the single-element era result wrapper.
	var result struct {
		cbor.StructAsArray
		State GovStateResult
	}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return nil, fmt.Errorf(
			"Client.GetGovState: run query max items: %w",
			err,
		)
	}
	return &result.State, nil
}

// GetDRepState returns the registration state of delegate representatives
// (DReps) (CIP-1694).
//
// Use this to inspect registered DReps: when each one's activity period
// expires, the deposit it locked at registration, and its optional metadata
// anchor. Pass a list of DRep credentials to filter the response, or nil/empty
// to return the state of every registered DRep.
//
// Response: a [DRepStateResult], a map keyed by each DRep's credential with a
// [DRepStateEntry] value (expiry epoch, deposit, optional anchor).
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetDRepState(
	credentials []lcommon.Credential,
) (*DRepStateResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetDRepState(credentials: %d)", len(credentials)),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(credentials, "credentials"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetDRepState: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetDRepState: get current era: %w", err)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetDRepState requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	// Create a CBOR set from the credentials
	if credentials == nil {
		credentials = []lcommon.Credential{}
	}
	credSet := cbor.Tag{
		Number:  cbor.CborTagSet,
		Content: credentials,
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyDRepState,
		credSet,
	)
	return runWrappedQuery[DRepStateResult](c, query, "DRep state")
}

// GetDRepStakeDistr returns the stake distribution across DReps (CIP-1694).
//
// Use this to read the voting power (total delegated stake, in lovelace) of
// DReps, for example to weigh how a proposal's DRep votes translate into
// stake. Pass a list of DReps to filter the response, or nil/empty for the
// full distribution. Note the [lcommon.Drep] type also covers the predefined
// Abstain and NoConfidence options, not only credential-backed DReps.
//
// Response: a [DRepStakeDistrResult], one [DRepStakeDistrEntry] per DRep in
// the reply, carrying the DRep and the lovelace delegated to it.
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetDRepStakeDistr(
	dreps []lcommon.Drep,
) (*DRepStakeDistrResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetDRepStakeDistr(dreps: %d)", len(dreps)),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(dreps, "DReps"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetDRepStakeDistr: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetDRepStakeDistr: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetDRepStakeDistr requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	// Create a CBOR set from the dreps
	if dreps == nil {
		dreps = []lcommon.Drep{}
	}
	drepSet := cbor.Tag{
		Number:  cbor.CborTagSet,
		Content: dreps,
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyDRepStakeDistr,
		drepSet,
	)
	var result DRepStakeDistrResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetDRepStakeDistr: run query: %w", err)
	}
	return &result, nil
}

// GetCommitteeMembersState returns the state of the constitutional committee
// (CIP-1694).
//
// Use this to inspect committee members and their standing: each member's
// hot-credential authorization status (not-authorized, authorized, or
// resigned), its term status (active, expired, or unrecognized), its term
// expiry epoch, and any change scheduled for the next epoch boundary, along
// with the committee voting threshold and the current epoch.
//
// The three filters narrow the response: by member cold credentials, by hot
// credentials, and by member status (see [MemberStatus]). Pass nil/empty for a
// filter to leave it unconstrained; passing nil for all three returns every
// member. The committee uses a hot/cold key setup, so a member is identified
// by its cold credential and votes with its authorized hot credential.
//
// Response: a [CommitteeMembersStateResult] mapping each member's cold
// credential to a [CommitteeMemberState], plus the [cbor.Rat] threshold (nil
// when the node reports none) and epoch.
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetCommitteeMembersState(
	coldCreds []lcommon.Credential,
	hotCreds []lcommon.Credential,
	statuses []int,
) (*CommitteeMembersStateResult, error) {
	c.Protocol.Logger().
		Debug("calling GetCommitteeMembersState()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(coldCreds, "cold credentials"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetCommitteeMembersState: validate local state query set: %w",
			err,
		)
	}
	if err := validateLocalStateQuerySet(hotCreds, "hot credentials"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetCommitteeMembersState: validate local state query set: %w",
			err,
		)
	}
	if err := validateLocalStateQuerySet(statuses, "statuses"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetCommitteeMembersState: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetCommitteeMembersState: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetCommitteeMembersState requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	// Create CBOR sets for each filter
	if coldCreds == nil {
		coldCreds = []lcommon.Credential{}
	}
	if hotCreds == nil {
		hotCreds = []lcommon.Credential{}
	}
	if statuses == nil {
		statuses = []int{}
	}
	coldSet := cbor.Tag{
		Number:  cbor.CborTagSet,
		Content: coldCreds,
	}
	hotSet := cbor.Tag{
		Number:  cbor.CborTagSet,
		Content: hotCreds,
	}
	statusSet := cbor.Tag{
		Number:  cbor.CborTagSet,
		Content: statuses,
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyCommitteeMembersState,
		coldSet,
		hotSet,
		statusSet,
	)
	// The result arrives inside the single-element era result wrapper.
	var result struct {
		cbor.StructAsArray
		State CommitteeMembersStateResult
	}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return nil, fmt.Errorf(
			"Client.GetCommitteeMembersState: run query max items: %w",
			err,
		)
	}
	return &result.State, nil
}

// GetFilteredVoteDelegatees returns the DRep that each stake credential has
// delegated its vote to (CIP-1694).
//
// Use this to look up where stake credentials have delegated their voting
// rights. Per CIP-1694 a vote-delegation certificate maps a stake credential
// to a DRep credential, so each result is a single [lcommon.Drep]; that DRep
// may be a credential-backed DRep or one of the predefined Abstain or
// NoConfidence options. Pass a list of stake credentials to filter the
// response, or nil/empty to return delegations for all credentials.
//
// Response: a [FilteredVoteDelegateesResult], a map keyed by stake credential
// with the delegated [lcommon.Drep] as the value.
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetFilteredVoteDelegatees(
	credentials []lcommon.Credential,
) (*FilteredVoteDelegateesResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetFilteredVoteDelegatees(credentials: %d)", len(credentials)),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(credentials, "credentials"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetFilteredVoteDelegatees: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetFilteredVoteDelegatees: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetFilteredVoteDelegatees requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	// Create a CBOR set from the credentials
	if credentials == nil {
		credentials = []lcommon.Credential{}
	}
	credSet := cbor.Tag{
		Number:  cbor.CborTagSet,
		Content: credentials,
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyFilteredVoteDelegatees,
		credSet,
	)
	var result FilteredVoteDelegateesResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetFilteredVoteDelegatees: run query: %w",
			err,
		)
	}
	return &result, nil
}

// GetSPOStakeDistr returns the stake-pool-operator (SPO) stake distribution
// used for governance voting (CIP-1694).
//
// Use this to read each pool's governance voting power (the Lovelace delegated
// to it), for example to weigh how SPO votes on a proposal translate into
// stake. This is the governance-voting view of pool stake, distinct from the
// block-production stake distribution returned by [Client.GetStakeDistribution].
// Pass a list of pool IDs to filter the response, or nil/empty for all pools.
//
// Response: an [SPOStakeDistrResult] mapping each pool ID to its voting power
// in Lovelace.
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetSPOStakeDistr(
	poolIds []ledger.PoolId,
) (*SPOStakeDistrResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetSPOStakeDistr(poolIds: %d)", len(poolIds)),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	if err := validateLocalStateQuerySet(poolIds, "pool IDs"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetSPOStakeDistr: validate local state query set: %w",
			err,
		)
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetSPOStakeDistr: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetSPOStakeDistr requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	poolSet, err := encodeCanonicalPoolIdSet(poolIds)
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetSPOStakeDistr: encode CBOR array: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleySPOStakeDistr,
		cbor.RawMessage(poolSet),
	)
	var result SPOStakeDistrResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetSPOStakeDistr: run query: %w", err)
	}
	return &result, nil
}

// GetProposals returns all active governance proposals (CIP-1694).
//
// Use this to enumerate governance actions that are currently open for voting
// and to inspect their tally. Each entry carries the governance action ID (the
// creating transaction hash plus the action's index within that transaction),
// the votes cast so far by the constitutional committee, DReps, and SPOs, the
// raw proposal procedure, and the epoch window during which the action is live
// (proposed-in epoch through expires-after epoch).
//
// Response: a [ProposalsResult], a slice of [GovActionState], one per active
// proposal.
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetProposals() (*ProposalsResult, error) {
	c.Protocol.Logger().
		Debug("calling GetProposals()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf("Client.GetProposals: get current era: %w", err)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetProposals requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyGetProposals,
		cbor.NewSetType([]lcommon.GovActionId{}, true),
	)
	var result ProposalsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetProposals: run query: %w", err)
	}
	return &result, nil
}

// GetRatifyState returns the current governance ratification state (CIP-1694).
//
// Governance actions are checked for ratification on the epoch boundary and
// enacted on the following boundary. Use this to see the outcome of that
// process for the current epoch: the enact state (the committee, constitution,
// protocol parameters, treasury, withdrawals, and previous governance action
// IDs that will take effect), the actions that were ratified/enacted, the IDs
// of actions that expired, and a delayed flag indicating that enactment of
// further actions is held back this epoch (for example behind a hard fork).
//
// Response: a [RatifyStateResult] with the [EnactState], the enacted
// [GovActionState] list, the expired [lcommon.GovActionId] list, and the
// delayed flag.
//
// Era: requires the Conway era or later. Returns an error if the acquired
// ledger state is on an earlier era.
func (c *Client) GetRatifyState() (*RatifyStateResult, error) {
	c.Protocol.Logger().
		Debug("calling GetRatifyState()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetRatifyState: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetRatifyState requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyGetRatifyState,
	)
	// The state arrives inside the single-element era result wrapper.
	var result struct {
		cbor.StructAsArray
		State RatifyStateResult
	}
	if err := c.runQueryMaxItems(query, &result, 1); err != nil {
		return nil, fmt.Errorf(
			"Client.GetRatifyState: run query max items: %w",
			err,
		)
	}
	return &result.State, nil
}

// GetStakePoolDefaultVote returns the vote the ledger counts for a stake pool
// on a governance action the pool does not vote on, which follows from the
// DRep delegation of the pool's reward account.
//
// Requires node-to-client version 20 or later and the Conway era or later.
func (c *Client) GetStakePoolDefaultVote(
	poolId ledger.PoolId,
) (DefaultVote, error) {
	c.Protocol.Logger().
		Debug(
			fmt.Sprintf("calling GetStakePoolDefaultVote(poolId: %s)", poolId),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyStakePoolDefaultVote, c.version) {
		return 0, unsupportedQueryError("QueryStakePoolDefaultVote", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return 0, fmt.Errorf(
			"Client.GetStakePoolDefaultVote: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return 0, fmt.Errorf(
			"QueryStakePoolDefaultVote requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakePoolDefaultVote,
		poolId,
	)
	var result StakePoolDefaultVoteResult
	if err := c.runQuery(query, &result); err != nil {
		return 0, fmt.Errorf(
			"Client.GetStakePoolDefaultVote: run query: %w",
			err,
		)
	}
	return result.Vote, nil
}

// GetStakeDistribution2 returns the ledger's pool stake distribution, which
// replaces GetStakeDistribution from node-to-client version 21. Unlike
// GetPoolDistr2 it takes no pool filter.
func (c *Client) GetStakeDistribution2() (*StakeDistribution2Result, error) {
	c.Protocol.Logger().
		Debug("calling GetStakeDistribution2()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyStakeDistribution2, c.version) {
		return nil, unsupportedQueryError("GetStakeDistribution2", c.version)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeDistribution2: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyStakeDistribution2,
	)
	var result StakeDistribution2Result
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetStakeDistribution2: run query: %w",
			err,
		)
	}
	return &result, nil
}

// GetMaxMajorProtocolVersion returns the highest major protocol version the
// node can follow. Requires node-to-client version 21 or later.
func (c *Client) GetMaxMajorProtocolVersion() (uint64, error) {
	c.Protocol.Logger().
		Debug("calling GetMaxMajorProtocolVersion()",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(
		QueryTypeShelleyMaxMajorProtocolVersion,
		c.version,
	) {
		return 0, unsupportedQueryError(
			"GetMaxMajorProtocolVersion",
			c.version,
		)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return 0, fmt.Errorf(
			"Client.GetMaxMajorProtocolVersion: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyMaxMajorProtocolVersion,
	)
	var result MaxMajorProtocolVersionResult
	if err := c.runQuery(query, &result); err != nil {
		return 0, fmt.Errorf(
			"Client.GetMaxMajorProtocolVersion: run query: %w",
			err,
		)
	}
	return result.Version, nil
}

// GetDRepDelegations returns the stake credentials delegated to each of the
// given DReps. Pass nil or an empty slice to cover every DRep.
//
// Requires node-to-client version 23 or later and the Conway era or later.
func (c *Client) GetDRepDelegations(
	dreps []lcommon.Drep,
) (*DRepDelegationsResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetDRepDelegations(dreps: %d)", len(dreps)),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	if !shelleyQuerySupported(QueryTypeShelleyDRepDelegations, c.version) {
		return nil, unsupportedQueryError("GetDRepDelegations", c.version)
	}
	if err := validateLocalStateQuerySet(dreps, "DReps"); err != nil {
		return nil, fmt.Errorf(
			"Client.GetDRepDelegations: validate local state query set: %w",
			err,
		)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetDRepDelegations: get current era: %w",
			err,
		)
	}
	if currentEra < ledger.EraIdConway {
		return nil, fmt.Errorf(
			"GetDRepDelegations requires Conway era or later (current era: %d)",
			currentEra,
		)
	}
	if dreps == nil {
		dreps = []lcommon.Drep{}
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyDRepDelegations,
		cbor.Tag{Number: cbor.CborTagSet, Content: dreps},
	)
	var result DRepDelegationsResult
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf("Client.GetDRepDelegations: run query: %w", err)
	}
	return &result, nil
}

// GetLedgerPeerSnapshot returns the ledger peer snapshot used by
// node-to-node peer discovery (introduced at node-to-client protocol version
// 19 / cardano-node 10.7). Versions 19 to 22 expose only LedgerPeerKindBig,
// the high-stake pools used by Genesis diffusion; LedgerPeerKindAll requires
// node-to-client version 23 or later.
//
// The returned LedgerPeerSnapshotResult preserves the snapshot slot (or
// origin), each pool's stake, and the typed list of IPv4, IPv6, domain and
// SRV relay endpoints. From version 23 it also carries the snapshot's block
// hash and network magic.
//
// Returns ErrLedgerPeerSnapshotUnsupportedVersion if the negotiated
// node-to-client protocol version does not advertise the query.
func (c *Client) GetLedgerPeerSnapshot(
	peerKind LedgerPeerKind,
) (*LedgerPeerSnapshotResult, error) {
	c.Protocol.Logger().
		Debug(fmt.Sprintf("calling GetLedgerPeerSnapshot(peerKind: %d)", peerKind),
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	var wantVersion uint64
	switch peerKind {
	case LedgerPeerKindAll:
		wantVersion = ledgerPeerSnapshotWireVersionAll
	case LedgerPeerKindBig:
		wantVersion = ledgerPeerSnapshotWireVersionBig
	default:
		return nil, fmt.Errorf("invalid LedgerPeerKind: %d", peerKind)
	}
	c.busyMutex.Lock()
	defer c.endCall()
	if !c.enableGetLedgerPeerSnapshot {
		return nil, ErrLedgerPeerSnapshotUnsupportedVersion
	}
	var params []any
	if c.enableLedgerPeerKind {
		params = []any{int(peerKind)}
	} else {
		if peerKind != LedgerPeerKindBig {
			return nil, ErrLedgerPeerKindUnsupportedVersion
		}
		wantVersion = ledgerPeerSnapshotWireVersion
	}
	currentEra, err := c.getCurrentEra()
	if err != nil {
		return nil, fmt.Errorf(
			"Client.GetLedgerPeerSnapshot: get current era: %w",
			err,
		)
	}
	query := buildShelleyQuery(
		currentEra,
		QueryTypeShelleyGetLedgerPeerSnapshot,
		params...,
	)
	// The snapshot arrives inside the single-element era result wrapper.
	var result struct {
		cbor.StructAsArray
		Snapshot LedgerPeerSnapshotResult
	}
	if err := c.runQuery(query, &result); err != nil {
		return nil, fmt.Errorf(
			"Client.GetLedgerPeerSnapshot: run query: %w",
			err,
		)
	}
	if result.Snapshot.Version != wantVersion {
		return nil, fmt.Errorf("%w: got %d, expected %d",
			ErrLedgerPeerSnapshotUnsupportedWireVersion,
			result.Snapshot.Version,
			wantVersion,
		)
	}
	return &result.Snapshot, nil
}

func (c *Client) messageHandler(msg protocol.Message) error {
	var err error
	switch msg.Type() {
	case MessageTypeAcquired:
		err = c.handleAcquired()
	case MessageTypeFailure:
		err = c.handleFailure(msg)
	case MessageTypeResult:
		err = c.handleResult(msg)
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

func (c *Client) handleAcquired() error {
	c.Protocol.Logger().
		Debug("acquired",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	// Check for shutdown
	select {
	case <-c.DoneChan():
		return protocol.ErrProtocolShuttingDown
	default:
	}
	c.acquired = true
	// Invalidate the cached era before signaling completion on
	// acquireResultChan, not after: a caller blocked in acquire() wakes up
	// on that channel receive and can immediately call a query that reads
	// currentEra (getCurrentEra, via GetCurrentProtocolParams/GetEpochNo/
	// etc.). Writing it after the send has no happens-before relationship
	// to that caller's subsequent read -- a data race under the Go memory
	// model, confirmed live under -race with a low-latency (fast, local)
	// server, where the window between the two statements is otherwise
	// too narrow to hit against normal network latency.
	c.currentEra = -1
	c.acquireResultChan <- nil
	return nil
}

func (c *Client) handleFailure(msg protocol.Message) error {
	c.Protocol.Logger().
		Debug("failed",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	// Check for shutdown
	select {
	case <-c.DoneChan():
		return protocol.ErrProtocolShuttingDown
	default:
	}
	msgFailure := msg.(*MsgFailure)
	var acquireErr error
	switch msgFailure.Failure {
	case AcquireFailurePointTooOld:
		acquireErr = ErrAcquireFailurePointTooOld
	case AcquireFailurePointNotOnChain:
		acquireErr = ErrAcquireFailurePointNotOnChain
	default:
		return fmt.Errorf("unknown failure type: %d", msgFailure.Failure)
	}
	// Failure releases the snapshot even after ReAcquire. Publish idle state
	// before waking a caller that can immediately acquire or query again.
	c.acquired = false
	c.currentEra = -1
	c.acquireResultChan <- acquireErr
	return nil
}

func (c *Client) handleResult(msg protocol.Message) error {
	c.Protocol.Logger().
		Debug("results",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	// Check for shutdown
	select {
	case <-c.DoneChan():
		return protocol.ErrProtocolShuttingDown
	default:
	}
	msgResult := msg.(*MsgResult)
	c.queryResultChan <- msgResult.Result
	return nil
}

func (c *Client) acquire(acquireTarget AcquireTarget) error {
	if _, ok := acquireTarget.(AcquireImmutableTip); ok &&
		!c.enableAcquireImmutableTip {
		return ErrAcquireImmutableTipUnsupportedVersion
	}
	var msg protocol.Message
	if c.acquired {
		switch t := acquireTarget.(type) {
		case AcquireSpecificPoint:
			msg = NewMsgReAcquire(t.Point)
		case AcquireVolatileTip:
			msg = NewMsgReAcquireVolatileTip()
		case AcquireImmutableTip:
			msg = NewMsgReAcquireImmutableTip()
		default:
			return errors.New("invalid acquire point provided")
		}
	} else {
		switch t := acquireTarget.(type) {
		case AcquireSpecificPoint:
			msg = NewMsgAcquire(t.Point)
		case AcquireVolatileTip:
			msg = NewMsgAcquireVolatileTip()
		case AcquireImmutableTip:
			msg = NewMsgAcquireImmutableTip()
		default:
			return errors.New("invalid acquire point provided")
		}
	}
	if err := c.SendMessage(msg); err != nil {
		return fmt.Errorf("client.acquire: send message: %w", err)
	}
	err, ok := <-c.acquireResultChan
	if !ok {
		return protocol.ErrProtocolShuttingDown
	}
	return err
}

func (c *Client) release() error {
	// MsgRelease is legal only in Acquired; from Idle it is a protocol error
	// that closes the connection.
	if !c.acquired {
		return ErrNotAcquired
	}
	msg := NewMsgRelease()
	if err := c.SendMessage(msg); err != nil {
		return fmt.Errorf("client.release: send message: %w", err)
	}
	c.acquired = false
	c.currentEra = -1
	return nil
}

// endCall ends a public call: it releases a state the call's queries
// acquired for themselves, then lets the next call in. The release has to
// happen inside busyMutex so that no other call can query that state first.
func (c *Client) endCall() {
	defer c.busyMutex.Unlock()
	if !c.implicitAcquired {
		return
	}
	c.implicitAcquired = false
	// A failed acquire inside the call has already returned to Idle,
	// where MsgRelease is a protocol error.
	if !c.acquired {
		return
	}
	if err := c.release(); err != nil {
		// SendMessage fails only once the protocol is shutting down, and then
		// every later call fails too, so there is no stale state to answer
		// from and the call's own result stands.
		c.Protocol.Logger().
			Debug("releasing implicitly acquired state failed",
				"component", "network",
				"protocol", ProtocolName,
				"role", "client",
				"connection_id", c.callbackContext.ConnectionId.String(),
				"error", err,
			)
	}
}

func (c *Client) runQuery(query any, result any) error {
	return c.runQueryMaxItems(query, result, 0)
}

// runQueryMaxItems runs a query whose reply is an array of at most maxItems
// items and rejects a longer one before decoding into result. A maxItems of
// zero leaves the reply unbounded.
//
// With nothing acquired, it acquires the volatile tip for the rest of the
// public call, and endCall releases it. Holding it for the whole call, not
// one query, keeps a call that asks for the era and then an era-specific
// query on one ledger state; holding it past the call would answer every
// later call from this one's snapshot.
func (c *Client) runQueryMaxItems(
	query any,
	result any,
	maxItems int,
) error {
	msg := NewMsgQuery(query)
	if !c.acquired {
		if err := c.acquire(AcquireVolatileTip{}); err != nil {
			return fmt.Errorf("Client.runQueryMaxItems: acquire: %w", err)
		}
		c.implicitAcquired = true
	}
	if err := c.SendMessage(msg); err != nil {
		return fmt.Errorf("Client.runQueryMaxItems: send message: %w", err)
	}
	resultCbor, ok := <-c.queryResultChan
	if !ok {
		return protocol.ErrProtocolShuttingDown
	}
	if maxItems > 0 {
		if err := boundArray(resultCbor, maxItems, "query result"); err != nil {
			return fmt.Errorf("Client.runQueryMaxItems: bound array: %w", err)
		}
	}
	if _, err := cbor.Decode(resultCbor, result); err != nil {
		return fmt.Errorf("Client.runQueryMaxItems: cbor decode: %w", err)
	}
	return nil
}

// eraFilterSet encodes a filter that the reference writes with the era's own
// encoding (LC.toEraCBOR @era in ouroboros-consensus encodeShelleyQuery).
// From Conway, protocol version 9, a set carries tag 258. Before it, a set is
// a plain array and the node's decoder (decodeSet in cardano-ledger-binary)
// refuses the tag. A nil filter is the empty set, not CBOR null.
func eraFilterSet[T any](items []T, era int) cbor.SetType[T] {
	if items == nil {
		items = []T{}
	}
	return cbor.NewSetType(items, era >= ledger.EraIdConway)
}

// Helper function for getting the current era
// The current era is needed for many other queries
func (c *Client) getCurrentEra() (int, error) {
	select {
	case <-c.DoneChan():
		return -1, protocol.ErrProtocolShuttingDown
	default:
	}
	// Return cached era, if available
	if c.currentEra > -1 {
		return c.currentEra, nil
	}
	query := buildHardForkQuery(QueryTypeHardForkCurrentEra)
	var result int
	if err := c.runQuery(query, &result); err != nil {
		return -1, fmt.Errorf("Client.getCurrentEra: run query: %w", err)
	}
	c.currentEra = result
	return result, nil
}
