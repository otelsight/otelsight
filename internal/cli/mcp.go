package cli

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/mcp"
	"github.com/otelsight/otelsight/internal/version"
)

// mcpParam is one tool argument and the command line flag it becomes.
type mcpParam struct {
	name, flag, kind, desc string // kind: string, strings, number, boolean, positional
	required               bool
}

// mcpTool is an otelsight command offered to agents as an MCP tool.
type mcpTool struct {
	name, command, desc string
	fixed               []string // flags every call gets, like --format json
	params              []mcpParam
}

var (
	pConfig   = mcpParam{"config", "--config", "string", "Collector config, Helm values or an OpenTelemetryCollector manifest", false}
	pFixtures = mcpParam{"fixtures", "--fixtures", "string", "glob of fixture files", false}
	pPipeline = mcpParam{"pipeline", "--pipeline", "strings", "pipelines to include (default: all with fixtures)", false}
	pSet      = mcpParam{"set", "--set", "strings", "config overrides, like otelcol --set", false}
)

var mcpTools = []mcpTool{
	{
		name: "otelsight_run", command: "run", fixed: []string{"--format", "json"},
		desc: "Run an otelsight test file (default otelsight.yaml) and return each test's result as JSON. " +
			"Exit code 1 means a test failed; the output says which assertion and why.",
		params: []mcpParam{
			{"test_file", "", "positional", "test file to run (default: otelsight.yaml)", false},
			{"run", "--run", "string", "only tests whose name matches this regular expression", false},
		},
	},
	{
		name: "otelsight_diff", command: "diff", fixed: []string{"--format", "json"},
		desc: "Compare two versions of a Collector config on the same fixtures: records, bytes, attributes, series and " +
			"monthly cost per pipeline, as JSON. Give base (a git ref) or base_config (a file).",
		params: []mcpParam{
			pConfig, pFixtures,
			{"base", "--base", "string", "git ref of the base config", false},
			{"base_config", "--base-config", "string", "path of the base config", false},
			pPipeline,
			{"fail_on", "--fail-on", "string", "rules that make the diff fail, like drop>30%,cost-up>$100", false},
			{"cost_per_gb", "--cost-per-gb", "number", "price of one GB of OTLP output, enables the cost model", false},
			{"monthly_input", "--monthly-input", "string", "OTLP the pipelines receive a month, like 50TB", false},
			pSet,
		},
	},
	{
		name: "otelsight_lint", command: "lint", fixed: []string{"--format", "json"},
		desc: "Check a Collector config against its fixtures: conditions that match nothing or everything, attributes the " +
			"data does not have (with semantic convention fixes), high cardinality, personal data in fixtures. JSON findings.",
		params: []mcpParam{
			pConfig, pFixtures, pPipeline,
			{"no_pii", "--no-pii", "boolean", "skip the PII scan of the fixtures", false},
			{"strict", "--strict", "boolean", "fail on warnings too", false},
			pSet,
		},
	},
	{
		name: "otelsight_coverage", command: "coverage", fixed: []string{"--format", "json"},
		desc:   "Report which processors, conditions and routes of a Collector config the fixtures exercise, and the gaps, as JSON.",
		params: []mcpParam{pConfig, pFixtures, pPipeline, pSet},
	},
	{
		name: "otelsight_init", command: "init",
		desc: "Write a test file with a snapshot test for every pipeline of a Collector config, and its golden files. " +
			"Refuses to overwrite an existing test file unless force is true.",
		params: []mcpParam{
			{"config", "--config", "string", "Collector config", true},
			{"out", "--out", "string", "test file to write (default: otelsight.yaml)", false},
			{"force", "--force", "boolean", "overwrite the test file", false},
			{"no_run", "--no-run", "boolean", "only write the test file, not the golden files", false},
		},
	},
}

func newMCP() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Serve otelsight's commands to AI agents as Model Context Protocol tools, over stdio",
		Long: "mcp runs a Model Context Protocol server on stdin and stdout, so an agent (Claude Code, Cursor, VS Code and any\n" +
			"MCP client) can run, diff, lint and cover a Collector config while it edits it. Tools: " + toolNames() + ".\n" +
			"Paths are relative to the directory the server starts in. Nothing leaves the machine.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return mcpServer().Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}

