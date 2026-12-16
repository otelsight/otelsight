#!/usr/bin/env bash
# Moves every direct Collector core and contrib module to one release and updates
# internal/version. Stable (v1+) modules get their tag on the release's commit: a module
# that leaves the v0 set (contrib v0.167.0 shipped transformprocessor v1.6.0) has no v0 tag.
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

commit_of() { # <module@version>: the commit it was tagged on
  go list -m -json "$1" | jq -er '.Origin.Hash'
}

stable_for() { # <module> <set module@version>: the module's stable release on that commit
  local want v
  want=$(commit_of "$2")
  for v in $(go list -m -versions "$1" | tr ' ' '\n' | tail -n +2 | grep -v -e '^v0\.' -e - | sort -rV); do
    if [[ $(commit_of "$1@$v") == "$want" ]]; then
      echo "$v"
      return
    fi
  done
}

set_of() {
  case $1 in
    go.opentelemetry.io/collector/*) echo go.opentelemetry.io/collector ;;
    *) echo github.com/open-telemetry/opentelemetry-collector-contrib ;;
  esac
}

mapfile -t paths < <(go mod edit -json | jq -r '
  .Require[]
  | select(.Indirect | not)
  | select(.Path | test("^(go\\.opentelemetry\\.io/collector/|github\\.com/open-telemetry/opentelemetry-collector-contrib/)"))
  | .Path')

# Each set's version comes from the first of its modules with a release in the minor.
declare -A set_version=() set_module=()
for path in "${paths[@]}"; do
  set=$(set_of "$path")
  if [[ -z ${set_version[$set]:-} ]]; then
    v=$(version_for "$path")
    if [[ -n $v ]]; then
      set_version[$set]=$v
      set_module[$set]=$path
    fi
  fi
done

mods=()
stable=()
for path in "${paths[@]}"; do
  set=$(set_of "$path")
  v=${set_version[$set]:-}
  if [[ -z $v ]]; then
    echo "collector release $to: $set has no release in ${to%.*}" >&2
    exit 2
  fi
  if ! go list -m -versions "$path" | tr ' ' '\n' | grep -qxF "$v"; then
    s=$(stable_for "$path" "${set_module[$set]}@$v")
    if [[ -z $s ]]; then
      echo "collector release $to: $path has neither $v nor a stable release on its commit" >&2
      exit 2
    fi
    v=$s
    stable+=("$path@$v")
  fi
  mods+=("$path@$v")
done
if [[ ${#mods[@]} -eq 0 ]]; then
  echo "go.mod requires no Collector module" >&2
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
if [[ ${#stable[@]} -gt 0 ]]; then
  printf 'stable modules, on the release commit: %s\n' "${stable[*]}"
fi
