package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/otelsight/otelsight/internal/diff"
	"github.com/otelsight/otelsight/internal/summary"
)

// summaryHTTP is the client --summary calls the Claude API with.
var summaryHTTP = &http.Client{Timeout: 2 * time.Minute}

// summaryMarker opens the summary block, so the comment without one is
// byte for byte the comment as before.
const summaryMarker = "<!-- otelsight-summary -->"

// withSummary puts a model written paragraph above the diff table of doc. It
// returns doc unchanged, with the reason, when there is no key, no table or the
// call fails: a summary never changes a result.
func withSummary(ctx context.Context, doc string, diffArgs []string, model string) (string, error) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		return doc, errors.New("ANTHROPIC_API_KEY is not set")
	}
	at := strings.Index(doc, "\n| Pipeline |")
	if at < 0 {
		return doc, errors.New("the diff has no table to summarize")
	}
	var out, errb bytes.Buffer
	if code := Execute(ctx, diffArgs, &out, &errb); code == ExitUsage {
		return doc, fmt.Errorf("diff --format json: %s", strings.TrimSpace(errb.String()))
	}
	report, err := summaryInput(out.Bytes())
	if err != nil {
		return doc, err
	}
	base := cmp.Or(os.Getenv("ANTHROPIC_BASE_URL"), summary.DefaultBaseURL)
	c := summary.Client{HTTP: summaryHTTP, BaseURL: base, Key: key}
	if model == "" {
		if model, err = c.Latest(ctx); err != nil {
			return doc, err
		}
	}
	text, err := c.Write(ctx, model, report)
	if err != nil {
		return doc, err
	}
	block := "\n" + summaryMarker + "\n> " + text + "\n>\n> <sub>Written by " + model +
		" from this report's numbers and names (no record values are sent). The checks do not depend on it.</sub>\n"
	return doc[:at] + block + doc[at:], nil
}

// summaryInput is what --summary sends: the diff report without the record
// examples, the only part that carries fixture values.
func summaryInput(diffJSON []byte) ([]byte, error) {
	var rep diff.Report
	if err := json.Unmarshal(diffJSON, &rep); err != nil {
		return nil, fmt.Errorf("diff --format json: %w", err)
	}
	for i := range rep.Pipelines {
		rep.Pipelines[i].Examples = nil
	}
	return json.Marshal(rep)
}
