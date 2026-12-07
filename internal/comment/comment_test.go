package comment

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// fake is an in-memory GitHub issue comments API, GitHub GraphQL and GitLab
// MR notes API. It records every call as "METHOD path".
type fake struct {
	mu       sync.Mutex
	comments []map[string]any
	calls    []string
	fail     string // "METHOD prefix" that answers 500
	gqlError string
	token    string
	next     int
}

func (f *fake) handler(_ *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		call := r.Method + " " + r.URL.Path
		f.calls = append(f.calls, call)
		if got := r.Header.Get("Authorization") + r.Header.Get("PRIVATE-TOKEN"); !strings.Contains(got, f.token) {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"message":"Bad credentials"}`)
			return
		}
		if f.fail != "" && strings.HasPrefix(call, f.fail) {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"boom"}`)
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch {
		case strings.HasSuffix(r.URL.Path, "/graphql"):
			if f.gqlError != "" {
				fmt.Fprintf(w, `{"errors":[{"message":%q}]}`, f.gqlError)
				return
			}
			fmt.Fprint(w, `{"data":{}}`)
		case r.Method == http.MethodGet:
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			lo, hi := (page-1)*per, page*per
			lo, hi = min(lo, len(f.comments)), min(hi, len(f.comments))
			_ = json.NewEncoder(w).Encode(f.comments[lo:hi])
		case r.Method == http.MethodPost:
			f.next++
			f.comments = append(f.comments, map[string]any{"id": 1000 + f.next, "node_id": fmt.Sprintf("N%d", 1000+f.next), "body": in["body"]})
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	})
}

func (f *fake) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, "\n")
}

const report = "<!-- otelsight-diff -->\n### otelsight diff\nnew\n"

func seed(n int, marked ...int) []map[string]any {
	var out []map[string]any
	for i := 1; i <= n; i++ {
		body := "looks good"
		for _, m := range marked {
			if m == i {
				body = "<!-- otelsight-diff -->\nold " + strconv.Itoa(i)
			}
		}
		out = append(out, map[string]any{"id": i, "node_id": "N" + strconv.Itoa(i), "body": body})
	}
	return out
}

func TestGitHub(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		behavior string
		seed     []map[string]any
		want     []string
		logs     string
	}{
		{Update, seed(1), []string{"POST /repos/o/r/issues/7/comments"}, "posted a comment"},
		{Update, seed(3, 2, 3), []string{"PATCH /repos/o/r/issues/comments/2"}, "updated comment 2"},
		{New, seed(3, 2), []string{"POST /repos/o/r/issues/7/comments"}, "posted a comment"},
		{DeleteAndNew, seed(3, 2, 3), []string{"DELETE /repos/o/r/issues/comments/2", "DELETE /repos/o/r/issues/comments/3", "POST /repos/o/r/issues/7/comments"}, "deleted comment 3"},
		{HideAndNew, seed(3, 2, 3), []string{"POST /graphql", "POST /repos/o/r/issues/7/comments"}, "hid comment 2"},
		{Update, seed(150, 120), []string{"GET /repos/o/r/issues/7/comments", "PATCH /repos/o/r/issues/comments/120"}, "updated comment 120"}, // page 2
	} {
		t.Run(tc.behavior, func(t *testing.T) {
			f := &fake{comments: tc.seed, token: "s3cret"}
			srv := httptest.NewServer(f.handler(t))
			defer srv.Close()
			var log bytes.Buffer
			if err := Post(ctx, NewGitHub(srv.Client(), srv.URL+"/", "", "o/r", 7, "s3cret"), report, tc.behavior, &log); err != nil {
				t.Fatal(err)
			}
			calls := f.log()
			for _, w := range tc.want {
				if !strings.Contains(calls, w) {
					t.Errorf("calls lack %q:\n%s", w, calls)
				}
			}
			if !strings.Contains(log.String(), tc.logs) {
				t.Errorf("log = %q", log.String())
			}
			if tc.behavior == New && strings.Contains(calls, "GET") {
				t.Error("new lists comments")
			}
		})
	}
}

