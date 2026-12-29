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

package muxer

import (
	"context"
	"sync"

	"github.com/blinklabs-io/gouroboros/internal/lockcheck"
)

// protocolLoops tracks the goroutines that run the mini-protocols on this
// muxer's connection, so the connection can wait for them when it closes.
// The reference mux runs every mini-protocol thread in a job pool and
// cancels and waits for all of them before its run returns (network-mux
// Network/Mux.hs:280-287, Control/Concurrent/JobPool.hs:105-109).
type protocolLoops struct {
	// mu guards closed, running, excused and changed.
	mu      sync.Mutex
	closed  bool
	running map[*protocolLoop]struct{}
	// excused holds the owners whose loops WaitProtocolLoops does not wait
	// for, including loops an excused owner starts later: a callback of an
	// excused owner may start another of its loops while it waits for the
	// connection to close.
	excused map[any]struct{}
	// changed is closed, and replaced, whenever a loop exits or is
	// excused, waking waiters to re-check.
	changed chan struct{}
}

type protocolLoop struct {
	// owner identifies the protocol instance the loop belongs to.
	owner any
}

// notifyLocked wakes every waiter to re-check. The caller must hold l.mu.
func (l *protocolLoops) notifyLocked() {
	lockcheck.Held(&l.mu)
	if l.changed != nil {
		close(l.changed)
	}
	l.changed = make(chan struct{})
}

// waitUntil blocks until done, evaluated with mu held, is true, or until ctx
// is done, when it returns ctx.Err().
func (l *protocolLoops) waitUntil(ctx context.Context, done func() bool) error {
	for {
		l.mu.Lock()
		if done() {
			l.mu.Unlock()
			return nil
		}
		if l.changed == nil {
			l.changed = make(chan struct{})
		}
		changed := l.changed
		l.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// StartProtocolLoops starts each of loops on its own goroutine, tracked as
// belonging to owner so that WaitProtocolLoops waits for it. It starts none
// and returns false once CloseProtocolLoops has been called.
func (m *Muxer) StartProtocolLoops(owner any, loops ...func()) bool {
	l := &m.protocolLoops
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false
	}
	if l.running == nil {
		l.running = make(map[*protocolLoop]struct{})
	}
	for _, loop := range loops {
		entry := &protocolLoop{owner: owner}
		l.running[entry] = struct{}{}
		go func() {
			defer func() {
				l.mu.Lock()
				delete(l.running, entry)
				l.notifyLocked()
				l.mu.Unlock()
			}()
			loop()
		}()
	}
	return true
}

// CloseProtocolLoops makes every later StartProtocolLoops start nothing.
func (m *Muxer) CloseProtocolLoops() {
	l := &m.protocolLoops
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
}

// WaitProtocolLoops returns once every protocol loop has exited, except the
// loops excused by ExcuseProtocolLoops, or returns ctx.Err() once ctx is
// done.
func (m *Muxer) WaitProtocolLoops(ctx context.Context) error {
	l := &m.protocolLoops
	return l.waitUntil(ctx, func() bool {
		for entry := range l.running {
			if _, excused := l.excused[entry.owner]; !excused {
				return false
			}
		}
		return true
	})
}

// ExcuseProtocolLoops excuses owner's loops, running or started later, from
// WaitProtocolLoops, for a callback of owner that closes the connection:
// the wait would otherwise wait for the callback's own caller. Owners are
// compared by identity; it reports whether owner has a running loop on this
// muxer.
func (m *Muxer) ExcuseProtocolLoops(owner any) bool {
	l := &m.protocolLoops
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.excused == nil {
		l.excused = make(map[any]struct{})
	}
	l.excused[owner] = struct{}{}
	l.notifyLocked()
	for entry := range l.running {
		if entry.owner == owner {
			return true
		}
	}
	return false
}

// WaitProtocolLoopsExcept returns once every protocol loop that does not
// belong to owner has exited, excused or not, or returns ctx.Err() once ctx
// is done. A nil owner excepts nothing.
func (m *Muxer) WaitProtocolLoopsExcept(ctx context.Context, owner any) error {
	l := &m.protocolLoops
	return l.waitUntil(ctx, func() bool {
		for entry := range l.running {
			if owner == nil || entry.owner != owner {
				return false
			}
		}
		return true
	})
}
