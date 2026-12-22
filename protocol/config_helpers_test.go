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

package protocol_test

import (
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/leiosvotes"
)

func mustLeiosVotesServer(
	protoOptions protocol.ProtocolOptions,
) *leiosvotes.Server {
	s, err := leiosvotes.NewServer(protoOptions, nil)
	if err != nil {
		panic(err)
	}
	return s
}

func mustLeiosVotesClient(
	protoOptions protocol.ProtocolOptions,
) *leiosvotes.Client {
	c, err := leiosvotes.NewClient(protoOptions, nil)
	if err != nil {
		panic(err)
	}
	return c
}
