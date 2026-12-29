# Ouroboros mini-protocol limits

This document records the limits and state-transition timeouts implemented by
the protocol state maps in this repository. Values are source-level defaults;
an option passed to a client or server can replace the timeout where noted.
An entry with a zero timeout or pending-message limit has no framework limit.

The protocol framework applies a state's `PendingMessageByteLimit` while that
state is active. A state timeout closes the protocol when the peer holding
agency does not send its message before the timeout expires. Only the side
waiting for that message enforces it, as the reference driver does; the side
holding agency is never timed, however long it takes to send. The waiting
side's timer starts once its handler for the previous message has returned,
so the time its own callbacks take never counts against the peer. These are
transport and state-machine safeguards, not application-level transaction or block
validation.

## Connection read buffer allowance

`MaxReadBufferSize` bounds one mini-protocol in one role. A full-duplex
node-to-node connection runs eight mini-protocols in both roles, so sixteen
read loops each hold their own buffer.

The muxer carries a connection-wide allowance for those buffers. Each
protocol raises it to its own effective `MaxReadBufferSize` as it registers,
so the allowance is the largest registered cap (16 MB by default), not the
sum of all of them. A mini-protocol whose reassembly would take the
connection past the allowance fails with a
`connection read buffer budget exhausted` error rather than growing; the
allowance is returned as messages are consumed and when a read loop exits.

The largest message any node-to-node mini-protocol admits is bounded by its
own pending-message byte limit, and the largest of those is Block Fetch's
2,500,000 bytes, so one protocol's 16 MB cap covers every legitimate
reassembly on the connection with room to spare. A caller that needs more
headroom raises `MaxReadBufferSize` on the protocol that needs it, which
raises the connection allowance with it.

## Muxer ingress limits

The muxer reads every mini-protocol on a connection through one read loop,
so it never waits for a protocol's consumer. Each protocol role has its own
ingress queue between the socket and the protocol, and its own limit on the
segment payload held there. Ingress past the limit stops the connection with
`muxer.ErrIngressOverflow` rather than pausing the read loop, which would
stall every other protocol on the connection, keep-alive included. The one
exception is a protocol role with backpressure enabled
(`Muxer.SetIngressBackpressure`): its ingress past the limit pauses the read
loop until the protocol has made room. Only the Block Fetch client enables
it, and only while an unestimated request is outstanding.

A protocol's limit is its `ProtocolConfig.IngressLimit` when set. Otherwise
it is derived from its state map: the largest `PendingMessageByteLimit` of
any state (for the node-to-node protocols, the reference implementation's
per-protocol ingress queue limit), or the protocol's effective
`MaxReadBufferSize` when no state declares one, and never less than one batch
of ten maximum-size segments (655,350 bytes). The floor exists because the
queue sits in front of the protocol's own reassembly and pending-message
buffers, so it briefly holds segments a protocol that is keeping up has not
taken yet.

| Protocol role | Limit |
| --- | ---: |
| Block Fetch client | 23,068,694, raised while requests are outstanding |
| Block Fetch server | 2,500,000 |
| Tx Submission | 721,424 |
| Chain Sync (node-to-node), Peer Sharing | 655,350 |
| Keep Alive | 655,350 (floor; state limit 65,535) |
| Handshake | 655,350 (floor; state limit 5,760) |
| Local protocols | effective `MaxReadBufferSize` (16 MB) |

