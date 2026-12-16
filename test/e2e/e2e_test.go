// Package e2e builds the otelsight binary and runs it against the examples
// and testdata, checking exit codes and output. Run with -update to rewrite
// the CLI golden outputs in testdata/golden.
package e2e

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/version"
)

var update = flag.Bool("update", false, "rewrite the CLI golden outputs")

var (
	bin  string // the otelsight binary under test
	root string // the repository root
)

// TestMain builds the binary once. With OTELSIGHT_E2E_COVERDIR set, the
// binary is built with -cover and writes coverage there, for the merged
// coverage gate (`make cover`).
func TestMain(m *testing.M) {
	flag.Parse()
	code, err := setup(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}

func setup(m *testing.M) (int, error) {
	wd, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	root = filepath.Clean(filepath.Join(wd, "..", ".."))
	dir, err := os.MkdirTemp("", "otelsight-e2e-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	bin = filepath.Join(dir, "otelsight")
	args := []string{"build", "-o", bin}
	if os.Getenv("OTELSIGHT_E2E_COVERDIR") != "" {
		args = append(args, "-cover", "-coverpkg=github.com/otelsight/otelsight/...")
	}
	cmd := exec.Command("go", append(args, "./cmd/otelsight")...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return 0, fmt.Errorf("go build: %w\n%s", err, out)
	}
	return m.Run(), nil
}

type result struct {
	code   int
	stdout string
	stderr string
}

// otelsight runs the binary in dir.
func otelsight(t *testing.T, dir string, args ...string) result {
	t.Helper()
	return otelsightEnv(t, dir, nil, args...)
}

// otelsightEnv runs the binary in dir with extra environment variables.
func otelsightEnv(t *testing.T, dir string, env []string, args ...string) result {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if d := os.Getenv("OTELSIGHT_E2E_COVERDIR"); d != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+d)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return result{code, out.String(), errb.String()}
}

func (r result) want(t *testing.T, code int, contains ...string) {
	t.Helper()
	if r.code != code {
		t.Errorf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", r.code, code, r.stdout, r.stderr)
	}
	for _, c := range contains {
		if !strings.Contains(r.stdout+r.stderr, c) {
			t.Errorf("output lacks %q\nstdout:\n%s\nstderr:\n%s", c, r.stdout, r.stderr)
		}
	}
}

var durations = regexp.MustCompile(`\(\d+ms\)`)

// mask removes what changes between runs and machines: durations and temp paths.
func mask(s, dir string) string {
	s = durations.ReplaceAllString(s, "(Xms)")
	return strings.ReplaceAll(s, dir, "$DIR")
}

// golden compares got to testdata/golden/name, or rewrites it with -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join(root, "test", "e2e", "testdata", "golden", name)
	if *update {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run go test ./test/e2e -update)", err)
	}
	if w := current(string(want)); w != got {
		t.Errorf("%s differs (run go test ./test/e2e -update to accept):\ngot:\n%s\nwant:\n%s", name, got, w)
	}
}

// footer is the version line of a markdown comment, which follows the Collector release.
var footer = regexp.MustCompile(`on Collector v\d+\.\d+\.\d+\.`)

// current puts the running Collector release in a stored golden's footer, so a
// Collector bump does not need the goldens regenerated.
func current(golden string) string {
	return footer.ReplaceAllLiteralString(golden, "on Collector "+version.Collector+".")
}

// copyBasic copies examples/basic to a temp dir.
func copyBasic(t *testing.T) string {
	t.Helper()
	rel := filepath.Join("examples", "basic")
	dir := filepath.Join(t.TempDir(), filepath.Base(rel))
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(root, rel))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestVersion(t *testing.T) {
	otelsight(t, root, "version").want(t, 0, "otelsight dev", "collector "+version.Collector+" (core and contrib)")
}

func TestRunExample(t *testing.T) {
	dir := copyBasic(t)
	r := otelsight(t, dir, "run")
	r.want(t, 0, "9 passed, 0 failed, 0 errors")
	golden(t, "run.txt", mask(r.stdout, dir))
	golden(t, "run.stderr.txt", r.stderr)
	r = otelsight(t, dir, "run", "--format", "junit")
	r.want(t, 0, `<testsuites name="otelsight" tests="9" failures="0" errors="0"`)
	otelsight(t, filepath.Join(root, "examples", "connectors"), "run").want(t, 0, "5 passed, 0 failed, 0 errors")
}

