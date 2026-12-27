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

package leiosnotify

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/internal/stopping"
)

type Client struct {
	*protocol.Protocol
	config          *Config
	callbackContext CallbackContext
	// busyMutex guards notificationRunning and pipelinedRequestNext, and
	// serializes concurrent Sync calls.
	busyMutex            sync.Mutex
	notificationChan     chan protocol.Message
	pipelinedRequestNext int
	notificationRunning  bool
	// sendMutex is held from the check of quitting through the sends it
	// allows, and by Stop while it sets quitting and sends MsgQuit, so no
	// request can follow MsgQuit onto the wire.
	sendMutex sync.Mutex
	quitting  atomic.Bool
	// quitChan is closed when Stop begins, before it waits for sendMutex.
	quitChan  chan struct{}
	onceStart sync.Once
	onceStop  sync.Once
}

func NewClient(protoOptions protocol.ProtocolOptions, cfg *Config) *Client {
	if cfg == nil {
		tmpCfg := NewConfig()
		cfg = &tmpCfg
	}
	c := &Client{
		config:           cfg,
		notificationChan: make(chan protocol.Message),
		quitChan:         make(chan struct{}),
	}
	c.callbackContext = CallbackContext{
		Client:             c,
		ConnectionId:       protoOptions.ConnectionId,
		ConnectionDoneChan: protoOptions.ConnectionDoneChan,
	}
	protoConfig := c.config.protocolConfig(protocol.ProtocolConfig{
		Name:                ProtocolName,
		ProtocolId:          ProtocolId,
		Muxer:               protoOptions.Muxer,
		Logger:              protoOptions.Logger,
		ErrorChan:           protoOptions.ErrorChan,
		Mode:                protoOptions.Mode,
		Role:                protocol.ProtocolRoleClient,
		MessageHandlerFunc:  c.messageHandler,
		MessageFromCborFunc: NewMsgFromCbor,
		InitialState:        StateIdle,
	})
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
			close(c.notificationChan)
		}()
	})
}

// Stop sends the message that ends the client's run and waits up to 250ms
// for it to be written, then stops the protocol. It signals shutdown at
// once. When ctx is the Context of a CallbackContext this client passed to a
// callback, Stop returns without waiting for the protocol's goroutines,
// since the goroutine running the callback is one of them. Otherwise it
// waits until they have returned, or until ctx is done, in which case it
// returns ctx.Err() and shutdown still proceeds.
func (c *Client) Stop(ctx context.Context) error {
	var err error
	c.onceStop.Do(func() {
		c.Protocol.Logger().
			Debug("stopping client protocol",
				"component", "network",
				"protocol", ProtocolName,
				"connection_id", c.callbackContext.ConnectionId.String(),
			)
		c.quitting.Store(true)
		// A refill holds sendMutex until the send queue has taken it all,
		// which can need further replies to be read.
		close(c.quitChan)
		c.sendMutex.Lock()
		defer c.sendMutex.Unlock()
		err = stopping.SendDone(ctx, c.Protocol, NewMsgQuit())
	})
	if err := c.Protocol.Stop(ctx); err != nil {
		return fmt.Errorf("Client.Stop: stop protocol: %w", err)
	}
	return err
}

// Sync starts an async process to fetch Leios notifications. Notification messages will be delivered via the
// Notification callback function specified in the protocol config
func (c *Client) Sync() error {
	if c.config.NotificationFunc == nil {
		return errors.New(
			"you must configure NotificationFunc to receive notifications",
		)
	}
	c.busyMutex.Lock()
	defer c.busyMutex.Unlock()
	// After Stop the loop stays parked until the protocol ends, so the
	// shutdown is checked first.
	if c.quitting.Load() {
		return protocol.ErrProtocolShuttingDown
	}
	if c.notificationRunning {
		return errors.New("notification loop is already running")
	}
	if err := c.sendRequests(1); err != nil {
		return fmt.Errorf("Client.Sync: send requests: %w", err)
	}
	// Reset pipelined message counter
	c.pipelinedRequestNext = 0
	// The loop cannot start once the protocol's goroutines have been joined
	// or the connection has begun to close.
	if !c.startNotificationLoop() {
		return protocol.ErrProtocolShuttingDown
	}
	c.notificationRunning = true
	return nil
}

func (c *Client) startNotificationLoop() bool {
	return c.RunLoop("notification loop", c.notificationLoop)
}

