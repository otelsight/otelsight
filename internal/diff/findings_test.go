package diff

import (
	"strings"
	"testing"
	"time"

	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

const errSpans = `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[` +
	`{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b174","name":"a","status":{"code":2}},` +
	`{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b175","name":"b"}]}]}]}`

// A sampler upstream (through a connector) exempts the pipeline from the
// errors rules: the loss is a risk, not a failure.
func TestSampledErrors(t *testing.T) {
	cfg := `
connectors: {forward: {}}
processors:
  probabilistic_sampler: {sampling_percentage: 100}
  filter:
    error_mode: ignore
    traces:
      span: ['%s']
service:
  pipelines:
    traces/in: {processors: [probabilistic_sampler], exporters: [forward]}
    traces/out: {receivers: [forward], processors: [filter]}
`
	fx := []fixture.Named{named(t, "t.json", errSpans)}
	rep, err := Compare(t.Context(), load(t, strings.ReplaceAll(cfg, "%s", `name == "x"`)), load(t, strings.ReplaceAll(cfg, "%s", `status.code == STATUS_CODE_ERROR`)), fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	var out *Pipeline
	for i := range rep.Pipelines {
		if rep.Pipelines[i].Name == "traces/out" {
			out = &rep.Pipelines[i]
		}
	}
	if out == nil || strings.Join(out.Head.Sampled, ",") != "probabilistic_sampler" || out.Base.Errors != 1 || out.Head.Errors != 0 {
		t.Fatalf("out = %+v", out)
	}
	rules, _ := ParseRules("errors-down>0%")
	if v := rep.Violations(rules); len(v) != 0 {
		t.Errorf("violations = %v", v)
	}
	rep.Apply(rules)
	md := rep.Markdown()
	if !strings.Contains(md, "> [!NOTE]\n> **Potential risks**\n> - **Errors not checked** in `traces/out`: it samples (`probabilistic_sampler`), so which errors survive depends on the sampler (error spans 1 → 0)\n") {
		t.Errorf("markdown:\n%s", md)
	}
	if strings.Contains(md, "Errors lost") {
		t.Error("a sampled loss is not an observed one")
	}
	// Equal counts print none.
	p := Pipeline{Name: "s", Status: StatusChanged, Signal: "traces", Base: Side{Sampled: []string{"tail_sampling"}}}
	got := (&Report{Pipelines: []Pipeline{p}, rules: rules}).review("", "", "->")
	if len(got) != 1 || !strings.HasSuffix(got[0].Text, "depends on the sampler") {
		t.Errorf("got = %+v", got)
	}
}

func TestReviewRisks(t *testing.T) {
	rules, _ := ParseRules("errors-up>0%,attrs-removed")
	r := &Report{Pipelines: []Pipeline{
		{
			Name: "logs", Signal: "logs", Status: StatusChanged, Base: Side{Exporters: []string{"otlp_grpc"}}, Head: Side{Exporters: []string{"otlp_grpc", "debug"}},
			AttrsRemoved: map[string][]string{"record": {"a"}},
			Unmatched:    []Unmatched{{Component: "filter", Condition: `attributes["x"] == "y"`, Of: 3}},
		},
		{Name: "metrics", Signal: "metrics", Status: StatusChanged},
		{Name: "traces", Signal: "traces", Status: StatusUnchanged},
	}, Fixtures: []Source{{Name: "a.yaml", Provenance: "synthetic"}}}
	r.Apply(rules)
	if len(r.Failed) != 1 {
		t.Fatalf("failed = %v", r.Failed)
	}
	var texts []string
	for _, f := range r.review("`", "**", "→") {
		texts = append(texts, f.Severity+" "+f.Text)
	}
	want := []string{
		"risk **Condition not exercised** in `logs`: `filter` `attributes[\"x\"] == \"y\"` matches none of 3 records",
		"risk **No errors to test** in `logs`: its fixtures give it no error logs, so errors-up cannot catch a change",
		"risk **Exporters changed** in `logs`: `otlp_grpc` → `otlp_grpc`, `debug`",
		"risk **Only synthetic fixtures**: `a.yaml` is a made-up sample from otelsight init; replace it with `otelsight record` or `otelsight capture` before you trust this diff",
	}
	if strings.Join(texts, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s", strings.Join(texts, "\n"))
	}
	js, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js, `"severity": "risk"`) || !strings.Contains(js, `"kind": "unmatched"`) || !strings.Contains(js, `"unmatched_conditions"`) {
		t.Errorf("json:\n%s", js)
	}
	if !strings.Contains(r.Text(), "potential risks:\n  - Condition not exercised in logs") {
		t.Errorf("text:\n%s", r.Text())
	}
}

const gauge = `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[` +
	`{"name":"a","unit":"ms","gauge":{"dataPoints":[{"asInt":"1","attributes":[{"key":"k","value":{"stringValue":"v"}}]}]}},` +
	`{"name":"b","unit":"ms","gauge":{"dataPoints":[{"asInt":"1"}]}},` +
	`{"name":"c","unit":"ms","gauge":{"dataPoints":[{"asInt":"1"}]}},` +
	`{"name":"d","unit":"ms","sum":{"dataPoints":[{"asInt":"1"}]}}]}]}]}`

func TestMetricChanges(t *testing.T) {
	cfg := `
processors:
  transform:
    metric_statements:
      - statements: [%s]
service:
  pipelines:
    metrics: {processors: [transform]}
`
	head := `'set(metric.name, "a2") where metric.name == "a"', 'set(metric.unit, "s") where metric.name == "b"', 'set(metric.name, "d2") where metric.name == "d"', 'set(metric.name, "c2") where metric.name == "c"'`
	fx := []fixture.Named{named(t, "m.json", gauge)}
	rep, err := Compare(t.Context(), load(t, strings.Replace(cfg, "%s", `'set(metric.description, "x")'`, 1)), load(t, strings.Replace(cfg, "%s", head, 1)), fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range rep.review("", "", "->") {
		got = append(got, f.Text)
	}
	want := "Metric renamed in metrics: a -> a2\nMetric renamed in metrics: c -> c2\nMetric renamed in metrics: d -> d2\nUnit changed in metrics: b from ms to s"
	if strings.Join(got, "\n") != want {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}
	removed := metricChanges([]fixture.Record{{Metric: map[string]any{"name": "x"}}, {}}, nil)
	if len(removed) != 1 || removed[0].Kind != "removed" {
		t.Errorf("removed = %+v", removed)
	}
	r := &Report{Pipelines: []Pipeline{{Name: "m", Status: StatusChanged, Signal: "metrics", Metrics: removed}}}
	if got := r.review("", "", "->"); len(got) != 1 || got[0].Text != "Metric removed in m: x" {
		t.Errorf("review = %+v", got)
	}
}

// A new condition no fixture record matches is a risk, and the footer counts it.
func TestUnmatchedConditions(t *testing.T) {
	cfg := `
processors:
  filter:
    error_mode: ignore
    logs:
      log_record: [%s]
service:
  pipelines:
    logs: {processors: [filter]}
    logs/other: {}
`
	fx := []fixture.Named{named(t, "l.json", logRecords(2, 2, ""))}
	fx[0].Volume = &fixture.Volume{Source: "record", RecordedAt: "2026-12-01"}
	base := load(t, strings.Replace(cfg, "%s", `'attributes["user.id"] == "u0"'`, 1))
	head := load(t, strings.Replace(cfg, "%s", `'attributes["user.id"] == "u0"', 'attributes["user.id"] == "nobody"'`, 1))
	rep, err := Compare(t.Context(), base, head, fx, Options{Registry: engine.Default(), Today: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	p := rep.Pipelines[0]
	if len(p.Unmatched) != 1 || p.Unmatched[0].Condition != `attributes["user.id"] == "nobody"` {
		t.Fatalf("unmatched = %+v", p.Unmatched)
	}
	if rep.Fixtures[0].Age == nil {
		t.Error("a recorded fixture has an age")
	}
	if !strings.Contains(rep.Text(), "1 new condition matches no record.") {
		t.Errorf("text:\n%s", rep.Text())
	}
	if conditions(t.Context(), base, "missing", fx, Options{Registry: engine.Default()}) != nil {
		t.Error("a missing pipeline has no conditions")
	}
	if sampled(base, "missing") != nil {
		t.Error("a missing pipeline samples nothing")
	}
}

// A pipeline failing a rule does not repeat the same item in the review.
func TestReviewDedup(t *testing.T) {
	rules, _ := ParseRules("errors-down>0%,removed")
	r := &Report{Pipelines: []Pipeline{
		{Name: "logs", Signal: "logs", Status: StatusChanged, Base: Side{Errors: 2}},
		{Name: "gone", Status: StatusRemoved, Base: Side{Records: 1}},
	}}
	r.Apply(rules)
	if len(r.Failed) != 2 || len(r.review("", "", "->")) != 0 {
		t.Errorf("failed = %v, review = %+v", r.Failed, r.review("", "", "->"))
	}
}

func TestAge(t *testing.T) {
	today := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if d, ok := (fixture.Named{Volume: &fixture.Volume{RecordedAt: "2026-12-01"}}).Age(today); !ok || d != 4 {
		t.Errorf("age = %d %v", d, ok)
	}
	if days(1) != "1 day old" {
		t.Error(days(1))
	}
}
