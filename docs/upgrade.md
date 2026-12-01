---
title: "otelsight upgrade: test the next Collector release"
description: "otelsight upgrade runs your test suite on another OpenTelemetry Collector release and shows what changes in the output before you upgrade."
---
# otelsight upgrade

`otelsight upgrade` runs your test suite on another Collector release and shows what the new version changes in the output.

```
otelsight upgrade [otelsight.yaml] --to v0.167.0 [--source <otelsight checkout>] [--format text|markdown|json] [--fail-on <rules>]
```

Upgrade answers "what changes in my output if we move to Collector vX?":

1. It copies the otelsight source (the running release from the Go module cache, or `--source`),
   runs `go get` on every direct v0 Collector core and contrib module at `--to`, `go mod tidy`, and
   builds a second otelsight.
2. It runs every test of the test file with both builds (the hidden `otelsight outputs` command) and
   reports each test's output change with the [diff](diff.md) report and `--fail-on` rules, one row
   per test.

This is the one command that needs the network and a Go toolchain (Go 1.26 or newer). A dev build
needs `--source`. `--keep` keeps the scratch directory for inspection.

This repository uses `upgrade` on itself: a weekly workflow opens a PR for each new Collector release
with the upgrade report of every example suite, so behavior changes in upstream components are
reviewed before otelsight moves to them.
