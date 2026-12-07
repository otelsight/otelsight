---
title: "otelsight lint: check fixtures, conditions and PII"
description: "otelsight lint checks OpenTelemetry Collector configs and fixtures: conditions that match nothing, high cardinality attributes and personal data in fixtures."
---
# otelsight lint

`otelsight lint` checks a Collector config and its fixtures: conditions that read attributes your data does not have, high cardinality and personal data.

```
otelsight lint --fixtures <glob> [--config <path>] [--pipeline <id>]... [--max-distinct n] [--strict]
  [--no-pii] [--redact-config policy.yaml] [--format text|json]
```

Lint runs the fixtures through each pipeline and evaluates every record level condition of `filter`
and `transform` processors against the data as it reaches that processor (the pipeline cut just
before it).

| rule | severity | finds |
|---|---|---|
| `pii` | error | a fixture value the redaction rules would still redact: personal or secret data. **On by default**; `--no-pii` turns it off, `--redact-config` adds the team's rules. Documentation values (`example.com`, `192.0.2.0/24`) pass, for fixtures that test redaction |
| `unsupported-processor` | error | a processor otelsight cannot build |
| `ottl-never-matches` | warning | a condition or `where` clause that matches no record reaching it (in a transform, nor what its earlier statements set) |
| `ottl-always-matches` | warning | a filter condition that matches every record: the filter drops everything |
| `unknown-attribute` | warning | a condition reads an attribute no fixture has. For a renamed semantic convention attribute it names the fix: when the condition reads `http.method` and the fixtures carry `http.request.method`, use that; when it reads the new name and the services still send the old one, it says so |
| `fixture-processed` | warning | every fixture record already holds a value one of the pipeline's processors writes (an `attributes` or `resource` insert or upsert, a transform `set` of a literal): the fixtures were likely recorded after the processors, so the tests would not see what they do. Record what enters the processors; see [getting real telemetry](getting-real-telemetry.md) |
| `high-cardinality` | warning | an output attribute with more than `--max-distinct` (default 100) values |
| `ottl-unparsed` | warning | a condition otelsight could not evaluate |

Without `--config`, lint only runs the PII scan: `otelsight lint --fixtures 'fixtures/*'` is a
cheap guard for any repository with fixtures. Exit `1` on an error finding, or on any finding with `--strict`. Conditions on resource or scope
contexts are not evaluated yet.
