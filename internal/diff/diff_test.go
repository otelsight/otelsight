package diff

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"

	"github.com/otelsight/otelsight/internal/capture"
	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"

	"github.com/otelsight/otelsight/internal/version"
)

func errContains(err error, want string) bool {
	if want == "" {
		return err == nil
	}
	return err != nil && strings.Contains(err.Error(), want)
}

func write(tb testing.TB, dir, name, content string) string {
	tb.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		tb.Fatal(err)
	}
	return p
}

func load(tb testing.TB, yaml string) *config.Collector {
	tb.Helper()
	c, err := config.Load(tb.Context(), write(tb, tb.TempDir(), "c.yaml", yaml), nil)
	if err != nil {
		tb.Fatal(err)
	}
	return c
}

// logRecords builds n log records; record i has user.id u<i mod distinct>.
func logRecords(n, distinct int, extra string) string {
	var recs []string
	for i := range n {
		recs = append(recs, fmt.Sprintf(`{"timeUnixNano":"%d","body":{"stringValue":"r%d"},"attributes":[{"key":"user.id","value":{"stringValue":"u%d"}},{"key":"url.path","value":{"stringValue":"/p%d"}}%s]}`, i+1, i, i%distinct, i%2, extra))
	}
	return `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"scope":{"name":"s"},"logRecords":[` + strings.Join(recs, ",") + `]}]}]}`
}

func named(tb testing.TB, name, js string) fixture.Named {
	tb.Helper()
	ps, err := fixture.Parse([]byte(js))
	if err != nil {
		tb.Fatal(err)
	}
	return fixture.Named{Name: name, Signal: ps[0].Signal, Payloads: ps}
}

const baseYAML = `
processors:
  filter:
    logs:
      log_record: ['attributes["url.path"] == "/p0"']
service:
  pipelines:
    logs: {processors: [filter]}
    logs/gone: {}
    traces: {}
    profiles: {}
`

const headYAML = `
processors:
  filter:
    logs:
      log_record: ['attributes["url.path"] == "/p0" or attributes["url.path"] == "/p1"']
  transform:
    log_statements:
      - context: log
        statements: ['set(attributes["new"], "x")']
service:
  pipelines:
    logs: {processors: [filter]}
    logs/new: {processors: [transform]}
    traces: {}
`

