# Agents.md

Keep this file current and concise.

testharness is a standalone infrastructure-testing toolkit. It wraps the
`git.tatikoma.dev/corpix/testscript` scripting engine with higher-level
helpers: the application and configuration API, a packaged CLI, and
standard extensions for gRPC, jq, and network namespaces. It is not a
test harness for testscript. The engine, its language, and its built-in
commands live upstream; engine changes belong there. This repository owns
the toolkit: extension commands, the CLI surface, and fixtures for them.

## Architecture

- The root package is the library core: the configured `App`, script
  execution, and configuration types.
- `cli` is the process surface: command dispatch, configuration files,
  presentation, exit statuses. It depends on the root package, never the
  reverse.
- `cmd/testharness` is the shipped executable entry point.
- `ext/<name>` holds each standard script extension. An extension owns
  its typed settings, validation, and commands. The `ext` package
  composes the standard extensions and adapts their typed options for
  registry overrides.
- The engine's command contract is the default extension mechanism: a
  script command is a plain `testscript.Cmd`, written against the
  aliased contracts in the root package or against the engine directly.
- Wire concrete components at their composition boundary. Other callers
  pass shared inputs through the owning API and leave component-specific
  decisions to the component.
- `test/data` holds fixtures. `internal/test` holds shared test helpers.
  `test/e2e` holds VM tests. `test/nix` holds the VM checks. `vendor/`
  is committed and must stay consistent with `go.mod` and `go.sum`.

## Extensions

- Register through `App.Extensions()`: `Register`, `MustRegister`,
  `Unregister`, `MustUnregister`, `Override`, `MustOverride`. The
  registry freezes when `App.Engine()` materializes the engine.
- Register script commands and conditions directly on the materialized
  engine only for engine-level additions a distribution composes itself.
- Domain-specific commands and settings belong to custom distributions,
  not to the standard extensions.
- Supply fresh urfave/cli subcommands through `cli.Options.Subcommands`.
  Copy settings an extension retains if the caller may mutate them.
  Per-run settings belong to `Run`.
- Custom distributions embed the standard `Config` into a typed YAML
  root. Keep YAML names, declarative defaults, and schema annotations
  on those types. Validate defaults and effective settings before use;
  configuration inspection does not initialize script extensions.
- Keep command output, captures, and assertions independent of console
  presentation. Script outcomes and transcripts come from testscript.
  Configuration commands emit plain YAML or JSON to stdout.

## Errors

- Error creation and classification go through
  `git.tatikoma.dev/corpix/atlas/errors`. Import it as `errors` — Atlas
  imports never carry a prefix — and use its `New`, `Errorf`, `Wrap`,
  `Wrapf`, `Is`, `As`, and `Join`.

## Code

- Define all methods of a type in one source file, including methods
  with value and pointer receivers.
- Keep helper logic at the narrowest scope that owns it. A helper that
  expresses a responsibility of an existing type is a method in that
  type's method file, even when it does not read receiver state. Inline
  single-caller logic, or name it with a local function when naming the
  operation improves readability. Use package-level helpers for
  operations shared within the owning package or required at package
  scope. Put helpers shared across packages in the appropriate
  `internal/` package.
- `just fmt` is authoritative. Accept its output on every file it
  touches; never revert it, hand-edit it, or drop files from it because
  they are unrelated to the current change. Formatting outside the
  current change goes into its own `repo:` commit.

## Tests

- Exercise commands through the public API and script fixtures. Keep
  tests deterministic. Close every `testscript.State` after execution.
- Keep Go tests beside the code they exercise. Add a directory under
  `./test` only with a strong reason, such as a separate test
  environment existing paths cannot represent. Explain that reason in
  the change.
- Keep test fixtures under `test/data` and shared test helpers under
  `internal/test`. Scripts and fixtures use the `.txtar` extension;
  script execution stays extension-agnostic.
- Store exact multiline expectations in named files within the same
  txtar archive, marked `-- filename --`. Compare with
  `cmp stdout filename` or `cmp stderr filename`. Use a zero-length
  entry for an empty stream. Use regex assertions for partial matches
  or variable content such as durations, paths, or namespace
  identities.
- Namespace integration runs inside `just check` through the
  user-namespace re-exec in `internal/test/namespace`. It needs no
  elevated privileges and skips with an explicit reason where
  namespaces are unavailable. Privileged tests state their
  prerequisites and report when they cannot execute.
- Use Go tests for API behavior and local CLI process contracts. Use VM
  tests for the packaged CLI and behavior that depends on the system.
  Group VM-only fixtures by feature. Keep shared fixtures outside the
  VM-only tree.
- VM tests live in `test/e2e` behind the Linux `e2e` build tag. `just
  check` vets them on Linux. `just test-e2e` runs them through the
  NixOS checks under `test/nix`. Report separately what was implemented
  and what ran.

## Environment

- The nix devshell provides `go` and `just`. Run them directly, without
  nesting another `nix develop` command. A missing tool is a broken
  devshell: report it instead of working around it.
- Keep `GOTOOLCHAIN` local to the devshell compiler. Do not add a
  `toolchain` line to `go.mod`.
- Add dependencies only when the toolkit needs them. Dependencies are
  vendored: after changing `go.mod`, run `go mod vendor` and commit
  `vendor/`. Run `go mod tidy` only when the user asks for it.
- Atlas's dependency forks (currently
  `github.com/vishvananda/netlink`) are intentional. Keep their
  `replace` lines and document that downstream consumers must repeat
  them.

## Verification

Focused checks while iterating:

```sh
go test -race -run '<pattern>' <package>
```

Required gates:

```sh
just check      # go vet (+ -tags=e2e on Linux) and go test -race ./...
just fmt
just test-e2e   # packaged CLI tests in a NixOS VM
```

## Git

- Commit completed work in coherent commits with
  `<subsystem>: <what changed>` subjects. Subsystems: `app:` for the
  library core, `cli:` for the process surface, `cmd:` for the
  executable entry point, `ns:` for the namespace command, `examples:`
  for consumer examples, `e2e:` for the VM suite, `tests:` for pure
  test changes, `deps:` for dependency changes, `doc:` for prose,
  `repo:` for repository-wide tooling and formatting, `guidelines:`
  for this file.
- Keep behavior and its tests together.
- Stage explicit paths only. Never `git add -A` or `git add .`.
- No AI attribution anywhere: no `Co-Authored-By` trailer, no
  "Generated with" line, in commits, comments, files, or reports.
- Analysis and implementation reports stay untracked: never add or
  commit one, and no commit mentions one.
- Do not push or rewrite history without an explicit request.
