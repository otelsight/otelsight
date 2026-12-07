---
title: "Helm and Operator: test Collector configs"
description: "Point otelsight at Helm values, an OpenTelemetryCollector manifest or a Kubernetes ConfigMap and unit test the Collector config inside, no cluster needed."
---
# Helm and Kubernetes

Most Collectors on Kubernetes are deployed with a Helm chart or the OpenTelemetry Operator, so the
config is not a file of its own: it sits inside Helm values or a manifest. otelsight reads it from
there. Point `config` (in a test file, `--config`, or the Action's `config` input) at the file you
already keep in git:

| You deploy with | Point otelsight at | It reads |
|---|---|---|
| the `opentelemetry-collector` chart ([example](https://github.com/otelsight/otelsight/tree/main/examples/helm)) | your values file | `config`, merged over the chart's default `memory_limiter` and `batch`; or `alternateConfig` |
| the `opentelemetry-kube-stack` chart ([example](https://github.com/otelsight/otelsight/tree/main/examples/kube-stack)) | your values file, `values.yaml#<collector>` | `collectors.<collector>.config` |
| the OpenTelemetry Operator ([example](https://github.com/otelsight/otelsight/tree/main/examples/operator)) | the manifest | `spec.config` of the `OpenTelemetryCollector` (v1beta1 map or v1alpha1 string) |
| anything that renders a ConfigMap | `helm template` / `kustomize build` output | the ConfigMap key holding a config (the chart's `relay`) |

No helm, kubectl or cluster is needed. When a file holds several configs (several collectors in
one values file, several manifests), pick one with `#<name>`: the collector key, or the resource's
`metadata.name`. When a name repeats (two config keys in one ConfigMap, one name in two namespaces),
it takes the key or the namespace: `#otel/relay`, `#staging/otel`; the error lists them. otelsight prints where it found the config:

```
$ otelsight run
info: config from Helm values config, with the chart's default memory_limiter and batch
PASS  drops health checks and debug logs (3ms)
```

Full examples, each with its `fanout` step for recording: [`examples/helm`](https://github.com/otelsight/otelsight/tree/main/examples/helm),
[`examples/kube-stack`](https://github.com/otelsight/otelsight/tree/main/examples/kube-stack) and [`examples/operator`](https://github.com/otelsight/otelsight/tree/main/examples/operator).

## What the chart adds, and why it does not matter here

The chart merges your `config` over its defaults and its `presets`. otelsight tests processors and
connectors, so only what touches them counts:

- The default processors `memory_limiter` and `batch` are filled in, so your pipelines can name
  them without defining them (both run as passthroughs in tests).
- The presets add receivers (`filelog`, `kubeletstats`, `k8s_cluster`...), which tests replace with
  fixtures, and `k8s_attributes`, a passthrough: put the `k8s.*` attributes it would add in the
  fixture.
- The chart's default pipelines you did not write (with only `memory_limiter` and `batch`) are left
  out.

For a byte-exact copy of what the chart deploys, test the rendered manifest instead:

```sh
helm template otel open-telemetry/opentelemetry-collector -f values.yaml > rendered.yaml
otelsight run   # with config: rendered.yaml
```

## In CI

`diff --base` reads the base version of the values file with `git show`, like any config, so the
[GitHub Action](action.md) needs nothing more:

```yaml
- uses: otelsight/otelsight@v0.1.0
  with:
    config: deploy/otel/values.yaml#daemon
    fixtures: deploy/otel/fixtures/*.otlp.json
    test-files: deploy/otel/otelsight.yaml
```

Several values files or Operator resources share one comment: list them one per line, or use a
glob, and the comment gets a section per config under one title. A manifest with several
`OpenTelemetryCollector` resources (or kube-stack values with several `collectors`) is expanded
to each of them, so `config: deploy/otel/collectors.yaml` covers the agent and the gateway:

```yaml
- uses: otelsight/otelsight@v0.1.0
  with:
    config: |
      deploy/otel/values-*.yaml
      deploy/otel/collectors.yaml
```

Locally, `otelsight report --base main --config 'deploy/otel/values-*.yaml'` writes the same
comment. `otelsight diff` compares one config at a time.

Templated values (`{{ .Values... }}` inside the config, or values split over several files)
need rendering first. `--base` reads the base from git, so the rendered file must exist at both
refs: a file rendered only in the job is untracked at the base, which then counts as empty, and
every pipeline reads as added (a removal or a drop would pass). Two ways that compare for real:

- **Commit the rendered config** (a `make render` step, checked in CI to be up to date), and point
  `config` at it. The Action works unchanged.
- **Render both refs in the job** and compare the files with `otelsight diff`:

  ```sh
  git worktree add ../base "$BASE_SHA"
  helm template ../base/deploy/otel -f ../base/deploy/otel/values.yaml > /tmp/base.yaml
  helm template deploy/otel -f deploy/otel/values.yaml > /tmp/head.yaml
  otelsight diff --base-config /tmp/base.yaml --config /tmp/head.yaml \
    --fixtures 'deploy/otel/fixtures/*.otlp.json' --format markdown >> "$GITHUB_STEP_SUMMARY"
  ```
