#!/usr/bin/env bash
# Build the standalone host. Providers are separate executables, built only
# when named explicitly. No provider discovery occurs during this build.
set -euo pipefail
export CGO_ENABLED=0 GOWORK=off GOPROXY=off
out=${1:-bin/0.57.0/universal}
if (( $# > 0 )); then shift; fi
if [[ -e "$out" || -L "$out" || -z "$out" ]]; then
  echo "Choose a new output directory" >&2
  exit 2
fi
packages=()
for name in "$@"; do
  case "$name" in
    resources|archives|indicators|transportnet|factors|sourcedir|explore|analytics|barcelona|catalonia|spain|discovery|native|planner|diagnostics|evidence|weather|spatial|research|portals) packages+=("./cmd/civic-$name") ;;
    *) echo "Expected resources, archives, indicators, transportnet, factors, sourcedir, explore, analytics, barcelona, catalonia, spain, weather, spatial, research, portals, discovery, native, planner, diagnostics or evidence" >&2; exit 2 ;;
  esac
done
mkdir -p "$(dirname "$out")"
mkdir "$out"
go build -trimpath -o "$out/civic" ./cmd/civic-universal
go build -trimpath -o "$out/civic-data-mcp" ./cmd/civic-universal-mcp
if (( ${#packages[@]} )); then
  mkdir "$out/modules"
  go build -trimpath -o "$out/modules/" "${packages[@]}"
fi
"$out/civic" version
"$out/civic-data-mcp" -version
