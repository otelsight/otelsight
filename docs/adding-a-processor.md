# Adding a processor or connector

pipetest builds components from a registry compiled into the binary
([`internal/engine/registry.go`](../internal/engine/registry.go)). A pipeline that uses a type
outside it fails with exit code 2:

```
processor "spanmetrics" (type spanmetrics) is not supported by pipetest; to add it, see .../docs/adding-a-processor.md
```

pipetest never skips a component silently: the output would not be what the Collector produces.

## Steps

1. Add the module at the pinned release (all core and contrib modules move together):

   ```sh
   go get github.com/open-telemetry/opentelemetry-collector-contrib/processor/<name>processor@v0.166.0
   ```

2. Add its `NewFactory()` to the processor or connector list in `Default()`. Deprecated type aliases
   (like `cumulativetodelta` for `cumulative_to_delta`) register themselves.
3. Check that it is deterministic. If it reads the wall clock, add its output fields to `volatile`
   in the same file so normalization masks them. If it only emits on a timer, it cannot be tested
   in-process yet (see `spanmetrics` in [decisions](decisions.md)).
4. Add a test in `internal/engine/engine_test.go` that feeds a fixture through it, and keep coverage
   at 100% (`make cover`).
5. List it in the README and in `docs/history.md`.

Only public packages can be imported: never an `internal/` package of contrib.
