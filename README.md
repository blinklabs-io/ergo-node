# ergo-node

A full node for the [Ergo](https://ergoplatform.org) blockchain, written in Go.

ergo-node targets consensus compatibility with the
[reference client](https://github.com/ergoplatform/ergo). It does not sync a
network yet; progress is tracked in
[issues](https://github.com/blinklabs-io/ergo-node/issues).

## Networks

| Network | Use |
|---|---|
| Mainnet | Ergo main network |
| Testnet | Public test network |
| Devnet | Private networks for development and tests |

A wallet and an ErgoScript compiler are out of scope.

## Building

Building requires Go 1.26.12 or later. Older Go toolchains download it
automatically unless `GOTOOLCHAIN=local` is set.

```sh
make build
./ergo-node version
```

To build a container image:

```sh
docker build -t ergo-node .
docker run --rm ergo-node version
```

## Configuration

Settings come from built-in defaults, a YAML file passed with `--config`,
environment variables and command-line flags. Later sources override earlier
ones. `ergo-node --help` lists the flags.

| File | Environment | Default |
|---|---|---|
| `network` | `ERGO_NODE_NETWORK` | `mainnet` |
| `dataDir` | `ERGO_NODE_DATA_DIR` | `.ergo-node` |
| `logging.level` | `ERGO_NODE_LOG_LEVEL` | `info` |
| `logging.format` | `ERGO_NODE_LOG_FORMAT` | `json` |
| `node.state` | `ERGO_NODE_STATE` | `utxo` |
| `node.verifyTransactions` | `ERGO_NODE_VERIFY_TRANSACTIONS` | `true` |
| `node.blocksToKeep` | `ERGO_NODE_BLOCKS_TO_KEEP` | `-1` (all) |
| `node.keepVersions` | `ERGO_NODE_KEEP_VERSIONS` | `200` |
| `node.utxoBootstrap` | `ERGO_NODE_UTXO_BOOTSTRAP` | `false` |
| `node.nipopowBootstrap` | `ERGO_NODE_NIPOPOW_BOOTSTRAP` | `false` |

Unknown keys in the file and combinations the node cannot run with are errors.

## Development

```sh
make test
make lint
make fixtures   # needs Docker
```

`make fixtures` regenerates the expected values that the tests take from the
reference node. See [conformance/README.md](conformance/README.md).

[ARCHITECTURE.md](ARCHITECTURE.md) describes the package layout and dependency
rules.

## License

Apache License 2.0. See [LICENSE](LICENSE).
