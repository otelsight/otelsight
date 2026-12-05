# CLAUDE.md: otelsight

Rules every task needs. At the end of a task: an entry in `docs/history.md`, and a
durable rule here (or in `docs/decisions.md`) only if it is short.

## What this is

An open source Go CLI that unit tests OpenTelemetry Collector pipeline configs in CI. It
replays OTLP JSON fixtures through the processors and connectors of a pipeline, built in
memory from upstream factories, and checks the output: `run` (counts, OTTL `all`/`any`/`none`,
snapshots), `diff` (base vs head, `--fail-on`, cost model), `init`, `capture`, `record`, `fanout`,
`lint`, `coverage`, `upgrade`, `report`, `comment`, `mcp`, plus a composite GitHub Action and a GitLab
include that keep one PR comment or MR note. User docs in `README.md` and `docs/`, the choices
in [`docs/decisions.md`](docs/decisions.md), the log in [`docs/history.md`](docs/history.md)
(not auto-loaded: grep it). `test/repo` keeps this file under 8 KB.

## Always-on rules

1. **100% statement coverage** on all Go code, unit tests and the e2e binary merged
   (`make cover`). A change below 100% is incomplete. Prefer a real test; a package seam
   (`var absPath = filepath.Abs`) only for errors a test cannot provoke as root. No exclusions.
2. **One Collector release for every module** (core and contrib v0.166.0 today; the stable
   modules follow): `scripts/bump-collector.sh` moves them and `internal/version` together.
3. **Never import contrib `internal/` packages**; only public factories and `pkg/ottl`.
4. **No new heavy dependencies:** Collector modules, `cobra`, `go.yaml.in/yaml/v4`, stdlib.
5. **Output is byte-stable.** Anything that reaches a golden file or a diff goes through
   `fixture.Doc.Normalize`; wall clock fields of a component are masked via `volatile` in
   `internal/engine/registry.go`. `TestDeterminism` runs the suite 5 times.
6. **Never skip a component silently.** Unknown types fail with `UnsupportedError` (exit 2)
   pointing at `docs/adding-a-processor.md`; passthroughs: `batch`, `memory_limiter`, and `k8s_attributes` (no factory: `external`).
   `batch` is deprecated (exporter `sending_queue::batch` replaces it): never use it in examples.
7. **Exit codes:** 0 ok, 1 test failure or `--fail-on`, 2 usage, config or setup error.
8. **Errors wrap their context:** `fmt.Errorf("test %q: %w", name, err)`.
9. **No em or en dashes** in docs, comments or output (`test/repo` enforces it).
10. **The PR comment starts with `<!-- otelsight-diff -->`** and keeps one layout
    (verdict, rule, review and risk callouts, table, details, footer). Changing the Markdown means updating
    `test/e2e/testdata/golden` (`go test ./test/e2e -update`) and the README demo.
11. **`--fail-on` rules are two-sided** (`drop`/`grow`, `bytes-up`/`bytes-down`,
    `cost-up`/`cost-down`, `series-up`/`series-down`); a new measure gets both and a row in `docs/diff.md`.
12. **Fixtures hold no real personal data.** Redaction runs before anything is written; the PII
    scan (`lint`, the Action) is on by default. Test data uses documentation values
    (`example.com`, `192.0.2.0/24`), which the scan accepts.
13. Never include a model identifier in commits, PRs or code.
14. **Copy promotes otelsight, never knocks others:** no comparisons with `otelcol validate` and
    nothing that reads as a fault of the OpenTelemetry Collector; a gap is otelsight's own limit.

## Layout

