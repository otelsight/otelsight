package cli

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeClaude serves the Models and Messages APIs and records the messages
// request body.
func fakeClaude(t *testing.T, messages string, body *string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"newest-model"}]}`)
		default:
			b, _ := io.ReadAll(r.Body)
			*body = string(b)
			_, _ = io.WriteString(w, messages)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
}

func TestReportSummary(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := gitExample(t)
	chdir(t, dir)
	write(t, filepath.Join(dir, "collector.yaml"), readFile(t, filepath.Join(dir, "collector.filter-broad.yaml")))
	args := []string{"report", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json", "--pii-check=false", "--summary"}

	t.Setenv("ANTHROPIC_API_KEY", "")
	r := otelsight(t, args...)
	r.want(t, 0, "otelsight: report: no summary: ANTHROPIC_API_KEY is not set")
	if strings.Contains(r.stdout, summaryMarker) {
		t.Errorf("summary without a key:\n%s", r.stdout)
	}

	var body string
	fakeClaude(t, `{"stop_reason":"end_turn","content":[{"type":"text","text":"The broader filter drops every log of logs/app."}]}`, &body)
	r = otelsight(t, args...)
	want := "\n" + summaryMarker + "\n> The broader filter drops every log of logs/app.\n>\n> <sub>Written by newest-model from this report's numbers and names " +
		"(no record values are sent). The checks do not depend on it.</sub>\n\n| Pipeline |"
	r.want(t, 0, want)
	if !strings.Contains(body, `"model":"newest-model"`) || !strings.Contains(body, `records_in`) || strings.Contains(body, `"examples"`) {
		t.Errorf("request body:\n%s", body)
	}
	if strings.Contains(r.stderr, "no summary") {
		t.Errorf("stderr: %s", r.stderr)
	}

	// An explicit model skips the Models API; a refusal leaves the report as it was.
	fakeClaude(t, `{"stop_reason":"refusal","content":[]}`, &body)
	r = otelsight(t, append(args, "--summary-model", "chosen")...)
	r.want(t, 0, `no summary: the model stopped with "refusal"`)
	if !strings.Contains(body, `"model":"chosen"`) || strings.Contains(r.stdout, summaryMarker) {
		t.Errorf("body %s\nstdout %s", body, r.stdout)
	}

	// The Models API failing, and a diff with no table.
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	otelsight(t, args...).want(t, 0, "no summary: Get \"http://127.0.0.1:1/v1/models?limit=1\"")
	otelsight(t, "report", "--base", "HEAD", "--config", "missing.yaml", "--fixtures", "fixtures/*.otlp.json", "--pii-check=false", "--summary").
		want(t, 1, "otelsight diff failed", "no summary: the diff has no table to summarize")
}

func TestWithSummaryErrors(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "k")
	doc := "x\n| Pipeline | y"
	dir := t.TempDir()
	if got, err := withSummary(t.Context(), doc, filepath.Join(dir, "missing.json"), ""); got != doc || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%q %v", got, err)
	}
	bad := write(t, filepath.Join(dir, "bad.json"), "not json")
	if got, err := withSummary(t.Context(), doc, bad, ""); got != doc || err == nil || !strings.HasPrefix(err.Error(), "diff JSON: invalid character") {
		t.Errorf("%q %v", got, err)
	}
}

// TestReportSummaryOneDiff: --summary reads the JSON of the diff the report
// already ran; a temp dir it cannot make leaves the report without a summary.
func TestReportSummaryOneDiff(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := gitExample(t)
	chdir(t, dir)
	var body string
	fakeClaude(t, `{"stop_reason":"end_turn","content":[{"type":"text","text":"ok"}]}`, &body)
	defer func() { mkdirTemp = os.MkdirTemp }() //nolint:usetesting // resets the seam to the real function
	mkdirTemp = func(string, string) (string, error) { return "", errors.New("no temp dir") }
	r := otelsight(t, "report", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json", "--pii-check=false", "--summary")
	r.want(t, 0, "no summary: no temp dir")
	if body != "" {
		t.Errorf("called the API without a report: %s", body)
	}
	// The hidden flag writes the JSON next to the chosen format; a bad path is a usage error.
	otelsight(t, "diff", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json", "--json-out", filepath.Join(dir, "no", "x.json")).
		want(t, 2, "no/x.json")
	out := filepath.Join(dir, "d.json")
	otelsight(t, "diff", "--base", "HEAD", "--config", "collector.yaml", "--fixtures", "fixtures/*.otlp.json", "--format", "markdown", "--json-out", out).
		want(t, 0, "<!-- otelsight-diff -->")
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), `"pipelines"`) {
		t.Errorf("json-out: %s", b)
	}
}
