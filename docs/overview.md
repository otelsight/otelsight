# Overview

Unit tests for OpenTelemetry Collector pipeline configs.

`otelcol validate` checks structure; it never runs data through a pipeline. pipetest replays real
telemetry through the processors and connectors of your pipelines and checks what comes out:
assertions, snapshots, and diffs between two config versions, as a pull request comment with the
cost impact.

- New here: [getting started](getting-started.md), or `pipetest init --config collector.yaml`.
- A custom Collector distribution: [build](build.md).
- Collectors deployed with Helm or the Operator: [Helm and Kubernetes](helm.md).
- Writing tests: [the test file](test-file.md), with fixtures as files or compact YAML.
- In CI: [the GitHub Action](action.md).
- Fixtures from real traffic, PII and Kubernetes: [getting real telemetry](getting-real-telemetry.md).

Install with `go install github.com/paulojmdias/pipetest/cmd/pipetest@latest`, a binary from the
[releases](https://github.com/paulojmdias/pipetest/releases), or the image
`ghcr.io/paulojmdias/pipetest`.
