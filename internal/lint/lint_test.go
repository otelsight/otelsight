package lint

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"

	"github.com/otelsight/otelsight/internal/capture"
	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

func load(t *testing.T, yaml string) *config.Collector {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(t.Context(), p, nil)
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
	for i := range n {
		recs = append(recs, fmt.Sprintf(`{"timeUnixNano":"%d","body":{"stringValue":"r"},"attributes":[{"key":"url.path","value":{"stringValue":"/p%d"}},{"key":"http.request.method","value":{"stringValue":"GET"}}]}`, i+1, i))
	}
	return `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"scope":{"attributes":[{"key":"lib","value":{"stringValue":"x"}}]},"logRecords":[` + strings.Join(recs, ",") + `]}]}]}`
}

const (
	spans   = `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"GET"}]}]}]}`
	metrics = `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[{"name":"m","gauge":{"dataPoints":[{"asInt":"1"}]}}]}]}]}`
)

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
	fs, err := Run(t.Context(), c, fx, Options{Registry: engine.Default(), MaxDistinct: 2})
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
		`WARNING logs filter/new [unknown-attribute]: record attribute "http.method" is in no fixture record; the fixtures carry "http.request.method", its current semantic convention name: use that`,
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
	fs, err = Run(t.Context(), c2, fx[:1], Options{Registry: engine.Default(), MaxDistinct: 2})
	if err != nil || len(fs) != 1 || fs[0].Rule != "high-cardinality" || fs[0].Component != "" || !strings.Contains(fs[0].String(), "WARNING logs [high-cardinality]: record url.path attribute has 3 distinct values") {
		t.Errorf("cardinality: %v %v", fs, err)
	}
}

