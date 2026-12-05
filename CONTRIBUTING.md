# Contributing

Thanks for helping. Issues and pull requests are welcome.

## Setup

Go 1.26 or newer and `git`. Every CI step is a make target, as in the
Collector repositories, so what passes locally passes in CI. `make help` lists them all:

```sh
make install-tools   # pinned golangci-lint, goreleaser, actionlint, misspell and govulncheck in .tools/
make check           # what CI runs: tidy-check, lint, govulncheck, test-race, cover (100%), examples
make fmt             # gofumpt and gci, as .golangci.yml configures them
make lint            # go vet, misspell (docs too) and golangci-lint, with contrib's rules
make modernize       # apply the modernize fixes in place
make test-twice      # every test twice, uncached: catches flaky tests
make actionlint      # the workflows, the example ones included
go test ./test/e2e -update   # rewrite the CLI golden outputs after an intended change
```

## Rules

- **100% statement coverage** on all Go code, unit and e2e merged (`make cover`). A change below is
  not done. Prefer a real test; use a package level seam only for errors that a test cannot provoke.
- **No new heavy dependencies.** Collector core and contrib modules, `cobra`, `yaml.v3`, the standard
  library.
- **One Collector release for every module.** Bump them together and update `internal/version`.
- **Errors wrap their context:** `fmt.Errorf("test %q: %w", name, err)`.
- **No em or en dashes** in docs, comments or output (a test enforces it).
- **Deterministic output.** Anything that reaches a golden file must be byte-stable across runs.
- **Conventional commits** (`feat:`, `fix:`, `docs:`, `test:`, `ci:`): PR titles are checked, and
  release-please turns them into the changelog and the next version. Merging its release PR tags
  the release; goreleaser then builds, signs (cosign keyless) and attests the binaries and image.
- Workflow actions are pinned by commit SHA with the tag in a comment; Dependabot bumps them.
- **Collector releases** arrive as a weekly PR from `.github/workflows/collector-bump.yml`: it runs
  `scripts/bump-collector.sh <release>` (every core and contrib module, `internal/version`) and puts
  the `otelsight upgrade` report of each example suite in the PR body. Set a `OTELSIGHT_BUMP_TOKEN`
  secret so that PR starts CI (a `GITHUB_TOKEN` PR does not). By hand: run the script, then
  `make check`.
- **The site** (otelsight.io) is built from `docs/` by the
  [otelsight.io](https://github.com/otelsight/otelsight.io) repository. A push to `main` that
  touches `docs/` asks it to rebuild through a `SITE_DISPATCH_TOKEN` secret (a token that can send
  `repository_dispatch` to otelsight.io); without it the site picks the change up on its daily build.
- **Release PRs** come from release-please; an `OTELSIGHT_RELEASE_TOKEN` secret (contents and pull
  requests write) makes them run CI like any other PR.

Adding a component: [docs/adding-a-processor.md](docs/adding-a-processor.md). Design choices:
[docs/decisions.md](docs/decisions.md).

## Launch checklist (repository settings)

Settings no file can hold, in this order:

1. Make `otelsight/otelsight` and `otelsight/otelsight.io` public: `go install`, the Action, the
   image, release downloads, provenance checks, Scorecard and Pages all need it, and the site's
   build checks out this repository.
2. Secrets on this repository: `HOMEBREW_TAP_TOKEN`, `OTELSIGHT_RELEASE_TOKEN`,
   `OTELSIGHT_BUMP_TOKEN` and `SITE_DISPATCH_TOKEN` (see Rules above).
3. In `otelsight.io`: Settings, Pages, Source: **GitHub Actions**; Custom domain: `otelsight.io`,
   then Enforce HTTPS. At the registrar, point the apex at GitHub Pages (`A` records
   185.199.108.153, .109, .110 and .111, `AAAA` 2606:50c0:8000::153 to 8003::153) and verify the
   domain for the organization. Then run its Deploy workflow once by hand.
4. Settings, Actions, General: allow GitHub Actions to create and approve pull requests
   (release-please, the Collector bump).
5. Merge release-please's PR to cut `v0.1.0`; check that the `ghcr.io/otelsight/otelsight`
   package is public.
6. Optional: otelsight.io as the repository website, topics (`opentelemetry`,
   `opentelemetry-collector`, `ci`, `finops`), the SchemaStore entry
   (`schema/schemastore-catalog.json`).
