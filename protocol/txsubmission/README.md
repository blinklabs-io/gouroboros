# TxSubmission Protocol

The TxSubmission protocol propagates transactions between nodes. It uses a pull-based model where the server requests transaction IDs and bodies from the client.

## Protocol Identifiers

| Property | Value |
|----------|-------|
| Protocol Name | `tx-submission` |
| Protocol ID | `4` |
| Mode | Node-to-Node |

## State Machine

```text
┌──────┐    Init      ┌──────┐
│ Init │ ────────────►│ Idle │◄───────────────────┐
└──────┘              └──┬───┘                    │
                         │                        │
         RequestTxIds    │                        │ ReplyTxIds
         (blocking)      │                        │ ReplyTxs
                         ▼                        │
                  ┌─────────────────┐             │
                  │ TxIdsBlocking   │─────────────┤
                  └────────┬────────┘             │
                           │                      │
                           │ Done                 │
                           ▼                      │
                       ┌──────┐                   │
                       │ Done │                   │
                       └──────┘                   │
                                                  │
         RequestTxIds    │                        │
         (non-blocking)  │                        │
                         ▼                        │
                  ┌─────────────────┐             │
                  │ TxIdsNonblocking│─────────────┤
                  └─────────────────┘             │
                                                  │
         RequestTxs      │                        │
                         ▼                        │
                  ┌──────────┐                    │
                  │   Txs    │────────────────────┘
                  └──────────┘
```

## States

| State | ID | Agency | Description |
|-------|-----|--------|-------------|
| **Init** | 1 | Client | Initial state before protocol activation |
| **Idle** | 2 | Server | Waiting for server to request transactions |
| **TxIdsBlocking** | 3 | Client | Client must provide tx IDs (blocking) |
| **TxIdsNonblocking** | 4 | Client | Client may provide tx IDs (non-blocking) |
| **Txs** | 5 | Client | Client must provide transaction bodies |
| **Done** | 6 | None | Terminal state |

### Pipelining

A server may pipeline `RequestTxIds` (non-blocking) and `RequestTxs` behind a request the client has not answered yet, so the client can receive them while in `TxIdsNonblocking` or `Txs`. The client queues each one until the protocol returns to `Idle`, then processes it. A blocking `RequestTxIds` is never pipelined.

`Server.RequestTxIds` acknowledges every identifier the server holds. `Server.RequestTxIdsWithAck` acknowledges a chosen number of the oldest outstanding identifiers instead, for a server that finished with only an oldest-first prefix of what it holds; that prefix can span several replies after an earlier partial acknowledgement, and acknowledging an identifier whose body was not fetched makes it unavailable to `RequestTxs`. A blocking request must still acknowledge everything held.

## Messages

| Message | Type ID | Direction | Description |
|---------|---------|-----------|-------------|
| `Init` | 6 | Client → Server | Initialize protocol |
| `RequestTxIds` | 0 | Server → Client | Request transaction IDs |
| `ReplyTxIds` | 1 | Client → Server | Provide transaction IDs and sizes |
| `RequestTxs` | 2 | Server → Client | Request full transactions |
| `ReplyTxs` | 3 | Client → Server | Provide transaction bodies |
| `Done` | 4 | Client → Server | Terminate protocol |

## State Transitions

### From Init (Client Agency)
| Message | New State |
|---------|-----------|
| `Init` | Idle |

### From Idle (Server Agency)
| Message | New State | Condition |
|---------|-----------|-----------|
| `RequestTxIds` | TxIdsBlocking | Blocking = true |
| `RequestTxIds` | TxIdsNonblocking | Blocking = false |
| `RequestTxs` | Txs | |

### From TxIdsBlocking (Client Agency)
| Message | New State |
|---------|-----------|
| `ReplyTxIds` | Idle |
| `Done` | Done |

### From TxIdsNonblocking (Client Agency)
| Message | New State |
|---------|-----------|
| `ReplyTxIds` | Idle |

### From Txs (Client Agency)
| Message | New State |
|---------|-----------|
| `ReplyTxs` | Idle |

## Timeouts (per spec Table 3.11)

| State | Timeout | Description |
|-------|---------|-------------|
| Init | none | No timeout per spec |
| Idle | none | No timeout per spec |
| TxIdsBlocking | none | No timeout per spec (blocking waits indefinitely) |
| TxIdsNonblocking | 10 seconds | Client must reply with tx IDs |
| Txs | 10 seconds | Client must reply with transactions |

## Limits

| Limit | Value | Description |
|-------|-------|-------------|
| `MaxUnackedTxIds` | 10 | Outstanding transaction IDs; bounds every request |
| `MaxPendingMessageBytes` | 721424 | Pending message bytes in every state |
| `MaxRequestCount` | 65535 | Range of the `MsgRequestTxIds` request field (uint16) |
| `MaxAckCount` | 65535 | Range of the `MsgRequestTxIds` ack field (uint16) |
| `DefaultRequestLimit` | 1000 | Exported guidance constant; exceeds `MaxUnackedTxIds`, so a request of this size is refused before version 16 and clamped from it |
| `DefaultAckLimit` | 1000 | Exported guidance constant; not applied automatically |

