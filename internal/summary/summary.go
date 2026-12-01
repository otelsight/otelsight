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
	"strconv"
	"strings"
	"time"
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

// maxRetries is how many times a request is retried: a rate limit, a
// timeout, an overloaded or failing server and a dropped connection are, like
// the official SDKs do it, with backoff (1s, then 2s) or the server's retry-after.
const maxRetries = 2

// maxRetryAfter caps how long a retry-after header can make us wait.
const maxRetryAfter = time.Minute

// sleep is the backoff wait (a seam: tests do not wait).
var sleep = realSleep

// realSleep waits d, or less when ctx ends.
func realSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c Client) do(ctx context.Context, method, path string, body any, out any) error {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = b
	}
	for attempt := 0; ; attempt++ {
		retry, after, err := c.once(ctx, method, path, payload, out)
		if err == nil || !retry || attempt == maxRetries {
			return err
		}
		if after <= 0 {
			after = time.Second << attempt
		}
		if err := sleep(ctx, after); err != nil {
			return err
		}
	}
}

// once sends one request. It reports whether a failure is worth retrying,
// and how long the server asked us to wait first.
func (c Client) once(ctx context.Context, method, path string, payload []byte, out any) (bool, time.Duration, error) {
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, rd)
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("x-api-key", c.Key)
	req.Header.Set("anthropic-version", apiVersion)
	req.Header.Set("content-type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return ctx.Err() == nil, 0, err // a dropped connection, not a cancelled run
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%s %s: %d", method, path, resp.StatusCode)
		var e struct {
			Error struct{ Type, Message string } `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
			err = fmt.Errorf("%s %s: %d %s: %s", method, path, resp.StatusCode, e.Error.Type, e.Error.Message)
		}
		return retryable(resp), retryAfter(resp.Header.Get("retry-after")), err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return false, 0, fmt.Errorf("%s %s: %w", method, path, err)
	}
	return false, 0, nil
}

// retryable: the API's x-should-retry header when it sends one, else a
// timeout, a conflict, a rate limit or a server error.
func retryable(resp *http.Response) bool {
	switch resp.Header.Get("x-should-retry") {
	case "true":
		return true
	case "false":
		return false
	}
	switch resp.StatusCode {
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests:
		return true
	}
	return resp.StatusCode >= http.StatusInternalServerError
}

// retryAfter reads a retry-after header in seconds, capped; 0 when absent or
// not a number of seconds.
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return 0
	}
	return min(time.Duration(n)*time.Second, maxRetryAfter)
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
