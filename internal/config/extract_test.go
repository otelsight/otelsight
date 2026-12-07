package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pipes = `service: {pipelines: {logs: {processors: [batch]}}}`

func TestSplit(t *testing.T) {
	dir := t.TempDir()
	odd := filepath.Join(dir, "a#b.yaml")
	if err := os.WriteFile(odd, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string][2]string{
		odd:                   {odd, ""},
		"values.yaml#gateway": {"values.yaml", "gateway"},
		"values.yaml":         {"values.yaml", ""},
		"#x":                  {"#x", ""},
	} {
		if f, s := Split(in); f != want[0] || s != want[1] {
			t.Errorf("Split(%q) = %q, %q", in, f, s)
		}
	}
}

// collisions holds configs that share a name: two keys of one ConfigMap,
// one ConfigMap name in two namespaces.
var collisions = `
kind: ConfigMap
metadata: {name: otel}
data:
  relay: |
    ` + pipes + `
  extra: |
    ` + pipes + `
---
kind: ConfigMap
metadata: {name: gw, namespace: a}
data:
  relay: |
    ` + pipes + `
---
kind: ConfigMap
metadata: {name: gw, namespace: b}
data:
  relay: |
    ` + pipes + `
---
kind: OpenTelemetryCollector
metadata: {name: solo, namespace: a}
spec:
  config:
    ` + pipes + `
`

func TestExtract(t *testing.T) {
	manifests := `
apiVersion: v1
kind: ConfigMap
metadata: {name: otel-agent}
data:
  relay: |
    processors: {filter: {}}
    ` + pipes + `
  other: "not: [a, config"
  notes: "just text"
---
apiVersion: opentelemetry.io/v1beta1
kind: OpenTelemetryCollector
metadata: {name: gateway}
spec:
  config:
    ` + pipes + `
---
apiVersion: opentelemetry.io/v1alpha1
kind: OpenTelemetryCollector
metadata: {name: legacy}
spec:
  config: |
    ` + pipes + `
---
kind: OpenTelemetryCollector
metadata: {name: empty}
spec: {config: {}}
---
kind: Service
metadata: {name: svc}
---
`
	for _, tc := range []struct{ in, sel, source, err string }{
		{pipes, "", "", ""},
		{"processors: {}", "", "", ""}, // a partial config: parse reports what is missing
		{manifests, "otel-agent", "ConfigMap otel-agent, key relay", ""},
		{manifests, "gateway", "OpenTelemetryCollector gateway", ""},
		{manifests, "legacy", "OpenTelemetryCollector legacy", ""},
		{manifests, "", "", "3 Collector configs (gateway, legacy, otel-agent): pick one with <file>#<name>"},
		{manifests, "nope", "", `no Collector config named "nope" (have gateway, legacy, otel-agent)`},
		{"mode: deployment\nconfig:\n  " + pipes, "", "Helm values config, with the chart's default memory_limiter and batch", ""},
		{"alternateConfig:\n  " + pipes + "\nconfig:\n  " + pipes, "", "Helm values alternateConfig", ""},
		{"collectors:\n  daemon: {config: {" + pipes + "}}\n  cluster: {enabled: true}", "", "Helm values collectors.daemon.config", ""},
		{pipes, "x", "", "no Collector config found"},
		{"mode: deployment", "", "", "no Collector config found"},
		{"", "", "", "no Collector config found"},
		{"a: [", "", "", "yaml"},
		// A v1alpha1 config string that is not YAML is an error, not "no config".
		{"kind: OpenTelemetryCollector\nmetadata: {name: bad}\nspec:\n  config: |\n    receivers: {otlp: {}\n", "", "", "OpenTelemetryCollector bad: spec.config: yaml"},
	} {
		c, err := extract([]byte(tc.in), tc.sel)
		switch {
		case tc.err != "":
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q#%s: err %v, want %q", tc.in, tc.sel, err, tc.err)
			}
		case err != nil || c.source != tc.source || (tc.source != "" && (c.config == nil || c.kind == KindPlain)):
			t.Errorf("%q#%s: %+v %v", tc.in, tc.sel, c, err)
		}
	}
	// Configs that share a name take their key or namespace to tell them apart.
	for sel, want := range map[string]string{
		"otel/relay": "ConfigMap otel, key relay",
		"otel/extra": "ConfigMap otel, key extra",
		"a/gw":       "ConfigMap gw, key relay",
		"b/gw":       "ConfigMap gw, key relay",
		"solo":       "OpenTelemetryCollector solo",
	} {
		if c, err := extract([]byte(collisions), sel); err != nil || c.source != want {
			t.Errorf("#%s: %+v %v, want %q", sel, c, err, want)
		}
	}
	for sel, want := range map[string]string{
		"otel": "2 Collector configs (otel/extra, otel/relay): pick one with <file>#<name>",
		"gw":   "2 Collector configs (a/gw, b/gw): pick one with <file>#<name>",
	} {
		if _, err := extract([]byte(collisions), sel); err == nil || err.Error() != want {
			t.Errorf("#%s: %v, want %q", sel, err, want)
		}
	}
	// The same resource twice: nothing tells them apart.
	dup := "kind: ConfigMap\nmetadata: {name: dup}\ndata: {relay: '" + pipes + "'}\n"
	if _, err := extract([]byte(dup+"---\n"+dup), "dup"); err == nil || err.Error() != "2 Collector configs (dup, dup): pick one with <file>#<name>" {
		t.Errorf("duplicate: %v", err)
	}
	// The chart's default receivers fill in a default pipeline that names none.
	c0, _ := extract([]byte("config:\n  service: {pipelines: {logs: {processors: [batch]}, traces: {receivers: [otlp]}, logs/x: {}}}"), "")
	ps := c0.config["service"].(map[string]any)["pipelines"].(map[string]any)
	if r := ps["logs"].(map[string]any)["receivers"]; len(r.([]any)) != 1 || ps["traces"].(map[string]any)["receivers"].([]any)[0] != "otlp" || ps["logs/x"].(map[string]any)["receivers"] != nil {
		t.Errorf("pipelines = %v", ps)
	}
	// The chart's default processors fill in, a values file's own win.
	c, _ := extract([]byte("config:\n  processors: {batch: {timeout: 1s}}\n  "+pipes), "")
	procs := c.config["processors"].(map[string]any)
	if procs["batch"].(map[string]any)["timeout"] != "1s" || procs["memory_limiter"] == nil {
		t.Errorf("processors = %v", procs)
	}
	// The chart's debug exporter is defined: a pipeline can export to it.
	d, _ := extract([]byte("config:\n  service: {pipelines: {logs: {exporters: [debug]}}}"), "")
	if _, err := parse(d.config); err != nil {
		t.Errorf("debug exporter: %v", err)
	}
}

