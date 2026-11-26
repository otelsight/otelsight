package lint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"

	"github.com/paulojmdias/pipetest/internal/capture"
	"github.com/paulojmdias/pipetest/internal/config"
	"github.com/paulojmdias/pipetest/internal/engine"
	"github.com/paulojmdias/pipetest/internal/fixture"
)

func load(t *testing.T, yaml string) *config.Collector {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func named(t *testing.T, js string) fixture.Named {
	t.Helper()
	ps, err := fixture.Parse([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	return fixture.Named{Name: "f.json", Signal: ps[0].Signal, Payloads: ps}
}

func logs(n int) string {
	var recs []string
	for i := 0; i < n; i++ {
		recs = append(recs, fmt.Sprintf(`{"timeUnixNano":"%d","body":{"stringValue":"r"},"attributes":[{"key":"url.path","value":{"stringValue":"/p%d"}},{"key":"http.request.method","value":{"stringValue":"GET"}}]}`, i+1, i))
	}
	return `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"scope":{"attributes":[{"key":"lib","value":{"stringValue":"x"}}]},"logRecords":[` + strings.Join(recs, ",") + `]}]}]}`
}

const spans = `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"GET"}]}]}]}`
const metrics = `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[{"name":"m","gauge":{"dataPoints":[{"asInt":"1"}]}}]}]}]}`

const cfg = `
processors:
  filter/all:
    logs:
      log_record: ['IsMatch(attributes["url.path"], "^/")']
  filter/new:
    log_conditions:
      - context: log
        conditions: ['attributes["http.method"] == "GET"']
      - context: resource
        conditions: ['attributes["x"] == "y"']
  transform:
    log_statements:
      - context: log
        conditions: ['resource.attributes["service.name"] == "checkout"']
        statements:
          - 'set(attributes["a"], "x where y") where scope.attributes["team"] == "a"'
          - 'set(attributes["b"], "say \"where\"")'
          - 'set(attributes["c"], "1") where attributes["url.path"] == "/p1"'
  transform/parse:
    error_mode: ignore
    log_statements:
      - context: log
        conditions: ['ParseJSON(body)["a"] == 1']
        statements: ['set(attributes["parsed"], true)']
  filter/spans:
    traces:
      span: ['name == "nope"']
  filter/points:
    metrics:
      datapoint: ['value_int == 1']
  attributes: {actions: [{key: k, value: v, action: insert}]}
service:
  pipelines:
    logs:
      processors: [attributes, transform, filter/new, transform/parse, filter/all]
    traces:
      processors: [filter/spans]
    metrics:
      processors: [filter/points]
    logs/unsupported:
      processors: [spanmetrics, attributes]
`

func rules(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Pipeline+" "+f.Component+" "+f.Rule)
	}
	return strings.Join(out, "\n")
}

func TestRun(t *testing.T) {
	c := load(t, cfg)
	fx := []fixture.Named{named(t, logs(3)), named(t, spans), named(t, metrics)}
	fs, err := Run(context.Background(), c, fx, Options{Registry: engine.Default(), MaxDistinct: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"logs transform ottl-never-matches",
		"logs transform unknown-attribute",
		"logs filter/new ottl-never-matches",
		"logs filter/new unknown-attribute",
		"logs transform/parse ottl-unparsed",
		"logs filter/all ottl-always-matches",
		"logs/unsupported spanmetrics unsupported-processor",
		"metrics filter/points ottl-always-matches",
		"traces filter/spans ottl-never-matches",
	}, "\n")
	if got := rules(fs); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	all := ""
	for _, f := range fs {
		all += f.String() + "\n"
	}
	for _, s := range []string{
		`WARNING logs filter/new [unknown-attribute]: record attribute "http.method" is in no fixture record; it was renamed to "http.request.method"`,
		`scope attribute "team" is in no fixture record` + "\n",
		`ERROR logs/unsupported spanmetrics [unsupported-processor]`,
		`matches all 3 records that reach it: the filter drops everything`,
	} {
		if !strings.Contains(all, s) {
			t.Errorf("missing %q in\n%s", s, all)
		}
	}
	if !Failed(fs, false) || Failed(fs[:1], false) || !Failed(fs[:1], true) || Failed(nil, true) {
		t.Error("Failed")
	}

	// High cardinality: url.path has 3 values; without a filter it reaches
	// the output. The traces pipeline has no fixture and is skipped.
	c2 := load(t, "service:\n  pipelines:\n    logs: {}\n    traces: {}\n")
	fs, err = Run(context.Background(), c2, fx[:1], Options{Registry: engine.Default(), MaxDistinct: 2})
	if err != nil || len(fs) != 1 || fs[0].Rule != "high-cardinality" || fs[0].Component != "" || !strings.Contains(fs[0].String(), "WARNING logs [high-cardinality]: record url.path attribute has 3 distinct values") {
		t.Errorf("cardinality: %v %v", fs, err)
	}
}

func TestRunErrors(t *testing.T) {
	ctx := context.Background()
	reg := Options{Registry: engine.Default()}
	if _, err := Run(ctx, load(t, cfg), nil, Options{Registry: engine.Default(), Pipelines: []string{"logs/x"}}); err == nil {
		t.Error("unknown pipeline accepted")
	}
	bad := fixture.Named{Name: "bad.json", Signal: fixture.Logs, Payloads: []fixture.Payload{{Signal: fixture.Logs, JSON: []byte(`{"resourceLogs":"x"}`)}}}
	if _, err := Run(ctx, load(t, cfg), []fixture.Named{bad}, reg); err == nil || !strings.Contains(err.Error(), "pipeline logs: fixture bad.json") {
		t.Errorf("bad fixture: %v", err)
	}
	undefined := load(t, "service:\n  pipelines:\n    logs: {processors: [filter]}\n")
	if _, err := Run(ctx, undefined, []fixture.Named{named(t, logs(1))}, reg); err == nil || !strings.Contains(err.Error(), "not defined") {
		t.Errorf("undefined processor: %v", err)
	}
	failing := load(t, `
processors:
  filter/boom:
    error_mode: propagate
    logs: {log_record: ['ParseJSON(body)["a"] == 1']}
  filter/after:
    logs: {log_record: ['true']}
service:
  pipelines:
    logs: {processors: [filter/boom, filter/after]}
`)
	if _, err := Run(ctx, failing, []fixture.Named{named(t, logs(1))}, reg); err == nil || !strings.Contains(err.Error(), "fixture f.json") {
		t.Errorf("run error: %v", err)
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]string{
		`set(a, 1) where b == 1`:       "b == 1",
		`set(a, "x where y")`:          "",
		`set(a, "q\" where ") where c`: "c",
		`set(a, 1)`:                    "",
	} {
		if got := whereClause(in); got != want {
			t.Errorf("whereClause(%q) = %q, want %q", in, got, want)
		}
	}
	if got := contextual([]any{"not-a-map", map[string]any{"context": "log", "conditions": []any{"a", 7}}}, "log", "conditions"); len(got) != 1 || got[0] != "a" {
		t.Errorf("contextual = %v", got)
	}
	if got := conditions(component.MustNewID("attributes"), nil, fixture.Logs); got != nil {
		t.Errorf("attributes conditions: %v", got)
	}
	d, _ := fixture.NewDoc(fixture.Logs, []byte(logs(1)))
	if got := checkCondition(context.Background(), "logs", component.MustNewID("filter"), condition{text: "attributes[ == 1"}, d, 1); len(got) != 1 || got[0].Rule != "ottl-unparsed" {
		t.Errorf("unparsable condition: %v", got)
	}
	if got := checkCondition(context.Background(), "logs", component.MustNewID("filter"), condition{text: "true"}, fixture.Empty(fixture.Logs), 0); got != nil {
		t.Errorf("no records: %v", got)
	}
}

func TestPII(t *testing.T) {
	clean := named(t, logs(2)) // paths and methods only
	dirty := named(t, `{"resourceLogs":[{"resource":{},"scopeLogs":[{"logRecords":[{"body":{"stringValue":"paid by bob@acme.io from 8.8.8.8"}}]}]}]}`)
	dirty.Name = "dirty.json"
	fs := PII([]fixture.Named{clean, dirty}, capture.DefaultRules())
	if len(fs) != 1 || fs[0].Component != "dirty.json" || fs[0].Severity != Error ||
		!strings.Contains(fs[0].Message, "2 values look like personal or secret data (default:email 1, default:ipv4 1)") {
		t.Fatalf("PII = %+v", fs)
	}
	if got := fs[0].String(); !strings.HasPrefix(got, "ERROR dirty.json [pii]: ") {
		t.Errorf("String = %q", got)
	}
}
