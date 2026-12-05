#!/usr/bin/env bash
# Moves every direct Collector core and contrib v0 module to one release and
# updates internal/version; stable (v1) modules follow through go mod tidy.
# Usage: scripts/bump-collector.sh v0.167.0
set -euo pipefail

to=${1:?usage: $0 <collector release, like v0.167.0>}
if [[ ! "$to" =~ ^v0\.[0-9]+\.[0-9]+$ ]]; then
  echo "want a v0.x.y Collector release, got $to" >&2
  exit 2
fi

# Contrib at the release, core at its minor (v0.165): contrib can ship a patch release
# (v0.165.1) that core has no tag for, and Go resolves the minor to core's newest patch.
mapfile -t mods < <(go mod edit -json | jq -r --arg to "$to" --arg minor "${to%.*}" '
  .Require[]
  | select(.Indirect | not)
  | select(.Version | startswith("v0."))
  | select(.Path | test("^(go\\.opentelemetry\\.io/collector/|github\\.com/open-telemetry/opentelemetry-collector-contrib/)"))
  | if (.Path | startswith("go.opentelemetry.io/collector/")) then "\(.Path)@\($minor)" else "\(.Path)@\($to)" end')
if [[ ${#mods[@]} -eq 0 ]]; then
  echo "go.mod requires no v0 Collector module" >&2
  exit 2
fi

go get "${mods[@]}"
go mod tidy
sed -i.bak "s/^var Collector = \".*\"$/var Collector = \"$to\"/" internal/version/version.go
rm internal/version/version.go.bak
# The compatibility statuses name the release; the differential job re-checks them on the bump PR.
sed -i.bak "s/^Statuses are for Collector \*\*v[0-9.]*\*\*/Statuses are for Collector **$to**/" docs/compatibility.md
rm docs/compatibility.md.bak
echo "bumped ${#mods[@]} modules to $to"
