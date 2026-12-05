---
title: "Design decisions"
description: "The design decisions behind otelsight, unit tests for OpenTelemetry Collector pipelines: what was chosen, the simplest option first, and why."
---
# Decisions

Choices made where the spec left room, simplest option first.

1. **Go 1.26 and Collector v0.166.0.** The contrib `go.mod` at v0.166.0 says `go 1.26.0`. Core
   and contrib are pinned at v0.166.0; the stable modules follow from it (`pdata`, `confmap` v1.72.0,
   `pkg/ottl` v1.5.0). `internal/version` holds the pin and a test checks it against `go.mod`.
2. **Scope grew on request:** metrics, connectors (`count`, `routing`, `forward`), `upgrade`, `lint`
   and the cost model are in; OpAMP stays on the roadmap. A hosted service was dropped from it
   (2026-12-04): otelsight is a CLI and an Action.
3. **One tree for every signal.** Normalization, diffs, capture and lint work on the OTLP JSON tree
   that pdata marshals, so one implementation serves logs, traces and metrics. pdata is used to feed
   components, to evaluate OTTL and to measure protobuf size.
4. **Normalization.** Equal resources and scopes merge (keyed by their attributes and schema URL),
   empty ones are dropped, attribute lists sort by key everywhere, records sort by time, start time,
   then canonical JSON. JSON keeps `<` and `>` unescaped. Golden files are the indented tree and are
   valid fixtures.
5. **Strict test files without a schema library.** Unknown keys fail through `yaml.v3`
   `KnownFields(true)` with the allowed keys listed. The JSON Schema in `schema/` is for editors; a
   test keeps it in step with the Go types. Validating at runtime would need a new dependency.
6. **Passthrough `batch` and `memory_limiter`.** Their config is unmarshaled and validated, then the
   component is skipped with one info line. They change timing, not content.
7. **Sampler determinism.** `probabilistic_sampler` hashes trace IDs (or the configured attribute)
   with `hash_seed`: no randomness, so the same fixture always samples the same way. A test runs it
   5 times at 50%.
8. **Wall clock fields are masked.** `logdedup` stamps records and attributes with `time.Now`; for
   pipelines that use it, normalization removes record timestamps and masks its four `*_timestamp`
   attributes. The `count` connector uses record timestamps when present, so fixtures with timestamps
   are deterministic.
9. **Timed components run on a fake clock.** `spanmetrics` only emits on a flush ticker and stamps
   the clock, but its factory takes the clock from the create context (`clockwork.FromContext`).
   otelsight passes a `clockwork.FakeClock` starting at `engine.FlushEpoch` (2025-01-01T00:00:00Z),
   and after the fixture advances it one interval per flush, waiting for each export (readiness
   with `BlockUntilContext`, a bounded wait, no sleeps). Flushes run upstream first. Cumulative
   `spanmetrics` gets two flushes, because the Collector exports a new series first as a zero start
   point; delta gets one. Connectors also see a fixed `collector.instance.id` (`otelsight`), which
   `spanmetrics` would otherwise replace with a random UUID. Components that read `time.Now`
   directly (for example `servicegraph`) cannot be driven this way and stay unsupported.
10. **Connectors.** A connector in a pipeline's exporters is built with every pipeline that lists it
    as a receiver, recursively, one instance per (connector, input signal) like the Collector. Every
    pipeline ends in a fan-out to its own sink and its connectors; the fan-out copies batches so a
    mutating consumer never changes what the others see. A test checks one pipeline with `output:`.
11. **Diff record identity.** Records match across versions by trace ID, span ID, timestamp and start
    time (plus metric name), then occurrence order. Processors rarely change those; content changes
    are then visible as "changed" records.
12. **Cardinality is per level.** A key is counted separately at resource, scope and record level.
    Keys that only appear or vanish are reported as added or removed, not as cardinality changes.
13. **A config missing at `--base`** is an empty base: every pipeline is added. This makes the
    Action work on the PR that introduces the config.
