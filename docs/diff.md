---
title: "otelsight diff: what a Collector config change costs"
description: "otelsight diff compares two OpenTelemetry Collector configs on the same telemetry: records, bytes, attributes, cardinality and monthly cost, with fail-on rules."
---
# otelsight diff

`otelsight diff` runs the same fixtures through two versions of a Collector config and reports what changed: records, bytes, attributes, series and the monthly cost.

```
otelsight diff --config <head> --fixtures <glob> (--base <git-ref> | --base-config <path>)
  [--pipeline <id>]... [--format text|markdown|json] [--fail-on <rules>]
  [--cost-per-gb <usd> [--monthly-input <size> | --volume-factor <n>]] [--set key=value]...
```

Every fixture matching `--fixtures` runs through the base config and the head config, one fresh chain
per fixture. Fixtures are matched to pipelines by signal. Per pipeline the report has:

- records in, records out (base vs head) and the change in percent;
- estimated output bytes: the OTLP protobuf size of the normalized output;
- estimated monthly cost, with the cost model on;
- attribute keys added and removed, per level (resource, scope, record);
- per key, distinct values in base vs head, with a **cardinality warning** when the count grew more
  than 2x and is above 50;
- records whose content changed, with up to 3 examples, and records dropped or new.

Records are matched across versions by trace ID, span ID, timestamps and (for metrics) metric name,
then by order among equal keys.

`--base <ref>` reads the base with `git show <ref>:<path from the repo root>`, so it needs the history
(`fetch-depth: 0` in Actions). If the config does not exist at that ref, every pipeline is reported as
added. A pipeline that exists in one version only is reported as added or removed.
Everything the base reads comes from that ref too: a symlinked config is followed as the ref had it,
and repository files it includes with `${file:path}` (relative to the working directory, as the
Collector reads them) are taken at the ref, so a change to an included file shows in the diff. Files
outside the repository are read as they are. `--base` needs `git` on the PATH; without it, pass the
base as a file with `--base-config`.

`--pipeline` is repeatable; the default is every logs, traces and metrics pipeline in either config.

## Cost model

`--cost-per-gb 0.30` prices the output: cost a month = output bytes x volume factor / 10^9 x price.
The volume factor is how many times a month of production traffic is larger than the fixtures:

- `--monthly-input 50TB` is the simplest: how much OTLP your Collectors receive a month (decimal
  `kB` to `PB`, or `KiB` to `PiB`; your vendor's bill or the receivers' `otelcol_receiver_accepted_*`
  metrics tell you). The fixtures stand for that traffic: the factor is that size over their input
  bytes, and the report says "at $0.30 per GB of OTLP output and 50.0 TB of OTLP input a month" (see
  [below](#how-a-few-kb-become-thousands-of-dollars)).
  Give it per signal when the fixtures' mix of logs, traces and metrics differs from production's
  (a few traces next to many logs would otherwise take the same share):
  `--monthly-input logs=40TB,traces=8TB,metrics=2TB`. Each signal's fixtures then stand for that
  signal's traffic; a signal you leave out uses its measured volume, else 1x;
- `--volume-factor N` sets the factor itself for every fixture (fixtures of one minute of one replica:
  60 x 24 x 30 = 43200);
- without it, each fixture recorded by [`otelsight record`](record.md) uses its measured volume (its
  `.volume.json` file), and other fixtures count once.

Amounts from $1,000 up are whole dollars with thousands separators. Without `--cost-per-gb` the cost
columns and rules are off.

### How a few kB become thousands of dollars

The fixtures are a sample; the cost is for a month of traffic. The report states the scale under the
table, so every figure can be checked by hand:

> Monthly cost at $0.30 per GB of OTLP output and 50.0 TB of OTLP input a month: the fixtures' 15.1 kB
> in and 8.4 kB out (56% of the input) scale to 27.9 TB out a month.

The volume factor is 50 TB / 15.1 kB, about 3.3 billion: each byte of fixture output stands for 3.3 GB a
month, about $1 at $0.30 per GB. 8.4 kB out x 3.3 billion = 27.9 TB, and 27.9 TB x $0.30 per GB = $8,370.
What moves the cost is the share of the input that comes out: a change that keeps 85% instead of 56%
ships 42.6 TB instead of 27.9 TB. Each pipeline's cost is its output in the table times the same
factor (per signal with `--monthly-input logs=...`), once per exporter that ships it.

### Every exporter ships its own copy

A pipeline's output is priced once per exporter that sends it: a vendor plus an archive is two
copies. Give exporters their own price per GB with `--exporter-cost` (by ID or type; the ID wins;
repeatable or comma-separated), and the rest cost `--cost-per-gb`:

```sh
otelsight diff ... --cost-per-gb 0.30 --exporter-cost awss3/archive=0.02 --exporter-cost debug=0
```

Connectors are not exporters here: what a pipeline passes to `routing`, `forward` or `count` is
priced in the pipelines they feed, so nothing is counted twice. When a change adds or removes an
exporter, the report names them (`Exported by: otlp_grpc → awss3/archive, otlp_grpc`).

### Series out

For metrics pipelines the report counts distinct series in the output: metric name and type,
resource, scope and point attributes. That is what a Prometheus-compatible backend stores and
bills by, and what `delta_to_cumulative`, `interval` and `spanmetrics` keep one entry each for, so
`series-up>N%` catches a cardinality jump before it reaches the backend or the Collector's memory.

## Fail-on rules

A comma-separated list. `diff` exits 1 when any rule triggers and lists each violation on stderr.

| rule | triggers when |
|---|---|
| `drop>N%` | records out fell more than N% |
| `grow>N%` | records out grew more than N% |
| `bytes-up>N%` (or `bytes>N%`) | output bytes grew more than N% |
| `bytes-down>N%` | output bytes fell more than N% |
| `cost-up>N%` (or `cost>N%`) | monthly cost grew more than N% |
| `cost-up>$N` | monthly cost grew by more than $N |
| `cost-down>N%` | monthly cost fell more than N% |
| `cost-down>$N` | monthly cost fell by more than $N |
| `series-up>N%` | metric series out grew more than N% (metrics pipelines) |
| `series-down>N%` | metric series out fell more than N% |
| `cardinality` | any cardinality warning |
| `attrs-added` | an attribute key appeared |
| `attrs-removed` | an attribute key disappeared |
| `changed` | a record's content changed |
| `added` | a pipeline exists only in head |
| `removed` | a pipeline exists only in base |

The measure rules skip pipelines that exist on one side only; use `added` and `removed` for those.
The down rules catch the quiet failure (a filter that suddenly drops most data); the up rules catch
the expensive one.

Examples:

```sh
--fail-on 'drop>30%,cardinality,attrs-removed'      # protect signal
--fail-on 'cost-up>$100,bytes-up>20%'                # protect the budget
--fail-on 'drop>10%,grow>10%,changed'                # this change must be a no-op
```

## Formats

`text` for terminals, `json` for scripts, `markdown` for PR comments: it starts with the marker
`<!-- otelsight-diff -->` (the Action finds its comment by it), then a summary table, then one
collapsed `<details>` block per changed pipeline.