Before node-to-node version 16, a request for transaction IDs is refused with
`ErrProtocolViolationRequestExceeded` when `unacknowledged - ack + req` exceeds
`MaxUnackedTxIds`, matching `ProtocolErrorRequestedTooManyTxids` in the
reference implementation. From version 16 the client clamps such a request
instead, as the reference does: `RequestTxIdsFunc` receives the clamped count,
`MaxUnackedTxIds - (unacknowledged - ack)`, which is zero for a non-blocking
request on a full window (answered with an empty reply). A blocking request
for no IDs or one that leaves IDs unacknowledged is refused in every version
with `ErrProtocolViolationInvalidMessage`, so a blocking request is never
clamped to zero. A request for more transaction bodies than `MaxUnackedTxIds`
is refused with `ErrProtocolViolationRequestExceeded`, and an acknowledgement
larger than what is outstanding is refused the same way
(`ProtocolErrorAckedTooManyTxids`).

## Request Parameters

The `RequestTxIds` message includes:
- **Blocking**: Whether to block waiting for transactions
- **Ack**: Number of previously received transactions to acknowledge
- **Req**: Number of new transaction IDs requested

## Configuration Options

```go
txsubmission.NewConfig(
    txsubmission.WithRequestTxIdsFunc(requestTxIdsCallback),
    txsubmission.WithRequestTxsFunc(requestTxsCallback),
    txsubmission.WithOnInit(onInit), // optional, server side
    txsubmission.WithOnDone(onDone), // optional, server side
)
```

`OnInit` and `OnDone` receive the connection ID when the client sends `Init`
or `Done`. A server accepts `Init` without either of them. `WithInitFunc` and
`WithDoneFunc` are deprecated; they still run after the matching notification,
and an error they return still fails the protocol.

## Usage Example

```go
// Server requests transaction IDs (blocking mode, request 10 IDs)
txIds, err := server.RequestTxIds(true, 10)

// Client provides IDs and sizes via RequestTxIdsFunc callback
cfg := txsubmission.NewConfig(
    txsubmission.WithRequestTxIdsFunc(func(ctx CallbackContext, blocking bool, ack, req uint16) ([]TxIdAndSize, error) {
        return []TxIdAndSize{
            {TxId: txId1, Size: 256},
            {TxId: txId2, Size: 512},
        }, nil
    }),
)

// Server requests full transactions
txs, err := server.RequestTxs([]TxId{txId1, txId2})

// Client provides transaction bodies via RequestTxsFunc callback
```

When `RequestTxs` refuses a reply for one of the named `ReplyRejection*`
reasons it discards the bodies and returns a `*ReplyRejectedError`. `Reason`
names the first check the reply failed and `Bodies` is how many bodies it
carried. A reply whose body collection exceeds the protocol limit fails
earlier, while the message is decoded: the protocol shuts down and
`RequestTxs` returns `ErrProtocolShuttingDown`, not a `*ReplyRejectedError`.
Any other refusal, such as a decoder returning a different era than the body
stated, is an untyped `ErrProtocolViolationInvalidMessage`. A typed error
still matches `ErrProtocolViolationInvalidMessage` or
`ErrProtocolViolationRequestExceeded` with `errors.Is`.

```go
var rejected *txsubmission.ReplyRejectedError
if errors.As(err, &rejected) {
    log.Printf("reply refused: %s (%d bodies)", rejected.Reason, rejected.Bodies)
}
```

## Transaction ID Format

```go
type TxId struct {
    EraId uint16   // Era identifier
    TxId  [32]byte // Transaction hash
}

type TxIdAndSize struct {
    TxId TxId
    Size uint32 // Transaction size in bytes
}
```

## Notes

- Uses pull-based model (server requests, client provides)
- Blocking mode waits for new transactions
- Non-blocking mode returns immediately with available transactions
- Transaction sizes are provided to help with mempool management
- The Done message can only be sent from TxIdsBlocking state

## Transaction Size Limit

The server refuses a `ReplyTxIds` entry that advertises a size above `MaxTxWireSizeBytes` (65572: `MaxTxSizeBytes`, 65540, the reference implementation's `max_TX_SIZE`, plus `TxSizeDiscrepancyBytes`, 32), and a `ReplyTxs` body longer than its configured limit, as an invalid-message protocol violation. The body check runs on the raw length before the body is decoded. The limit is `Config.MaxTxSize` (`WithMaxTxSize`). Zero or a negative value selects `MaxTxWireSizeBytes`, and a larger value is clamped to it. A consumer deriving `MaxTxSize` from the ledger's maximum transaction size should add `TxSizeDiscrepancyBytes` to it, because a body is longer than the size the ledger limits and a smaller value can reject maximum-size bodies. Advertised sizes are not checked against the configured limit, because a peer advertises the wrapped wire size of each item, a few bytes more than the body. The client validates its own `RequestTxsFunc` output against `MaxTxWireSizeBytes` only. A reply is bounded to `MaxDecodedTxBytes` (655720: `MaxUnackedTxIds`, 10, times `MaxTxWireSizeBytes`) decoded bytes.
