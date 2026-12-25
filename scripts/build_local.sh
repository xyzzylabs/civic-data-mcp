#!/usr/bin/env bash
# Build all commands without replacing the operator's active binaries.
set -euo pipefail
export LC_ALL=C
export CGO_ENABLED=0
export GOWORK=off
export GOPROXY=off
out=${1:-bin/0.29.0}
if [[ -e "$out" || -L "$out" ]]; then
  echo "Choose a new output directory" >&2
  exit 2
fi
# Include all local production Go files and embedded pack definitions.
# No private stores, manifests, tests or Git history enter this digest.
digest=$(
  {
    printf '%s\n' go.mod go.sum
    find cmd internal -type f -name '*.go' ! -name '*_test.go'
    find internal/packs -type f -name '*.json'
  } | sort | while IFS= read -r path; do shasum -a 256 "$path"; done |
    shasum -a 256 | cut -d ' ' -f 1
)
if [[ ! "$digest" =~ ^[0-9a-f]{64}$ ]]; then exit 1; fi
mkdir -p "$(dirname "$out")"
mkdir "$out"
go build -trimpath -ldflags "-X github.com/xyzzylabs/civic-data-mcp/internal/service.SourceDigest=$digest" -o "$out/" ./cmd/...
"$out/civic" version
"$out/civic-data-mcp" -version
