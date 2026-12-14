# testharness

A general-purpose, extensible CLI toolkit for infrastructure testing, built on
top of [`testscript`](https://git.tatikoma.dev/corpix/testscript). The application
API lives in `testharness`, the standard configuration and extension registry
in `testharness/ext`, and the CLI in `testharness/cli`. Each built-in extension
lives in its own package under `ext/`. The `ext` package composes them into an
application registry.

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

## The jq command

`jq` evaluates jq filters over JSON values and returns every result through
the normal capture, so structured assertions compose with `exec`, `grpc`, and
other `jq` commands. Without an explicit source it consumes the captured
stdout the previous command left behind — or the captured stderr under
`--stderr` — and its results become the new captured stdout:

```text
exec ip -j addr show
jq -e 'any(.[]; .ifname == "lo")'

with grpc connect master do
    call example.v1.Master/GetPeer --expect-code NotFound --show-status
    jq --stderr -e '.status.code == "NotFound"'
end

jq -nc '{"interfaces":[{"name":"eth0","mtu":1500}]}'
jq -c '.interfaces[] | select(.name == "eth0")'
```

Options follow the jq command: `-e` (`--exit-status`) asserts the final
result with jq truthiness — false, null, and no result fail, while zero, the
empty string, and empty containers succeed; `-r` (`--raw-output`) writes
strings without JSON encoding; `-c` (`--compact-output`) omits pretty
printing; `-s` (`--slurp`) combines all input values into one array; `-n`
(`--null-input`) evaluates the filter exactly once with null and does not
consume captured output; `-R` (`--raw-input`) reads lines as text, and `-Rs`
reads the whole input as one string; `-f` (`--from-file`) reads the filter
from a file, replacing the positional filter. `--arg NAME VALUE` binds a
string, `--argjson NAME JSON` a JSON value, `--slurpfile NAME FILE` an array
of the file's JSON values, and `--rawfile NAME FILE` the file contents as one
string. Combined short options (`-ne`), `--name=value` for `--from-file`, and
the `--` terminator work as usual.

Input files must be ordinary regular files and are read when the command
starts; named pipes, devices, sockets, and directories are rejected before
being opened, so a special file cannot block the interpreter. `-` names the
captured stdout in the file list, at most one `-` is allowed, and the
process's stdin is never read. Background statements bind their initiation: a
later command that changes captured output, files, or the working directory
does not affect a started `jq`, and `wait` collects its output. `cancel`
interrupts the evaluation itself. Numbers keep their input precision,
including large integers, and `input`/`inputs` consume the remaining values
of the same input sequence the command reads.

Invalid options, filters, and variable bindings are usage errors; unreadable
files, malformed JSON, and evaluation errors are operation failures. Filters
evaluate through [gojq](https://github.com/itchyny/gojq). Known differences
from the jq command: jq modules and process environment access (`env` and
`$ENV` are always empty) are unavailable, as are the `debug`, `stderr`,
`input_filename`, and `$ARGS` built-ins; object keys are sorted on output;
an input error reached through `input` or `inputs` is an ordinary catchable
error, so `try inputs catch .` can swallow a malformed source; raw input
joins consecutive files without a separator; `halt` and `halt_error` codes
are reported in the failure diagnostic rather than normalized the way the
gojq CLI normalizes them.

## The match command's jq mode

The standard toolbox registers a `jq` matching mode for the `match`
command: `case --jq FILTER` compiles the filter when the match statement
runs and evaluates it against the matched value as its complete JSON input
— objects, arrays, strings, numbers with their input precision, booleans,
and null. Exactly one boolean result decides the branch: true matches,
false does not, and no result, more than one result, a non-boolean result,
malformed input, and runtime errors are operation failures located at the
pattern. A malformed filter is a usage failure naming the pattern, in
unselected branches too. The filter runs through gojq with no variables,
no input functions, no modules, and no environment access, and it honors
the invocation's context:

```text
with grpc connect master do
    call example.v1.Service/GetState
    capture RESPONSE

    match $RESPONSE do
        case --jq '.state == "ready"' do
            call example.v1.Service/GetDetails
        end

        case --jq '.state == "failed"' do
            exec false
        end

        default do
            echo initializing
        end
    end
end
```

The mode mixes freely with the built-in `--glob`, `--regexp`, and `--exact`
modes: the first matching case in source order executes, and a jq predicate
of an unselected case compiles but never evaluates.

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
engine is materialized, and freezes afterwards. The registry also carries
matchers for the `match` command: `RegisterMatcher` (and its `Must*`,
`Unregister*`, `MatcherNames`, and `Matchers` forms) adds matching modes
scripts select as `case --NAME` options, assembled into `match` when the
engine materializes — the standard toolbox registers `jq.Matcher` this
way, and a distribution may add its own. Script commands use the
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

| Command | What runs |
| --- | --- |
| `just test` | `go test -race ./...` runs unit, Go API, and host CLI tests. `cmd/testharness` builds an ordinary CLI binary once for its process tests. |
| `just vet` | Vets the Go packages. On Linux it also type-checks `test/e2e` with the `e2e` tag without running it. |
| `just check` | Runs `just vet` and `just test`. |
| `just test-e2e` | Nix builds the packaged CLI and the Linux test runner with the `e2e` tag. The NixOS VM runs that test binary against the packaged CLI. Pass `--rebuild` to rerun a cached VM check. |
| `nix build` | Builds the packaged CLI. Use `nix flake check` to run the flake checks, which currently consist of the VM suite on Linux. |
| `just fmt` | Formats Go sources outside the vendor tree. |

Running `just` with no arguments invokes `just check`. Linux namespace tests
in the Go suite use disposable user and network
namespaces. They report a skip when the kernel refuses them. The VM tests use
real named namespaces created with `iproute2` and fail if a prerequisite is
missing.

Host CLI driver archives live in `test/data/cli`. VM-only archives are grouped
by feature under `test/data/e2e`. Standalone gRPC archives in `test/data/grpc`
run through the Go API and through the packaged CLI in the VM. The
`test/data/grpc/api` fixtures use Go-only test commands.

A driver archive uses `self STATUS [ARG...]` to invoke the tested CLI and
assert its exit status and streams. A standalone archive is the script
passed directly to the API or CLI.

## Native gRPC

The standard toolbox includes a dynamic gRPC client. It uses server reflection
by default and also accepts a binary descriptor set or protobuf source files.
No generated client or external gRPC tool is needed.

```text
with grpc connect master do
    call example.v1.Master/GetState
    stdout '"ready":true'
    list
    describe example.v1.Master

    with stream example.v1.Master/Watch do
        send --data '{"filter":"network"}'
        close-send
        recv
        stdout '"type":"created"'
        finish
    end
end
```

A named connection uses `grpc connect TARGET &conn` and passes `*conn` to
`grpc call`, `grpc stream`, `grpc list`, or `grpc describe`. Named streams
likewise pass their reference to `grpc send`, `grpc recv`, `grpc close-send`,
and `grpc finish`. Unary calls, sends and receives can run in the background.
Use `wait *name` to collect their output. Use `cancel *name` and then
`wait *name` to release a named connection or abandon a named stream.

`grpc connect` accepts native grpc-go targets, including TCP, DNS, Unix sockets
and Linux abstract sockets. The channel is lazy by default. A positive
`--connect-timeout` waits for initial transport readiness. `--timeout`
sets the RPC deadline and bounds the full lifetime of a streaming RPC.
`--wait-for-ready` allows an RPC to wait for a usable transport. TLS with
certificate and hostname verification is the default. Use `--cacert` for
a custom trust pool, `--cert` and `--key` for client authentication, and
`--authority` to override authority. `--insecure` keeps TLS and disables
verification, while `--plaintext` selects an unencrypted connection.

Put shared settings in `testharness.yaml`:

```yaml
grpc:
  defaults:
    timeout: 10s
    max-recv-message-size: 4194304
  endpoints:
    master:
      target: unix:///run/master.sock
      plaintext: true
      protoset: descriptors/master.pb
    api.example.com:443:
      cacert: certs/ca.pem
      cert: certs/client.pem
      key: certs/client.key
      timeout: 30s
```

An endpoint key is an exact match and also becomes the target when `target`
is absent. The defaults, endpoint settings, connect flags, and applicable RPC
flags apply in that order. Explicit booleans such as `--plaintext=false` and
empty paths such as `--cacert=` can clear inherited settings. Zero for either
message-size limit restores grpc-go's native default. Use `--reflection` to
replace local descriptors, or use repeated `--proto FILE` and
`--import-path DIR` to compile source files. Paths in YAML are relative to the
configuration directory. Script file flags are relative to the script's
current working directory. Targets retain native gRPC semantics.

Response messages are protobuf JSON on stdout. `--expect-code` asserts an
RPC's terminal status, and `--show-status` on `call` or `finish` writes
headers, trailers and status details as JSON on stderr. A write and a read
can run concurrently. Canceling an active background send or receive
interrupts the entire stream. `finish` verifies terminal status and
preserves the next unread response for a subsequent `recv` if one is
available. Finish a named stream before collecting it with `wait`.
Status assertions reject known local errors and use native trailer evidence
for non-OK statuses. grpc-go cannot always distinguish a peer-generated
status from a library error that races with trailers.

Outgoing metadata uses `--header KEY:VALUE`. Higher layers replace values
for keys they supply. Use `--clear-header KEY` or `--clear-headers` to
remove inherited values. The testscript transcript can show expanded command
arguments in errors. Use programmatic per-RPC credentials to keep credentials out of script
arguments. For a registered extension, wrap typed options with
`ext.GRPCOptions` or `ext.NSOptions` before passing them to
`App.Extensions().Override`.

A client opened inside Linux `ns` retains that namespace for socket creation
and reconnects after the block returns. Isolated DNS resolves A and AAAA
records through namespace-bound sockets. A target such as
`dns://10.0.0.53/service.example:443` selects a literal nameserver.
The isolated path uses the process's resolver files and has no built-in
SRV, DNS service-config, or environment proxy support. Outside isolation
grpc-go's native resolver and proxy behavior applies.

Use local descriptors if the server allows only one concurrent HTTP/2 stream
and a streaming RPC needs to discover an uncached `Any` or extension type.
Reflection type discovery uses the same channel as the RPC.
