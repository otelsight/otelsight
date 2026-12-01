package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMCP drives otelsight mcp the way an agent does: initialize, list the
// tools, call one, then close stdin, which ends the server with exit 0.
func TestMCP(t *testing.T) {
	dir := filepath.Join(root, "examples", "basic")
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"otelsight_run","arguments":{"test_file":"otelsight.yaml"}}}`,
	}, "\n") + "\n"
	cmd := exec.Command(bin, "mcp")
	cmd.Dir = dir
	cmd.Env = os.Environ()
	if d := os.Getenv("OTELSIGHT_E2E_COVERDIR"); d != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+d)
	}
	cmd.Stdin = strings.NewReader(in)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v\n%s", err, errb.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d responses:\n%s", len(lines), out.String())
	}
	var list struct {
		Result struct {
			Tools []struct{ Name string } `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil || len(list.Result.Tools) != 5 {
		t.Errorf("tools/list: %v %s", err, lines[1])
	}
	var call struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &call); err != nil || call.Result.IsError || len(call.Result.Content) != 1 {
		t.Fatalf("tools/call: %v %s", err, lines[2])
	}
	if text := call.Result.Content[0].Text; !strings.HasSuffix(text, "exit code 0: ok") || !strings.HasPrefix(text, "{") {
		t.Errorf("tools/call text:\n%s", text)
	}
}
