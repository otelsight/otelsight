# diff

```
pipetest diff --config <head> --fixtures <glob> (--base <git-ref> | --base-config <path>)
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

`--pipeline` is repeatable; the default is every logs, traces and metrics pipeline in either config.

## Cost model

`--cost-per-gb 0.30` prices the output: cost a month = output bytes x volume factor / 10^9 x price.
The volume factor is how many times a month of production traffic is larger than the fixtures:

- `--monthly-input 50TB` is the simplest: how much OTLP your Collectors receive a month (decimal
  `kB` to `PB`, or `KiB` to `PiB`; your vendor's bill or the receivers' `otelcol_receiver_accepted_*`
  metrics tell you). The fixtures stand for that traffic: the factor is that size over their input
  bytes, and the report says "at $0.30 per GB of OTLP output and 50.0 TB of OTLP input a month";
- `--volume-factor N` sets the factor itself for every fixture (fixtures of one minute of one replica:
  60 x 24 x 30 = 43200);
- without it, each fixture recorded by [`pipetest record`](record.md) uses its measured volume (its
  `.volume.json` file), and other fixtures count once.

Amounts from $1,000 up are whole dollars with thousands separators. The report states the basis. Without `--cost-per-gb` the cost columns and rules are off.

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
`<!-- pipetest-diff -->` (the Action finds its comment by it), then a summary table, then one
collapsed `<details>` block per changed pipeline.
