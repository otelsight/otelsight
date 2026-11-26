# build

```
pipetest build --manifest <builder-config.yaml> [-o <binary>] [--source <pipetest checkout>] [--keep]
```

Most production Collectors are custom distributions built with the
[OpenTelemetry Collector Builder](https://opentelemetry.io/docs/collector/custom-collector/) (`ocb`).
Their processors can be at another release than pipetest's, or not in contrib at all. `build` reads
the same manifest and compiles a pipetest binary that matches it:

- every Collector core and contrib module at the manifest's release (`dist::otelcol_version`, else
  the version of its core and contrib components);
- every processor and connector of the manifest registered, custom ones included (`gomod` at its
  version, `import` when the package is not the module root), through a generated
  `internal/engine/zz_manifest.go`;
- receivers, exporters and extensions skipped: tests replace them with fixtures and sinks.

```
$ pipetest build --manifest builder-config.yaml
info: building pipetest against Collector v0.166.0 with 12 processors and connectors from builder-config.yaml (9 receivers, exporters and extensions are replaced in tests)
wrote pipetest-otelcol-shop
next: pipetest-otelcol-shop run, and set collector_version: builder-config.yaml in the test file
```

It needs Go and network access to download modules, like `ocb`. Build it once per manifest change
and cache it in CI (key: the manifest's hash), or publish it as an internal release.

`pipetest-otelcol-shop version` prints `pipetest <version>+otelcol-shop` and the release. Set
`collector_version: builder-config.yaml` in the test file so the stock `pipetest` warns when it runs
the suite against another release (see [test file](test-file.md#collector-version)).

A custom processor needs a `NewFactory()` in its package, as `ocb` requires. Processors that read
the wall clock or external state behave as in [adding a processor](adding-a-processor.md): build
them in, then check that their output is stable with `pipetest run` a few times.
