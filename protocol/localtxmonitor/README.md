# LocalTxMonitor Protocol

The LocalTxMonitor protocol monitors the local node's mempool. It allows clients to inspect pending transactions and mempool statistics.

## Protocol Identifiers

| Property | Value |
|----------|-------|
| Protocol Name | `local-tx-monitor` |
| Protocol ID | `9` |
| Mode | Node-to-Client |

## State Machine

```
┌──────┐      Acquire      ┌───────────┐
│ Idle │ ─────────────────►│ Acquiring │
└──┬───┘                   └─────┬─────┘
   │                             │
   │ Done                        │ Acquired
   │                             │
   ▼                             ▼
┌──────┐                   ┌──────────┐◄───────────┐
│ Done │◄──────────────────│ Acquired │            │
└──────┘     Release       └────┬─────┘            │
                                │                  │
                   ┌────────────┼────────────┐     │
                   │            │            │     │
         HasTx     │   NextTx   │  GetSizes, │     │
                   │            │ GetMeasures│     │
                   │            │            │     │
                   ▼            ▼            ▼     │
              ┌────────────────────────────────┐   │
              │             Busy               │   │
              └────────────────┬───────────────┘   │
                               │                   │
                    ReplyHasTx │ ReplyNextTx       │
                    ReplyGetSizes, ReplyGetMeasures│
                               │                   │
                               └───────────────────┘
```

## States

| State | ID | Agency | Description |
|-------|-----|--------|-------------|
| **Idle** | 1 | Client | No mempool snapshot acquired |
| **Acquiring** | 2 | Server | Acquiring mempool snapshot |
| **Acquired** | 3 | Client | Snapshot acquired, ready for queries |
| **Busy** | 4 | Server | Processing query |
| **Done** | 5 | None | Terminal state |

## Messages

| Message | Type ID | Direction | Description |
|---------|---------|-----------|-------------|
| `Done` | 0 | Client → Server | Terminate protocol |
| `Acquire` | 1 | Client → Server | Acquire mempool snapshot |
| `Acquired` | 2 | Server → Client | Snapshot acquired with slot number |
| `Release` | 3 | Client → Server | Release snapshot |
| `NextTx` | 5 | Client → Server | Get next transaction |
| `ReplyNextTx` | 6 | Server → Client | Next transaction or empty |
| `HasTx` | 7 | Client → Server | Check if tx is in mempool |
| `ReplyHasTx` | 8 | Server → Client | HasTx result (bool) |
| `GetSizes` | 9 | Client → Server | Get mempool sizes |
| `ReplyGetSizes` | 10 | Server → Client | Mempool size information |
| `GetMeasures` | 11 | Client → Server | Get mempool measures (node-to-client v20+) |
| `ReplyGetMeasures` | 12 | Server → Client | Transaction count and measures (v20+) |

## State Transitions

### From Idle (Client Agency)
| Message | New State |
|---------|-----------|
| `Acquire` | Acquiring |
| `Done` | Done |

### From Acquiring (Server Agency)
| Message | New State |
|---------|-----------|
| `Acquired` | Acquired |

### From Acquired (Client Agency)
| Message | New State |
|---------|-----------|
| `Acquire` | Acquiring |
| `Release` | Idle |
| `HasTx` | Busy |
| `NextTx` | Busy |
| `GetSizes` | Busy |
| `GetMeasures` | Busy |

### From Busy (Server Agency)
| Message | New State | Accepted after |
|---------|-----------|----------------|
| `ReplyHasTx` | Acquired | `HasTx` |
| `ReplyNextTx` | Acquired | `NextTx` |
| `ReplyGetSizes` | Acquired | `GetSizes` |
| `ReplyGetMeasures` | Acquired | `GetMeasures` |

Busy accepts only the reply to the query that entered it. Any other reply is a
protocol error and is refused before the transition to Acquired.

## Timeouts

| Timeout | Default | Description |
|---------|---------|-------------|
| Acquire Timeout | none | Time to acquire a mempool snapshot from Idle; a re-acquire from Acquired (`MsgAwaitAcquire`) waits for a mempool change and is not timed |
| Query Timeout | none | Time to execute query |

