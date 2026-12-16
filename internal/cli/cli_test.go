package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/upgrade"

	"github.com/otelsight/otelsight/internal/version"
)

type result struct {
	code           int
	stdout, stderr string
}

func otelsight(tb testing.TB, args ...string) result {
	tb.Helper()
	var out, errb bytes.Buffer
	code := Execute(tb.Context(), args, &out, &errb)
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

// example copies examples/basic to a temp dir and returns it.
func example(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "basic")
	if err := os.CopyFS(dir, os.DirFS("../../examples/basic")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRoot(t *testing.T) {
	otelsight(t, "version").want(t, 0, "otelsight dev", "collector "+version.Collector)
	otelsight(t, "run", "--bogus").want(t, 2, "error: unknown flag: --bogus")
	if (&exitError{code: 1}).Error() != "exit 1" || (&exitError{code: 2, err: errors.New("x")}).Error() != "x" {
		t.Error("exitError.Error")
	}
}

func TestRun(t *testing.T) {
	dir := example(t)
	pf := filepath.Join(dir, "otelsight.yaml")
	otelsight(t, "run", pf).want(t, 0, "PASS  drops k8s health checks", "9 passed, 0 failed, 0 errors", "info: processor memory_limiter replaced by a passthrough")

	t.Chdir(dir)
	otelsight(t, "run", "--run", "^drops").want(t, 0, "2 passed")
	otelsight(t, "run", "--run", "nothing").want(t, 2, `no test matches --run "nothing"`)
	otelsight(t, "run", "--run", "(").want(t, 2, "--run:")
	otelsight(t, "run", "--format", "xml").want(t, 2, `--format "xml"`)
	otelsight(t, "run", "missing.yaml").want(t, 2, "test file:")

	r := otelsight(t, "run", "--format", "json")
	var js struct {
		Tests   []map[string]any
		Summary map[string]int
	}
	if err := json.Unmarshal([]byte(r.stdout), &js); err != nil || js.Summary["pass"] != 9 {
		t.Errorf("json: %v %s", err, r.stdout)
	}
	r = otelsight(t, "run", "--format", "junit")
	var ju junitSuites
	if err := xml.Unmarshal([]byte(r.stdout), &ju); err != nil || ju.Tests != 9 || ju.Failures != 0 {
		t.Errorf("junit: %v %s", err, r.stdout)
	}
}

func TestRunFailures(t *testing.T) {
	dir := example(t)
	pf := filepath.Join(dir, "otelsight.yaml")
	// A broader filter: tests fail with readable messages.
	b, _ := os.ReadFile(filepath.Join(dir, "collector.filter-broad.yaml"))
	write(t, filepath.Join(dir, "collector.yaml"), string(b))
	r := otelsight(t, "run", pf)
	r.want(t, 1, "FAIL  keeps application logs", "count:\n        got 2 records, want at least 10",
		"snapshot golden/app-logs.json differs from the output:", "--- golden/app-logs.json\n", "+++ actual", "... ")
	if strings.Count(r.stdout, "\n") > 400 {
		t.Errorf("diff not trimmed: %d lines", strings.Count(r.stdout, "\n"))
	}
	full := otelsight(t, "run", pf, "-v")
	if strings.Contains(full.stdout, "more lines (run with -v") {
		t.Error("-v trimmed the diff")
	}
	otelsight(t, "run", pf, "--format", "junit").want(t, 1, `failures="2"`, "count: got 2 records")

	// Missing golden, an error, a failing condition with its examples.
	write(t, pf, `config: collector.yaml
tests:
  - name: missing golden
    pipeline: logs/app
    input: fixtures/app.otlp.json
    snapshot: golden/none.json
  - name: unsupported
    pipeline: logs/app
    input: fixtures/app.otlp.json
    expect: {all: 'attributes[ == 1'}
  - name: no debug
    pipeline: logs/app
    input: fixtures/app.otlp.json
    expect: {all: 'severity_number > 9'}
`)
	r = otelsight(t, "run", pf)
	r.want(t, 2, "snapshot golden/none.json is missing: run `otelsight run --update` to create it",
		"ERROR unsupported", `condition "attributes[ == 1"`, "all: severity_number > 9", `{"record":`)
	otelsight(t, "run", pf, "--format", "json").want(t, 2, `"missing": true`, `"error": "test \"unsupported\"`)
	otelsight(t, "run", pf, "--format", "junit").want(t, 2, `errors="1"`, "snapshot golden/none.json differs or is missing")
	otelsight(t, "run", pf, "--update").want(t, 2, "wrote golden/none.json")

	write(t, pf, "config: nope.yaml\ntests:\n  - {name: t, pipeline: logs, input: x, snapshot: y}\n")
	otelsight(t, "run", pf).want(t, 2, "config")
}

func TestRunUpdate(t *testing.T) {
	dir := example(t)
	pf := filepath.Join(dir, "otelsight.yaml")
	golden := filepath.Join(dir, "golden", "checkout.json")
	before, _ := os.ReadFile(golden)
	if err := os.Remove(golden); err != nil {
		t.Fatal(err)
	}
	otelsight(t, "run", pf, "--update").want(t, 0, "wrote golden/checkout.json")
	after, _ := os.ReadFile(golden)
	if !bytes.Equal(before, after) {
		t.Error("regenerated golden file differs from the committed one")
	}
	r := otelsight(t, "run", pf, "--update")
	if strings.Contains(r.stdout, "wrote") {
		t.Errorf("second update rewrote files:\n%s", r.stdout)
	}
}

func TestDiff(t *testing.T) {
	dir := example(t)
	base, head := filepath.Join(dir, "collector.yaml"), filepath.Join(dir, "collector.filter-broad.yaml")
	fx := filepath.Join(dir, "fixtures", "mixed.otlp.json")
	otelsight(t, "diff", "--base-config", base, "--config", head, "--fixtures", fx).
		want(t, 0, "logs/app: changed (28 records in)", "records out    14 -> 2 (-85.7%)", "attrs removed  record: http.request.method")
	otelsight(t, "diff", "--base-config", base, "--config", head, "--fixtures", fx, "--format", "markdown", "--fail-on", "drop>30%,attrs-removed").
		want(t, 1, "<!-- otelsight-diff -->", "| logs/app | 14 → 2 (-86%) |", "fail-on:\n  logs/app: records out fell 85.7%")
	otelsight(t, "diff", "--base-config", base, "--config", head, "--fixtures", fx, "--format", "json", "--cost-per-gb", "0.3", "--volume-factor", "1000", "--pipeline", "logs/app").
		want(t, 0, `"cost_per_month"`, `"pipeline": "logs/app"`)
	all := filepath.Join(dir, "fixtures", "*.otlp.json")
	otelsight(t, "diff", "--base-config", base, "--config", base, "--fixtures", all, "--format", "markdown", "--cost-per-gb", "0.30", "--monthly-input", "logs=45TB, traces=5TB").
		want(t, 0, "45.0 TB of OTLP logs and 5.0 TB of OTLP traces received a month")
	// Each exporter's copy is priced; otlp_grpc at $0.60 doubles the $0.30 default.
	cheap := otelsight(t, "diff", "--base-config", base, "--config", base, "--fixtures", all, "--format", "json", "--cost-per-gb", "0.30", "--monthly-input", "50TB")
	dear := otelsight(t, "diff", "--base-config", base, "--config", base, "--fixtures", all, "--format", "json", "--cost-per-gb", "0.30", "--monthly-input", "50TB", "--exporter-cost", "otlp_grpc=$0.60, debug=0")
	if !strings.Contains(cheap.stdout, `"cost_per_month": 6061.2`) || !strings.Contains(dear.stdout, `"cost_per_month": 12122.4`) || !strings.Contains(dear.stdout, `"price": 0.6`) {
		t.Errorf("exporter prices:\n%s", dear.stdout)
	}
	otelsight(t, "diff", "--base-config", base, "--config", filepath.Join(dir, "collector.no-health-filter.yaml"), "--fixtures", all, "--format", "markdown",
		"--cost-per-gb", "0.30", "--monthly-input", "50TB", "--fail-on", "cost-up>$1000").
		want(t, 1, "**Monthly estimate up $4,412** ($8,370 → $12,782)", "monthly cost grew by $4,412 a month (more than $1,000)",
			"50.0 TB of OTLP input a month: the fixtures' 15.1 kB in and 12.9 kB out (85% of the input) scale to 42.6 TB out a month.")

	for _, tc := range []struct {
		args []string
		err  string
	}{
		{[]string{"--config", head}, "--config and --fixtures are required"},
		{[]string{"--config", head, "--fixtures", fx}, "exactly one of --base and --base-config"},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--format", "html"}, `--format "html"`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--fail-on", "nope"}, `--fail-on "nope"`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", "nope.yaml"}, "base: config"},
		{[]string{"--config", "nope.yaml", "--fixtures", fx, "--base-config", base}, "head: config"},
		{[]string{"--config", head, "--fixtures", filepath.Join(dir, "none*"), "--base-config", base}, "no file matches"},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--pipeline", "logs/x"}, `pipeline "logs/x" is in neither config`},
		{[]string{"--config", head, "--fixtures", fx, "--base", "HEAD"}, "--base HEAD:"},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--monthly-input", "50TB", "--volume-factor", "2"}, "not both"},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--monthly-input", "lots"}, `--monthly-input: size "lots"`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--monthly-input", "logs=1TB,spans=2TB"}, `--monthly-input: signal "spans": want logs, traces or metrics`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--monthly-input", "logs=1TB,logs=2TB"}, "--monthly-input: signal logs is given twice"},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--monthly-input", "logs=lots"}, `--monthly-input: logs: size "lots"`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--exporter-cost", "otlp_grpc"}, `--exporter-cost "otlp_grpc": want <exporter>=<price per GB>, or`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--exporter-cost", "a=cheap"}, `--exporter-cost a: "cheap": want`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--exporter-cost", "=1"}, `--exporter-cost "=1"`},
		{[]string{"--config", head, "--fixtures", fx, "--base-config", base, "--exporter-cost", "a=-1"}, `--exporter-cost a: "-1": want`},
	} {
		otelsight(t, append([]string{"diff"}, tc.args...)...).want(t, 2, tc.err)
	}
}

