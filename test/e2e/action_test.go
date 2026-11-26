package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH records calls and serves one existing comment list from $GH_COMMENTS.
const fakeGH = `#!/usr/bin/env bash
echo "$*" >>"$GH_LOG"
case "$*" in
  *"--method"*|graphql*) exit 0 ;;
  *comments*) jq -r "${@: -1}" "$GH_COMMENTS" ;;
esac
`

func runScript(t *testing.T, dir, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(filepath.Join(root, "action", script))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestActionScripts(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	tmp := t.TempDir()
	repo := copyDir(t, "examples/basic")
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

	env = append(env, "PIPETEST="+bin, "INPUT_CONFIG=collector.yaml", "INPUT_FIXTURES=fixtures/mixed.otlp.json",
		"INPUT_PIPELINE=logs/app, traces", "INPUT_BASE=HEAD", "INPUT_FAIL_ON=drop>30%,cost-down>$1", "INPUT_COST_PER_GB=0.30", "INPUT_VOLUME_FACTOR=1000000",
		"INPUT_TEST_FILES=pipetest.yaml\n\n  pipetest.yaml\n")
	if o, err := runScript(t, repo, "run.sh", env...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	outputs := read(t, out)
	if !strings.Contains(outputs, "failed=true") || !strings.Contains(outputs, "report="+filepath.Join(tmp, "pipetest-report.md")) {
		t.Errorf("outputs:\n%s", outputs)
	}
	report := read(t, filepath.Join(tmp, "pipetest-report.md"))
	for _, want := range []string{
		"<!-- pipetest-diff -->\n### pipetest diff",
		":chart_with_downwards_trend: **Monthly estimate down $0.80** ($0.98 → $0.17)",
		"| logs/app | 14 → 2 (-86%) | 3.3 kB → 572 B (-82%) | $0.98 → $0.17 (-$0.80) |",
		"> [!WARNING]\n> **1 fail-on rule triggered**\n> - logs/app: records out fell 85.7% (more than 30%)",
		"\n#### Tests\n",
		"\n#### PII\n\n:white_check_mark: No personal or secret data found in the fixtures.",
		"<details><summary>:x: <b>pipetest.yaml</b>: 7 passed, 2 failed, 0 errors</summary>",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if !strings.HasSuffix(report, "This comment is updated on every push.</sub>\n") || strings.Index(report, "<sub>pipetest ") < strings.LastIndex(report, "<b>pipetest.yaml</b>") {
		t.Errorf("footer is not last:\n%s", report)
	}
	if basis := strings.Index(report, "<sub>Monthly cost at"); basis < 0 || basis > strings.Index(report, "<details>") {
		t.Errorf("the cost basis is not under the table:\n%s", report)
	}
	if strings.Count(report, "<b>pipetest.yaml</b>") != 2 || strings.Count(report, "#### Tests") != 1 {
		t.Error("test files were not each run once")
	}

	// A diff that cannot run still yields a report.
	bad := append(append([]string(nil), env...), "INPUT_CONFIG=missing.yaml", "INPUT_TEST_FILES=")
	if o, err := runScript(t, repo, "run.sh", bad...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "pipetest-report.md")); !strings.Contains(r, "pipetest diff failed (exit 2)") || !strings.HasPrefix(r, "<!-- pipetest-diff -->") {
		t.Errorf("error report:\n%s", r)
	}
	if o, err := runScript(t, repo, "run.sh", append(bad, "INPUT_BASE=")...); err == nil || !strings.Contains(o, "no base ref") {
		t.Errorf("no base: %v %s", err, o)
	}

	// A config that targets another Collector release gets a note.
	drift := append(append([]string(nil), env...), "INPUT_TEST_FILES=", "INPUT_COLLECTOR_VERSION=v0.150.0", "INPUT_VOLUME_FACTOR=", "INPUT_MONTHLY_INPUT=50TB")
	if o, err := runScript(t, repo, "run.sh", drift...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "pipetest-report.md")); !strings.Contains(r, "> [!NOTE]\n> the config targets Collector v0.150.0") || !strings.Contains(r, "50.0 TB of OTLP input a month") {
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
	if r := read(t, filepath.Join(tmp, "pipetest-report.md")); !strings.Contains(r, "50.0 TB of OTLP input a month") || !strings.Contains(r, "records out fell 85.7% (more than 30%)") ||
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
	if r := read(t, filepath.Join(tmp, "pipetest-report.md")); !strings.Contains(r, "#### PII\n\n> [!CAUTION]") || !strings.Contains(r, "regex:orders") || !strings.Contains(read(t, out), "failed=true") {
		t.Errorf("PII report:\n%s", r)
	}
	off := append(append([]string(nil), dirty...), "INPUT_PII_CHECK=false")
	if o, err := runScript(t, repo, "run.sh", off...); err != nil {
		t.Fatalf("run.sh: %v\n%s", err, o)
	}
	if r := read(t, filepath.Join(tmp, "pipetest-report.md")); strings.Contains(r, "#### PII") {
		t.Errorf("PII check ran while off:\n%s", r)
	}

	// Comment: POST when no comment has the marker, PATCH the one that has it.
	ghDir := filepath.Join(tmp, "gh")
	if err := os.MkdirAll(ghDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ghDir, "gh"), []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(tmp, "gh.log")
	comments := filepath.Join(tmp, "comments.json")
	cenv := []string{"PATH=" + ghDir + ":" + os.Getenv("PATH"), "GH_LOG=" + log, "GH_COMMENTS=" + comments,
		"REPO=o/r", "PR=7", "REPORT=" + filepath.Join(tmp, "pipetest-report.md")}
	none := `[{"id":1,"node_id":"N1","body":"looks good"}]`
	two := `[{"id":1,"node_id":"N1","body":"looks good"},{"id":42,"node_id":"N42","body":"<!-- pipetest-diff -->\nold"},{"id":43,"node_id":"N43","body":"<!-- pipetest-diff -->\nolder"}]`
	for _, tc := range []struct {
		behavior, comments string
		want               []string
	}{
		{"", none, []string{"api --method POST repos/o/r/issues/7/comments"}},
		{"update", two, []string{"api --method PATCH repos/o/r/issues/comments/42"}},
		{"new", two, []string{"api --method POST repos/o/r/issues/7/comments"}},
		{"delete-and-new", two, []string{"api --method DELETE repos/o/r/issues/comments/42", "api --method DELETE repos/o/r/issues/comments/43", "api --method POST repos/o/r/issues/7/comments"}},
		{"hide-and-new", two, []string{"id=N42", "id=N43", "api --method POST repos/o/r/issues/7/comments"}},
	} {
		_ = os.Remove(log)
		if err := os.WriteFile(comments, []byte(tc.comments), 0o644); err != nil {
			t.Fatal(err)
		}
		if o, err := runScript(t, repo, "comment.sh", append(cenv, "BEHAVIOR="+tc.behavior)...); err != nil {
			t.Fatalf("comment.sh %s: %v\n%s", tc.behavior, err, o)
		}
		calls := read(t, log)
		for _, w := range tc.want {
			if !strings.Contains(calls, w) {
				t.Errorf("%s: calls lack %q:\n%s", tc.behavior, w, calls)
			}
		}
		if strings.Count(calls, "--method POST")+strings.Count(calls, "--method PATCH") != 1 {
			t.Errorf("%s: want exactly one post or patch:\n%s", tc.behavior, calls)
		}
	}
	if o, err := runScript(t, repo, "comment.sh", append(cenv, "BEHAVIOR=bogus")...); err == nil || !strings.Contains(o, "behavior bogus") {
		t.Errorf("bad behavior: %v %s", err, o)
	}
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
	if err := os.WriteFile(filepath.Join(tmp, "pkg", "pipetest"), []byte("#!/bin/sh\necho pipetest v9.9.9\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	osName := strings.ToLower(runtimeOS())
	archive := "pipetest_9.9.9_" + osName + "_" + runtimeArch() + ".tar.gz"
	tarCmd := exec.Command("tar", "-czf", filepath.Join(rel, archive), "-C", filepath.Join(tmp, "pkg"), "pipetest")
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
		env := append([]string{"PATH=" + ghDir + ":" + os.Getenv("PATH"), "GH_LOG=" + log, "GH_RELEASE_DIR=" + rel,
			"RUNNER_TEMP=" + t.TempDir(), "GITHUB_OUTPUT=" + out}, extra...)
		o, err := runScript(t, tmp, "install.sh", env...)
		b, _ := os.ReadFile(out)
		return o, string(b), err
	}

	writeSums(sum() + "  " + archive + "\nabc  other.tar.gz\n")
	o, outputs, err := install()
	if err != nil || !strings.Contains(o, "verified "+archive+" against checksums.txt") || !strings.Contains(o, "verified the build provenance") ||
		!strings.Contains(o, "pipetest v9.9.9") || !strings.Contains(outputs, "path=") {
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
