---
title: "otelsight capture: OTLP fixtures with sampling and redaction"
description: "otelsight capture turns OpenTelemetry file exporter output into small, deduplicated test fixtures, with PII redaction by keyed hash, allowlists or regex."
---
# otelsight capture

`otelsight capture` turns the output of the Collector's `file` exporter into small test fixtures: sampled, deduplicated and redacted before anything is written.

```
otelsight capture --input <file-exporter-output> -o <fixture> [--samples n] [--dedup] [--window d]
  [--redact key:<attr-key> | hash:<attr-key> | regex:<pattern>]... [--no-default-redact]
  [--keep-keys patterns] [--keep-keys-from file] [--redact-config policy.yaml]
```

The input is `file` exporter output with `format: json`: plain JSON lines, a gzip or zstd file, or
`compression: zstd` in either of its forms. Run the capture Collector with
`--feature-gates=exporter.file.nativeCompression` so `compression: zstd` writes a standard `.zst`
file (see [compression](getting-real-telemetry.md#compression)). `format: proto` is refused: its
messages do not say which signal they hold.

- `--samples n` keeps at most n records in total, spread evenly over the input (record
  `i * total / n` for i < n), not the first n.
- `--dedup` drops records that are identical once timestamps and trace and span IDs are ignored.
  It runs before sampling.
- `--redact`, repeatable, applies to attribute values at every level (resource, scope, record, span
  events and links, nested maps and lists) and, for `regex`, to the free text services write too:
  log bodies, span names, span status messages and event names:
  - `key:user.email` replaces the value with `"[REDACTED]"`;
  - `hash:user.id` replaces it with the first 12 hex characters of an HMAC-SHA256 keyed by
    `$OTELSIGHT_HASH_KEY` (plain SHA-256, with a warning, without it), stable across runs, so joins
    and cardinality survive;
  - `regex:<pattern>` replaces matches inside string values and bodies with `"[REDACTED]"`.
- Default redaction runs after your rules unless `--no-default-redact`: the values of keys like
  `password`, `secret`, `authorization`, `cookie` and `api_key`, and keys ending in `token` (not
  token counts like `gen_ai.usage.input_tokens`); emails, bearer tokens and JWTs, card numbers
  (Luhn checked), URL query values, IPv4 and IPv6 addresses.
- `--keep-keys` / `--keep-keys-from` keep only attributes whose key matches a pattern (`k8s.*`).
- `--redact-config` reads rules, `default_rules` and `keep_keys` from a team policy file. All the
  details: [personal data](getting-real-telemetry.md#personal-data).
- `--window` is how long the input took to produce; without it, the span of the record timestamps.
  With a window, capture writes `<output>.volume.json` so `diff` estimates cost from real volume.

The output is normalized OTLP JSON lines, one resource per line, ready to commit (gzip or zstd when
`-o` ends in `.gz` or `.zst`). The summary:

```
records in     60
duplicates     20 dropped
records kept   8
redacted       default:sensitive-key 20, default:email 16, default:bearer 8, default:ipv4 16
volume         23.4 kB over 35s (from the first and last record timestamps): fixtures/orders.otlp.json.volume.json
wrote fixtures/orders.otlp.json (logs)
```

Review a capture before you commit it, and run `otelsight lint --fixtures 'fixtures/*'`: the PII
scan fails on values the rules would still redact. The defaults catch patterns, not every secret.

## Collecting fixtures in production

Use only upstream components: a second pipeline that reuses the receiver (a fan-out), samples,
redacts and writes to a rotating file.

```yaml
processors:
  probabilistic_sampler/fixtures:
    sampling_percentage: 1
  redaction/fixtures:
    allow_all_keys: true
    blocked_key_patterns: ['(?i)(password|secret|token|authorization|cookie)']
    blocked_values: ['[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}']
    summary: silent

exporters:
  file/fixtures:
    path: /var/lib/otelcol/fixtures/logs.jsonl.zst
    format: json
    compression: zstd   # with --feature-gates=exporter.file.nativeCompression: a standard .zst file
    rotation:
      max_megabytes: 50
      max_backups: 3

service:
  pipelines:
    logs/app:                       # the real pipeline, unchanged
      receivers: [otlp]
      processors: [memory_limiter, filter/health]
      exporters: [otlp_grpc]
    logs/fixtures:                  # the capture, temporary
      receivers: [otlp]             # the same receiver: a fan-out
      processors: [probabilistic_sampler/fixtures, redaction/fixtures]
      exporters: [file/fixtures]
```

Run that Collector with `--feature-gates=exporter.file.nativeCompression`, then
`otelsight capture --input logs.jsonl.zst --samples 100 --dedup -o fixtures/app.otlp.json`.

Prefer [`otelsight record`](record.md) where you can open a port: it needs no file access on the
Collector and measures the volume while it listens.

Capture what enters the pipeline (before your processors), because that is what otelsight replays.

**Warning: the fan-out costs CPU and memory.** When a receiver feeds several pipelines and any
consumer mutates data (the sampler and redaction both do), the Collector clones every batch for each
pipeline. Enable the capture pipeline temporarily, or on one replica only, and remove it afterwards.
