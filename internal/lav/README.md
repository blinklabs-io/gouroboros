# internal/lav

Vendored, modified copy of `github.com/iqlusioninc/lav-go` at
`v0.0.0-20261208022653-eaf5b3ef6fde`, a Go port of the Lav128 lattice VRF
(Esgin, Steinfeld, Liu, Ruj, CRYPTO 2023, eprint 2022/141). It backs the
experimental post-quantum VRF in `pqcrypto`.

Licensing is unchanged from upstream: `LICENSE-0BSD` covers the code derived
from the C reference, `LICENSE-APACHE` and `LICENSE-MIT` the Go port.

## Why it is modified

Upstream's reference and packed profiles carry the inner LANES challenges
(alpha, gamma and the response challenge) in the proof, and upstream documents
their soundness against malicious provers as unestablished. Upstream's compact
profile derives the challenges from the transcript but also rounds the
commitment, omits it through hints and drops part of the response.

## What changed

The profile here, Lav128FS, keeps the reference commitments and responses
(no rounding, no hints, the full commitment mask is restored by the verifier
as in the packed profile) and derives the inner challenges by Fiat-Shamir.
Proofs are not wire-compatible with any upstream profile. Keys, public
parameters and VRF outputs are byte-identical to upstream; `TestCKeysAndOutputs`
and `TestCSecretKeys` check them against the C reference vectors in
`testdata/lav-kats.rsp`.

Transcript, with every hash SHAKE256 over `"BlinkLabs/LaV/Lav128FS/v1/" +
label + 0x00 + 32-byte state` followed by the data:

- `statement` = H(setup seed; the 48 key polynomials; the output; the message).
  The outer LANES+ challenge hash is prefixed with `"outer"` domain and this
  statement, so it binds everything the verifier knows.
- `coins` = H(proving seed; statement) seeds the prover's randomness.
- `inner` = H(outer challenge digest; outer Z; outer F) is the base.
- `round1` = H(base; TN[0]; the seven full masks W). Alpha is sampled from
  stream 0 of this digest and Gamma from stream 1.
- `round2` = H(round1 digest; TN[1]; TN[2]; H; V; V'). The digest is
  transmitted as the proof seed and the inner challenge C is sampled from
  stream 2 of it.

The verifier recomputes C from the seed, W = B0 z - C T0, then alpha, gamma,
V and V', and accepts only if the recomputed round2 digest equals the seed.
The proof no longer carries alpha, gamma, V, V' or C; it carries the seed.
The prover also rejects a response above the reference norm bound, which the
verifier would reject.

`mulQ0` in `internal/core/ring.go` multiplies modulo 61 with four centred
coefficients packed into each 64-bit word instead of the schoolbook loop.
Its results are unchanged; `TestMulQ0MatchesReference` checks it against the
schoolbook product.

Removed from the vendored tree: the compact and packed profiles, the C
bridge, and the Rust and C interoperability tests. Upstream files otherwise
keep their contents; the changes are in `internal/core/{fs,lanes,lanes_membership,plus,rounding,lav,encoding,ring}.go`
and the public API in `lav.go`.

This code is experimental and unaudited; the security of the changed
transcript has not been analysed.
