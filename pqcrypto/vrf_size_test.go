// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pqcrypto

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/internal/lav"
)

func TestVRFSizesMatchTheLaVImplementation(t *testing.T) {
	t.Parallel()
	if VRFSeedSize != lav.SeedSize {
		t.Fatalf("VRFSeedSize %d, LaV seed size %d", VRFSeedSize, lav.SeedSize)
	}
	if VRFOutputSize != lav.OutputSize {
		t.Fatalf("VRFOutputSize %d, LaV output size %d", VRFOutputSize, lav.OutputSize)
	}
}