14. **Two-sided `--fail-on` rules.** Every measure has an up and a down rule (`grow`/`drop`,
    `bytes-up`/`bytes-down`, `cost-up`/`cost-down`); cost rules take a percentage or an absolute
    monthly amount. Measure rules skip one-sided pipelines, which have `added` and `removed`.
15. **Cost model.** Monthly cost = protobuf bytes x volume factor / 10^9 x price per GB. It is an
    estimate of relative change, not a bill.
16. **`upgrade` rebuilds otelsight.** Components are compiled in, so another Collector release needs
    another build: a copy of the source with `go get` at the target, then both builds write each
    test's normalized output (hidden `outputs` command) and the diff report compares them. It is the
    only command that needs the network.
17. **Lint evaluates conditions where they run:** against the data reaching the processor (the
    pipeline cut before it), not the raw fixture. `where` clauses are extracted from statements by
    splitting at the first ` where ` outside string literals.
18. **100% coverage, measured merged.** Unit tests (`-coverpkg=./...`) and the e2e binary (built with
    `-cover`) write coverage data that `make cover` merges with `go tool covdata`; `main` is covered by
    the e2e runs. Error branches that only a broken host can reach (for example `filepath.Abs`) go
    through package level seams that tests replace; no coverage exclusions.
19. **PR comments read on a phone** (owner requests): verdict first, triggered
    rules in a callout, at most four columns with human units (kB, thousands separators), details
    whose summary is a sentence, and the same four comment behaviors (`update`, `new`,
    `delete-and-new`, `hide-and-new`). The terminal `text` format keeps exact numbers. The rules travel in the report
    (`Report.Failed`), so every format shows them.
20. **The Action is a composite of three scripts** in `action/`, so the e2e tests run them against a
    fake `gh` and check that a second run patches the marked comment instead of posting another.
21. **`record` measures volume, CI never listens** (owner request: real OTLP for costs, not flaky). An
    in-process OTLP receiver (pdata's gRPC services and an HTTP handler, no receiver factory, so the
    caller owns the listeners and tests bind `127.0.0.1:0`) writes fixtures and a `.volume.json`
    file; `diff` turns it into a per-fixture volume factor. Stops are count, time, inactivity,
    signal or `POST /stop`, and are bounded: a client's open gRPC connection is closed after a grace.
22. **Weaver is complementary, not built in.** Its live-check validates semantic conventions; otelsight
    does not require them. `record` borrows its run controls (`GET /health`, `POST /stop`,
    inactivity timeout); the docs show running both. A `lint --weaver-registry` hook can come later,
    verified against the real binary.
23. **`record` builds its servers like the otlp receiver** (`configgrpc`, `confighttp`), so it
    decompresses what Collector exporters send: gzip (the `otlp_grpc` default), zstd and snappy on
    gRPC, and the confighttp set on HTTP. A test registering gzip had hidden that the binary lacked
    it; `test/repo` now checks the binary's own dependencies.
24. **Compressed fixtures are read by magic bytes**: gzip, zstd, and the `file` exporter's length
    prefixed zstd messages (its default without `exporter.file.nativeCompression`). Docs and
    examples run the gate so captures are standard `.zst` files; drop the length prefixed reader
    once the gate is stable. Decompression is capped (`fixture.MaxDecompressed`, 1 GiB).
25. **PII: HMAC hashes, more patterns, allowlist, policy, scan on by default** (owner). Hash rules
    are keyed by `$OTELSIGHT_HASH_KEY`; built-in rules add JWTs, Luhn checked cards, URL query values
    and IPv6; `--keep-keys` drops what is not listed; `--redact-config` shares rules. `lint` and the
    Action scan fixtures by default and fail on values the rules would still redact. Values reserved
    for documentation (RFC 2606, 5737, 3849) pass, so fixtures that test redaction can hold them.
26. **The recording window is first to last request**, not start to stop: idle time before the
    traffic and an inactivity timeout's tail would understate the rate (seen live: 1m1s instead of
    about 35s).
