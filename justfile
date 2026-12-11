set shell := ["bash", "-cu"]
set lazy := true

default: check

# vet the suite and the e2e-tagged files, then the full test suite with the
# race detector
check: vet test

test:
  go test -race ./...

vet:
  go vet ./...
  go vet -tags=e2e ./test/...

fmt:
  find . -name vendor -prune -o -name '*.go' -print | xargs gofmt -l -w

# build and run every e2e nix check (e2e and e2e-*); extra arguments are
# passed to nix build, e.g. `just test-e2e --rebuild` to rerun past the cache
test-e2e *args:
  #!/usr/bin/env bash
  set -euo pipefail
  system="$(nix config show system)"
  mapfile -t names < <(
    nix eval --raw ".#checks.${system}" --apply '
      checks:
      builtins.concatStringsSep "\n" (
        builtins.filter (name: builtins.match "e2e(-.*)?" name != null) (builtins.attrNames checks)
      )
    '
  )
  if (( ${#names[@]} == 0 )); then
    echo "no e2e checks available for ${system}" >&2
    exit 1
  fi
  refs=()
  for name in "${names[@]}"; do
    refs+=(".#checks.${system}.${name}")
  done
  nix build --no-link -L "$@" "${refs[@]}"
