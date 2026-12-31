module github.com/blinklabs-io/gouroboros

go 1.27.5

require (
	filippo.io/edwards25519 v1.2.0
	github.com/blinklabs-io/ouroboros-mock v0.22.1
	github.com/blinklabs-io/plutigo v0.13.7-0.20261231160621-5a9a468dbe59
	github.com/btcsuite/btcd/btcutil v1.2.0
	github.com/cloudflare/circl v1.6.5
	github.com/consensys/gnark-crypto v0.22.0
	github.com/fxamacker/cbor/v2 v2.10.0
	github.com/jinzhu/copier v0.4.0
	github.com/klauspost/compress v1.21.0
	github.com/pornin/go-fn-dsa v0.3.0
	github.com/stretchr/testify v1.12.1
	github.com/utxorpc/go-codegen v0.20.0-dev.1
	go.uber.org/goleak v1.3.0
	golang.org/x/crypto v0.62.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/bits-and-blooms/bitset v1.25.0 // indirect
	github.com/btcsuite/btcd/btcec/v2 v2.5.1 // indirect
	github.com/btcsuite/btcd/chaincfg/chainhash v1.2.0 // indirect
	github.com/btcsuite/btcd/chainhash/v2 v2.0.0 // indirect
	github.com/decred/dcrd/crypto/blake256 v1.1.0 // indirect
	github.com/decred/dcrd/dcrec/secp256k1/v4 v4.4.1 // indirect
	github.com/x448/float16 v0.8.4 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

// replace github.com/blinklabs-io/plutigo => ../plutigo
