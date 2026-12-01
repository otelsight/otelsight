<h1><img src="docs/assets/brand/otelsight-mark.svg" alt="" width="44" height="44" align="top"> otelsight</h1>

[![CI](https://github.com/otelsight/otelsight/actions/workflows/ci.yml/badge.svg)](https://github.com/otelsight/otelsight/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/otelsight/otelsight/badge)](https://scorecard.dev/viewer/?uri=github.com/otelsight/otelsight)
[![Docs](https://img.shields.io/badge/docs-otelsight.io-blue)](https://otelsight.io/)

Unit tests for OpenTelemetry Collector pipeline configs.

otelsight runs real telemetry through the processors and connectors of your Collector pipelines,
in CI, and shows what a config change does before it merges: which records are kept, dropped or
changed, which attributes appear or disappear, and what the change costs a month. Tests use
assertions and snapshots; `diff` compares two versions of a config and posts the result as one
comment on the pull request.

## 30 second demo

```console
$ cd examples/basic
$ otelsight run
info: processor memory_limiter replaced by a passthrough in test mode: it changes timing, not content
PASS  drops k8s health checks (2ms)
PASS  keeps application logs (3ms)
PASS  drops debug logs (3ms)
PASS  maps severity text (3ms)
PASS  redacts email (3ms)
PASS  application logs are stable (3ms)
PASS  span status mapping is stable (1ms)
PASS  maps severity text (inline data) (2ms)
PASS  5xx spans are errors (compact fixture) (1ms)

9 passed, 0 failed, 0 errors
```

Someone "simplifies" the health check filter to a regex, `IsMatch(attributes["url.path"], "^/")`,
which matches every path: the tests fail before it ships (`collector.filter-broad.yaml`).

Someone else removes the filter to debug a probe and forgets to put it back. The tests still pass,
but every kubelet health check now ships. `diff` prices the change at your real volume
(`--monthly-input`: what your Collectors receive a month) and blocks the merge:

```console
$ otelsight diff --base-config collector.yaml --config collector.no-health-filter.yaml \
    --fixtures 'fixtures/*.otlp.json' --format markdown \
    --cost-per-gb 0.30 --monthly-input 50TB --fail-on 'cost-up>$1000'
```

### <img src="docs/assets/brand/otelsight-tile-64.png" alt="" width="20" height="20" align="top"> otelsight diff

📈 **Monthly estimate up $4,412** ($8,370 → $12,782)<br>
1 of 2 pipelines changed. Records out: 39 → 67 (+72%).

> [!WARNING]
> **1 fail-on rule triggered**
> - logs/app: monthly cost grew by $4,412 a month (more than $1,000)

| Pipeline | Records out | Output size | Monthly cost |
|---|--:|--:|--:|
| logs/app | 28 → 56 (+100%) | 6.1 kB → 10.5 kB (+73%) | $6,061 → $10,473 (+$4,412) |
| traces | 11 | 2.3 kB | $2,309 |

<sub>Monthly cost at $0.30 per GB of OTLP output and 50.0 TB of OTLP input a month: the fixtures' 15.1 kB in and 12.9 kB out (85% of the input) scale to 42.6 TB out a month.</sub>

<details><summary><b>logs/app</b>: 28 new records, 2 attributes added</summary>

- **Records out:** 28 → 56 (+100%), from 56 in
- **Output size:** 6.1 kB → 10.5 kB (+73%)
- **Monthly cost:** $6,061 → $10,473 (+73%)
- **Attributes added:**
  - record: `cache.name`, `user_agent.original`

</details>

<sub>otelsight v0.1.0 on Collector v0.166.0. This comment is updated on every push.</sub>

In CI this is one comment on the pull request, updated on every push: the verdict first, then triggered
rules, a narrow summary table that reads on a phone, and one collapsed block per change.

## In CI

Put the config, fixtures, prices and rules in a [settings file](docs/settings.md) at the repository
root, the one `otelsight` reads on your laptop too:

```yaml
# otelsight.settings.yaml
config: otel/collector.yaml            # or Helm values: deploy/otel/values.yaml
fixtures: otel/fixtures/*.otlp.json
cost-per-gb: 0.30
monthly-input: 50TB
diff:
  fail-on: [drop>30%, cost-up>$1000, cardinality, attrs-removed]
```

**GitHub:** one step with the [GitHub Action](docs/action.md):

```yaml
# .github/workflows/otelsight.yml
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
        with:
          test-files: otel/otelsight.yaml
```

**GitLab:** one [include](docs/gitlab.md), plus a masked `GITLAB_TOKEN` CI/CD variable (a project
access token with the `api` scope) for the merge request note:

```yaml
# .gitlab-ci.yml
include:
  - remote: https://raw.githubusercontent.com/otelsight/otelsight/v0.1.0/ci/gitlab/otelsight.yml
    inputs:
      test-files: otel/otelsight.yaml
```

**Any other CI:** `otelsight report --base <target commit> -o report.md`, then
`otelsight comment github|gitlab --path report.md`.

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
v1.72.0). `otelsight version` prints both versions; `otelsight upgrade --to <version>` runs your tests
against another release.

## Commands

| command | what it does | docs |
|---|---|---|
| `init` | a starter test file for a config: one snapshot test per pipeline, with its golden files | [init](docs/init.md) |
| `run` | run a test file: counts, OTTL `all` / `any` / `none`, snapshots | [test file](docs/test-file.md) |
| `diff` | base vs head output: records, bytes, cost, attributes, cardinality, `--fail-on` | [diff](docs/diff.md) |
| `capture` | `file` exporter output to sampled, deduplicated, redacted fixtures | [capture](docs/capture.md) |
| `fanout` | the config overlay that copies what enters your processors to `record`, without editing the config | [fanout](docs/fanout.md) |
| `coverage` | what the fixtures exercise: records through each processor, matches per condition and route, gaps | [coverage](docs/coverage.md) |
| `record` | an OTLP receiver that saves real traffic as fixtures with its measured volume, for real cost estimates | [record](docs/record.md) |
| `lint` | conditions that never match, unknown attributes, high cardinality, fixtures recorded after the processors, and the PII scan of the fixtures (on by default) | [lint](docs/lint.md) |
| `upgrade` | the same tests against another Collector release | [upgrade](docs/upgrade.md) |
| `build` | a otelsight binary for your distribution, from its `ocb` builder manifest | [build](docs/build.md) |
| `report` | the pull request report: the diff, the test files and the PII scan in one Markdown | [Action](docs/action.md), [GitLab](docs/gitlab.md) |
| `comment` | post the report as a GitHub PR comment or a GitLab MR note, and keep one up to date (GitHub Enterprise and self-managed GitLab too) | [Action](docs/action.md), [GitLab](docs/gitlab.md) |
| `mcp` | the commands above as Model Context Protocol tools, so a coding agent tests the config while it edits it | [mcp](docs/mcp.md), [agents](docs/agents.md) |

Start with `otelsight init --config collector.yaml` or [getting started](docs/getting-started.md).
Flags you use on every run can live in a [settings file](docs/settings.md) (`otelsight.settings.yaml`).
The config can be a Collector config, [Helm values or a Kubernetes manifest](docs/helm.md).
[Examples](docs/examples.md) cover each: a plain config, connectors, the collector chart, the
kube-stack chart, the Operator, recording in Kubernetes, and the GitHub and GitLab workflows.
Fixtures are OTLP JSON or [compact YAML](docs/test-file.md#compact-fixtures), in a file or inline;
for fixtures from real traffic, PII and Kubernetes, read
[getting real telemetry](docs/getting-real-telemetry.md).

**Signals:** logs, traces and metrics. **Processors:** `transform`, `filter`, `attributes`,
`resource`, `redaction`, `probabilistic_sampler`, `groupbyattrs`, `logdedup`, `span`,
`tail_sampling` (decided on shutdown, after the fixture), `metrics_transform`,
`cumulative_to_delta`, `delta_to_cumulative`, `interval` (flushed after the fixture), with their old
type names as aliases. Passthroughs: `memory_limiter` and the deprecated `batch` (so existing configs
still load; batch in the exporter instead), and `k8s_attributes`, which needs the Kubernetes API (put
the `k8s.*` attributes in the fixture).
**Connectors:** `count`, `routing`, `forward`, `spanmetrics` (driven by a fake clock, so its
output is stable). Receivers and exporters are replaced by fixtures and
in-memory sinks. Need another one? See [adding a processor](docs/adding-a-processor.md).

## Roadmap

- A hosted service that keeps diff history per repository.
- `comment` for Bitbucket and Azure Repos.
- A GitLab CI/CD Catalog component (needs a GitLab-hosted mirror of the template).
- OpAMP: pull the live config of a running Collector to test it.
- `servicegraph` support: otelsight drives timed components with a fake clock, and needs a way to
  drive this one's clock too (see [decisions](docs/decisions.md)).

## License

Apache 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
