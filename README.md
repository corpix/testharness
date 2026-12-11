# testharness

A starting point for projects that build script based tests with
[`testscript`](https://git.tatikoma.dev/corpix/testscript).

`harness.go` registers an example command. `harness_test.go` runs a script in
`testdata/` with the `scripttest` test adapter. Replace the example command
and fixture with commands for your system under test.

Run `just check` to vet the code and run the race enabled test suite.

The dependency is pinned to the current `testscript` revision. The local
`replace` in `go.mod` uses the sibling `../testscript` checkout while working
with this pair of repositories. When a release containing the new module path
is published, update the version and remove the `replace` line so this module
builds on its own.
