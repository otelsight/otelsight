// Package summary asks the Claude API for a short, plain words summary of a
// diff report, for the pull request comment. It is opt-in and never part of a
// check: callers post the report without it on any error. What it sends is
// the report's numbers and names only; the caller strips record examples.
package summary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// DefaultBaseURL is the Claude API; ANTHROPIC_BASE_URL overrides it.
const DefaultBaseURL = "https://api.anthropic.com"

const apiVersion = "2023-06-01"

// System is the instruction the model gets with the report.
const System = "You write one short paragraph, at most three sentences, at the top of a pull request comment. " +
	"It explains an OpenTelemetry Collector config change to the reviewer. You get the otelsight diff report as JSON: " +
	"per pipeline the records, bytes, series and monthly cost before (base) and after (head), the attributes added " +
	"and removed, and the --fail-on rules that triggered. Say what the change does to the data and what it costs or " +
	"saves a month, with the report's numbers, rounded. Name the pipelines. Do not guess causes the report does not " +
	"show, and do not judge the change. Plain text: no headings, lists, emoji, Markdown or dashes as punctuation."

// Client calls the Claude API.
type Client struct {
	HTTP    *http.Client
	BaseURL string
	Key     string
}

func (c Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", c.Key)
	req.Header.Set("anthropic-version", apiVersion)
	req.Header.Set("content-type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct{ Type, Message string } `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
			return fmt.Errorf("%s %s: %d %s: %s", method, path, resp.StatusCode, e.Error.Type, e.Error.Message)
		}
		return fmt.Errorf("%s %s: %d", method, path, resp.StatusCode)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}

// Latest returns the newest model the key can use: the Models API lists the
// most recent first.
func (c Client) Latest(ctx context.Context) (string, error) {
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/models?limit=1", nil, &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return "", errors.New("the Models API lists no model for this key")
	}
	return list.Data[0].ID, nil
}

// Write asks model for the summary of report (the diff's JSON).
func (c Client) Write(ctx context.Context, model string, report []byte) (string, error) {
	body := map[string]any{
		"model":      model,
		"max_tokens": 4000,
		"system":     System,
		"messages": []map[string]any{{
			"role":    "user",
			"content": "The otelsight diff report:\n\n" + string(report),
		}},
	}
	var resp struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/messages", body, &resp); err != nil {
		return "", err
	}
	if resp.StopReason != "end_turn" {
		return "", fmt.Errorf("the model stopped with %q", resp.StopReason)
	}
	var parts []string
	for _, b := range resp.Content {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	text := Clean(strings.Join(parts, " "))
	if text == "" {
		return "", errors.New("the model returned no text")
	}
	return text, nil
}

// Clean makes model text safe for one Markdown quote paragraph: one line, no
// em or en dashes, no HTML comment that could pose as a marker.
func Clean(s string) string {
	em, en := string(rune(0x2014)), string(rune(0x2013))
	s = strings.NewReplacer(" "+em+" ", ", ", em, ", ", " "+en+" ", ", ", en, "-", "<!--", "", "-->", "").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}
