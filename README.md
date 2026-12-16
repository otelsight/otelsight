<h1><img src="docs/assets/brand/otelsight-mark.svg" alt="" width="44" height="44" align="top"> otelsight</h1>

[![CI](https://github.com/otelsight/otelsight/actions/workflows/ci.yml/badge.svg)](https://github.com/otelsight/otelsight/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/otelsight/otelsight/badge)](https://scorecard.dev/viewer/?uri=github.com/otelsight/otelsight)
[![Docs](https://img.shields.io/badge/docs-otelsight.io-blue)](https://otelsight.io/)

**Test your OpenTelemetry pipelines before they reach production.**

otelsight runs telemetry through the processors and connectors of your Collector pipelines, in CI,
and comments on every pull request with what the config change does to the output: telemetry lost,
metric series and cardinality added, attributes removed. Rules you choose fail the check.

## What it catches

A filter meant to drop spans from a misconfigured SDK (`attributes["http.route"] == nil`) also
matches every database span, so the failed queries vanish, and so do the error series of the RED
metrics built from them. Nothing errors, and the config diff looks harmless.
The pull request comment ([`examples/regressions`](examples/regressions)):

### <img src="docs/assets/brand/otelsight-tile-64.png" alt="" width="20" height="20" align="top"> otelsight diff

**2 of 2 pipelines changed**. Records out: 81 → 64 (-21%).

> [!WARNING]
> **2 fail-on rules triggered**
> - metrics/red: error data points out fell 100.0% (more than 0%)
> - traces: error spans out fell 100.0% (more than 0%)

> [!IMPORTANT]
> **Review before merging**
> - **Attributes removed** in `traces`: record `db.operation.name`, `db.system.name`, `error.type`, `server.address`

| Pipeline | Records out | Output size | Series out |
|---|--:|--:|--:|
| metrics/red | 12 → 4 (-67%) | 3.1 kB → 1.2 kB (-60%) | 6 → 2 (-67%) |
| traces | 69 → 60 (-13%) | 17.1 kB → 15.3 kB (-10%) |  |

<sub>Simulated: `spanmetrics` on a fake clock. Receivers and exporters are not run: this shows what the pipelines output, not that it is delivered.</sub>

<sub>Fixtures: 73 spans from curated `checkout.otlp.json`.</sub>

The same demo has a second case: `user.id` added to the `spanmetrics` dimensions takes the series
out from 6 to 124, and the `cardinality` rule fails it. One collapsed block per changed pipeline
follows the table, with example records; the comment is updated on every push.

## Five minutes to your own pull requests

```sh
cd examples/regressions          # 1. see it catch both bugs
otelsight diff --base-config base.yaml --config error-drop/collector.yaml \
  --fixtures fixtures/checkout.otlp.json --fail-on 'errors-down>0%'

cd your-repo                     # 2. set up your config
otelsight init --config otel/collector.yaml --ci github   # or --ci gitlab
```

`init` writes a snapshot test per pipeline, sample fixtures, an `otelsight.settings.yaml` with
starter rules (`errors-down>0%`, `series-up>50%`, `cardinality`) and the workflow. Commit,
open a pull request (3), and the comment appears. The samples are marked synthetic, and the comment
says so until you replace them with real traffic: `otelsight record` saves a few minutes of OTLP,
redacted. [Getting started](docs/getting-started.md) walks through it.

## In CI

With the settings file `init` writes, CI needs no inputs.

**GitHub:** the [Action](docs/action.md) (`init --ci github` writes this workflow):

```yaml
on: pull_request
permissions:
  contents: read
  pull-requests: write
jobs:
  otelsight:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0
      - uses: otelsight/otelsight@v0.1.0
```

**GitLab:** one [include](docs/gitlab.md), plus a masked `GITLAB_TOKEN` CI/CD variable (a project
access token with the `api` scope) for the merge request note:

<!-- x-release-please-start-version -->
```yaml
include:
  - remote: https://raw.githubusercontent.com/otelsight/otelsight/v0.1.4/ci/gitlab/otelsight.yml
```
<!-- x-release-please-end -->

**Any other CI:** `otelsight report --base <target commit> -o report.md`, then
`otelsight comment github|gitlab --path report.md`.

## What is real and what is simulated

The processors and connectors are the Collector's own, built from its factories at the release
otelsight is built with, and a CI job checks that the example pipelines give identical output in
the released `otelcol-contrib` binary. Receivers and exporters are not run, so a passing diff shows
what the pipelines output, not that it is delivered; `memory_limiter` and `batch` are passthroughs;
`spanmetrics` runs on a fake clock. Every comment names what was simulated, and where each fixture
came from (recorded or captured, with the day, curated by hand, or a synthetic sample). The
[compatibility matrix](docs/compatibility.md) gives the status of every processor and connector;
details in the [overview](docs/overview.md#what-otelsight-runs-and-what-it-simulates).

## Install

```sh
brew install otelsight/tap/otelsight                                   # Homebrew, macOS and Linux
docker run --rm -v "$PWD:/work" -w /work ghcr.io/otelsight/otelsight:v0 run   # container
go install github.com/otelsight/otelsight/cmd/otelsight@latest        # from source
```

Releases also ship `.deb` and `.rpm` packages and tarballs for Linux and macOS (amd64 and
arm64), all signed with Sigstore; [Install](docs/install.md) has every option, mise included, and
how to verify a release.

otelsight v0.1 is built against **Collector v0.166.0** (core and contrib; `pkg/ottl` v1.5.0, pdata
v1.72.0). `otelsight version` prints both versions. A config on another Collector release: use the
image for its minor (`ghcr.io/otelsight/otelsight:otelcol-0.160`, the last six minors), or
`otelsight build --to <version>`; `otelsight upgrade --to <version>` shows what an upgrade changes.

## Commands

| command | what it does | docs |
|---|---|---|
| `diff` | base vs head output: records, error spans, series, attributes, cardinality, `--fail-on`, optional cost | [diff](docs/diff.md) |
| `init` | set up a repository: a snapshot test per pipeline, fixtures, settings and CI | [init](docs/init.md) |
| `run` | run a test file: counts, OTTL `all` / `any` / `none`, snapshots | [test file](docs/test-file.md) |
| `record` | an OTLP receiver that saves real traffic as redacted fixtures, with its measured volume | [record](docs/record.md) |
| `capture` | `file` exporter output to sampled, deduplicated, redacted fixtures | [capture](docs/capture.md) |
| `upgrade` | the same tests against another Collector release | [upgrade](docs/upgrade.md) |

<details><summary><b>Advanced</b>: cost, coverage, lint, custom distributions, agents</summary>

| command | what it does | docs |
|---|---|---|
| `diff --cost-per-gb` | price the output at your volume: per exporter, by part (ingest, storage, egress, requests, series), with tiers | [diff](docs/diff.md#cost-model) |
| `report` | the pull request report: the diff, the test files and the PII scan in one Markdown | [Action](docs/action.md), [GitLab](docs/gitlab.md) |
| `comment` | post the report as a GitHub PR comment or a GitLab MR note, and keep one up to date (GitHub Enterprise and self-managed GitLab too) | [Action](docs/action.md), [GitLab](docs/gitlab.md) |
| `lint` | conditions that never match, unknown attributes, high cardinality, fixtures recorded after the processors, and the PII scan of the fixtures (on by default) | [lint](docs/lint.md) |
| `coverage` | what the fixtures exercise: records through each processor, matches per condition and route, gaps | [coverage](docs/coverage.md) |
| `fanout` | the config overlay that copies what enters your processors to `record`, without editing the config | [fanout](docs/fanout.md) |
| `build` | a otelsight binary for your distribution, from its `ocb` builder manifest | [build](docs/build.md) |
| `report --summary` | a plain words summary of the diff, written by Claude | [Action](docs/action.md) |
| `mcp` | the commands above as Model Context Protocol tools, so a coding agent tests the config while it edits it | [mcp](docs/mcp.md), [agents](docs/agents.md) |

</details>

Flags you use on every run live in a [settings file](docs/settings.md) (`otelsight.settings.yaml`).
The config can be a Collector config, [Helm values or a Kubernetes manifest](docs/helm.md).
[Examples](docs/examples.md) cover each: a plain config, connectors, the regressions demo, the
collector chart, the kube-stack chart, the Operator, recording in Kubernetes, and the GitHub and
GitLab workflows. Fixtures are OTLP JSON or [compact YAML](docs/test-file.md#compact-fixtures), in a
file or inline; for fixtures from real traffic, PII and Kubernetes, read
[getting real telemetry](docs/getting-real-telemetry.md).

**Signals:** logs, traces and metrics. **Processors:** `transform`, `filter`, `attributes`,
`resource`, `redaction`, `probabilistic_sampler`, `groupbyattrs`, `logdedup`, `span`,
`tail_sampling` (decided on shutdown, after the fixture), `metrics_transform`,
`cumulative_to_delta`, `delta_to_cumulative`, `interval` (flushed after the fixture), with their old
type names as aliases. Passthroughs: `memory_limiter` and the deprecated `batch` (so existing configs
still load; batch in the exporter instead), and `k8s_attributes`, which needs the Kubernetes API (put
the `k8s.*` attributes in the fixture).
**Connectors:** `count`, `routing`, `forward`, `signal_to_metrics` (timestamps masked), `spanmetrics`
(driven by a fake clock, so its output is stable). Need another one? See [adding a processor](docs/adding-a-processor.md).

## Roadmap

- `comment` for Bitbucket and Azure Repos.
- A GitLab CI/CD Catalog component (needs a GitLab-hosted mirror of the template).
- OpAMP: pull the live config of a running Collector to test it.
- `servicegraph` support: otelsight drives timed components with a fake clock, and needs a way to
  drive this one's clock too.

## License

Apache 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
