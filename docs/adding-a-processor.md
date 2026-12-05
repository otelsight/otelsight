---
title: "Adding a processor or connector to otelsight"
description: "How otelsight builds OpenTelemetry Collector components from upstream factories, and how to add a processor or connector it does not support yet."
---
# Adding a processor or connector

otelsight builds components from a registry compiled into the binary
([`internal/engine/registry.go`](https://github.com/otelsight/otelsight/blob/main/internal/engine/registry.go)). A pipeline that uses a type
outside it fails with exit code 2:

```
processor "spanmetrics" (type spanmetrics) is not supported by otelsight; to add it, see .../docs/adding-a-processor.md
```

otelsight never skips a component silently: the output would not be what the Collector produces.
The [compatibility matrix](compatibility.md) lists what is supported today. A new type needs a row
there (a test checks it), marked **parity verified** only once an example pipeline runs it in the
differential test.

## Steps

1. Add the module at the pinned release (all core and contrib modules move together):

   ```sh
   go get github.com/open-telemetry/opentelemetry-collector-contrib/processor/<name>processor@v0.166.0
   ```

2. Add its `NewFactory()` to the processor or connector list in `Default()`. Deprecated type aliases
   (like `cumulativetodelta` for `cumulative_to_delta`) register themselves.
3. Check that it is deterministic. If it reads the wall clock, add its output fields to `volatile`
   in the same file so normalization masks them. If it only emits on a ticker, check whether its
   factory takes the clock from the context (`clockwork.FromContext(ctx)`): then add it to `timed`
   with its flush interval and how many flushes show its output, like `spanmetrics`: otelsight
   passes a fake clock in the create context and advances it one interval per flush after the
   fixture. If it takes its time from `time.Now`, otelsight has no clock to drive yet: open an issue.
4. Add a test in `internal/engine/engine_test.go` that feeds a fixture through it, and keep coverage
   at 90% or more (`make cover`).
5. List it in the README.

Only public packages can be imported: never an `internal/` package of contrib.
