# Helm: the opentelemetry-collector chart

`otelsight.yaml` points `config` at `values.yaml`, the values file you pass to `helm install`.
otelsight reads its `config` block, merged over the chart's default `memory_limiter` and `batch`.

```sh
cd examples/helm && otelsight run
```

## Recording real traffic

`fanout` writes a second values file that copies what enters your processors to
[`otelsight record`](../../docs/record.md); your own values stay as they are:

```sh
otelsight fanout --config values.yaml --endpoint otelsight-record.observability.svc:4317 --insecure -o otelsight-fanout.yaml
helm upgrade <release> open-telemetry/opentelemetry-collector -f values.yaml -f otelsight-fanout.yaml
# record, then roll back to the values alone
helm upgrade <release> open-telemetry/opentelemetry-collector -f values.yaml
```

`--insecure` is for a recorder reached inside the cluster without TLS, like the one in
[`examples/kubernetes`](../kubernetes).
