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
| `hash` | `bytes` | Blake2b-256 and SHA-256 |
| `merkle` | `leaves`, `indices` | The root, a proof of each leaf, and a batch proof of `indices` |
| `merkleProof` | `batch`, `root` | The batch proof when written again, and whether it is valid |
| `sections` | `network`, `block`, `parents`, `epochExtension` | A captured block. The capture tool asks this. |
| `parse` | `type`, `bytes`, `scriptVersion`, and optional `treeVersion` | The object serialized again, its `id` where it has one, the `witnessId` of a transaction, and how many bytes were left unread |
| `methods` | `scriptVersion`, `treeVersion` | Every type with methods and every method that a script can call, with its signature |
| `script` | A spend and `input`, the index to evaluate | Whether the input verifies and its total cost, and the reduced proposition with the cost of reduction where the script can be reduced |
| `transaction` | A spend | Validation cost, and the binary form of everything in the request |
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
- Blocks, headers, transactions and boxes in requests use the JSON of the
  reference node's REST API.

`blocks` runs the reference node's history and state checks, including proof of
work, difficulty and section roots, with its default checkpoint removed. Script
cost in `script` starts from zero, so it excludes the per-transaction costs that
`transaction` includes.
