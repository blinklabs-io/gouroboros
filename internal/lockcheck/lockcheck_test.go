//go:build race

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

package lockcheck

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHeld(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	require.Panics(t, func() { Held(&mu) })
	mu.Lock()
	defer mu.Unlock()
	require.NotPanics(t, func() { Held(&mu) })
}

func TestRWMutex(t *testing.T) {
	t.Parallel()

	var mu sync.RWMutex
	require.Panics(t, func() { Held(&mu) })
	require.Panics(t, func() { WriteHeld(&mu) })

	mu.RLock()
	require.NotPanics(t, func() { Held(&mu) })
	require.Panics(t, func() { WriteHeld(&mu) })
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	require.NotPanics(t, func() { Held(&mu) })
	require.NotPanics(t, func() { WriteHeld(&mu) })
}
