# Two regressions a pipeline review misses

Both changes below look harmless in a config diff and start without an error.
Neither breaks anything you would see right away. otelsight shows what each one
does to the telemetry before it merges.

The pipeline on `main` is [`base.yaml`](base.yaml): the checkout service's traces,
health checks dropped by `filter/health`, and `spanmetrics` turning spans into RED
metrics per route. The fixture, [`fixtures/checkout.otlp.json`](fixtures/checkout.otlp.json),
holds 73 spans: 60 order lookups by 60 users, 4 health checks, 6 database reads and
3 database writes that failed on a statement timeout.

## 1. A cardinality bomb

[`cardinality/collector.yaml`](cardinality/collector.yaml) adds `user.id` to the
`spanmetrics` dimensions, to get latency per customer. Every user becomes its own
series: in production that is one series per user, per route, per status, per bucket.

```sh
otelsight diff --base-config base.yaml --config cardinality/collector.yaml \
  --fixtures fixtures/checkout.otlp.json \
  --fail-on 'series-up>50%,cardinality' --format markdown
```

Exit 1. The comment ([`cardinality/expected.md`](cardinality/expected.md)):

> [!IMPORTANT]
> **Review before merging**
> - **High cardinality** in `metrics/red`: `user.id` (record) went from 0 to 60 distinct values
> - **More series** in `metrics/red`: 6 → 124 (+1967%)

## 2. Error spans dropped silently

[`error-drop/collector.yaml`](error-drop/collector.yaml) also drops spans without
`http.route`, meant for a misconfigured SDK. Database client spans have no route
either, so every failed query is dropped too, and so are the error series of the
RED metrics built from them.

```sh
otelsight diff --base-config base.yaml --config error-drop/collector.yaml \
  --fixtures fixtures/checkout.otlp.json \
  --fail-on 'drop>10%' --format markdown
```

Exit 1. The comment ([`error-drop/expected.md`](error-drop/expected.md)):

> [!IMPORTANT]
> **Review before merging**
> - **Telemetry loss** in `metrics/red`: records out 12 → 4 (-67%)
> - **Telemetry loss** in `traces`: records out 69 → 60 (-13%), error spans 3 → 0
> - **Attributes removed** in `traces`: record `db.operation.name`, `db.system.name`, `error.type`, `server.address`

## In a pull request

The [GitHub Action](../../docs/action.md) or the [GitLab include](../../docs/gitlab.md)
runs the same diff against the PR's base and keeps the comment up to date. The
`expected.md` files are checked by `test/e2e`, so they are what otelsight prints today.
