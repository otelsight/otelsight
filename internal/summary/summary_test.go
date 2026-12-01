package summary

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fake answers the Models and Messages APIs with the given bodies.
func fake(t *testing.T, models, messages string, status int, seen *map[string]any) Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") != apiVersion {
			t.Errorf("headers %v", r.Header)
		}
		w.WriteHeader(status)
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, models)
		case "/v1/messages":
			if seen != nil {
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, seen)
			}
			_, _ = io.WriteString(w, messages)
		}
	}))
	t.Cleanup(srv.Close)
	return Client{HTTP: srv.Client(), BaseURL: srv.URL + "/", Key: "k"}
}

func TestLatest(t *testing.T) {
	ctx := context.Background()
	m, err := fake(t, `{"data":[{"id":"newest"},{"id":"older"}]}`, "", 200, nil).Latest(ctx)
	if err != nil || m != "newest" {
		t.Errorf("%q %v", m, err)
	}
	for body, want := range map[string]string{
		`{"data":[]}`: "lists no model",
		`not json`:    "GET /v1/models?limit=1: invalid character",
	} {
		if _, err := fake(t, body, "", 200, nil).Latest(ctx); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", body, err)
		}
	}
	if _, err := fake(t, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "", 401, nil).Latest(ctx); err == nil ||
		err.Error() != "GET /v1/models?limit=1: 401 authentication_error: invalid x-api-key" {
		t.Errorf("%v", err)
	}
	if _, err := fake(t, `<html>`, "", 502, nil).Latest(ctx); err == nil || err.Error() != "GET /v1/models?limit=1: 502" {
		t.Errorf("%v", err)
	}
	if _, err := (Client{HTTP: http.DefaultClient, BaseURL: "http://127.0.0.1:0", Key: "k"}).Latest(ctx); err == nil {
		t.Error("no error from a closed port")
	}
	if _, err := (Client{HTTP: http.DefaultClient, BaseURL: "::", Key: "k"}).Latest(ctx); err == nil {
		t.Error("no error from a bad URL")
	}
}

func TestWrite(t *testing.T) {
	ctx := context.Background()
	var seen map[string]any
	c := fake(t, "", `{"stop_reason":"end_turn","content":[{"type":"thinking","thinking":""},{"type":"text","text":"Drops health checks \u2014 saves\n$4,400 a month <!-- otelsight-diff -->."}]}`, 200, &seen)
	got, err := c.Write(ctx, "m", []byte(`{"pipelines":[]}`))
	if err != nil || got != "Drops health checks, saves $4,400 a month otelsight-diff ." {
		t.Errorf("%q %v", got, err)
	}
	if seen["model"] != "m" || seen["system"] != System || !strings.Contains(encode(seen["messages"]), `{\"pipelines\":[]}`) {
		t.Errorf("request %v", seen)
	}
	for body, want := range map[string]string{
		`{"stop_reason":"refusal","content":[]}`:                            `the model stopped with "refusal"`,
		`{"stop_reason":"end_turn","content":[{"type":"text","text":" "}]}`: "the model returned no text",
	} {
		if _, err := fake(t, "", body, 200, nil).Write(ctx, "m", nil); err == nil || err.Error() != want {
			t.Errorf("%s: %v", body, err)
		}
	}
	if _, err := fake(t, "", `{}`, 400, nil).Write(ctx, "m", nil); err == nil || err.Error() != "POST /v1/messages: 400" {
		t.Errorf("%v", err)
	}
	if _, err := c.Write(ctx, "m", []byte{0xff}); err != nil {
		t.Errorf("invalid UTF-8 is replaced, not refused: %v", err)
	}
}

func TestBadBody(t *testing.T) {
	if err := (Client{}).do(context.Background(), http.MethodPost, "/", func() {}, nil); err == nil {
		t.Error("no error for a body JSON cannot encode")
	}
}

type failBody struct{}

func (failBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (failBody) Close() error             { return nil }

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadError(t *testing.T) {
	c := Client{HTTP: &http.Client{Transport: rt(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: failBody{}}, nil
	})}, BaseURL: "http://x", Key: "k"}
	if _, err := c.Latest(context.Background()); err != io.ErrUnexpectedEOF {
		t.Errorf("%v", err)
	}
}

