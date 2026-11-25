# capture

```
pipetest capture --input <file-exporter-output> -o <fixture> [--samples n] [--dedup]
  [--redact key:<attr-key> | hash:<attr-key> | regex:<pattern>]... [--no-default-redact]
```

- `--samples n` keeps at most n records in total, spread evenly over the input (record
  `i * total / n` for i < n), not the first n.
- `--dedup` drops records that are identical once timestamps and trace and span IDs are ignored.
  It runs before sampling.
- `--redact`, repeatable, applies to attribute values at every level (resource, scope, record, span
  events and links, nested maps and lists) and, for `regex`, to log bodies:
  - `key:user.email` replaces the value with `"[REDACTED]"`;
  - `hash:user.id` replaces it with the first 12 hex characters of its SHA-256, stable across runs, so
    joins and cardinality survive;
  - `regex:<pattern>` replaces matches inside string values and bodies with `"[REDACTED]"`.
- Default redaction runs after your rules unless `--no-default-redact`: emails, IPv4 addresses,
  bearer tokens, and the values of keys matching `(?i)(password|secret|token|authorization|cookie)`.

The output is normalized OTLP JSON lines, one resource per line, ready to commit. The summary:

```
records in     60
duplicates     20 dropped
records kept   8
redacted       default:sensitive-key 20, default:email 16, default:bearer 8, default:ipv4 16
wrote fixtures/orders.otlp.json (logs)
```

Review a capture before you commit it: the defaults catch common patterns, not every secret.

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
    path: /var/lib/otelcol/fixtures/logs.jsonl
    format: json
    rotation:
      max_megabytes: 50
      max_backups: 3

service:
  pipelines:
    logs/app:                       # the real pipeline, unchanged
      receivers: [otlp]
      processors: [memory_limiter, filter/health, batch]
      exporters: [otlp]
    logs/fixtures:                  # the capture, temporary
      receivers: [otlp]             # the same receiver: a fan-out
      processors: [probabilistic_sampler/fixtures, redaction/fixtures]
      exporters: [file/fixtures]
```

Then `pipetest capture --input logs.jsonl --samples 100 --dedup -o fixtures/app.otlp.json`.

Capture what enters the pipeline (before your processors), because that is what pipetest replays.

**Warning: the fan-out costs CPU and memory.** When a receiver feeds several pipelines and any
consumer mutates data (the sampler and redaction both do), the Collector clones every batch for each
pipeline. Enable the capture pipeline temporarily, or on one replica only, and remove it afterwards.