func TestDiffGitBase(t *testing.T) {
	dir := example(t)
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// Helm values of opentelemetry-kube-stack: two collectors, one picked by name.
	stack := func(path string) string {
		return "collectors:\n  daemon:\n    config:\n      processors: {filter: {logs: {log_record: ['attributes[\"url.path\"] == \"" + path + "\"']}}}\n      service: {pipelines: {logs/app: {processors: [filter]}}}\n  cluster:\n    config:\n      service: {pipelines: {metrics: {}}}\n"
	}
	values := write(t, filepath.Join(dir, "values.yaml"), stack("/healthz"))
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	write(t, values, stack("/api/orders"))
	otelsight(t, "diff", "--base", "HEAD", "--config", values+"#daemon", "--fixtures", filepath.Join(dir, "fixtures", "mixed.otlp.json")).
		want(t, 0, "info: config from Helm values collectors.daemon.config", "logs/app: changed")
	otelsight(t, "lint", "--config", values+"#daemon", "--fixtures", filepath.Join(dir, "fixtures", "mixed.otlp.json")).
		want(t, 0, "info: config from Helm values collectors.daemon.config")
	b, _ := os.ReadFile(filepath.Join(dir, "collector.filter-broad.yaml"))
	write(t, filepath.Join(dir, "collector.yaml"), string(b))
	otelsight(t, "diff", "--base", "HEAD", "--config", filepath.Join(dir, "collector.yaml"), "--fixtures", filepath.Join(dir, "fixtures", "mixed.otlp.json"), "--fail-on", "drop>50%").
		want(t, 1, "records out    14 -> 2", "fail-on:")
	write(t, filepath.Join(dir, "new", "collector.yaml"), string(b))
	otelsight(t, "diff", "--base", "HEAD", "--config", filepath.Join(dir, "new", "collector.yaml"), "--fixtures", filepath.Join(dir, "fixtures", "mixed.otlp.json")).
		want(t, 0, "does not exist at HEAD: every pipeline is new", "logs/app: pipeline added in head")
}

