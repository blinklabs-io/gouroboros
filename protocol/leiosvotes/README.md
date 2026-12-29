# LeiosVotes Protocol

The LeiosVotes protocol diffuses votes on Leios endorser blocks. It is part
of the experimental CIP-0164 Linear Leios protocol suite and follows the
current upstream design where vote diffusion is separate from EB announce and
fetch traffic.

## Protocol Identifiers

| Field | Value |
|-------|-------|
| Protocol Name | `leios-votes` |
| Protocol ID | `20` |
| Mode | Node-to-Node |

## Messages

| Message | ID | Direction | Purpose |
|---------|----|-----------|---------|
| `VotesRequestNext` | 0 | Client -> Server | Request `N` votes |
| `Vote` | 1 | Server -> Client | Deliver one vote |
| `Done` | 2 | Client -> Server | End protocol |

`VotesRequestNext` carries a positive `Count`. The implementation currently
caps this at `MaxRequestNextCount` to keep the receive buffer commitment
bounded while CIP-0164 remains experimental.

`Vote` carries the CIP-0164 vote, `[announcing_rb_hash, voter_id,
vote_signature]`:

| Field | Type | Purpose |
|-------|------|---------|
| `AnnouncingRbHash` | `common.Blake2b256` | Hash of the ranking block header that announced the EB, and the signed message |
| `VoterId` | `uint16` | Index in the epoch committee |
| `VoteSignature` | `[]byte` | 48-byte BLS12-381 MinSig signature |

The vote's election slot is the announcing block's slot, which the consumer
resolves.

## State Machine

```text
Idle --VotesRequestNext(N)--> Busy(tokens=N)
Busy --Vote, tokens > 1--> Busy(tokens-1)
Busy --Vote, tokens = 1--> Idle
Idle --Done--> Done
```

### Pipelining

A client may send its next `VotesRequestNext` before the current batch is
delivered (CIP-0164 protocol pipelining), so a server in `Busy` accepts one.
It holds the request until the batch's last `Vote` returns the protocol to
`Idle`, then answers it, so batches follow request order. Held requests are
bounded by the receive queue, the state's pending-message byte limit, and the
protocol's ingress limit; a client that keeps sending past them fails the
connection.

`Sync` keeps `PipelineLimit` requests outstanding, up to
`protocol.SendQueueSize`, so that queueing them never blocks the vote loop.

## Optional server responder

Leios votes has no state-machine-valid empty batch response. When
`RequestNextFunc` is unconfigured, the server enters `Busy`, sends no response,
and leaves the request pending. The server holds agency in `Busy`, so it has no
`Busy` timeout, configured or not, and the bearer's other mini-protocols
continue without a server-side connection error. The requester retains its own
`Busy` timeout and may eventually close the connection from its side. Invalid
request counts, configured callback errors, and transport failures still follow
the normal protocol-error path.

## States

| State | ID | Agency | Description |
|-------|----|--------|-------------|
| **Idle** | 1 | Client | Waiting for a vote request or termination |
| **Busy** | 2 | Server | Delivering the requested vote batch |
| **Done** | 3 | None | Terminal state |

## Usage

```go
// NewConfig returns an error if an option value is out of range
cfg, err := leiosvotes.NewConfig(
    leiosvotes.WithRequestNextFunc(func(
        ctx leiosvotes.CallbackContext,
        count uint64,
    ) ([]leiosvotes.Vote, error) {
        return nextVotes(count)
    }),
    leiosvotes.WithVoteFunc(func(
        ctx leiosvotes.CallbackContext,
        vote leiosvotes.Vote,
    ) error {
        return handleVote(vote)
    }),
)
if err != nil {
    return err
}
```
