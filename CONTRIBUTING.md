# Contributing

Thanks for helping. Issues and pull requests are welcome.

## Setup

Go 1.26 or newer, `git`, and for the action tests `jq`.

```sh
make check     # vet, golangci-lint, go test -race, coverage gate, example suites
make cover     # unit and e2e coverage merged; must be 100.0%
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
  the `pipetest upgrade` report of each example suite in the PR body. Set a `PIPETEST_BUMP_TOKEN`
  secret so that PR starts CI (a `GITHUB_TOKEN` PR does not). By hand: run the script, then
  `make check`.

Adding a component: [docs/adding-a-processor.md](docs/adding-a-processor.md). Design choices:
[docs/decisions.md](docs/decisions.md).
