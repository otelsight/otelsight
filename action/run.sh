#!/usr/bin/env bash
# Writes the Markdown report with `otelsight report` (the diff against the
# base, the test files, the PII scan) and sets the `report` and `failed`
# outputs. Never fails itself on a diff or a test failure, so the comment is
# posted first; action.yml fails afterwards.
set -uo pipefail

report="$RUNNER_TEMP/otelsight-report.md"

# A settings file (the settings input, else otelsight.settings.yaml at the
# repository root, found by otelsight itself) fills in every flag not passed.
if [[ -n "${INPUT_SETTINGS:-}" ]]; then
  export OTELSIGHT_SETTINGS="$INPUT_SETTINGS"
fi

# Check the inputs before anything runs: every problem is reported at once,
# with the input that causes it and the fix, in the log and the job summary.
problems=()
problem() { problems+=("$1"); }
exists() { [[ -e "${1%%#*}" ]]; } # a Helm values path may carry #<selector>

if [[ -z "${INPUT_BASE:-}" ]]; then
  problem "no base ref: set the base input or run on pull_request"
elif ! git rev-parse --verify --quiet --end-of-options "${INPUT_BASE}^{commit}" >/dev/null; then
  problem "base: $INPUT_BASE is not a commit in this checkout: check out with fetch-depth: 0 (actions/checkout), so the base is there"
fi
if [[ -n "${INPUT_SETTINGS:-}" ]] && ! exists "$INPUT_SETTINGS"; then
  problem "settings: $INPUT_SETTINGS does not exist (paths are relative to the repository root)"
fi
# config: one per line, each a path (maybe with #<name>) or a glob.
while IFS= read -r file; do
  file="${file#"${file%%[![:space:]]*}"}"
  file="${file%"${file##*[![:space:]]}"}"
  if [[ -z "$file" ]]; then
    continue
  fi
  if [[ "$file" == *[*?[]* ]]; then
    compgen -G "$file" >/dev/null || problem "config: no file matches $file"
  elif ! exists "$file"; then
    problem "config: $file does not exist (paths are relative to the repository root)"
  fi
done <<<"${INPUT_CONFIG:-}"
if [[ -z "${INPUT_CONFIG:-}" && -z "${INPUT_SETTINGS:-}" && ! -e otelsight.settings.yaml ]]; then
  problem "no config: set the config input, or commit an otelsight.settings.yaml (otelsight init --config <collector.yaml> --ci github writes one)"
fi
if [[ -n "${INPUT_FIXTURES:-}" ]] && ! compgen -G "$INPUT_FIXTURES" >/dev/null; then
  problem "fixtures: no file matches $INPUT_FIXTURES"
fi
for input in PII_CHECK SUMMARY; do
  value="INPUT_$input"
  if [[ -n "${!value:-}" && "${!value}" != "true" && "${!value}" != "false" ]]; then
    name="${input,,}"
    problem "${name//_/-}: want true or false, got ${!value}"
  fi
done
for input in COST_PER_GB VOLUME_FACTOR; do
  value="INPUT_$input"
  if [[ -n "${!value:-}" && ! "${!value}" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then
    name="${input,,}"
    problem "${name//_/-}: want a non-negative number, got ${!value}"
  fi
done
if [[ -n "${INPUT_REDACT_CONFIG:-}" ]] && ! exists "$INPUT_REDACT_CONFIG"; then
  problem "redact-config: $INPUT_REDACT_CONFIG does not exist"
fi
while IFS= read -r file; do
  file="${file#"${file%%[![:space:]]*}"}"
  if [[ -n "$file" ]] && ! exists "$file"; then
    problem "test-files: $file does not exist"
  fi
done <<<"${INPUT_TEST_FILES:-}"
if [[ "${INPUT_SUMMARY:-false}" == "true" && -z "${ANTHROPIC_API_KEY:-}" ]]; then
  echo "::warning::summary is true but anthropic-api-key is empty: the comment has no summary" >&2
fi
if ((${#problems[@]} > 0)); then
  {
    echo "### otelsight: the Action inputs need fixing"
    echo
    for p in "${problems[@]}"; do echo "- $p"; done
  } >>"${GITHUB_STEP_SUMMARY:-/dev/null}"
  for p in "${problems[@]}"; do echo "::error::otelsight: $p" >&2; done
  exit 2
fi

args=(report --base "$INPUT_BASE" -o "$report")
add() { [[ -n "$2" ]] && args+=("$1" "$2"); }
while IFS= read -r file; do
  file="${file#"${file%%[![:space:]]*}"}"
  add --config "${file%"${file##*[![:space:]]}"}"
done <<<"${INPUT_CONFIG:-}"
add --fixtures "${INPUT_FIXTURES:-}"
add --fail-on "${INPUT_FAIL_ON:-}"
add --cost-per-gb "${INPUT_COST_PER_GB:-}"
add --volume-factor "${INPUT_VOLUME_FACTOR:-}"
add --monthly-input "${INPUT_MONTHLY_INPUT:-}"
add --exporter-cost "${INPUT_EXPORTER_COSTS:-}"
add --collector-version "${INPUT_COLLECTOR_VERSION:-}"
add --redact-config "${INPUT_REDACT_CONFIG:-}"
IFS=',' read -ra pipelines <<<"${INPUT_PIPELINE:-}"
for p in "${pipelines[@]}"; do
  add --pipeline "${p// /}"
done
while IFS= read -r file; do
  add --test-file "${file#"${file%%[![:space:]]*}"}"
done <<<"${INPUT_TEST_FILES:-}"
if [[ "${INPUT_PII_CHECK:-true}" != "true" ]]; then
  args+=(--pii-check=false)
fi
if [[ "${INPUT_SUMMARY:-false}" == "true" ]]; then
  args+=(--summary)
  add --summary-model "${INPUT_SUMMARY_MODEL:-}"
fi

"$OTELSIGHT" "${args[@]}"
case $? in
  0) failed=false ;;
  1) failed=true ;; # the report says why
  *) exit 2 ;;      # no report: the error is in the log above
esac

cat "$report" >>"$GITHUB_STEP_SUMMARY"
{
  echo "report=$report"
  echo "failed=$failed"
} >>"$GITHUB_OUTPUT"