The muxer also bounds the retained cost of segments queued across every
protocol role on the connection (`Muxer.SetIngressBudget`, default
`muxer.DefaultIngressBudget`, 64 MB). Each segment is charged for its payload
allocation, `Segment` object, and queue entry. Per-protocol limits and ingress
metrics continue to report payload bytes. The specification mandates no
aggregate figure, so this is an implementation bound: it keeps many
individually bounded queues, including queues of minimum-size frames, from
adding up to an unbounded total. A protocol that solicits more than its
ordinary limit, as a block-fetch client does for a large range, extends the
budget by the excess while it has asked for it
(`Muxer.SetIngressBudgetExtension`, set from `Protocol.SetIngressAllowance`),
so normally-framed replies have room for their retained overhead while highly
fragmented replies remain bounded. The budget in force is the base plus every
role's extension (`Muxer.IngressBudget`). Ingress that would take the
connection past it stops the connection with `muxer.ErrIngressOverflow`,
except for a protocol role with backpressure enabled, which pauses the read
loop instead and is always admitted when its own queue is empty, so segments
held by other roles cannot wedge it. That admission can exceed the budget by
the retained cost of one segment per backpressured role. Queued cost is
returned to the budget when the muxer moves a segment to the protocol's
delivery channel and when its receiver is unregistered. The queue memory of a
connection is therefore bounded by the base budget, plus the extensions, plus
that overshoot. The budget counts only the muxer's ingress queues: each
protocol's delivery channel (ten segments), the segment its delivery goroutine
holds, and its reassembly buffers are outside it.

Block Fetch is the only node-to-node protocol whose peer sends an amount
chosen by the local side. Its client limit is the reference
`blockFetchProtocolLimits` value, and the client raises it to cover every
outstanding request with a size estimate, plus one maximum-size message for
batch framing, from before the request is sent until it is resolved. See
Block Fetch below for how a request is sized.

The muxer reports each queue's depth on every enqueue and dequeue, how long
each delivery waited for its protocol to take it, and how long the read loop
paused under backpressure, through the optional `muxer.Metrics` hooks set
with `Muxer.SetMetrics`. The hooks run outside the muxer's queue locks, and a
panic in one is recovered and its observation discarded. A hook may call other
muxer methods, including registering and unregistering protocols; unregistering
a role whose hook is running finishes once that hook returns, and registering
once the muxer is stopping returns nil channels.

## Muxer socket deadlines

The muxer sets a 120-second write deadline immediately before each segment
write, after acquiring its connection-wide send lock. A deadline-setting error
is returned without attempting the write. The deadline bounds the socket write,
not time spent waiting for the send lock or the protocol's outbound queue.

Read deadlines remain independently managed per segment: before each segment
read the muxer installs the read deadline, or clears it when the timeout is
disabled. An error from either stops the muxer before the read. One that is
`io.EOF` or `io.ErrClosedPipe` is reported as `muxer.ConnectionClosedError`, as
for a failed read; any other error, including `net.ErrClosed` from a connection
closed on this side, is reported unchanged. Connection wrappers must preserve
those read deadlines and support `SetWriteDeadline`. The muxer replaces an
existing write deadline; wrappers that enforce a shorter external deadline must
cap the requested value. Stopping the muxer closes the underlying connection to
interrupt pending socket operations.

## Chain Sync

The N2N map (`protocol/chainsync/chainsync.go`) has the following limits:

| State | Timeout | Message size limit | Pending receive budget |
| --- | ---: | ---: | ---: |
| Idle | 3673 seconds | 65,535 | 462,000 |
| CanAwait | 10 seconds | 65,535 | 462,000 |
| Intersect | 10 seconds | 65,535 | 462,000 |
| MustReply | random in `[601, 911)` seconds | 65,535 | 462,000 |
| Done | none | 65,535 | 462,000 |

The message size limit is the specification's chain-sync size table and the
reference's `byteLimitsChainSync`. The pending receive budget is the
specification's 462,000-byte chain-sync ingress queue.

The N2C map has no state timeouts or pending-message byte limits, so no
message is refused for its size. Every N2C state does carry a pending receive
budget, `chainsync.PendingReceiveBytesNtC` (8 MiB, an implementation bound; the
reference node-to-client policy has none): the read loop holds back a message
that would take the received-but-unhandled bytes past it until the consumer has
drained enough, which applies backpressure to the peer rather than failing the
connection. A message larger than the whole budget is admitted once nothing
else is pending. `PendingReceiveByteBudget` in a state map entry sets this
per state. `MustReply`
uses a fresh random timeout for each state entry; `MustReplyTimeout` is the
fixed maximum retained for compatibility and configuration defaults.

