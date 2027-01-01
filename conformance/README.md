# Conformance fixtures

Expected values in consensus tests come from the Ergo reference node, not from
this code. `oracle` is a small program that calls the reference node's own
classes, built on its release image. `testdata` holds the requests put to it and
the answers it gave, so tests need neither Docker nor a JVM.

| File | Content |
|---|---|
| `testdata/<suite>.requests.jsonl` | Requests, one JSON object per line. Edited by hand. |
| `testdata/<suite>.responses.jsonl` | Answers in the same order. Generated. |
| `testdata/manifest.json` | Reference version, commands and checksums. Generated. |
| `corpus/index.json` | Captured blocks and why each is there. Checksums are generated. |
| `corpus/<network>-<height>.json.gz` | A captured block. Generated. |
| `corpus/mainnet-difficulty.jsonl.gz` | Height, timestamp and compact difficulty at the end of every mainnet difficulty epoch, and the difficulty after it |
| `corpus/mainnet-voting.jsonl.gz` | Votes and voted values at the start of every mainnet voting epoch |

Tests read a suite with `conformance.Requests` and `conformance.Responses`, and
the captured blocks with `conformance.Corpus`.

## Adding or updating values

1. Add the request to a suite, or create `testdata/<suite>.requests.jsonl`.
2. Run `make fixtures`. It asks every request again and reports each line that
   changed and the first byte that differs.
3. Review the changed answers. A change to an existing answer without a new
   reference version means the oracle changed.

To move to another reference release, change the tag and digest of the
`reference` image in `oracle/Dockerfile` and run `make fixtures`.

## Captured blocks

`corpus` holds real blocks from both sides of every rule change, from voting
epochs that changed parameters, and with storage rent spends and version 4
scripts. Each has its binary sections with AD proofs, the ten headers below it
and the extension that carries its epoch's parameters. The oracle checked every
section against the header.

To add a block, add it to `corpus/index.json` with an empty `sha256` and run the
capture tool with the REST API of a node that has the block and its AD proofs:

```
go run ./conformance/capture -mainnet URL -testnet URL
```

The two history files come from the headers of mainnet blocks 1 to 1950300 and the
extensions of its voting epochs. Each header hashed to the parent identifier in the
next one and passed the node's proof of work, difficulty and voting checks.

Nodes discard old AD proofs, so blocks of this size are kept in Git: they may
not be available again. Do not commit a file over 1 MiB. Add data of that size
to a test by downloading it and checking it against a recorded checksum.

## Requests

Every request has a unique `name`, which its answer repeats, and an `op`. An
answer has an `error` when the reference node rejects the input. Error text
explains a rejection and is not something to match.

