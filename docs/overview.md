---
title: "Unit tests for OpenTelemetry Collector configs"
description: "otelsight replays real telemetry through your OpenTelemetry Collector processors and connectors in CI, with assertions, snapshots and a cost diff on every PR."
---
# Overview

Unit tests for OpenTelemetry Collector pipeline configs.

otelsight runs real telemetry through the processors and connectors of your pipelines and checks
what comes out: assertions, snapshots, and diffs between two config versions, as a pull request
comment with the cost impact.

- New here: [getting started](getting-started.md), or `otelsight init --config collector.yaml`.
- A custom Collector distribution: [build](build.md).
- Collectors deployed with Helm or the Operator: [Helm and Kubernetes](helm.md).
- Writing tests: [the test file](test-file.md), with fixtures as files or compact YAML.
- In CI: [the GitHub Action](action.md).
- Working examples for every kind of config, Helm and the Operator included: [examples](examples.md).
- Fixtures from real traffic, PII and Kubernetes: [getting real telemetry](getting-real-telemetry.md).

Install with `go install github.com/otelsight/otelsight/cmd/otelsight@latest`, a binary from the
[releases](https://github.com/otelsight/otelsight/releases), or the image
`ghcr.io/otelsight/otelsight`.
