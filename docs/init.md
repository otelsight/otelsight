---
title: "otelsight init: a snapshot test for every pipeline"
description: "otelsight init reads an OpenTelemetry Collector config and writes a snapshot test for every pipeline, so a config has tests in one command."
---
# otelsight init

`otelsight init` writes a snapshot test for every entry pipeline of a Collector config, so an existing config has tests in one command.

```
otelsight init --config <collector.yaml> [-o otelsight.yaml] [--ci github|gitlab] [--force] [--no-run]
```

Init starts a test suite for an existing Collector config in one step:

1. It writes a test file with one snapshot test per pipeline that takes data from a receiver
   (pipelines fed only by connectors are reached through the pipeline upstream of them).
2. Each test carries a small inline [compact fixture](test-file.md#compact-fixtures) for its
   signal: a few typical logs, spans or metrics, with documentation values only. The samples
   are seeded from the config: every resource and record attribute a filter, transform or
   routing condition, an attributes or resource action, or a `spanmetrics` dimension reads gets
   a record that carries it, one per literal it is compared to (`attributes["tenant"] == "acme"`
   gives a record with `tenant: acme`, up to three values), so the starter tests exercise the
   conditions instead of passing every record through.
3. It writes the same samples as `fixtures/<signal>.yaml` next to the test file: what
   [`otelsight diff`](diff.md) and the pull request comment run on. Each starts with
   `# otelsight: synthetic sample`, so every comment notes that the diff ran on made-up data
   until you replace them with [`record`](record.md) or [`capture`](capture.md) output.
4. It writes `otelsight.settings.yaml` in the working directory (run it at the repository root):
   the config, the fixtures, the test file and starter `--fail-on` rules
   (`errors-down>0%`, `series-up>50%`, `cardinality`). A record drop and a removed pipeline
   are left out, so a filter that drops more on purpose or a retired pipeline does not fail (a
   removed pipeline still shows under "Review before merging"); add `drop>N%` or `removed` if
   they should.
   `otelsight diff --base main`, the
   [GitHub Action](action.md) and the [GitLab include](gitlab.md) then need no flags.
5. With `--ci github` it writes `.github/workflows/otelsight.yml`; with `--ci gitlab` it prints
   the include for `.gitlab-ci.yml`.
6. It runs the file with `--update`, so the golden files of the current output exist.

```
$ otelsight init --config otel/collector.yaml
skipped traces/sampled: processor "servicegraph" (type servicegraph) is not supported by otelsight; to add it, see .../docs/adding-a-processor.md
wrote otelsight.yaml: 3 tests
wrote fixtures/logs.yaml
wrote fixtures/metrics.yaml
wrote fixtures/traces.yaml
wrote otelsight.settings.yaml
wrote golden/logs-app.json
wrote golden/metrics.json
wrote golden/traces.json
next: the fixtures are synthetic samples. Replace them with real traffic:
  otelsight record --out-dir <dir>   # an OTLP receiver: point a Collector or an SDK at it
  otelsight capture --input <file exporter output> -o <fixture>
then add expect: checks and review the golden files
```

A pipeline otelsight cannot build is skipped and named on stderr, never silently. An existing test
file stops init unless `--force`; existing fixtures, settings and workflow files are kept (and named)
unless `--force`. `--no-run` skips the golden files.

The snapshots pin what the config does today, so the next config change shows up as a snapshot
diff. Then make the suite yours:

- replace the sample `data:` with records like your services send, or with real ones from
  [`capture`](capture.md) or [`record`](record.md);
- add `expect:` checks for what each pipeline must do (drop health checks, redact emails);
- `otelsight run --update`, and review the golden files before committing them.
