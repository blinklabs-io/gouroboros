# LeiosFetch Protocol

The LeiosFetch protocol retrieves Leios-specific data including blocks, block transactions, votes, and block ranges. It is part of the experimental Leios high-throughput protocol suite.

## Protocol Identifiers

| Property | Value |
|----------|-------|
| Protocol Name | `leios-fetch` |
| Protocol ID | `19` |
| Mode | Node-to-Node |

## State Machine

```
                      BlockRequest
              ┌───────────────────────────┐
              │                           ▼
         ┌────┴───┐                  ┌───────┐
         │  Idle  │                  │ Block │
         └────┬───┘                  └───┬───┘
              │                          │
              │ BlockTxsRequest          │ Block
              │                          │
              ▼                          ▼
         ┌──────────┐               ┌──────┐
         │ BlockTxs │               │ Idle │
         └────┬─────┘               └──────┘
              │
              │ BlockTxs
              ▼
         ┌──────┐
         │ Idle │
         └──────┘

              │ VotesRequest
              ▼
         ┌───────┐
         │ Votes │
         └───┬───┘
             │
             │ Votes
             ▼
         ┌──────┐
         │ Idle │
         └──────┘

              │ BlockRangeRequest
              ▼
         ┌────────────┐◄─────────────┐
         │ BlockRange │              │
         └─────┬──────┘              │
               │                     │
               │ NextBlockAndTxsInRange
               │                     │
               └─────────────────────┘
               │
               │ LastBlockAndTxsInRange
               ▼
         ┌──────┐         Done      ┌──────┐
         │ Idle │ ─────────────────►│ Done │
         └──────┘                   └──────┘
```

## States

| State | ID | Agency | Description |
|-------|-----|--------|-------------|
| **Idle** | 1 | Client | Waiting for request |
| **Block** | 2 | Server | Processing block request |
| **BlockTxs** | 3 | Server | Processing block transactions request |
| **Votes** | 4 | Server | Processing votes request |
| **BlockRange** | 5 | Server | Streaming blocks in range |
| **Done** | 6 | None | Terminal state |

### Pipelining

A client may pipeline `BlockRequest` and `BlockTxsRequest` behind a request the server has not answered yet, so the server can receive them while in `Block` or `BlockTxs`. The server queues each one until the protocol returns to `Idle`, then answers it, so replies follow request order. Queued requests are bounded by the receive queue, the state's pending-message byte limit, and the protocol's ingress limit; a client that keeps sending past them fails the connection. `VotesRequest` and `BlockRangeRequest` are not pipelined: the reference client does not send them, and one sent while a reply is outstanding is a protocol violation.

## Messages

| Message | Type ID | Direction | Description |
|---------|---------|-----------|-------------|
| `Done` | 0 | Client → Server | Terminate protocol |
| `BlockRequest` | 1 | Client → Server | Request single block |
| `Block` | 2 | Server → Client | Block response |
| `BlockTxsRequest` | 3 | Client → Server | Request block transactions |
| `BlockTxs` | 4 | Server → Client | Block transactions response |
| `VotesRequest` | 10 | Client → Server | Request votes |
| `Votes` | 11 | Server → Client | Votes response |
| `BlockRangeRequest` | 12 | Client → Server | Request range of blocks |
| `NextBlockAndTxsInRange` | 13 | Server → Client | Next block in range |
| `LastBlockAndTxsInRange` | 14 | Server → Client | Last block in range |

Tags 0–4 are the LeiosFetch messages of the node of Leios release candidate
2026w42, which numbers the messages of both Leios mini-protocols from zero. The
reference node speaks no other message. Tags 10–14 are extensions of this
library: they are numbered clear of the reference tags and a peer that does not
implement them rejects them as unknown, so do not send them to a reference
node.

