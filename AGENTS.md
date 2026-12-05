# AGENTS.md

Guidance for AI coding agents working in this repository. Follow [CONTRIBUTING.md](CONTRIBUTING.md);
this file only adds what an agent tends to get wrong.

## What this is

otelsight is a Go CLI that unit tests OpenTelemetry Collector pipeline configs in CI. It replays
OTLP fixtures through the real processors and connectors of a pipeline, built in memory from
upstream factories, and checks or diffs the output. It ships with a composite GitHub Action
(`action.yml`) and a GitLab CI include (`ci/gitlab/`). User docs are in `README.md` and `docs/`
(published at otelsight.io from the
[otelsight.io](https://github.com/otelsight/otelsight.io) repository); design choices in
[docs/decisions.md](docs/decisions.md).

## Layout

```
cmd/otelsight/      main
internal/cli/       cobra commands, settings file, MCP tools
internal/config/    Collector config (confmap, Helm values, manifests), test file
internal/engine/    component registry, pipeline graph, Run
internal/fixture/   OTLP JSON and compact YAML, Normalize
internal/diff/      base vs head, cost, --fail-on rules, output formats
internal/...        assert, snapshot, runner, comment, capture, record, mcp, lint, scaffold, upgrade, version
action.yml, action/ GitHub Action
ci/gitlab/          GitLab include
examples/           example suites (run by `make examples`)
schema/             test file and settings JSON schemas
skills/, .claude-plugin/  agent skill and plugin
scripts/            bump-collector.sh, differential.sh
test/e2e/           CLI goldens against the built binary
test/repo/          repository rules (docs, schemas, this file)
```

## Build, test and lint

```sh
make check                   # what CI runs: tidy-check, lint, govulncheck, test-race, cover, examples
make test                    # go test ./...
make cover                   # unit and e2e coverage merged; fails below 100%
make lint                    # go vet, misspell, golangci-lint
make fmt                     # gofumpt and gci
make examples                # build the binary and run every example suite
make actionlint              # the workflows
go test ./test/e2e -update   # rewrite the CLI goldens after an intended output change
```

## Coding conventions

- Errors wrap their context: `fmt.Errorf("test %q: %w", name, err)`.
- Output that reaches a golden file or a diff is byte-stable: it goes through
  `fixture.Doc.Normalize`, and JSON through the fixture package's encoder, not `json.Marshal`.
- Unknown components fail with an error (exit 2); never skip one silently.
- Exit codes: 0 ok, 1 test failure or `--fail-on`, 2 usage, config or setup error. Add no others.
- No em or en dashes in docs, comments or output.
- Dependencies: Collector modules, `cobra`, `go.yaml.in/yaml/v4` and the standard library.

## Testing

- 100% statement coverage, unit and e2e merged (`make cover`). A change below it is not done.
  Prefer a real test; a package seam only for errors a test cannot provoke. No exclusions.
- Goldens must stay byte-stable: regenerate with `go test ./test/e2e -update` and review the diff.
- Tests use `t.Context()` and inject clocks; no real sleeps.

## Pull requests and commits

- Conventional Commits (`feat:`, `fix:`, `docs:`, `test:`, `ci:`, `build:`, `chore:`). PRs are
  squash merged, so the PR title is the commit and is checked; release-please builds the changelog
  from it.
- Fill in the PR template; run `make check` before opening one.

## Don'ts

- Don't bump one Collector module alone: core and contrib move to one release together
  (`scripts/bump-collector.sh`, which also updates `internal/version`).
- Don't import contrib `internal/` packages; only public factories and `pkg/ottl`.
- Don't put real personal data in fixtures; use documentation values (`example.com`, `192.0.2.0/24`).
- Don't put model identifiers in commits, PRs or code.
- Don't edit generated golden files by hand.
