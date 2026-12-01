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

if [[ -z "$INPUT_BASE" ]]; then
  echo "::error::no base ref: set the base input or run on pull_request" >&2
  exit 2
fi

args=(report --base "$INPUT_BASE" -o "$report")
add() { [[ -n "$2" ]] && args+=("$1" "$2"); }
add --config "${INPUT_CONFIG:-}"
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