Configuration limits are:

| Setting | Maximum | Default |
| --- | ---: | ---: |
| Pipeline limit | 100 requests | 75 |
| Receive queue size | 100 messages | 75 |

`MaxPendingMessageBytes` is 462,000 bytes. `WithPipelineLimit` and
`WithRecvQueueSize` are checked by `NewConfig`, which returns an error for
negative values and values above their maximum.

Find-intersect applies an additional decoded-allocation bound of 131,073
points in both node-to-node and node-to-client modes. The effective count is
the smaller of that ceiling and the mode's pending-byte allowance minus the
message framing. Each point is checked as either origin or `[unsigned slot,
32-byte hash]` before the typed point list is allocated; malformed point fields
are rejected before decoding can build a nested value tree.

## Block Fetch

The base map (`protocol/blockfetch/blockfetch.go`) is:

| State | Timeout | Pending bytes |
| --- | ---: | ---: |
| Idle | none | 65,535 |
| Busy | 60 seconds | 2,500,000 |
| Streaming | 60 seconds | 2,500,000 |
| Done | none | 0 |

Client and server instances copy the map and apply their configured
`BatchStartTimeout` and `BlockTimeout` to Busy and Streaming. The server holds
agency in both states, so only the client enforces them. `NewConfig` defaults
both to 60 seconds, the reference implementation's `longWait`. A pipelining
client raises its Idle pending-message limit to 2,500,000 bytes so a block can
arrive during the Idle transition.

| Setting | Maximum | Default |
| --- | ---: | ---: |
| Receive queue size | 512 messages | 384 |
| Total expected in-flight request bytes | — | 9,011,200 (100 × 88 KiB) |
| Blocks per range | configurable | 2,161 |
| Encoded bytes per range | configurable | 214,205,235 |
| Total range lifetime | configurable | 36 hours 3 minutes |

`WithRecvQueueSize` rejects values outside the receive-queue range. The
in-flight byte bound applies to client request pipelining and blocks the
request caller when the bound is full; it does not terminate the connection.

A range request with `RangeRequest.ExpectedBytes` set counts toward the
client's ingress limit with the estimate plus 10%, and against the in-flight
bound with the estimate; the estimate should cover the whole serialized
blocks, headers included. A range larger than the in-flight bound is sent
once no other request is outstanding.

A request without an estimate (every `GetBlock` and `GetBlockRange`
request, and `RequestRange` with no estimate) has no bound that is both
safe and never refuses an honest peer, because a range's reply is bounded
per block, not per range. It counts as 88 KiB against the in-flight bound
and adds nothing to the ingress limit, and while it is outstanding the
client enables backpressure: past the limit, the muxer stops reading the
connection until the block consumer makes room. Memory stays within the
limit and the peer is slowed rather than dropped, but the pause holds up
every protocol on the connection, so a consumer slower than the keep-alive
timeout can still lose the connection. A peer that sends more than was
asked for is refused once the client's range checks reach the excess,
or with `muxer.ErrIngressOverflow` if the muxer still holds excess when that
request fails and its backpressure ends.

Every request path also counts complete encoded `MsgBlock` bytes and block
messages against cumulative per-range limits. The total deadline starts when
request admission begins, covers local admission and enqueue waits, and is not
renewed by `MsgBlock` progress. Zero-valued
range settings select the secure defaults; callers can raise them explicitly
for a known larger range.

## Transaction Submission

| State | Timeout | Pending bytes |
| --- | ---: | ---: |
| Init | none | 721,424 |
| Idle | none | 721,424 |
| TxIdsBlocking | none | 721,424 |
| TxIdsNonBlocking | 10 seconds | 721,424 |
| Txs | 10 seconds | 721,424 |
| Done | none | 721,424 |