func TestRunErrors(t *testing.T) {
	ctx := t.Context()
	reg := Options{Registry: engine.Default()}
	if _, err := Run(ctx, load(t, cfg), nil, Options{Registry: engine.Default(), Pipelines: []string{"logs/x"}}); err == nil {
		t.Error("unknown pipeline accepted")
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
	// A fixture whose objects are not all of its signal fails the first run, before any processor.
	mixed := named(t, logs(1))
	mixed.Payloads = append(mixed.Payloads, fixture.Payload{Signal: fixture.Traces, JSON: []byte(`{"resourceSpans":[]}`)})
	if _, err := Run(ctx, load(t, "service: {pipelines: {logs: {}}}"), []fixture.Named{mixed}, reg); err == nil || !strings.Contains(err.Error(), "is traces but pipeline logs takes logs") {
		t.Errorf("mixed fixture: %v", err)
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
	if got := checkCondition(t.Context(), "logs", component.MustNewID("filter"), condition{text: "attributes[ == 1"}, d, nil, 1); len(got) != 1 || got[0].Rule != "ottl-unparsed" {
		t.Errorf("unparsable condition: %v", got)
	}
	if got := checkCondition(t.Context(), "logs", component.MustNewID("filter"), condition{text: "true"}, fixture.Empty(fixture.Logs), nil, 0); got != nil {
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

func TestProcessedFixtures(t *testing.T) {
	// Fixtures recorded after the processors: every record already has the values they write.
	processed := `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"env","value":{"stringValue":"prod"}},{"key":"region","value":{"stringValue":"eu"}},{"key":"tier","value":{"stringValue":"gold"}}]},"scopeLogs":[{"scope":{},"logRecords":[` +
		`{"body":{"stringValue":"a"},"attributes":[{"key":"team","value":{"stringValue":"shop"}},{"key":"note","value":{"stringValue":"say \"hi\""}},{"key":"partial","value":{"stringValue":"x"}}]},` +
		`{"body":{"stringValue":"b"},"attributes":[{"key":"team","value":{"stringValue":"shop"}},{"key":"note","value":{"stringValue":"say \"hi\""}}]}]}]}]}`
	c := load(t, `
processors:
  attributes:
    actions:
      - {key: team, value: shop, action: insert}
      - {key: partial, value: x, action: upsert}
      - {key: count, value: 3, action: insert}
      - {key: gone, action: delete}
  resource:
    attributes: [{key: env, value: prod, action: upsert}]
  transform:
    log_statements:
      - context: log
        statements:
          - 'set(attributes["note"], "say \"hi\"")'
          - 'set(resource.attributes["region"], "eu")'
          - 'set(attributes["other"], attributes["team"])'
      - context: resource
        statements: ['set(attributes["tier"], "gold")']
service:
  pipelines:
    logs: {processors: [attributes, resource, transform]}
`)
	fs, err := Run(t.Context(), c, []fixture.Named{named(t, processed)}, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		if f.Rule == "fixture-processed" {
			head, _, _ := strings.Cut(f.Message, ",")
			got = append(got, f.Component+" "+head)
		}
	}
	want := []string{
		`attributes every fixture record already has record attribute team="shop"`,
		`resource every fixture record already has resource attribute env="prod"`,
		`transform every fixture record already has record attribute note="say \"hi\""`,
		`transform every fixture record already has resource attribute region="eu"`,
		`transform every fixture record already has resource attribute tier="gold"`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Input as recorded before the processors: nothing to report.
	fs, _ = Run(t.Context(), c, []fixture.Named{named(t, logs(2))}, Options{Registry: engine.Default()})
	for _, f := range fs {
		if f.Rule == "fixture-processed" {
			t.Errorf("raw input reported: %v", f)
		}
	}
	p, _ := c.Pipeline("logs")
	if got := processedFixtures("logs", c, p, fixture.Logs, fixture.Empty(fixture.Logs)); got != nil {
		t.Errorf("no records: %v", got)
	}
}

func TestCovers(t *testing.T) {
	c := load(t, `
processors:
  filter/health:
    logs: {log_record: ['attributes["url.path"] == "/healthz"', 'attributes["url.path"] == "/p0"']}
  transform:
    error_mode: ignore
    log_statements:
      - context: log
        statements: ['set(attributes["x"], "y") where ParseJSON(body)["a"] == 1']
connectors:
  routing:
    default_pipelines: [logs/default]
    table:
      - statement: route() where attributes["url.path"] == "/nope"
        pipelines: [logs/never]
service:
  pipelines:
    logs: {processors: [filter/health, transform], exporters: [routing]}
    logs/default: {receivers: [routing]}
    logs/never: {receivers: [routing]}
    traces: {}
`)
	cov, err := Covers(t.Context(), c, []fixture.Named{named(t, logs(3))}, Options{Registry: engine.Default(), Pipelines: []string{"logs", "traces"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cov) != 1 {
		t.Fatalf("coverage = %+v", cov)
	}
	got := cov[0]
	if got.RecordsIn != 3 || got.Fixtures != 1 || len(got.Steps) != 2 || got.Steps[0].In != 3 || got.Steps[0].Out != 2 {
		t.Errorf("steps = %+v", got.Steps)
	}
	if conds := got.Steps[0].Conditions; len(conds) != 2 || conds[0].Matched != 0 || conds[1].Matched != 1 || conds[1].Of != 3 {
		t.Errorf("filter conditions = %+v", conds)
	}
	if conds := got.Steps[1].Conditions; len(conds) != 1 || conds[0].Error == "" {
		t.Errorf("transform conditions = %+v", conds)
	}
	d, _ := fixture.NewDoc(fixture.Logs, []byte(logs(1)))
	if m := match(t.Context(), "attributes[ == 1", d); m.Error == "" || m.Of != 1 {
		t.Errorf("unparsable condition: %+v", m)
	}
	if fmt.Sprint(got.Routes) != "[{logs/default 2} {logs/never 0}]" {
		t.Errorf("routes = %v", got.Routes)
	}
	want := []string{`filter/health: no record matches "attributes[\"url.path\"] == \"/healthz\""`, "no record reaches logs/never"}
	if strings.Join(got.Gaps, "\n") != strings.Join(want, "\n") {
		t.Errorf("gaps = %q", got.Gaps)
	}

	if _, err := Covers(t.Context(), c, nil, Options{Registry: engine.Default(), Pipelines: []string{"logs/x"}}); err == nil {
		t.Error("unknown pipeline accepted")
	}
	// A connector whose own pipeline fails only when the whole graph runs.
	failing := load(t, `
processors:
  filter/boom: {error_mode: propagate, logs: {log_record: ['ParseJSON(body)["a"] == 1']}}
connectors: {forward: {}}
service:
  pipelines:
    logs: {exporters: [forward]}
    logs/after: {receivers: [forward], processors: [filter/boom]}
`)
	if _, err := Covers(t.Context(), failing, []fixture.Named{named(t, logs(1))}, Options{Registry: engine.Default(), Pipelines: []string{"logs"}}); err == nil || !strings.Contains(err.Error(), "fixture f.json") {
		t.Errorf("graph error: %v", err)
	}
	unsupported := load(t, "connectors: {forward: {}}\nprocessors: {servicegraph: {}}\nservice:\n  pipelines:\n    logs: {exporters: [forward]}\n    logs/after: {receivers: [forward], processors: [servicegraph]}\n")
	if _, err := Covers(t.Context(), unsupported, []fixture.Named{named(t, logs(1))}, Options{Registry: engine.Default(), Pipelines: []string{"logs"}}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("build error: %v", err)
	}
	if _, err := Covers(t.Context(), unsupported, []fixture.Named{named(t, logs(1))}, Options{Registry: engine.Default(), Pipelines: []string{"logs/after"}}); err == nil {
		t.Error("unsupported processor in the pipeline itself")
	}
}

func TestRenameHint(t *testing.T) {
	for _, c := range []struct {
		key     string
		present []string
		want    string
	}{
		{"http.method", []string{"http.request.method"}, `the fixtures carry "http.request.method", its current semantic convention name: use that`},
		{"http.method", nil, `it was renamed to "http.request.method" in the semantic conventions`},
		{"server.address", []string{"net.host.name"}, `the fixtures carry "net.host.name", its older semantic convention name`},
		{"server.address", nil, ""},
		{"team", nil, ""},
	} {
		present := map[string]bool{}
		for _, k := range c.present {
			present[k] = true
		}
		got := renameHint(c.key, present)
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("renameHint(%q, %v) = %q, want %q", c.key, c.present, got, c.want)
		}
	}
	if olds := renamedFrom["server.address"]; strings.Join(olds, ",") != "net.host.name,net.peer.name" {
		t.Errorf("renamedFrom sorted: %v", olds)
	}
}

// A where clause may read what an earlier statement of the same transform set.
func TestChainedStatements(t *testing.T) {
	c := load(t, `
processors:
  transform:
    log_statements:
      - context: log
        statements:
          - 'set(attributes["a"], "x")'
          - 'set(attributes["b"], "y") where attributes["a"] == "x"'
          - 'set(attributes["c"], "z") where attributes["nope"] == "q"'
service:
  pipelines:
    logs:
      processors: [transform]
`)
	fs, err := Run(t.Context(), c, []fixture.Named{named(t, logs(3))}, Options{Registry: engine.Default(), MaxDistinct: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, f.Rule+": "+f.Message)
	}
	want := []string{
		`ottl-never-matches: "attributes[\"nope\"] == \"q\"" matches none of the 3 records that reach it`,
		`unknown-attribute: record attribute "nope" is in no fixture record`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestConditionTexts(t *testing.T) {
	c := load(t, cfg)
	got := ConditionTexts(c, "logs")
	want := [][2]string{
		{"transform", `resource.attributes["service.name"] == "checkout"`},
		{"transform", `scope.attributes["team"] == "a"`},
		{"transform", `attributes["url.path"] == "/p1"`},
		{"filter/new", `attributes["http.method"] == "GET"`},
		{"transform/parse", `ParseJSON(body)["a"] == 1`},
		{"filter/all", `IsMatch(attributes["url.path"], "^/")`},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if ConditionTexts(c, "logs/missing") != nil {
		t.Error("a missing pipeline has conditions")
	}
}