func TestCapture(t *testing.T) {
	dir := t.TempDir()
	in := "../../testdata/capture/file-exporter.jsonl"
	out := filepath.Join(dir, "fixture.otlp.json")
	otelsight(t, "capture", "--input", in, "--samples", "8", "--dedup", "--redact", "hash:user.id", "-o", out).
		want(t, 0, "records in     60", "duplicates     20 dropped", "records kept   8", "hash:user.id 8", "default:email 16", "wrote "+out+" (logs)")
	b, _ := os.ReadFile(out)
	for _, leak := range []string{"example.com", "hunter2", "10.42.", "eyJ", "sess-secret"} {
		if bytes.Contains(b, []byte(leak)) {
			t.Errorf("%s leaked", leak)
		}
	}
	v, err := fixture.ReadVolume(out)
	if err != nil || v == nil || v.RecordsReceived != 60 || v.RecordsKept != 8 || v.WindowSeconds <= 0 || v.Source != "capture" || len(v.RecordedAt) != len("2006-01-02") {
		t.Errorf("volume from timestamps: %+v %v", v, err)
	}
	// The window is the whole input's span, the same with and without sampling and dedup.
	full := filepath.Join(dir, "full.json")
	otelsight(t, "capture", "--input", in, "-o", full).want(t, 0)
	if all, _ := fixture.ReadVolume(full); all == nil || all.WindowSeconds != v.WindowSeconds {
		t.Errorf("window after sampling %v, of the whole input %+v", v.WindowSeconds, all)
	}
	sampled := filepath.Join(dir, "one-sample.json")
	otelsight(t, "capture", "--input", in, "--samples", "1", "-o", sampled).want(t, 0)
	if one, _ := fixture.ReadVolume(sampled); one == nil || one.WindowSeconds != v.WindowSeconds {
		t.Errorf("one sample kept: window %+v, want %v", one, v.WindowSeconds)
	}
	gzOut := filepath.Join(dir, "fixture.otlp.json.gz")
	otelsight(t, "capture", "--input", in, "--window", "10m", "-o", gzOut).want(t, 0, "volume         ", "over 10m0s (from --window)")
	if ps, err := fixture.ReadFile(gzOut); err != nil || len(ps) == 0 {
		t.Errorf("compressed capture does not read back: %v", err)
	}
	one := write(t, filepath.Join(dir, "one.json"), `{"resourceLogs":[{"resource":{},"scopeLogs":[{"logRecords":[{"timeUnixNano":"5","body":{"stringValue":"x"}}]}]}]}`)
	otelsight(t, "capture", "--input", one, "-o", filepath.Join(dir, "one.out.json")).want(t, 0, "volume         unknown: the records span no time")
	blocked := filepath.Join(dir, "blocked.json")
	if err := os.MkdirAll(blocked+fixture.VolumeSuffix, 0o755); err != nil {
		t.Fatal(err)
	}
	otelsight(t, "capture", "--input", in, "-o", blocked).want(t, 2, "is a directory")
	r := otelsight(t, "capture", "--input", in, "--no-default-redact", "-o", out)
	r.want(t, 0, "records kept   60")
	if strings.Contains(r.stdout, "redacted") || strings.Contains(r.stdout, "duplicates") {
		t.Errorf("summary:\n%s", r.stdout)
	}
	for _, tc := range []struct {
		args []string
		err  string
	}{
		{[]string{"--input", in}, "--input and -o are required"},
		{[]string{"--input", in, "-o", out, "--samples", "-1"}, "--samples -1"},
		{[]string{"--input", in, "-o", out, "--redact", "nope"}, `--redact "nope"`},
		{[]string{"--input", "missing.json", "-o", out}, "fixture:"},
		{[]string{"--input", in, "-o", dir}, "is a directory"},
	} {
		otelsight(t, append([]string{"capture"}, tc.args...)...).want(t, 2, tc.err)
	}
}

