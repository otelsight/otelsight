---
title: "Test file: assertions, OTTL and snapshots"
description: "Reference for otelsight.yaml: fixtures, record counts, OTTL all, any and none conditions, and golden file snapshots for OpenTelemetry Collector pipelines."
---
# Test file reference

Default name `otelsight.yaml`; `otelsight run [path]` takes another. Unknown keys fail with the list of
allowed keys.

```yaml
config: ../collector.yaml          # the Collector config, Helm values or a manifest (see Helm)
set:                               # optional overrides, like otelcol --set
  - processors::filter/health::error_mode=ignore
  - processors.filter/health.error_mode=silent  # dots work too
collector_version: v0.160.0       # optional: the release the config runs on, or a builder manifest
tests:
  - name: unique name               # required
    pipeline: logs/app              # required: where the fixture enters
    input: fixtures/x.otlp.json     # the fixture: OTLP JSON or compact YAML (.yaml)
    data: { logs: [ ... ] }         # or an inline compact fixture (input or data)
    output: metrics/counts          # optional: the pipeline whose output is checked (connectors)
    expect:                         # expect and/or snapshot
      count: 0                      # an int, or {min: 1}, {max: 10}, {min: 1, max: 10}
      all: 'condition'              # every record matches; a string or a list
      any: ['condition', '...']     # at least one record matches each condition
      none: 'condition'             # no record matches
    snapshot: golden/x.json         # normalized output compared byte for byte
```

## Collector version

otelsight runs the components of one Collector release (`otelsight version`). A config that runs on
another one can behave differently: defaults change, processors gain options. Set
`collector_version` to that release, or to the path of the
[builder manifest](https://opentelemetry.io/docs/collector/custom-collector/) of your distribution
(its `dist::otelcol_version`, else its core and contrib component versions), and `run` warns when
the minor version differs. `diff --collector-version` and the Action's `collector-version` add the
same note to the report. To test on that release, use [`otelsight upgrade`](upgrade.md) or
[`otelsight build`](build.md).

## Compact fixtures

Real fixtures come from `capture` or `record`. For small, hand written cases OTLP JSON is noisy, so
a test can carry `data:` inline, or `input:` can name a `.yaml` / `.yml` file in the same shape:

```yaml
data:
  resource: { service.name: checkout }        # every record's resource
  scope: { name: app, version: "1.2" }        # optional
  logs:                                       # exactly one of logs, spans, metrics
    - body: payment failed
      severity: ERROR                         # TRACE ... FATAL; or severity_number: 17
      attributes: { http.response.status_code: 503, user: { tier: gold } }
    - body: GET /healthz
      resource: { k8s.pod.name: checkout-0 }  # merged over the default resource
```

```yaml
spans:
  - { name: POST /pay, kind: server, status: error, duration: 120ms, span_id: 0102030405060708,
      attributes: { http.route: /pay } }
  - { name: SELECT, kind: client, parent_span_id: 0102030405060708, events: [ { name: retry } ] }
metrics:
  - { name: up, value: 1, attributes: { job: api } }                          # gauge by default
  - { name: requests, type: sum, temporality: delta, points: [ { value: 3 }, { value: 4 } ] }
  - name: latency
    type: histogram
    points: [ { count: 3, sum: 0.6, bounds: [0.1, 0.5], buckets: [1, 1, 1] } ]
```

A metric's `attributes` go on every point (a point's own win). Left out fields are derived, so the
same file always gives the same data: record `i` is at `2025-01-01T00:00:00Z` plus `i` seconds
(`time` / `start` take RFC 3339), spans last 1ms, and trace and span IDs are hashes of the record's
position; a span whose `parent_span_id` is another span's joins that span's trace. Attribute values
keep their YAML types (quote `"1.2"` to keep a string). Unknown keys fail, and the
[schema](#editor-support) completes them.

## Conditions

`all`, `any` and `none` are OTTL boolean conditions parsed with `pkg/ottl` and the standard
converters (`IsMatch`, `Concat`, `ParseJSON`, ...). They run per record in the record's context:

| signal | context | examples |
|---|---|---|
| logs | `ottllog` | `severity_number >= SEVERITY_NUMBER_WARN`, `body == "x"`, `attributes["k"] == nil` |
| traces | `ottlspan` | `status.code == STATUS_CODE_ERROR`, `kind == SPAN_KIND_SERVER` |
| metrics | `ottldatapoint` | `metric.name == "http.server.request.count" and value_int > 0` |

`resource.attributes[...]` and `instrumentation_scope.name` work in every context. Paths with a
context prefix (`log.attributes["k"]`, `span.name`) work too.

A condition that does not parse fails the test with exit code 2, naming the test and the condition.
On failure, `run` shows the condition, the count and up to 3 offending records as compact JSON.

## Snapshots

The golden file is the normalized output as indented JSON, a valid fixture itself. A missing golden
file fails unless you pass `--update`. On a mismatch `run` prints a unified diff trimmed to 80
lines; `-v` prints all of it.

Normalization: equal resources and scopes are merged; resources, scopes and attributes are sorted;
records are sorted by time, then content; `observedTimeUnixNano` is dropped
(`--ignore-observed-time=false` keeps it). Values that a component derives from the wall clock are
masked: `logdedup`'s timestamps and its `*_timestamp` attributes become `<masked>`.

## Connectors

When a pipeline exports to a connector (`routing`, `count`, `forward`), otelsight builds the
connector and every pipeline that receives from it. `output:` picks which pipeline's output the
expectations and snapshot read:

```yaml
  - name: logs are counted into metrics
    pipeline: logs/in
    input: fixtures/logs.otlp.json
    output: metrics/logcounts
    expect:
      any: 'metric.name == "app.log.errors" and value_int == 1'
```

### Timed connectors

`spanmetrics` only exports on its flush ticker. otelsight runs it on a fake clock that starts at
2025-01-01T00:00:00Z and, after the fixture, fires its flushes itself: timestamps are that epoch
plus the flush interval, the same on every run. With cumulative temporality (the default) a new
series is exported first as a zero start point and its counts arrive on the next flush, as in the
Collector, so assert counts with `any`:

```yaml
  - name: spans become RED metrics
    pipeline: traces/in
    input: fixtures/spans.otlp.json
    output: metrics/red
    expect:
      any: 'metric.name == "red.calls" and attributes["span.name"] == "GET /api/cart" and value_int == 2'
```

## Editor support

The schema is [`schema/otelsight.schema.json`](https://github.com/otelsight/otelsight/blob/main/schema/otelsight.schema.json). With the YAML language
server (VS Code YAML extension, Neovim `yamlls`, JetBrains), add a modeline to the file:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/otelsight/otelsight/main/schema/otelsight.schema.json
```

or map it for every test file in your editor settings, for VS Code:

```json
{
  "yaml.schemas": {
    "https://raw.githubusercontent.com/otelsight/otelsight/main/schema/otelsight.schema.json": ["otelsight.yaml", "**/otelsight.yaml"]
  }
}
```
