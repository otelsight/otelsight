---
title: "Getting started: test a Collector config in CI"
description: "Save OTLP fixtures, write your first otelsight test for an OpenTelemetry Collector pipeline, and get a diff with its monthly cost on every pull request."
---
# Getting started

[Install otelsight](install.md) first (Homebrew, a container image, Linux packages or Go).

## 1. Save some telemetry as fixtures

A fixture is OTLP JSON as the `file` exporter writes it with `format: json`: one
`ExportLogsServiceRequest`, `ExportTracesServiceRequest` or `ExportMetricsServiceRequest` per line.
A single pretty-printed object also works. otelsight detects the signal from the JSON
(`resourceLogs`, `resourceSpans`, `resourceMetrics`).

Collect real data with a temporary `file` exporter (see [capture](capture.md)), then clean it:

```sh
otelsight capture --input otel-out.jsonl --samples 50 --dedup -o fixtures/app.otlp.json
```

## 2. Write a test file

`otelsight.yaml`, next to your Collector config or anywhere else (paths are relative to it):

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/otelsight/otelsight/main/schema/otelsight.schema.json
config: collector.yaml
tests:
  - name: drops k8s health checks
    pipeline: logs/app
    input: fixtures/health.otlp.json
    expect:
      count: 0

  - name: redacts email
    pipeline: logs/app
    input: fixtures/app.otlp.json
    expect:
      count: { min: 1 }
      none: 'IsMatch(attributes["user.email"], "@")'

  - name: span status mapping is stable
    pipeline: traces
    input: fixtures/checkout.otlp.json
    snapshot: golden/checkout.json
```

See [the test file reference](test-file.md).

## 3. Run it

```sh
otelsight run            # reads ./otelsight.yaml
otelsight run --update   # writes the golden files
otelsight run            # passes, byte for byte
```

Exit codes: `0` all tests pass, `1` a test failed, `2` a usage, config or setup error (for example an
unsupported processor or an OTTL parse error).

`--format junit` writes JUnit XML to stdout for CI test reporters; `--format json` is for scripts.

## 4. Gate pull requests

Add [the GitHub Action](action.md): it diffs the PR's config against its base on your fixtures,
runs your test files, and keeps one PR comment up to date.

## How it works

otelsight loads the Collector config with the upstream `confmap` packages (`${env:VAR}` expansion and
`--set` overrides work like `otelcol`), takes the named pipeline's processors in order, unmarshals
each into its factory's default config, calls `Validate()`, and creates it with no-op telemetry.
Connectors in the pipeline's exporters are built too, with the pipelines they feed. Each fixture line
is one `Consume*` call, in order; then every component shuts down in reverse order and the output of
each pipeline is normalized: resources, scopes, records and attributes sorted by stable keys, so
snapshots and diffs never flap.

`memory_limiter` and the deprecated `batch` processor change timing, not content: in test mode their
config is validated and they are replaced by a passthrough, with one info line. Batch in the exporter
instead (`sending_queue: {batch: {}}`); otelsight replaces exporters, so that never affects a test.

The examples: [`examples/basic`](https://github.com/otelsight/otelsight/tree/main/examples/basic) (logs and traces) and
[`examples/connectors`](https://github.com/otelsight/otelsight/tree/main/examples/connectors) (routing, count and metrics).
