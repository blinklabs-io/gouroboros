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

package leiosvotes_test

import (
	"github.com/blinklabs-io/gouroboros/protocol"
	"github.com/blinklabs-io/gouroboros/protocol/leiosvotes"
)

// mustNewConfig builds a Config and panics if the options are invalid.
func mustNewConfig(
	options ...leiosvotes.LeiosVotesOptionFunc,
) leiosvotes.Config {
	cfg, err := leiosvotes.NewConfig(options...)
	if err != nil {
		panic(err)
	}
	return cfg
}

// mustNewClient builds a Client and panics if cfg is invalid.
func mustNewClient(
	protoOptions protocol.ProtocolOptions,
	cfg *leiosvotes.Config,
) *leiosvotes.Client {
	c, err := leiosvotes.NewClient(protoOptions, cfg)
	if err != nil {
		panic(err)
	}
	return c
}

// mustNewServer builds a Server and panics if cfg is invalid.
func mustNewServer(
	protoOptions protocol.ProtocolOptions,
	cfg *leiosvotes.Config,
) *leiosvotes.Server {
	s, err := leiosvotes.NewServer(protoOptions, cfg)
	if err != nil {
		panic(err)
	}
	return s
}
