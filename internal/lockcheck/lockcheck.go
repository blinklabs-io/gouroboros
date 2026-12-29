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

// Package lockcheck verifies that a required lock is held on entry to a helper.
// The checks run only in race-detector builds and are no-ops otherwise.
//
// Go mutexes record no owner, so a check proves only that some goroutine holds
// the lock. It never fails for a correct caller, and it catches an incorrect
// one whenever no other goroutine happens to hold the lock.
package lockcheck

type locker interface {
	TryLock() bool
	Unlock()
}

type readLocker interface {
	TryRLock() bool
	RUnlock()
}