`MaxPendingMessageBytes` is 721,424 bytes: `MaxUnackedTxIds` (10) maximum-size
transactions of `MaxTxSizeBytes` (65,540) plus the `TxIdReplyEntryBytes` (44)
tx-id reply entry that announced each, with a 10% safety margin. It matches
the tx-submission mux ingress limit the reference implementation enforces, so
a conforming peer never exceeds it.

A single transaction is bounded by `MaxTxWireSizeBytes` (65,572):
`MaxTxSizeBytes` plus `TxSizeDiscrepancyBytes` (32). It applies to each
advertised size in `MsgReplyTxIds`, to each body in `MsgReplyTxs` before it is
decoded, and to the client's own `RequestTxsFunc` output. A transaction at the
ledger's `maxTxSize` of 65,536 is encoded and advertised above 65,540, and the
reference implementation's default inbound checks neither size. A full window
of bodies at this limit is within `MaxPendingMessageBytes`.
`Config.MaxTxSize` lowers only the limit the server applies to bodies.

A node running the reference implementation's opt-in V2 inbound disconnects a
peer that advertises more than 65,540.

Both requests are bounded by the outstanding window, not by the `uint16` wire
ranges. `MaxRequestCount` and `MaxAckCount` (65,535) describe the ranges of the
`MsgRequestTxIds` count fields and no longer bound either request path;
`MaxUnackedTxIds` (10) does, and it is also what sizes the byte limit.

A request for transaction IDs must leave the peer inside that window. The
client's `MsgRequestTxIds` handler rejects an acknowledgement larger than what
it has outstanding with `ErrProtocolViolationRequestExceeded`
(`ProtocolErrorAckedTooManyTxids` in the reference implementation's
`Ouroboros.Network.TxSubmission.Outbound`). A request where
`unacknowledged - ack + req` exceeds `MaxUnackedTxIds` is treated by version:

- Before node-to-node version 16 the window is shared by both sides, and the
  client rejects the request with `ErrProtocolViolationRequestExceeded`
  (`ProtocolErrorRequestedTooManyTxids`).
