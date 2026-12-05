# The OpenTelemetry Operator

`collector.yaml` holds two `OpenTelemetryCollector` resources, as kept in git. `otelsight.yaml`
picks the gateway with `config: collector.yaml#gateway` and tests its `spec.config`. No cluster
or Operator is needed.

```sh
cd examples/operator && otelsight run
```

## Recording real traffic

A manifest has no overlay file, so `fanout` prints a snippet to merge into `spec.config`: one
exporter and one pipeline per signal, with your receivers and no processors.

```sh
otelsight fanout --config collector.yaml#gateway --endpoint otelsight-record.observability.svc:4317 --insecure
```

Add the printed `exporters` entry and the `*/otelsight-record` pipelines to the gateway's
`spec.config`, apply it, record, then revert the commit. The Operator rolls the Collector both
times.
