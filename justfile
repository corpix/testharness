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
  if [[ "$(go env GOOS)" == linux ]]; then go vet -tags=e2e ./test/e2e; fi

fmt:
  find . -name vendor -prune -o -name '*.go' -print | xargs gofmt -l -w

# build and run every e2e nix check (e2e and e2e-*); extra arguments are
# passed to nix build, e.g. `just test-e2e --rebuild` to rerun past the cache
test-e2e *args:
  #!/usr/bin/env bash
  set -euo pipefail
  system="$(nix config show system)"
  names="$(nix eval --raw ".#checks.${system}" --apply '
      checks:
      builtins.concatStringsSep "\n" (
        builtins.filter (name: builtins.match "e2e(-.*)?" name != null) (builtins.attrNames checks)
      )
    '
  )"
  if [[ -z "$names" ]]; then
    echo "no e2e checks available for ${system}" >&2
    exit 1
  fi
  mapfile -t checks <<< "$names"
  refs=()
  for name in "${checks[@]}"; do
    refs+=(".#checks.${system}.${name}")
  done
  nix build --no-link -L "$@" "${refs[@]}"
