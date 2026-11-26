#!/usr/bin/env bash
# Runs pipetest diff (and the test files), writes one Markdown report, and
# sets the `report` and `failed` outputs. Never fails itself on a diff or a
# test failure, so the comment is posted first; action.yml fails afterwards.
set -uo pipefail

report="$RUNNER_TEMP/pipetest-report.md"
failed=false

# A settings file (the settings input, else pipetest.settings.yaml at the
# repository root, found by pipetest itself) fills in every flag not passed.
if [[ -n "${INPUT_SETTINGS:-}" ]]; then
  export PIPETEST_SETTINGS="$INPUT_SETTINGS"
fi

args=(diff --base "$INPUT_BASE" --format markdown)
if [[ -n "${INPUT_CONFIG:-}" ]]; then
  args+=(--config "$INPUT_CONFIG")
fi
if [[ -n "${INPUT_FIXTURES:-}" ]]; then
  args+=(--fixtures "$INPUT_FIXTURES")
fi
if [[ -n "$INPUT_FAIL_ON" ]]; then
  args+=(--fail-on "$INPUT_FAIL_ON")
fi
if [[ -n "${INPUT_COST_PER_GB:-}" ]]; then
  args+=(--cost-per-gb "$INPUT_COST_PER_GB")
fi
if [[ -n "${INPUT_VOLUME_FACTOR:-}" ]]; then
  args+=(--volume-factor "$INPUT_VOLUME_FACTOR")
fi
if [[ -n "${INPUT_MONTHLY_INPUT:-}" ]]; then
  args+=(--monthly-input "$INPUT_MONTHLY_INPUT")
fi
if [[ -n "${INPUT_EXPORTER_COSTS:-}" ]]; then
  args+=(--exporter-cost "$INPUT_EXPORTER_COSTS")
fi
if [[ -n "${INPUT_COLLECTOR_VERSION:-}" ]]; then
  args+=(--collector-version "$INPUT_COLLECTOR_VERSION")
fi
IFS=',' read -ra pipelines <<<"$INPUT_PIPELINE"
for p in "${pipelines[@]}"; do
  p="${p// /}"
  [[ -n "$p" ]] && args+=(--pipeline "$p")
done

if [[ -z "$INPUT_BASE" ]]; then
  echo "::error::no base ref: set the base input or run on pull_request" >&2
  exit 2
fi

"$PIPETEST" "${args[@]}" >"$report" 2>"$RUNNER_TEMP/pipetest-diff.err"
code=$?
cat "$RUNNER_TEMP/pipetest-diff.err" >&2
case $code in
  0) ;;
  1) failed=true ;; # the report lists the triggered rules itself
  *)
    {
      echo "<!-- pipetest-diff -->"
      echo "### pipetest diff"
      echo
      echo "pipetest diff failed (exit $code):"
      echo
      echo '```text'
      cat "$RUNNER_TEMP/pipetest-diff.err"
      echo '```'
    } >"$report"
    failed=true
    ;;
esac

heading=false
while IFS= read -r file; do
  file="${file#"${file%%[![:space:]]*}"}"
  [[ -z "$file" ]] && continue
  if [[ $heading == false ]]; then
    printf '\n#### Tests\n' >>"$report"
    heading=true
  fi
  out=$("$PIPETEST" run "$file" 2>&1)
  rc=$?
  summary=$(tail -n 1 <<<"$out")
  icon=":white_check_mark:"
  if [[ $rc -ne 0 ]]; then
    icon=":x:"
    failed=true
  fi
  {
    echo
    echo "<details><summary>${icon} <b>${file}</b>: ${summary}</summary>"
    echo
    echo '```text'
    echo "$out"
    echo '```'
    echo
    echo "</details>"
  } >>"$report"
done <<<"$INPUT_TEST_FILES"

if [[ "${INPUT_PII_CHECK:-true}" == "true" ]]; then
  pii=(lint)
  if [[ -n "${INPUT_FIXTURES:-}" ]]; then
    pii+=(--fixtures "$INPUT_FIXTURES")
  fi
  if [[ -n "${INPUT_REDACT_CONFIG:-}" ]]; then
    pii+=(--redact-config "$INPUT_REDACT_CONFIG")
  fi
  out=$("$PIPETEST" "${pii[@]}" 2>&1)
  rc=$?
  if [[ $rc -eq 0 ]]; then
    printf '\n#### PII\n\n:white_check_mark: No personal or secret data found in the fixtures.\n' >>"$report"
  else
    failed=true
    {
      printf '\n#### PII\n\n> [!CAUTION]\n> The fixtures hold values that look like personal or secret data. Redact them with `pipetest capture`, or use documentation values (example.com, 192.0.2.0/24) for test data.\n\n'
      echo '```text'
      echo "$out"
      echo '```'
    } >>"$report"
  fi
fi

# Keep the footer last: move it below the test results.
pattern='^<sub>.*This comment is updated on every push.</sub>$'
footer=$(grep "$pattern" "$report" || true)
if [[ -n "$footer" ]]; then
  grep -v "$pattern" "$report" >"$report.tmp" && mv "$report.tmp" "$report"
  printf '\n%s\n' "$footer" >>"$report"
fi

cat "$report" >>"$GITHUB_STEP_SUMMARY"
{
  echo "report=$report"
  echo "failed=$failed"
} >>"$GITHUB_OUTPUT"
