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

// Package chanlock provides a mutex whose waiters can give up.
package chanlock

// Mutex is a mutual exclusion lock that can be waited for in a select, by
// sending on it. It must be made with New. Like sync.Mutex it has no owner, so
// one goroutine may lock it and another unlock it.
type Mutex chan struct{}

// New returns an unlocked Mutex.
func New() Mutex {
	return make(Mutex, 1)
}

// Lock blocks until the lock is acquired.
func (m Mutex) Lock() {
	m <- struct{}{}
}

// TryLock acquires the lock if it is free and reports whether it did.
func (m Mutex) TryLock() bool {
	select {
	case m <- struct{}{}:
		return true
	default:
		return false
	}
}

// Unlock releases the lock. It panics if the lock is not held.
func (m Mutex) Unlock() {
	select {
	case <-m:
	default:
		panic("chanlock: unlock of unlocked Mutex")
	}
}