func TestCompare(t *testing.T) {
	ctx := t.Context()
	base, head := load(t, baseYAML), load(t, headYAML)
	fx := []fixture.Named{named(t, "a.json", logRecords(10, 10, ""))}
	rep, err := Compare(ctx, base, head, fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, p := range rep.Pipelines {
		got += fmt.Sprintf("%s=%s %d->%d;", p.Name, p.Status, p.Base.Records, p.Head.Records)
	}
	want := "logs=changed 5->0;logs/gone=removed 10->0;logs/new=added 0->10;traces=skipped 0->0;"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if _, err = Compare(ctx, base, head, fx, Options{Registry: engine.Default(), Pipelines: []string{"logs/nope"}}); !errContains(err, `pipeline "logs/nope" is in neither config`) {
		t.Errorf("selection: %v", err)
	}
	rep, err = Compare(ctx, base, head, fx, Options{Registry: engine.Default(), Pipelines: []string{"logs"}})
	if err != nil || len(rep.Pipelines) != 1 {
		t.Errorf("selected: %v %v", rep, err)
	}
	bad := load(t, "processors:\n  spanmetrics: {}\nservice:\n  pipelines:\n    logs: {processors: [spanmetrics]}\n")
	if _, err := Compare(ctx, bad, head, fx, Options{Registry: engine.Default(), Pipelines: []string{"logs"}}); !errContains(err, "base: ") {
		t.Errorf("base error: %v", err)
	}
	if _, err := Compare(ctx, base, bad, fx, Options{Registry: engine.Default(), Pipelines: []string{"logs"}}); !errContains(err, "head: ") {
		t.Errorf("head error: %v", err)
	}
	failing := load(t, "processors:\n  filter:\n    error_mode: propagate\n    logs:\n      log_record: ['ParseJSON(body)[\"a\"] == 1']\nservice:\n  pipelines:\n    logs: {processors: [filter]}\n")
	if _, _, err := side(ctx, failing, "logs", fixture.Logs, fx, Options{Registry: engine.Default()}); !errContains(err, "pipeline logs, fixture a.json") {
		t.Errorf("run error: %v", err)
	}
}

func doc(t *testing.T, js string) *fixture.Doc {
	t.Helper()
	d, err := fixture.NewDoc(fixture.Logs, []byte(js))
	if err != nil {
		t.Fatal(err)
	}
	d = d.Normalize(fixture.Options{})
	return &d
}

func TestDocs(t *testing.T) {
	base := doc(t, logRecords(60, 20, ""))
	head := doc(t, logRecords(70, 70, `,{"key":"added","value":{"stringValue":"y"}}`))
	p := Docs("logs", 100, base, head, Cost{PerGB: 1, VolumeFactor: 1e6})
	if p.Status != StatusChanged || p.Changed != 60 || p.New != 10 || p.Dropped != 0 || len(p.Examples) != MaxExamples {
		t.Errorf("records: %+v", p)
	}
	if strings.Join(p.AttrsAdded["record"], ",") != "added" || len(p.AttrsRemoved) != 0 {
		t.Errorf("attrs: %v %v", p.AttrsAdded, p.AttrsRemoved)
	}
	if w := p.Warnings(); len(w) != 1 || w[0] != "user.id" {
		t.Errorf("warnings: %v (%+v)", w, p.Cardinality)
	}
	if p.Base.Cost == 0 || p.Head.Cost <= p.Base.Cost {
		t.Errorf("cost: %+v %+v", p.Base, p.Head)
	}
	small := Docs("logs", 1, doc(t, logRecords(4, 2, "")), doc(t, logRecords(4, 3, "")), Cost{})
	if len(small.Cardinality) != 1 || small.Cardinality[0].Warn || len(small.Warnings()) != 0 {
		t.Errorf("small growth: %+v", small.Cardinality)
	}
	same := Docs("logs", 1, base, base, Cost{})
	if same.Status != StatusUnchanged || same.Changed != 0 {
		t.Errorf("same: %+v", same)
	}
	dropped := Docs("logs", 1, doc(t, logRecords(3, 3, "")), doc(t, logRecords(2, 2, "")), Cost{})
	if dropped.Dropped != 1 || dropped.Status != StatusChanged {
		t.Errorf("dropped: %+v", dropped)
	}
	if r := Docs("x", 0, nil, head, Cost{}); r.Status != StatusAdded || r.Base.Records != 0 {
		t.Errorf("added: %+v", r)
	}
	if r := Docs("x", 0, base, nil, Cost{}); r.Status != StatusRemoved || len(r.AttrsRemoved["record"]) != 2 {
		t.Errorf("removed: %+v", r)
	}
	metrics := `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[{"name":"m","gauge":{"dataPoints":[{"asInt":"1","timeUnixNano":"1"}]}}]}]}]}`
	md, _ := fixture.NewDoc(fixture.Metrics, []byte(metrics))
	if r := Docs("metrics", 1, &md, &md, Cost{}); r.Status != StatusUnchanged || r.Base.Records != 1 {
		t.Errorf("metrics: %+v", r)
	}
}

func TestPct(t *testing.T) {
	if Pct(0, 0) != 0 || !math.IsInf(Pct(0, 1), 1) || Pct(10, 5) != -50 {
		t.Error("Pct")
	}
}

func TestCost(t *testing.T) {
	if (Cost{}).Enabled() || (Cost{}).Monthly(1e9) != 0 {
		t.Error("disabled cost")
	}
	if got := (Cost{PerGB: 2, VolumeFactor: 10}).Monthly(1e8); got != 2 {
		t.Errorf("Monthly = %v", got)
	}
	measured := &fixture.Volume{WindowSeconds: fixture.Month.Seconds(), RecordsReceived: 50, RecordsKept: 5} // factor 10
	auto := Cost{PerGB: 2}
	for _, tc := range []struct {
		c    Cost
		v    *fixture.Volume
		want float64
	}{
		{auto, nil, 0.2},                                 // 1x
		{auto, measured, 2},                              // measured 10x
		{auto, &fixture.Volume{}, 0.2},                   // unknown volume: 1x
		{Cost{PerGB: 2, VolumeFactor: 3}, measured, 0.6}, // explicit wins
	} {
		if got := tc.c.monthlyBytes(1e8, fixture.Logs, tc.v) / 1e9 * tc.c.PerGB; math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("monthly cost(%+v, %+v) = %v, want %v", tc.c, tc.v, got, tc.want)
		}
	}
	none, one := fixture.Named{}, fixture.Named{Volume: measured}
	for _, tc := range []struct {
		c    Cost
		fx   []fixture.Named
		want string
	}{
		{auto, []fixture.Named{none}, "1x the fixture volume"},
		{auto, []fixture.Named{one, one}, "the traffic volume otelsight record measured"},
		{auto, []fixture.Named{one, none}, "the volume otelsight record measured where recorded, 1x the fixture elsewhere"},
		{Cost{PerGB: 1, VolumeFactor: 43200}, []fixture.Named{one}, "43,200x the fixture volume"},
		{Cost{PerGB: 1, VolumeFactor: 2, MonthlyInput: 5e13}, []fixture.Named{one}, "2x the fixture volume"},       // explicit wins
		{Cost{PerGB: 1, MonthlyInput: 5e13}, []fixture.Named{none}, "1x the fixture volume"},                       // no input bytes
		{Cost{PerGB: 1, MonthlyInput: 5e13}, []fixture.Named{one}, "the traffic volume otelsight record measured"}, // no input bytes
	} {
		if got := tc.c.withBasis(tc.fx).basis(); got != tc.want {
			t.Errorf("basis = %q, want %q", got, tc.want)
		}
	}
	// --monthly-input: the fixtures stand for that traffic.
	f := named(t, "f.json", logRecords(3, 3, ""))
	fx := []fixture.Named{f, f}
	ds, _ := fixture.DecodeAll(f.Payloads)
	in := float64(2 * ds[0].ProtoSize())
	c := Cost{PerGB: 0.3, MonthlyInput: 5e13}.withBasis(fx)
	if c.basis() != "50.0 TB of OTLP input a month" || math.Abs(c.VolumeFactor-5e13/in) > 1e-6 {
		t.Errorf("monthly input: %+v %q", c, c.basis())
	}
	if got := c.Monthly(int(in)); math.Abs(got-50000*0.3) > 1e-6 {
		t.Errorf("all input as output = %v, want $15,000", got)
	}
	for v, want := range map[float64]string{0.07: "$0.07", 999.994: "$999.99", 1000: "$1,000", 4813.4: "$4,813", -5326.6: "-$5,327"} {
		if got := money(v); got != want {
			t.Errorf("money(%v) = %q, want %q", v, got, want)
		}
	}
	for v, want := range map[float64]string{50: "$50", 0.5: "$0.5", 1000: "$1,000", 1500.5: "$1500.5"} {
		if got := threshold(v); got != want {
			t.Errorf("threshold(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestCompareMeasuredVolume(t *testing.T) {
	ctx := t.Context()
	c := load(t, "service:\n  pipelines:\n    logs: {}\n")
	f := named(t, "a.json", logRecords(10, 10, ""))
	f.Volume = &fixture.Volume{WindowSeconds: fixture.Month.Seconds(), RecordsReceived: 1000, RecordsKept: 10} // 100x
	plain := named(t, "b.json", logRecords(10, 10, ""))
	rep, err := Compare(ctx, c, c, []fixture.Named{f}, Options{Registry: engine.Default(), Cost: Cost{PerGB: 1}})
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := Compare(ctx, c, c, []fixture.Named{plain}, Options{Registry: engine.Default(), Cost: Cost{PerGB: 1}})
	got, one := rep.Pipelines[0].Head.Cost, ref.Pipelines[0].Head.Cost
	if math.Abs(got-100*one) > 1e-12 || rep.Cost.Basis == "" || ref.Cost.Basis != "" {
		t.Errorf("measured %v, 1x %v, basis %q / %q", got, one, rep.Cost.Basis, ref.Cost.Basis)
	}
	if md := rep.Markdown(); !strings.Contains(md, "at $1.00 per GB of OTLP output and the traffic volume otelsight record measured") {
		t.Errorf("markdown:\n%s", md)
	}
}

func TestParseRules(t *testing.T) {
	rules, err := ParseRules("drop>30%, cardinality,,attrs-removed,attrs-added,changed,added,removed,grow>1.5%,bytes>0%,bytes-down>5%,cost>10%,cost-down>$20,cost-up>$100")
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, r := range rules {
		got += fmt.Sprintf("%s:%g:%v ", r.Name, r.Threshold, r.Dollars)
	}
	want := "drop:30:false cardinality:0:false attrs-removed:0:false attrs-added:0:false changed:0:false added:0:false removed:0:false grow:1.5:false bytes-up:0:false bytes-down:5:false cost-up:10:false cost-down:20:true cost-up:100:true "
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	for _, bad := range []string{"bogus", "drop>30", "drop>x%", "drop>-1%", "nope>1%", "drop>$5", "cardinality>1%", "cost-up", "cost-up>$x", "drop>NaN%", "drop>Inf%", "cost-up>$Inf"} {
		if _, err := ParseRules(bad); err == nil {
			t.Errorf("ParseRules(%q) accepted", bad)
		}
	}
	if h := RuleHelp(); !strings.Contains(h, "cost-down>N% or cost-down>$N") || !strings.Contains(h, "bytes-down>N%") || !strings.Contains(h, "removed ") {
		t.Errorf("RuleHelp:\n%s", h)
	}
}

func TestViolations(t *testing.T) {
	rules, _ := ParseRules("drop>30%,grow>10%,bytes-up>10%,bytes-down>10%,cost-up>10%,cost-down>10%,cost-up>$0.5,cost-down>$0.2,cardinality,attrs-removed,attrs-added,changed,added,removed")
	rep := &Report{Pipelines: []Pipeline{
		{
			Name: "down", Status: StatusChanged, Base: Side{Records: 10, Bytes: 100, Cost: 1}, Head: Side{Records: 5, Bytes: 50, Cost: 0.5},
			AttrsRemoved: map[string][]string{"record": {"a"}},
		},
		{
			Name: "up", Status: StatusChanged, Base: Side{Records: 10, Bytes: 100, Cost: 1}, Head: Side{Records: 20, Bytes: 200, Cost: 2},
			AttrsAdded: map[string][]string{"resource": {"b"}}, Changed: 2, Cardinality: []KeyCount{{Key: "user.id", Warn: true}},
		},
		{Name: "fromzero", Status: StatusChanged, Head: Side{Records: 3}},
		{
			Name: "gone", Status: StatusRemoved, Base: Side{Records: 10},
			AttrsRemoved: map[string][]string{"record": {"a"}},
		},
		{
			Name: "new", Status: StatusAdded, Head: Side{Records: 10, Bytes: 10, Cost: 1},
			AttrsAdded: map[string][]string{"record": {"b"}}, Cardinality: []KeyCount{{Key: "user.id", Warn: true}},
		},
		{Name: "skip", Status: StatusSkipped},
	}}
	got := strings.Join(rep.Violations(rules), "\n")
	want := strings.Join([]string{
		"down: records out fell 50.0% (more than 30%)",
		"down: output bytes fell 50.0% (more than 10%)",
		"down: monthly cost fell 50.0% (more than 10%)",
		"down: monthly cost fell by $0.50 a month (more than $0.2)",
		"down: attributes removed: record: a",
		"up: records out grew 100.0% (more than 10%)",
		"up: output bytes grew 100.0% (more than 10%)",
		"up: monthly cost grew 100.0% (more than 10%)",
		"up: monthly cost grew by $1.00 a month (more than $0.5)",
		"up: cardinality warning on user.id",
		"up: attributes added: resource: b",
		"up: 2 records changed",
		"fromzero: records out grew from zero (more than 10%)",
		"gone: pipeline removed",
		"new: cardinality warning on user.id",
		"new: pipeline added",
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestOneSidedRules: a pipeline that exists on one side only has every key
// added (or removed): the attribute rules leave it to added and removed. A
// new pipeline's cardinality counts from zero: it fails the rule, and the
// review says why.
func TestOneSidedRules(t *testing.T) {
	head := doc(t, logRecords(70, 70, ""))
	rules, _ := ParseRules("cardinality,attrs-added,attrs-removed")
	for name, want := range map[string]string{
		"logs/new":  "logs/new: cardinality warning on user.id",
		"logs/gone": "",
	} {
		p := Docs(name, 70, nil, head, Cost{})
		if name == "logs/gone" {
			p = Docs(name, 70, head, nil, Cost{})
		}
		if len(p.AttrsAdded)+len(p.AttrsRemoved) == 0 {
			t.Fatalf("%s: no attributes: %+v", name, p)
		}
		rep := &Report{Pipelines: []Pipeline{p}}
		if v := strings.Join(rep.Violations(rules), "\n"); v != want {
			t.Errorf("%s: %q, want %q", name, v, want)
		}
	}
	rep := &Report{Pipelines: []Pipeline{Docs("logs/new", 70, nil, head, Cost{})}}
	if got := rep.Markdown(); !strings.Contains(got, "**High cardinality** in `logs/new`: `user.id` (record) went from 0 to 70 distinct values") {
		t.Errorf("no cardinality finding for a new pipeline:\n%s", got)
	}
}

func sampleReport() *Report {
	return &Report{Title: "otelsight diff", Cost: Cost{PerGB: 0.3, VolumeFactor: 1000}, Pipelines: []Pipeline{
		{
			Name: "logs/app", Status: StatusChanged, RecordsIn: 28, Base: Side{Records: 14, Bytes: 3000, Cost: 1}, Head: Side{Records: 2, Bytes: 500, Cost: 0.2},
			AttrsRemoved: map[string][]string{"record": {"user.email", "order.id"}}, AttrsAdded: map[string][]string{"resource": {"team"}},
			Cardinality: []KeyCount{{Level: "record", Key: "user.id", Base: 10, Head: 90, Warn: true}, {Level: "record", Key: "k", Base: 2, Head: 3}},
			Changed:     1, Dropped: 12, Examples: []Change{{Base: `{"a":1}`, Head: `{"a":2}`}},
		},
		{Name: "traces", Status: StatusUnchanged, RecordsIn: 3, Base: Side{Records: 3, Bytes: 10}, Head: Side{Records: 3, Bytes: 10}},
		{Name: "logs/new", Status: StatusAdded, RecordsIn: 1, Head: Side{Records: 1, Bytes: 5}},
		{Name: "metrics", Status: StatusSkipped},
		{Name: "up", Status: StatusChanged, Base: Side{Records: 1, Bytes: 1, Cost: 1}, Head: Side{Records: 1, Bytes: 1, Cost: 2}},
	}}
}

func TestText(t *testing.T) {
	got := sampleReport().Text()
	for _, want := range []string{
		"logs/app: changed (28 records in)",
		"  records out    14 -> 2 (-85.7%)",
		"  cost/month     $1.00 -> $0.20 (-80.0%)\n  cost change    -$0.80 a month\n",
		"  attrs removed  record: user.email, order.id",
		"  attrs added    resource: team",
		"  distinct       record user.id: 10 -> 90  WARNING: cardinality",
		"  distinct       record k: 2 -> 3\n",
		"    changed:\n      base {\"a\":1}\n      head {\"a\":2}",
		"traces: unchanged (3 records in)\n  records out    3 -> 3\n  bytes          10 -> 10\n  cost/month     $0.00 -> $0.00\n",
		"logs/new: pipeline added in head (1 records in)\n  records out    0 -> 1 (new)",
		"metrics: skipped, no fixture of its signal",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	plain := sampleReport()
	plain.Cost = Cost{}
	if strings.Contains(plain.Text(), "cost/month") {
		t.Error("cost shown without a price")
	}
}

func TestMarkdown(t *testing.T) {
	rep := sampleReport()
	rep.Pipelines = append(rep.Pipelines,
		Pipeline{Name: "logs/old", Status: StatusRemoved, RecordsIn: 4, Base: Side{Records: 2, Bytes: 2_500_000, Cost: 0.5}},
		Pipeline{Name: "logs/same", Status: StatusChanged, RecordsIn: 1, Base: Side{Records: 1, Bytes: 10}, Head: Side{Records: 1, Bytes: 12}})
	rules, _ := ParseRules("drop>50%")
	if !rep.Apply(rules) || len(rep.Failed) != 1 {
		t.Fatalf("Apply: %v", rep.Failed)
	}
	got := rep.Markdown()
	for _, want := range []string{
		"<!-- otelsight-diff -->\n### " + logo + " otelsight diff\n\n",
		":chart_with_downwards_trend: **Monthly estimate down $0.30** ($2.50 → $2.20)<br>\n5 of 6 pipelines changed. Records out: 21 → 8 (-62%).",
		"> [!WARNING]\n> **1 fail-on rule triggered**\n> - logs/app: records out fell 85.7% (more than 50%)\n",
		"| Pipeline | Records out | Output size | Monthly cost |\n|---|--:|--:|--:|\n",
		"| logs/app | 14 → 2 (-86%) | 3.0 kB → 500 B (-83%) | $1.00 → $0.20 (-$0.80) |",
		"| traces | 3 | 10 B | $0.00 |",
		"| :new: logs/new | 1 | 5 B | $0.00 |",
		"| metrics | no fixtures |  |  |",
		"| :wastebasket: logs/old | removed (was 2) | removed (was 2.5 MB) | -$0.50 |",
		"> [!IMPORTANT]\n> **Review before merging**\n" +
			"> - **Pipeline removed**: `logs/old` no longer exports its 2 records\n" +
			"> - **High cardinality** in `logs/app`: `user.id` (record) went from 10 to 90 distinct values\n" +
			"> - **Attributes removed** in `logs/app`: record `user.email`, `order.id`\n",
		"<sub>Simulated: Receivers and exporters are not run: this shows what the pipelines output, not that it is delivered.</sub>",
		"<details><summary><b>logs/app</b>: 12 records dropped, 1 record changed, 2 attributes removed, 1 attribute added</summary>",
		"- **Records out:** 14 → 2 (-86%), from 28 in",
		"<sub>Monthly cost at $0.30 per GB of OTLP output and 1,000x the fixture volume.</sub>",
		"- **Monthly cost:** $1.00 → $0.20 (-80%)\n",
		"- **Attributes removed:**\n  - record: `user.email`, `order.id`\n- **Attributes added:**\n  - resource: `team`\n",
		"**Changed records** (before, after):\n\n```diff\n- {\"a\":1}\n+ {\"a\":2}\n```",
		"<details><summary><b>logs/new</b>: new pipeline, 1 record out</summary>\n\n- **Records out:** 1, from 1 in\n- **Output size:** 5 B\n- **Monthly cost:** $0.00\n",
		"<details><summary><b>logs/old</b>: pipeline removed, it had 2 records out</summary>",
		"<details><summary><b>logs/same</b>: output changed</summary>",
		"<sub>otelsight dev on Collector " + version.Collector + ". This comment is updated on every push.</sub>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "<summary><b>traces") || strings.Contains(got, "<summary><b>metrics") {
		t.Error("details for unchanged or skipped pipelines")
	}
	plain := sampleReport()
	plain.Cost = Cost{}
	md := plain.Markdown()
	if strings.Contains(md, "estimate") || strings.Contains(md, "WARNING") || !strings.Contains(md, "| metrics | no fixtures |  |\n") ||
		!strings.Contains(md, "**3 of 4 pipelines changed**. Records out") || strings.Contains(md, "Monthly cost") {
		t.Errorf("markdown without cost:\n%s", md)
	}
	one := &Report{Title: "otelsight diff", Cost: Cost{PerGB: 1, VolumeFactor: 1.5}, Pipelines: []Pipeline{{Name: "a", Status: StatusUnchanged, Base: Side{Records: 2, Cost: 2}, Head: Side{Records: 2, Cost: 2}}}}
	if md := one.Markdown(); !strings.Contains(md, "**Monthly estimate unchanged** at $2.00<br>\nNo output changes in 1 pipeline. Records out: 2.") {
		t.Errorf("flat:\n%s", md)
	}
	one.Pipelines[0].Status = StatusChanged
	one.Pipelines[0].Head.Cost = 3
	if md := one.Markdown(); !strings.Contains(md, "at $1.00 per GB of OTLP output and 1.5x the fixture volume") || !strings.Contains(md, "Monthly estimate up $1.00") {
		t.Errorf("up:\n%s", md)
	}
	if (&Report{Title: "otelsight upgrade"}).Marker() != "<!-- otelsight-upgrade -->" {
		t.Error("marker")
	}
	if js, err := rep.JSON(); err != nil || !strings.Contains(js, `"pipeline": "logs/app"`) || !strings.Contains(js, `"failed_rules"`) {
		t.Errorf("json: %v", err)
	}
	// A value JSON cannot hold is an error, not an empty report.
	nan := &Report{Pipelines: []Pipeline{{Name: "logs/app", Head: Side{Cost: math.NaN()}}}}
	if js, err := nan.JSON(); err == nil || js != "" {
		t.Errorf("NaN cost: %q %v", js, err)
	}
}

func TestTimes(t *testing.T) {
	if times(1e16) != "1e+16x" || times(2) != "2x" || times(43200) != "43,200x" {
		t.Errorf("times: %s %s %s", times(1e16), times(2), times(43200))
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestBaseConfig(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	sub := filepath.Join(repo, "deploy")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := write(t, sub, "collector.yaml", "base: true\n")
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-q", "-m", "base")
	write(t, sub, "collector.yaml", "head: true\n")

	p, cleanup, err := BaseConfig(ctx, "HEAD", cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "base: true\n" || filepath.Dir(filepath.Dir(p)) != sub || filepath.Base(p) != "collector.yaml" {
		t.Errorf("base config %s = %q", p, b)
	}
	cleanup()
	if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
		t.Error("cleanup left the directory")
	}

	if _, _, err := BaseConfig(ctx, "nope", cfg); !errContains(err, "git ls-tree -z nope -- deploy/collector.yaml") {
		t.Errorf("bad ref: %v", err)
	}
	if _, _, err := BaseConfig(ctx, "HEAD", filepath.Join(sub, "missing.yaml")); !errors.Is(err, ErrNotInBase) {
		t.Errorf("missing file: %v", err)
	}
	added := write(t, sub, "added.yaml", "new: true\n")
	if _, _, err := BaseConfig(ctx, "HEAD", added); !errors.Is(err, ErrNotInBase) {
		t.Errorf("config new in head: %v", err)
	}
	if _, _, err := BaseConfig(ctx, "HEAD", filepath.Join(t.TempDir(), "c.yaml")); !errContains(err, "git rev-parse") {
		t.Errorf("outside a repo: %v", err)
	}
	t.Run("no git", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, _, err := BaseConfig(ctx, "HEAD", cfg); !errContains(err, "git is not installed") {
			t.Errorf("without git: %v", err)
		}
	})

	boom := errors.New("boom")
	reset := func() {
		absPath, evalSymlinks, relPath, createTemp, mkdirTemp, writeFile = filepath.Abs, filepath.EvalSymlinks, filepath.Rel, os.CreateTemp, os.MkdirTemp, os.WriteFile //nolint:usetesting // resets the seam to the real function
	}
	defer reset()
	for _, tc := range []struct {
		name string
		set  func()
	}{
		{"abs", func() { absPath = func(string) (string, error) { return "", boom } }},
		{"root symlinks", func() { evalSymlinks = func(string) (string, error) { return "", boom } }},
		{"dir symlinks", func() {
			n := 0
			evalSymlinks = func(p string) (string, error) {
				n++
				if n == 1 {
					return filepath.EvalSymlinks(p)
				}
				return "", boom
			}
		}},
		{"rel", func() { relPath = func(string, string) (string, error) { return "", boom } }},
		{"tempdir", func() { mkdirTemp = func(string, string) (string, error) { return "", boom } }},
		{"write", func() { writeFile = func(string, []byte, os.FileMode) error { return boom } }},
	} {
		reset()
		tc.set()
		if _, _, err := BaseConfig(ctx, "HEAD", cfg); !errors.Is(err, boom) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	reset()
	entries, _ := os.ReadDir(sub)
	if len(entries) != 2 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

// TestIsUntracked: a git error is returned, not read as untracked.
func TestIsUntracked(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "x.yaml", "x: 1\n")
	if _, err := isUntracked(t.Context(), dir, "x.yaml", filepath.Join(dir, "x.yaml")); !errContains(err, "git --literal-pathspecs ls-files") {
		t.Errorf("outside a repository: %v", err)
	}
	if untracked, err := isUntracked(t.Context(), dir, "none.yaml", filepath.Join(dir, "none.yaml")); untracked || err != nil {
		t.Errorf("missing file: %v, %v", untracked, err)
	}
}

// TestBaseConfigAtRef: the base side follows symlinks and includes as the
// ref had them, not as the checkout has them.
func TestBaseConfigAtRef(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	t.Chdir(repo)
	write(t, repo, "a.yaml", "which: a\n")
	write(t, repo, "b.yaml", "which: b\n")
	write(t, repo, "procs.yaml", "procs: base\n")
	write(t, repo, "nested.yaml", "inner: ${file:procs.yaml}\n")
	write(t, repo, "main.yaml", "p: ${file:procs.yaml}\nn: ${file:nested.yaml}\nagain: ${file:procs.yaml}\nhome: ${file:/otelsight-none/x.yaml}\n")
	if err := os.MkdirAll(filepath.Join(repo, "gone"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "gone/x.yaml", "x: base\n")
	write(t, repo, "uses-gone.yaml", "g: ${file:gone/x.yaml}\n")
	write(t, repo, "uses-missing.yaml", "m: ${file:never.yaml}\n")
	write(t, repo, "loop1.yaml", "l: ${file:loop2.yaml}\n")
	write(t, repo, "loop2.yaml", "l: ${file:loop1.yaml}\n")
	// An ignored secret is never at any ref: it is read from the working tree.
	write(t, repo, ".gitignore", "secrets/\n")
	if err := os.MkdirAll(filepath.Join(repo, "secrets"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "secrets/token", "token: from-the-working-tree\n")
	write(t, repo, "uses-secret.yaml", "s: ${file:secrets/token}\n")
	write(t, repo, "uses-added.yaml", "a: ${file:added.yaml}\n")
	for name, target := range map[string]string{"collector.yaml": "a.yaml", "chain.yaml": "collector.yaml", "out.yaml": "../x.yaml", "self.yaml": "self.yaml"} {
		if err := os.Symlink(target, filepath.Join(repo, name)); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, repo, "add", ".")
	// A submodule entry whose commit is not in this repository: listed, but not readable.
	gitRun(t, repo, "update-index", "--add", "--cacheinfo", "160000,0123456789abcdef0123456789abcdef01234567,module.yaml")
	gitRun(t, repo, "commit", "-q", "-m", "base")
	// Head: the link moves to an unchanged b.yaml, an include changes, a directory goes.
	if err := os.Remove(filepath.Join(repo, "collector.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b.yaml", filepath.Join(repo, "collector.yaml")); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "procs.yaml", "procs: head\n")
	if err := os.RemoveAll(filepath.Join(repo, "gone")); err != nil {
		t.Fatal(err)
	}
	// Tracked now but not at the ref: still an error.
	write(t, repo, "added.yaml", "added: head\n")
	gitRun(t, repo, "add", "added.yaml")

	read := func(name string) string {
		t.Helper()
		p, cleanup, err := BaseConfig(ctx, "HEAD", name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		defer cleanup()
		b, _ := os.ReadFile(p)
		out := string(b)
		for _, m := range fileRef.FindAllStringSubmatch(out, -1) {
			inc, err := os.ReadFile(m[1])
			if err != nil {
				out = strings.Replace(out, m[0], "<"+m[1]+">", 1)
				continue
			}
			out = strings.Replace(out, m[0], strings.TrimSpace(string(inc)), 1)
		}
		return out
	}
	if got := read("collector.yaml"); got != "which: a\n" {
		t.Errorf("symlink at base = %q, want a.yaml's content", got)
	}
	if got := read("chain.yaml"); got != "which: a\n" {
		t.Errorf("chained symlink = %q", got)
	}
	got := read("main.yaml")
	for _, want := range []string{"p: procs: base", "again: procs: base", "home: </otelsight-none/x.yaml>"} {
		if !strings.Contains(got, want) {
			t.Errorf("main.yaml at base lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "n: inner: ${file:") {
		t.Errorf("nested include not rewritten:\n%s", got)
	}
	if got := read("uses-secret.yaml"); got != "s: token: from-the-working-tree\n" {
		t.Errorf("untracked include = %q, want the working tree's file", got)
	}
	if got := read("uses-gone.yaml"); got != "g: x: base\n" {
		t.Errorf("include in a directory gone from head = %q", got)
	}
	for name, want := range map[string]string{
		"out.yaml":          "out.yaml at HEAD is a symlink out of the repository (../x.yaml)",
		"self.yaml":         "more than 40 symlinks",
		"uses-missing.yaml": "include never.yaml: never.yaml does not exist at the ref HEAD",
		"uses-added.yaml":   "include added.yaml: added.yaml does not exist at the ref HEAD",
		"loop1.yaml":        "includes nest more than 10 deep",
		"module.yaml":       "git show HEAD:module.yaml",
	} {
		if _, _, err := BaseConfig(ctx, "HEAD", name); !errContains(err, want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}

	boom := errors.New("boom")
	reset := func() {
		absPath, relPath, createTemp, writeFile = filepath.Abs, filepath.Rel, os.CreateTemp, os.WriteFile
	}
	defer reset()
	for _, tc := range []struct {
		name string
		set  func()
	}{
		{"abs", func() {
			n := 0
			absPath = func(p string) (string, error) {
				n++
				if n == 1 {
					return filepath.Abs(p)
				}
				return "", boom
			}
		}},
		{"rel", func() {
			n := 0
			relPath = func(a, b string) (string, error) {
				n++
				if n == 1 {
					return filepath.Rel(a, b)
				}
				return "", boom
			}
		}},
		{"create", func() { createTemp = func(string, string) (*os.File, error) { return nil, boom } }},
		{"write", func() {
			writeFile = func(string, []byte, os.FileMode) error { return boom }
		}},
	} {
		reset()
		tc.set()
		if _, _, err := BaseConfig(ctx, "HEAD", "main.yaml"); !errors.Is(err, boom) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestNotes(t *testing.T) {
	r := &Report{Title: "otelsight diff", Notes: []string{"the config targets Collector v0.150.0"}}
	if md := r.Markdown(); !strings.Contains(md, "> [!NOTE]\n> the config targets Collector v0.150.0\n") {
		t.Errorf("markdown:\n%s", md)
	}
	if txt := r.Text(); !strings.Contains(txt, "note: the config targets Collector v0.150.0\n") {
		t.Errorf("text:\n%s", txt)
	}
}

func TestExporterPricing(t *testing.T) {
	ctx := t.Context()
	base := load(t, `
connectors: {forward: {}}
exporters: {otlp_grpc: {endpoint: "x:4317"}, awss3/archive: {}}
service:
  pipelines:
    logs: {exporters: [otlp_grpc]}
    logs/fanout: {exporters: [forward]}
    logs/after: {receivers: [forward], exporters: [otlp_grpc, awss3/archive]}
`)
	head := load(t, `
exporters: {otlp_grpc: {endpoint: "x:4317"}, awss3/archive: {}}
service:
  pipelines:
    logs: {exporters: [otlp_grpc, awss3/archive]}
`)
	fx := []fixture.Named{named(t, "a.json", logRecords(4, 4, ""))}
	opts := Options{Registry: engine.Default(), Cost: Cost{PerGB: 1, VolumeFactor: 1e6, Exporters: map[string]Price{"awss3": {Ingest: Flat(0.25)}}}}
	rep, err := Compare(ctx, base, head, fx, opts)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Pipeline{}
	for _, p := range rep.Pipelines {
		byName[p.Name] = p
	}
	logs := byName["logs"]
	if logs.Status != StatusChanged || strings.Join(logs.Head.Exporters, ",") != "awss3/archive,otlp_grpc" || math.Abs(logs.Head.Cost-1.25*logs.Base.Cost) > 1e-9 {
		t.Errorf("logs: %+v", logs)
	}
	if f := byName["logs/fanout"]; f.Base.Cost != 0 || f.Base.Exporters != nil {
		t.Errorf("a pipeline that only feeds a connector costs nothing itself: %+v", f.Base)
	}
	md, txt := rep.Markdown(), rep.Text()
	if !strings.Contains(md, "- **Exported by:** `otlp_grpc` → `awss3/archive`, `otlp_grpc`\n") || !strings.Contains(txt, "  exporters      otlp_grpc -> awss3/archive, otlp_grpc\n") {
		t.Errorf("exporters line:\n%s\n%s", md, txt)
	}
	// An exporter's ID wins over its type, then PerGB; connectors ship nothing.
	c := Cost{PerGB: 1, Exporters: map[string]Price{"awss3": {Ingest: Flat(0.25)}, "awss3/archive": {Ingest: Flat(0.5)}}}
	p, _ := head.Pipeline("logs")
	ids := shippers(head, p)
	if len(ids) != 2 || c.price(ids[0]).Ingest[0].Price != 0.5 || c.price(ids[1]).Ingest[0].Price != 1 {
		t.Errorf("shippers %v, prices %+v %+v", ids, c.price(ids[0]), c.price(ids[1]))
	}
	if typ := (Cost{Exporters: c.Exporters}).price(component.MustNewID("awss3")); typ.Ingest[0].Price != 0.25 {
		t.Errorf("by type: %+v", typ)
	}
	if fan, _ := base.Pipeline("logs/fanout"); shippers(base, fan) != nil {
		t.Error("a connector is not a shipper")
	}
}

func TestExportersLine(t *testing.T) {
	one, two := []string{"a"}, []string{"a", "b"}
	for _, tc := range []struct {
		status   string
		base, hd []string
		want     string
	}{
		{StatusAdded, nil, two, "`a`, `b`, each copy priced"},
		{StatusAdded, nil, one, ""},
		{StatusRemoved, two, nil, ""},
		{StatusChanged, one, two, "`a` → `a`, `b`"},
		{StatusChanged, one, nil, "`a` → none"},
		{StatusUnchanged, two, two, "`a`, `b`, each copy priced"},
		{StatusUnchanged, one, one, ""},
	} {
		p := Pipeline{Status: tc.status, Base: Side{Exporters: tc.base}, Head: Side{Exporters: tc.hd}}
		if got := exportersLine(p, "`"); got != tc.want {
			t.Errorf("%s %v %v = %q, want %q", tc.status, tc.base, tc.hd, got, tc.want)
		}
	}
}

func TestSeries(t *testing.T) {
	ctx := t.Context()
	points := func(n int) string {
		var dps []string
		for i := range n {
			dps = append(dps, fmt.Sprintf(`{"asInt":"1","timeUnixNano":"%d","attributes":[{"key":"route","value":{"stringValue":"/r%d"}}]}`, i+1, i))
		}
		return `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{"name":"s"},"metrics":[{"name":"requests","sum":{"aggregationTemporality":2,"isMonotonic":true,"dataPoints":[` + strings.Join(dps, ",") + `]}}]}]}]}`
	}
	base := load(t, `
processors:
  transform:
    metric_statements:
      - context: datapoint
        statements: ['delete_key(attributes, "route")']
service:
  pipelines:
    metrics: {processors: [transform]}
`)
	head := load(t, "service: {pipelines: {metrics: {}}}\n")
	fx := []fixture.Named{named(t, "m.json", points(40))}
	rep, err := Compare(ctx, base, head, fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	p := rep.Pipelines[0]
	if p.Base.Series != 1 || p.Head.Series != 40 {
		t.Fatalf("series = %d -> %d", p.Base.Series, p.Head.Series)
	}
	if !strings.Contains(rep.Markdown(), "- **Series out:** 1 → 40 (+3900%)\n") || !strings.Contains(rep.Text(), "  series         1 -> 40 (+3900.0%)\n") {
		t.Errorf("series lines:\n%s\n%s", rep.Markdown(), rep.Text())
	}
	rules, _ := ParseRules("series-up>100%,series-down>10%")
	if got := rep.Violations(rules); len(got) != 1 || got[0] != "metrics: metric series out grew 3900.0% (more than 100%)" {
		t.Errorf("violations = %v", got)
	}
	hd, _, err := side(ctx, head, "metrics", fixture.Metrics, fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	added := Docs("metrics/new", 40, nil, hd, Cost{})
	if !strings.Contains((&Report{Pipelines: []Pipeline{added}}).Markdown(), "- **Series out:** 40\n") {
		t.Error("added pipeline series")
	}
	down := Pipeline{Name: "m", Status: StatusChanged, Base: Side{Series: 40}, Head: Side{Series: 1}}
	if got := (&Report{Pipelines: []Pipeline{down}}).Violations(rules); len(got) != 1 || !strings.Contains(got[0], "metric series out fell") {
		t.Errorf("down = %v", got)
	}
}

func TestMonthlyInputBySignal(t *testing.T) {
	logs := named(t, "l.json", logRecords(3, 3, ""))
	traces := named(t, "t.json", `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"GET"}]}]}]}`)
	size := func(f fixture.Named) float64 {
		ds, _ := fixture.DecodeAll(f.Payloads)
		return float64(ds[0].ProtoSize())
	}
	c := Cost{PerGB: 1, MonthlyInputBy: map[string]float64{"logs": 4e13, "metrics": 1e12}}.withBasis([]fixture.Named{logs, traces})
	if c.basis() != "40.0 TB of OTLP logs received a month (traces: the measured volume, else 1x the fixtures)" {
		t.Errorf("basis = %q", c.basis())
	}
	if got := c.monthlyBytes(int(size(logs)), fixture.Logs, nil) / 1e9; math.Abs(got-40000) > 1e-6 {
		t.Errorf("logs: %v, want $40,000 (all input out at $1/GB)", got)
	}
	if got := c.monthlyBytes(1e9, fixture.Traces, nil) / 1e9; got != 1 {
		t.Errorf("traces fall back to 1x: %v", got)
	}
	both := Cost{PerGB: 1, MonthlyInputBy: map[string]float64{"logs": 4e13, "traces": 5e12}}.withBasis([]fixture.Named{logs, traces})
	if both.basis() != "40.0 TB of OTLP logs and 5.0 TB of OTLP traces received a month" || math.Abs(both.SignalFactors["traces"]-5e12/size(traces)) > 1e-6 {
		t.Errorf("both: %q %v", both.basis(), both.SignalFactors)
	}
	// No fixture of a signal with a volume: as if no volume were given.
	none := Cost{PerGB: 1, MonthlyInputBy: map[string]float64{"metrics": 1e12}}.withBasis([]fixture.Named{logs})
	if none.SignalFactors != nil || none.basis() != "1x the fixture volume" {
		t.Errorf("none: %+v %q", none, none.basis())
	}
	if got := joinAnd([]string{"a", "b", "c"}); got != "a, b and c" {
		t.Errorf("joinAnd = %q", got)
	}
}

func TestReview(t *testing.T) {
	r := &Report{
		Simulated: []string{"memory_limiter passed through", "spanmetrics on a fake clock"},
		Pipelines: []Pipeline{
			{Name: "traces", Signal: "traces", Status: StatusChanged, Base: Side{Records: 5, Errors: 3}, Head: Side{Records: 5}},
			{
				Name: "logs", Status: StatusChanged, Base: Side{Records: 5, Errors: 1}, Head: Side{Records: 5},
				PII: []Exposure{{Rule: "default:email", Base: 0, Head: 5}},
			},
			{Name: "metrics", Signal: "metrics", Status: StatusChanged, Base: Side{Records: 4, Series: 4, Errors: 2}, Head: Side{Records: 40, Series: 40}},
			{Name: "metrics/gone", Status: StatusRemoved, Base: Side{Records: 1, Series: 1}},
			{Name: "logs/none", Status: StatusSkipped},
		},
	}
	got := r.Markdown()
	for _, want := range []string{
		"> - **Errors lost** in `traces`: error spans 3 → 0\n",
		"> - **Errors lost** in `logs`: error logs 1 → 0\n",
		"> - **Errors lost** in `metrics`: error data points 2 → 0\n",
		"> - **Personal data exposed** in `logs`: `email` values out 0 → 5\n",
		"| Pipeline | Records out | Output size | Series out |",
		"| traces | 5 | 0 B |  |",
		"| metrics | 4 → 40 (+900%) | 0 B | 4 → 40 (+900%) |",
		"| :wastebasket: metrics/gone | removed (was 1) | removed (was 0 B) | 1 |",
		"<sub>Simulated: `memory_limiter` passed through, `spanmetrics` on a fake clock. Receivers and exporters are not run",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "More series") {
		t.Errorf("series growth within bounds is not a regression:\n%s", got)
	}
	if (&Report{Pipelines: []Pipeline{{Status: StatusSkipped}}}).compared() {
		t.Error("compared with every pipeline skipped")
	}
}

// dp is a data point with one string attribute.
func dp(k, v string) map[string]any {
	return map[string]any{"attributes": []any{map[string]any{"key": k, "value": map[string]any{"stringValue": v}}}}
}

func TestIsError(t *testing.T) {
	for _, c := range []struct {
		sig  fixture.Signal
		item map[string]any
		want bool
	}{
		{fixture.Traces, map[string]any{"status": map[string]any{"code": json.Number("2")}}, true},
		{fixture.Traces, map[string]any{"status": map[string]any{"code": "STATUS_CODE_ERROR"}}, true},
		{fixture.Traces, map[string]any{"status": map[string]any{"code": float64(1)}}, false},
		{fixture.Traces, map[string]any{}, false},
		{fixture.Logs, map[string]any{"severityNumber": float64(17)}, true},
		{fixture.Logs, map[string]any{"severityNumber": json.Number("x")}, false},
		{fixture.Metrics, map[string]any{}, false},
		{fixture.Metrics, dp("status.code", "STATUS_CODE_ERROR"), true},
		{fixture.Metrics, dp("status.code", "STATUS_CODE_OK"), false},
		{fixture.Metrics, dp("otel.status_code", "ERROR"), true},
		{fixture.Metrics, dp("http.route", "/"), false},
	} {
		if got := isError(c.sig, c.item); got != c.want {
			t.Errorf("isError(%s, %v) = %v", c.sig, c.item, got)
		}
	}
}

func TestCompareErrors(t *testing.T) {
	cfg := `
processors:
  filter:
    error_mode: ignore
    traces:
      span: ['%s']
service:
  pipelines:
    traces: {processors: [filter]}
`
	spans := `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[` +
		`{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b174","name":"a","status":{"code":2}},` +
		`{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b175","name":"b"}]}]}]}`
	fx := []fixture.Named{named(t, "t.json", spans)}
	rep, err := Compare(t.Context(), load(t, fmt.Sprintf(cfg, `name == "x"`)), load(t, fmt.Sprintf(cfg, `status.code == STATUS_CODE_ERROR`)), fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	p := rep.Pipelines[0]
	if p.Base.Errors != 1 || p.Head.Errors != 0 {
		t.Fatalf("errors = %d, %d", p.Base.Errors, p.Head.Errors)
	}
	rules, err := ParseRules("errors-down>0%,errors-up>0%")
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Violations(rules); len(got) != 1 || got[0] != "traces: error spans out fell 100.0% (more than 0%)" {
		t.Errorf("violations = %v", got)
	}
	grew := &Report{Pipelines: []Pipeline{{Name: "logs", Status: StatusChanged, Base: Side{Errors: 2}, Head: Side{Errors: 3}}}}
	if got := grew.Violations(rules); len(got) != 1 || got[0] != "logs: error logs out grew 50.0% (more than 0%)" {
		t.Errorf("violations = %v", got)
	}
}

// A change that stops redacting a value exposes it: the rule's count of
// output values grows from base to head.
func TestComparePII(t *testing.T) {
	cfg := `
processors:
  attributes:
    actions: [{key: %s, action: delete}]
service:
  pipelines:
    logs: {processors: [attributes]}
`
	logs := `{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{},"logRecords":[` +
		`{"body":{"stringValue":"a"},"attributes":[{"key":"db.password","value":{"stringValue":"hunter2"}}]}]}]}]}`
	fx := []fixture.Named{named(t, "l.json", logs)}
	base, head := load(t, fmt.Sprintf(cfg, "db.password")), load(t, fmt.Sprintf(cfg, "unused"))
	rep, err := Compare(t.Context(), base, head, fx, Options{Registry: engine.Default(), PII: capture.DefaultRules()})
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Pipelines[0].PII; len(got) != 1 || got[0] != (Exposure{Rule: "default:sensitive-key", Base: 0, Head: 1}) {
		t.Errorf("pii = %+v", got)
	}
	if !strings.Contains(rep.Markdown(), "> - **Personal data exposed** in `logs`: `sensitive-key` values out 0 → 1\n") {
		t.Errorf("markdown:\n%s", rep.Markdown())
	}
	// The reverse adds redaction: nothing is exposed. Without rules, no scan.
	rep, _ = Compare(t.Context(), head, base, fx, Options{Registry: engine.Default(), PII: capture.DefaultRules()})
	if got := rep.Pipelines[0].PII; got != nil {
		t.Errorf("pii = %+v", got)
	}
	// Same config on both sides with a value exposed in both: unchanged, no item.
	rep, _ = Compare(t.Context(), head, head, fx, Options{Registry: engine.Default(), PII: capture.DefaultRules()})
	if p := rep.Pipelines[0]; p.PII != nil || p.Status != StatusUnchanged {
		t.Errorf("same config: %+v", p)
	}
}

// A pipeline fed only by connectors is compared on the fixtures of the
// pipelines that feed it.
func TestCompareConnectorFed(t *testing.T) {
	cfg := `
connectors:
  spanmetrics:
    dimensions: [%s]
  count: {}
receivers:
  otlp:
    protocols: {grpc: {}}
service:
  pipelines:
    traces:
      exporters: [spanmetrics, count]
    metrics/red:
      receivers: [otlp, spanmetrics, count]
    metrics/none:
      receivers: [otlp]
    logs: {}
`
	spans := `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeSpans":[{"scope":{},"spans":[` +
		`{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b174","name":"a","startTimeUnixNano":"1","endTimeUnixNano":"2","attributes":[{"key":"user.id","value":{"stringValue":"u1"}}]},` +
		`{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b175","name":"a","startTimeUnixNano":"1","endTimeUnixNano":"2","attributes":[{"key":"user.id","value":{"stringValue":"u2"}}]}]}]}]}`
	fx := []fixture.Named{named(t, "t.json", spans), named(t, "l.json", logRecords(1, 1, ""))}
	rep, err := Compare(t.Context(), load(t, fmt.Sprintf(cfg, `{name: http.route}`)), load(t, fmt.Sprintf(cfg, `{name: user.id}`)), fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Pipeline{}
	for _, p := range rep.Pipelines {
		got[p.Name] = p
	}
	red := got["metrics/red"]
	if red.Status != StatusChanged || red.RecordsIn != 2 || red.Head.Series <= red.Base.Series {
		t.Errorf("metrics/red = %+v", red)
	}
	if got["metrics/none"].Status != StatusSkipped {
		t.Errorf("metrics/none = %+v", got["metrics/none"])
	}
}

// The footer says what the fixtures hold and where they came from, grouped,
// with at most four names a group and the age of recorded ones.
func TestProvenanceLine(t *testing.T) {
	r := &Report{Pipelines: []Pipeline{{Name: "logs", Status: StatusUnchanged}}}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		r.Fixtures = append(r.Fixtures, Source{Name: "fx/" + n + ".json", Provenance: "curated", Signal: fixture.Logs, Records: 10})
	}
	four, zero := 4, 0
	r.Fixtures = append(r.Fixtures,
		Source{Name: "fx/app.otlp.json", Provenance: "recorded 2026-12-01", Signal: fixture.Traces, Records: 1, Age: &four},
		Source{Name: "fx/m.otlp.json", Provenance: "captured 2026-12-05", Signal: fixture.Metrics, Records: 3, Age: &zero})
	want := "Fixtures: 60 logs, 1 span, 3 data points from curated a.json, b.json, c.json, d.json, 2 more; recorded 2026-12-01 app.otlp.json (4 days old); captured 2026-12-05 m.otlp.json (today)."
	if !strings.Contains(r.Text(), want+"\n") {
		t.Errorf("text:\n%s", r.Text())
	}
	if !strings.Contains(r.Markdown(), "<sub>Fixtures: 60 logs, 1 span, 3 data points from curated `a.json`, `b.json`, `c.json`, `d.json`, 2 more; recorded 2026-12-01 `app.otlp.json` (4 days old); captured 2026-12-05 `m.otlp.json` (today).</sub>") {
		t.Errorf("markdown:\n%s", r.Markdown())
	}
	if (&Report{}).provenance("") != "" {
		t.Error("a report without fixtures has no provenance line")
	}
	r.Pipelines[0].Unmatched = []Unmatched{{}, {}}
	if !strings.HasSuffix(r.provenance(""), "(today). 2 new conditions match no record.") {
		t.Errorf("unmatched: %s", r.provenance(""))
	}
	fx := []fixture.Named{{Name: "s.yaml", Signal: fixture.Logs, Synthetic: true}}
	rep, err := Compare(t.Context(), load(t, "service: {pipelines: {logs: {}}}"), load(t, "service: {pipelines: {logs: {}}}"), fx, Options{Registry: engine.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Fixtures[0].Provenance != "synthetic" || !strings.Contains(rep.Markdown(), "**Only synthetic fixtures**: `s.yaml` is a made-up sample") {
		t.Errorf("fixtures = %v\n%s", rep.Fixtures, rep.Markdown())
	}
	rep.Fixtures = append(rep.Fixtures, Source{Name: "r.json", Provenance: "curated"}, Source{Name: "t.yaml", Provenance: "synthetic"})
	if !strings.Contains(rep.Text(), "Synthetic fixtures: s.yaml, t.yaml are made-up samples") {
		t.Errorf("some synthetic:\n%s", rep.Text())
	}
}

// TestFenced: the fence is longer than any run of backticks in the text, so
// the text cannot end the block.
func TestFenced(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"a", "```text\na\n```\n"},
		{"a\n", "```text\na\n```\n"},
		{"x\n```\ny", "````text\nx\n```\ny\n````\n"},
		{"`````", "``````text\n`````\n``````\n"},
	} {
		if got := Fenced("text", tc.text); got != tc.want {
			t.Errorf("Fenced(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}
