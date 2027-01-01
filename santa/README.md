# SANTA runner

[SANTA](https://github.com/mwaddip/santa) is a conformance suite for Ergo
implementations. This directory holds its runner for this node, which follows
`docs/contract/runner-integration.md` of the suite.

```sh
git clone --depth 1 https://github.com/mwaddip/santa.git DIR
santa/santa-run - DIR OUT
```

`OUT/results.json` then holds the counts and every answer that differs, and
`OUT/actuals` every answer. The runner needs Go, or `mise` to install it.

## Support

| Tier | Supported |
|---|---|
| `wire` | Yes, every kind of object except `Header`, which is answered with `not-implemented` |
| `chain` | Yes |
| `authds` | Yes |
| `eval` | In part. Scripts that call a method or substitute constants are answered with `not-implemented`, so `runner.json` does not declare the tier. The tests grade the rest, with costs. |
| `transaction`, `block`, `nipopow` | No. The runner says so and does not run them. |

`runner.json` declares the others. The runner cannot enforce a memory or time limit
yet, so it refuses a file that sets one. No file of a supported
tier does.

## The committed suite

`suite` holds the supported tiers, `eval` without the files that set a limit, the grading rules and the checks for runners at the
commit in `suite/REVISION`, under the license in `suite/LICENSE`. The tests grade
the node against it, so CI fails on any answer that is not expected.

To move to another commit, check it out and run `santa/update-suite DIR`. Add the
files of a tier to that script when the node supports the tier.

## Divergences

`divergences.json` lists the vectors whose expected answer is not what the
reference node does, because the suite was made with an older release. The
`santa` suite in `conformance/testdata` holds the reference node's answer to
each. A test fails when one of them no longer diverges, or when the reference
node accepts it.