func toolNames() string { return strings.Join(MCPToolNames(), ", ") }

// MCPToolNames lists the tools otelsight mcp serves.
func MCPToolNames() []string {
	names := make([]string, len(mcpTools))
	for i, t := range mcpTools {
		names[i] = t.name
	}
	return names
}

func mcpServer() *mcp.Server {
	s := &mcp.Server{Name: "otelsight", Version: version.Version}
	for _, t := range mcpTools {
		s.Tools = append(s.Tools, mcp.Tool{Name: t.name, Description: t.desc, InputSchema: t.schema(), Call: t.call})
	}
	return s
}

func (t mcpTool) schema() map[string]any {
	props := map[string]any{}
	var required []string
	for _, p := range t.params {
		prop := map[string]any{"description": p.desc}
		switch p.kind {
		case "strings":
			prop["type"] = "array"
			prop["items"] = map[string]any{"type": "string"}
		case "number", "boolean":
			prop["type"] = p.kind
		default:
			prop["type"] = "string"
		}
		props[p.name] = prop
		if p.required {
			required = append(required, p.name)
		}
	}
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if required != nil {
		s["required"] = required
	}
	return s
}

// args turns tool arguments into the command line, checking each one's type.
func (t mcpTool) args(in map[string]any) ([]string, error) {
	out := append([]string{t.command}, t.fixed...)
	var positional []string
	known := map[string]mcpParam{}
	for _, p := range t.params {
		known[p.name] = p
		if _, ok := in[p.name]; p.required && !ok {
			return nil, fmt.Errorf("%s is required", p.name)
		}
	}
	for _, p := range t.params {
		v, ok := in[p.name]
		if !ok {
			continue
		}
		bad := fmt.Errorf("%s must be a %s", p.name, strings.TrimSuffix(p.kind, "s")+map[bool]string{true: " list", false: ""}[p.kind == "strings"])
		switch p.kind {
		case "strings":
			list, ok := v.([]any)
			if !ok {
				return nil, bad
			}
			for _, e := range list {
				s, ok := e.(string)
				if !ok {
					return nil, bad
				}
				out = append(out, p.flag, s)
			}
		case "number":
			f, ok := v.(float64)
			if !ok {
				return nil, bad
			}
			out = append(out, fmt.Sprintf("%s=%v", p.flag, f))
		case "boolean":
			b, ok := v.(bool)
			if !ok {
				return nil, bad
			}
			out = append(out, fmt.Sprintf("%s=%t", p.flag, b))
		default:
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("%s must be a string", p.name)
			}
			if p.kind == "positional" {
				positional = append(positional, s)
			} else {
				out = append(out, p.flag, s)
			}
		}
	}
	for k := range in {
		if _, ok := known[k]; !ok {
			return nil, fmt.Errorf("unknown argument %q", k)
		}
	}
	if len(positional) > 0 {
		// After --, a value that starts with a dash is a file, never a flag.
		out = append(append(out, "--"), positional...)
	}
	return out, nil
}

// exitMeaning explains an exit code to an agent reading the result.
var exitMeaning = map[int]string{
	ExitOK:     "ok",
	ExitFailed: "a test failed, a --fail-on rule triggered or lint found problems: read the output above",
	ExitUsage:  "usage, config or setup error",
}

func (t mcpTool) call(ctx context.Context, in map[string]any) mcp.Result {
	args, err := t.args(in)
	if err != nil {
		return mcp.Result{Text: "error: " + err.Error(), IsError: true}
	}
	var out, errb bytes.Buffer
	code := Execute(ctx, args, &out, &errb)
	text := out.String()
	if errb.Len() > 0 {
		text += "\n--- stderr ---\n" + errb.String()
	}
	text += fmt.Sprintf("\nexit code %d: %s", code, exitMeaning[code])
	return mcp.Result{Text: text, IsError: code == ExitUsage}
}
