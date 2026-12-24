// Copyright 2024 Blink Labs Software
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

package keepalive

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
	"github.com/blinklabs-io/gouroboros/protocol"
)

// Client implements the keep-alive protocol client, responsible for sending keep-alive messages and handling responses.
type Client struct {
	*protocol.Protocol
	config *Config
	// period is config.Period, or the default when that is not positive:
	// a zero period re-arms the timer at once, pinging as fast as the
	// server answers.
	period   time.Duration
	cookie   uint16
	inFlight bool
	// cookieMutex guards cookie and inFlight.
	cookieMutex     sync.Mutex
	callbackContext CallbackContext
	timer           *time.Timer
	// timerMutex guards timer and orders each timerCallbacks.Add before
	// the cleanup loop's Wait.
	timerMutex sync.Mutex
	// timerCallbacks counts the timer callbacks that are armed or running:
	// one is added under timerMutex for each timer armed, and released when
	// a Stop prevents that timer from firing or when its callback returns.
	// startTimer adds none once shutdown has begun, and the cleanup loop
	// takes timerMutex after that, so its Wait follows every Add.
	timerCallbacks sync.WaitGroup
	onceStart      sync.Once
	// scheduleHook is test-only synchronization for the shutdown race.
	scheduleHook func()
	// stopHook, when set by a test, runs in Stop once the timer is cleared.
	stopHook func()
}

// NewClient creates and returns a new keep-alive protocol client with the given options and configuration.
func NewClient(protoOptions protocol.ProtocolOptions, cfg *Config) *Client {
	if cfg == nil {
		tmpCfg := NewConfig()
		cfg = &tmpCfg
	}
	c := &Client{
		config: cfg,
		period: cfg.Period,
		cookie: cfg.Cookie,
	}
	if c.period <= 0 {
		c.period = DefaultKeepAlivePeriod * time.Second
	}
	c.callbackContext = CallbackContext{
		Client:       c,
		ConnectionId: protoOptions.ConnectionId,
	}
	stateMap := clientStateMap(c.config.Timeout)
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
		InitialState:        StateClient,
	}
	c.Protocol = protocol.New(protoConfig)
	return c
}

// clientStateMap returns StateMap with timeout as the client's limit on the
// server's answer, or the default for a timeout that is not positive: the
// engine arms no timer for a zero one, so a silent server would never be
// noticed, and the in-flight ping would stop every later one.
func clientStateMap(timeout time.Duration) protocol.StateMap {
	if timeout <= 0 {
		timeout = DefaultKeepAliveTimeout * time.Second
	}
	stateMap := StateMap.Copy()
	if entry, ok := stateMap[StateServer]; ok {
		entry.Timeout = timeout
		stateMap[StateServer] = entry
	}
	return stateMap
}

