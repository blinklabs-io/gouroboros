# BlockFetch Protocol

The BlockFetch protocol retrieves blocks by hash from a peer node. It is used in node-to-node communication to fetch full block bodies after discovering headers via ChainSync.

## Protocol Identifiers

| Property | Value |
|----------|-------|
| Protocol Name | `block-fetch` |
| Protocol ID | `3` |
| Mode | Node-to-Node |

## State Machine

```text
┌──────┐  RequestRange   ┌──────┐
│ Idle │ ───────────────►│ Busy │
└──┬───┘                 └──┬───┘
   │                        │
   │ ClientDone             │ StartBatch
   │                        │ NoBlocks
   │                        │
   ▼                        ▼
┌──────┐              ┌───────────┐
│ Done │◄─────────────│ Streaming │◄───┐
└──────┘              └─────┬─────┘    │
                            │          │
                            │ Block    │
                            └──────────┘
                            │
                            │ BatchDone
                            ▼
                       ┌──────┐
                       │ Idle │
                       └──────┘
```

## States

| State | ID | Agency | Description |
|-------|-----|--------|-------------|
| **Idle** | 1 | Client | Waiting for block range request |
| **Busy** | 2 | Server | Processing range request |
| **Streaming** | 3 | Server | Streaming blocks to client |
| **Done** | 4 | None | Terminal state |

## Messages

| Message | Type ID | Direction | Description |
|---------|---------|-----------|-------------|
| `RequestRange` | 0 | Client → Server | Request blocks in range |
| `ClientDone` | 1 | Client → Server | Terminate protocol |
| `StartBatch` | 2 | Server → Client | Begin streaming blocks |
| `NoBlocks` | 3 | Server → Client | No blocks available for range |
| `Block` | 4 | Server → Client | Single block in batch |
| `BatchDone` | 5 | Server → Client | End of block batch |

## State Transitions

### From Idle (Client Agency)
| Message | New State |
|---------|-----------|
| `RequestRange` | Busy |
| `ClientDone` | Done |

### From Busy (Server Agency)
| Message | New State |
|---------|-----------|
| `StartBatch` | Streaming |
| `NoBlocks` | Idle |

### From Streaming (Server Agency)
| Message | New State |
|---------|-----------|
| `Block` | Streaming |
| `BatchDone` | Idle |

## Timeouts

| State | Timeout | Description |
|-------|---------|-------------|
| Busy | 60 seconds | Server must start batch or respond no blocks |
| Streaming | 60 seconds | Server must send next block in batch |

These are the reference implementation's `longWait` limits, and the
`NewConfig` defaults for `BatchStartTimeout` (Busy) and `BlockTimeout`
(Streaming).

## Limits

| Limit | Value | Description |
|-------|-------|-------------|
| Max Recv Queue Size | 512 | Maximum receive queue messages |
| Default Recv Queue Size | 384 | Default queue size |
| Streaming Max Pending Bytes | 2.5 MB | Max pending bytes in Streaming state |
| Busy Max Pending Bytes | 2.5 MB | Matches Streaming; a block can arrive before the state machine leaves Busy |
| Idle Max Pending Bytes | 64 KB | Only control messages are sent in Idle |
| Idle Max Pending Bytes (pipelining client) | 2.5 MB | A block for the next request can arrive while the state machine is momentarily back in Idle |
| Default Max In-Flight Bytes | 9.0 MB | Expected size of outstanding pipelined requests: 100 x 88 KiB = 9,011,200 bytes, as in `cardano-node`'s `blockFetchProtocolLimits` |
| Default Request Expected Bytes | 88 KiB | Size assumed for a request whose caller gave no estimate (one maximum-size block body) |

## Configuration Options

```go
blockfetch.NewConfig(
    blockfetch.WithBlockFunc(blockCallback),
    blockfetch.WithBlockRawFunc(blockRawCallback),
    // Refuse a block from its raw CBOR before the client decodes it
    blockfetch.WithBlockPreDecodeFunc(blockPreDecodeCallback),
    blockfetch.WithBatchDoneFunc(batchDoneCallback),
    blockfetch.WithRequestRangeFunc(requestRangeCallback),
    blockfetch.WithBatchStartTimeout(60 * time.Second),
    blockfetch.WithBlockTimeout(60 * time.Second),
    blockfetch.WithRecvQueueSize(384),
    // Client request pipelining
    blockfetch.WithRequestPipelining(true),
    blockfetch.WithRangeDoneFunc(rangeDoneCallback),
    blockfetch.WithMaxInFlightBytes(blockfetch.DefaultMaxInFlightBytes),
)
```

## Usage Example

