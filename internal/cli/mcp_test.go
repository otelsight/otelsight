package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func tool(t *testing.T, name string) mcpTool {
	t.Helper()
	for _, tl := range mcpTools {
		if tl.name == name {
			return tl
		}
	}
	t.Fatalf("no tool %s", name)
	return mcpTool{}
}

func TestMCPServer(t *testing.T) {
	s := mcpServer()
	if s.Name != "otelsight" || len(s.Tools) != len(mcpTools) {
		t.Fatalf("server %+v", s)
	}
	b, err := json.Marshal(tool(t, "otelsight_init").schema())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"required":["config"]`, `"force":{"description":"overwrite the test file","type":"boolean"}`, `"additionalProperties":false`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("init schema lacks %s: %s", want, b)
		}
	}
	b, _ = json.Marshal(tool(t, "otelsight_diff").schema())
	for _, want := range []string{`"pipeline":{"description":"pipelines to include (default: all with fixtures)","items":{"type":"string"},"type":"array"}`, `"cost_per_gb":{"description":"price of one GB of OTLP output, enables the cost model","type":"number"}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("diff schema lacks %s: %s", want, b)
		}
	}
	if strings.Contains(string(b), "required") {
		t.Errorf("diff schema has required: %s", b)
	}
	otelsight(t, "mcp", "--help").want(t, 0, "otelsight_run, otelsight_diff, otelsight_lint, otelsight_coverage, otelsight_init")
}

func TestMCPArgs(t *testing.T) {
	got, err := tool(t, "otelsight_diff").args(map[string]any{
		"config": "c.yaml", "pipeline": []any{"logs", "traces"}, "cost_per_gb": 0.5, "base": "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "diff --format json --config c.yaml --base main --pipeline logs --pipeline traces --cost-per-gb=0.5"; strings.Join(got, " ") != want {
		t.Errorf("got %q, want %q", strings.Join(got, " "), want)
	}
	got, _ = tool(t, "otelsight_run").args(map[string]any{"test_file": "t.yaml", "run": "x"})
	if want := "run --format json --run x -- t.yaml"; strings.Join(got, " ") != want {
		t.Errorf("got %q, want %q", strings.Join(got, " "), want)
	}
	// A test file is a file, never a flag.
	got, _ = tool(t, "otelsight_run").args(map[string]any{"test_file": "--update"})
	if want := "run --format json -- --update"; strings.Join(got, " ") != want {
		t.Errorf("got %q, want %q", strings.Join(got, " "), want)
	}
	got, _ = tool(t, "otelsight_init").args(map[string]any{"config": "c.yaml", "force": true})
	if want := "init --config c.yaml --force=true"; strings.Join(got, " ") != want {
		t.Errorf("got %q, want %q", strings.Join(got, " "), want)
	}
	for _, tc := range []struct {
		tool string
		in   map[string]any
		want string
	}{
		{"otelsight_init", map[string]any{}, "config is required"},
		{"otelsight_lint", map[string]any{"bogus": 1}, `unknown argument "bogus"`},
		{"otelsight_lint", map[string]any{"pipeline": "logs"}, "pipeline must be a string list"},
		{"otelsight_lint", map[string]any{"pipeline": []any{1}}, "pipeline must be a string list"},
		{"otelsight_diff", map[string]any{"cost_per_gb": "1"}, "cost_per_gb must be a number"},
		{"otelsight_lint", map[string]any{"strict": "yes"}, "strict must be a boolean"},
		{"otelsight_lint", map[string]any{"config": 1}, "config must be a string"},
	} {
		if _, err := tool(t, tc.tool).args(tc.in); err == nil || err.Error() != tc.want {
			t.Errorf("%s %v: err %v, want %s", tc.tool, tc.in, err, tc.want)
		}
		if r := tool(t, tc.tool).call(t.Context(), tc.in); !r.IsError || r.Text != "error: "+tc.want {
			t.Errorf("%s %v: result %+v", tc.tool, tc.in, r)
		}
	}
}

func TestMCPCall(t *testing.T) {
	dir := example(t)
	cfg := filepath.Join(dir, "collector.yaml")
	fx := filepath.Join(dir, "fixtures", "*.otlp.json")
	ctx := t.Context()

	r := tool(t, "otelsight_lint").call(ctx, map[string]any{"config": cfg, "fixtures": fx})
	if r.IsError || !strings.HasSuffix(r.Text, "exit code 0: ok") {
		t.Errorf("lint: %+v", r)
	}
	r = tool(t, "otelsight_lint").call(ctx, map[string]any{
		"config": filepath.Join(dir, "collector.filter-broad.yaml"), "fixtures": filepath.Join(dir, "fixtures", "health.otlp.json"), "strict": true,
	})
	if r.IsError || !strings.Contains(r.Text, "ottl-always-matches") || !strings.HasSuffix(r.Text, "exit code 1: "+exitMeaning[ExitFailed]) {
		t.Errorf("broad lint: %+v", r)
	}
	r = tool(t, "otelsight_coverage").call(ctx, map[string]any{"config": filepath.Join(dir, "missing.yaml")})
	if !r.IsError || !strings.Contains(r.Text, "--- stderr ---") || !strings.HasSuffix(r.Text, "exit code 2: usage, config or setup error") {
		t.Errorf("missing config: %+v", r)
	}

	// A test file that looks like a flag does not update the goldens.
	t.Chdir(dir)
	golden := filepath.Join(dir, "golden", "app-logs.json")
	write(t, golden, "stale\n")
	r = tool(t, "otelsight_run").call(ctx, map[string]any{"test_file": "--update"})
	if !r.IsError || !strings.Contains(r.Text, "--update") || !strings.HasSuffix(r.Text, "exit code 2: usage, config or setup error") {
		t.Errorf("flag as test file: %+v", r)
	}
	if readFile(t, golden) != "stale\n" {
		t.Error("golden rewritten")
	}
}