27. **Kubernetes recording**: a Pod with the recorder and a `files` container that keeps `/out` for
    `kubectl cp`, a Service, and a fan-out on one Collector replica. Validated with a real Collector
    and telemetrygen in Docker; kind could not start pods in the build sandbox (nested runc on
    cgroup v1), so the manifests are checked with kubeconform `-strict`.
28. **Releases are verifiable end to end.** release-please cuts versions from conventional commits;
    goreleaser builds, adds SBOMs, signs `checksums.txt` and the image with cosign (keyless, the
    workflow identity), and the workflow attests build provenance. Tags never move (no floating
    `v0`): users pin a release or a SHA. The Action's installer checks the
    SHA-256 and `gh attestation verify` before running a binary. Actions are pinned by SHA.
29. **Compact YAML fixtures** for hand written cases: one signal, a default resource, only the
    fields that matter. Left out times and IDs are derived from the record's position (times from
    2025-01-01, IDs from a hash), so a file always gives the same data; strict keys, like test files.
    Captured fixtures stay OTLP JSON: it is what Collectors emit and what `capture` writes.
30. **`init` writes snapshots, not guesses.** One snapshot test per entry pipeline with a sample
    inline fixture, run once with `--update`: it pins today's behavior so the next change shows as
    a diff. Expectations need intent, so the user adds them. Pipelines it cannot build are named.
31. **Collector version drift is a warning.** `collector_version` (a release or a builder manifest)
    makes `run` warn and `diff` add a note when its minor version differs from otelsight's: results
    may differ, but the tests still say something. Patch releases do not warn.
32. **`k8s_attributes` is a passthrough without a factory.** Without a cluster it can only pass data
    through, and its module would link client-go into the binary. The fixture carries the `k8s.*`
    attributes it would add, as a real capture after the processor does. `tail_sampling` and
    `interval` need no fake clock: they decide or flush on shutdown, which runs after the fixture.
33. **`build` generates one registration file** (`internal/engine/zz_manifest.go`) in a copy of the
    source, like `ocb` generates its `components.go`, and reuses `upgrade`'s rebuild. Collector
    modules go to the manifest's release; other modules stay at their manifest versions.
34. **Collector bumps are PRs, not pushes.** The weekly workflow attaches `otelsight upgrade` reports
    of the examples so upstream behavior changes are read before merging.
35. **A Helm values file is a config.** The chart merges `config` over defaults and presets; of
    those, only the default `memory_limiter` and `batch` reach processors (presets add receivers
    and `k8s_attributes`, both replaced in tests), so otelsight fills in those two and needs no
    helm binary. A rendered ConfigMap stays the exact alternative.
36. **`--monthly-input` beats a raw factor.** People know their monthly volume from the bill; a
    "volume factor" asks them to divide it by fixture bytes. The fixtures' input bytes stand for
    that volume; `--volume-factor` and measured volumes remain for those who have them.
37. **The pitch is what otelsight does**, never what other tools miss: the site, README and design
    system describe otelsight's results (the data kept, the conditions that match, the cost) and
    do not compare it with `otelcol validate` or anything else (owner). Nothing reads as a fault of
    the OpenTelemetry Collector or its components: what otelsight cannot do yet is otelsight's limit.
38. **Recording is an overlay, never an edit.** `fanout` adds pipelines with the same receivers and
    no processors in a second file (`--config`, or a Helm `-f`), because a receiver feeds every
    pipeline that lists it: the recorder sees what the processors see, and removing the file undoes
    everything. Its exporter does not retry, so recording cannot slow the Collector down.
39. **`fixture-processed` needs every record to match.** A processor that sets a value some input
    already has is normal; every record already holding the exact literal it writes is the sign of
    recorded output. Only literal string writes count, to keep false alarms out.
40. **The CLI owns the report and the comment** (`otelsight report`, `otelsight comment github|gitlab`),
    so every CI is a few lines of YAML around two commands, and one Go implementation
    (tested against fake APIs) replaces shell glue per platform. The GitHub Action and the GitLab
    template are thin wrappers. The token only comes from the environment, never a flag.
