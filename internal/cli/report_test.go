package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitExample is examples/basic as a git repository with one commit.
func gitExample(t *testing.T) string {
	t.Helper()
	dir := example(t)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func TestReport(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	raw, _ := filepath.Abs("../../testdata/capture/file-exporter.jsonl")
	ops, _ := filepath.Abs("../../examples/operator/collector.yaml")
	dir := gitExample(t)
	chdir(t, dir)
	otelsight(t, "report").want(t, 2, "--base is required")

	// Unchanged config, passing tests, clean fixtures: exit 0, stdout.
	r := otelsight(t, "report", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json",
		"--pipeline", "logs/app", "--exporter-cost", "debug=0", "--cost-per-gb", "0.30", "--test-file", "otelsight.yaml", "--test-file", " ")
	r.want(t, 0, "<!-- otelsight-diff -->", "#### Tests", ":white_check_mark: <b>otelsight.yaml</b>: 9 passed, 0 failed, 0 errors", "#### PII\n\n:white_check_mark:")
	if !strings.HasSuffix(r.stdout, "This comment is updated on every push.</sub>\n") || strings.Count(r.stdout, "This comment is updated") != 1 {
		t.Errorf("footer is not last:\n%s", r.stdout)
	}

	// The PR: a broader filter. Rules and tests fail; the report is written.
	write(t, filepath.Join(dir, "collector.yaml"), readFile(t, filepath.Join(dir, "collector.filter-broad.yaml")))
	out := filepath.Join(t.TempDir(), "report.md")
	otelsight(t, "report", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json",
		"--fail-on", "drop>30%", "--test-file", "otelsight.yaml", "-o", out).want(t, 1)
	if rep := readFile(t, out); !strings.Contains(rep, "records out fell") || !strings.Contains(rep, ":x: <b>otelsight.yaml</b>") {
		t.Errorf("report:\n%s", rep)
	}

	// A diff that cannot run still yields a report; PII off.
	otelsight(t, "report", "--base", "HEAD", "--config", "missing.yaml", "--fixtures", "fixtures/*.otlp.json", "--pii-check=false").
		want(t, 1, "otelsight diff failed (exit 2):", "error: head: config missing.yaml")

	// PII in the fixtures, with a settings file passed on by name.
	settings := write(t, filepath.Join(t.TempDir(), "s.yaml"), "config: "+filepath.Join(dir, "collector.yaml")+"\n")
	r = otelsight(t, "report", "--settings", settings, "--base", "HEAD", "--fixtures", raw)
	r.want(t, 1, "#### PII\n\n> [!CAUTION]", "info: settings from "+settings)

	// Several configs, one report: a file per --config, a glob, each CR of a manifest.
	write(t, filepath.Join(dir, "ops.yaml"), readFile(t, ops))
	r = otelsight(t, "report", "--base", "HEAD", "--config", "collector.y*", "--config", filepath.Join(dir, "ops.yaml"), "--fixtures", "fixtures/*.otlp.json", "--pii-check=false")
	r.want(t, 0, "\n#### `collector.yaml`\n\n**", "\n#### `ops.yaml#gateway`\n", "\n#### `ops.yaml#agent`\n")
	if strings.Count(r.stdout, "<!-- otelsight-diff -->") != 1 || strings.Count(r.stdout, "This comment is updated") != 1 {
		t.Errorf("one marker, one footer:\n%s", r.stdout)
	}
	otelsight(t, "report", "--base", "HEAD", "--config", "nothing-*.yaml").want(t, 2, `config "nothing-*.yaml" matches no file`)
	otelsight(t, "report", "--base", "HEAD", "--config", "[").want(t, 2, "syntax error in pattern")

	otelsight(t, "report", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json", "-o", filepath.Join(dir, "no", "such", "dir", "r.md")).
		want(t, 2, "no such file or directory")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The PII scan reads only the fixtures: the settings file's configs are for
// the diff, and a scan that cannot run is not reported as PII.
func TestReportPIIScan(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := gitExample(t)
	chdir(t, dir)
	settings := write(t, filepath.Join(t.TempDir(), "s.yaml"), "config: ["+filepath.Join(dir, "collector.yaml")+", "+
		filepath.Join(dir, "collector.no-health-filter.yaml")+"]\nfixtures: "+filepath.Join(dir, "fixtures", "*.otlp.json")+"\n")
	r := otelsight(t, "report", "--settings", settings, "--base", "HEAD")
	r.want(t, 0, "#### PII\n\n:white_check_mark:")

	r = otelsight(t, "report", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json",
		"--redact-config", filepath.Join(dir, "missing.yaml"))
	r.want(t, 1, "#### PII\n\n> [!WARNING]\n> The PII scan could not run", "missing.yaml")
	if strings.Contains(r.stdout, "[!CAUTION]") {
		t.Errorf("a scan that cannot run reported as PII:\n%s", r.stdout)
	}
}

// report runs diff, so the settings file's diff section reaches it as it
// reaches otelsight diff: above the top level, below report's own section.
func TestReportDiffSection(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := gitExample(t)
	chdir(t, dir)
	write(t, filepath.Join(dir, "collector.yaml"), readFile(t, filepath.Join(dir, "collector.filter-broad.yaml")))
	head := "config: collector.yaml\nfixtures: fixtures/*.otlp.json\nfail-on: drop>99%\n"
	settings := write(t, filepath.Join(dir, "s.yaml"), head+"diff:\n  fail-on: drop>30%\n")
	otelsight(t, "diff", "--settings", settings, "--base", "HEAD").want(t, 1, "records out fell")
	otelsight(t, "report", "--settings", settings, "--base", "HEAD", "--pii-check=false").want(t, 1, "records out fell")

	write(t, settings, head+"diff:\n  fail-on: drop>30%\nreport:\n  fail-on: drop>99%\n")
	otelsight(t, "report", "--settings", settings, "--base", "HEAD", "--pii-check=false").want(t, 0)
}

// Backticks in the output of a test run stay inside the code block: a test
// name cannot end it and put live Markdown in the comment.
func TestReportFence(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := gitExample(t)
	chdir(t, dir)
	write(t, filepath.Join(dir, "fence.yaml"), "config: collector.yaml\ntests:\n  - name: \"x\\n```\\n[link](http://example.com)\"\n"+
		"    pipeline: logs/app\n    input: fixtures/app.otlp.json\n    expect: {count: 999}\n")
	r := otelsight(t, "report", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json",
		"--test-file", "fence.yaml", "--pii-check=false")
	r.want(t, 1, "````text\n")
	open := strings.Index(r.stdout, "````text\n")
	link := strings.Index(r.stdout, "[link](http://example.com)")
	end := strings.Index(r.stdout[open+1:], "\n````\n")
	if open < 0 || link < open || end < 0 || link > open+1+end {
		t.Errorf("the link is outside the code block:\n%s", r.stdout)
	}
}