func TestLint(t *testing.T) {
	dir := example(t)
	cfg, fx := filepath.Join(dir, "collector.yaml"), filepath.Join(dir, "fixtures", "*.otlp.json")
	otelsight(t, "lint", "--config", cfg, "--fixtures", fx).want(t, 0, "0 findings")
	// The PII scan, on by default, also runs without a config. The examples
	// pass: their emails use example.com, reserved for documentation.
	otelsight(t, "lint", "--fixtures", fx).want(t, 0, "0 findings")
	raw := "../../testdata/capture/file-exporter.jsonl"
	otelsight(t, "lint", "--fixtures", raw).want(t, 1, "[pii]:", "default:sensitive-key", "default:ipv4")
	otelsight(t, "lint", "--fixtures", raw, "--no-pii", "--config", cfg).want(t, 0)
	// A null in a list is a fixture error, not a panic.
	null := write(t, filepath.Join(dir, "null.otlp.json"), `{"resourceLogs":[null]}`)
	otelsight(t, "lint", "--fixtures", null).want(t, 2, "resourceLogs[0] is null")
	policy := write(t, filepath.Join(dir, "policy.yaml"), "default_rules: false\nrules: [\"regex:orders\"]\n")
	otelsight(t, "lint", "--fixtures", raw, "--redact-config", policy).want(t, 1, "regex:orders")
	otelsight(t, "lint", "--config", cfg, "--fixtures", fx, "--format", "json").want(t, 0, "[]")
	set := `processors.transform/severity.log_statements=[{context: log, statements: ['set(severity_text, "X") where attributes["http.method"] == "GET"']}]`
	otelsight(t, "lint", "--config", cfg, "--fixtures", fx, "--set", set).want(t, 0, "[unknown-attribute]", `the fixtures carry "http.request.method"`, "2 findings")
	otelsight(t, "lint", "--config", cfg, "--fixtures", fx, "--set", set, "--strict", "--format", "json").want(t, 1, `"rule": "ottl-never-matches"`)
	for _, tc := range []struct {
		args []string
		err  string
	}{
		{[]string{"--config", cfg}, "--fixtures is required"},
		{[]string{"--fixtures", fx, "--no-pii"}, "nothing to check"},
		{[]string{"--fixtures", fx, "--redact-config", "nope.yaml"}, "redact config"},
		{[]string{"--config", cfg, "--fixtures", fx, "--format", "md"}, `--format "md"`},
		{[]string{"--config", "nope.yaml", "--fixtures", fx}, "config"},
		{[]string{"--config", cfg, "--fixtures", "nope*"}, "no file matches"},
		{[]string{"--config", cfg, "--fixtures", fx, "--pipeline", "logs/x"}, `pipeline "logs/x"`},
		{[]string{"--fixtures", write(t, filepath.Join(dir, "bad.json"), `{"resourceLogs":[1]}`)}, "object 1: decode logs"},
	} {
		otelsight(t, append([]string{"lint"}, tc.args...)...).want(t, 2, tc.err)
	}
}

