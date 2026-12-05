---
title: "otelsight fanout: copy pipeline input to the recorder"
description: "otelsight fanout writes a Collector config overlay that copies what each pipeline receives to otelsight record, so fixtures come from real traffic."
---
# otelsight fanout

`otelsight fanout` writes an overlay for your Collector config that sends a copy of each pipeline's input to `otelsight record`.

```
otelsight fanout --config <collector.yaml | values.yaml | manifest> [--endpoint host:4317]
  [--insecure] [--pipeline <id>]... [-o otelsight-fanout.yaml]
```

To record real traffic, the Collector has to send a copy of what enters its processors to
[`otelsight record`](record.md). `fanout` writes that change as an overlay, so your config itself
is never edited:

```
$ otelsight fanout --config otel/collector.yaml --endpoint otelsight-record.observability.svc:4317 -o otelsight-fanout.yaml
wrote otelsight-fanout.yaml: a config to load as one more --config
```

```yaml
# Load it next to the config, on ONE replica, only while recording:
#   otelcol --config otel/collector.yaml --config otelsight-fanout.yaml
exporters:
  otlp_grpc/otelsight-record:
    endpoint: otelsight-record.observability.svc:4317
    retry_on_failure: {enabled: false}
    sending_queue: {queue_size: 100}
service:
  pipelines:
    logs/otelsight-record:
      receivers: [filelog, otlp]
      exporters: [otlp_grpc/otelsight-record]
```

Per signal, the overlay adds one pipeline with the receivers of your pipelines and **no
processors**. A receiver feeds every pipeline that lists it, so the recorder gets exactly what your
processors receive, and your own pipelines run as before. The recording exporter does not retry
and keeps a small queue, so a slow or absent recorder costs little. It is still in the path of the
shared receivers: when its queue is full it returns an error to them, and your senders may retry,
duplicate or drop data. Record on a canary replica or on isolated traffic, as
`examples/kubernetes/collector-fanout.yaml` does, never on the whole production fleet.

| Your config is | The overlay is | Load it with |
|---|---|---|
| a Collector config | a config | one more `--config` |
| `opentelemetry-collector` Helm values | values under `config:` (or `alternateConfig:`) | one more `-f` on `helm upgrade` |
| `opentelemetry-kube-stack` values (`values.yaml#daemon`) | values under `collectors.daemon.config:` | one more `-f` |
| an `OpenTelemetryCollector` or a ConfigMap | a snippet | merged into `spec.config` by hand, and taken out after |

The exporter keeps TLS on, the Collector's default. The recorder in the
[Kubernetes example](getting-real-telemetry.md#kubernetes-step-by-step) serves plain gRPC inside the
cluster; for that hop, `--insecure` turns TLS off (the overlay says so in its header). Use it only
when the recorder runs in the same cluster.

`--pipeline` records the input of chosen pipelines only. Remove the overlay when the recording is
done. The whole flow, from recording to committed fixtures, is in
[getting real telemetry](getting-real-telemetry.md).
