package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func server() *Server {
	return &Server{Name: "otelsight", Version: "1.2.3", Tools: []Tool{{
		Name:        "echo",
		Description: "says it back",
		InputSchema: map[string]any{"type": "object"},
		Call: func(_ context.Context, args map[string]any) Result {
			s, _ := args["text"].(string)
			return Result{Text: s, IsError: s == ""}
		},
	}}}
}

// session sends one request per line and returns the responses by id.
func session(t *testing.T, lines ...string) []map[string]any {
	t.Helper()
	var out strings.Builder
	if err := server().Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%v: %s", err, l)
		}
		got = append(got, m)
	}
	return got
}

func encode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestServe(t *testing.T) {
	got := session(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		``,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"echo","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":"six","method":"tools/call","params":{"name":"nope"}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":"bad"}`,
		`{"jsonrpc":"2.0","id":8,"method":"resources/list"}`,
		`{"jsonrpc":"1.0","id":9,"method":"ping"}`,
		`not json`,
	)
	want := []string{
		`{"id":1,"jsonrpc":"2.0","result":{"capabilities":{"tools":{}},"protocolVersion":"2025-06-18","serverInfo":{"name":"otelsight","version":"1.2.3"}}}`,
		`{"id":2,"jsonrpc":"2.0","result":{}}`,
		`{"id":3,"jsonrpc":"2.0","result":{"tools":[{"description":"says it back","inputSchema":{"type":"object"},"name":"echo"}]}}`,
		`{"id":4,"jsonrpc":"2.0","result":{"content":[{"text":"hi","type":"text"}],"isError":false}}`,
		`{"id":5,"jsonrpc":"2.0","result":{"content":[{"text":"","type":"text"}],"isError":true}}`,
		`{"error":{"code":-32602,"message":"unknown tool \"nope\""},"id":"six","jsonrpc":"2.0"}`,
		`{"error":{"code":-32602,"message":"params: json: cannot unmarshal string into Go value of type struct { Name string \"json:\\\"name\\\"\"; Arguments map[string]interface {} \"json:\\\"arguments\\\"\" }"},"id":7,"jsonrpc":"2.0"}`,
		`{"error":{"code":-32601,"message":"method \"resources/list\" not found"},"id":8,"jsonrpc":"2.0"}`,
		`{"error":{"code":-32600,"message":"jsonrpc must be \"2.0\""},"id":9,"jsonrpc":"2.0"}`,
		`{"error":{"code":-32700,"message":"parse error: invalid character 'o' in literal null (expecting 'u')"},"id":null,"jsonrpc":"2.0"}`,
	}
	if len(got) != len(want) {
		t.Fatalf("%d responses, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if g := encode(got[i]); g != want[i] {
			t.Errorf("response %d:\n got %s\nwant %s", i, g, want[i])
		}
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

type failReader struct{}

func (failReader) Read([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestServeErrors(t *testing.T) {
	ctx := context.Background()
	for _, in := range []string{`{"jsonrpc":"2.0","id":1,"method":"ping"}`, `not json`} {
		if err := server().Serve(ctx, strings.NewReader(in+"\n"), failWriter{}); err == nil || err.Error() != "closed" {
			t.Errorf("%s: err %v, want closed", in, err)
		}
	}
	if err := server().Serve(ctx, failReader{}, failWriter{}); err == nil || err.Error() != "broken pipe" {
		t.Errorf("err %v, want broken pipe", err)
	}
}
