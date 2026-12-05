package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestComment(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	for _, k := range []string{
		"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_REPOSITORY", "GITHUB_EVENT_PATH", "GITHUB_API_URL", "GITHUB_GRAPHQL_URL",
		"GITLAB_TOKEN", "CI_PROJECT_ID", "CI_MERGE_REQUEST_IID", "CI_API_V4_URL",
	} {
		t.Setenv(k, "")
	}
	tmp := t.TempDir()
	chdir(t, tmp)
	report := write(t, filepath.Join(tmp, "r.md"), "<!-- otelsight-diff -->\n### otelsight diff\n")

	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Method+" "+r.URL.EscapedPath())
		switch {
		case strings.Contains(r.URL.Path, "/fail/"):
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
		case r.Method == http.MethodGet:
			fmt.Fprint(w, `[{"id":5,"node_id":"N5","body":"<!-- otelsight-diff -->\nold"}]`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		return calls[len(calls)-1]
	}

	otelsight(t, "comment", "github").want(t, 2, "--path is required")
	otelsight(t, "comment", "github", "--path", "nope.md").want(t, 2, "no such file")
	otelsight(t, "comment", "bitbucket", "--path", report).want(t, 2, `provider "bitbucket": want github or gitlab`)
	otelsight(t, "comment").want(t, 2, "accepts 1 arg")

	// GitHub.
	otelsight(t, "comment", "github", "--path", report).want(t, 2, "set $GITHUB_TOKEN")
	t.Setenv("GH_TOKEN", "tok")
	otelsight(t, "comment", "github", "--path", report).want(t, 2, "pass --repo")
	t.Setenv("GITHUB_REPOSITORY", "o/r")
	otelsight(t, "comment", "github", "--path", report).want(t, 2, "pass --pr")
	t.Setenv("GITHUB_EVENT_PATH", filepath.Join(tmp, "missing.json"))
	otelsight(t, "comment", "github", "--path", report).want(t, 2, "event file")
	t.Setenv("GITHUB_EVENT_PATH", write(t, filepath.Join(tmp, "bad.json"), "{"))
	otelsight(t, "comment", "github", "--path", report).want(t, 2, "event file")
	t.Setenv("GITHUB_EVENT_PATH", write(t, filepath.Join(tmp, "push.json"), `{"ref":"refs/heads/main"}`))
	otelsight(t, "comment", "github", "--path", report).want(t, 2, "pass --pr")
	t.Setenv("GITHUB_EVENT_PATH", write(t, filepath.Join(tmp, "pr.json"), `{"pull_request":{"number":9}}`))
	t.Setenv("GITHUB_API_URL", srv.URL)
	otelsight(t, "comment", "github", "--path", report).want(t, 0, "updated comment 5")
	if got := last(); got != "PATCH /repos/o/r/issues/comments/5" {
		t.Errorf("last call %s", got)
	}
	otelsight(t, "comment", "github", "--path", report, "--repo", "x/fail", "--pr", "3", "--behavior", "new").
		want(t, 2, "github: post comment: POST /repos/x/fail/issues/3/comments: 403 Forbidden: Resource not accessible by integration")

	// GitLab.
	otelsight(t, "comment", "gitlab", "--path", report).want(t, 2, "set $GITLAB_TOKEN")
	t.Setenv("GITLAB_TOKEN", "glpat")
	otelsight(t, "comment", "gitlab", "--path", report).want(t, 2, "pass --project")
	t.Setenv("CI_PROJECT_ID", "group/proj")
	otelsight(t, "comment", "gitlab", "--path", report).want(t, 2, "pass --merge-request")
	t.Setenv("CI_MERGE_REQUEST_IID", "4")
	t.Setenv("CI_API_V4_URL", srv.URL+"/api/v4")
	otelsight(t, "comment", "gitlab", "--path", report, "--behavior", "delete-and-new").want(t, 0, "deleted comment 5", "posted a comment")
	if got := last(); got != "POST /api/v4/projects/group%2Fproj/merge_requests/4/notes" {
		t.Errorf("last call %s", got)
	}
	otelsight(t, "comment", "gitlab", "--path", report, "--behavior", "hide-and-new").want(t, 2, "cannot hide comments")
}
