// Copyright 2025 Blink Labs Software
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

package txsubmission

import "errors"

// ErrStopServerProcess is used as a special return value from a RequestTxIds handler function to signify
// that the server should stop asking for transactions. This should only be used when the request is blocking
var ErrStopServerProcess = errors.New("stop server process")

// ReplyRejectionReason names why a server refused a peer's MsgReplyTxs.
type ReplyRejectionReason string

const (
	// ReplyRejectionCountExceeded: the reply held more bodies than requested.
	ReplyRejectionCountExceeded ReplyRejectionReason = "count_exceeded"
	// ReplyRejectionBodySize: a body was empty or over a size or byte limit.
	ReplyRejectionBodySize ReplyRejectionReason = "body_size"
	// ReplyRejectionAdvertisedSize: a body's size differed from the size
	// advertised for its transaction by more than the tolerated amount.
	ReplyRejectionAdvertisedSize ReplyRejectionReason = "advertised_size"
	// ReplyRejectionDecode: a body did not decode as a transaction.
	ReplyRejectionDecode ReplyRejectionReason = "decode"
	// ReplyRejectionEraMismatch: a body decoded as a different era than the
	// reply stated.
	ReplyRejectionEraMismatch ReplyRejectionReason = "era_mismatch"
	// ReplyRejectionUnrequested: a body's transaction ID was not requested,
	// which includes a body whose content does not hash to its requested ID.
	ReplyRejectionUnrequested ReplyRejectionReason = "unrequested"
	// ReplyRejectionDuplicate: two bodies carried the same transaction ID.
	ReplyRejectionDuplicate ReplyRejectionReason = "duplicate"
)

// ReplyRejectedError is returned by Server.RequestTxs when it refuses the
// peer's reply. The reply's bodies are discarded, so the error is the only
// record of why it was refused and how many bodies it carried. It wraps the
// underlying protocol-violation error, so errors.Is on the protocol
// sentinels still matches.
type ReplyRejectedError struct {
	// Reason is the first check the reply failed.
	Reason ReplyRejectionReason
	// Bodies is the number of bodies in the rejected reply.
	Bodies int
	err    error
}

func (e *ReplyRejectedError) Error() string { return e.err.Error() }

func (e *ReplyRejectedError) Unwrap() error { return e.err }

func rejectReply(
	reason ReplyRejectionReason,
	bodies int,
	err error,
) error {
	return &ReplyRejectedError{Reason: reason, Bodies: bodies, err: err}
}