- From version 16 the window is a local setting the peer cannot know, so the
  client clamps the request instead (the reference's `TxOutboundV_2`): it
  calls `RequestTxIdsFunc` with `MaxUnackedTxIds - (unacknowledged - ack)`
  in place of `req` and refuses a callback reply longer than that. With the
  window full a non-blocking request is clamped to zero and answered with an
  empty reply, which the reference also does.

In every version the client rejects, before any clamping, a blocking request
for no IDs or one that leaves IDs unacknowledged after its acknowledgement,
with `ErrProtocolViolationInvalidMessage` (`ProtocolErrorRequestedNothing`
and `ProtocolErrorRequestBlocking`). A blocking request it answers therefore
always asks for at least one ID that fits, and its reply is never empty.

`Server.RequestTxIds` refuses a request past `MaxUnackedTxIds` before putting
it on the wire, with `ErrProtocolViolationRequestExceeded`, in every version.

`Server.RequestTxIds` acknowledges every identifier the server holds. A caller
that processed only a prefix of a reply uses `Server.RequestTxIdsWithAck` to
acknowledge that prefix; it refuses, before sending, an acknowledgement larger
than the identifiers held (`ErrProtocolViolationRequestExceeded`), a blocking
request that leaves identifiers unacknowledged, and a non-blocking request
that leaves none (`ErrProtocolViolationInvalidMessage`).

A request for transaction bodies is bounded the same way: `Server.RequestTxs`
and the client's request handler both reject more than `MaxUnackedTxIds`
transaction IDs. A peer may only request transactions it has left
unacknowledged, and a reply to a larger request cannot fit
`MaxPendingMessageBytes`, which is derived from that same window.

Without these bounds a peer requesting 65,535 transaction IDs draws a reply of
roughly 2.6 MB, which `Protocol.enqueueMessage` refuses against
`MaxPendingMessageBytes` and then fails the protocol over, dropping the
connection.

`DefaultRequestLimit` and `DefaultAckLimit` are exported guidance constants
(1,000). They are not configuration fields, are not applied automatically, and
are larger than `MaxUnackedTxIds`: a caller using either as a request count is
refused.

## Handshake

Both state maps bound the pending message bytes of the Propose and Confirm
states at 5,760 bytes (`handshake.MaxPendingMessageBytes`), the reference
implementation's `byteLimitsHandshake` (4 x 1440). A larger message is refused
before it is decoded, so a peer that has not completed the handshake cannot
make the node buffer and decode a message up to the read-buffer cap.

For N2N, `Propose` and `Confirm` each have a 10-second timeout. The framework
does not arm the initial state's timer by default; the N2N handshake server
opts into its configured `Propose` timeout. N2C has no state timeouts and does
not opt in. After the initial transition, `Confirm` uses the normal state
timeout. Client and server instances copy the N2N map and can override the
applicable timeout with `WithTimeout`; the N2C map remains timeout-free.
Connection setup separately limits the time allowed for the initial handshake
to complete. This admission limit defaults to 30 seconds and can be configured
with `ouroboros.WithHandshakeTimeout`; it does not change protocol state
timeouts.

## Keep Alive

Both active states bound pending message bytes at 65,535
(`keepalive.MaxPendingMessageBytes`), the reference implementation's
`byteLimitsKeepAlive`.

| State | Timeout |
| --- | ---: |
| Client | 97 seconds |
| Server | 60 seconds |
| Done | none |

The keep-alive configuration separately defaults to a 60-second period and a
10-second response timeout for the keep-alive loop. Those values do not change
the exported state-map constants above.

## Local mini-protocols

These protocols have no static state-map timeout; the client copies the map and
applies the configured operation timeout where indicated. The specification
sets no node-to-client timeouts, so Local State Query, Local Tx Monitor and
Local Tx Submission default to none; their `WithAcquireTimeout`,
`WithQueryTimeout` and `WithTimeout` options opt in:

| Protocol | State/operation | Default |
| --- | --- | ---: |
| Local State Query | Acquiring | none |
| Local State Query | Querying | none |
| Local Tx Monitor | Acquiring | none |
| Local Tx Monitor | Busy queries | none |
| Local Tx Submission | Busy submit | none |

The local protocols have no additional queue, pipeline, or pending-message
byte limits in their state maps. A Local Message Notification client bounds
reply collections before typed decoding to the smaller of `MaxReplyMessages`
and `MaxReplayEntries`. The defaults are 1,000 messages, the reference server's
batch size, and 10,000 replay entries; a server queue (100 by default) does not
lower the bound. Each DMQ message is limited to the protocol's fixed array depth.

## Peer Sharing

The map (`protocol/peersharing/peersharing.go`) is:

| State | Timeout | Pending bytes |
| --- | ---: | ---: |
| Idle | none | 5,760 |
| Busy | 60 seconds | 5,760 |
| Done | none | none |

`MaxPendingMessageBytes` is 5,760 bytes, the reference implementation's
`peerSharingProtocolLimits` ingress queue and `byteLimitsPeerSharing` per-state
limit (4 x 1440, one TCP initial congestion window). Only the client's copy
of the map takes `WithTimeout` as its Busy timeout; the server's map always
uses `BusyTimeout`.

The server clamps a `SharePeers` reply to the smaller of the requested
`Amount` and `MaxSharedPeers` (230), the largest number of addresses that
still encodes within `MaxPendingMessageBytes`. The client rejects a reply
carrying more addresses than it requested.

## Leios mini-protocols

| Protocol | State | Default timeout | Pending bytes |
| --- | --- | ---: | ---: |
| Leios Fetch client | Votes | 5 seconds | none |
| Leios Fetch client | BlockRange | 5 seconds | 64 MiB |
| Leios Notify client | Quit | 60 seconds | none |
| Leios Votes client | Busy | 60 seconds | 1,111 |

The Leios Votes server holds agency in Busy, so it sets no Busy timeout and
`WithTimeout` applies only to the client.

Leios Fetch `Block` and `BlockTxs` requests are bounded by the caller's
context, not by a protocol state timeout. Leios Fetch admits at most 65,535
bytes while the client holds agency, 600,010 bytes of `Block` reply and 550,000
bytes of `BlockTxs` reply, the limits of the reference node. Leios Notify waits
indefinitely in Idle and Busy and times only the wait for `Done` after `Quit`. Leios Fetch `BlockRangeRequest` retains at most 1,000 response
messages and 64 MiB of encoded response data per request by default; both
limits can be configured. The byte limit also bounds pending range messages in
the protocol receive queue. Exceeding either retained-response limit is a
protocol error and closes the connection. Leios Notify allows up to 100
pipelined requests and defaults to 10. Leios Votes allows up to 100 pipelined
requests, defaults to 1, and limits one request to 1,000 votes (the default is
also 1,000). The Leios Votes client admits each Vote message up to 256 bytes
(`MaxVoteMessageBytes`); its Busy pending-message limit of 1,111 bytes also
covers the requests it queues while the server holds agency. Received votes
not yet handled are held to a 16 KiB pending receive budget
(`PendingReceiveBytes`), which holds the peer back rather than failing. That
budget covers only the protocol receive queue: segments not yet taken from the
muxer are bounded by the protocol's derived ingress limit of 655,350 bytes,
and the delivery channel and reassembly buffer are outside both (see Muxer
ingress limits). Leios Votes requests are not pipelined on the wire, so at most
one 1,000-vote batch, 256,000 bytes at the vote limit, is outstanding. Leios
Notify limits each VotesOffer to 1,000 entries and 65,535 bytes
before parsing the vote list. Leios Fetch admits up to 131,073 vote IDs in a
request, matching the established strict CBOR collection control, while a
generic vote response is limited to 1,000 entries and 256 KiB. A live client
further limits that response to the number of IDs it requested. Each block
range request limits all transaction lists in its response stream to the
smaller of the 4,194,304 transactions addressable by the block-transaction
bitmap and one transaction per 64 bytes of the configured range byte budget.
The default cumulative limit is 1,048,576 transactions across at most 1,000
responses. The decoded count budget covers retained raw-message headers, slice
growth, and item copies. Definite arrays reserve their bounded count once;
indefinite arrays grow only as entries pass the remaining request allowance.
Nonpositive Leios Fetch range limits select the defaults.

## Peras Vote Diffusion

| State | Timeout | Pending bytes |
| --- | ---: | ---: |
| Init, Idle | none | `maxObjectsUnacknowledged × 1,100 + 256` |
| ObjectIDsBlocking | 10 seconds | `maxObjectsUnacknowledged × 1,100 + 256` |
| ObjectIDsBlockingMustReply | 60 seconds | `maxObjectsUnacknowledged × 1,100 + 256` |
| ObjectIDsNonBlocking, Objects | 10 seconds by default (the reference's shortWait) | `maxObjectsUnacknowledged × 1,100 + 256` |
| Done | none | none |

The outstanding object window defaults to 50 and can be configured up to
1,000. The timeout is configurable and bounds non-blocking ID and object
requests. A blocking ID request follows the reference's shortWait and
longWait: within 10 seconds the server sends IDs or `MsgAwaitReply`, and
within 60 seconds of that IDs or `MsgServerIdle`. The server waits up to
`AwaitTimeout` (30 seconds by default, always below 60) for new IDs before
it sends `MsgServerIdle`.

## Enforcement scope

State-map timeouts and pending-message limits are enforced by the protocol
framework. Message-specific limits and configuration validation are enforced
by the owning protocol implementation. This document intentionally does not
claim limits for protocols or states whose current map contains no such entry.

## CBOR allocation budgets

Encoded-message admission and decoded allocation use different bounds. The
protocol framework's effective read-buffer allowance is 16 MiB by default and
can be raised by the caller. State-map limits listed above apply before message
decoding. A response containing an entire ledger-state map uses the normal
mode's 10,000,000-element collection allowance. The strict mode's 131,072-element
allowance applies when a caller explicitly chooses it. Both modes enforce their
own nesting and collection limits on custom `Value` destinations before tree
construction. Prefix decoding retains only the consumed item's bytes and leaves
subsequent items available to the caller.

| Message family | Encoded allowance | Decoded allocation contract |
| --- | --- | --- |
| Handshake proposal/acceptance | 5,760 bytes | Version-map and supported-version counts are derived from the byte budget and checked before allocation. Duplicate versions, refusal arrays over three fields and nesting beyond depth 4 are rejected. |
| Keep Alive | 65,535 bytes | Cookies and message discriminants have fixed scalar shapes. |
| Peer Sharing responses | 5,760 bytes; up to 255 addresses on the wire; server emission is capped at 230 | Address count and each address's nesting are checked before typed decoding. |
| Tx Submission | 65,535 bytes in Init/Idle/Done; 2,500,000 bytes in reply states; 721,424-byte ingress limit | Collection counts are capped at 10 before allocation; transaction bodies are capped at 65,572 bytes each (`MaxTxWireSizeBytes`) and 655,720 decoded bytes per reply (`MaxDecodedTxBytes`). |
| Chain Sync find-intersect | 462,000 bytes N2N; 8 MiB N2C; 131,073 points maximum | Point fields are preflighted before the point slice is decoded. The point hash must be exactly 32 bytes. |
| Block Fetch block replies | 2,500,000 bytes per block; client range allowance follows outstanding requests | Blocks remain raw CBOR until the caller decodes them. |
| Local State Query query/result | Effective read-buffer allowance | Query input sets have their own 10,000-item request bound. Result maps retain the normal decoder's larger allowance, including whole-UTxO queries. Raw result storage grows with the actual encoded payload. |
| Local Tx Monitor has-transaction query | Effective read-buffer allowance | The transaction ID must be 32 bytes; its length is checked while decoding, before it is formatted or looked up. |
| Local Tx Monitor next-transaction reply | Effective read-buffer allowance | Transaction bytes and the optional reply envelope are validated before typed decoding. |
| Local Tx Submission submit/rejection | Effective read-buffer allowance | Transaction bytes and raw rejection data are retained from validated input. |
| Local Message Notification replies | Effective read-buffer allowance; 1,000 messages by default | A client caps a reply collection at the smaller of `MaxReplyMessages` (the batch size of the reference server, independent of a server queue size of 100 by default) and `MaxReplayEntries` (10,000 by default), and each DMQ message by the fixed wire depth, before typed decoding. |
| Message Submission collections | Effective read-buffer allowance; counts follow the active request | A server decodes a message-ID reply against the count of its outstanding ID request and a message reply against the IDs of its outstanding message request; with no request outstanding only an empty collection decodes. A client decodes a message request against the IDs it holds unacknowledged. Other collections are capped at `MaxUnacknowledgedMessageIDs`, at most 65,535. |
| Leios Fetch block, transaction and vote replies | Vote replies: 256 KiB; range replies: cumulative configured byte and decoded-count budgets, 64 MiB and 1,048,576 transactions by default; range retention: 1,000 messages by default | Vote replies admit at most 1,000 entries and no more than the request count on a live client, which refuses a request for more than 1,000 IDs before sending it. All transaction lists in one range stream share one entry per 64 bytes of its byte budget, capped at 4,194,304. Raw items and their envelope are checked before slice allocation; BlockTxs counts are checked against the request bitmap, and a client refuses bitmaps the reference node rejects before sending them. |
| Leios Notify vote offers | 65,535 bytes and 1,000 votes | Definite counts and indefinite entries are checked before the vote list is allocated. Other notifications use the configured pending-byte allowance. |
| Leios Votes vote reply | 256 bytes per Vote message; 16 KiB pending receive queue | The message size is checked before typed decoding. Typed fields use the normal CBOR mode; request counts are independently limited to 1,000. |
| Peras vote IDs/objects | `maxObjectsUnacknowledged × 1,100 + 256` bytes | Lists are checked against the supported outstanding-window maximum. Fixed vote envelopes are checked before opaque bytes are retained. |
| Leios endorser-block references | At least 35 encoded bytes per valid reference | A hash32 uses a two-byte header and 32 payload bytes; size uses at least one byte. Counts exceeding available encoded entries are rejected before allocation. Collections grow as entries validate. |

An `effective read-buffer allowance` entry uses the protocol's configured
reassembly cap, 16 MiB by default. A protocol with no state-map pending-byte
limit therefore still has that transport reassembly bound; the table records
the stricter message or collection limit where one exists. Local State Query
does not impose a result-map cardinality limit because queries may return the
complete requested ledger state. Local Tx Monitor and Local Tx Submission
retain transaction payloads as raw bytes and validate their envelopes before
typed decoding. Keep Alive uses fixed-size scalar messages. Leios Notify,
Leios Votes and Peras Vote Diffusion use the count, encoded-size, and
outstanding-window bounds listed above rather than an additional global
per-message limit.

Typed CBOR decoders validate definite and indefinite collection claims before
materializing them. Seven-byte truncated local-query, local-transaction, Leios
and Peras reply vectors exercise this admission separately from healthy large
responses. A whole-UTxO response with 131,073 valid outputs occupies about
9 MiB and remains accepted. Collection policies retain historical duplicate-map
behavior and optional set tags in their owning ledger eras.

Diagnostic tree construction has a separate inspection budget. Its default
retained-byte and work allowances are 128 MiB, eight times `Diagnose`'s 16 MiB
input allowance. This accommodates owned input, growing decoder scratch and
copied string payloads. Node admission reserves eight node-sized storage units
plus 512 bytes of scalar-decoder scratch. Node and cumulative collection-item
defaults are derived from that reservation. Array entries, map pairs and
indefinite-string chunks share one collection counter. Input visits, node
visits and payload-copy work share one work counter. Tag-24 block wrappers and
their embedded trees spend the same operation budget.

`DiagnosticOptions.ParseLimits` and `ParseDiagnosticWithLimits` configure these
inspection budgets. Zero fields choose the documented defaults; negative fields
are rejected. `MaxDepth`, `MaxArrayItems`, `MaxByteLength` and `MaxOutputBytes`
control rendering. Every raw span is a capacity-bounded, read-only view into one
owned input buffer; copy it before modification. String values and
indefinite-string concatenation are charged separately before copying.

Rendering has its own output cap, because indentation and the fixed-width hex
columns make a nested item cost output proportional to its depth. A
16,000-level chain of one-element arrays is 16 KB of input but 512 MB of pretty
output and 257 MB of hex output. `MaxOutputBytes` bounds the rendered content
of one `FormatDiagnostic`, `FormatDiagnosticPretty`, `FormatHexDump` or Cardano
formatter call; a render that reaches it stops and ends with a truncation
marker of about 23 bytes, so the returned string can exceed the cap by that
marker. A byte or text string that would not fit is not built at all. Zero or
negative selects 4 MiB plus 256 bytes per encoded
header or framing byte and 8 bytes per byte of string payload in the rendered
node, which leaves ordinary inputs untouched. A string's payload renders at a
few bytes per byte, so it does not raise the allowance for nesting elsewhere in
the input. Rendering
streams into one buffer, and `GetPathToOffset` extends a single path slice, so
neither recopies nested output or path prefixes at each level.

The shared block corpus spans Byron through Conway. Its largest diagnostic
case has 17,943 encoded bytes, 1,543 nodes and depth 18. Construction budgets
cover the corpus and bound hostile scalar arrays, maps, nested tags and string
chunks without imposing inspection budgets on ledger validation.
