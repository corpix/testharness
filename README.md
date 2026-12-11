# testharness

A general-purpose, extensible CLI toolkit for infrastructure testing, built on
top of [`testscript`](https://git.tatikoma.dev/corpix/testscript). Testharness
is an additive layer: the engine stays the sole script execution machinery,
and this repository adds the host around it — the `testharness` CLI, the
public application and extension API, and the standard commands.

## Usage

```sh
go build ./cmd/testharness
./testharness run testdata/hello.txtar
./testharness run --help
./testharness --help
```

`run` executes one script: a txtar archive whose comment is the program and
whose files are fixtures extracted into the working directory. The format is
the same regardless of the file's extension; `.txtar` is the canonical one.

```sh
testharness run [-v] [-C dir] [-work] [-netns-dir dir] script
```

Streams are separated: transcripts go to stdout, diagnostics to stderr. A
passing script prints only its section headers (`#` lines) unless `-v` asks
for the transcript; a script without sections prints everything. A bare
invocation shows the help. Exit status is `0` when the script passes (a clean
`stop` included), `2` when the invocation is wrong and nothing executed,
`128` plus the signal number when SIGINT or SIGTERM interrupts the run, and
`1` for every other failure — script failures, panics, and failed teardown
included. The first signal cancels the run; a second signal kills the
process.

## Scripts

Scripts are testscript programs: sequential commands with per-command outcome
checking, `!`/`?` expectations, conditions, `do`/`end` blocks, scopes with
cleanup, named background operations with `wait` and `cancel`, and classified
failures. The language reference lives in the engine's
[doc.go](../testscript/doc.go).

```txtar -- testdata/hello.txtar
# hello world: the smallest useful script

echo 'hello, world'
stdout '^hello, world$'
```

## The ns command

`ns` runs a command or a block inside an existing, named Linux network
namespace, resolved below the namespace directory (`/run/netns` by default,
`-netns-dir` or `NetNSDir` to change):

```
ns example exec ip addr show

ns example do
    exec ip link show
    exec ip route show
end
```

The nested invocation runs on the calling goroutine with its thread locked, so
commands, foreground tasks, block bodies and scope cleanups all execute inside
the namespace on one operating thread. The original namespace is restored on
return, failure, cancellation, and panic; a restoration failure is terminal.
Background statements bind their initiation: a subprocess started by `exec`
inherits the namespace, while a task that runs in its own goroutine does not
and must capture and enter the namespace itself. See the
[ns package documentation](ext/ns/ns.go) for the full contract.

## Building a distribution

The standard CLI is a thin main over the public application, and a custom
distribution is built the same way: register script commands, conditions and
CLI subcommands, then hand the process over.

```go
package main

import (
	"example.org/custom/extensions"

	"git.tatikoma.dev/corpix/testharness"
)

func main() {
	app := testharness.New()

	app.RegisterCommands(extensions.Commands())
	app.RegisterSubcommands(extensions.Subcommands())

	app.Main()
}
```

Script commands are plain engine commands; CLI subcommands are urfave/cli
commands. The engine is reachable through `app.Engine()`, and scripts can be
executed without a process around them through `app.RunScript`. See
[examples/custom](examples/custom) for a working distribution.

## Development

```sh
just check      # go vet + go test -race ./...
just test-e2e   # build and run the e2e suites in NixOS VMs
just fmt
```

`just check` exercises the namespace integration tests without elevated
privileges: the suite re-executes itself inside disposable user and network
namespaces, and skips with an explicit reason where the kernel refuses them.

## Dependencies

Dependencies are added only when harness functionality requires them:

- `git.tatikoma.dev/corpix/testscript` — the execution engine.
- `git.tatikoma.dev/corpix/atlas` — infrastructure primitives; `ns` is built
  on `atlas/net`. The Atlas `go.mod` replaces `github.com/vishvananda/netlink`
  with the corpix fork, and Go module replacements are not inherited by
  consumers: every module that imports testharness repeats
  `replace github.com/vishvananda/netlink => git.tatikoma.dev/corpix/netlink ...`.
- `github.com/urfave/cli/v3` — the CLI layer.
- `golang.org/x/tools` — txtar, the script container format.
