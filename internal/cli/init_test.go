package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/runner"
)

const initCollector = `
processors:
  attributes: {actions: [{key: team, value: shop, action: insert}]}
  servicegraph: {}
connectors:
  forward: {}
receivers:
  otlp: {protocols: {grpc: {}}}
service:
  pipelines:
    logs: {receivers: [otlp], processors: [attributes], exporters: [forward]}
    logs/after: {receivers: [forward]}
    traces: {receivers: [otlp], processors: [servicegraph]}
    metrics: {}
`

func TestInit(t *testing.T) {
	dir := t.TempDir()
	cfg := write(t, filepath.Join(dir, "otel", "collector.yaml"), initCollector)
	out := filepath.Join(dir, "tests", "otelsight.yaml")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	otelsight(t, "init", "--config", cfg, "-o", out).want(t, 0,
		"skipped traces: ", "wrote "+out+": 2 tests", "wrote "+filepath.Join(filepath.Dir(out), "golden", "logs.json"), "golden", "metrics.json")
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), `config: "../otel/collector.yaml"`) || strings.Contains(string(b), "logs/after") {
		t.Errorf("test file:\n%s", b)
	}
	golden, _ := os.ReadFile(filepath.Join(dir, "tests", "golden", "logs.json"))
	if !strings.Contains(string(golden), `"team"`) {
		t.Errorf("golden:\n%s", golden)
	}
	otelsight(t, "run", out).want(t, 0, "2 passed")
	otelsight(t, "init", "--config", cfg, "-o", out).want(t, 2, "exists: pass --force")
	otelsight(t, "init", "--config", cfg, "-o", out, "--force", "--no-run").want(t, 0, "next: otelsight run --update "+out)
}

func TestInitErrors(t *testing.T) {
	dir := t.TempDir()
	cfg := write(t, filepath.Join(dir, "collector.yaml"), initCollector)
	only := write(t, filepath.Join(dir, "only.yaml"), "service: {pipelines: {traces: {processors: [servicegraph]}}}\n")
	notDir := write(t, filepath.Join(dir, "file"), "")
	boom := errors.New("boom")
	for _, tc := range []struct {
		name  string
		args  []string
		setup func()
		want  string
	}{
		{"no config", nil, nil, "--config is required"},
		{"stat", []string{"--config", cfg, "-o", filepath.Join(notDir, "p.yaml")}, nil, "not a directory"},
		{"load", []string{"--config", filepath.Join(dir, "nope.yaml"), "-o", filepath.Join(dir, "a.yaml")}, nil, "nope.yaml"},
		{"abs", []string{"--config", cfg, "-o", filepath.Join(dir, "b.yaml")}, func() { absPath = func(string) (string, error) { return "", boom } }, "boom"},
		{"abs target", []string{"--config", cfg, "-o", filepath.Join(dir, "b.yaml")}, func() {
			n := 0
			absPath = func(p string) (string, error) {
				n++
				if n == 2 {
					return "", boom
				}
				return filepath.Abs(p)
			}
		}, "boom"},
		{"rel", []string{"--config", cfg, "-o", filepath.Join(dir, "b.yaml")}, func() {
			absPath = func(p string) (string, error) {
				if strings.HasSuffix(p, ".yaml") {
					return "relative.yaml", nil
				}
				return filepath.Abs(p)
			}
		}, "can't make relative.yaml relative"},
		{"nothing", []string{"--config", only, "-o", filepath.Join(dir, "c.yaml")}, nil, "no pipeline to test"},
		{"write", []string{"--config", cfg, "-o", filepath.Join(dir, "missing", "d.yaml")}, nil, "write "},
		{"run", []string{"--config", cfg, "-o", filepath.Join(dir, "e.yaml")}, func() {
			runTests = func(context.Context, *config.File, runner.Options) ([]runner.Result, error) { return nil, boom }
		}, "boom"},
		{"golden", []string{"--config", cfg, "-o", filepath.Join(dir, "sub", "f.yaml")}, func() {
			write(t, filepath.Join(dir, "sub", "golden"), "a file, not a directory")
		}, `test "logs output is stable": snapshot`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() { absPath, runTests = filepath.Abs, runner.Run }()
			if tc.setup != nil {
				tc.setup()
			}
			otelsight(t, append([]string{"init"}, tc.args...)...).want(t, 2, tc.want)
		})
	}
}
