---
title: "Examples: routing, spanmetrics, Helm, Operator"
description: "Runnable otelsight examples for the OpenTelemetry Collector: filter and transform tests, routing, count and spanmetrics connectors, Helm and the Operator."
---
# Examples

Every example is a directory in
[`examples/`](https://github.com/otelsight/otelsight/tree/main/examples) that runs in CI
(`make examples` and the PR workflow). The files below are included from the repository as they
are, so what you read is what runs. To try one:

```sh
git clone https://github.com/otelsight/otelsight && cd otelsight/examples/operator
otelsight run
```

| Example | Config | Shows |
|---|---|---|
| [regressions](#regressions) | two versions of a config | the PR comment on two bugs: a cardinality bomb, error spans dropped |
| [basic](#basic) | a Collector config | logs and traces, fixtures, snapshots, a cost diff |
| [connectors](#connectors) | a Collector config | `routing`, `count`, `spanmetrics` |
| [Helm: collector chart](#helm-the-opentelemetry-collector-chart) | Helm values | the chart's `config` block, the `fanout` values file |
| [Helm: kube-stack chart](#helm-the-opentelemetry-kube-stack-chart) | Helm values | one of several collectors, `values.yaml#daemon` |
| [Operator](#the-opentelemetry-operator) | an `OpenTelemetryCollector` manifest | one of two resources, `collector.yaml#gateway` |
| [Kubernetes recording](#recording-in-kubernetes) | manifests | `otelsight record` in a cluster |
| [Workflows](#workflows) | GitHub Actions, GitLab CI | the PR check, the MR check and a fixture refresh |

## regressions

Two changes a review misses, each diffed against `base.yaml` on one fixture of checkout traces:
`cardinality/` adds `user.id` to the `spanmetrics` dimensions, `error-drop/` adds a filter
condition that also drops every failed database span. Each case's `expected.md` is the comment
otelsight renders, checked in CI. The commands are in its
[README](https://github.com/otelsight/otelsight/tree/main/examples/regressions).

```yaml title="examples/regressions/error-drop/collector.yaml"
--8<-- "examples/regressions/error-drop/collector.yaml"
```

## basic

Logs and traces through `filter`, `transform`, `redaction` and `attributes`, with OTLP JSON
fixtures, compact `data:` fixtures and snapshots. `collector.no-health-filter.yaml` is the change
the [cost example](diff.md#example-a-filter-removed) diffs.

```yaml title="examples/basic/otelsight.yaml"
--8<-- "examples/basic/otelsight.yaml"
```

## connectors

A `routing` connector splits logs by namespace, `count` turns logs into metrics and
`spanmetrics` turns spans into RED metrics; `output:` checks the pipeline a connector feeds.

```yaml title="examples/connectors/otelsight.yaml"
--8<-- "examples/connectors/otelsight.yaml"
```

## Helm: the opentelemetry-collector chart

The values file you pass to `helm install` is the config. otelsight reads its `config` block,
merged over the chart's default `memory_limiter` and `batch`.

```yaml title="examples/helm/values.yaml"
--8<-- "examples/helm/values.yaml"
```

```yaml title="examples/helm/otelsight.yaml"
--8<-- "examples/helm/otelsight.yaml"
```

To record real traffic, [`fanout`](fanout.md) writes a second values file; yours stays as it is:

```sh
otelsight fanout --config values.yaml --endpoint otelsight-record.observability.svc:4317 --insecure -o otelsight-fanout.yaml
helm upgrade <release> open-telemetry/opentelemetry-collector -f values.yaml -f otelsight-fanout.yaml
```

## Helm: the opentelemetry-kube-stack chart

The kube-stack chart deploys several Collectors, each under `collectors.<name>.config`;
`#daemon` picks one.

```yaml title="examples/kube-stack/values.yaml"
--8<-- "examples/kube-stack/values.yaml"
```

```yaml title="examples/kube-stack/otelsight.yaml"
--8<-- "examples/kube-stack/otelsight.yaml"
```

The `fanout` values file has the same `collectors.daemon.config` path, so Helm merges it over yours:

```sh
otelsight fanout --config values.yaml#daemon --endpoint otelsight-record.observability.svc:4317 --insecure -o otelsight-fanout.yaml
helm upgrade <release> open-telemetry/opentelemetry-kube-stack -f values.yaml -f otelsight-fanout.yaml
```

## The OpenTelemetry Operator

Two `OpenTelemetryCollector` resources in one file, as kept in git; `#gateway` picks the one to
test. No cluster or Operator is needed.

```yaml title="examples/operator/collector.yaml"
--8<-- "examples/operator/collector.yaml"
```

```yaml title="examples/operator/otelsight.yaml"
--8<-- "examples/operator/otelsight.yaml"
```

A manifest has no overlay file, so `fanout` prints a snippet to merge into `spec.config`; apply it,
record, then revert the commit:

```sh
otelsight fanout --config collector.yaml#gateway --endpoint otelsight-record.observability.svc:4317 --insecure
```

## Recording in Kubernetes

`otelsight record` as a Job next to the Collector, and the overlay that sends it a copy of the
traffic. The steps are in [getting real telemetry](getting-real-telemetry.md).

```yaml title="examples/kubernetes/collector-fanout.yaml"
--8<-- "examples/kubernetes/collector-fanout.yaml"
```

## Workflows

The PR check, with the config, fixtures, prices and rules in a [settings file](settings.md):

```yaml title="examples/workflows/otelsight.yml"
--8<-- "examples/workflows/otelsight.yml"
```

```yaml title="examples/workflows/otelsight.settings.yaml"
--8<-- "examples/workflows/otelsight.settings.yaml"
```

On GitLab, the same settings file and an include of the template ([GitLab](gitlab.md)):

```yaml title="examples/workflows/.gitlab-ci.yml"
--8<-- "examples/workflows/.gitlab-ci.yml"
```

`refresh-fixtures.yml` records in staging on a schedule and opens a PR with the new fixtures:
see [getting real telemetry](getting-real-telemetry.md). Give it a `REFRESH_FIXTURES_TOKEN` secret
(contents and pull requests write) so that PR runs your checks: one opened with `GITHUB_TOKEN` does not.
