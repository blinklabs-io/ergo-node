# Agent instructions

Go full node for the Ergo blockchain. Read `ARCHITECTURE.md` before adding a
package or an import between packages.

## Build and test

```sh
make          # format and build
make test     # tests with the race detector
make lint     # golangci-lint
make fixtures # regenerate expected values from the reference node (Docker)
```

CI also checks formatting that `make format` does not apply. Run
`golangci-lint fmt`, then `golangci-lint fmt --enable=gofumpt`.

## Conformance

- The node accepts every block the reference node accepts and rejects every
  block it rejects. Script cost is part of that: a right result with a wrong
  cost is a consensus failure.
- Expected values in consensus tests come from mainnet data, the reference node
  or a published vector suite, never from this code.
- `conformance/README.md` says how to get an expected value from the reference
  node. Never edit a response file by hand.
- Where sources disagree, mainnet decides, then the reference node.
- Rules activate by block version, by height or by miner vote. Check which one
  the reference uses before gating a rule.
- Keep received bytes wherever an identifier is a hash of them.
- Decoders of peer data bound every length before allocating and never panic.

## Tests

- Do not use `time.Sleep()` to synchronize a test.
- Call `t.Parallel()` unless the test touches process-wide state, and say so in
  a comment when it does.

## Comments

Comments explain an invariant, a non-obvious algorithm, or a gotcha. Delete
comments that restate the code below them, label sections, or narrate a change's
history. Doc comments on exported identifiers are published documentation: keep
them accurate and in `// Name ...` form.