func (c *Client) notificationLoop() {
	defer func() {
		c.busyMutex.Lock()
		c.notificationRunning = false
		c.busyMutex.Unlock()
	}()
	// Refills are queued on their own goroutine: queueing can block until the
	// protocol has handled further replies, which this loop must keep taking.
	// A refill is asked for only once every earlier request has been
	// answered, so one slot is enough for the ask never to block.
	refillChan := make(chan int, 1)
	defer close(refillChan)
	if !c.RunLoop("notification requester", func() {
		c.requestLoop(refillChan)
	}) {
		return
	}
	for {
		// Wait for a notification to be received
		select {
		case msg, ok := <-c.notificationChan:
			if !ok {
				// Channel is closed, which means we're shutting down
				return
			}
			err := c.config.NotificationFunc(c.callbackContext.withOwner(c.Protocol), msg)
			if err != nil {
				if errors.Is(err, ErrStopNotificationProcess) {
					c.drainPipelinedMessages()
					return
				}
				c.SendError(err)
				return
			}
		case <-c.DoneChan():
			// Protocol is shutting down
			return
		}
		c.busyMutex.Lock()
		// Wait for next notification if we have pipelined messages
		if c.pipelinedRequestNext > 0 {
			c.pipelinedRequestNext--
			c.busyMutex.Unlock()
			continue
		}
		// Request the next notification(s)
		msgCount := max(c.config.PipelineLimit, 1)
		c.pipelinedRequestNext = msgCount - 1
		c.busyMutex.Unlock()
		if c.quitting.Load() {
			return
		}
		refillChan <- msgCount
	}
}

// requestLoop queues the refills the notification loop asks for.
func (c *Client) requestLoop(refillChan <-chan int) {
	for count := range refillChan {
		if err := c.sendRequests(count); err != nil {
			if !errors.Is(err, protocol.ErrProtocolShuttingDown) {
				c.SendError(err)
			}
			return
		}
	}
}

// sendRequests sends count notification requests, or none once Stop has sent
// MsgQuit, after which the protocol allows no request.
func (c *Client) sendRequests(count int) error {
	c.sendMutex.Lock()
	defer c.sendMutex.Unlock()
	if c.quitting.Load() {
		return protocol.ErrProtocolShuttingDown
	}
	for range count {
		if err := c.SendMessage(NewMsgNotificationRequestNext()); err != nil {
			return fmt.Errorf("Client.sendRequests: send message: %w", err)
		}
	}
	return nil
}

// drainPipelinedMessages consumes remaining pipelined notification messages
// from the notification channel to unblock handle* senders.
func (c *Client) drainPipelinedMessages() {
	c.busyMutex.Lock()
	remaining := c.pipelinedRequestNext
	c.pipelinedRequestNext = 0
	c.busyMutex.Unlock()
	for remaining > 0 {
		select {
		case _, ok := <-c.notificationChan:
			if !ok {
				return
			}
			remaining--
		case <-c.DoneChan():
			return
		}
	}
}

func (c *Client) messageHandler(msg protocol.Message) error {
	var err error
	switch msg.Type() {
	case MessageTypeBlockAnnouncement:
		c.handleBlockAnnouncement(msg)
	case MessageTypeBlockOffer:
		c.handleBlockOffer(msg)
	case MessageTypeBlockTxsOffer:
		c.handleBlockTxsOffer(msg)
	case MessageTypeVotesOffer:
		c.handleVotesOffer(msg)
	case MessageTypeCanceled:
		// Answers a request that was outstanding when this client quit. It
		// carries no notification, so there is nothing to deliver. Before
		// MsgQuit it is refused: the notification loop counts on an answer
		// to every request, so a canceled one would stall it.
		if !c.quitting.Load() {
			err = ErrUnexpectedCanceled
		}
	case MessageTypeDone:
		// The server has acknowledged MsgQuit and the protocol is over
	default:
		err = fmt.Errorf(
			"%s: received unexpected message type %d",
			ProtocolName,
			msg.Type(),
		)
	}
	return err
}

func (c *Client) handleBlockAnnouncement(msg protocol.Message) {
	c.deliverNotification(msg)
}

func (c *Client) handleBlockOffer(msg protocol.Message) {
	c.deliverNotification(msg)
}

func (c *Client) handleBlockTxsOffer(msg protocol.Message) {
	c.deliverNotification(msg)
}

func (c *Client) handleVotesOffer(msg protocol.Message) {
	c.deliverNotification(msg)
}

// deliverNotification hands msg to the notification loop. It also gives up
// once Stop has begun, when the notification is no longer wanted, and
// once the protocol is stopping: the loop may already have returned (a
// failing NotificationFunc stops the protocol and ends it), and DoneChan
// closes only after this receive loop handler returns, so waiting on DoneChan
// alone would block the receive loop, and every Stop that joins it, for ever.
func (c *Client) deliverNotification(msg protocol.Message) {
	select {
	case <-c.DoneChan():
	case <-c.StopChan():
	case <-c.quitChan:
	case c.notificationChan <- msg:
	}
}
