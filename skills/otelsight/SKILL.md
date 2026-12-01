---
name: otelsight
description: Test OpenTelemetry Collector configs with otelsight. Use when editing a Collector config (processors, filter or transform OTTL, routing, connectors, Helm values for the collector chart), when writing or fixing otelsight.yaml tests or fixtures, or when reading an otelsight diff, lint or PR comment.
---

# Testing Collector configs with otelsight

otelsight replays fixtures (recorded OTLP) through the processors and connectors of a Collector
pipeline, in memory, and checks what comes out. Nothing is sent anywhere. Docs:
https://otelsight.io (every page also as Markdown in `docs/` of the otelsight repository).

## The loop

When you change a Collector config, prove the change before you claim it:

1. `otelsight_lint` (or `otelsight lint --config <cfg> --fixtures '<glob>'`): conditions that
   match nothing or everything, attributes the data does not have, with the semantic convention
   fix (`http.method` vs `http.request.method`).
2. `otelsight_run` (or `otelsight run`): the test file, `otelsight.yaml` by default.
3. `otelsight_diff` with `base: main` (or `otelsight diff --base main`): records, bytes,
   attributes, series and cost per pipeline before and after. Say what changed in numbers.
4. `otelsight_coverage`: which processors, conditions and routes the fixtures never exercise.
   A condition with no matching fixture record is untested: add a fixture, not a skip.

The tools are the MCP server (`otelsight mcp`); the commands are the same with `--format json`.
Exit code 1 is an answer (a test failed, a rule triggered): read the output and fix the config or
the test. Exit code 2 is a usage or config error.

No test file yet? `otelsight init --config collector.yaml` writes one snapshot test per pipeline.

## Writing tests

```yaml
config: collector.yaml
tests:
  - name: drops k8s health checks          # unique, says what the config promises
    pipeline: logs/app                     # where the fixture enters
    input: fixtures/health.otlp.json       # OTLP JSON or compact YAML
    expect:
      count: 0
  - name: keeps checkout errors
    pipeline: logs/app
    data:                                  # compact inline fixture: only the fields that matter
      resource: { service.name: checkout }
      logs:
        - { body: payment failed, severity: ERROR }
        - { body: GET /healthz, attributes: { url.path: /healthz } }
    expect:
      count: 1
      all: 'severity_text == "ERROR"'      # OTTL, in the record's context
      none: 'attributes["url.path"] == "/healthz"'
```

- `count` (an int or `{min, max}`), `all`, `any`, `none` (OTTL conditions, a string or a list),
  `snapshot: golden/x.json` (normalized output, byte for byte; `otelsight run --update` rewrites it,
  then read the golden diff before you keep it).
- Connectors: `output: metrics/counts` checks the pipeline the connector feeds.
- One behaviour per test; name it after the promise ("redacts email"), not the processor.
- Prefer `expect` over a snapshot for what matters; a snapshot catches everything else.

## Fixtures

- Real fixtures come from `otelsight capture` (a `file` exporter's output, sampled, deduplicated,
  redacted) or `otelsight record` (an OTLP receiver). Record what ENTERS the processors:
  `otelsight fanout` writes the overlay that does it without editing the config.
- Hand written: compact YAML (`resource`, `logs` / `spans` / `metrics`); IDs and times are derived.
- **Never put real personal data in a fixture.** Use documentation values (`example.com`,
  `192.0.2.0/24`, `user@example.com`); the PII scan in `lint` is on by default and fails otherwise.

## Rules otelsight keeps

- A processor otelsight cannot build fails with exit 2 and a pointer to adding it; it is never
  skipped. Do not work around it by removing the processor from the config.
- `batch` is a passthrough and deprecated: use the exporter's `sending_queue` batching instead.
- Diff `--fail-on` rules are two-sided (`drop` / `grow`, `cost-up` / `cost-down`, ...); a team's
  rules usually live in `otelsight.settings.yaml`, so leave them out of the call.
