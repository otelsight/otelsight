---
title: "GitHub Action: test Collector configs on PRs"
description: "The otelsight GitHub Action tests OpenTelemetry Collector config changes on every pull request and keeps one comment with the diff, tests and monthly cost."
---
# GitHub Action

`action.yml` is a composite action. On a pull request it:

1. checks the inputs before anything runs: a missing config, settings, redaction policy or test
   file, a fixtures glob that matches nothing, a boolean that is not `true`/`false`, a price that is
   not a number, no base ref, or no config at all (it points at `otelsight init`). Every problem is
   listed at once as an `::error::` annotation and in the job summary, and the step stops with exit 2;
2. downloads the otelsight release binary (or uses `binary:`);
3. writes the report with `otelsight report`: the diff of `config` between the PR base and head on
   `fixtures`, a collapsed result block per file of `test-files`, and the PII scan;
4. posts it with `otelsight comment github`. With the default `behavior: update` it edits the comment
   that starts with `<!-- otelsight-diff -->`, so a PR never gets a second one. A report longer
   than GitHub's 65,536 characters is cut, with a note; the `report` output has all of it;
5. fails the step if a `fail-on` rule triggered or a test failed (after commenting).

The same two commands run in any CI; on GitLab, see [GitLab](gitlab.md).

The comment is written to read on a phone; its title carries the otelsight logo:

- the verdict first: how many pipelines changed and the records out (the monthly estimate change,
  📈 or 📉, first when priced);
- a warning callout listing triggered `fail-on` rules;
- "Review before merging", only for regressions: error records lost, a pipeline removed, personal
  data newly exposed, high cardinality, attributes removed;
- a narrow table (pipeline, records out, output size in kB or MB, series out or monthly cost), with
  🆕 and 🗑️ for added and removed pipelines;
