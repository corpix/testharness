set shell := ["bash", "-cu"]
set lazy := true

default: check

# vet, then the full test suite with the race detector
check: vet test

test:
  go test -race ./...

vet:
  go vet ./...

fmt:
  gofmt -l -w .

# build and run the nix checks named *-e2e: the namespace suite in a VM
test-e2e:
  #!/usr/bin/env bash
  set -euo pipefail
  arch="$(nix eval --raw --impure --expr builtins.currentSystem)"
  checks="$(nix eval --raw ".#checks.${arch}" \
    --apply 'checks: builtins.concatStringsSep " " (builtins.filter (name: builtins.match ".*-e2e" name != null) (builtins.attrNames checks))')"
  for name in ${checks}; do
    nix build -L ".#checks.${arch}.${name}"
  done
