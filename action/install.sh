#!/usr/bin/env bash
# Puts a pipetest binary on disk and prints its path as the `path` output.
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

dir="$RUNNER_TEMP/pipetest-bin"
mkdir -p "$dir"
tag=()
if [[ "${INPUT_VERSION:-latest}" != "latest" ]]; then
  tag=("$INPUT_VERSION")
fi
gh release download "${tag[@]}" --repo paulojmdias/pipetest \
  --pattern "pipetest_*_${os}_${arch}.tar.gz" --dir "$dir" --clobber
tar -xzf "$dir"/pipetest_*_"${os}_${arch}".tar.gz -C "$dir" pipetest
"$dir/pipetest" version
echo "path=$dir/pipetest" >>"$GITHUB_OUTPUT"
