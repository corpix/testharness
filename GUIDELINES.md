# Repository Guidelines

No AI attribution in commits, comments, files, or reports.

## Working method

- Keep this repository a consumer of `git.tatikoma.dev/corpix/testscript`.
  Add harness commands and script fixtures here; make engine changes upstream.
- Wire concrete components at their composition boundary. Other callers pass
  shared inputs through the owning API and leave component-specific decisions
  to the component.
- Commit focused changes with a `<subsystem>: <what changed>` subject.
  Subsystems: `app:` for the library core — the application, script
  execution and configuration types, `cli:` for the process surface —
  command dispatch, configuration files and presentation, `cmd:` for the
  executable entry point, `ns:` for the namespace command,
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

- Standard script extensions live in `ext/<name>`, one package per extension.
  An extension implements the `ext.Extension` contract — a name plus
  `Install` on an engine — keeps its typed configuration and validation in
  its own package, and accepts reconfiguration through `ext.Option` when it
  implements `ext.Configurable`. A standard extension is a builtin: it
  registers its builder with `ext.Register` from `init`, so
  importing the package — which the standard Config's section types do —
  installs it, and `ext.Toolbox` builds the toolbox from the configuration
  sections `New` passes. The root package holds no concrete extension
  initialization. Domain-specific commands and settings belong to custom
  distributions.
- The application's registry is `App.Extensions()`: `Register`,
  `MustRegister`, `Unregister`, `MustUnregister`, `Override`,
  `MustOverride` before the engine is materialized; the registry freezes
  when `App.Engine()` builds the engine. Register script commands and
  conditions directly on the materialized engine only for engine-level
  additions a distribution composes itself.
- The engine's command contract is the default extension mechanism: a script
  command is a plain `testscript.Cmd`, written against the aliased contracts
  in the root package or against the engine directly.
- The root package is the library core: the configured `App`, script
  execution, and configuration types. The process surface — command
  dispatch, configuration files, presentation, and exit statuses — is the
  `cli` package; it depends on the root, never the reverse.
- Supply fresh urfave/cli subcommands through `cli.Options.Subcommands`.
  Copy the settings retained by an extension if the caller may mutate them.
  Per-run settings belong to `Run`.
- Custom distributions embed the standard `Config` into a typed YAML
  root. Keep YAML names, declarative defaults and schema annotations on
  those types. Validate defaults and effective settings before use;
  configuration inspection does not initialize script extensions. For each
  typed extension section, test the same type through defaults, effective
  YAML round-trip, validation, and generated schema. Include explicit
  overrides and any numeric or collection limits the section declares.
- Keep command output, captures and assertions independent of console
  presentation. Script outcomes and transcripts come from testscript.
  Configuration commands emit plain YAML or JSON to stdout.

## Tests

- Exercise commands through the public API and script fixtures; keep tests
  deterministic and close every `testscript.State` after execution.
- Keep test fixtures under `test/data` and shared test helpers under
  `internal/test`. Scripts and fixtures use the `.txtar` extension; script
  execution stays extension-agnostic.
- Store exact multiline expectations in named files within the same txtar
  archive using `-- filename --`. Compare captured streams with
  `cmp stdout filename` or `cmp stderr filename`. Use a zero-length entry
  for an empty stream. Use regex assertions for partial matches or output
  with variable content such as durations, paths, or namespace identities.
- Namespace integration runs inside `just check` through the user-namespace
  re-exec in `internal/test/namespace`; it requires no elevated privileges and skips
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
- Add dependencies only when required by harness functionality. Dependencies
  are vendored: after changing `go.mod` (run `go mod tidy` only when
  requested), run `go mod vendor` and commit `vendor/`. Do not run
  `go mod tidy` unless requested. Atlas's dependency forks (currently
  `github.com/vishvananda/netlink`) are intentional: keep their `replace`
  lines and document that downstream consumers must repeat them.

## Commands

```sh
just check      # go vet + go test -race ./... — run before committing
just test-e2e   # the namespace suite in a NixOS VM
just fmt
```
