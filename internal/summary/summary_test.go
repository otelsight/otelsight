package summary

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