// Start begins the keep-alive protocol client and starts sending keep-alive messages at the configured interval.
func (c *Client) Start() {
	c.onceStart.Do(func() {
		c.cookieMutex.Lock()
		c.cookie = c.config.Cookie
		c.cookieMutex.Unlock()
		c.Protocol.Logger().
			Debug("starting client protocol",
				"component", "network",
				"protocol", ProtocolName,
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
		c.Protocol.Start()
		// The cleanup is one of the protocol's loops, so Stop and the
		// connection's Close also wait for a timer callback already
		// running. When RunLoop refuses, the protocol is stopping or done
		// and startTimer arms nothing.
		c.RunLoop("keep-alive timer cleanup", func() {
			select {
			case <-c.StopChan():
			case <-c.DoneChan():
			}
			c.timerMutex.Lock()
			c.stopTimerLocked()
			c.timerMutex.Unlock()
			c.timerCallbacks.Wait()
		})
		c.sendKeepAlive()
	})
}

// sendKeepAlive sends a keep-alive message and schedules the next one.
func (c *Client) sendKeepAlive() {
	c.cookieMutex.Lock()
	if c.inFlight {
		c.cookieMutex.Unlock()
		c.startTimer()
		return
	}
	cookie := c.cookie
	c.inFlight = true
	c.cookieMutex.Unlock()
	msg := NewMsgKeepAlive(cookie)
	if err := c.SendMessage(msg); err != nil {
		c.cookieMutex.Lock()
		c.inFlight = false
		c.cookieMutex.Unlock()
		c.SendError(err)
	}
	// Schedule timer
	if c.scheduleHook != nil {
		c.scheduleHook()
	}
	c.startTimer()
}

// startTimer starts or resets the keep-alive timer for periodic keep-alive messages.
func (c *Client) startTimer() {
	if c.IsStopping() || c.IsDone() {
		return
	}
	c.timerMutex.Lock()
	defer c.timerMutex.Unlock()
	if c.IsStopping() || c.IsDone() {
		return
	}
	c.stopTimerLocked()
	c.timerCallbacks.Add(1)
	c.timer = time.AfterFunc(c.period, func() {
		defer c.timerCallbacks.Done()
		c.sendKeepAlive()
	})
}

// stopTimerLocked stops and clears the armed timer, releasing its count
// when the Stop prevented the callback. The caller must hold c.timerMutex.
func (c *Client) stopTimerLocked() {
	lockcheck.Held(&c.timerMutex)
	if c.timer != nil && c.timer.Stop() {
		c.timerCallbacks.Done()
	}
	c.timer = nil
}

// Stop stops the keep-alive protocol client and cancels any pending timers.
//
// Stop signals shutdown at once. When ctx is the Context of a
// CallbackContext this client passed to a callback, Stop returns without
// waiting, since the goroutine running the callback is one it would wait
// for. Otherwise it waits until the protocol's goroutines have returned, or
// until ctx is done, in which case it returns ctx.Err() and shutdown still
// proceeds.
func (c *Client) Stop(ctx context.Context) error {
	// Signal first: startTimer checks for shutdown under timerMutex, so a
	// timer callback already running arms no timer once it is cleared.
	proto := c.Protocol
	_ = proto.Stop(proto.CallbackContext()) //nolint:contextcheck // the callback marker makes this Stop only signal
	c.timerMutex.Lock()
	c.stopTimerLocked()
	c.timerMutex.Unlock()
	if c.stopHook != nil {
		c.stopHook()
	}
	return proto.Stop(ctx)
}

// messageHandler handles incoming protocol messages for the client.
func (c *Client) messageHandler(msg protocol.Message) error {
	var err error
	switch msg.Type() {
	case MessageTypeKeepAliveResponse:
		err = c.handleKeepAliveResponse(msg)
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

// handleKeepAliveResponse processes a keep-alive response message from the server.
func (c *Client) handleKeepAliveResponse(msgGeneric protocol.Message) error {
	c.Protocol.Logger().
		Debug("keepalive response",
			"component", "network",
			"protocol", ProtocolName,
			"role", "client",
			"connection_id", c.callbackContext.ConnectionId.String(),
		)
	msg := msgGeneric.(*MsgKeepAliveResponse)
	c.cookieMutex.Lock()
	expectedCookie := c.cookie
	if msg.Cookie == expectedCookie {
		c.cookie++
		c.inFlight = false
	}
	c.cookieMutex.Unlock()
	if msg.Cookie != expectedCookie {
		return fmt.Errorf(
			"%s: unexpected cookie in response, expected %d but received %d",
			ProtocolName,
			expectedCookie,
			msg.Cookie,
		)
	}

	if c.config != nil && c.config.KeepAliveResponseFunc != nil {
		callbackContext := c.callbackContext.withOwner(c.Protocol)
		return c.config.KeepAliveResponseFunc(callbackContext, msg.Cookie)
	}
	// Call optional notification callback if provided
	if c.config != nil && c.config.OnKeepAliveResponseReceived != nil {
		c.config.OnKeepAliveResponseReceived(
			c.callbackContext.ConnectionId,
			msg.Cookie,
		)
	}

	return nil
}
