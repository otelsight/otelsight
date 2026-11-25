# lint

```
pipetest lint --config <path> --fixtures <glob> [--pipeline <id>]... [--max-distinct n] [--strict] [--format text|json]
```

Lint runs the fixtures through each pipeline and evaluates every record level condition of `filter`
and `transform` processors against the data as it reaches that processor (the pipeline cut just
before it).

| rule | severity | finds |
|---|---|---|
| `unsupported-processor` | error | a processor pipetest cannot build |
| `ottl-never-matches` | warning | a condition or `where` clause that matches no record reaching it |
| `ottl-always-matches` | warning | a filter condition that matches every record: the filter drops everything |
| `unknown-attribute` | warning | a condition reads an attribute no fixture has; deprecated semantic convention names get a hint (`http.method` was renamed to `http.request.method`) |
| `high-cardinality` | warning | an output attribute with more than `--max-distinct` (default 100) values |
| `ottl-unparsed` | warning | a condition pipetest could not evaluate |

Exit `1` on an error finding, or on any finding with `--strict`. Conditions on resource or scope
contexts are not evaluated yet.
