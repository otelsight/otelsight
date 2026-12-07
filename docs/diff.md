---
title: "otelsight diff: what a Collector config change does"
description: "otelsight diff compares two OpenTelemetry Collector configs on the same telemetry: errors lost, series, cardinality, attributes and exposed data, with rules."
---
# otelsight diff

`otelsight diff` runs the same fixtures through two versions of a Collector config and reports what changed: records, error records, bytes, attributes, series, personal data in the output and, when priced, the monthly cost.

```
otelsight diff --config <head> --fixtures <glob> (--base <git-ref> | --base-config <path>)
  [--pipeline <id>]... [--format text|markdown|json] [--fail-on <rules>]
  [--cost-per-gb <usd> [--monthly-input <size> | --volume-factor <n>]] [--set key=value]...
```

Every fixture matching `--fixtures` runs through the base config and the head config, one fresh chain
per fixture. Fixtures are matched to pipelines by signal. A pipeline without fixtures of its signal
that receives from connectors (`spanmetrics`, `count`, `routing`...) is compared on the fixtures of
the pipelines that feed it, so a change to `spanmetrics` dimensions shows in its metrics pipeline;
any other pipeline without fixtures is reported as skipped. Per pipeline the report has:

- records in, records out (base vs head) and the change in percent;
- error records out, counted per pipeline and per signal (never summed across pipelines): error
  spans (an error status), error logs (severity ERROR or worse) and error data points (data points
  of failed spans: the `status.code` of span metrics, or `otel.status_code`);
- the sampling processors (`probabilistic_sampler`, `tail_sampling`) in the pipeline or upstream of
  it through connectors: which errors survive a sampler depends on it, so the errors rules do not
  fail such a pipeline and the comment lists it as a risk instead;
- metric changes: a metric gone with a new one of the same type and data point keys is **renamed**,
  else **removed**; a metric whose unit changed;
- the exporters that ship it, base and head;
- head's conditions (filter, transform `where`, routing) that base lacks and no fixture record
  matches: the change the fixtures do not exercise;
- estimated output bytes: the OTLP protobuf size of the normalized output;
- estimated monthly cost, with the cost model on;
- attribute keys added and removed, per level (resource, scope, record);
- per key, distinct values in base vs head, with a **cardinality warning** when the count grew more
  than 2x and is above 50;
- records whose content changed, with up to 3 examples, and records dropped or new;
- values the default redaction rules catch in the output (the same rules as the
  [PII scan](lint.md)): a rule that catches more in head than in base means the change exposes data,
  for example by removing a redaction or attributes processor.

Records are matched across versions by trace ID, span ID, timestamps and (for metrics) metric name,
then by order among equal keys.

`--base <ref>` reads the base with `git show <ref>:<path from the repo root>`, so it needs the history
(`fetch-depth: 0` in Actions). If the config does not exist at that ref, every pipeline is reported as
added. A pipeline that exists in one version only is reported as added or removed.
Everything the base reads comes from that ref too: a symlinked config is followed as the ref had it,
and repository files it includes with `${file:path}` (relative to the working directory, as the
Collector reads them) are taken at the ref, so a change to an included file shows in the diff. Files
outside the repository, and files git does not track (an ignored secret), are read as they are, the
same on both sides. `--base` needs `git` on the PATH; without it, pass the base as a file with
`--base-config`.

`--pipeline` is repeatable; the default is every logs, traces and metrics pipeline in either config.

## What the pull request comment shows

1. A verdict line: how many pipelines changed and the records out (the cost change first when
   priced).
2. The `--fail-on` rules that triggered, if any.
3. **Review before merging**: regressions observed in the fixtures' output, each naming its
   pipeline, most harmful first: error records lost, a pipeline removed, personal data newly
   exposed, a metric renamed or removed or its unit changed, high cardinality, attributes removed.
   An item a triggered rule already lists for that pipeline is not repeated. A change within
   bounds, like a filter that drops more records on purpose or a few more series, is in the table
   and in the rules you set, not here, so the callout does not cry wolf.
4. **Potential risks**: what the fixtures cannot show, or a change worth a second look: errors not
   checked in a sampled pipeline, a pipeline with an errors rule but no error record in its
   fixtures, exporters changed (the data goes somewhere new), a new condition no record matches,
   and synthetic fixtures.
5. Notes, for example a Collector version drift.
6. The table: records out, output size, and series out or monthly cost when they apply.
7. Two footnotes: what was simulated (see the [compatibility matrix](compatibility.md)), and what
   the fixtures hold: records per signal, then where each came from: `recorded` or `captured` with
   the day and its age (from the `.volume.json` file [`record`](record.md) and
   [`capture`](capture.md) write), `synthetic` (an `init` sample), or `curated` (anything else),
   and how many new conditions match no record.
8. One collapsed block per changed pipeline, then the footer.

The JSON format (`--format json`) has the same items under `findings`, each with its `severity`
(`observed` or `risk`), `kind`, `pipeline` and `text`.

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
  60 x 730 = 43800, a month being 730 hours as cloud price lists count it);
- without it, each fixture recorded by [`otelsight record`](record.md) uses its measured volume (its
  `.volume.json` file), and other fixtures count once.

### Example: a filter removed

Someone removes the health check filter to debug a probe and forgets to put it back. The tests still
pass, but every kubelet health check now ships. Priced at 50 TB of input a month, the diff blocks the
merge (`examples/basic`):

