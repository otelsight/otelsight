package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

func TestGenerate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	cfg := `
connectors: {spanmetrics: {}}
receivers: {otlp: {protocols: {grpc: {}}}}
service:
  pipelines:
    logs/a#b: {}
    traces: {receivers: [otlp], exporters: [spanmetrics]}
    metrics/red: {receivers: [spanmetrics]}
    metrics/both: {receivers: [otlp, spanmetrics]}
    logs/bad: {processors: [servicegraph]}
`
	if err := os.WriteFile(p, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(t.Context(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := Generate(t.Context(), c, "c.yaml", engine.Default())
	if r.Tests != 3 || len(r.Skipped) != 1 || r.Skipped[0].Pipeline != "logs/bad" {
		t.Fatalf("tests %d, skipped %+v", r.Tests, r.Skipped)
	}
	f, err := config.ParseTestFile(r.YAML)
	if err != nil {
		t.Fatalf("%v\n%s", err, r.YAML)
	}
	var names []string
	for _, tc := range f.Tests {
		names = append(names, tc.Pipeline+"="+tc.Snapshot)
	}
	if got := strings.Join(names, " "); got != "logs/a#b=golden/logs-a#b.json metrics/both=golden/metrics-both.json traces=golden/traces.json" {
		t.Errorf("tests: %s", got)
	}
	for _, tc := range f.Tests {
		if _, err := tc.Data.Data(); err != nil {
			t.Errorf("%s: sample data: %v", tc.Name, err)
		}
	}
	if len(r.Fixtures) != 3 {
		t.Errorf("fixtures: %v", r.Fixtures)
	}
	for name, b := range r.Fixtures {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.ReadFile(filepath.Join(dir, name)); err != nil {
			t.Errorf("fixture %s: %v\n%s", name, err, b)
		}
	}
}

// The samples carry what the config reads: one seeded record per literal,
// resource keys on those records only, scope keys and keys the samples
// already hold (without a literal) left out.
func TestGenerateSeeds(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	cfg := `
processors:
  filter:
    error_mode: ignore
    logs:
      log_record: ['resource.attributes["env"] == "staging"', 'attributes["tenant"] == "a"', 'attributes["tenant"] == "b"', 'attributes["url.path"] != nil', 'scope.attributes["lib"] != nil']
  transform:
    metric_statements:
      - context: datapoint
        statements: ['set(attributes["x"], "1") where attributes["job"] == "api"']
service:
  pipelines:
    logs: {processors: [filter]}
    metrics: {processors: [transform]}
    traces: {processors: [filter/t]}
`
	cfg = strings.Replace(cfg, "  transform:", "  filter/t:\n    error_mode: ignore\n    traces:\n      span: ['resource.attributes[\"region\"] == \"eu\"']\n  transform:", 1)
	if err := os.WriteFile(p, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(t.Context(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := Generate(t.Context(), c, "c.yaml", engine.Default())
	logs := string(r.Fixtures["logs.yaml"])
	for _, want := range []string{
		`- { body: seeded from the config, severity: INFO, attributes: { "tenant": "a" }, resource: { "env": "staging" } }`,
		`- { body: seeded from the config, severity: INFO, attributes: { "tenant": "b" }, resource: { "env": "staging" } }`,
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs lack %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "lib") || strings.Count(logs, "seeded") != 2 {
		t.Errorf("logs:\n%s", logs)
	}
	metrics := string(r.Fixtures["metrics.yaml"])
	if !strings.Contains(metrics, `- { name: otelsight.seeded, value: 1, attributes: { "job": "api", "x": "example" } }`) {
		t.Errorf("metrics:\n%s", metrics)
	}
	// Only resource keys: a seeded record with no attributes.
	if !strings.Contains(string(r.Fixtures["traces.yaml"]), `- { name: seeded from the config, kind: server, duration: 5ms, resource: { "region": "eu" } }`) {
		t.Errorf("traces:\n%s", r.Fixtures["traces.yaml"])
	}
	f, err := config.ParseTestFile(r.YAML)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range f.Tests {
		if _, err := tc.Data.Data(); err != nil {
			t.Errorf("%s: %v", tc.Name, err)
		}
	}
}
