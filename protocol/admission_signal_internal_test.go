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

package protocol

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Every change to an admission input must wake a waiting read loop, which no
// longer rechecks on a timer.
func TestInboundAdmissionWaitWakesOnChange(t *testing.T) {
	const requestType = uint8(1)
	idle := NewState(1, "Idle")
	busy := NewState(2, "Busy")
	for name, change := range map[string]func(*testing.T, *Protocol){
		"pipelined request added": func(_ *testing.T, p *Protocol) {
			p.addPendingPipelinedRequest()
		},
		"pipelined reply released": func(_ *testing.T, p *Protocol) {
			p.releasePipelinedReplyAdmission()
		},
		"state changed": func(t *testing.T, p *Protocol) {
			require.NoError(t, p.transitionState(
				&MessageBase{MessageType: requestType},
			))
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := &Protocol{
				config: ProtocolConfig{
					Name:         "test",
					Role:         ProtocolRoleClient,
					InitialState: idle,
					StateMap: StateMap{
						idle: {
							Agency: AgencyClient,
							Transitions: []StateTransition{{
								MsgType:  requestType,
								NewState: busy,
							}},
						},
						busy: {Agency: AgencyServer},
					},
				},
				doneChan:                make(chan struct{}),
				stopChan:                make(chan struct{}),
				sendReadyChan:           make(chan bool, 1),
				recvStateChangedChan:    make(chan struct{}, 1),
				handlerDoneChan:         make(chan struct{}),
				pendingPipelinedReplies: 1,
			}
			transitions := make(chan protocolStateTransition)
			p.stateTransitionChan = transitions
			go p.stateLoop(transitions)
			t.Cleanup(func() { _ = p.Stop(context.Background()) })
			select {
			case <-p.recvStateChangedChan:
			case <-time.After(time.Second):
				t.Fatal("state loop did not publish its initial state")
			}

			wait := p.newInboundAdmissionWait()
			change(t, p)
			woken := make(chan bool, 1)
			go func() { woken <- wait() }()
			select {
			case ok := <-woken:
				require.True(t, ok)
			case <-time.After(time.Second):
				t.Fatal("admission wait was not woken")
			}
		})
	}
}
