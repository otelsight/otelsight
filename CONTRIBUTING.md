# Contributing

Issues and pull requests are welcome. For anything larger than a small fix, please open an issue
first so the approach can be agreed on before you spend time on it. Security issues go through
[SECURITY.md](SECURITY.md), not public issues.

## Local Testing

You need Go 1.26 or newer and `git`. Every CI step is a `make` target, so what passes locally
passes in CI. Run these from the root of the repository:

1. Build otelsight:

   ```shell
   make build
   ```

   The binary is written to `bin/otelsight` (`make build BIN=path` puts it elsewhere).

2. Run it against an example suite:

   ```shell
   cd examples/basic
   ../../bin/otelsight run
   ```

   `make examples` runs every example suite the same way.

3. Lint your changes:

   ```shell
   make lint
   ```

   This runs `go vet`, `misspell` (docs included) and `golangci-lint` with the pinned versions
   that `make install-tools` installs into `.tools/`.

4. Run the tests:

   ```shell
   make test
   ```

   If you changed CLI output on purpose, regenerate the golden files and review the diff:

   ```shell
   go test ./test/e2e -update
   ```

5. Run everything CI runs before opening a pull request:

   ```shell
   make check
   ```

## Pull-requests

### Title guidelines

Pull requests are squash merged, so the title becomes the commit message and the changelog entry.
Titles follow [Conventional Commits](https://www.conventionalcommits.org/), with an optional scope,
and are checked by CI. For instance:

    fix(diff): count dropped spans per pipeline

The type sets the next version: `feat` is a minor release before 1.0, `fix` a patch, and
`docs`, `test`, `ci`, `build` and `chore` do not release on their own.

### Description guidelines

Fill in the pull request template. When your PR closes an issue, prefix the issue with one of the
keywords `Resolves`, `Fixes` or `Closes` so GitHub
[links and closes it](https://docs.github.com/en/issues/tracking-your-work-with-issues/linking-a-pull-request-to-an-issue#linking-a-pull-request-to-an-issue-using-a-keyword)
on merge.

### AI-assisted contributions

If you use an AI tool to help author a pull request, you (the human) are still responsible for the
change and for writing the PR description and any comments on issues or PRs. Disclose substantial
AI help with an `Assisted-by:` commit trailer, never `Co-authored-by:`. The PR template has an
authorship checkbox that you must check yourself. See [AGENTS.md](AGENTS.md) for the rules that
apply to AI agents.

## Adding a processor or connector

See [docs/adding-a-processor.md](docs/adding-a-processor.md).

## General Recommendations

- Keep statement coverage at 90% or more, unit and e2e tests merged (`make cover`). New code comes
  with tests that exercise it.
- Output that reaches a golden file or a diff must be byte-stable across runs.
- Core and contrib Collector modules move to one release together: use
  `scripts/bump-collector.sh <release>`, which also updates `internal/version`. A weekly workflow
  opens that PR.
- Import only public Collector factories and `pkg/ottl`, never contrib `internal/` packages.
- Avoid new dependencies beyond Collector modules, `cobra`, `go.yaml.in/yaml/v4` and the standard
  library.
- Wrap errors with their context: `fmt.Errorf("test %q: %w", name, err)`.
- Exit codes are 0 (ok), 1 (a test failed or a `--fail-on` rule triggered) and 2 (usage, config or
  setup error).
- Fixtures never hold real personal data; use documentation values such as `example.com` and
  `192.0.2.0/24`.
- Workflow actions are pinned to the commit SHA of a release, with the tag in a comment.
  Dependabot keeps them current.
- The `test` job in `.github/workflows/ci.yml` is the required check: a new CI job must be added
  to its `needs`.

## Makefile Guidelines

`make help` lists every target. The ones you will use most:

| Target | What it does |
|---|---|
| `make check` | what CI runs: `tidy-check`, `lint`, `govulncheck`, `test-race`, `cover`, `examples` |
| `make build` | build `bin/otelsight` |
| `make test` | unit and e2e tests |
| `make test-race` | tests with the race detector |
| `make test-twice` | every test twice, uncached, to catch flaky and order dependent tests |
| `make cover` | merged unit and e2e coverage; fails below 90% |
| `make lint` | `go vet`, `misspell` and `golangci-lint` |
| `make fmt` | `gofumpt` and `gci` |
| `make modernize` | apply the modernize fixes in place |
| `make examples` | run every example suite with the built binary |
| `make actionlint` | lint the workflows, the example ones included |
| `make govulncheck` | known vulnerabilities in the code paths otelsight calls |
| `make goreleaser-check` | validate `.goreleaser.yaml` |

## Releases

Releases are cut by maintainers. release-please keeps a release PR open from the Conventional
Commit titles on `main`; merging it tags the version, and goreleaser then builds, signs (cosign
keyless) and attests the binaries, packages and container image.
