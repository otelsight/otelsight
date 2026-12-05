# Helm: the opentelemetry-kube-stack chart

The kube-stack chart deploys several Collectors through the Operator, each under
`collectors.<name>.config`. `otelsight.yaml` picks one with `config: values.yaml#daemon`.

```sh
cd examples/kube-stack && otelsight run
```

## Recording real traffic

`fanout` writes a values file with the same `collectors.daemon.config` path, so Helm merges it
over yours:

```sh
otelsight fanout --config values.yaml#daemon --endpoint otelsight-record.observability.svc:4317 --insecure -o otelsight-fanout.yaml
helm upgrade <release> open-telemetry/opentelemetry-kube-stack -f values.yaml -f otelsight-fanout.yaml
# record, then roll back to the values alone
helm upgrade <release> open-telemetry/opentelemetry-kube-stack -f values.yaml
```
