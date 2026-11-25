# pipetest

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
info: processor batch replaced by a passthrough in test mode: it changes timing, not content
info: processor memory_limiter replaced by a passthrough in test mode: it changes timing, not content
PASS  drops k8s health checks (2ms)
PASS  keeps application logs (3ms)
PASS  drops debug logs (3ms)
PASS  maps severity text (3ms)
PASS  redacts email (3ms)
PASS  application logs are stable (3ms)
PASS  span status mapping is stable (1ms)

7 passed, 0 failed, 0 errors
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

**2 pipelines compared, 1 changed. Records out 39 → 15 (-62%). Monthly estimate decreased by $0.07 (-64%) :chart_with_downwards_trend:.**

> [!WARNING]
> **fail-on:** 1 rule(s) triggered
> - logs/app: records out fell 85.7% (more than 30%)

| pipeline | records out | bytes | previous | new | diff | attrs | warnings |
|---|---|---|---|---|---|---|---|
| logs/app | 28 → 4 (-86%) | -88% | $0.08 | $0.01 | -$0.07 (-88%) | -5 |  |
| traces | 11 → 11 | +0% | $0.03 | $0.03 | $0 |  |  |

<details><summary>logs/app</summary>

- records in: 56; out: 28 → 4; 0 changed, 24 dropped, 0 new
- OTLP bytes: 6100 → 744
- estimated cost: $0.08 → $0.01 a month (0.3 USD per GB, volume factor 43200)
- attributes removed: `http.request.method` (record), `http.response.status_code` (record), `order.id` (record), `url.path` (record), `user.email` (record)

</details>

<sub>pipetest v0.1.0 on Collector v0.166.0. This comment is updated on every push.</sub>

The [GitHub Action](docs/action.md) posts this as one PR comment, updated on every push, in the
layout [Infracost](https://github.com/infracost/infracost) made familiar: a verdict line, triggered
rules, a summary table, collapsed details.

## Install

```sh
go install github.com/paulojmdias/pipetest/cmd/pipetest@latest
```

or download a binary (linux and darwin, amd64 and arm64) from the
[releases](https://github.com/paulojmdias/pipetest/releases).

pipetest v0.1 is built against **Collector v0.166.0** (core and contrib; `pkg/ottl` v1.5.0, pdata
v1.72.0). `pipetest version` prints both versions; `pipetest upgrade --to <version>` runs your tests
against another release.

## Commands

| command | what it does | docs |
|---|---|---|
| `run` | run a test file: counts, OTTL `all` / `any` / `none`, snapshots | [test file](docs/test-file.md) |
| `diff` | base vs head output: records, bytes, cost, attributes, cardinality, `--fail-on` | [diff](docs/diff.md) |
| `capture` | `file` exporter output to sampled, deduplicated, redacted fixtures | [capture](docs/capture.md) |
| `lint` | conditions that never match, unknown attributes, high cardinality | [lint](docs/lint.md) |
| `upgrade` | the same tests against another Collector release | [upgrade](docs/upgrade.md) |

Start with [getting started](docs/getting-started.md).

**Signals:** logs, traces and metrics. **Processors:** `transform`, `filter`, `attributes`,
`resource`, `redaction`, `probabilistic_sampler`, `groupbyattrs`, `logdedup`, `cumulative_to_delta`
(alias `cumulativetodelta`), and `batch` and `memory_limiter` as passthroughs.
**Connectors:** `count`, `routing`, `forward`. Receivers and exporters are replaced by fixtures and
in-memory sinks. Need another one? See [adding a processor](docs/adding-a-processor.md).

## Roadmap

- A hosted service that keeps diff history per repository.
- OpAMP: pull the live config of a running Collector to test it.
- Timer driven connectors such as `spanmetrics` (see [decisions](docs/decisions.md)).

## License

Apache 2.0. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md).
