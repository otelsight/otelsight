# pipetest

[![CI](https://github.com/paulojmdias/pipetest/actions/workflows/ci.yml/badge.svg)](https://github.com/paulojmdias/pipetest/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/paulojmdias/pipetest/badge)](https://scorecard.dev/viewer/?uri=github.com/paulojmdias/pipetest)
[![Docs](https://img.shields.io/badge/docs-paulojmdias.github.io%2Fpipetest-blue)](https://paulojmdias.github.io/pipetest/)

Unit tests for OpenTelemetry Collector pipeline configs.

pipetest runs real telemetry through the processors and connectors of your Collector pipelines,
in CI, and shows what a config change does before it merges: which records are kept, dropped or
changed, which attributes appear or disappear, and what the change costs a month. Tests use
assertions and snapshots; `diff` compares two versions of a config and posts the result as one
comment on the pull request.

## 30 second demo

```console
$ cd examples/basic
$ pipetest run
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
$ pipetest diff --base-config collector.yaml --config collector.no-health-filter.yaml \
    --fixtures 'fixtures/*.otlp.json' --format markdown \
    --cost-per-gb 0.30 --monthly-input 50TB --fail-on 'cost-up>$1000'
```

### pipetest diff

:chart_with_upwards_trend: **Monthly estimate up $4,412** ($8,370 → $12,782)<br>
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

<sub>pipetest v0.1.0 on Collector v0.166.0. This comment is updated on every push.</sub>

The [GitHub Action](docs/action.md) posts this as one PR comment, updated on every push, in the
layout [Infracost](https://github.com/infracost/infracost) made familiar: the verdict first, then
triggered rules, a narrow summary table that reads on a phone, and one collapsed block per change.
On GitLab, [one include](docs/gitlab.md) does the same as a merge request note.

## Install

```sh
go install github.com/paulojmdias/pipetest/cmd/pipetest@latest
```

or download a binary (linux and darwin, amd64 and arm64) from the
[releases](https://github.com/paulojmdias/pipetest/releases), or use the image
`ghcr.io/paulojmdias/pipetest` (linux/amd64 and linux/arm64).

pipetest v0.1 is built against **Collector v0.166.0** (core and contrib; `pkg/ottl` v1.5.0, pdata
v1.72.0). `pipetest version` prints both versions; `pipetest upgrade --to <version>` runs your tests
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
| `lint` | conditions that never match, unknown attributes, high cardinality | [lint](docs/lint.md) |
| `upgrade` | the same tests against another Collector release | [upgrade](docs/upgrade.md) |
| `build` | a pipetest binary for your distribution, from its `ocb` builder manifest | [build](docs/build.md) |
| `report` | the pull request report: the diff, the test files and the PII scan in one Markdown | [GitLab](docs/gitlab.md) |
| `comment` | post the report as a GitHub PR comment or a GitLab MR note, and keep one up to date | [GitLab](docs/gitlab.md) |

Start with `pipetest init --config collector.yaml` or [getting started](docs/getting-started.md).
Flags you use on every run can live in a [settings file](docs/settings.md) (`pipetest.settings.yaml`).
The config can be a Collector config, [Helm values or a Kubernetes manifest](docs/helm.md), with an
example for each: the [collector chart](examples/helm), the [kube-stack chart](examples/kube-stack) and
the [Operator](examples/operator).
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
- OpAMP: pull the live config of a running Collector to test it.
- `servicegraph` support: pipetest drives timed components with a fake clock, and needs a way to
  drive this one's clock too (see [decisions](docs/decisions.md)).

## License

Apache 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