func encode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// waits records the backoffs instead of sleeping.
var waits []time.Duration

func TestMain(m *testing.M) {
	sleep = func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		return ctx.Err()
	}
	os.Exit(m.Run())
}

// flaky answers with the given statuses in turn, then 200.
func flaky(t *testing.T, headers map[string]string, statuses ...int) (Client, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost && !strings.Contains(string(b), `"model":"m"`) {
			t.Errorf("attempt %d lost the body: %s", calls+1, b)
		}
		calls++
		if calls <= len(statuses) {
			for k, v := range headers {
				w.Header().Set(k, v)
			}
			w.WriteHeader(statuses[calls-1])
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"stop_reason":"end_turn","content":[{"type":"text","text":"ok"}]}`)
	}))
	t.Cleanup(srv.Close)
	return Client{HTTP: srv.Client(), BaseURL: srv.URL, Key: "k"}, &calls
}

func TestRetry(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		headers  map[string]string
		statuses []int
		calls    int
		waits    []time.Duration
		err      string
	}{
		{"overloaded then ok", nil, []int{529, 500}, 3, []time.Duration{time.Second, 2 * time.Second}, ""},
		{"rate limit, retry-after", map[string]string{"retry-after": "7"}, []int{429}, 2, []time.Duration{7 * time.Second}, ""},
		{"retry-after capped", map[string]string{"retry-after": "3600"}, []int{408}, 2, []time.Duration{time.Minute}, ""},
		{"retry-after not seconds", map[string]string{"retry-after": "Wed, 21 Oct 2026 07:28:00 GMT"}, []int{409}, 2, []time.Duration{time.Second}, ""},
		{"gives up", nil, []int{503, 503, 503}, 3, []time.Duration{time.Second, 2 * time.Second}, "POST /v1/messages: 503 overloaded_error: Overloaded"},
		{"not retried", nil, []int{400}, 1, nil, "400"},
		{"server says no", map[string]string{"x-should-retry": "false"}, []int{500}, 1, nil, "500"},
		{"server says yes", map[string]string{"x-should-retry": "true"}, []int{400}, 2, []time.Duration{time.Second}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			waits = nil
			c, calls := flaky(t, tc.headers, tc.statuses...)
			got, err := c.Write(ctx, "m", nil)
			if tc.err == "" && (err != nil || got != "ok") || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Errorf("got %q, %v; want error %q", got, err, tc.err)
			}
			if *calls != tc.calls || !reflect.DeepEqual(waits, tc.waits) {
				t.Errorf("calls %d waits %v, want %d %v", *calls, waits, tc.calls, tc.waits)
			}
		})
	}
}

func TestRetryConnection(t *testing.T) {
	calls := 0
	c := Client{HTTP: &http.Client{Transport: rt(func(r *http.Request) (*http.Response, error) {
		if calls++; calls == 1 {
			return nil, errors.New("connection reset")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"m"}]}`))}, nil
	})}, BaseURL: "http://x", Key: "k"}
	if m, err := c.Latest(context.Background()); err != nil || m != "m" || calls != 2 {
		t.Errorf("%q %v after %d calls", m, err, calls)
	}

	// A cancelled run is not retried, and stops a backoff.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	if _, err := c.Latest(ctx); err == nil || calls != 0 && calls != 1 {
		t.Errorf("cancelled: %v after %d calls", err, calls)
	}
	failing, calls500 := flaky(t, nil, 500)
	defer func(s func(context.Context, time.Duration) error) { sleep = s }(sleep)
	sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if _, err := failing.Write(context.Background(), "m", nil); !errors.Is(err, context.Canceled) || *calls500 != 1 {
		t.Errorf("cancelled during backoff: %v after %d calls", err, *calls500)
	}
}

// TestSleep never waits: a zero timer fires at once, and a cancelled context
// returns before an hour long one.
func TestSleep(t *testing.T) {
	ctx := context.Background()
	if err := realSleep(ctx, 0); err != nil {
		t.Error(err)
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if err := realSleep(done, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled sleep: %v", err)
	}
}