- what was simulated and where each fixture came from (recorded, captured, curated or synthetic);
- one collapsed block per changed pipeline whose summary says what happened ("24 records dropped,
  5 attributes removed"), with attributes grouped by level;
- the test runs under a "Tests" heading, the PII scan under "PII", then a footer.

The report also goes to the job summary.

```yaml
permissions:
  contents: read        # checkout
  pull-requests: write  # the comment

steps:
  - uses: actions/checkout@v5
    with:
      fetch-depth: 0    # diff reads the base config with git show
  - uses: otelsight/otelsight@v0.1.0 # or a commit SHA
    with:
      test-files: otel/otelsight.yaml
```

Everything else lives in the repository, in [`otelsight.settings.yaml`](settings.md) at its root,
which otelsight on a laptop reads too:

```yaml
config: otel/collector.yaml
fixtures: otel/fixtures/*.otlp.json
cost-per-gb: 0.30
monthly-input: 50TB
diff:
  fail-on: [errors-down>0%, drop>30%, cost-up>$1000, cardinality, attrs-removed]
```

Every setting can also be an input (below); an input wins over the file.

| input | default | meaning |
|---|---|---|
| `config` | from the settings | Collector config, Helm values or a manifest (`file#name` picks one; see [Helm](helm.md)), relative to the repository root. Several, one per line, or a glob: one comment with a section each ([several configs](helm.md#in-ci)) |
| `fixtures` | from the settings | glob of fixture files |
| `settings` | `otelsight.settings.yaml` at the root | the [settings file](settings.md) with the defaults for every input below |
| `pipeline` | every logs, traces and metrics pipeline | comma-separated pipelines to compare |
| `base` | the PR base SHA | git ref of the base config |
| `fail-on` | none | [diff rules](diff.md#fail-on-rules), both directions: `errors-down`, `errors-up`, `drop`, `grow`, `bytes-up`, `bytes-down`, `cost-up`, `cost-down`, `series-up`, `series-down`, `cardinality`, `attrs-added`, `attrs-removed`, `changed`, `added`, `removed` |
| `cost-per-gb` | off | price per GB of output; turns on the cost columns and rules |
| `exporter-costs` | none | prices for some exporters, by ID or type, comma-separated: per GB (`awss3/archive=0.02,debug=0`) or by part (`awss3=storage:0.023,retention:90d,requests:0.005`, see [diff](diff.md#price-by-part-storage-egress-requests-series-and-tiers)); each exporter of a pipeline ships and is priced, the rest at `cost-per-gb` |
| `monthly-input` | none | OTLP the pipelines receive a month, like `50TB` or `800GiB`, or per signal (`logs=40TB,traces=8TB,metrics=2TB`): the fixtures stand for that traffic, so costs come out at production scale |
| `volume-factor` | measured | how many times a month of traffic is larger than the fixtures; empty uses the volume [`otelsight record`](record.md) measured for each fixture, else 1 |
| `test-files` | none | test files to run, one per line |
| `pii-check` | `true` | scan the fixtures for personal or secret data (`otelsight lint --fixtures`); findings fail the step. See [personal data](getting-real-telemetry.md#personal-data) |
| `collector-version` | none | the Collector release the config runs on (`v0.160.0`) or its builder manifest path; a release other than otelsight's adds a note to the comment |
| `summary` | `false` | a plain words summary of the diff above the table, written by Claude; see [AI summary](#ai-summary) |
| `summary-model` | the newest the key can use | the Claude model for the summary |
| `anthropic-api-key` | none | Claude API key for the summary, from a secret |
| `redact-config` | none | a redaction policy file whose rules the PII scan also applies |
| `version` | the action's release | otelsight release to download (with or without its `v`), or `latest` for the newest |
| `verify-provenance` | `true` | check the archive's SHA-256 against the release's `checksums.txt` (always) and its build provenance attestation with `gh attestation verify`; `false` keeps the checksum only |
| `binary` | none | a otelsight binary to use instead (for example built in the same job) |
| `comment` | `true` | post a PR comment |
| `behavior` | `update` | `update` the existing otelsight comment, always post a `new` one, `delete-and-new`, or `hide-and-new` (minimize old ones as outdated) |
| `github-token` | `github.token` | token for the download and the comment |

The action runs from the repository root, so a [`otelsight.settings.yaml`](settings.md) there sets
the same defaults as on a laptop; inputs win over it.

## AI summary

With `summary: true` and a key, the comment gets one short paragraph above the table that says what
the change does in plain words, with the report's numbers:

```yaml
- uses: otelsight/otelsight@<sha> # v0.1.0
  with:
    base: ${{ github.event.pull_request.base.sha }}
    summary: true
    anthropic-api-key: ${{ secrets.ANTHROPIC_API_KEY }}
```

> The change to logs/app drops 12 of its 14 records, so its output falls from 3.3 kB to 572 B
> (86% less); traces has no fixtures and is not compared.

- **What is sent:** the diff report as JSON, without its record examples: per pipeline the record,
  byte, series and cost numbers, the attribute names added and removed, and the rules that
  triggered. No record, attribute value or fixture leaves the runner. Pull requests from forks get
  no secrets, so they get no summary.
- **What it never does:** decide anything. The table, the rules, the tests and the exit code are the
  same with or without it; the summary sits in its own block (`<!-- otelsight-summary -->`), says
  which model wrote it, and on any error that remains after two retries (no key, a refusal, an API outage) the comment is posted
  without it and the log says why.
- **Locally:** `ANTHROPIC_API_KEY=... otelsight report --base main --summary`.

Outputs: `report` (path of the Markdown report) and `failed` (`"true"` or `"false"`).

Pin the action by commit SHA, like every action in a workflow you care about
(`uses: otelsight/otelsight@<sha> # v0.1.0`), and let Dependabot bump it. The downloaded binary is
checked against the release checksums and its signed provenance before it runs; see
[SECURITY.md](https://github.com/otelsight/otelsight/blob/main/SECURITY.md) to verify releases by hand.

Pull requests from forks get a read-only token, so the comment step fails there; the report is still
in the job summary. A full example: [`examples/workflows/otelsight.yml`](https://github.com/otelsight/otelsight/blob/main/examples/workflows/otelsight.yml).

This repository dogfoods the action: [`.github/workflows/otelsight-pr.yml`](https://github.com/otelsight/otelsight/blob/main/.github/workflows/otelsight-pr.yml)
builds otelsight from each PR, runs both example suites and diffs `examples/basic` against the PR base.
