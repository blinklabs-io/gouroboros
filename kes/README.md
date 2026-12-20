# KES Package

This package provides a pure Go implementation of MMM Sum-Composition Key-Evolving Signatures (KES) as used in Cardano's Ouroboros Praos consensus protocol.

## Why This Package Exists

Cardano uses Key-Evolving Signatures to provide forward-secure block signing. If a stake pool operator's hot key is compromised, the attacker cannot forge signatures for past time periods. The key evolves periodically, and old key material is securely erased.

This package enables:

1. **Block Production**: Stake pool operators can sign block headers with KES signatures without relying on external C libraries.

2. **Block Validation**: Nodes can verify KES signatures in incoming blocks to ensure authenticity and temporal validity.

3. **Key Management**: Generate KES keypairs and evolve keys to new periods while maintaining forward security.

4. **Pure Go**: No CGO dependencies means simpler builds, easier cross-compilation, and better portability.

## Algorithm

The implementation uses MMM Sum-Composition with depth 6 (Sum6Kes):
- 64 total periods (2^6)
- Signature size: 448 bytes (64 + 6*64)
- Base signature: Ed25519
- Tree hashing: Blake2b-256

Each period lasts `slotsPerKESPeriod` slots (129,600 on mainnet, roughly 36 hours).

## Post-quantum variants

`SumScheme` composes the same tree over any leaf scheme. `Sum6FNDSA512` uses
FN-DSA-512 leaves: the signature holds two leaf keys (2780 bytes).

`HashedCompactSum6FNDSA512` shrinks the signature to 1755 bytes. Every subtree
key is a BLAKE2b-256 hash, the leaf key's hash taken under prefix `0x00` and an
inner node's hash of its two children under prefix `0x01`, so the root key stays
32 bytes. The signature is

    leaf signature (666) || leaf key (897) || sibling 1 || ... || sibling 6 (32 each)

with sibling 1 beside the leaf and sibling 6 the root's other child. The
verifier hashes the leaf key and folds in each sibling, on the left when the
matching bit of the period (least significant first) is set, then compares the
result with the root. The secret key layout is the plain scheme's with 32-byte
child keys (608 bytes), so keys are stored and evolved the same way, but the
two schemes' keys and signatures do not interchange.

`Sum6MLDSA44` and `HashedCompactSum6MLDSA44` use ML-DSA-44 (FIPS 204) leaves,
as CIP-0213 proposes: the 32-byte leaf seed is the ML-DSA key-generation seed,
keys and signatures are the raw FIPS 204 encodings (1312 and 2420 bytes), and
the leaf signs deterministically in pure mode with an empty context. The plain
signature is 5364 bytes and the hashed compact one 3924.

## Usage

See the package documentation on [pkg.go.dev](https://pkg.go.dev/github.com/blinklabs-io/gouroboros/kes) for API details.
