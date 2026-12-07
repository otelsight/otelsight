package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func chdir(t *testing.T, dir string) {
	t.Helper()
	t.Chdir(dir)
}

func TestSettings(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := example(t)
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, SettingsFile), `
# Top level: every command with the flag. A section: that command only.
cost-per-gb: 0.30
monthly-input: 50TB
fail-on: drop>99%
diff:
  base-config: collector.yaml
  fixtures: fixtures/*.otlp.json
  fail-on: [cost-up>$1000, drop>30%]
  collector-version: v0.166.0
  pipeline: [logs/app]
`)
	sub := filepath.Join(dir, "deep", "er")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	chdir(t, sub)
	// Found from a subfolder; relative paths are the settings file's; the section wins.
	r := otelsight(t, "diff", "--config", filepath.Join(dir, "collector.no-health-filter.yaml"), "--format", "markdown")
	r.want(t, 1, "info: settings from "+filepath.Join(dir, SettingsFile), "Monthly estimate up $4,412", "monthly cost grew by $4,412")
	if strings.Contains(r.stdout, "traces") {
		t.Error("pipeline from the settings ignored")
	}
	// The command line wins over the settings.
	otelsight(t, "diff", "--config", filepath.Join(dir, "collector.no-health-filter.yaml"), "--fail-on", "drop>99%").want(t, 0, "logs/app: changed")
	// --settings and $OTELSIGHT_SETTINGS name another file; an empty one sets nothing.
	empty := write(t, filepath.Join(t.TempDir(), "empty.yaml"), "")
	otelsight(t, "diff", "--settings", empty, "--config", "x").want(t, 2, "--config and --fixtures are required")
	t.Setenv(SettingsEnv, empty)
	otelsight(t, "diff", "--config", "x").want(t, 2, "--config and --fixtures are required")
	t.Setenv(SettingsEnv, "")

	for _, tc := range []struct{ content, err string }{
		{"diff: [", "settings " + filepath.Join(dir, SettingsFile) + ": yaml"},
		{"bogus: 1", `unknown key "bogus": want a command (build, capture, comment, coverage, diff, fanout, init, lint, mcp, record, report, run, upgrade, version) or a flag name`},
		{"settings: x", `unknown key "settings"`},
		{"diff: 3", "diff: want a map of diff flags"},
		{"diff: {strict: true}", `unknown key "strict" in diff (flags: base, base-config`},
		{"diff: {volume-factor: lots}", `volume-factor: invalid argument "lots"`},
	} {
		write(t, filepath.Join(dir, SettingsFile), tc.content)
		otelsight(t, "diff").want(t, 2, tc.err)
	}
	otelsight(t, "diff", "--settings", filepath.Join(dir, "missing.yaml")).want(t, 2, "settings: open")
	write(t, filepath.Join(dir, SettingsFile), "lint: {}\n")
	otelsight(t, "version").want(t, 0, "info: settings from")
}

func TestFindSettings(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	// No .git above a temp dir: the walk ends at the filesystem root.
	chdir(t, t.TempDir())
	if p, err := findSettings(""); err != nil || p != "" {
		t.Errorf("findSettings = %q, %v", p, err)
	}
	defer func() { getwd = os.Getwd }()
	getwd = func() (string, error) { return "", errors.New("no cwd") }
	otelsight(t, "version").want(t, 2, "settings: no cwd")
}

// A list or glob of configs is for report; diff names one clearly.
func TestSettingsConfigList(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"[a.yaml, b.yaml]", "values-*.yaml"} {
		s := write(t, filepath.Join(dir, "s.yaml"), "config: "+v+"\n")
		otelsight(t, "diff", "--settings", s, "--base", "HEAD").want(t, 2, "several configs are for otelsight report")
	}
}

// A command section is not a top-level value of the flag with its name.
func TestSettingsCommandSection(t *testing.T) {
	dir := example(t)
	pf := filepath.Join(dir, "otelsight.yaml")
	for _, v := range []string{"run: {verbose: true}", "run:"} {
		s := write(t, filepath.Join(t.TempDir(), "s.yaml"), v+"\n")
		otelsight(t, "run", "--settings", s, pf).want(t, 0, "9 passed")
	}
	s := write(t, filepath.Join(t.TempDir(), "s.yaml"), "run: {run: ^drops}\n")
	otelsight(t, "run", "--settings", s, pf).want(t, 0, "2 passed")
}

// An empty value or list in the settings file sets nothing, like a missing key.
func TestSettingsEmptyValues(t *testing.T) {
	dir := example(t)
	for _, v := range []string{"config: []", "config:", "fail-on:", "diff: {config: [], pipeline: []}"} {
		s := write(t, filepath.Join(t.TempDir(), "s.yaml"), v+"\n")
		otelsight(t, "diff", "--settings", s, "--fixtures", filepath.Join(dir, "fixtures", "*.otlp.json")).
			want(t, 2, "--config and --fixtures are required")
	}
}

// Files the settings file names for comment and diff are the settings
// file's, wherever otelsight runs.
func TestSettingsRelativePaths(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_REPOSITORY", "GITHUB_EVENT_PATH"} {
		t.Setenv(k, "")
	}
	dir := example(t)
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, SettingsFile), "comment: {path: report.md}\n"+
		"diff: {json-out: out.json, base-config: collector.yaml, fixtures: fixtures/*.otlp.json}\n")
	write(t, filepath.Join(dir, "report.md"), "<!-- otelsight-diff -->\n")
	sub := filepath.Join(dir, "deep", "er")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	chdir(t, sub)
	otelsight(t, "comment", "github").want(t, 2, "set $GITHUB_TOKEN")
	otelsight(t, "diff", "--config", filepath.Join(dir, "collector.yaml")).want(t, 0)
	if _, err := os.Stat(filepath.Join(dir, "out.json")); err != nil {
		t.Errorf("--json-out not next to the settings file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sub, "out.json")); err == nil {
		t.Error("--json-out written in the working directory")
	}
}