// TestKubernetesExamples runs the suites whose config sits in Helm values or
// an Operator manifest, and pins the fanout overlay each one gets.
func TestKubernetesExamples(t *testing.T) {
	for _, tc := range []struct {
		dir, config, from, passed string
	}{
		{"helm", "values.yaml", "Helm values config", "2 passed"},
		{"kube-stack", "values.yaml#daemon", "Helm values collectors.daemon.config", "2 passed"},
		{"operator", "collector.yaml#gateway", "OpenTelemetryCollector gateway", "3 passed"},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			dir := filepath.Join(root, "examples", tc.dir)
			otelsight(t, dir, "run").want(t, 0, tc.passed+", 0 failed, 0 errors", "info: config from "+tc.from)
			r := otelsight(t, dir, "fanout", "--config", tc.config, "--endpoint", "otelsight-record.observability.svc:4317", "--insecure")
			r.want(t, 0)
			golden(t, "fanout-"+tc.dir+".yaml", r.stdout)
		})
	}
}

func TestRunFilterChangeFails(t *testing.T) {
	dir := copyBasic(t)
	if err := os.WriteFile(filepath.Join(dir, "collector.yaml"), []byte(read(t, filepath.Join(dir, "collector.filter-broad.yaml"))), 0o644); err != nil {
		t.Fatal(err)
	}
	r := otelsight(t, dir, "run")
	r.want(t, 1, "FAIL  keeps application logs", "got 2 records, want at least 10", "7 passed, 2 failed, 0 errors")
	golden(t, "run-filter-broad.txt", mask(r.stdout, dir))
}

func TestRunUpdate(t *testing.T) {
	dir := copyBasic(t)
	goldenDir := filepath.Join(dir, "golden")
	before := map[string]string{}
	entries, _ := os.ReadDir(goldenDir)
	for _, e := range entries {
		before[e.Name()] = read(t, filepath.Join(goldenDir, e.Name()))
		if err := os.Remove(filepath.Join(goldenDir, e.Name())); err != nil {
			t.Fatal(err)
		}
	}
	otelsight(t, dir, "run").want(t, 1, "is missing: run `otelsight run --update`")
	otelsight(t, dir, "run", "--update").want(t, 0, "wrote golden/app-logs.json", "wrote golden/checkout.json")
	for name, want := range before {
		if got := read(t, filepath.Join(goldenDir, name)); got != want {
			t.Errorf("regenerated %s differs from the committed file", name)
		}
	}
	r := otelsight(t, dir, "run")
	r.want(t, 0, "9 passed")
	if strings.Contains(r.stdout, "wrote") {
		t.Error("a plain run wrote files")
	}
}

func TestDeterminism(t *testing.T) {
	dir := copyBasic(t)
	var first string
	for i := range 5 {
		out := t.TempDir()
		otelsight(t, dir, "outputs", "--dir", out).want(t, 0)
		var all strings.Builder
		entries, _ := os.ReadDir(out)
		for _, e := range entries {
			all.WriteString(e.Name() + "\n" + read(t, filepath.Join(out, e.Name())))
		}
		r := otelsight(t, dir, "run", "--format", "json")
		all.WriteString(regexp.MustCompile(`"duration_ms": \d+`).ReplaceAllString(r.stdout, ""))
		if i > 0 && all.String() != first {
			t.Fatalf("run %d produced different bytes", i+1)
		}
		first = all.String()
	}
}

func TestDiffExample(t *testing.T) {
	dir := filepath.Join(root, "examples", "basic")
	args := []string{"diff", "--base-config", "collector.yaml", "--config", "collector.filter-broad.yaml", "--fixtures", "fixtures/mixed.otlp.json"}
	r := otelsight(t, dir, args...)
	r.want(t, 0, "records out    14 -> 2 (-85.7%)", "attrs removed  record: http.request.method, http.response.status_code, order.id, url.path, user.email")
	golden(t, "diff.txt", r.stdout)
	r = otelsight(t, dir, append(args, "--format", "markdown")...)
	r.want(t, 0, "<!-- otelsight-diff -->", "| logs/app | 14 → 2 (-86%) |")
	golden(t, "diff.md", r.stdout)
	r = otelsight(t, dir, append(args, "--format", "markdown", "--fail-on", "drop>30%,attrs-removed")...)
	r.want(t, 1, "fail-on:\n  logs/app: records out fell 85.7% (more than 30%)")
	otelsight(t, dir, append(args, "--format", "json")...).want(t, 0, `"status": "changed"`)
}

