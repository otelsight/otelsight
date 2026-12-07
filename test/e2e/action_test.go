package e2e

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v4"
)

func runScript(t *testing.T, dir, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(filepath.Join(root, "action", script))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestActionScripts(t *testing.T) {
	tmp := t.TempDir()
	repo := copyBasic(t)
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	// The PR: a filter that drops much more.
	if err := os.WriteFile(filepath.Join(repo, "collector.yaml"), []byte(read(t, filepath.Join(repo, "collector.filter-broad.yaml"))), 0o644); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(tmp, "github_output")
	env := []string{
		"RUNNER_TEMP=" + tmp, "GITHUB_OUTPUT=" + out, "GITHUB_STEP_SUMMARY=" + filepath.Join(tmp, "summary"),
		"INPUT_BINARY=" + bin,
	}
	if o, err := runScript(t, repo, "install.sh", env...); err != nil {
		t.Fatalf("install.sh: %v\n%s", err, o)
	}
	if !strings.Contains(read(t, out), "path="+bin) {
		t.Errorf("install output: %s", read(t, out))
	}

	env = append(env, "OTELSIGHT="+bin, "INPUT_CONFIG=collector.yaml", "INPUT_FIXTURES=fixtures/mixed.otlp.json",
		"INPUT_PIPELINE=logs/app, traces", "INPUT_BASE=HEAD", "INPUT_FAIL_ON=drop>30%,cost-down>$1", "INPUT_COST_PER_GB=0.30", "INPUT_VOLUME_FACTOR=1000000",
		"INPUT_TEST_FILES=otelsight.yaml\n\n  otelsight.yaml\n")
	if o, err := runScript(t, repo, "run.sh", env...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	outputs := read(t, out)
	if !strings.Contains(outputs, "failed=true") || !strings.Contains(outputs, "report="+filepath.Join(tmp, "otelsight-report.md")) {
		t.Errorf("outputs:\n%s", outputs)
	}
	report := read(t, filepath.Join(tmp, "otelsight-report.md"))
	for _, want := range []string{
		"<!-- otelsight-diff -->\n### <img src=\"https://otelsight.io/assets/brand/otelsight-tile-64.png\"",
		"> otelsight diff\n",
		":chart_with_downwards_trend: **Monthly estimate down $0.80** ($0.98 → $0.17)",
		"| logs/app | 14 → 2 (-86%) | 3.3 kB → 572 B (-82%) | $0.98 → $0.17 (-$0.80) |",
		"> [!WARNING]\n> **1 fail-on rule triggered**\n> - logs/app: records out fell 85.7% (more than 30%)",
		"\n#### Tests\n",
		"\n#### PII\n\n:white_check_mark: No personal or secret data found in the fixtures.",
		"<details><summary>:x: <b>otelsight.yaml</b>: 7 passed, 2 failed, 0 errors</summary>",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if !strings.HasSuffix(report, "This comment is updated on every push.</sub>\n") || strings.Index(report, "<sub>otelsight ") < strings.LastIndex(report, "<b>otelsight.yaml</b>") {
		t.Errorf("footer is not last:\n%s", report)
	}
	if basis := strings.Index(report, "<sub>Monthly cost at"); basis < 0 || basis > strings.Index(report, "<details>") {
		t.Errorf("the cost basis is not under the table:\n%s", report)
	}
	if strings.Count(report, "<b>otelsight.yaml</b>") != 2 || strings.Count(report, "#### Tests") != 1 {
		t.Error("test files were not each run once")
	}

	// A diff that cannot run still yields a report.
	broken := filepath.Join(tmp, "broken.yaml")
	if err := os.WriteFile(broken, []byte("service: [not, a, map]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := append(append([]string(nil), env...), "INPUT_CONFIG="+broken, "INPUT_TEST_FILES=")
	if o, err := runScript(t, repo, "run.sh", bad...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "otelsight-report.md")); !strings.Contains(r, "otelsight diff failed (exit 2)") || !strings.HasPrefix(r, "<!-- otelsight-diff -->") {
		t.Errorf("error report:\n%s", r)
	}

	// Several configs, one per line or a glob: one report, a section each.
	multi := append(append([]string(nil), env...), "INPUT_CONFIG=collector.yaml\n  collector.no-health*.yaml\n", "INPUT_TEST_FILES=")
	if o, err := runScript(t, repo, "run.sh", multi...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "otelsight-report.md")); !strings.Contains(r, "\n#### `collector.yaml`\n") || !strings.Contains(r, "\n#### `collector.no-health-filter.yaml`\n") || strings.Count(r, "<!-- otelsight-diff -->") != 1 {
		t.Errorf("multi report:\n%s", r)
	}

	// Wrong inputs are refused before otelsight runs, every one at once.
	wrong := append(append([]string(nil), env...), "INPUT_BASE=", "INPUT_CONFIG=missing.yaml\n values-*.nothing \n", "INPUT_SETTINGS=nope.yaml",
		"INPUT_FIXTURES=fixtures/*.nothing", "INPUT_PII_CHECK=yes", "INPUT_SUMMARY=1", "INPUT_COST_PER_GB=$0.30",
		"INPUT_VOLUME_FACTOR=-2", "INPUT_REDACT_CONFIG=policy.yaml", "INPUT_TEST_FILES=otelsight.yaml\n  gone.yaml\n")
	o, err := runScript(t, repo, "run.sh", wrong...)
	if err == nil {
		t.Fatalf("run.sh accepted wrong inputs:\n%s", o)
	}
	for _, w := range []string{
		"::error::otelsight: no base ref: set the base input or run on pull_request",
		"::error::otelsight: config: missing.yaml does not exist",
		"::error::otelsight: config: no file matches values-*.nothing",
		"::error::otelsight: settings: nope.yaml does not exist",
		"::error::otelsight: fixtures: no file matches fixtures/*.nothing",
		"::error::otelsight: pii-check: want true or false, got yes",
		"::error::otelsight: summary: want true or false, got 1",
		"::error::otelsight: cost-per-gb: want a non-negative number, got $0.30",
		"::error::otelsight: volume-factor: want a non-negative number, got -2",
		"::error::otelsight: redact-config: policy.yaml does not exist",
		"::error::otelsight: test-files: gone.yaml does not exist",
	} {
		if !strings.Contains(o, w) {
			t.Errorf("run.sh output lacks %q:\n%s", w, o)
		}
	}
	if strings.Contains(o, "test-files: otelsight.yaml") || !strings.Contains(read(t, filepath.Join(tmp, "summary")), "### otelsight: the Action inputs need fixing") {
		t.Errorf("an existing test file was refused, or the summary lacks the problems:\n%s", o)
	}
	// A base commit the checkout lacks (actions/checkout fetches one commit by
	// default): say how to get it, not git's own error.
	shallow := append(append([]string(nil), env...), "INPUT_BASE=0123456789abcdef0123456789abcdef01234567")
	if o, err := runScript(t, repo, "run.sh", shallow...); err == nil || !strings.Contains(o, "::error::otelsight: base: 0123456789abcdef0123456789abcdef01234567 is not a commit in this checkout: check out with fetch-depth: 0") {
		t.Errorf("run.sh with a base not in the checkout: %v\n%s", err, o)
	}
	// No config input and no settings file: point at init. A summary without a key only warns.
	none := append(append([]string(nil), env...), "INPUT_CONFIG=", "INPUT_SUMMARY=true", "ANTHROPIC_API_KEY=")
	if o, err := runScript(t, repo, "run.sh", none...); err == nil || !strings.Contains(o, "no config: set the config input, or commit an otelsight.settings.yaml (otelsight init") ||
		!strings.Contains(o, "::warning::summary is true but anthropic-api-key is empty") {
		t.Errorf("no config: %v\n%s", err, o)
	}

	// A config that targets another Collector release gets a note.
	drift := append(append([]string(nil), env...), "INPUT_TEST_FILES=", "INPUT_COLLECTOR_VERSION=v0.150.0", "INPUT_VOLUME_FACTOR=", "INPUT_MONTHLY_INPUT=50TB")
	if o, err := runScript(t, repo, "run.sh", drift...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "otelsight-report.md")); !strings.Contains(r, "> [!NOTE]\n> the config targets Collector v0.150.0") || !strings.Contains(r, "50.0 TB of OTLP input a month") {
		t.Errorf("drift report:\n%s", r)
	}

	// Only a settings file: no config, fixtures or cost inputs.
	settings := filepath.Join(tmp, "settings.yaml")
	if err := os.WriteFile(settings, []byte("config: "+filepath.Join(repo, "collector.yaml")+"\nfixtures: "+filepath.Join(repo, "fixtures", "mixed.otlp.json")+
		"\ncost-per-gb: 0.30\nmonthly-input: 50TB\ndiff:\n  fail-on: [drop>30%]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	only := append(append([]string(nil), env...), "INPUT_TEST_FILES=", "INPUT_CONFIG=", "INPUT_FIXTURES=", "INPUT_FAIL_ON=", "INPUT_COST_PER_GB=", "INPUT_VOLUME_FACTOR=", "INPUT_SETTINGS="+settings)
	if o, err := runScript(t, repo, "run.sh", only...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "otelsight-report.md")); !strings.Contains(r, "50.0 TB of OTLP input a month") || !strings.Contains(r, "records out fell 85.7% (more than 30%)") ||
		!strings.Contains(r, "#### PII\n\n:white_check_mark:") || !strings.Contains(read(t, out), "failed=true") {
		t.Errorf("settings-only report:\n%s", r)
	}

	// PII in the fixtures: a caution in the report, and the step fails.
	raw := filepath.Join(root, "testdata", "capture", "file-exporter.jsonl")
	policy := filepath.Join(tmp, "policy.yaml")
	if err := os.WriteFile(policy, []byte("rules: [\"regex:orders\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty := append(append([]string(nil), env...), "INPUT_FIXTURES="+raw, "INPUT_TEST_FILES=", "INPUT_REDACT_CONFIG="+policy)
	if o, err := runScript(t, repo, "run.sh", dirty...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "otelsight-report.md")); !strings.Contains(r, "#### PII\n\n> [!CAUTION]") || !strings.Contains(r, "regex:orders") || !strings.Contains(read(t, out), "failed=true") {
		t.Errorf("PII report:\n%s", r)
	}
	off := append(append([]string(nil), dirty...), "INPUT_PII_CHECK=false")
	if o, err := runScript(t, repo, "run.sh", off...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "otelsight-report.md")); strings.Contains(r, "#### PII") {
		t.Errorf("PII check ran while off:\n%s", r)
	}

	// Comment: the Action's comment step, against a fake GitHub API.
	var mu sync.Mutex
	var calls []string
	stored := `[{"id":1,"node_id":"N1","body":"looks good"},{"id":42,"node_id":"N42","body":"<!-- otelsight-diff -->\nold"}]`
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		if r.Method == http.MethodGet {
			fmt.Fprint(w, stored)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer api.Close()
	event := filepath.Join(tmp, "event.json")
	if err := os.WriteFile(event, []byte(`{"pull_request":{"number":7}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cenv := []string{"GITHUB_TOKEN=t0ken", "GITHUB_REPOSITORY=o/r", "GITHUB_EVENT_PATH=" + event, "GITHUB_API_URL=" + api.URL}
	r := otelsightEnv(t, repo, cenv, "comment", "github", "--path", filepath.Join(tmp, "otelsight-report.md"))
	r.want(t, 0, "updated comment 42")
	r = otelsightEnv(t, repo, cenv, "comment", "github", "--path", filepath.Join(tmp, "otelsight-report.md"), "--behavior", "delete-and-new")
	r.want(t, 0, "deleted comment 42", "posted a comment")
	mu.Lock()
	got := strings.Join(calls, "\n")
	mu.Unlock()
	for _, w := range []string{"PATCH /repos/o/r/issues/comments/42 Bearer t0ken", "DELETE /repos/o/r/issues/comments/42", "POST /repos/o/r/issues/7/comments"} {
		if !strings.Contains(got, w) {
			t.Errorf("calls lack %q:\n%s", w, got)
		}
	}
	otelsightEnv(t, repo, []string{"GITHUB_TOKEN=", "GH_TOKEN="}, "comment", "github", "--path", filepath.Join(tmp, "otelsight-report.md")).want(t, 2, "set $GITHUB_TOKEN")
}

// fakeRelease serves `gh release download` from $GH_RELEASE_DIR and answers
// `gh attestation verify` with $GH_ATTEST_RC.
const fakeRelease = `#!/usr/bin/env bash
echo "$*" >>"$GH_LOG"
case "$1 $2" in
  "release download")
    dir=""; prev=""
    for a in "$@"; do [[ "$prev" == "--dir" ]] && dir="$a"; prev="$a"; done
    cp "$GH_RELEASE_DIR"/* "$dir"/ ;;
  "attestation verify") exit "${GH_ATTEST_RC:-0}" ;;
esac
`

func TestInstallScript(t *testing.T) {
	tmp := t.TempDir()
	rel := filepath.Join(tmp, "release")
	ghDir := filepath.Join(tmp, "gh")
	for _, d := range []string{rel, ghDir, filepath.Join(tmp, "pkg")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ghDir, "gh"), []byte(fakeRelease), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "pkg", "otelsight"), []byte("#!/bin/sh\necho otelsight v9.9.9\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	osName := strings.ToLower(runtimeOS())
	archive := "otelsight_9.9.9_" + osName + "_" + runtimeArch() + ".tar.gz"
	tarCmd := exec.Command("tar", "-czf", filepath.Join(rel, archive), "-C", filepath.Join(tmp, "pkg"), "otelsight")
	if out, err := tarCmd.CombinedOutput(); err != nil {
		t.Fatalf("tar: %v %s", err, out)
	}
	sum := func() string {
		out, err := exec.Command("sha256sum", filepath.Join(rel, archive)).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(out))[0]
	}
	writeSums := func(line string) {
		if err := os.WriteFile(filepath.Join(rel, "checksums.txt"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(tmp, "gh.log")
	install := func(extra ...string) (string, string, error) {
		out := filepath.Join(tmp, "out")
		_ = os.Remove(out)
		env := append([]string{
			"PATH=" + ghDir + ":" + os.Getenv("PATH"), "GH_LOG=" + log, "GH_RELEASE_DIR=" + rel,
			"RUNNER_TEMP=" + t.TempDir(), "GITHUB_OUTPUT=" + out,
		}, extra...)
		o, err := runScript(t, tmp, "install.sh", env...)
		b, _ := os.ReadFile(out)
		return o, string(b), err
	}

	writeSums(sum() + "  " + archive + "\nabc  other.tar.gz\n")
	o, outputs, err := install()
	if err != nil || !strings.Contains(o, "verified "+archive+" against checksums.txt") || !strings.Contains(o, "verified the build provenance") ||
		!strings.Contains(o, "otelsight v9.9.9") || !strings.Contains(outputs, "path=") {
		t.Fatalf("install: %v\n%s\n%s", err, o, outputs)
	}
	if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), "attestation verify") || !strings.Contains(string(calls), "--pattern checksums.txt") {
		t.Errorf("gh calls:\n%s", calls)
	}

	if o, _, err := install("INPUT_VERSION=v9.9.9"); err != nil {
		t.Fatalf("pinned version: %v %s", err, o)
	}
	if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), "release download v9.9.9") {
		t.Errorf("version not passed:\n%s", calls)
	}

	if o, _, err := install("GH_ATTEST_RC=1"); err == nil {
		t.Errorf("failed provenance accepted:\n%s", o)
	}
	if o, _, err := install("GH_ATTEST_RC=1", "INPUT_VERIFY_PROVENANCE=false"); err != nil || strings.Contains(o, "provenance") {
		t.Errorf("provenance off: %v\n%s", err, o)
	}

	writeSums(strings.Repeat("0", 64) + "  " + archive + "\n")
	if o, _, err := install(); err == nil || !strings.Contains(o, "does not match checksums.txt") {
		t.Errorf("tampered archive accepted: %v\n%s", err, o)
	}
	writeSums("abc  other.tar.gz\n")
	if o, _, err := install(); err == nil || !strings.Contains(o, "want none") {
		t.Errorf("archive missing from checksums accepted: %v\n%s", err, o)
	}
}

func runtimeOS() string {
	out, _ := exec.Command("uname", "-s").Output()
	return strings.TrimSpace(string(out))
}

func runtimeArch() string {
	out, _ := exec.Command("uname", "-m").Output()
	switch m := strings.TrimSpace(string(out)); m {
	case "x86_64", "amd64":
		return "amd64"
	default:
		return "arm64"
	}
}

// A pull request from a fork gets a read-only token: the comment step skips
// with a notice instead of failing the job, as the GitLab include does.
func TestActionForkComment(t *testing.T) {
	type step struct {
		Name string            `yaml:"name"`
		Env  map[string]string `yaml:"env"`
		Run  string            `yaml:"run"`
	}
	var action struct {
		Runs struct {
			Steps []step `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal([]byte(read(t, filepath.Join(root, "action.yml"))), &action); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(action.Runs.Steps, func(s step) bool { return s.Name == "Comment on the pull request" })
	if i < 0 {
		t.Fatal("no comment step")
	}
	comment := action.Runs.Steps[i]
	if fork := comment.Env["FORK"]; !strings.Contains(fork, "github.event.pull_request.head.repo.full_name != github.repository") {
		t.Errorf("FORK = %q, want the fork test", fork)
	}
	stub := filepath.Join(t.TempDir(), "otelsight")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho posted \"$@\"\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fork, want string
		code       int
	}{
		{"true", "::notice::otelsight: pull request from a fork", 0},
		{"false", "posted comment github --path r.md --pr 7 --behavior update", 3},
	} {
		cmd := exec.Command("bash", "-c", comment.Run)
		cmd.Env = append(os.Environ(), "FORK="+tc.fork, "OTELSIGHT="+stub, "REPORT=r.md", "PR=7", "BEHAVIOR=update")
		out, err := cmd.CombinedOutput()
		code := 0
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			code = exit.ExitCode()
		}
		if code != tc.code || !strings.Contains(string(out), tc.want) {
			t.Errorf("FORK=%s: exit %d, want %d; output %q, want %q", tc.fork, code, tc.code, out, tc.want)
		}
	}
}