```
cmd/otelsight/         main: os.Exit(cli.Execute(...)); main_test re-executes itself
internal/cli/          cobra commands, otelsight.settings.yaml; upgrade seams
internal/config/       Collector config via confmap (env, --set; Helm values, manifests), test file
internal/engine/       registry, graph (processors, connectors, fan-out, sinks), Run
internal/fixture/      OTLP JSON and compact YAML, pdata, Doc tree, Normalize, Records
internal/assert/       OTTL conditions (ottllog, ottlspan, ottldatapoint), count checks
internal/snapshot/     golden files, unified diff
internal/runner/       a test file: fixture, engine, expect, snapshot
internal/diff/         base vs head, cost, fail-on rules, text/markdown/json, git show
internal/comment/      PR comments (GitHub REST + GraphQL) and MR notes (GitLab), found by marker
internal/capture/      sampling, dedup, redaction
internal/record/       OTLP receiver (configgrpc/confighttp servers), /health, /stop, bounded stop
internal/mcp/          MCP server over stdio (stdlib JSON-RPC); tools in cli/mcp.go
internal/human/        thousands separators, kB/MB
internal/lint/         findings over config + fixtures; coverage (per processor, condition, route)
internal/scaffold/     init (a snapshot test per entry pipeline), fanout (the recording overlay)
internal/upgrade/      rebuild at another release (upgrade) or from an ocb manifest (build)
internal/version/      otelsight and Collector versions
action.yml, action/    composite Action: install.sh, run.sh (otelsight report); comment via otelsight comment
ci/gitlab/             GitLab CI include (inputs; runs report and comment)
examples/              basic, connectors, regressions (demo, e2e-checked), helm, kube-stack, operator, kubernetes, workflows
Dockerfile             distroless image, built by goreleaser dockers_v2
scripts/               bump-collector.sh (weekly collector-bump), differential.sh (otelcol-contrib vs engine)
website/               otelsight.io (Starlight); scripts/sync-docs.mjs syncs docs/
schema/                test file and settings schemas (editors; kept in step by test/repo)
test/e2e/              builds the binary; CLI goldens; Action and GitLab scripts against fake APIs
test/differential/     same output as otelcol-contrib (skipped unless scripts/differential.sh runs it)
test/repo/             CLAUDE.md budget and links, dashes, schema vs Go types
```

## Gotchas

- **Go 1.26** (contrib v0.166.0 requires it). Older `golangci-lint` builds refuse the module:
  use v2.15+ (CI pins it).
- **Type aliases:** contrib renamed `cumulativetodelta` to `cumulative_to_delta`; `add()` in
  the registry registers a factory's `DeprecatedAlias()` too.
- **`redaction` `blocked_values` masks log bodies too**, not only attributes.
- **`logdedup` stamps `time.Now`** and flushes on Shutdown: the engine collects sinks after
  shutting down, and its timestamps are masked. **`spanmetrics` flushes on a ticker**: it runs on
  a fake clock from the create context, flushed at shutdown once upstream has stopped (`timed`, decisions 9).
- **Build order is downstream first**, so `Start` runs downstream first and `Shutdown` in
  reverse (upstream first), like the Collector.
- **`routing` needs a router consumer:** connectors always get `connector.New*Router`.
- **`git show` needs history:** the Action and `diff --base` need `fetch-depth: 0`. A config
  missing at the ref is an empty base (`diff.ErrNotInBase`): everything is "added".
- **JSON encoding** goes through `fixture.marshal` (sorted keys, no HTML escaping), never
  `json.Marshal`, or `<masked>` becomes `<masked>`.
- **CLI goldens mask** durations and temp dirs; regenerate with `go test ./test/e2e -update`
  and review the diff.
- **Coverage gate:** `go test -cover -coverpkg=./... ./... -args -test.gocoverdir=...` plus
  `OTELSIGHT_E2E_COVERDIR` for the e2e binary, merged with `go tool covdata`.
- **`record` in CI: never.** Recordings are committed (fixture plus `.volume.json`); tests bind
  `127.0.0.1:0`, stop by record count, inject the clock. `grpc` `GracefulStop` waits for clients
  that keep connections open: always pair it with a forced `Stop` after a grace.
- **Compression codecs must be linked by the binary**, not just a test: `test/repo` checks
  `go list -deps ./cmd/otelsight`. Exporters are `otlp_grpc` (`otlp` is a deprecated alias).
- **actionlint runs shellcheck** on `run:` scripts in CI: have `shellcheck` on PATH locally too.
- **Releases:** release-please on `main`, then goreleaser (cosign, SBOM) and provenance. Actions are
  pinned by SHA (`# vX` comment); resolve annotated tags to the commit (`^{}`).
- **Tests:** `t.Context()`, not `context.Background()`; no real sleeps (inject the clock).
- **Fork PRs**: read-only token, the comment fails, the job summary keeps the report.