`BlockTxs` is `[4, [* tx]]`, with `tx = #6.24(bytes .cbor block_transaction)`:
it carries only the transactions and does not echo the request. The server
sends one transaction for each bit set in the request's bitmaps, in bitmap
order, and the client rejects a reply whose count differs from its request.
`MsgBlockTxs.TxsRaw` holds the `block_transaction` CBOR of each transaction;
the tag 24 wrapping is added on encode and removed on decode, which accepts a
definite or indefinite list and rejects a plain byte string, another tag, or
bytes that are not exactly one CBOR item. The bitmap of a request is a
non-empty map of ascending chunk indices below 268 to non-zero chunks, in
definite or indefinite form; requests are encoded in indefinite form. Each
chunk is an 8-byte byte string naming 64 transactions, the most significant bit
the chunk's first transaction, and the Go value holds those 8 bytes as a
big-endian `uint64`. The unsigned integer form of older peers is rejected, as
the reference node rejects it. An endorser block references at most 17,142
transactions. The client refuses an empty bitmap, a key at or above 268, or a
zero chunk with `ErrInvalidBlockTxsBitmaps` before sending, because the
reference node fails the connection on each.

A `Votes` reply carries one vote per requested ID and at most 1,000 votes. The
client refuses a `VotesRequest` for more than 1,000 IDs with
`ErrVoteRequestTooLarge` before sending, and fails the connection on a reply
holding more votes than it requested.

CIP-0164 says a server should disconnect when requested data is unavailable.

## State Transitions

### From Idle (Client Agency)
| Message | New State |
|---------|-----------|
| `BlockRequest` | Block |
| `BlockTxsRequest` | BlockTxs |
| `VotesRequest` | Votes |
| `BlockRangeRequest` | BlockRange |
| `Done` | Done |

### From Block (Server Agency)
| Message | New State |
|---------|-----------|
| `Block` | Idle |

### From BlockTxs (Server Agency)
| Message | New State |
|---------|-----------|
| `BlockTxs` | Idle |

### From Votes (Server Agency)
| Message | New State |
|---------|-----------|
| `Votes` | Idle |

### From BlockRange (Server Agency)
| Message | New State |
|---------|-----------|
| `NextBlockAndTxsInRange` | BlockRange |
| `LastBlockAndTxsInRange` | Idle |

`VotesRequest` identifies each requested vote by `(SlotNo, VoterId)`, where
`VoterId` is the voter's index in the epoch's stake-based committee.
`Votes` keeps the wire payload as raw CBOR and provides typed helpers for
validated `common.LeiosVote` values, the CIP-0164 `[announcing_rb_hash,
voter_id, vote_signature]` shape.

## Reply correlation

The client retains the active request and rejects a reply that does not
describe it, failing the connection with `ErrUnexpectedResponse`. Replies echo
no selector, so each is bound through its content:

- `Block`: the endorser block must decode and hash to the requested point's
  hash. As in the reference node, the hash is taken over the bytes received,
  so the same references in a different CBOR encoding hash differently.
- `BlockTxs`: the reply must carry one transaction per bit in the requested
  bitmaps. This is checked once, when the reply is decoded.
- `Votes`: every vote must decode as a `LeiosVote` (so a malformed signature
  fails the connection) and name a requested `VoterId`, no more often than
  that voter was requested. A vote names its announcing block rather than its
  slot, so matching it to the requested slot is the caller's. There can be no
  more votes than requested; a server may return fewer.
- `BlockRange`: every block must be a well-formed endorser block, and each
  transaction must match the reference at the same position: the Blake2b-256
  hash of its CBOR and its encoded size. Messages 13 and 14 carry unwrapped
  `block_transaction` items, not the `#6.24` wrapping that `BlockTxs` uses, and
  the hash and size are taken over those items as sent. No block may repeat
  within the stream.
  The request endpoints are ranking-block points and a reply carries only the
  endorser block they certify, so the endpoints, the number of replies and
  their order are not compared to the request.

`BlockTxs` transactions are only counted, not matched to their endorser block's
references, because the reply does not name the block. A late reply to an
abandoned request is drained without validation.

## Timeouts

| Timeout | Default | Description |
|---------|---------|-------------|
| Default Timeout | 5 seconds | Votes and BlockRange state timeout |

