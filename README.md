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

Building requires Go 1.26 or later.

```sh
make build
./ergo-node version
```

To build a container image:

```sh
docker build -t ergo-node .
docker run --rm ergo-node version
```

## Development

```sh
make test
make lint
```

[ARCHITECTURE.md](ARCHITECTURE.md) describes the package layout and dependency
rules.

## License

Apache License 2.0. See [LICENSE](LICENSE).