```console
$ otelsight diff --base-config collector.yaml --config collector.no-health-filter.yaml \
    --fixtures 'fixtures/*.otlp.json' --format markdown \
    --cost-per-gb 0.30 --monthly-input 50TB --fail-on 'cost-up>$1000'
```

> :chart_with_upwards_trend: **Monthly estimate up $4,412** ($8,370 → $12,782)<br>
> 1 of 2 pipelines changed. Records out: 39 → 67 (+72%).
>
> | Pipeline | Records out | Output size | Monthly cost |
> |---|--:|--:|--:|
> | logs/app | 28 → 56 (+100%) | 6.1 kB → 10.5 kB (+73%) | $6,061 → $10,473 (+$4,412) |
> | traces | 11 | 2.3 kB | $2,309 |

With prices, the verdict leads with the monthly change and the table gains a cost column; without
them, neither appears.

Amounts from $1,000 up are whole dollars with thousands separators. Without `--cost-per-gb` or
`--exporter-cost` the cost columns and rules are off.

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

### Price by part: storage, egress, requests, series and tiers

A destination rarely bills one price per GB. Give an exporter its price list instead, part by part;
the parts it leaves out cost nothing:

```sh
otelsight diff ... --cost-per-gb 0.30 \
  --exporter-cost 'otlp_grpc/vendor=ingest:0.50/10TB:0.30/50TB:0.25,egress:0.09' \
  --exporter-cost 'awss3=storage:0.023,retention:90d,requests:0.005,unit:GiB' \
  --exporter-cost 'prometheusremotewrite=series:0/10k:0.10'
```

| part | per | quantity a month |
|---|---|---|
| `ingest` | GB | the OTLP output (protobuf, uncompressed), what `--cost-per-gb` prices |
| `storage` | GB-month | the output kept `retention` (like `30d` or `720h`): a month of output x retention / 730 hours |
| `egress` | GB | the output on the wire, compressed with the exporter's `compression` (gzip by default for `otlp_grpc` and `otlp_http`, none for the others) |
| `requests` | 1,000 requests | records out / the exporter's batch (`sending_queue::batch::min_size`, in records or, with the `bytes` sizer, bytes; 8192 records by default) |
| `series` | 1,000 series | distinct series out (metrics), as the fixtures have them: not scaled by the volume |

- **Tiers:** `0.50/10TB:0.30/50TB:0.25` is $0.50 per GB up to 10 TB a month, $0.30 up to 50 TB, $0.25
  above. A first price of 0 is a free allowance (`series:0/10k:0.10`: the first 10,000 series free).
  Byte parts take sizes, `requests` and `series` take counts (`10k`, `1M`). An exporter's tiers apply
  to what it ships over every pipeline, and each pipeline pays its share at the blended rate.
- **`unit:GiB`** reads the GB above as 2^30 bytes, as AWS bills; the default is 10^9.
- **Egress is measured, not guessed:** otelsight compresses the output with the exporter's codec
  (gzip, zstd, snappy, deflate, zlib). The fixtures' output is one batch, and a production batch of
  thousands of records compresses at least as well. For a codec it cannot reproduce (`lz4`), the
  report says so in a note and prices egress on uncompressed bytes.
- A plain number, `awss3/archive=0.02`, is still the `ingest` price per GB.

With more than one part, the report breaks each pipeline's cost down (`Cost by part`, and `cost part`
lines in text): quantity and amount per part and exporter, base to head. The JSON carries the same
as `cost_components`.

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
| `errors-down>N%` | a pipeline's error records out (spans, logs or data points) fell more than N% (`errors-down>0%`: any lost); not checked where it samples |
| `errors-up>N%` | a pipeline's error records out grew more than N%; not checked where it samples |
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
| `cardinality` | any cardinality warning: a key's distinct values grew more than 2x to more than 50, new pipelines included |
| `attrs-added` | an attribute key appeared |
| `attrs-removed` | an attribute key disappeared |
| `changed` | a record's content changed |
| `added` | a pipeline exists only in head |
| `removed` | a pipeline exists only in base |

The measure rules, `attrs-added` and `attrs-removed` skip pipelines that exist on one side only; use
`added` and `removed` for those. `cardinality` still checks a new pipeline, counting from zero: a
key with more than 50 values in it triggers.
The down rules catch the quiet failure (a filter that suddenly drops most data); the up rules catch
the expensive one. `errors-down` is the sharpest of them: dropping health checks is a choice,
dropping the failed requests is almost never one. `otelsight init` starts with
`errors-down>0%, series-up>50%, cardinality`; add `removed` to block a retired pipeline and
`drop>N%` when every record matters (a removed pipeline still shows under "Review before merging").

Examples:

```sh
--fail-on 'errors-down>0%,cardinality,removed'      # never lose an error (init's default, with series-up>50%)
--fail-on 'drop>30%,cardinality,attrs-removed'      # protect signal
--fail-on 'cost-up>$100,bytes-up>20%'                # protect the budget
--fail-on 'drop>10%,grow>10%,changed'                # this change must be a no-op
```

## Formats

`text` for terminals, `json` for scripts, `markdown` for PR comments: it starts with the marker
`<!-- otelsight-diff -->` (the Action finds its comment by it), then a summary table, then one
collapsed `<details>` block per changed pipeline.