func TestOutputs(t *testing.T) {
	dir := example(t)
	pf := filepath.Join(dir, "otelsight.yaml")
	out := t.TempDir()
	otelsight(t, "outputs", pf, "--dir", out).want(t, 0)
	es, err := os.ReadFile(filepath.Join(out, upgrade.ManifestName))
	if err != nil || !strings.Contains(string(es), `"records_in": 16`) || !strings.Contains(string(es), `"file": "007.json"`) {
		t.Errorf("manifest: %s %v", es, err)
	}
	otelsight(t, "outputs", pf).want(t, 2, "--dir is required")
	otelsight(t, "outputs", filepath.Join(dir, "missing.yaml"), "--dir", out).want(t, 2, "test file:")
	otelsight(t, "outputs", pf, "--dir", filepath.Join(out, "missing")).want(t, 2, "no such file or directory")

	write(t, pf, "config: collector.yaml\ntests:\n  - {name: t, pipeline: logs/x, input: x, snapshot: y}\n")
	otelsight(t, "outputs", pf, "--dir", out).want(t, 0)
	es, _ = os.ReadFile(filepath.Join(out, upgrade.ManifestName))
	if !strings.Contains(string(es), `"error": "pipeline \"logs/x\"`) {
		t.Errorf("manifest: %s", es)
	}
	otelsight(t, "outputs", pf, "--dir", filepath.Join(out, "missing")).want(t, 2, "no such file or directory")
	write(t, pf, "config: nope.yaml\ntests:\n  - {name: t, pipeline: logs/x, input: x, snapshot: y}\n")
	otelsight(t, "outputs", pf, "--dir", out).want(t, 2, "config")
}