func TestGitHubGraphQLURL(t *testing.T) {
	if g := NewGitHub(nil, "https://ghe.example.com/api/v3", "", "o/r", 1, ""); g.GraphQL != "https://ghe.example.com/api/graphql" {
		t.Errorf("GHES graphql = %s", g.GraphQL)
	}
	if g := NewGitHub(nil, "https://api.github.com", "https://q.example.com", "o/r", 1, ""); g.GraphQL != "https://q.example.com" {
		t.Errorf("explicit graphql = %s", g.GraphQL)
	}
}

func TestGitLab(t *testing.T) {
	ctx := t.Context()
	notes := func(marked ...int) []map[string]any {
		s := seed(3, marked...)
		s = append(s, map[string]any{"id": 9, "body": "<!-- otelsight-diff -->\nsystem", "system": true})
		return s
	}
	path := "/api/v4/projects/group%2Fproj/merge_requests/5/notes"
	for _, tc := range []struct {
		behavior string
		seed     []map[string]any
		want     []string
	}{
		{Update, notes(), []string{"POST " + path}},
		{Update, notes(2), []string{"PUT " + path + "/2"}},
		{New, notes(2), []string{"POST " + path}},
		{DeleteAndNew, notes(1, 3), []string{"DELETE " + path + "/1", "DELETE " + path + "/3", "POST " + path}},
	} {
		t.Run(tc.behavior, func(t *testing.T) {
			f := &fake{comments: tc.seed, token: "glpat"}
			srv := httptest.NewServer(f.handler(t))
			defer srv.Close()
			// The fake routes on the escaped path, as GitLab does.
			srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.URL.Path = r.URL.EscapedPath()
				f.handler(t).ServeHTTP(w, r)
			})
			if err := Post(ctx, NewGitLab(srv.Client(), srv.URL+"/api/v4", "group/proj", 5, "glpat"), report, tc.behavior, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			calls := f.log()
			for _, w := range tc.want {
				if !strings.Contains(calls, w) {
					t.Errorf("calls lack %q:\n%s", w, calls)
				}
			}
			if strings.Contains(calls, path+"/9") {
				t.Error("a system note was touched")
			}
		})
	}
	g := NewGitLab(http.DefaultClient, "https://gitlab.example.com/api/v4", "1", 1, "")
	if err := Post(ctx, g, report, HideAndNew, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "cannot hide") {
		t.Errorf("hide-and-new on gitlab: %v", err)
	}
	if err := g.Hide(ctx, Comment{}); err == nil {
		t.Error("gitlab hid a note")
	}
}

func TestErrors(t *testing.T) {
	ctx := t.Context()
	f := &fake{comments: seed(2, 2), token: "tok"}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	gh := func(token string) *GitHub { return NewGitHub(srv.Client(), srv.URL, "", "o/r", 7, token) }
	for _, tc := range []struct {
		name, fail, gql, behavior, token, body, want string
	}{
		{"marker", "", "", Update, "tok", "### no marker", "does not start with"},
		{"behavior", "", "", "bogus", "tok", report, `behavior "bogus"`},
		{"auth", "", "", Update, "wrong", report, "list comments: GET /repos/o/r/issues/7/comments: 401 Unauthorized: Bad credentials"},
		{"update", "PATCH", "", Update, "tok", report, "update comment 2: PATCH /repos/o/r/issues/comments/2: 500 Internal Server Error: boom"},
		{"delete", "DELETE", "", DeleteAndNew, "tok", report, "delete comment 2"},
		{"hide", "POST /graphql", "", HideAndNew, "tok", report, "hide comment 2"},
		{"hide graphql", "", "not allowed", HideAndNew, "tok", report, "graphql: not allowed"},
		{"create", "POST /repos", "", New, "tok", report, "post comment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.fail, f.gqlError = tc.fail, tc.gql
			err := Post(ctx, gh(tc.token), tc.body, tc.behavior, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), tc.token) && tc.token != "" {
				t.Errorf("the token leaked: %v", err)
			}
		})
	}
	f.fail = ""

	// Not JSON where JSON is expected.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") }))
	defer bad.Close()
	if _, err := NewGitHub(bad.Client(), bad.URL, "", "o/r", 1, "").List(ctx); err == nil || !strings.Contains(err.Error(), "invalid character") {
		t.Errorf("html answer: %v", err)
	}
	// A GitLab list error.
	if _, err := NewGitLab(bad.Client(), bad.URL, "p", 1, "").List(ctx); err == nil {
		t.Error("gitlab html answer")
	}
	// Unreachable host, and a URL that cannot be a request.
	bad.Close()
	if err := NewGitHub(bad.Client(), bad.URL, "", "o/r", 1, "").Create(ctx, "x"); err == nil || !strings.Contains(err.Error(), "POST /repos/o/r/issues/1/comments") {
		t.Errorf("closed server: %v", err)
	}
	if err := NewGitHub(http.DefaultClient, "http://bad\x7f", "", "o/r", 1, "").Create(ctx, "x"); err == nil {
		t.Error("bad url accepted")
	}
}