```go
// Request a range of blocks. One request is outstanding at a time; a second
// call blocks until the first batch completes.
startPoint := Point{Slot: 1000, Hash: startHash}
endPoint := Point{Slot: 2000, Hash: endHash}

if err := client.GetBlockRange(startPoint, endPoint); err != nil {
    return err
}

// Blocks arrive via BlockFunc/BlockRawFunc callback
// BatchDoneFunc called when range complete
```

`GetBlockContext` and `GetBlockRangeContext` are bounded by a context. When it
ends they return its error, but a request already sent is not withdrawn: the
client receives the server's reply before it admits the next one. For
`GetBlockRangeContext` the context covers the call up to the start of the batch,
and the range's blocks still reach the callbacks.

## Request Pipelining

`MsgRequestRange` is the pipelined client message of this mini-protocol, while
`MsgBlock` is the server response that streams blocks back. `cardano-node` runs
up to 100 outstanding requests per peer. A client that waits for a batch to
finish before sending the next request idles the peer for a round trip at every
batch boundary.

A client configured with `RequestPipelining` keeps a FIFO queue of outstanding
`MsgRequestRange`. Responses are ordered, so queue position identifies the
request a `StartBatch`, `Block`, `NoBlocks`, or `BatchDone` belongs to; no wire
change is involved. `CallbackContext.RequestId` carries that identity to the
block callbacks, and `RangeDoneFunc` is called exactly once with the terminal
outcome for each request `RequestRange` returned an id for, and never for a
call that returned an error.

```go
id, err := client.RequestRange(ctx, blockfetch.RangeRequest{
    Start:         startPoint,
    End:           endPoint,
    ExpectedBytes: expectedRangeBytes, // from the chain-sync header sizes
    Token:         token,              // optional, caller-chosen
})
```

A fast peer's blocks or completion can reach the callbacks before
`RequestRange` returns the id. `RangeRequest.Token` lets the caller match them
anyway: the client reports it in `CallbackContext.RequestToken` for every block
of the range and for the `RangeDoneFunc` call that completes it. The token is
opaque to the client, is not sent on the wire and is not checked for
uniqueness; zero means no token, and callbacks then report zero.

`RequestRange` returns after enqueue, before mux scheduling or the connection
write. It can wait for byte admission, the range send token, or send-queue
capacity. The byte bound is in bytes
rather than requests because consumer range sizes vary by orders of magnitude;
a caller that supplies no estimate is charged one maximum-size block body per
request, which reproduces `cardano-node`'s limit of 100 outstanding requests.

`RequestPipelining` is protocol request pipelining. It is unrelated to the
`Pipeline` option, which is a processing pipeline for blocks that have already
been received.

## Connection-write measurements

Pass `WithWriteRecorder(recorder)` in the BlockFetch configuration to observe
client range writes without changing request/response behavior. Construct the
recorder with `muxer.NewWriteRecorder(capacity)` before starting connections.
The recorder can be shared across connections; connection addresses, a unique
client session, the assigned request ID, protocol ID, and complete range points
identify each record. Failed enqueue attempts can have an assigned ID even
though the API returns an error. Client restarts retain their session and
monotonic request IDs; a new client gets a new session even if addresses are
reused.

A record begins before byte admission. `EnqueueStartedAt` marks offering the
message to the protocol queue, including any wait for queue space. `DequeuedAt`
marks its first dequeue; waiting for agency can follow it. `WriteStartedAt` is
captured immediately before the first `net.Conn.Write` call covering the
message, after mux arbitration and deadline setup. Coalesced messages share a
write-call timestamp; `FirstPayloadOffset` locates the first message byte after
the eight-byte mux header. `WriteCompletedAt` is captured immediately after the
successful write of the final SDU containing the message. Neither timestamp
measures physical NIC departure or the peer's receive time.

Partial writes, write/deadline failures, canceled admission, failed enqueue,
and shutdown before delivery leave completion unset and record a failure.
Cancellation after enqueue retains the existing enqueue API contract: it does
not retract a message from the muxer. A later peer refusal or response timeout
does not turn an already completed transport write into a write failure.
Request retirement also leaves an in-flight SDU's outcome to the muxer: an
accepted final SDU remains a completed write; a remaining, undispatched fragment
is abandoned. Enqueue cancellation and transport failures still cannot produce
a successful completion.

Recording uses preallocated slots, copied point hashes, and connection labels
limited to 1024 bytes. It never calls user code or performs disk/network export
on the write path. Full capacity rejects new records without overwriting old
ones; a contended record update is discarded rather than blocking transport.
`Rejected()` and `Lost()` expose those failures without changing protocol
verdicts. Invalid observation metadata is rejected independently of protocol
validation. With recording disabled, no trace or fragment metadata is allocated.