// fakeRunner builds nothing and runs `outputs` in process; the target build
// sees a broader filter through OTELSIGHT_TEST_HEAD.
func fakeRunner(t *testing.T, headConfig, fail string) upgrade.Runner {
	return func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		if fail != "" && strings.Contains(call, fail) {
			return nil, errors.New(fail + " failed")
		}
		switch {
		case name == "go" && len(args) > 0 && args[0] == "list":
			return []byte(args[len(args)-1] + " v0.150.0 v0.160.0 v0.166.0 v0.167.0"), nil
		case name == "go" && len(args) > 1 && args[1] == "edit":
			return []byte(`{"Require":[{"Path":"go.opentelemetry.io/collector/processor/batchprocessor","Version":"v0.166.0"}]}`), nil
		case name == "go":
			return nil, nil
		}
		if strings.HasSuffix(name, "otelsight-v0.167.0") {
			// The target build: same tests, the broad filter config.
			b, err := os.ReadFile(args[1])
			if err != nil {
				return nil, err
			}
			alt := strings.Replace(string(b), "config: collector.yaml", "config: "+headConfig, 1)
			p := filepath.Join(filepath.Dir(args[1]), "head.otelsight.yaml")
			if err := os.WriteFile(p, []byte(alt), 0o644); err != nil {
				return nil, err
			}
			args = append([]string{args[0], p}, args[2:]...)
		}
		if r := otelsight(t, args...); r.code != 0 {
			return nil, errors.New(r.stderr)
		}
		return nil, nil
	}
}

func TestUpgrade(t *testing.T) {
	dir := example(t)
	pf := filepath.Join(dir, "otelsight.yaml")
	defer func() {
		runCommand, executable, mkdirTemp, absPath = upgrade.Exec, os.Executable, os.MkdirTemp, filepath.Abs //nolint:usetesting // resets the seam to the real function
	}()
	executable = func() (string, error) { return "self", nil }

	runCommand = fakeRunner(t, "collector.yaml", "")
	otelsight(t, "upgrade", pf, "--to", "v0.167.0", "--source", dir).want(t, 0, "otelsight upgrade", "drops k8s health checks: unchanged", "info: building otelsight against Collector v0.167.0")

	runCommand = fakeRunner(t, "collector.filter-broad.yaml", "")
	otelsight(t, "upgrade", pf, "--to", "v0.167.0", "--source", dir, "--format", "markdown", "--fail-on", "drop>10%", "--keep").
		want(t, 1, "<!-- otelsight-upgrade -->", "| keeps application logs | 14 → 2 (-86%)", "info: scratch directory")

	t.Chdir(dir)
	otelsight(t, "upgrade", "--to", "v0.167.0", "--source", dir, "--format", "json").want(t, 0, `"title": "otelsight upgrade"`)

	boom := errors.New("boom")
	for _, tc := range []struct {
		name string
		args []string
		set  func()
		err  string
	}{
		{"no --to", nil, func() {}, "--to is required"},
		{"format", []string{"--to", "v0.1.0", "--format", "x"}, func() {}, `--format "x"`},
		{"fail-on", []string{"--to", "v0.1.0", "--fail-on", "x"}, func() {}, `--fail-on "x"`},
		{"abs", []string{"--to", "v0.1.0"}, func() { absPath = func(string) (string, error) { return "", boom } }, "boom"},
		{"executable", []string{"--to", "v0.1.0"}, func() { executable = func() (string, error) { return "", boom } }, "boom"},
		{"tempdir", []string{"--to", "v0.1.0"}, func() { mkdirTemp = func(string, string) (string, error) { return "", boom } }, "boom"},
		{"build", []string{"--to", "v0.167.0", "--source", dir}, func() { runCommand = fakeRunner(t, "collector.yaml", "go build") }, "go build failed"},
		{"base outputs", []string{"--to", "v0.167.0", "--source", dir}, func() { runCommand = fakeRunner(t, "collector.yaml", "base") }, "base failed"},
		{"head outputs", []string{"--to", "v0.167.0", "--source", dir}, func() { runCommand = fakeRunner(t, "collector.yaml", "head") }, "head failed"},
		{"compare", []string{"--to", "v0.167.0", "--source", dir}, func() {
			write(t, filepath.Join(dir, "traces-only.yaml"), "service:\n  pipelines:\n    traces: {}\n")
			runCommand = fakeRunner(t, "traces-only.yaml", "")
		}, `target: "pipeline \"logs/app\" is not in service::pipelines`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runCommand, executable, mkdirTemp, absPath = fakeRunner(t, "collector.yaml", ""), func() (string, error) { return "self", nil }, os.MkdirTemp, filepath.Abs //nolint:usetesting // resets the seam to the real function
			tc.set()
			otelsight(t, append([]string{"upgrade", pf}, tc.args...)...).want(t, 2, tc.err)
		})
	}
}
