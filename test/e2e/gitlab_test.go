package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v4"
)

// gitlabTemplate is ci/gitlab/otelsight.yml: the spec and the job.
type gitlabTemplate struct {
	Inputs map[string]struct {
		Default any `yaml:"default"`
	}
	Variables map[string]string
	Script    string
}

func loadGitLabTemplate(t *testing.T) gitlabTemplate {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader([]byte(read(t, filepath.Join(root, "ci", "gitlab", "otelsight.yml")))))
	var spec struct {
		Spec struct {
			Inputs map[string]struct {
				Default any `yaml:"default"`
			} `yaml:"inputs"`
		} `yaml:"spec"`
	}
	var jobs map[string]struct {
		Variables map[string]string `yaml:"variables"`
		Script    []string          `yaml:"script"`
	}
	if err := dec.Decode(&spec); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&jobs); err != nil {
		t.Fatal(err)
	}
	job := jobs["otelsight"]
	return gitlabTemplate{Inputs: spec.Spec.Inputs, Variables: job.Variables, Script: strings.Join(job.Script, "\n")}
}

// TestGitLabTemplate runs the template's job script with otelsight on PATH
// against a fake GitLab API: the report is written, the merge request note
// is posted, and the job fails on the triggered rule.
func TestGitLabTemplate(t *testing.T) {
	tpl := loadGitLabTemplate(t)
	inputRef := regexp.MustCompile(`\$\[\[ inputs\.([a-z-]+) \]\]`)
	used := map[string]bool{}
	for _, v := range tpl.Variables {
		for _, m := range inputRef.FindAllStringSubmatch(v, -1) {
			used[m[1]] = true
		}
	}
	raw := read(t, filepath.Join(root, "ci", "gitlab", "otelsight.yml"))
	for _, m := range inputRef.FindAllStringSubmatch(raw, -1) {
		used[m[1]] = true
		if _, ok := tpl.Inputs[m[1]]; !ok {
			t.Errorf("input %s is used but not declared", m[1])
		}
	}
	for name := range tpl.Inputs {
		if !used[name] {
			t.Errorf("input %s is declared but not used", name)
		}
	}

	repo := copyBasic(t)
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(repo, "collector.yaml"), []byte(read(t, filepath.Join(repo, "collector.filter-broad.yaml"))), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var notes []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("PRIVATE-TOKEN") != "glpat-test" || r.URL.EscapedPath() != "/api/v4/projects/42/merge_requests/3/notes" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPost {
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			notes = append(notes, in["body"])
		}
		fmt.Fprint(w, `[]`)
	}))
	defer api.Close()

	pathDir := t.TempDir()
	if err := os.Symlink(bin, filepath.Join(pathDir, "otelsight")); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"config": "collector.yaml\n  collector.no-health*.yaml\n", "fixtures": "fixtures/*.otlp.json", "fail-on": "drop>30%",
		"test-files": "  otelsight.yaml\n\n", "settings": "", "behavior": "update", "comment": "true", "version": "0.1.0", "stage": "test",
	}
	env := append(os.Environ(), "PATH="+pathDir+":"+os.Getenv("PATH"), "CI_PROJECT_DIR="+repo, "CI_PROJECT_ID=42",
		"CI_MERGE_REQUEST_IID=3", "CI_API_V4_URL="+api.URL+"/api/v4", "CI_MERGE_REQUEST_DIFF_BASE_SHA="+base, "GITLAB_TOKEN=glpat-test", "OTELSIGHT_SETTINGS=")
	if d := os.Getenv("OTELSIGHT_E2E_COVERDIR"); d != "" {
		env = append(env, "GOCOVERDIR="+d)
	}
	for k, v := range tpl.Variables {
		env = append(env, k+"="+inputRef.ReplaceAllStringFunc(v, func(m string) string { return values[inputRef.FindStringSubmatch(m)[1]] }))
	}
	cmd := exec.Command("sh", "-c", tpl.Script)
	cmd.Dir = repo
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != 1 {
		t.Fatalf("job: %v, want exit 1\n%s", err, out)
	}
	if !strings.Contains(string(out), "posted a comment") {
		t.Errorf("job output:\n%s", out)
	}
	report := read(t, filepath.Join(repo, "otelsight-report.md"))

	// Without GITLAB_TOKEN the job fails in the project itself (a setup
	// error), and skips the note for a fork's merge request, where the parent's
	// variables are missing: the exit code is then the report's.
	for _, tc := range []struct {
		source, want string
		code         int
	}{
		{"42", "set $GITLAB_TOKEN", 2},
		{"77", "merge request from a fork, no GITLAB_TOKEN", 1},
	} {
		cmd = exec.Command("sh", "-c", tpl.Script)
		cmd.Dir = repo
		cmd.Env = append(slices.Clip(env), "GITLAB_TOKEN=", "CI_MERGE_REQUEST_PROJECT_ID=42", "CI_MERGE_REQUEST_SOURCE_PROJECT_ID="+tc.source)
		out, err = cmd.CombinedOutput()
		if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != tc.code || !strings.Contains(string(out), tc.want) {
			t.Errorf("job without a token, source project %s: %v, want exit %d and %q\n%s", tc.source, err, tc.code, tc.want, out)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 1 || notes[0] != report {
		t.Fatalf("notes = %d, want the report", len(notes))
	}
	for _, w := range []string{"<!-- otelsight-diff -->", "records out fell", ":x: <b>otelsight.yaml</b>", "#### PII", "\n#### `collector.yaml`\n", "\n#### `collector.no-health-filter.yaml`\n"} {
		if !strings.Contains(report, w) {
			t.Errorf("report lacks %q", w)
		}
	}

	// A merged-results pipeline checks out the merge of the MR into the
	// target's tip: the change the target branch made since the merge-base
	// is not the MR's. Here the target made it and the MR changes nothing.
	gitIn(t, repo, "commit", "-q", "-am", "target")
	target := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))
	cmd = exec.Command("sh", "-c", tpl.Script)
	cmd.Dir = repo
	cmd.Env = append(slices.Clip(env), "OTELSIGHT_COMMENT=false", "CI_MERGE_REQUEST_TARGET_BRANCH_SHA="+target)
	// The changed config still fails the test file (exit 1); only the diff
	// is checked here.
	if out, err = cmd.CombinedOutput(); err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != 1 {
			t.Fatalf("merged-results job: %v, want exit 0 or 1\n%s", err, out)
		}
	}
	if r := read(t, filepath.Join(repo, "otelsight-report.md")); strings.Contains(r, "records out fell") {
		t.Errorf("merged-results job diffed against the merge-base:\n%s", r)
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// TestReleaseVersion: the GitLab include downloads its own release, and every
// line release-please bumps (marked x-release-please-version, or between
// x-release-please-start-version and x-release-please-end) names the current
// release, so the include and the snippets that pin it never go stale.
func TestReleaseVersion(t *testing.T) {
	var manifest map[string]string
	if err := json.Unmarshal([]byte(read(t, filepath.Join(root, ".release-please-manifest.json"))), &manifest); err != nil {
		t.Fatal(err)
	}
	want := manifest["."]
	if got := loadGitLabTemplate(t).Inputs["version"].Default; got != want {
		t.Errorf("GitLab include version default %v, want %s", got, want)
	}
	// The Action pinned by tag or SHA downloads its own release, not the latest.
	var action struct {
		Inputs map[string]struct {
			Default string `yaml:"default"`
		} `yaml:"inputs"`
	}
	if err := yaml.Unmarshal([]byte(read(t, filepath.Join(root, "action.yml"))), &action); err != nil {
		t.Fatal(err)
	}
	if got := action.Inputs["version"].Default; got != "v"+want {
		t.Errorf("action version default %s, want v%s", got, want)
	}
	var config struct {
		Packages map[string]struct {
			ExtraFiles []struct {
				Type string `json:"type"`
				Path string `json:"path"`
			} `json:"extra-files"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(root, "release-please-config.json"))), &config); err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	for _, f := range config.Packages["."].ExtraFiles {
		files[f.Path] = true
		marked, in := 0, false
		for i, line := range strings.Split(read(t, filepath.Join(root, f.Path)), "\n") {
			switch {
			case strings.Contains(line, "x-release-please-start-version"):
				in = true
				continue
			case strings.Contains(line, "x-release-please-end"):
				in = false
				continue
			case !in && !strings.Contains(line, "x-release-please-version"):
				continue
			}
			if !regexp.MustCompile(`\d+\.\d+\.\d+`).MatchString(line) {
				continue // a line in a block without a version
			}
			marked++
			if !strings.Contains(line, want) {
				t.Errorf("%s:%d: %q, want %s", f.Path, i+1, line, want)
			}
		}
		if marked == 0 {
			t.Errorf("%s: no line release-please bumps", f.Path)
		}
	}
	for _, f := range []string{"ci/gitlab/otelsight.yml", "action.yml"} {
		if !files[f] {
			t.Errorf("release-please extra-files misses %s", f)
		}
	}
}
