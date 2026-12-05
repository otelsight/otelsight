---
title: "Test OpenTelemetry Collector configs in CI"
description: "otelsight replays telemetry through your OpenTelemetry Collector processors and connectors and shows what a config change does, on every pull request."
---
# Overview

Test your OpenTelemetry pipelines before they reach production.

otelsight runs telemetry through the processors and connectors of your Collector pipelines and
reports what a config change does to the output, as a pull request comment: telemetry lost (records,
error spans, whole pipelines), metric series and cardinality, attributes removed, and the cost, when
you give it prices. It also runs assertions and snapshot tests on the same pipelines.

- New here: [getting started](getting-started.md), five minutes from a demo to your own pull requests.
- In CI: [the GitHub Action](action.md) or [the GitLab include](gitlab.md).
- What the comment reports and the `--fail-on` rules: [diff](diff.md).
- Fixtures from real traffic, PII and Kubernetes: [getting real telemetry](getting-real-telemetry.md).
- Writing tests: [the test file](test-file.md), with fixtures as files or compact YAML.
- Collectors deployed with Helm or the Operator: [Helm and Kubernetes](helm.md).
- A custom Collector distribution: [build](build.md).
- Working examples for every kind of config: [examples](examples.md).

## What otelsight runs and what it simulates

**Run for real.** Each pipeline's processors and connectors are built in memory from the
Collector's own factories, at the Collector release otelsight is built with (`otelsight version`;
[`upgrade`](upgrade.md) rebuilds it at yours). The config is loaded with the Collector's `confmap`
(`${env:VAR}` and `--set` work like `otelcol`), each component's config is validated, and each
fixture line is one `Consume*` call, in order. Connectors (`routing`, `count`, `forward`,
`spanmetrics`...) feed the pipelines they export to, so those pipelines are tested and compared too.

**Simulated.** These are named in every report and comment:

- **Receivers and exporters are not run.** Fixtures go straight into the first processor, and the
  output is collected where the exporters would be. A passing diff shows what the pipelines output,
  not that it is delivered: no network, queues, retries or back pressure.
- **`memory_limiter` and `batch`** are validated, then replaced by a passthrough: they change timing,
  not content. `k8s_attributes` is a passthrough too (it needs a cluster).
- **Connectors that flush on a timer** (`spanmetrics`) run on a fake clock, flushed when the input
  ends, so their output is the same on every run.
- **Wall clock fields** a component stamps (like `logdedup`'s timestamps) are masked, and the output
  is normalized (sorted resources, scopes, records and attributes) so snapshots and diffs never flap.

**Checked against the Collector.** A CI job (`make differential`) runs the example pipelines in the
released `otelcol-contrib` binary at the same release, with a file receiver and a file exporter, and
requires otelsight's engine to produce identical output. Components whose output depends on time or
chance (`spanmetrics`, sampling, `logdedup`, `interval`) are left out of that comparison, and the job
names them. The [compatibility matrix](compatibility.md) lists every processor and connector as
parity verified, supported, simulated or unsupported for the Collector release it is built
with, and a test keeps it in step with the code.

**Estimated.** The cost model prices the output of the fixtures, scaled to your traffic, at the prices
you give: an estimate of a change, not an invoice. See [diff](diff.md#cost-model).

Install with `go install github.com/otelsight/otelsight/cmd/otelsight@latest`, a binary from the
[releases](https://github.com/otelsight/otelsight/releases), or the image
`ghcr.io/otelsight/otelsight`.
