# Architecture

ergo-node is one Go module. Packages form layers. A package may import packages
from the layers above its own in the table below, and packages listed before it
in its own layer, never ones listed after it. Packages are added as they are
implemented; the table fixes where each responsibility belongs.

| Layer | Package | Responsibility |
|---|---|---|
| Foundation | `params` | Consensus and network parameters of each network |
| | `codec` | Variable-length integers, bounded readers and writers |
| | `crypto` | Hashes, Merkle trees, group elements, the binary field of challenges, Autolykos proof of work |
| | `avltree` | Authenticated AVL+ tree, its proofs and digests |
| Scripts | `sigma` | Types, values, ErgoTree, addresses, boxes, headers, evaluation, costs, sigma protocols |
| Ledger | `ledger` | Transactions, block sections and their identifiers |
| Rules | `consensus` | Difficulty, voted parameters, header, transaction and block validation |
| State | `storage` | Key-value storage interface and backends |
| | `state` | UTXO and digest state, apply and rollback |
| | `chain` | Header and block history, fork choice |
| Services | `mempool` | Unconfirmed transactions |
| | `network` | Peer protocol, peer management, synchronization |
| | `index` | Optional address, token and transaction index |
| | `mining` | Block candidates |
| | `api` | REST API |
| Program | `internal/version` | Build version |
| | `internal/config` | Node configuration |
| | `internal/logging` | Structured logger |
| | `cmd/ergo-node` | Command line and component lifecycle |

## Dependency rules

- Foundation, script and ledger packages do no I/O. They import nothing from the
  state, services or program layers.
- `sigma` does not import `ledger`. A script constant can hold a box or a header,
  so `sigma` defines both. Scripts read the transaction and the chain through a
  `Context` of its own types, which the caller fills.
- `consensus` decides whether data is valid. `state` and `chain` ask it before
  applying anything and contain no validation rules of their own.
- `network` and `api` do not import each other.
- Network parameters are passed in as values. Packages outside the program layer
  do not read configuration.

## Reference values

`conformance/oracle` answers requests by calling the reference node's own classes
from its release image. `make fixtures` asks it every committed request and
stores the answers, and tests read them through package `conformance` without
needing Docker or a JVM. `conformance/corpus` holds captured blocks. Only tests and
the tools in `conformance` import that package. See
[conformance/README.md](conformance/README.md).

`santa` grades the node against the vectors of another conformance suite. See
[santa/README.md](santa/README.md).

## State changes

One writer applies blocks. A block's state changes, the new root digest and the
chain index commit in a single atomic batch, so a crash leaves either the old
state or the new one.

Package `state` stores every node of the tree of unspent boxes under its label.
Applying a block loads the nodes on the way to the boxes that it changes, and only
the upper levels stay in memory. Each block also stores what undoes it: the nodes
that it removed and the labels of those that it added. Readers use a `View`, which
later blocks do not change.

## Storage

`storage.DB` offers atomic batches, snapshots and ordered scans. The only
implementation uses Badger. `storage/keys.go` documents the key formats, and a
database records the schema version they belong to. A database of any other
version does not open.

Badger limits the size of a transaction, and one valid block can change more of
the state than fits. Larger batches go through a journal that is completed when
the database is next opened, so callers never split a batch. See
`storage/journal.go`.

No value may reach 1 MiB, because Badger would move it to its value log, where it
logs some failures instead of returning them. Block sections can be larger, so
`storage.PutSection` stores them in parts.

Commits reach the disk before they return unless `Options.NoSync` is set. A
killed process loses no committed batch either way.
