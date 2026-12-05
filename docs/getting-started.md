---
title: "Getting started in 5 minutes"
description: "See otelsight catch two OpenTelemetry Collector config regressions, then wire it into your own repository's pull requests with one command."
---
# Getting started

Five minutes, in three steps: see what otelsight reports, set it up on your config, open a pull request.

## 1. See it catch a regression (1 minute)

[Install otelsight](install.md) (Homebrew, a container image, Linux packages or Go), then run the
demo in [`examples/regressions`](https://github.com/otelsight/otelsight/tree/main/examples/regressions):

```sh
git clone https://github.com/otelsight/otelsight && cd otelsight/examples/regressions
otelsight diff --base-config base.yaml --config error-drop/collector.yaml \
  --fixtures fixtures/checkout.otlp.json --fail-on 'errors-down>0%'
```

The head config adds a filter condition that also matches database spans, so every failed query is
dropped. Exit 1, and the report says so first:

```
review before merging:
  - Errors lost in metrics/red: error data points 4 -> 0
  - Errors lost in traces: error spans 3 -> 0
```

Add `--format markdown` for the pull request comment. The second case, `cardinality/`, adds `user.id`
to the `spanmetrics` dimensions: series out go from 6 to 124.

## 2. Set it up on your config (2 minutes)

At the root of the repository that holds your Collector config:

```sh
otelsight init --config otel/collector.yaml --ci github   # or --ci gitlab
```

It writes:

| File | What it is |
|---|---|
| `otelsight.yaml` | one snapshot test per pipeline, with its golden files under `golden/` |
| `fixtures/<signal>.yaml` | synthetic sample telemetry the diff runs on, marked as such: a few typical records, to replace with yours |
| `otelsight.settings.yaml` | the config, the fixtures, the test file and starter rules: `errors-down>0%`, `series-up>50%`, `cardinality`, `removed` |
| `.github/workflows/otelsight.yml` | the workflow: diff against the PR's base, run the tests, keep one comment |

With `--ci gitlab` it prints the include for `.gitlab-ci.yml` instead (see [GitLab](gitlab.md)).
Existing files are kept unless `--force`.

`otelsight diff --base main` now needs no other flag: the settings file has the rest.

## 3. Open a pull request (2 minutes)

Commit the files, change something in the config on a branch and open a pull request. The comment
leads with the regressions to review: error spans, logs or data points lost, a pipeline removed,
personal data newly exposed, high cardinality, attributes removed. A change within bounds, like a
filter that drops more on purpose, shows in the table without a warning. A triggered rule fails the
check.

## Make the fixtures yours

The samples are generic, and until they are replaced every comment carries a note saying the diff
ran on synthetic data. The closer the fixtures are to what your services send, the more the diff
catches:

- [`otelsight record`](record.md) receives OTLP from your services or a gateway's fan-out for a few
  minutes, redacts it and writes fixtures with their measured volume;
- [`otelsight capture`](capture.md) cleans a file the `file` exporter wrote;
- [the test file reference](test-file.md) covers `expect:` checks (counts, OTTL conditions) beyond
  snapshots.

`record` and `capture` end by printing the `otelsight diff` command to run next.

## What it runs, and what it simulates

otelsight builds each pipeline's processors and connectors in memory from the Collector's own
factories, at the release it was built with, and replays the fixtures through them. Receivers and
exporters are not run, `memory_limiter` and `batch` are passthroughs, and connectors that flush on a
timer run on a fake clock. Every comment names these. See [Overview](overview.md#what-otelsight-runs-and-what-it-simulates)
and the [compatibility matrix](compatibility.md).

Exit codes: `0` ok, `1` a test failed or a `--fail-on` rule triggered, `2` a usage, config or setup
error (for example an unsupported processor).