func TestLoadExtracted(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "values.yaml")
	values := `
collectors:
  daemon:
    config:
      processors: {attributes: {actions: [{key: a, value: "${env:OTELSIGHT_TEST_VALUE}", action: insert}]}}
      service: {pipelines: {logs: {processors: [attributes]}}}
  cluster:
    config:
      service: {pipelines: {metrics: {}}}
`
	if err := os.WriteFile(p, []byte(values), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OTELSIGHT_TEST_VALUE", "x")
	c, err := Load(t.Context(), p+"#daemon", []string{"processors::attributes::actions::0::value=y"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != "Helm values collectors.daemon.config" || c.Origin != (Origin{Kind: KindHelmCollector, Name: "daemon"}) || len(c.Pipelines) != 1 || len(c.Processors) != 1 {
		t.Errorf("collector = %+v", c)
	}
	for _, id := range c.PipelineNames() {
		if id != "logs" {
			t.Errorf("pipeline %s", id)
		}
	}
	if _, err := Load(t.Context(), p, nil); err == nil || !strings.Contains(err.Error(), "pick one with") {
		t.Errorf("ambiguous: %v", err)
	}
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("processors: {a: \"${nope:x}\"}\n"+pipes), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(t.Context(), bad, nil); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("unknown provider: %v", err)
	}
	if _, err := Load(t.Context(), filepath.Join(dir, "missing.yaml"), nil); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("missing: %v", err)
	}
}

func TestNames(t *testing.T) {
	ops, _ := filepath.Abs("../../examples/operator/collector.yaml")
	if got := strings.Join(Names(ops), " "); got != ops+"#agent "+ops+"#gateway" {
		t.Errorf("operator: %s", got)
	}
	dir := t.TempDir()
	both := filepath.Join(dir, "both.yaml")
	if err := os.WriteFile(both, []byte(collisions), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(Names(both), " "); got != both+"#otel/extra "+both+"#otel/relay "+both+"#a/gw "+both+"#b/gw "+both+"#solo" {
		t.Errorf("collisions: %s", got)
	}
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("a: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{ops + "#agent", filepath.Join(dir, "missing.yaml"), bad, "../../examples/basic/collector.yaml"} {
		if got := Names(p); len(got) != 1 || got[0] != p {
			t.Errorf("%s: %v", p, got)
		}
	}
}
