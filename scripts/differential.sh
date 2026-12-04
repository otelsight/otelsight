#!/usr/bin/env bash
# Differential test: runs the example pipelines in otelcol-contrib, at the
# Collector release otelsight is built with, and checks that otelsight's
# engine gives the same output (test/differential).
#
#   scripts/differential.sh [work dir]
#
# The release archive is downloaded once into the work dir and checked
# against its published SHA-256. Each case runs until its output files stop
# growing, then the Collector is stopped.
set -euo pipefail

cd "$(dirname "$0")/.."
work="$(realpath -m "${1:-.differential}")"
version="$(sed -n 's/^var Collector = "v\(.*\)"$/\1/p' internal/version/version.go)"
[[ -n "$version" ]] || { echo "no Collector version in internal/version/version.go" >&2; exit 2; }

case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "unsupported architecture $(uname -m)" >&2; exit 2 ;;
esac
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
archive="otelcol-contrib_${version}_${os}_${arch}.tar.gz"
url="https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/v${version}/${archive}"
bin="$work/otelcol-contrib-$version"

mkdir -p "$work"
if [[ ! -x "$bin" ]]; then
  echo "downloading $archive"
  curl -fsSL --retry 3 -o "$work/$archive" "$url"
  want="$(curl -fsSL --retry 3 "$url.sha256" | cut -d' ' -f1)"
  echo "$want  $work/$archive" | sha256sum -c - >/dev/null
  tar -xzf "$work/$archive" -C "$work" otelcol-contrib
  mv "$work/otelcol-contrib" "$bin"
  rm "$work/$archive"
fi

rm -rf "$work/cases"
OTELSIGHT_DIFFERENTIAL=prepare OTELSIGHT_DIFFERENTIAL_DIR="$work/cases" \
  go test ./test/differential -count=1 -run TestDifferential

# size prints the total bytes of a case's output files.
size() { find "$1/out" -type f -printf '%s\n' | awk '{n += $1} END {print n + 0}'; }

for dir in "$work"/cases/*/; do
  dir="${dir%/}"
  "$bin" --config "$dir/config.yaml" >"$dir/collector.log" 2>&1 &
  pid=$!
  # Stable for 3 checks a second apart, after at least 3 seconds; 60 at most.
  last=-1 stable=0
  for ((i = 0; i < 60 && stable < 3; i++)); do
    sleep 1
    if ! kill -0 "$pid" 2>/dev/null; then
      echo "otelcol-contrib exited on ${dir##*/}:" >&2
      cat "$dir/collector.log" >&2
      exit 2
    fi
    now="$(size "$dir")"
    if ((i >= 2 && now == last)); then stable=$((stable + 1)); else stable=0; fi
    last=$now
  done
  kill -TERM "$pid"
  wait "$pid" || true
  echo "${dir##*/}: $(size "$dir") bytes out"
done

OTELSIGHT_DIFFERENTIAL=compare OTELSIGHT_DIFFERENTIAL_DIR="$work/cases" \
  go test ./test/differential -count=1 -run TestDifferential -v