`BlockRangeRequest` retains at most 1,000 response messages and 64 MiB of
encoded response data per request by default. The terminal response counts
toward both limits. Configure them with `WithMaxBlockRangeResponses` and
`WithMaxBlockRangeResponseBytes`. Exceeding either limit fails the request and
the connection; split large ranges into smaller requests.

## Configuration Options

```go
leiosfetch.NewConfig(
    leiosfetch.WithBlockRequestFunc(blockRequestCallback),
    leiosfetch.WithBlockTxsRequestFunc(blockTxsRequestCallback),
    leiosfetch.WithVotesRequestFunc(votesRequestCallback),
    leiosfetch.WithBlockRangeRequestFunc(blockRangeRequestCallback),
    leiosfetch.WithTimeout(5 * time.Second),
    leiosfetch.WithMaxBlockRangeResponses(1000),
    leiosfetch.WithMaxBlockRangeResponseBytes(64 * 1024 * 1024),
)
```

## Usage Example

```go
// Request a single block
block, err := client.BlockRequest(slot, blockId)

// Request block transactions
txs, err := client.BlockTxsRequest(slot, blockId, txFilter)

// Request votes
votes, err := client.VotesRequest(voteIds)

// Request a range of blocks (blocks until all received)
blocks, err := client.BlockRangeRequest(startPoint, endPoint)
for _, block := range blocks {
    // Process each block
}
```

## Unavailable requested data

A server that cannot serve a requested block or its transactions returns a
protocol error and ends the connection. LeiosFetch defines no not-found reply.

- A `BlockRequestFunc` / `BlockTxsRequestFunc` callback signals not-found by
  returning `ErrBlockNotFound` / `ErrBlockTxsNotFound` (directly or wrapped
  with `fmt.Errorf("...: %w", ...)`). The server propagates the error as a
  protocol error.

## Optional server responders

Leios fetch is optional, but an unconfigured responder must never retain server
agency. A server that accepts a request and never answers wedges the
requester's client for the life of the connection: `protocol.sendLoop` waits
for agency that only the missing response returns, so the requester can neither
issue another Leios fetch request nor detect the condition.

- An unconfigured `VotesRequestFunc` returns `Votes` with an empty CBOR array.
- An unconfigured `BlockRequestFunc` or `BlockTxsRequestFunc` returns a
  protocol error; there is no valid absence message to send.
- An unconfigured `BlockRangeRequestFunc` returns a protocol error, because
  `LastBlockAndTxsInRange` carries a mandatory block and there is no absence
  reply to send. A connection-level error is diagnosable and lets the
  requester's peer governance replace the peer; a silent hang is neither.

Errors from configured callbacks and transport failures are still propagated.

## Abandoned requests

`BlockRequest`, `BlockTxsRequest`, `VotesRequest`, and `BlockRangeRequest` are
bounded by the caller's context. These requests share one connection-wide slot
because their responses carry no request identifier. A request whose context
expires is abandoned: its delivery channel is cleared so a late response is
dropped rather than mis-delivered, and the slot stays busy so the next request
cannot be correlated with the outstanding response. For `BlockRangeRequest`,
this applies to the whole streaming exchange; the terminal response drains the
abandoned slot.

A later request waits a bounded grace period for that response to drain. If it
arrives, the connection continues normally. If it does not, the exchange is
desynchronised beyond recovery and the client fails the connection with
`ErrRequestSlotAbandoned` so peer governance can drop and replace the peer.
This is deliberately narrower than a protocol-level state timeout, which would
also fire for a healthy relay that merely responded slowly. `StateBlock` and
`StateBlockTxs` still carry no `StateMap` timeout; `StateVotes` and
`StateBlockRange` retain their protocol-level timeout for exchanges that never
return agency.

## Notes

- Part of the experimental Leios protocol suite
- Supports both single-item and streaming requests
- BlockRange allows efficient bulk retrieval
- Used in conjunction with LeiosNotify for announcements