41. **The name is otelsight** (otelsight.io, the `otelsight` GitHub organization). It says what the
    tool gives (sight of a Collector change before it ships) and where it belongs (OTel), and
    the organization leaves room for the Action, the GitLab template and later tools. Earlier
    entries in `history.md` keep the old name, pipetest.
42. **Search is part of the site's contract.** Every page carries a search `title` (60 characters
    at most once rendered) and a `description` of its own (110 to 160), checked by `test/repo`
    `TestDocsSEO`. The site writes the title, Open Graph and structured data
    (`SoftwareApplication` on the home page, `TechArticle` and breadcrumbs elsewhere) and an
    `llms.txt` from the same descriptions. Fonts are served from otelsight.io, so a visitor's
    browser never calls Google, and the sitemap's dates come from git (`fetch-depth: 0` on the
    otelsight checkout in the site's deploy workflow). URLs stay flat
    (`/diff/`): short, stable, and moving them later would cost the links already indexed.
43. **The logo is a telescope on a tripod with a check in sight** (option 8 of
    `docs/brand/logo-options` in PR #2, owner's choice). Blue `#3d4fc4` with an amber `#f5a623`
    check on light backgrounds, white with the amber check on navy `#1f2a5a`. The files are in
    `docs/assets/brand/` (mark, light and dark lockups, app tile); the site header uses the white
    mark, the favicon and touch icon the tile, and `og.png` the white mark.
44. **The site is Starlight (Astro), the docs stay in `docs/`** (owner, after clickable previews of
    Zensical and Starlight: "Use starlight"). Starlight's grouped, collapsible sidebar and phone
    menu were the reason. `docs/*.md` remain plain Markdown that GitHub renders and `test/repo`
    checks; the site's `scripts/sync-docs.mjs` copies them in at build time (H1 as the page heading,
    the front matter `title` as `<title>`, `--8<--` includes, `x.md` links as `/x/`, the last commit
    as the page date). The landing page is `src/pages/index.astro`; `Head.astro` adds the
    preview image and the JSON-LD; `llms.txt` is an endpoint. URLs are unchanged (`/diff/` ...), and
    so are the asset paths the PR comment uses (`/assets/brand/...`). Node packages are pinned with a
    lockfile and Dependabot; the Go rule on dependencies is about the binary, not the site.
