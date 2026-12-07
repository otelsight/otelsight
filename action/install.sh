#!/usr/bin/env bash
# Puts a otelsight binary on disk and prints its path as the `path` output.
# A downloaded release is verified before use: its archive against the
# release's checksums.txt (always), and its build provenance with
# `gh attestation verify` (unless INPUT_VERIFY_PROVENANCE is false).
set -euo pipefail

if [[ -n "${INPUT_BINARY:-}" ]]; then
  echo "path=$(realpath "$INPUT_BINARY")" >>"$GITHUB_OUTPUT"
  exit 0
fi

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "::error::unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

repo="${OTELSIGHT_REPO:-otelsight/otelsight}"
# One directory per install: two steps of a job may ask for different versions.
dir=$(mktemp -d "$RUNNER_TEMP/otelsight-bin.XXXXXX")
tag=()
if [[ "${INPUT_VERSION:-latest}" != "latest" ]]; then
  tag=("v${INPUT_VERSION#v}") # with or without the v, like the GitLab include
fi
gh release download "${tag[@]}" --repo "$repo" --dir "$dir" --clobber \
  --pattern "otelsight_*_${os}_${arch}.tar.gz" --pattern checksums.txt

archive=$(cd "$dir" && ls otelsight_*_"${os}_${arch}".tar.gz)
want=$(awk -v f="$archive" '$2 == f {print $1}' "$dir/checksums.txt")
if command -v sha256sum >/dev/null; then
  got=$(sha256sum "$dir/$archive" | awk '{print $1}')
else
  got=$(shasum -a 256 "$dir/$archive" | awk '{print $1}')
fi
if [[ -z "$want" || "$want" != "$got" ]]; then
  echo "::error::$archive does not match checksums.txt (want ${want:-none}, got $got)" >&2
  exit 1
fi
echo "verified $archive against checksums.txt"

if [[ "${INPUT_VERIFY_PROVENANCE:-true}" == "true" ]]; then
  gh attestation verify "$dir/$archive" --repo "$repo" >/dev/null
  echo "verified the build provenance of $archive"
fi

tar -xzf "$dir/$archive" -C "$dir" otelsight
"$dir/otelsight" version
echo "path=$dir/otelsight" >>"$GITHUB_OUTPUT"
