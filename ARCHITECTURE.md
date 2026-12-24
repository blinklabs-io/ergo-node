# Architecture

ergo-node is one Go module. Packages form layers, and a package imports only
from layers above it in the table below. Packages are added as they are
implemented; the table fixes where each responsibility belongs.

| Layer | Package | Responsibility |
|---|---|---|
| Foundation | `params` | Consensus and network parameters of each network |
| | `codec` | Variable-length integers, bounded readers and writers |
| | `crypto` | Hashes, Merkle trees, group elements, Autolykos proof of work |
| | `avltree` | Authenticated AVL+ tree, its proofs and digests |
| Scripts | `sigma` | Types, values, ErgoTree, evaluation, costs, sigma protocols |
| Ledger | `ledger` | Boxes, transactions, headers, block sections and their identifiers |
| Rules | `consensus` | Difficulty, voted parameters, header, transaction and block validation |
| State | `storage` | Key-value storage interface and backends |
| | `state` | UTXO and digest state, apply and rollback |
| | `chain` | Header and block history, fork choice |
| Services | `mempool` | Unconfirmed transactions |
| | `network` | Peer protocol, peer management, synchronization |
| | `index` | Optional address, token and transaction index |
| | `mining` | Block candidates |
| | `api` | REST API |
| Program | `internal/config` | Node configuration |
| | `internal/logging` | Structured logger |
| | `internal/version` | Build version |
| | `cmd/ergo-node` | Command line and component lifecycle |

## Dependency rules

- Foundation, script and ledger packages do no I/O. They import nothing from the
  state, services or program layers.
- `sigma` does not import `ledger`. Scripts read boxes, headers and the
  transaction through interfaces that `sigma` declares.
- `consensus` decides whether data is valid. `state` and `chain` ask it before
  applying anything and contain no validation rules of their own.
- `network` and `api` do not import each other.
- Network parameters are passed in as values. Packages other than the command
  do not read configuration.

## Reference values

`conformance/oracle` runs the reference node's own classes from its release
image. `make fixtures` writes what it prints to `testdata` directories, and the
Go tests compare against those files without needing Docker or a JVM.

## State changes

One writer applies blocks. A block's state changes, the new root digest and the
chain index commit in a single atomic batch, so a crash leaves either the old
state or the new one.
