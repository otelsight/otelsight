---
title: "Collector component compatibility"
description: "Which OpenTelemetry Collector processors and connectors otelsight runs, which are checked against otelcol-contrib, which are simulated, and which it lacks."
---
# Collector component compatibility

otelsight builds processors and connectors from the Collector's own factories, at the release it is
built with. This page says, for each one, how much a passing diff can be trusted.

Statuses are for Collector **v0.166.0**, the release this otelsight is built with.

| Status | Meaning |
|---|---|
| **parity verified** | Runs from the upstream factory, and a CI job checks that the example pipelines using it give byte-identical output in the released `otelcol-contrib` binary ([differential testing](overview.md#what-otelsight-runs-and-what-it-simulates)). |
| **supported** | Runs from the upstream factory, the same code as the Collector, but no example pipeline checks it against `otelcol-contrib` yet. |
| **simulated** | Its config is read, but otelsight changes how it runs: a passthrough, a fake clock, or a flush after the fixture. Every PR comment names it in its "Simulated" line. |
| **unsupported** | Any type not listed: otelsight exits 2 with an `UnsupportedError` naming it. Receivers and exporters are never run. |

## Processors

| Type | Status | Notes |
|---|---|---|
| `attributes` | parity verified | |
| `cumulative_to_delta` (`cumulativetodelta`) | parity verified | |
| `filter` | parity verified | |
| `groupbyattrs` | parity verified | |
| `redaction` | parity verified | `blocked_values` masks log bodies too, as in the Collector. |
| `resource` | parity verified | |
| `transform` | parity verified | |
| `delta_to_cumulative` (`deltatocumulative`) | supported | |
| `metrics_transform` (`metricstransform`) | supported | |
| `probabilistic_sampler` | supported | Its decisions depend on trace IDs and hashing, so differential testing leaves it out. |
| `span` | supported | |
| `batch` | simulated | Passthrough: it changes timing, not content. Deprecated: batch in the exporter instead. |
| `memory_limiter` | simulated | Passthrough: it refuses data only under memory pressure, which a test does not reproduce. |
| `k8s_attributes` (`k8sattributes`) | simulated | Passthrough without a factory: it reads the Kubernetes API. Put the `k8s.*` attributes it would add in the fixture. |
| `interval` | simulated | Flushed once after the fixture instead of on its timer. |
| `log_dedup` (`logdedup`) | simulated | Flushed on shutdown; the timestamps it writes from the wall clock are masked. |
| `tail_sampling` | simulated | Decided on shutdown, after the fixture, instead of after `decision_wait`. |

## Connectors

| Type | Status | Notes |
|---|---|---|
| `count` | parity verified | |
| `routing` | parity verified | |
| `forward` | supported | |
| `signal_to_metrics` (`signaltometrics`) | simulated | It stamps its data points with the wall clock, so their timestamps are masked in the pipelines it feeds. |
| `span_metrics` (`spanmetrics`) | simulated | Driven by a fake clock and flushed after the fixture, so its timestamps are stable. |

## Not run

Receivers and exporters are read from the config (exporters decide what is priced) but never run:
a passing diff shows what the pipelines output, not that it is delivered. Queues, retries, memory
and network behavior are out of scope.

A processor or connector missing from these tables is unsupported. [Adding a
processor](adding-a-processor.md) describes how to add one; [`otelsight build`](build.md) builds an
otelsight binary from your distribution's `ocb` manifest. A CI test keeps this page in step with
the code: every registered type has a row, and **parity verified** is claimed only for types the
differential test runs.
