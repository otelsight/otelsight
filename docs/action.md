# GitHub Action

`action.yml` is a composite action. On a pull request it:

1. downloads the pipetest release binary (or uses `binary:`);
2. runs `pipetest diff --format markdown` of `config` between the PR base and head on `fixtures`;
3. runs each of `test-files` with `pipetest run`, adding a collapsed result block per file;
4. posts the report as a PR comment. With the default `behavior: update` it edits the comment that
   starts with `<!-- pipetest-diff -->`, so a PR never gets a second one;
5. fails the step if a `fail-on` rule triggered or a test failed (after commenting).

The comment follows the layout of [Infracost](https://github.com/infracost/infracost) PR comments: a
bold verdict line (pipelines changed, records out, the monthly estimate with :chart_with_upwards_trend:
or :chart_with_downwards_trend:), a warning callout listing triggered `fail-on` rules, a table with
previous / new / diff cost columns, one collapsed block per changed pipeline, then the test run
results and a footer. The report also goes to the job summary.

```yaml
permissions:
  contents: read        # checkout
  pull-requests: write  # the comment

steps:
  - uses: actions/checkout@v5
    with:
      fetch-depth: 0    # diff reads the base config with git show
  - uses: paulojmdias/pipetest@v0
    with:
      config: otel/collector.yaml
      fixtures: otel/fixtures/*.otlp.json
      test-files: |
        otel/pipetest.yaml
      cost-per-gb: "0.30"
      volume-factor: "43200"
      fail-on: drop>30%,cost-up>$50,cardinality,attrs-removed
```

| input | default | meaning |
|---|---|---|
| `config` | required | Collector config, relative to the repository root |
| `fixtures` | required | glob of fixture files |
| `pipeline` | every logs, traces and metrics pipeline | comma-separated pipelines to compare |
| `base` | the PR base SHA | git ref of the base config |
| `fail-on` | none | [diff rules](diff.md#--fail-on), both directions: `drop`, `grow`, `bytes-up`, `bytes-down`, `cost-up`, `cost-down`, `cardinality`, `attrs-added`, `attrs-removed`, `changed`, `added`, `removed` |
| `cost-per-gb` | off | price per GB of output; turns on the cost columns and rules |
| `volume-factor` | `1` | how many times a month of traffic is larger than the fixtures |
| `test-files` | none | test files to run, one per line |
| `version` | `latest` | pipetest release to download |
| `binary` | none | a pipetest binary to use instead (for example built in the same job) |
| `comment` | `true` | post a PR comment |
| `behavior` | `update` | `update` the existing pipetest comment, always post a `new` one, `delete-and-new`, or `hide-and-new` (minimize old ones as outdated) |
| `github-token` | `github.token` | token for the download and the comment |

Outputs: `report` (path of the Markdown report) and `failed` (`"true"` or `"false"`).

Pull requests from forks get a read-only token, so the comment step fails there; the report is still
in the job summary. A full example: [`examples/workflows/pipetest.yml`](../examples/workflows/pipetest.yml).

This repository dogfoods the action: [`.github/workflows/pipetest-pr.yml`](../.github/workflows/pipetest-pr.yml)
builds pipetest from each PR, runs both example suites and diffs `examples/basic` against the PR base.
