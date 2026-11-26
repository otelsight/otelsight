# Helm: the opentelemetry-kube-stack chart

The kube-stack chart deploys several Collectors through the Operator, each under
`collectors.<name>.config`. `pipetest.yaml` picks one with `config: values.yaml#daemon`.

```sh
cd examples/kube-stack && pipetest run
```

## Recording real traffic

`fanout` writes a values file with the same `collectors.daemon.config` path, so Helm merges it
over yours:

```sh
pipetest fanout --config values.yaml#daemon --endpoint pipetest-record.observability.svc:4317 --insecure -o pipetest-fanout.yaml
helm upgrade <release> open-telemetry/opentelemetry-kube-stack -f values.yaml -f pipetest-fanout.yaml
# record, then roll back to the values alone
helm upgrade <release> open-telemetry/opentelemetry-kube-stack -f values.yaml
```
