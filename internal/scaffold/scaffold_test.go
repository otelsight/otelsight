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
