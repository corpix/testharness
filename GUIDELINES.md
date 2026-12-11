# Repository Guidelines

No AI attribution in commits, comments, files, or reports.

## Working method

- Keep this repository a consumer of `git.tatikoma.dev/corpix/testscript`.
  Add harness commands and script fixtures here; make engine changes upstream.
- Commit focused changes with a `<subsystem>: <what changed>` subject.
  Subsystems: `app:` for the application, script execution and CLI wiring,
  `cmd:` for the executable entry point, `ns:` for the namespace command,
  `examples:` for consumer examples, `e2e:` for the VM suite, `tests:` for
  pure test changes, `deps:` for dependency changes, `doc:` for prose,
  `guidelines:` for this file.
- Stage explicit paths only. Do not push or rewrite history without a request.
- Analysis and implementation reports stay untracked: never add or commit one.

## Errors

Error creation and classification go through
`git.tatikoma.dev/corpix/atlas/errors`: import it as `errors` — Atlas imports
never carry a prefix — and use its `New`, `Errorf`, `Wrap`, `Wrapf`, `Is` and
`As`. `errors.Join` lives only in the standard library; when a file needs it,
import the standard library as `stderrors "errors"` alongside.

## Extensions

- Standard script commands live in `ext/<name>`, one package per extension,
  each exposing its registration in one function — `Commands(...)` and, when
  it has conditions, `Conds(...)` — so the standard toolbox is a table in
  `app.go` that `New` walks in a single loop. Domain-specific behavior stays
  out of the standard distribution and out of that table.
- The engine's command contract is the default extension mechanism: a script
  command is a plain `testscript.Cmd`, written against the aliased contracts
  in the root package or against the engine directly.
- CLI subcommands and script commands are different surfaces and are never
  conflated: subcommands are urfave/cli commands registered with
  `RegisterSubcommands`; script commands are engine commands registered with
  `RegisterCommands` or `RegisterConds`.
- Registration is configuration: it happens before the first execution and
  must not be repeated per run. Per-run knobs are application fields read at
  run time, like `NetNSDir`.

## Tests

- Exercise commands through the public API and script fixtures; keep tests
  deterministic and close every `testscript.State` after execution.
- Scripts and fixtures use the `.txtar` extension; script execution stays
  extension-agnostic.
- Namespace integration runs inside `just check` through the user-namespace
  re-exec in `internal/testns`; it requires no elevated privileges and skips
  with an explicit reason where namespaces are unavailable. Privileged tests
  state their prerequisites and report when they cannot execute.
- E2e tests live in `test/e2e`, grouped into files by the feature they test,
  and run through `just test-e2e`. Their nix infrastructure lives in
  `test/nix`: one check per VM topology, discovered by the `e2e` prefix.
  Implemented tests and executed tests are reported separately.

## Environment

- The nix devshell provides `go` and `just`. Run them directly, without
  nesting another `nix develop` command.
- Keep `GOTOOLCHAIN` local to the devshell compiler and do not add a
  `toolchain` line to `go.mod`.
- Add dependencies only when required by harness functionality. Do not run
  `go mod tidy` unless requested. Atlas's dependency forks (currently
  `github.com/vishvananda/netlink`) are intentional: keep their `replace`
  lines and document that downstream consumers must repeat them.

## Commands

```sh
just check      # go vet + go test -race ./... — run before committing
just test-e2e   # the namespace suite in a NixOS VM
just fmt
```
