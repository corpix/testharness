# testharness

A general-purpose, extensible CLI toolkit for infrastructure testing, built on
top of [`testscript`](https://git.tatikoma.dev/corpix/testscript). Testharness
is an additive layer: the engine stays the sole script execution machinery,
and this repository adds the host around it — the public application API and
the extension contract in the `testharness` and `testharness/ext` packages,
the standard extensions under `ext/` — each registers its builder into the
`ext` toolbox, and no package outside `ext` names their constructors — the
process-facing CLI in `testharness/cli`, and the `testharness` executable.

## Usage

```sh
go build ./cmd/testharness
./testharness --help
./testharness run test/data/hello.txtar
./testharness config defaults
```

`run` executes one script: a txtar archive whose comment is the program and
whose files are fixtures extracted into the working directory. The format is
the same regardless of the file's extension; `.txtar` is the canonical one.

```sh
testharness [-c PATH] run [-v | -q] [-C DIR] [--work] SCRIPT
testharness [-c PATH] config {show|defaults|validate|schema}
```

Use `--help` (`-h`) on any CLI command. Inside a script, use `help` to list
script commands and `help COMMAND` for one command's usage. Run the script
with `-v` to see that output. `-C` (`--workdir`) uses an existing
directory, which is never removed. Otherwise `run` creates a temporary
directory and removes it after teardown. `--work` prints `WORK=…` on
stderr and keeps the directory. If a background task outlives the shutdown
bound, the CLI reports the retained work directory on stderr even without
`--work`. The script's `$WORK` is its initial
absolute working directory; `$TMPDIR` is unchanged.

Default output is a timed `PASS` or `SKIP` on stdout. A script is skipped
when all its top-level statements are guarded by unmet conditions; an
empty script passes. Failures print the failing section and positioned
diagnostic on stderr. `-v` (`--verbose`) streams the transcript on stdout
while the script runs, including nested commands and background starts
and collections. `-q` (`--quiet`) suppresses successful and skipped
output while keeping failures and `--work` diagnostics. The two flags
are mutually exclusive. Status labels use color only on the destination
terminal and respect nonempty `NO_COLOR`. Script output and assertions
always use the original command bytes.

Exit status is `0` for pass, skip or clean `stop`, `2` for invocation
or configuration errors, and `1` for execution or teardown failure. Argument
usage errors include the affected command's help on stderr.
An accepted SIGINT or SIGTERM cancels the run and yields `128+signal`;
after default signal handling is restored, another signal terminates
the process even if execution or teardown stalls.

## Configuration

The CLI works without a configuration file. It looks for
`testharness.yaml` in the invocation directory. `--config PATH` (`-c`)
selects one explicit file instead; an explicit file must exist. Resolution
happens before any script workdir setup. There is no parent-directory
search, environment override, or merging of configuration files.

```yaml
ns:
  directory: /run/netns
```

- `config show` prints effective YAML.
- `config defaults` prints the distribution's defaults without reading a
  file. Use `testharness config defaults > testharness.yaml` to start one.
- `config validate` checks the selected configuration and is silent on
  success.
- `config schema` prints JSON Schema for the distribution without reading
  a file.

The loader accepts one YAML mapping. Blank files use defaults. Unknown
or duplicate keys, aliases, and YAML merge keys are errors. A supplied
collection replaces its default, so `[]` and `{}` clear a defaulted
list or map. Explicit `false`, `0`, and `""` are preserved.

## Scripts

Scripts are testscript programs: sequential commands with per-command outcome
checking, `!`/`?` expectations, conditions, `do`/`end` blocks, scopes with
cleanup, named background operations with `wait` and `cancel`, and classified
failures. The language reference lives in the engine's
[doc.go](../testscript/doc.go).

```txtar -- test/data/hello.txtar
# hello world: the smallest useful script

echo 'hello, world'
stdout '^hello, world$'
```

## The ns command

`ns` runs a command or a block inside an existing, named Linux network
namespace, resolved below `ns.directory` (default `/run/netns`). A
relative directory is resolved from the invocation directory:

```
ns example exec ip addr show

ns example do
    exec ip link show
    exec ip route show
end
```

The nested invocation runs on a dedicated goroutine whose operating thread is
locked, so commands, foreground tasks, block bodies and cleanups disposed
within the invocation execute there on one thread. The previous namespace is
restored on return, failure, cancellation and panic. If restoration fails,
the thread stays locked in the foreign namespace: the Go runtime retires it
and never runs another goroutine on it, and the transition reports the
failure, which fails the script. Background statements bind their
initiation: a subprocess started by `exec` inherits the namespace, while a
task that runs in its own goroutine does not and must capture and enter the
namespace itself. See the [ns package documentation](ext/ns/ns.go) for the
full contract.

## Building a distribution

The library core — the configured application, script execution, and
configuration types — is the `testharness` package; the process surface is
the `cli` package built on it. The standard executable calls
`cli.New(cli.Options[testharness.Config]{}).Main()`. A custom distribution
composes a typed config and adds extensions — script commands and
conditions — and CLI subcommand factories:

```go
package main

import (
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/cli"
)

type Config struct {
	testharness.Config `yaml:",inline"`
	Reverse reverse.Config `yaml:"reverse"`
}

func main() {
	cli.New(cli.Options[Config]{
		Validate: func(cfg *Config) error { return cfg.Reverse.Validate() },
		Configure: func(app *testharness.App, cfg *Config) error {
			rev, err := reverse.New(cfg.Reverse)
			if err != nil {
				return err
			}
			app.Extensions().MustRegister(rev)
			return nil
		},
		Subcommands: []func() *cli.Subcommand{hello},
	}).Main()
}
```

CLI actions can retrieve their configured app with `cli.AppFromContext`.
Configuration is loaded and validated, and the application initialized,
before a custom action's own argument checks run, so a custom subcommand
reports configuration problems even when its arguments are also wrong.
An extension is a named unit of the toolbox — `Name` plus `Install` on an
engine — and may accept options through the `ext` package's `Option`
contract; the application's registry (`app.Extensions()`) supports
`Register`, `Unregister`, `Override` and their `Must*` forms before the
engine is materialized, and freezes afterwards. Script commands use the
aliased testscript contracts in `testharness`. CLI subcommands are
urfave/cli commands; each factory returns a fresh command tree. For
embedding without a CLI, start with `Defaults[testharness.Config]()`, set
any overrides, and pass the result to `New(cfg)`. `New` never discovers
configuration files. `app.RunScript` takes a caller-owned workdir and
optional transcript writer. Independent runs can share a configured app
with separate state, workdirs, and writers. Register extensions before
execution; callers own the synchronization of shared resources. Background
tasks must honor their context and stop using resources on cancellation.
If the error matches `testscript.ErrShutdownIncomplete`, operations can
still be active and cleanup can be pending. Preserve the workdir and any
other resources they may use. `RunScript` keeps the engine state private
and provides no teardown retry.

Configuration sections use plain, nonrecursive Go structs with explicit
`yaml` names. Supported fields are strings, booleans, integers, finite
numbers, structs, slices, string-keyed typed maps, and optional pointers
to supported types. Only optional pointers accept `null`; nil slices and
maps serialize as empty collections. Use a pointer if absent and empty
must differ. Do not put `omitempty` on configuration fields: zeros and
cleared optional values need to be written for round-tripping. Embedded
sections must be exported struct types carrying an explicit
`yaml:",inline"` tag — an untagged embed would be keyed by its type name,
and an unexported one could not apply its declarative defaults. Duplicate
YAML keys, including across embeds, are rejected before decoding.
Custom marshal/unmarshal hooks, inline maps, and interface fields are
outside the supported contract.

Use plain text in string `default` tags and non-null JSON literals for other
defaults, including numbers, booleans and collections. Omit the tag when
there is no declared default. Declare defaults on the fields of an inline
section. A JSON default for a collection or struct and individual defaults
inside that same value cannot be combined. The CLI checks tagged literals against the Go
field type and validates fresh defaults before applying any YAML file.
Library callers using `Defaults` on their own types should verify those
types as part of the distribution's configuration tests.

JSON Schema describes the annotated shape in draft-07. Use schema tags such
as `description`, `minLength`, `minimum`, and `maximum` to describe
representable constraints, including bounds for narrow numeric fields.
Go decoding enforces numeric ranges. Validate application rules, including
cross-field rules, in Go. Use a non-byte element type such as `[]int` for
a numeric sequence in the schema, since the reflector maps byte slices
to strings. Each typed extension should test its defaults,
effective YAML round-trip, validation, and schema together. See [examples/custom](examples/custom) for a
working distribution.

## Development

```sh
just check      # go vet + go test -race ./...
just test-e2e   # build and run the e2e suites in NixOS VMs
just fmt
```

`just check` exercises the namespace integration tests without elevated
privileges: the suite re-executes itself inside disposable user and network
namespaces, and skips with an explicit reason where the kernel refuses them.
Built-binary CLI and VM scenario archives live under `test/data/cli`
and `test/data/e2e`. The test-only `harness STATUS [ARG...]` command
checks the tested binary's exit status and exposes both streams to script
assertions.

## Dependencies

Dependencies are added only when harness functionality requires them. The
resolved module set is vendored and `vendor/` is committed: the nix
derivations build from it without a module fetch. A vendored tree in THIS
repository does not propagate to consumers — Go ignores `vendor/` in
dependency modules — so downstream modules still resolve dependencies
normally and must repeat the netlink fork replacement below.

- `git.tatikoma.dev/corpix/testscript` — the execution engine.
- `git.tatikoma.dev/corpix/atlas` — infrastructure primitives; `ns` is built
  on `atlas/net`. The Atlas `go.mod` replaces `github.com/vishvananda/netlink`
  with the corpix fork, and Go module replacements are not inherited by
  consumers: every module that imports testharness repeats
  `replace github.com/vishvananda/netlink => git.tatikoma.dev/corpix/netlink ...`.
- `github.com/urfave/cli/v3` — the CLI layer (`cli` package).
- `go.yaml.in/yaml/v3`, `github.com/creasty/defaults`,
  `github.com/swaggest/jsonschema-go` — typed configuration and schema.
- `github.com/fatih/color`, `github.com/mattn/go-isatty` — terminal labels.
- `golang.org/x/tools` — txtar, the script container format.
