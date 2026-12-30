#!/usr/bin/env bash
# Build all commands without replacing the operator's active binaries.
set -euo pipefail
export LC_ALL=C
export CGO_ENABLED=0
export GOWORK=off
export GOPROXY=off
out=${1:-bin/0.57.0}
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
    find internal/stdio -type f -name '*.html'
    find internal/packs internal/history internal/eventsource -type f -name '*.json'
  } | sort | while IFS= read -r path; do shasum -a 256 "$path"; done |
    shasum -a 256 | cut -d ' ' -f 1
)
if [[ ! "$digest" =~ ^[0-9a-f]{64}$ ]]; then exit 1; fi
mkdir -p "$(dirname "$out")"
mkdir "$out"
commands=()
for dir in ./cmd/*; do
  case "$dir" in
    ./cmd/civic-resources|./cmd/civic-archives|./cmd/civic-sourcedir|./cmd/civic-factors|./cmd/civic-indicators|./cmd/civic-transportnet|./cmd/civic-analytics|./cmd/civic-explore|./cmd/civic-universal|./cmd/civic-universal-mcp|./cmd/civic-barcelona|./cmd/civic-catalonia|./cmd/civic-spain|./cmd/civic-discovery|./cmd/civic-native|./cmd/civic-planner|./cmd/civic-diagnostics|./cmd/civic-evidence|./cmd/civic-weather|./cmd/civic-spatial|./cmd/civic-portals|./cmd/civic-research) continue ;;
  esac
  [[ -f "$dir/main.go" ]] && commands+=("$dir")
done
go build -trimpath -ldflags "-X github.com/xyzzylabs/civic-data-mcp/internal/service.SourceDigest=$digest" -o "$out/" "${commands[@]}"
"$out/civic" version
"$out/civic-data-mcp" -version
bash scripts/build_universal.sh "$out/universal" barcelona catalonia spain spatial weather portals research discovery native planner diagnostics evidence explore analytics indicators transportnet factors sourcedir archives resources
# Ship the reviewed metadata separately. Building never activates a pack.
mkdir -p "$out/universal/packs/catalonia"
cp internal/packs/barcelona.json "$out/universal/packs/"
cp internal/packs/catalonia/*.json "$out/universal/packs/catalonia/"