45. **Install the way each team already does** (owner: "We will only have go as installation
    method? I would like to have other good options like homebrew"). goreleaser publishes, from one
    build: a Homebrew cask in `otelsight/homebrew-tap` (`brew install otelsight/tap/otelsight`; a
    cask because goreleaser moved prebuilt binaries from formulas to casks), `.deb` and `.rpm`
    packages, the tarballs and the image. The cask does not strip macOS's quarantine flag: the
    binary is Sigstore signed but not Apple notarized, so the Install page says how to allow it
    once (notarization is a later step). No `.apk`: unsigned, it would need `--allow-untrusted`. mise reads the GitHub releases as they are. The tap
    token comes from the release GitHub App, scoped to the tap; without it the cask upload is
    skipped and the release still completes. Windows is not built yet.
46. **The site lives in [otelsight/otelsight.io](https://github.com/otelsight/otelsight.io)**, the
    docs stay here. Its build checks out this repository (`OTELSIGHT_DIR`, full history for the page
    dates) and reads `docs/` and the `--8<--` includes from it. A push to `main` touching `docs/`
    sends it a `docs-changed` dispatch; a daily build catches the rest (examples the docs include).
    The landing page's title and description are read from `docs/index.md`, the one copy
    `test/repo` checks.
47. **AI helps write and explain tests; it never decides them** (owner asked for AI features and
    chose all four directions: smarter lint, an MCP server, an agent skill, a PR summary). `run`,
    `diff`, `lint`, `--fail-on` and the exit codes never depend on a model, need no API key and stay
    byte-stable. Anything that calls a model is opt-in, sends no fixture records or attribute values,
    and on any failure leaves the result exactly as it would be without it.
48. **Lint like opentelemetry-collector-contrib** (owner request). `.golangci.yml` is contrib's: the
    same linters (gosec, govet enable-all, gocritic enable-all, revive's 25 rules, modernize,
    usetesting, exhaustive, depguard, forbidigo, ...) and the formatters gofumpt and gci. Dropped what
    only applies to contrib: its path exclusions, cloud SDK and semconv denials, feature gate and
    confighttp rules, testifylint. Added: depguard keeps YAML on v4 (rule 4), forbidigo forbids
    `time.Sleep` (tests stub the wait). gosec G306 and G204 are off: otelsight writes test files,
    goldens and fixtures into the user's repository (0644 is intended) and runs git, go and the
    user's own build by design. The Makefile follows contrib's targets too: `misspell` (docs
    included, part of `lint`), `modernize`, `govulncheck` (part of `check`), `test-twice`.
49. **Cost is priced by part, on quantities otelsight measures** (owner asked to compare with open
    source cost tools). A month is 730 hours, the cloud billing convention. An exporter's price is a
    list of parts (ingest, storage x retention, egress, requests, series), each a quantity a month
    times a flat or tiered rate; GB means 10^9 bytes unless `unit:GiB`. Egress uses the output
    compressed with the exporter's own codec, requests its configured batch: both come from the
    config and the fixtures, not from a guess. Tiers apply to an exporter's total over all
    pipelines, each paying its share at the blended rate. No live price lookups and no vendor price
    tables in code: prices drift and output must stay byte-stable; the docs show examples only.
    Series are priced as the fixtures have them, not scaled: series do not grow with traffic the
    way bytes do.
50. **Diff is the product; the comment says what it did not test** (owner, 2026-12-04). The comment
    leads with what can hurt a reviewer (loss, cardinality, series, attributes), cost only when
    priced. Every report names its simulations, because a green diff must never read as proof of
    delivery. Trust is measured, not claimed: `make differential` compares the engine with the
    released `otelcol-contrib` on the examples, as a CI job and on every Collector bump. Onboarding
    is `init --ci`, writing the settings file so CI needs no inputs; no new command was added.
51. **The callout is for regressions; intent is not one** (owner, 2026-12-04, after a second round of
    outside reviews). "Review before merging" lists only what is almost never wanted: error records
    lost (spans, logs, data points of failed spans), a pipeline removed, personal data newly in the
    output, high cardinality, attributes removed. Fewer records or more series are often the point
    of a change, so they stay in the table and in the rules a team sets. For the same reason
    `init`'s starter rules swap `drop>10%` for `errors-down>0%`. The comment also says where each
    fixture came from (recorded or captured with the day, curated, synthetic), and
    `docs/compatibility.md` gives each component's status, with **parity verified** claimed only
    for what the differential test runs (a test enforces it; the tiers were "verified" and "runs"
    until decision 52). A `passthrough:` setting for custom processors
    was declined: it would make a change to that processor look green, and a false green costs
    more than an exit 2.
52. **Observed regressions and potential risks are two callouts** (owner, 2026-12-05, after a third
    round of outside reviews). "Review before merging" holds what the fixtures' output shows, each
    item naming its pipeline, and drops an item a triggered rule already lists. "Potential risks"
    holds what they cannot show: a sampled pipeline (the errors rules skip it, since which errors
    survive is the sampler's choice), no error record to test, exporters changed, a new condition
    no record matches, synthetic fixtures. Error counts are per pipeline and per signal. Metric
    renames, removals and unit changes join the review. The Fixtures line gives records per signal
    and the age of recorded ones: the comment changes daily for those, which the push that updates it
    makes harmless. `init` drops `removed` from its starter rules and seeds its samples with the
    attributes the config reads. `report` takes several configs (one comment, a section each).
    Images per Collector minor (the last six) and `build --to` answer version skew. The tiers are
    parity verified, supported, simulated, unsupported, for the pinned release. Kept on purpose: the
    opt-in Claude summary and the opt-in cost model. Declined: live demo pull requests in a
    separate repository (the demo is `examples/regressions`) and a five-engineer onboarding study
    (not something CI can run).
