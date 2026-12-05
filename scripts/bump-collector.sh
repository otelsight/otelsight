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

# Core and contrib each ship patch releases the other may not have (contrib v0.165.1
# runs on core v0.165.0). Each set gets the release itself if it has it, else its
# highest earlier patch of the same minor, as `otelsight build --to` does.
version_for() { # <module>: the version of its set for $to
  go list -m -versions "$1" | tr ' ' '\n' | tail -n +2 |
    awk -v to="$to" -v minor="${to%.*}." -v z="${to##*.}" '
      $0 == to { exact = 1 }
      index($0, minor) == 1 {
        p = substr($0, length(minor) + 1)
        if (p ~ /^[0-9]+$/ && p + 0 < z + 0 && (best == "" || p + 0 > best + 0)) best = p
      }
      END { if (exact) print to; else if (best != "") print minor best }'
}

declare -A set_version=()
mods=()
while read -r path; do
  case $path in
    go.opentelemetry.io/collector/*) set=go.opentelemetry.io/collector ;;
    *) set=github.com/open-telemetry/opentelemetry-collector-contrib ;;
  esac
  if [[ -z ${set_version[$set]:-} ]]; then
    set_version[$set]=$(version_for "$path")
    if [[ -z ${set_version[$set]} ]]; then
      echo "collector release $to: $set has no release in ${to%.*}" >&2
      exit 2
    fi
  fi
  mods+=("$path@${set_version[$set]}")
done < <(go mod edit -json | jq -r '
  .Require[]
  | select(.Indirect | not)
  | select(.Version | startswith("v0."))
  | select(.Path | test("^(go\\.opentelemetry\\.io/collector/|github\\.com/open-telemetry/opentelemetry-collector-contrib/)"))
  | .Path')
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
echo "bumped ${#mods[@]} modules to $to (core ${set_version[go.opentelemetry.io/collector]:-none}, contrib ${set_version[github.com/open-telemetry/opentelemetry-collector-contrib]:-none})"
