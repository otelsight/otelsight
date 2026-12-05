---
title: "otelsight coverage: which processors your tests exercise"
description: "otelsight coverage reports which processors, OTTL conditions and routes of an OpenTelemetry Collector config your fixtures exercise, and which they never reach."
---
# otelsight coverage

`otelsight coverage` shows which processors, conditions and routes of a Collector config your fixtures exercise, and which they never reach.

```
otelsight coverage --config <path> --fixtures <glob> [--pipeline <id>]... [--format text|json] [--strict]
```

Tests are only as good as the records in the fixtures. `coverage` shows what they exercise:

```
$ otelsight coverage --config collector.yaml --fixtures 'fixtures/*.otlp.json'
logs/app: 56 records in, from 3 fixtures
  memory_limiter               56 -> 56
  filter/health                56 -> 28 (-28)
    attributes["url.path"] == "/healthz"  matches 24 of 56
    severity_number < SEVERITY_NUMBER_INFO and severity_number != SEVERITY_NUMBER...  matches 4 of 56
  transform/severity           28 -> 28
    severity_number >= SEVERITY_NUMBER_ERROR  matches 4 of 28
  redaction/email              28 -> 28

logs/in: 6 records in, from 1 fixtures
  -> logs/default              3 records
  -> logs/payments             3 records

every condition and route is reached by the fixtures
```

- **Per processor**, the records that reach it and leave it, in pipeline order.
- **Per condition** of a `filter` or `transform` (a `where` clause too), how many of the records
  that reach it match, evaluated on the data as it arrives there.
- **Per connector route**, the records each downstream pipeline gets.

A condition that matches no record and a route that gets none are **gaps**: no test can tell
whether they work. Record more traffic (a busier window, another replica), or add a
[compact fixture](test-file.md#compact-fixtures) that reaches them. `--strict` exits 1 on gaps,
for a CI step that keeps coverage complete.