func TestAPIMessage(t *testing.T) {
	long := strings.Repeat("x", 300)
	for in, want := range map[string]string{
		`{"message":"Not Found"}`:        ": Not Found",
		`{"error":"insufficient_scope"}`: ": insufficient_scope",
		`{"message":["a","b"]}`:          ": [a b]",
		`{"message":"` + long + `"}`:     ": " + long[:200],
		`{}`:                             "",
		`<html>`:                         "",
	} {
		if got := apiMessage([]byte(in)); got != want {
			t.Errorf("apiMessage(%.30s) = %q, want %q", in, got, want)
		}
	}
}

func TestMarker(t *testing.T) {
	if m, err := Marker("<!-- otelsight-upgrade -->\n### x"); err != nil || m != "<!-- otelsight-upgrade -->" {
		t.Errorf("Marker = %q, %v", m, err)
	}
}

// A report longer than the limit is cut on a line, with its fence and
// <details> closed and a note; one that fits is left alone.
func TestFit(t *testing.T) {
	if got, cut := fit(report, 200); cut || got != report {
		t.Errorf("fit(short) = %q, %v", got, cut)
	}
	long := "<!-- otelsight-diff -->\n### otelsight diff\n\n<details><summary>tests</summary>\n\n```text\n" +
		strings.Repeat("résumé line\n", 100) + "```\n\n</details>\n"
	got, cut := fit(long, 400)
	switch {
	case !cut:
		t.Fatal("not cut")
	case utf8.RuneCountInString(got) > 400:
		t.Errorf("%d characters, want at most 400", utf8.RuneCountInString(got))
	case !utf8.ValidString(got):
		t.Error("cut inside a character")
	case !strings.HasPrefix(got, "<!-- otelsight-diff -->\n"):
		t.Error("marker lost")
	case strings.Count(got, "```")%2 != 0:
		t.Errorf("code fence left open:\n%s", got)
	case strings.Count(got, "<details>") != strings.Count(got, "</details>"):
		t.Errorf("<details> left open:\n%s", got)
	case !strings.HasSuffix(got, "is cut here. The full report is the file otelsight comment posted.\n"):
		t.Errorf("no note:\n%s", got)
	}
}

// GitHub refuses a comment over 65,536 characters: the report is cut to fit.
func TestGitHubLimit(t *testing.T) {
	f := &fake{token: "s3cret"}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	var log bytes.Buffer
	body := report + strings.Repeat("x\n", 35000)
	if err := Post(t.Context(), NewGitHub(srv.Client(), srv.URL+"/", "", "o/r", 7, "s3cret"), body, Update, &log); err != nil {
		t.Fatal(err)
	}
	posted, _ := f.comments[0]["body"].(string)
	if n := utf8.RuneCountInString(posted); n > 65536 || !strings.Contains(posted, "is cut here") {
		t.Errorf("posted %d characters", n)
	}
	if !strings.Contains(log.String(), "cut the report to 65536 characters") {
		t.Errorf("log = %q", log.String())
	}
}
