# Repository Guidelines

No AI attribution in commits, comments, files, or reports.

## Working method

- This repository is a wrapper around `git.tatikoma.dev/corpix/testscript`:
  a standalone toolkit layering higher-level helpers — the application and
  configuration API, the CLI, and the standard extensions — over that
  engine. It is not testscript's test harness. Add product features here:
  extension commands, the CLI surface, and fixtures for them. Make engine
  and scripting-language changes upstream.
- Wire concrete components at their composition boundary. Other callers pass
  shared inputs through the owning API and leave component-specific decisions
  to the component.
- Define all methods of a type in one source file, including methods with
  value and pointer receivers.
- `just fmt` is authoritative: accept its output on every file it touches —
  never revert it, hand-edit it, or drop files from it because they are
  unrelated to the current change. Formatting that lands outside the
  current change goes into its own `repo:` commit.
- Keep helper logic at the narrowest scope that owns it. When a helper
  expresses a responsibility of an existing type, define it as a method in
  that type's method file, even if it does not read receiver state. For logic
  owned by a single caller, inline it or use a local function when naming the
  operation improves readability. Use package-level helpers for operations
  shared within the owning package or required at package scope. Place
  helpers shared across packages in the appropriate `internal/` package.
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
never carry a prefix — and use its `New`, `Errorf`, `Wrap`, `Wrapf`, `Is`,
`As`, and `Join`.

## Extensions

- Standard script extensions live in `ext/<name>`. Each owns its typed
  settings, validation, and commands. The `ext` package composes the standard
  extensions and adapts their typed options for registry overrides.
  Domain-specific commands and settings belong to custom distributions.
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
- Keep Go tests beside the code they exercise. Add a directory under
  `./test` only with a strong reason, such as a separate test environment
  that existing paths cannot represent. Explain that reason in the change.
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
- Use Go tests for API behavior and local CLI process contracts. Use VM
  tests for the packaged CLI and behavior that depends on the system.
  Group VM-only fixtures by feature. Keep shared fixtures outside the
  VM-only tree.
- VM tests live in `test/e2e` and use the Linux `e2e` build tag.
  `just check` vets them on Linux. `just test-e2e` runs them through the
  NixOS checks under `test/nix`. Report separately what was implemented
  and what ran.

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
just test-e2e   # packaged CLI tests in a NixOS VM
just fmt
```
