# Settings file

Flags you would pass on every run (prices, volume, rules, paths) can live in
`pipetest.settings.yaml`, so the command line and your CI workflow stay short:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/paulojmdias/pipetest/main/schema/pipetest.settings.schema.json
# Top level: a flag for every command that has it.
cost-per-gb: 0.30
monthly-input: 50TB
exporter-cost: [awss3/archive=0.02, debug=0]
redact-config: otel/pipetest-redact.yaml

# A section: flags for one command only; they win over the top level.
diff:
  config: otel/collector.yaml
  fixtures: otel/fixtures/*.otlp.json
  fail-on: [cost-up>$1000, drop>30%, series-up>50%]
lint:
  fixtures: otel/fixtures/*
  strict: true
```

```
$ pipetest diff --base main
info: settings from /src/shop/pipetest.settings.yaml
```

- **Keys are flag names**, without the dashes in front. A list sets a repeatable flag once per item
  and joins the items with commas for a comma-separated one (`fail-on`). Unknown keys fail with the
  list of valid ones, so a typo never goes unnoticed. The
  [schema](https://github.com/paulojmdias/pipetest/blob/main/schema/pipetest.settings.schema.json)
  gives editors completion.
- **Paths are relative to the settings file**, so pipetest works the same from any folder.
- **Order:** a flag on the command line, then the command's section, then the top level, then
  pipetest's default.
- **Where pipetest looks:** `--settings <file>`, else `$PIPETEST_SETTINGS`, else the nearest
  `pipetest.settings.yaml` from the working directory up to the repository root.

The [GitHub Action](action.md) runs from the repository root, so it uses the same file: put the
prices and rules there once, and keep the workflow to the inputs that differ.