After protocol and mux writers are quiescent, copy `Snapshot()` and require
**zero rejected and lost updates** before deriving measurements. Records with
`Lost` set or an unresolved write are incomplete. A live snapshot is diagnostic
and can itself cause visible recording loss. Snapshot does not reset capacity;
use a fresh recorder for each bounded measurement window. Serialize/export the
copied records outside protocol and mux goroutines.

## Body receipt and decoding measurements

Construct `NewReceiveRecorder(capacity)` and pass
`WithReceiveRecorder(recorder)` to record receipt, queue waiting, wrapper and
typed decoding, range correlation, and body callback boundaries. This observes
library rejections that occur before a raw callback can run. It changes no
validation, correlation, delivery, or shutdown verdict. Recording retains
fixed-size metadata rather than body bytes, and never exports on a protocol
goroutine.

`ReceivedAt` follows decoding the outer protocol message and precedes waiting
in the receive queue. It is not a packet or NIC timestamp. For an uncompressed
body or a compressed frame, `HandlingStartedAt` distinguishes queue waiting
from subsequent processing. An expanded body shares its frame's receipt
time, so its interval to `HandlingStartedAt` also includes decompression and
any earlier body handlers; use the frame record for queue time.
`WrapperStartedAt` and
`WrapperCompletedAt` cover the wrapped-block envelope; `DecodeStartedAt` and
`DecodeCompletedAt` cover the typed block decoder. `CorrelatedAt` follows the
existing range checks. `CallbackStartedAt` and `CallbackCompletedAt` bracket
the actual body callback, and `CompletedAt` closes the handler observation.
Zero timestamps identify stages not reached. `ReceiveFailure` distinguishes
native rejection, failed delivery and interrupted handling.

Records carry complete requested and observed points, parent hashes, a
client-lifetime `Session`, the native `RequestID`, and a recorder-local `ID`.
`RangeIndex` counts bodies already charged to the range when the handler
enters; it is not a slot difference. `WriteObservationSession()` identifies the
same session on request-write and body-receive records. Body callbacks expose
`ReceiveObservationID` and `ReceivedAt` in their callback context, so a caller
can join its own decoder or ledger observations to these native boundaries.
The callback fields are zero when recording is disabled or rejected. Reused
addresses and repeated requests for the same range remain distinct.

`EncodedHash` is SHA-256 of the complete encoded message, not a Cardano block
hash. It identifies the encoding even if the body cannot be decoded.
Compressed frames have their own record. Expanded bodies retain the frame's
`ReceivedAt`, identify their parent through `FrameID`, and carry a zero-based
`FrameIndex`. `FrameBlocks` counts bodies handed to the block handler;
`FrameComplete` means the whole sequence was handled. An expanded body's
`EncodedBytes` and `EncodedHash` describe its reconstructed uncompressed
Block message; the frame record describes the actual compressed message.
On a frame, decode timestamps and `DecodeSucceeded` describe decompression.
An invalid expanded sequence remains a failure even when decompression succeeds.

`DecodeSucceeded` describes this client's typed decoder. A raw-layout fallback
can have `RawFallback=true`, `DecodeSucceeded=false` and no terminal failure:
the raw consumer decides whether it understands that layout. A configured
processing pipeline instead sets `Pipeline=true` and leaves typed-decode
timestamps unset, because decoding happens in that pipeline. Library decoder
completion must not be mistaken for consumer validation or ledger application.

Capacity is fixed at construction, from 1 through 1,000,000 records, including
compressed frames and bodies. Full or zero-value recorders reject observations
without affecting delivery. Connection labels are limited to 1024 bytes.
`Rejected()` and `Lost()` report recording failure; a contended update marks
its record lost instead of waiting on a live snapshot. Snapshot copies do not
alias the recorder and do not reset capacity. With recording disabled, the
ordinary message codec and message allocations remain unchanged.

Copy `Snapshot()` after protocol writers stop and require zero rejected/lost
counts and no `Lost` records. A record with both `HandlingStartedAt` and
`CompletedAt` unset was admitted but abandoned before handling; retain that
fact instead of inventing a decode or delivery time. A started handler without
completion is incomplete. Native failures remain observations of failures;
they do not become successful benchmark outcomes. Serialize records outside
protocol goroutines and reconcile the consuming application's final counts.

## Block Format

Blocks are wrapped in CBOR with a type identifier:

```go
type WrappedBlock struct {
    Type     uint   // Block type identifier (era)
    RawBlock []byte // Raw CBOR block data
}
```

## Notes

- Used in conjunction with ChainSync (headers) + BlockFetch (bodies)
- Blocks are streamed in order from start to end point, and batches are
  answered in request order
- Large receive queue supports high-throughput block streaming
- The Streaming state has a higher pending byte limit for efficiency
