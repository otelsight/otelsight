---
title: "Project history"
description: "A dated log of what changed in otelsight, unit tests for OpenTelemetry Collector pipelines, and why each change was made."
---
# History

Dated log of what changed and why. **Not auto-loaded** (CLAUDE.md is): `grep` it.
Append one entry per task; a durable rule goes to `CLAUDE.md` or `docs/`.

- 2026-11-25: **v0.1.0, first build.**
  - **What it is.** A CLI that replays OTLP JSON fixtures through Collector pipelines:
    `run` (counts, OTTL `all`/`any`/`none`, snapshots), `diff` (base vs head with `--fail-on`),
    `capture` (sample, dedup, redact), plus `lint`, `upgrade` and a cost model, added at the
    owner's request on top of the spec. Logs, traces and metrics; connectors `count`, `routing`,
    `forward`.
  - **Pins.** Go 1.26.0, Collector core and contrib v0.166.0, `pkg/ottl` v1.5.0, pdata v1.72.0.
  - **Findings.** `cumulativetodelta` is now `cumulative_to_delta` with a deprecated alias, so the
    registry registers aliases. `redaction` with `blocked_values` masks log bodies too. `logdedup`
    stamps `time.Now`, masked. `spanmetrics` flushes on a timer only: left out.
  - **Owner requests during the build.** A PR workflow that runs the example suites and diff on the
    committed fixtures and comments on the PR (`.github/workflows/pipetest-pr.yml`, through the
    repo's own Action built from the PR); two-sided `--fail-on` rules for records, bytes and cost
    (percent or `$` a month) and cost columns in the reports and the Action.
  - **First PR.** `main` has no config yet, so `diff --base` treats a config missing at the ref as
    empty: every pipeline is added.
  - **PR comments that read on a phone** (owner request): verdict line, rule callout, cost
    previous / new / diff columns, footer, and `behavior` (`update`, `new`, `delete-and-new`,
    `hide-and-new`).
  - **Readable comments** (owner feedback from the first PR comment on a phone): four columns at
    most, human units, a verdict sentence, details that say what happened.
  - **No `batch` processor in examples** (owner): it is deprecated; the examples batch in the
    exporter (`sending_queue::batch`). pipetest still accepts it as a passthrough.
  - **`pipetest record`** (owner: real OTLP for costs, not flaky): OTLP gRPC and HTTP receiver,
    fixtures plus `.volume.json`, measured volume in `diff` and the Action. Its tests caught a real
    hang: a client's open gRPC connection blocked `GracefulStop`; stops are now bounded.
  - **Weaver** (owner question): complementary; borrowed its admin controls, no built-in hook yet.
  - **`spanmetrics`** (owner): its factory takes the clock from the context, so pipetest drives it
    with a `clockwork.FakeClock` and fires its flushes after the fixture (two for cumulative: the
    zero start point, then counts), with a fixed `collector.instance.id`. 50 race runs stable.
  - **Real telemetry, PII and compression** (owner). `record` now decompresses what Collector
    exporters send (it rejected the default gzip before: a test had registered gzip itself).
    Fixtures and `capture` read gzip, zstd and the file exporter's framed zstd; `capture --window`
    writes `.volume.json`. PII: HMAC hashes, JWT, card (Luhn), URL query and IPv6 rules,
    `--keep-keys`, `--redact-config`, and a PII scan on by default in `lint` and the Action.
    Image `ghcr.io/paulojmdias/pipetest`, Kubernetes example, refresh workflow, and
    `docs/getting-real-telemetry.md`. Validated live in Docker (kind cannot start pods here):
    otelcol-contrib 0.166.0 with gzip export and the file exporter in both zstd forms, telemetrygen
    with fake PII, nothing leaked. The live run also moved the recording window to first-to-last
    request and the examples to the `otlp_grpc` exporter (the `otlp` alias is deprecated).
  - **Numbers.** 100% statement coverage (unit and e2e merged); the e2e suite checks the CLI golden
    outputs, 5 identical runs, and the Action scripts against a fake `gh`.
  - **Supply chain and hygiene** (owner list, items 1 to 3 and 11): the Action verifies checksums and
    provenance; actions pinned by SHA with Dependabot; cosign signatures, SBOMs and provenance in
    releases; release-please, issue and PR templates, CODEOWNERS, SECURITY.md, Scorecard, a semantic
    PR title check, a SchemaStore catalog entry (submitted upstream by hand), and an mkdocs site
    whose links `test/repo` checks.
  - **Compact YAML fixtures and `pipetest init`** (items 6 and 7): `data:` inline or `.yaml` fixture
    files with derived, stable IDs and times; `init` scaffolds one snapshot test per pipeline.
  - **Version drift, more processors, `build`, and the Collector bump** (items 5, 8, 9 and 10):
    `collector_version` (a release or an `ocb` manifest) warns in `run` and notes in `diff` and the
    Action; `metrics_transform`, `delta_to_cumulative`, `interval`, `span`, `tail_sampling`, and
    `k8s_attributes` as a passthrough; `pipetest build --manifest` (validated with a real build
    that adds `unroll`, which the stock binary rejects); a weekly workflow that bumps the
    Collector with `scripts/bump-collector.sh` and posts `pipetest upgrade` reports in its PR.
  - **Product website** (owner request): the mkdocs site gets a landing page
    (`website/overrides/home.html`, `docs/assets/stylesheets/home.css`): hero with a PR comment,
    the bugs validation misses, how it works, features, the Action snippet. Docs sit under tabs.
    Checked in light, dark and at phone width; deployed to GitHub Pages by `docs.yml`.
  - **Public launch gaps** (owner: "what is missing?"): the repository was private with no
    release, which blocks Pages and every install path; the steps are in CONTRIBUTING.md's launch
    checklist. The site gained Open Graph and Twitter cards (`website/overrides/main.html`,
    `docs/assets/og.png`) and a manual Docs deploy.
  - **Helm and the Operator** (owner: "how can this be used by those who only deploy the
    Collector with Helm charts?"): `config` also reads chart values (`config`, `alternateConfig`,
    kube-stack `collectors.<name>.config`), `OpenTelemetryCollector` resources and rendered
    ConfigMaps, with `file#name`; `examples/helm`, `docs/helm.md`. A live `helm template` render
    was not run here (downloading helm was refused); the chart's ConfigMap shape is unit tested.
  - **Costs at production scale** (owner: examples should show thousands of dollars):
    `--monthly-input 50TB` (and the Action's `monthly-input`) scales the fixtures to the traffic a
    Collector receives; amounts from $1,000 are whole dollars with separators. The demo is now a
    removed health check filter: +$4,813 a month, blocked by `cost-up>$1000`.
  - **Exporters and series** (owner: "does it count memory, or duplicated data?"): pipetest does
    not measure Collector memory (a synthetic run in memory says nothing about it). Two stable
    measures instead: every exporter of a pipeline is priced (`--exporter-cost`, the Action's
    `exporter-costs`; connectors are priced downstream), and metrics pipelines report series out
    with `series-up` / `series-down` rules.
  - **Messaging** (owner): pipetest's copy describes its own results; it compares itself with no
    tool and never presents a gap as a fault of the OpenTelemetry Collector (CLAUDE.md rule 14).
  - **Settings file** (owner: "the CLI should have support for config file"):
    `pipetest.settings.yaml` (named so it is not confused with `--config`, the Collector config, or
    `pipetest.yaml`, the test file) sets flag defaults, top level or per command, found up to the
    repository root, strict keys, paths relative to the file, and a schema `test/repo` keeps in
    step with the flags.
  - **The Action reads the settings file** (owner: "the action should support a config file on
    the repo"): `config` and `fixtures` are optional, only inputs that are set become flags, a
    `settings` input names a file elsewhere, and the cost inputs no longer depend on
    `cost-per-gb` being an input. The repository's own PR workflow uses
    `.github/pipetest.settings.yaml`; the examples and the site show a workflow of one input.
  - **Easier real telemetry** (owner: "how easy will it be with real telemetry?", then "build all
    4"): `--monthly-input` per signal; a `fixture-processed` lint rule for fixtures recorded after
    the processors; `pipetest fanout`, an overlay (config, Helm values or kube-stack values) that
    copies what enters the processors to `record` without editing the config, validated with
    otelcol-contrib 0.166.0 and a live recording in Docker; and `pipetest coverage`, records per
    processor, matches per condition and route, and gaps (`--strict` fails on them). A Helm
    values pipeline that names no receivers now keeps the chart's default ones.
  - **The cost shows its scale** (owner: "how a small output like this cost so big?"): the line
    under the table now says how the fixtures' kB in and out scale to TB a month (also in the text
    format; JSON has `input_bytes` and `monthly_bytes`), and `docs/diff.md` has the worked example.
    The cost now prices the merged output the table shows (at the fixtures' output weighted
    factor), not the sum of each fixture's output, so size and cost move by the same percentage and
    the figures multiply out by hand. The demo moved from $4,813 to $4,412.
  - **CI installs actionlint with `go install`** (pinned, checked against the Go checksum
    database) instead of piping a downloaded script into bash.
  - **CI lints workflows with the `kjanat/actionlint` Action** (owner's choice; pinned by SHA,
    v1.17.1): the repository's workflows, then `examples/workflows` by path (its `files` input
    takes paths, not globs). It replaces the `go install` step.
  - **Examples for every Kubernetes deployment** (owner: "do we have examples for the Helm chart
    and the Operator?"): `examples/operator` (two `OpenTelemetryCollector` resources, tests on
    `collector.yaml#gateway`) and `examples/kube-stack` (`values.yaml#daemon`), next to
    `examples/helm`; each README shows its `fanout` step. All three run in `make examples` and the
    PR workflow, and `TestKubernetesExamples` pins each fanout overlay. Every config plus its
    overlay passes `otelcol-contrib 0.166.0 validate`.
  - **An Examples page** (owner: "create the Examples page"): `docs/examples.md` includes each
    example's files with `pymdownx.snippets` (`check_paths`, so a moved file fails the build), with
    a table of what each shows and the `fanout` step for Helm, kube-stack and the Operator.
  - **GitLab** (owner request): `pipetest report` writes the
    Action's report in Go (byte-identical to the old `run.sh`, durations aside), `pipetest comment
    github|gitlab` posts and updates it (GitHub issue comments and GraphQL, GitLab MR notes;
    behaviors update, new, delete-and-new, and hide-and-new on GitHub), `ci/gitlab/pipetest.yml` is
    an include with inputs (alpine, release archive checked against `checksums.txt`). The Action
    uses both commands; `comment.sh` and the fake `gh` are gone. The template's script runs in the
    e2e tests against a fake GitLab, and ran in `alpine:3.22` with a local release (and failed on a
    tampered checksum). Docs: `docs/gitlab.md`; decision 40.
  - **README up to date** (owner: "is the README fully updated?"): an "In CI" section with the
    settings file, the GitHub workflow and the GitLab include; the `lint` row names the PII scan and
    `fixture-processed`; `report`/`comment` link the Action and GitLab pages; the Examples page is
    linked; the roadmap adds Bitbucket, Azure Repos and a GitLab Catalog component.
  - **A Makefile in the Collector style** (owner: "make targets like collector-contrib, used in
    CI"): `help`, `install-tools` (golangci-lint, goreleaser and the kjanat actionlint pinned, one
    binary per version in `.tools/`), `fmt`, `tidy`, `tidy-check`, `vet`, `lint`, `test`,
    `test-race`, `cover`, `build` (`BIN=`), `examples`, `docs` (a venv), `actionlint`,
    `goreleaser-check`, `check`, `clean`. CI, docs, the PR workflow and the Collector bump call
    them; `.tools` is cached by the Makefile's hash. `tidy-check` found `pflag` listed as indirect.
  - **GitLab page steps:** the code blocks sit inside the numbered list, so the steps read 1, 2, 3 (they restarted at 1 after each block).
  - **CI fix:** setup-go sets `GOTOOLCHAIN=local`, and goreleaser v2.20.3 needs Go 1.27.4 to build: `install-tools` now runs `go install` with `GOTOOLCHAIN=auto`.
  - **Landing page:** the feature card and "How it works" name GitLab next to GitHub.
  - **Renamed to otelsight** (owner: "otelsight vai ser o nome, já comprei o domínio"; the
    `otelsight` organization; the site on otelsight.io): module `github.com/otelsight/otelsight`,
    binary `otelsight`, `otelsight.yaml` test files, `otelsight.settings.yaml`, `OTELSIGHT_*`
    variables, the `<!-- otelsight-diff -->` marker, the Action `otelsight/otelsight`, the image
    `ghcr.io/otelsight/otelsight` and the GitLab include `ci/gitlab/otelsight.yml`. Entries above
    this one keep the name pipetest. CONTRIBUTING's launch checklist starts with the transfer to
    the organization and the custom domain (decision 41).
- 2026-12-01: **SEO audit of otelsight.io** (owner: SEO first class before launch, so the site is
  found quickly). Before: every page had the same description, titles like "build - otelsight",
  no structured data, no `robots.txt`, Google Fonts loaded from Google (render blocking, and a
  call to Google from every visitor), heading order and contrast failures, an unsized logo.
  Now: per-page search titles and descriptions (enforced by `TestDocsSEO`), command pages open
  with a sentence saying what the command does, JSON-LD, `robots.txt`, `llms.txt`, PNG favicon
  and touch icon, self-hosted fonts, git dates in the sitemap, underlined text links. Lighthouse
  on a gzip server like GitHub Pages: home performance 92, `/diff/` 98, SEO 100 on both,
  accessibility 96 (the rest is the theme's search dialog). The console 404s on
  `api.github.com/repos/otelsight/otelsight` end when the repository moves to the organization.
- 2026-12-01: **Logo 8 adopted** (owner: "Let's use the logo number 8"): the telescope with a
  check. The site header, favicon (SVG tile plus 48 px PNG), Apple touch icon, the README title
  and `og.png` use it; `og.png` also still said pipetest, and now shows otelsight and the landing
  page's numbers. The Claude Design site canvas was regenerated with the new name and logo.
- 2026-12-01: **No third-party product names in the docs** (owner: "We don't need to refer
  infracost anywhere"): the README, the Action page, decisions, CLAUDE.md and two code comments
  describe the comment layout on its own terms. The Action page wrote emoji as GitHub shortcodes
  (`:chart_with_upwards_trend:`), which only GitHub renders; the site showed them as text, so the
  docs use the emoji themselves.
- 2026-12-01: **The otelsight logo on the PR comment** (owner: "The comment shouldn't have the logo
  of otelsight?", then "both"). The comment title now starts with the 20 px telescope tile
  (`docs/assets/brand/otelsight-tile-64.png`, served from otelsight.io, a PNG because GitHub's
  image proxy and GitLab both show it); the marker stays the first line, so finding a comment is
  unchanged. The landing page, `og.png` and the README demo show the comment as otelsight[bot]
  with the tile as avatar, as the planned GitHub App will post it.
- 2026-12-01: **otelsight.io moves to Starlight** (owner: "Use starlight"). MkDocs (`mkdocs.yml`,
  `website/overrides`, the Python requirements) is gone; `make docs` builds `website/` with Node and
  the docs workflow uploads `website/dist`. Same URLs, same search titles and descriptions, the
  same JSON-LD, robots.txt and llms.txt; one H1 per page; dates from git.
- 2026-12-01: **Install options** (owner request): Homebrew cask (`otelsight/homebrew-tap`), `.deb`
  and `.rpm` packages from goreleaser (no quarantine stripping on macOS, no unsigned `.apk`), a
  new Install page (Homebrew, container, packages,
  mise, binary, Go, verifying a release), the README and the landing page lead with Homebrew. A
  snapshot release produced the cask and the four packages. To do once the org exists: create
  `otelsight/homebrew-tap` and install the release App on it.
- 2026-12-01: **The site moves to `otelsight/otelsight.io`** (owner request). `website/`, the docs
  workflow and `make docs` leave this repository; the new repository (prepared, pushed once the
  organization exists) builds the same site with the docs synced from here. The infrastructure
  repo's `otelsight/org` stack creates it and serves Pages for otelsight.io from it.
- 2026-12-01: **AI features, step 1: semantic convention fixes in `lint`** (decision 47). The
  `unknown-attribute` finding now reads the fixtures for the other name of a renamed attribute: a
  condition on `http.method` while the data carries `http.request.method` gets "use that"; a
  condition on the new name while services still send the old one says so. Eight more renames
  (network and database migrations).
- 2026-12-01: **AI features, step 2: `otelsight mcp`** (decision 47). A Model Context Protocol server
  over stdio, standard library only (`internal/mcp`: newline-delimited JSON-RPC 2.0, `initialize`,
  `ping`, `tools/list`, `tools/call`). Five tools run the commands in process with `--format json`
  (`run`, `diff`, `lint`, `coverage`, `init`); the result ends with the exit code and its meaning,
  and only exit 2 marks the call as an error, so a failing test reads as an answer, not a fault.
  `docs/mcp.md` has the Claude Code, Cursor, VS Code and container setups.
- 2026-12-01: **AI features, step 3: the agent skill and the Claude Code plugin.**
  `skills/otelsight/SKILL.md` (the lint, run, diff, coverage loop; writing tests and fixtures; the
  rules), `.claude-plugin/plugin.json` (the skill plus `otelsight mcp`) and a `marketplace.json`, so
  `/plugin marketplace add otelsight/otelsight` installs both. `docs/agents.md`; `test/repo` checks
  that the skill, the plugin and `docs/mcp.md` name only tools the server has, and document all.
- 2026-12-01: **AI features, step 4: an opt-in summary in the PR comment.** `report --summary`
  (Action `summary` + `anthropic-api-key`, GitLab `summary`) asks the Claude API, over `net/http`
  (rule 4), for one short paragraph above the table. It sends the diff JSON without record examples
  (numbers and names only), names the model in the block, sits behind its own marker so reports
  without it are unchanged, and on any error is left out with a log line. No model id in the code
  (rule 13): the default is the newest model the Models API lists for the key, `--summary-model`
  picks another.
- 2026-12-01: **Review fixes (Copilot on PR #1).** A timed flush returns the downstream error the
  connector drops (spanmetrics logs it), so a failing processor after it fails the run; metric
  points' `startTimeUnixNano` no longer widens the inferred capture window (a cumulative sum's start
  is process start); the PII scan counts a plaintext value under a `hash:` rule (hashed, redacted
  and documentation values pass); `ParseBytes` refuses a size that overflows once scaled; a
  malformed builder manifest is an error, not an empty import; each Action install gets its own
  directory; the release passes `HOMEBREW_TAP_TOKEN` to goreleaser.
- 2026-12-01: **YAML moves to `go.yaml.in/yaml/v4` (v4.0.0)** (owner request). All 13 importers
  switch; rule 4 names v4. `friendly` reads `yaml.LoadErrors` (v4 deprecates `TypeError`) and drops
  v4's `yaml: ` prefix, so test file errors read as before; two tests follow v4's wording
  ("cannot construct"). v3 stays only as an indirect dependency of the Collector modules.
- 2026-12-01: **Second review round (Copilot on PR #1).** `diff --base` reads everything at the ref:
  a symlinked config follows the ref's link (retargeting it shows), and repository files included
  with `${file:...}` are copied from the ref (a change to an include shows), nested up to 10 deep;
  files outside the repository stay as they are. Without `git`, `--base` says so and points at
  `--base-config` (the distroless image has none; `docs/mcp.md` says so). An allowlist that yields no
  patterns is an error instead of keeping every attribute. Fixtures are checked as OTLP when read, so
  `{"resourceLogs":[1]}` is exit 2, not a panic in the PII scan. `build -o` sets 0755 on an existing
  file. Release PRs run CI with an optional `OTELSIGHT_RELEASE_TOKEN`.
- 2026-12-01: **`--summary` retries** (owner: keep `net/http`, add the retry). A rate limit, a
  timeout, a conflict, a server error and a dropped connection are retried twice, after 1 s and
  2 s or the server's `retry-after` (capped at a minute); the API's `x-should-retry` wins. A
  cancelled run is never retried. Still stdlib only (rule 4).
- 2026-12-01: **Tests use `t.Context()`** (owner request) instead of `context.Background()`, across
  20 test files; the CLI helper became `otelsight(t, args...)`. The fake timed connector keeps
  `context.Background()`: it stands in for component code (spanmetrics flushes without a caller's
  context). No test sleeps: the summary backoff is stubbed, `realSleep` is tested with a zero timer.
  Both rules are a CLAUDE.md gotcha now.
- 2026-12-01: **Lint like contrib** (decision 48). The new `.golangci.yml` found about 210 issues,
  all fixed without changing output: loops index instead of copying large values, shadowed `err`s
  renamed, exhaustive switches, unused receivers, `t.Chdir` in tests, modernize rewrites; gofumpt and
  gci reformatted the tree. Seven specific `nolint`s, each with its reason. New make targets
  `misspell`, `misspell-correction`, `modernize`, `govulncheck`, `test-twice`; govulncheck runs in
  CI, and `go.mod` pins `toolchain go1.26.11` because 1.26.0 carried 36 standard library
  vulnerabilities into CI and releases.
- 2026-12-01: **Third review round (Copilot on PR #1).** A timed connector (spanmetrics) now flushes
  just before its own shutdown, after everything upstream has shut down: `tail_sampling`, which
  decides pending traces on shutdown, used to deliver after the flush, and its spans never became
  metrics. `capture` measures the input's time span before sampling and dedup, so the window (and
  the monthly volume) no longer shrinks with `--samples`. `report --summary` reads the JSON of the
  diff it already ran (hidden `diff --json-out`) instead of running the diff twice. The Kubernetes
  demo uses documentation values, and the fixture refresh PR takes an optional token so it runs CI.
- 2026-12-01: **Fourth review round (Copilot on PR #1).** An allowlist given but empty
  (`keep_keys: []`, `--keep-keys ''`) is refused like an empty file: it would keep every attribute.
  Regex redaction and the PII scan also read span names, span status messages and event names, so a
  bearer token in a status message is no longer a clean fixture. The refresh example checks the
  release checksum and build provenance before running the binary on its privileged runner.
  release-please tags `v0.1.0`, not `otelsight-v0.1.0` (`include-component-in-tag: false`). The
  example workflow also runs when `otelsight.settings.yaml` changes; `docs/fanout.md` says what a
  full recorder queue does to the shared receivers; `docs/helm.md` shows two ways to diff rendered
  charts that compare against a real base.
- 2026-12-03: **Cost model by part** (owner: look at how open source cost tools price, to be more
  accurate). Three conventions taken from them, no code: a month is 730 hours (8760 / 12; it was 30
  days, so measured volumes were 1.4% low); a price is a list of components, each a monthly quantity
  times a rate; rates can be tiered, and tiers apply to the total before each user pays its share.
  `--exporter-cost` keeps `id=price` (ingest per GB) and takes parts: `ingest`, `storage` with
  `retention`, `egress` on bytes compressed with the exporter's own `compression` (measured with the
  codecs the binary links; lz4 is noted and priced uncompressed), `requests` from the exporter's
  `sending_queue::batch` (8192 records by default), `series` per 1,000, tiers (`0.50/10TB:0.25`, a
  first price of 0 is a free allowance) and `unit:GiB`. The cost model turns on with exporter prices
  alone. Reports break a multi-part cost down (`Cost by part`, `cost_components`); `--fail-on`
  stays on the total. `config` now keeps exporter configs for this.
- 2026-12-04: **Diff first: the product is the pull request comment** (owner, after two outside
  product reviews: center on diff, trust, a five minute start; no new commands, nothing removed).
  - **Comment.** A `Review before merging` callout leads: telemetry loss (records or error spans and
    logs out, a pipeline removed), high cardinality, more series, attributes removed, most harmful
    first. A `Series out` column appears when a metrics pipeline is compared. A footer names what
    was simulated (passthroughs, fake clocks) and that receivers and exporters are not run. Cost
    shows only with prices, as before. JSON gains `errors` and `simulated`.
  - **Connector-fed pipelines are compared.** A pipeline without fixtures of its signal that
    receives from connectors gets the fixtures of the pipelines that feed it; before, it was
    skipped, so a `spanmetrics` dimension change never showed. Found while building the demo.
  - **`examples/regressions`**: `user.id` added to `spanmetrics` dimensions (series 6 to 124) and a
    filter whose `== nil` also drops every failed database span. Each case's `expected.md` is the
    rendered comment, checked by `test/e2e`.
  - **`init` sets a repository up**: fixtures/<signal>.yaml, `otelsight.settings.yaml` (config,
    fixtures, test file, `fail-on: [drop>10%, series-up>50%, cardinality]`) and, with `--ci github`,
    the workflow (`--ci gitlab` prints the include). `test-file` became a path flag in settings.
    `diff` without a config names `init`; `record` and `capture` print the next `diff` command.
  - **Differential testing** (`make differential`, a CI job, and the collector-bump workflow): the
    example pipelines in `otelcol-contrib` (checked against its published SHA-256) and in otelsight's
    engine give identical output; 13 pipelines matched on v0.166.0. Time or chance driven components
    are removed from both sides and named. `otlpjsonfile` needs `include_file_name: false`, or it adds
    `log.file.name`.
  - **Docs.** README leads with the regression comment, a five minute path, CI, and what is real vs
    simulated; secondary commands under Advanced; the cost demo moved to `docs/diff.md`.
    `getting-started` is the five minute path; `overview` says what runs, what is simulated, what is
    checked against the Collector and what is estimated. The landing page's search title and
    description drop cost; its hero lives in `otelsight/otelsight.io`, outside this repository.
- 2026-12-04: **Pre-launch trust pass** (owner, after a second round of outside reviews; decision
  51). Owner calls: `errors-down>0%` replaces `drop>10%` in init's rules; no `passthrough:` setting;
  everything stays in this repository.
  - **Errors.** `errors-down` and `errors-up` rules (two-sided, rule 11). Error records now include
    data points of failed spans (`status.code` `STATUS_CODE_ERROR`, `otel.status_code` `ERROR`), so
    the regressions demo flags the RED metrics' error series (4 to 0), not only the error spans.
  - **Callout.** "Review before merging" lists regressions only: errors lost, a pipeline removed,
    personal data newly exposed (the default redaction rules scanned on both outputs: more values
    caught in head), high cardinality, attributes removed. Record drops and series growth stay in
    the table and the rules.
  - **Provenance.** `record` and `capture` write `source` and `recorded_at` into `.volume.json`;
    `init` samples start with `# otelsight: synthetic sample`. The comment's footnote names each
    fixture as recorded or captured (with the day), curated or synthetic, and synthetic samples add
    a note; `init` prints the commands that replace them.
  - **Compatibility matrix.** `docs/compatibility.md`, one row per registered type: verified, runs
    or simulated. `test/differential` checks every type has a row and that verified means the
    differential cases run it.
  - **Action.** `run.sh` checks every input before running (paths, globs, booleans, numbers, base,
    a config or settings file) and lists all problems at once, in annotations and the job summary.
  - **Docs.** The hosted service left the roadmap. Still open: the landing page hero in
    `otelsight/otelsight.io` shows the cost comment.
- 2026-12-04: **The site is back in this repository, with a regression-first hero** (owner: the
  code never reached `otelsight/otelsight.io`). `website/`, the Docs workflow, `make docs` and the
  npm Dependabot entry are restored from before the move (decision 46 rewritten). The hero shows the
  real `examples/regressions/error-drop` comment (errors lost, fail-on rules, Review callout, the
  Simulated and Fixtures lines) instead of the cost one; a card links the compatibility matrix; the
  settings example uses the starter rules. The sidebar gains Compatibility, AI agents and `mcp`.
  The home page title and description now come from `docs/index.md`. Still to do outside this
  repository: the infrastructure `otelsight/org` stack points otelsight.io's Pages at the other
  repository.
- 2026-12-05: **Third review round: findings with severity, sampling, seeded init, several configs,
  per-minor images** (owner scoped the Gemini and ChatGPT asks; decision 52).
  - **diff.** Findings carry a severity (observed or risk), a kind and a pipeline, in Markdown, text
    and JSON (`findings`). Error rules name the signal ("error spans out fell") and skip sampled
    pipelines (`probabilistic_sampler`, `tail_sampling`, upstream through connectors included),
    which get a risk instead. New: metric renamed, removed or unit changed; exporters changed; head
    conditions no record matches (also counted on the Fixtures line); no error records to test.
    The Fixtures line gives records per signal and the age of recorded fixtures. An item a failed
    rule already lists is not repeated, so the demo's duplicate error lines are gone.
  - **init.** Starter rules are `errors-down>0%`, `series-up>50%`, `cardinality`. `lint.Keys` lists
    the attributes a pipeline reads (OTTL conditions and statements, attributes and resource actions,
    spanmetrics dimensions, downstream through same-signal connectors); the samples get a record per
    literal value carrying them.
  - **Compatibility.** Parity verified / supported / simulated / unsupported, for the Collector
    release named on the page (`bump-collector.sh` updates it, a test checks it).
  - **report.** `--config` is repeatable and takes globs; a manifest with several collectors expands
    to each. One marker and title, a `####` section per config, one footer. The Action and GitLab
    `config` inputs take one per line; the settings `config` takes a list for `report` only.
  - **Versions.** `build --to <release>`; `collector-images.yml` (called by the release) builds and
    signs `ghcr.io/otelsight/otelsight:otelcol-0.N` for the last six contrib minors, skipping a minor
    that does not compile. The drift note names the image and the build command. Checked locally:
    `build --to v0.161.0` passes `examples/basic`.
  - **Site.** A shorter lede without the cost clause, the hero re-copied from the regenerated demo,
    a "See the demo" link to `examples/regressions`, the new tier names.
