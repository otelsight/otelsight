# Test file reference

Default name `pipetest.yaml`; `pipetest run [path]` takes another. Unknown keys fail with the list of
allowed keys.

```yaml
config: ../collector.yaml          # the Collector config, relative to this file
set:                               # optional overrides, like otelcol --set
  - processors::filter/health::error_mode=ignore
  - processors.filter/health.error_mode=silent  # dots work too
tests:
  - name: unique name               # required
    pipeline: logs/app              # required: where the fixture enters
    input: fixtures/x.otlp.json     # required: the fixture
    output: metrics/counts          # optional: the pipeline whose output is checked (connectors)
    expect:                         # expect and/or snapshot
      count: 0                      # an int, or {min: 1}, {max: 10}, {min: 1, max: 10}
      all: 'condition'              # every record matches; a string or a list
      any: ['condition', '...']     # at least one record matches each condition
      none: 'condition'             # no record matches
    snapshot: golden/x.json         # normalized output compared byte for byte
```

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

When a pipeline exports to a connector (`routing`, `count`, `forward`), pipetest builds the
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

`spanmetrics` only exports on its flush ticker. pipetest runs it on a fake clock that starts at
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

The schema is [`schema/pipetest.schema.json`](../schema/pipetest.schema.json). With the YAML language
server (VS Code YAML extension, Neovim `yamlls`, JetBrains), add a modeline to the file:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/paulojmdias/pipetest/main/schema/pipetest.schema.json
```

or map it for every test file in your editor settings, for VS Code:

```json
{
  "yaml.schemas": {
    "https://raw.githubusercontent.com/paulojmdias/pipetest/main/schema/pipetest.schema.json": ["pipetest.yaml", "**/pipetest.yaml"]
  }
}
```
