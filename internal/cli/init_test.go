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
	"github.com/otelsight/otelsight/internal/version"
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
	t.Chdir(dir) // the settings file and the workflow go to the working directory
	cfg := write(t, filepath.Join(dir, "otel", "collector.yaml"), initCollector)
	out := filepath.Join("tests", "otelsight.yaml")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	otelsight(t, "init", "--config", cfg, "-o", out, "--ci", "github").want(t, 0,
		"skipped traces: ", "wrote "+out+": 2 tests", "wrote "+filepath.Join("tests", "golden", "logs.json"), "golden", "metrics.json",
		"wrote tests/fixtures/logs.yaml", "wrote tests/fixtures/metrics.yaml", "wrote otelsight.settings.yaml", "wrote .github/workflows/otelsight.yml",
		"next: the fixtures are synthetic samples", "otelsight record --out-dir <dir>")
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), `config: "../otel/collector.yaml"`) || strings.Contains(string(b), "logs/after") {
		t.Errorf("test file:\n%s", b)
	}
	golden, _ := os.ReadFile(filepath.Join(dir, "tests", "golden", "logs.json"))
	if !strings.Contains(string(golden), `"team"`) {
		t.Errorf("golden:\n%s", golden)
	}
	settings, _ := os.ReadFile(SettingsFile)
	for _, want := range []string{`config: "otel/collector.yaml"`, `fixtures: "tests/fixtures/*.yaml"`, `test-file: ["tests/otelsight.yaml"]`, "fail-on: " + starterFailOn} {
		if !strings.Contains(string(settings), want) {
			t.Errorf("settings lack %q:\n%s", want, settings)
		}
	}
	wf, _ := os.ReadFile(filepath.Join(".github", "workflows", "otelsight.yml"))
	for _, want := range []string{`- "otelsight.settings.yaml"`, `- "otel/**"`, `- "tests/**"`, "uses: otelsight/otelsight@main", "fetch-depth: 0"} {
		if !strings.Contains(string(wf), want) {
			t.Errorf("workflow lacks %q:\n%s", want, wf)
		}
	}
	// The settings file is all diff needs.
	// It says the samples are synthetic, and where the fixtures came from.
	otelsight(t, "diff", "--base-config", cfg).want(t, 0, "logs: unchanged (3 records in)",
		"Only synthetic fixtures: logs.yaml, metrics.yaml are made-up samples from otelsight init", "Fixtures: 3 logs, 3 data points from synthetic logs.yaml, metrics.yaml.")
	otelsight(t, "run", out).want(t, 0, "2 passed")
	otelsight(t, "init", "--config", cfg, "-o", out).want(t, 2, "exists: pass --force")
	otelsight(t, "init", "--config", cfg, "-o", out, "--force", "--no-run", "--ci", "gitlab").want(t, 0,
		"next: otelsight run --update "+out, "remote: https://raw.githubusercontent.com/otelsight/otelsight/main/ci/gitlab/otelsight.yml")
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	otelsight(t, "init", "--config", cfg, "-o", out, "--no-run").want(t, 0, "kept otelsight.settings.yaml (--force rewrites it)")
}

func TestInitWorkflow(t *testing.T) {
	// The checkout pin follows the example workflow, which Dependabot bumps.
	b, err := os.ReadFile(filepath.Join("..", "..", "examples", "workflows", "otelsight.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "uses: "+checkoutStep+"\n") {
		t.Errorf("init's checkout step %q is not the example workflow's", checkoutStep)
	}
	defer func(v string) { version.Version = v }(version.Version)
	version.Version = "1.2.3"
	if !strings.Contains(workflow([]string{"a/**"}), "uses: otelsight/otelsight@v1.2.3 ") {
		t.Error("a release build pins its own version")
	}
}

func TestInitErrors(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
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
		{"ci", []string{"--config", cfg, "--ci", "jenkins"}, nil, `--ci "jenkins": want github or gitlab`},
		{"fixtures", []string{"--config", cfg, "-o", filepath.Join(dir, "g", "g.yaml")}, func() {
			write(t, filepath.Join(dir, "g", "fixtures"), "a file, not a directory")
		}, "not a directory"},
		{"settings", []string{"--config", cfg, "-o", filepath.Join(dir, "h.yaml"), "--force", "--settings", write(t, filepath.Join(dir, "empty.yaml"), "{}\n")}, func() {
			if err := os.MkdirAll(filepath.Join(dir, SettingsFile), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "write " + SettingsFile},
		{"abs settings", []string{"--config", cfg, "-o", filepath.Join(dir, "i.yaml")}, func() {
			n := 0
			absPath = func(p string) (string, error) {
				n++
				if n == 3 {
					return "", boom
				}
				return filepath.Abs(p)
			}
		}, "boom"},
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
			defer func() {
				absPath, runTests = filepath.Abs, runner.Run
				_ = os.RemoveAll(filepath.Join(dir, SettingsFile))
			}()
			if tc.setup != nil {
				tc.setup()
			}
			otelsight(t, append([]string{"init"}, tc.args...)...).want(t, 2, tc.want)
		})
	}
}