| `op` | Fields | Answer |
|---|---|---|
| `params` | | Chain and network settings of every network |
| `read` | `bytes`, `as`, optional `limit` | The primitives in `bytes`, up to the first that cannot be read, their bytes when written again, and how many bytes were left unread |
| `group` | `function`, `points`, and `exponent` for `exponentiate` | The resulting group element |
| `field` | `a`, `b`, `coefficients`, `at` | In the field of 2^192 elements: the product of `a` and `b`, the inverse of `a`, and the values at `at` of the polynomial with the constant `a` and the other `coefficients` |
| `proof` | `proposition`, `message`, `proof` | Whether the proof is valid, and the cost of verifying it in tenths of a unit of block cost |
| `hash` | `bytes` | Blake2b-256 and SHA-256 |
| `merkle` | `leaves`, `indices` | The root, a proof of each leaf, and a batch proof of `indices` |
| `merkleProof` | `batch`, `root` | The batch proof when written again, and whether it is valid |
| `sections` | `network`, `block`, `parents`, `epochExtension` | A captured block. The capture tool asks this. |
| `parse` | `type`, `bytes`, `scriptVersion`, and optional `treeVersion` | The object serialized again, its `id` where it has one, the `witnessId` of a transaction, and how many bytes were left unread |
| `methods` | `scriptVersion`, `treeVersion` | Every type with methods and every method that a script can call, with its signature |
| `script` | A spend and `input`, the index to evaluate | Whether the input verifies and its total cost, and the reduced proposition with the cost of reduction where the script can be reduced |
| `evaluate` | `tree`, `scriptVersion`, optional `costLimit`, and the context: the `registers` of a box that holds the script, or `inputs` and `self`, the variables of the input in `extension`, or those of every input in `extensions`, and `dataInputs`, `outputs`, `headers` and `preHeader` | The value of a script of any type, and its cost in tenths of a unit of block cost |
| `transaction` | A spend | Validation cost, and the binary form of everything in the request |
| `pow` | `header` | Whether the proof of work is valid, and the values that it is derived from |
| `tableSize` | `version`, `heights` | The size of the Autolykos table at each height |
| `nBits` | `decode`, `encode` | Difficulties of compact values, and compact values of difficulties |
| `difficulty` | `network`, `algorithm`, `epochLength`, `headers` | The difficulty after headers given as height, timestamp and compact difficulty |
| `contracts` | `network` | The emission, fee, foundation and re-emission contracts, and the genesis boxes |
| `address` | `network`, and `address` or `tree` | The address, its type and content, and its script |
| `avlProve` | `keyLength`, `valueLength`, `operations`, `proveAfter` | The result of each operation on a new tree, and the proof and digest after each operation in `proveAfter` |
| `avlVerify` | `keyLength`, `valueLength`, `maxOperations`, `maxRemovals`, `digest`, `proof`, `operations` | Whether the proof belongs to the digest, the result of each operation, and the last digest |
| `launch` | `network` | The voted parameters before the first block, and every validation rule |
| `parameters` | `network`, `height`, `forkVote`, `table`, `votes`, `proposed` | The voted parameters of the epoch that starts at `height`, and the rule change that takes effect |
| `voting` | `network`, `header`, `extension`, and the state before: `epochHeight`, `table`, `votes`, `proposed`, `rules` | The state after the header |
| `headers` | `network`, optional `checkpoint` and `keepVersions`, and `steps`, which each `append` a serialized header or `invalidate` a known one by its identifier | The rule that each step broke, the best header and its total difficulty after it, and the best chain at the end |
| `blocks` | `network`, `blocks` from height 1 | State digest and cost after each block, up to the first rejected one |

- `type` is `transaction`, `header`, `blockTransactions`, `extension`,
  `adProofs`, `box`, `ergoTree`, `value`, `type` or `constant`.
- `as` lists what to read: `byte`, `peek`, `int16`, `uint16`, `int32`, `uint32`,
  `uint31`, `int64`, `uint64`, `option` for the tag of an optional value, and
  `bytes:n`, `bytesUpTo:n` and `bits:n`. `limit` is the position limit of the
  reference node's script reader.
- `function` is `decode`, `negate`, `multiply` for two points, or `exponentiate`.
  `exponent` is a decimal string of any size and sign.
- `scriptVersion` is the activated script version: the block version minus one.
  Transactions and boxes do not need it. `treeVersion` is the version of the
  script that contains the object, and is the same as `scriptVersion` if absent.
- A spend is `network`, `transaction`, `inputs`, `dataInputs`, `headers` and
  `epochExtension`. `headers` holds ten headers, newest first, starting with that
  of the block containing the transaction. `epochExtension` is the extension of
  the first block of its voting epoch, which carries the voted parameters.
- `table` and `votes` hold pairs of a parameter number and its value or votes.
  `proposed` and `rules` are serialized changes to the validation rules.
- A tree operation is its name, its key, and its value or added number. Its result is
  the old value, `null` if there was none, or `false` if it failed.
- Blocks, headers, transactions and boxes in requests use the JSON of the
  reference node's REST API, except in `evaluate`, where they are serialized.

`headers` runs the reference node's history with its default checkpoint removed. After
an invalid block, that history takes the highest remaining header, and the first listed
of several. This node takes the one with the most total difficulty. The requests avoid
blocks where the two differ.

`TestMainnetHeaders` in package `chain` validates every mainnet header. It needs them in
the directory that `ERGO_NODE_MAINNET_HEADERS` names, and is skipped without it. The
files are named `*.bin` and sort by height. Each serialized header follows its length in
two big-endian bytes.

`TestMainnetState` in package `state` applies mainnet blocks to the genesis state. It
needs them in the directory that `ERGO_NODE_MAINNET_BLOCKS` names, and is skipped
without it. The files are named `*.jsonl.gz` and sort by height. Each line is a block
with its serialized `header` and its transactions as `txs`, which have an `id`, the boxes
`in` and `data` by their identifiers, and the serialized boxes `out`.

`blocks` runs the reference node's history and state checks, including proof of
work, difficulty and section roots, with its default checkpoint removed. Script
cost in `script` starts from zero, so it excludes the per-transaction costs that
`transaction` includes.
