package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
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
	r := otelsight(args...)
	r.want(t, 0, "otelsight: report: no summary: ANTHROPIC_API_KEY is not set")
	if strings.Contains(r.stdout, summaryMarker) {
		t.Errorf("summary without a key:\n%s", r.stdout)
	}

	var body string
	fakeClaude(t, `{"stop_reason":"end_turn","content":[{"type":"text","text":"The broader filter drops every log of logs/app."}]}`, &body)
	r = otelsight(args...)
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
	r = otelsight(append(args, "--summary-model", "chosen")...)
	r.want(t, 0, `no summary: the model stopped with "refusal"`)
	if !strings.Contains(body, `"model":"chosen"`) || strings.Contains(r.stdout, summaryMarker) {
		t.Errorf("body %s\nstdout %s", body, r.stdout)
	}

	// The Models API failing, and a diff with no table.
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	otelsight(args...).want(t, 0, "no summary: Get \"http://127.0.0.1:1/v1/models?limit=1\"")
	otelsight("report", "--base", "HEAD", "--config", "missing.yaml", "--fixtures", "fixtures/*.otlp.json", "--pii-check=false", "--summary").
		want(t, 1, "otelsight diff failed", "no summary: the diff has no table to summarize")
}

func TestWithSummaryErrors(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "k")
	doc := "x\n| Pipeline | y"
	if got, err := withSummary(context.Background(), doc, []string{"diff", "--bogus"}, ""); got != doc || err == nil || !strings.HasPrefix(err.Error(), "diff --format json: error: unknown flag: --bogus") {
		t.Errorf("%q %v", got, err)
	}
	if got, err := withSummary(context.Background(), doc, []string{"version"}, ""); got != doc || err == nil || !strings.HasPrefix(err.Error(), "diff --format json: invalid character") {
		t.Errorf("%q %v", got, err)
	}
}
