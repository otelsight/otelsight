---
title: "otelsight record: record OTLP traffic as fixtures"
description: "otelsight record is an OTLP gRPC and HTTP receiver that saves live OpenTelemetry traffic as redacted test fixtures and a monthly volume, then stops."
---
# otelsight record

`otelsight record` listens for OTLP over gRPC and HTTP, saves what it receives as redacted fixtures with its volume, and stops on its own.

```
otelsight record --out-dir <dir> [--max-records n] [--duration d] [--inactivity-timeout d]
  [--grpc addr] [--http addr] [--admin addr] [--prefix name] [--samples n] [--dedup]
  [--redact rule]... [--no-default-redact] [--cost-per-gb usd]
```

`record` is an OTLP receiver (gRPC on `127.0.0.1:4317`, HTTP on `127.0.0.1:4318`, protobuf or JSON)
that keeps what it receives and turns it into fixtures **with their measured volume**. Point a
Collector's `otlp_grpc` exporter, or an SDK, at it. Its servers are built like the otlp receiver's
(`configgrpc`, `confighttp`), so the exporters' compression works unchanged: gzip (the default),
zstd and snappy on gRPC; gzip, zstd, zlib, deflate, snappy and lz4 on HTTP. In a cluster, use the
`ghcr.io/otelsight/otelsight` image and the
[Kubernetes example](getting-real-telemetry.md#kubernetes-step-by-step).

It stops at the first of `--max-records` (default 10,000), `--duration` (default 5m),
`--inactivity-timeout`, Ctrl-C, or `POST /stop` on the admin address. Then, per signal, it writes:

- `<prefix>.<signal>.otlp.json`: sampled (`--samples`, default 200), deduplicated and redacted like
  [capture](capture.md);
- `<prefix>.<signal>.otlp.json.volume.json`: the window (first to last request), records and bytes
  received, and records kept.

Redaction runs before anything is written, with the same flags as capture (`--redact`,
`--keep-keys`, `--redact-config`, `$OTELSIGHT_HASH_KEY`): see
[personal data](getting-real-telemetry.md#personal-data).

```
logs     received 48,210 records (31.2 MB) in 5m0s, kept 200: fixtures/recorded.logs.otlp.json
         about 269.6 GB a month of OTLP input, $80.87 a month at $0.30 per GB
```

## Measured cost in diff

`diff` and the Action read a fixture's volume file: monthly volume = output bytes x (records received
/ records kept) x (730 hours / window: the average month). An explicit `--volume-factor` wins; fixtures without a volume
file count once (1x). The report says which basis it used.

## Not flaky by design

- **CI never listens for live traffic.** Record once (locally, in staging, or on one replica), review
  and commit the fixtures and volume files. CI reads committed files, so its numbers are the same on
  every run.
- **Readiness without sleeps.** The admin address serves `GET /health` (200 once listening) and
  `POST /stop` (ends the recording), the controls of Weaver's live-check, so scripts wait for health
  instead of sleeping.
- **Bounded stops.** A Collector exporter keeps its gRPC connection open; a stop lets requests in
  flight finish, then closes connections after a short grace, so `record` always exits.
- **Ports.** Use `127.0.0.1:0` to let the OS pick; the chosen addresses are logged.
- otelsight's own tests bind `127.0.0.1:0`, stop on an exact record count with an injected clock, and
  run 50 times under `-race` without a failure.

## Recording from a Collector

Add a temporary pipeline that fans out from the same receiver:

```yaml
exporters:
  otlp_grpc/otelsight:
    endpoint: 127.0.0.1:4317   # where otelsight record listens
    tls:
      insecure: true

service:
  pipelines:
    logs/record:
      receivers: [otlp]          # the same receiver as the real pipeline
      exporters: [otlp_grpc/otelsight]
```

The fan-out warning in [capture](capture.md#collecting-fixtures-in-production) applies: enable it
temporarily or on one replica.

## Semantic conventions

otelsight does not require semantic conventions. To check telemetry against a semconv registry,
yours or the official one, run [Weaver](https://github.com/open-telemetry/weaver)
`weaver registry live-check` next to `record` (both receive OTLP; give them different ports, or
export to both from the Collector).
