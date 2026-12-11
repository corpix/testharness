# Repository Guidelines

No AI attribution in commits, comments, files, or reports.

## Working method

- Keep this repository a consumer of `git.tatikoma.dev/corpix/testscript`.
  Add harness commands and script fixtures here; make engine changes upstream.
- Commit focused changes with a `<subsystem>: <what changed>` subject.
- Stage explicit paths only. Do not push or rewrite history without a request.

## Environment

- The nix devshell provides `go` and `just`. Run them directly, without nesting
  another `nix develop` command.
- Keep `GOTOOLCHAIN=local` and do not add a `toolchain` line to `go.mod`.
- The local `replace` in `go.mod` points to the sibling testscript checkout.
  Update the dependency and remove that line when using a published release.
- Add dependencies only when required by harness functionality. Do not run
  `go mod tidy` unless requested.

## Commands

Run `just check` before committing. It runs `go vet ./...` and
`go test -race ./...`. Use `just fmt` to format Go files.

## Tests

- Exercise commands through the public `testscript` API and script fixtures.
- Keep tests deterministic and close every `testscript.State` after execution.
