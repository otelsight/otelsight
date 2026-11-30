## What and why

<!-- One or two sentences. The PR title is a conventional commit (feat:, fix:, docs:, ...): it becomes the changelog entry. -->

## Checklist

- [ ] `make check` passes (100% coverage, lint, race, examples)
- [ ] Docs updated (`README.md`, `docs/`), and `docs/history.md` has an entry
- [ ] Golden files regenerated and reviewed (`go test ./test/e2e -update`) if output changed
- [ ] No real personal data in fixtures (`otelsight lint --fixtures ...`)
