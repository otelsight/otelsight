# pipetest

[![CI](https://github.com/paulojmdias/pipetest/actions/workflows/ci.yml/badge.svg)](https://github.com/paulojmdias/pipetest/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/paulojmdias/pipetest/badge)](https://scorecard.dev/viewer/?uri=github.com/paulojmdias/pipetest)
[![Docs](https://img.shields.io/badge/docs-paulojmdias.github.io%2Fpipetest-blue)](https://paulojmdias.github.io/pipetest/)

Unit tests for OpenTelemetry Collector pipeline configs.

`otelcol validate` checks structure. It never runs data through a pipeline, so a `where` clause
that matches nothing, a `filter` that drops the logs you meant to keep, or `http.method` where your
telemetry has `http.request.method` all pass validation and break production. pipetest replays real
telemetry (OTLP JSON fixtures) through the processors and connectors of a pipeline and checks what
comes out: assertions, snapshots, and diffs between two config versions, with a PR comment.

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
which matches every path. The tests catch it, and `diff` shows what the change does to the output
and the bill:

```console
$ pipetest diff --base-config collector.yaml --config collector.filter-broad.yaml \
    --fixtures 'fixtures/*.otlp.json' --format markdown \
    --cost-per-gb 0.30 --volume-factor 43200 --fail-on 'drop>30%'
```

### pipetest diff

:chart_with_downwards_trend: **Monthly estimate down $0.07** ($0.11 → $0.04)<br>
1 of 2 pipelines changed. Records out: 39 → 15 (-62%).

> [!WARNING]
> **1 fail-on rule triggered**
> - logs/app: records out fell 85.7% (more than 30%)

| Pipeline | Records out | Output size | Monthly cost |
|---|--:|--:|--:|
| logs/app | 28 → 4 (-86%) | 6.1 kB → 744 B (-88%) | $0.08 → $0.01 (-$0.07) |
| traces | 11 | 2.3 kB | $0.03 |

<details><summary><b>logs/app</b>: 24 records dropped, 5 attributes removed</summary>

- **Records out:** 28 → 4 (-86%), from 56 in
- **Output size:** 6.1 kB → 744 B (-88%)
- **Monthly cost:** $0.08 → $0.01 (-88%), at $0.30 per GB and 43,200x the fixture volume
- **Attributes removed:**
  - record: `http.request.method`, `http.response.status_code`, `order.id`, `url.path`, `user.email`

</details>

<sub>pipetest v0.1.0 on Collector v0.166.0. This comment is updated on every push.</sub>

The [GitHub Action](docs/action.md) posts this as one PR comment, updated on every push, in the
layout [Infracost](https://github.com/infracost/infracost) made familiar: the verdict first, then
triggered rules, a narrow summary table that reads on a phone, and one collapsed block per change.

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
| `record` | an OTLP receiver that saves real traffic as fixtures with its measured volume, for real cost estimates | [record](docs/record.md) |
| `lint` | conditions that never match, unknown attributes, high cardinality | [lint](docs/lint.md) |
| `upgrade` | the same tests against another Collector release | [upgrade](docs/upgrade.md) |
| `build` | a pipetest binary for your distribution, from its `ocb` builder manifest | [build](docs/build.md) |

Start with `pipetest init --config collector.yaml` or [getting started](docs/getting-started.md).
The config can be a Collector config, [Helm values or a Kubernetes manifest](docs/helm.md).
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
- Connectors that read the wall clock directly, such as `servicegraph` (see
  [decisions](docs/decisions.md)).

## License

Apache 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
