---
title: "Real telemetry as test fixtures, safely"
description: "Turn real OpenTelemetry traffic into committed test fixtures: record once where telemetry flows, redact PII, and keep CI fast and deterministic."
---
# Getting real telemetry into otelsight

otelsight's tests are only as good as their fixtures. This page is about turning real traffic into
fixtures safely, and about the one rule that keeps CI reliable:

**CI never listens for live traffic.** Recording happens where telemetry already flows (a laptop,
staging, one production replica). The fixtures and their `.volume.json` files are reviewed and
committed, and CI only replays what is in the repository. So test results and cost estimates are the
same on every run, and CI needs no network access to your Collectors.

```
where telemetry flows                    the repository               CI, on every PR
  Collector ──otlp──▶ otelsight record ──▶ fixtures/*.otlp.json ─────▶ otelsight run / diff / lint
                       (or file exporter    *.volume.json                (offline, deterministic)
                        ──▶ otelsight capture)
             once, or refreshed on a schedule, reviewed as a PR
```

## Choose a path

| You have | Do this | Notes |
|---|---|---|
| An app or Collector on your laptop | `otelsight record --out-dir fixtures` and point it at `localhost:4317` / `:4318` | the quickest start |
| A Kubernetes cluster | run [`examples/kubernetes/otelsight-record.yaml`](https://github.com/otelsight/otelsight/blob/main/examples/kubernetes/otelsight-record.yaml) and load the overlay [`otelsight fanout`](fanout.md) writes on one Collector replica; `kubectl cp` the results | image `ghcr.io/otelsight/otelsight` |
| No new ports allowed | a temporary `file` exporter, then `otelsight capture` | see [capture](capture.md) |
| Fixtures that should stay current | the [refresh workflow](https://github.com/otelsight/otelsight/blob/main/examples/workflows/refresh-fixtures.yml): record in staging, open a PR | a self-hosted runner with `kubectl` |

Every pull request comment says where its fixtures came from: `recorded` or `captured` with the day
(the `source` and `recorded_at` fields of the `.volume.json` file), `synthetic` for the samples
`otelsight init` writes, `curated` for anything else. A date months old is the cue to refresh.

### Kubernetes, step by step

```sh
kubectl -n observability create secret generic otelsight-hash-key --from-literal=key="$(openssl rand -hex 32)"
kubectl -n observability apply -f examples/kubernetes/otelsight-record.yaml
# the overlay that copies what enters your processors to the recorder (your config is not edited):
# --insecure: the recorder serves plain gRPC inside the cluster; keep TLS for anything else
otelsight fanout --config deploy/otel/values.yaml --endpoint otelsight-record.observability.svc:4317 --insecure -o otelsight-fanout.yaml
# load it on ONE Collector replica, for example: helm upgrade ... -f values.yaml -f otelsight-fanout.yaml
kubectl -n observability wait pod/otelsight-record --timeout=15m \
  --for=jsonpath='{.status.containerStatuses[?(@.name=="record")].state.terminated.reason}'=Completed
kubectl -n observability cp -c files otelsight-record:/out ./fixtures
kubectl -n observability delete -f examples/kubernetes/otelsight-record.yaml
# take the overlay out of the Collector again
otelsight lint --config deploy/otel/values.yaml --fixtures 'fixtures/*'   # PII scan, fixture-processed
otelsight coverage --config deploy/otel/values.yaml --fixtures 'fixtures/*'  # gaps to fill
git add fixtures && git commit
```

The recorder stops at 5,000 records, 10 minutes or 2 minutes without traffic, whichever comes first,
or on `POST /stop` to its admin port. Its readiness probe is `GET /health`.
[`examples/kubernetes/demo`](https://github.com/otelsight/otelsight/tree/main/examples/kubernetes/demo) adds a demo Collector and telemetrygen
traffic (with fake personal data) to try it end to end.

The fan-out clones every batch for each pipeline: keep it on one replica and only while recording.

## Personal data

Redaction runs **before** anything is written: raw payloads stay in memory, and `.volume.json` holds
counts and bytes only. What is applied:

- **Built-in rules** (unless `--no-default-redact`): values of keys like `password`, `secret`,
  `authorization`, `cookie`, `api_key` and keys ending in `token` (not token counts); emails; bearer
  tokens and JWTs; card numbers (Luhn checked, so order IDs stay); URL query values
  (`?user=[REDACTED]`, the shape stays); IPv4 and IPv6.
- **Your rules**: `--redact key:user.email`, `--redact regex:<pattern>`, and `--redact hash:user.id`
  for values whose cardinality you want to keep.
- **Keyed hashes**: hash rules are HMAC-SHA256 keyed by `$OTELSIGHT_HASH_KEY`. Without the key they
  are plain SHA-256, which a list of likely values (emails, user IDs) reverses, so otelsight warns.
  Keep the key in a secret; the same key gives the same hashes across recordings.
- **Allowlist**: `--keep-keys 'service.name,k8s.*,http.*'` or `--keep-keys-from keys.txt` drops
  every attribute that matches none of the patterns: the strongest guarantee, because a blocklist
  only catches what someone thought of.
- **A team policy**: put the rules in a file and pass `--redact-config`, so laptops, the Kubernetes
  recorder and the refresh workflow all apply the same ones:

  ```yaml
  # otelsight-redact.yaml
  rules: [ "hash:user.id", "key:user.email", "regex:ord-[0-9]{8}" ]
  default_rules: true
  keep_keys: [ "service.name", "k8s.*", "http.*", "url.path" ]   # optional
  ```

### The PII scan

`otelsight lint --fixtures '<glob>'` scans fixtures with the built-in rules (and `--redact-config`)
and fails on values they would still redact. It is **on by default**, in `lint` and in the
[GitHub Action](action.md) (`pii-check: true`), so a raw dump committed by mistake fails its PR.

Fixtures that test your Collector's own redaction need personal data in them. Use values reserved
for documentation, which can never be real and which the scan accepts: emails at `example.com`,
`example.org`, `example.net` or under `.example` / `.test`, and addresses in `192.0.2.0/24`,
`198.51.100.0/24`, `203.0.113.0/24` and `2001:db8::/32`.

The scan finds patterns, not meaning: a name in free text passes. Review before committing.

## Compression

| Where | What otelsight accepts |
|---|---|
| `record`, gRPC | gzip (the `otlp_grpc` exporter's default), zstd, snappy: the same codecs as the otlp receiver |
| `record`, HTTP | gzip, zstd, zlib, deflate, snappy, lz4 |
| `capture` input and fixtures | plain JSON lines; gzip or zstd files; the `file` exporter's `compression: zstd` in both forms |
| `capture -o` | plain, or gzip / zstd when the name ends in `.gz` / `.zst` |

For `file` exporter captures, run the Collector with
`--feature-gates=exporter.file.nativeCompression`: `compression: zstd` then writes a standard `.zst`
file of JSON lines that `zstd -d` opens for review. Without the gate (alpha in v0.166.0) it writes
one length prefixed zstd message per export, which otelsight also reads.

Commit plain JSON fixtures where you can: reviewers see their diffs. Compress only large ones
(`*.otlp.json.zst`), and match them with a glob like `'fixtures/*.otlp.json*'`.

## Measured volume and cost

`record` writes, next to each fixture, the window it listened (first to last request), the records
and bytes it received, and how many records it kept. `capture` does the same, from `--window` or the
span of the record timestamps. `diff` and the Action turn that into a per-fixture monthly volume, so
`--cost-per-gb` estimates cost from real traffic instead of a guessed `--volume-factor`. The window
should cover typical traffic: record a few minutes at a representative time, not a quiet night.

## Before you commit: a checklist

- `otelsight lint --config <collector> --fixtures 'fixtures/*'` passes: the PII scan, and
  `fixture-processed`, which warns when the fixtures look like the pipeline's output rather than
  what enters it.
- Skim the fixtures: `[REDACTED]` where you expect it, nothing that identifies a person or a customer.
- `otelsight run --update`, then review the golden file diffs: they are your pipeline's real output.
- The fan-out is removed from the Collector and the recorder is deleted.
- Refresh on a schedule (weekly or per release) so fixtures follow what your services emit.
