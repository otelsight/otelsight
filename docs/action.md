# GitHub Action

`action.yml` is a composite action. On a pull request it:

1. downloads the pipetest release binary (or uses `binary:`);
2. writes the report with `pipetest report`: the diff of `config` between the PR base and head on
   `fixtures`, a collapsed result block per file of `test-files`, and the PII scan;
3. posts it with `pipetest comment github`. With the default `behavior: update` it edits the comment
   that starts with `<!-- pipetest-diff -->`, so a PR never gets a second one;
4. fails the step if a `fail-on` rule triggered or a test failed (after commenting).

The same two commands run in any CI; on GitLab, see [GitLab](gitlab.md).

The comment follows the layout of [Infracost](https://github.com/infracost/infracost) PR comments and
is written to read on a phone:

- the verdict first: the monthly estimate change (:chart_with_upwards_trend: or
  :chart_with_downwards_trend:), how many pipelines changed and the records out;
- a warning callout listing triggered `fail-on` rules;
- a narrow table (pipeline, records out, output size in kB or MB, monthly cost), with :new: and
  :wastebasket: for added and removed pipelines;
- high cardinality warnings as a short list;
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
  - uses: paulojmdias/pipetest@v0.1.0 # or a commit SHA
    with:
      test-files: otel/pipetest.yaml
```

Everything else lives in the repository, in [`pipetest.settings.yaml`](settings.md) at its root,
which pipetest on a laptop reads too:

```yaml
config: otel/collector.yaml
fixtures: otel/fixtures/*.otlp.json
cost-per-gb: 0.30
monthly-input: 50TB
diff:
  fail-on: [drop>30%, cost-up>$1000, cardinality, attrs-removed]
```

Every setting can also be an input (below); an input wins over the file.

| input | default | meaning |
|---|---|---|
| `config` | from the settings | Collector config, Helm values or a manifest (`file#name` picks one; see [Helm](helm.md)), relative to the repository root |
| `fixtures` | from the settings | glob of fixture files |
| `settings` | `pipetest.settings.yaml` at the root | the [settings file](settings.md) with the defaults for every input below |
| `pipeline` | every logs, traces and metrics pipeline | comma-separated pipelines to compare |
| `base` | the PR base SHA | git ref of the base config |
| `fail-on` | none | [diff rules](diff.md#fail-on-rules), both directions: `drop`, `grow`, `bytes-up`, `bytes-down`, `cost-up`, `cost-down`, `series-up`, `series-down`, `cardinality`, `attrs-added`, `attrs-removed`, `changed`, `added`, `removed` |
| `cost-per-gb` | off | price per GB of output; turns on the cost columns and rules |
| `exporter-costs` | none | prices per GB for some exporters, by ID or type, comma-separated (`awss3/archive=0.02,debug=0`); each exporter of a pipeline ships and is priced, the rest at `cost-per-gb` |
| `monthly-input` | none | OTLP the pipelines receive a month, like `50TB` or `800GiB`, or per signal (`logs=40TB,traces=8TB,metrics=2TB`): the fixtures stand for that traffic, so costs come out at production scale |
| `volume-factor` | measured | how many times a month of traffic is larger than the fixtures; empty uses the volume [`pipetest record`](record.md) measured for each fixture, else 1 |
| `test-files` | none | test files to run, one per line |
| `pii-check` | `true` | scan the fixtures for personal or secret data (`pipetest lint --fixtures`); findings fail the step. See [personal data](getting-real-telemetry.md#personal-data) |
| `collector-version` | none | the Collector release the config runs on (`v0.160.0`) or its builder manifest path; a release other than pipetest's adds a note to the comment |
| `redact-config` | none | a redaction policy file whose rules the PII scan also applies |
| `version` | `latest` | pipetest release to download |
| `verify-provenance` | `true` | check the archive's SHA-256 against the release's `checksums.txt` (always) and its build provenance attestation with `gh attestation verify`; `false` keeps the checksum only |
| `binary` | none | a pipetest binary to use instead (for example built in the same job) |
| `comment` | `true` | post a PR comment |
| `behavior` | `update` | `update` the existing pipetest comment, always post a `new` one, `delete-and-new`, or `hide-and-new` (minimize old ones as outdated) |
| `github-token` | `github.token` | token for the download and the comment |

The action runs from the repository root, so a [`pipetest.settings.yaml`](settings.md) there sets
the same defaults as on a laptop; inputs win over it.

Outputs: `report` (path of the Markdown report) and `failed` (`"true"` or `"false"`).

Pin the action by commit SHA, like every action in a workflow you care about
(`uses: paulojmdias/pipetest@<sha> # v0.1.0`), and let Dependabot bump it. The downloaded binary is
checked against the release checksums and its signed provenance before it runs; see
[SECURITY.md](https://github.com/paulojmdias/pipetest/blob/main/SECURITY.md) to verify releases by hand.

Pull requests from forks get a read-only token, so the comment step fails there; the report is still
in the job summary. A full example: [`examples/workflows/pipetest.yml`](https://github.com/paulojmdias/pipetest/blob/main/examples/workflows/pipetest.yml).

This repository dogfoods the action: [`.github/workflows/pipetest-pr.yml`](https://github.com/paulojmdias/pipetest/blob/main/.github/workflows/pipetest-pr.yml)
builds pipetest from each PR, runs both example suites and diffs `examples/basic` against the PR base.
