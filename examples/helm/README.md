# Helm: the opentelemetry-collector chart

`pipetest.yaml` points `config` at `values.yaml`, the values file you pass to `helm install`.
pipetest reads its `config` block, merged over the chart's default `memory_limiter` and `batch`.

```sh
cd examples/helm && pipetest run
```

## Recording real traffic

`fanout` writes a second values file that copies what enters your processors to
[`pipetest record`](../../docs/record.md); your own values stay as they are:

```sh
pipetest fanout --config values.yaml --endpoint pipetest-record.observability.svc:4317 --insecure -o pipetest-fanout.yaml
helm upgrade <release> open-telemetry/opentelemetry-collector -f values.yaml -f pipetest-fanout.yaml
# record, then roll back to the values alone
helm upgrade <release> open-telemetry/opentelemetry-collector -f values.yaml
```

`--insecure` is for a recorder reached inside the cluster without TLS, like the one in
[`examples/kubernetes`](../kubernetes).
