---
title: "Settings file: prices, volumes and fail-on rules"
description: "otelsight.settings.yaml keeps prices per GB, monthly volumes, fail-on rules and paths out of the command line and your CI workflow."
---
# Settings file

Flags you would pass on every run (prices, volume, rules, paths) can live in
`otelsight.settings.yaml`, so the command line and your CI workflow stay short:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/otelsight/otelsight/main/schema/otelsight.settings.schema.json
# Top level: a flag for every command that has it.
cost-per-gb: 0.30
monthly-input: 50TB
exporter-cost: [awss3/archive=0.02, debug=0, 'awss3=storage:0.023,retention:90d,requests:0.005']
redact-config: otel/otelsight-redact.yaml

# A section: flags for one command only; they win over the top level.
diff:
  config: otel/collector.yaml
  fixtures: otel/fixtures/*.otlp.json
  fail-on: [errors-down>0%, cost-up>$1000, drop>30%, series-up>50%]
lint:
  fixtures: otel/fixtures/*
  strict: true
```

```
$ otelsight diff --base main
info: settings from /src/shop/otelsight.settings.yaml
```

- **Keys are flag names**, without the dashes in front. A list sets a repeatable flag once per item
  and joins the items with commas for a comma-separated one (`fail-on`). Unknown keys fail with the
  list of valid ones, so a typo never goes unnoticed. The
  [schema](https://github.com/otelsight/otelsight/blob/main/schema/otelsight.settings.schema.json)
  gives editors completion.
- **Paths are relative to the settings file**, so otelsight works the same from any folder.
- **Several configs** (`config: [deploy/values-eu.yaml, deploy/values-us.yaml]` or a glob) are for
  `otelsight report`, the Action and the GitLab include: one comment, a section per config. Other
  commands take one and say so.
- **Order:** a flag on the command line, then the command's section, then the top level, then
  otelsight's default. `otelsight report` (the Action, the GitLab include) runs `otelsight diff`, so
  the diff flags it passes on read the `diff` section after the `report` one: both commands get the
  same rules and prices.
- **Where otelsight looks:** `--settings <file>`, else `$OTELSIGHT_SETTINGS`, else the nearest
  `otelsight.settings.yaml` from the working directory up to the repository root.

The [GitHub Action](action.md) runs from the repository root, so it uses the same file: put the
prices and rules there once, and keep the workflow to the inputs that differ.
