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
	wd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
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
	r := pipetest("diff", "--config", filepath.Join(dir, "collector.no-health-filter.yaml"), "--format", "markdown")
	r.want(t, 1, "info: settings from "+filepath.Join(dir, SettingsFile), "Monthly estimate up $4,412", "monthly cost grew by $4,412")
	if strings.Contains(r.stdout, "traces") {
		t.Error("pipeline from the settings ignored")
	}
	// The command line wins over the settings.
	pipetest("diff", "--config", filepath.Join(dir, "collector.no-health-filter.yaml"), "--fail-on", "drop>99%").want(t, 0, "logs/app: changed")
	// --settings and $PIPETEST_SETTINGS name another file; an empty one sets nothing.
	empty := write(t, filepath.Join(t.TempDir(), "empty.yaml"), "")
	pipetest("diff", "--settings", empty, "--config", "x").want(t, 2, "--config and --fixtures are required")
	t.Setenv(SettingsEnv, empty)
	pipetest("diff", "--config", "x").want(t, 2, "--config and --fixtures are required")
	t.Setenv(SettingsEnv, "")

	for _, tc := range []struct{ content, err string }{
		{"diff: [", "settings " + filepath.Join(dir, SettingsFile) + ": yaml"},
		{"bogus: 1", `unknown key "bogus": want a command (build, capture, comment, coverage, diff, fanout, init, lint, record, report, run, upgrade, version) or a flag name`},
		{"settings: x", `unknown key "settings"`},
		{"diff: 3", "diff: want a map of diff flags"},
		{"diff: {strict: true}", `unknown key "strict" in diff (flags: base, base-config`},
		{"diff: {volume-factor: lots}", `volume-factor: invalid argument "lots"`},
	} {
		write(t, filepath.Join(dir, SettingsFile), tc.content)
		pipetest("diff").want(t, 2, tc.err)
	}
	pipetest("diff", "--settings", filepath.Join(dir, "missing.yaml")).want(t, 2, "settings: open")
	write(t, filepath.Join(dir, SettingsFile), "lint: {}\n")
	pipetest("version").want(t, 0, "info: settings from")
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
	pipetest("version").want(t, 2, "settings: no cwd")
}