// The examples/regressions demo: each case fails its rules, and its
// committed expected.md is exactly the comment otelsight renders.
func TestRegressionsExample(t *testing.T) {
	dir := filepath.Join(root, "examples", "regressions")
	for _, c := range []struct{ name, failOn, want string }{
		{"cardinality", "series-up>50%,cardinality", "metrics/red: cardinality warning on user.id"},
		{"error-drop", "errors-down>0%", "traces: error spans out fell 100.0% (more than 0%)"},
	} {
		r := otelsight(t, dir, "diff", "--base-config", "base.yaml", "--config", c.name+"/collector.yaml",
			"--fixtures", "fixtures/checkout.otlp.json", "--fail-on", c.failOn, "--format", "markdown")
		r.want(t, 1, c.want)
		p := filepath.Join(dir, c.name, "expected.md")
		if *update {
			if err := os.WriteFile(p, []byte(r.stdout), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if want, _ := os.ReadFile(p); current(string(want)) != r.stdout {
			t.Errorf("%s differs (run go test ./test/e2e -update to accept):\n%s", p, r.stdout)
		}
	}
}

func TestDiffPipelineMissingInBase(t *testing.T) {
	dir := filepath.Join(root, "examples", "basic")
	r := otelsight(t, dir, "diff", "--base-config", "../../test/e2e/testdata/negative/base-no-traces.yaml", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json", "--format", "markdown")
	r.want(t, 0, "| :new: traces | 11 | 2.3 kB |", "<summary><b>traces</b>: new pipeline, 11 records out</summary>")
}

func TestCapture(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(root, "testdata", "capture", "file-exporter.jsonl")
	out := filepath.Join(dir, "captured.otlp.json")
	r := otelsight(t, dir, "capture", "--input", in, "--samples", "8", "--dedup", "-o", out)
	r.want(t, 0, "records in     60", "duplicates     20 dropped", "records kept   8")
	golden(t, "capture.txt", mask(r.stdout, dir))
	got := read(t, out)
	for _, leak := range []string{"@example.com", "hunter2", "10.42.", "eyJhbGci", "sess-secret"} {
		if strings.Contains(got, leak) {
			t.Errorf("%s survived default redaction", leak)
		}
	}
	golden(t, "captured.otlp.json", got)
	// The capture is a fixture as is.
	cfg := "processors:\n  batch: {}\nservice:\n  pipelines:\n    logs:\n      processors: [batch]\n"
	tests := "config: collector.yaml\ntests:\n  - name: captured\n    pipeline: logs\n    input: captured.otlp.json\n    expect:\n      count: 8\n      none: 'IsMatch(body, \"@\")'\n"
	for name, content := range map[string]string{"collector.yaml": cfg, "otelsight.yaml": tests} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	otelsight(t, dir, "run").want(t, 0, "PASS  captured")
}

func TestLintExample(t *testing.T) {
	dir := filepath.Join(root, "examples", "basic")
	otelsight(t, dir, "lint", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json").want(t, 0, "0 findings")
	r := otelsight(t, dir, "lint", "--config", "collector.filter-broad.yaml", "--fixtures", "fixtures/health.otlp.json", "--strict")
	r.want(t, 1, "[ottl-always-matches]", "the filter drops everything")
}

func TestNegative(t *testing.T) {
	dir := filepath.Join(root, "test", "e2e", "testdata", "negative")
	for _, tc := range []struct {
		file string
		code int
		want []string
	}{
		{"unsupported-processor.yaml", 2, []string{`processor "spanmetrics" (type spanmetrics) is not supported by otelsight`, "docs/adding-a-processor.md"}},
		{"ottl-parse-error.yaml", 2, []string{`test "ottl-parse-error": condition "attributes[\"url.path\"] ==":`}},
		{"signal-mismatch.yaml", 2, []string{"fixture fixtures/logs.otlp.json is logs but pipeline traces takes traces"}},
		{"missing-golden.yaml", 1, []string{"snapshot golden/missing.json is missing"}},
		{"bad-keys.yaml", 2, []string{`line 6: unknown key "expcet" in test (allowed: name, pipeline, input, data, output, expect, snapshot)`}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			r := otelsight(t, dir, "run", tc.file)
			r.want(t, tc.code, tc.want...)
			golden(t, "negative-"+strings.TrimSuffix(tc.file, ".yaml")+".txt", fmt.Sprintf("exit %d\n%s%s", r.code, mask(r.stdout, dir), mask(r.stderr, dir)))
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "golden")); err == nil {
		t.Error("a negative test wrote a golden file")
	}
}