The specification sets no timeouts for node-to-client protocols, and the
reference defines no time limits for this one. A node answers a re-acquire
only once its mempool changes, so a default limit would tear down a working
connection. `WithAcquireTimeout` and `WithQueryTimeout` set a client-side
limit.

## Configuration Options

```go
localtxmonitor.NewConfig(
    localtxmonitor.WithGetMempoolFunc(getMempoolCallback),
    localtxmonitor.WithGetMempoolCapacityFunc(getMempoolCapacityCallback),
    localtxmonitor.WithAwaitMempoolFunc(awaitMempoolCallback),
    localtxmonitor.WithAcquireTimeout(5 * time.Second),
    localtxmonitor.WithQueryTimeout(30 * time.Second),
)
```

## Usage Example

```go
// Acquire mempool snapshot
err := client.Acquire()

// Check if a transaction from a specific era is in the mempool
hasTx, err := client.HasTxForEra(eraId, txId)

// Iterate through mempool transactions
for {
    tx, err := client.NextTx()
    if tx == nil {
        break // No more transactions
    }
    // Process transaction
}

// Get mempool statistics
capacity, size, numTxs, err := client.GetSizes()

// Get mempool measures (node-to-client version 20 or later)
measures, err := client.GetMeasures()

// Release snapshot
client.Release()
```

## Mempool Size Information

The `GetSizes` query returns:
- **Capacity**: Maximum mempool capacity in bytes
- **Size**: Current mempool size in bytes. As in the reference Shelley
  mempool, each transaction of a Shelley-based era counts as its ledger size,
  which for Alonzo and later leaves out the IsValid flag, plus a 4-byte
  per-transaction overhead. A Byron transaction counts as its raw length.
  The transaction bytes measure of `GetMeasures` counts the same way.
- **NumTxs**: Number of transactions in mempool

`GetMeasures` exists from node-to-client version 20. On an older version the
client returns `ErrGetMeasuresUnsupported` without sending it, and the server
refuses it, as the reference encoder does. It returns the number of
transactions and, by measure name, their size against the mempool's capacity.
As in the reference server, both cover the transactions `NextTx` has not yet
returned.

| Measure | Size | Capacity |
|---------|------|----------|
| `transaction_bytes` | ledger size of `TxAndEraId.Tx` plus 4 for Shelley-based eras; raw length for Byron, as for `GetSizes` | capacity returned by `GetMempoolFunc` |
| `ex_units_memory` | `TxAndEraId.ExUnitsMemory` | `MempoolCapacity.ExUnitsMemory` |
| `ex_units_steps` | `TxAndEraId.ExUnitsSteps` | `MempoolCapacity.ExUnitsSteps` |
| `reference_scripts_bytes` | `TxAndEraId.ReferenceScriptsBytes` | `MempoolCapacity.ReferenceScriptsBytes` |

The server always reports all four measures, as the reference node does. The
application sets the per-transaction fields in the transactions
`GetMempoolFunc` returns, and returns the capacities from
`GetMempoolCapacityFunc`, which the server calls once per snapshot, right
after `GetMempoolFunc`. An unsupplied per-transaction field adds 0 to its
measure's size, and an unsupplied `MempoolCapacity` field reports a capacity
of 0, which is what the reference node reports for a measure an era does not
limit. The reference
node sets each capacity to twice the block limit in the protocol parameters:
`maxBlockExUnits` memory and steps, and `maxRefScriptSizePerBlock`. An error
from `GetMempoolCapacityFunc` fails the acquire.

## Notes

- Mempool snapshot is consistent during queries
- Acquire again to get updated mempool state. An acquire sent while a
  snapshot is held is `MsgAwaitAcquire`: the reference node answers it only
  once the mempool differs from the held snapshot. The server does the same
  when `AwaitMempoolFunc` is set, blocking until that callback returns;
  without it the server answers at once with the current mempool
- NextTx iterates through all transactions in snapshot
- HasTx checks for specific transaction by ID; the ID must be 32 bytes
- Release snapshot when done to free resources
- `Release` with no snapshot acquired returns `ErrNotAcquired` and sends
  nothing, since `MsgRelease` is legal only in Acquired
- After `Done` the server restarts in Idle, as the reference's inbound
  governor restarts a responder, so a client can start another run on the
  same connection
