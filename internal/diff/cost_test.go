package diff

import (
	"math"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"

	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestRate(t *testing.T) {
	tiered := Rate{{Upto: 10, Price: 0.5}, {Upto: 50, Price: 0.3}, {Price: 0.25}}
	for _, tc := range []struct {
		r    Rate
		q    float64
		want float64
	}{
		{nil, 5, 0},
		{Flat(0.3), 1000, 300},
		{tiered, 4, 2},
		{tiered, 10, 5},
		{tiered, 30, 5 + 20*0.3},
		{tiered, 100, 5 + 40*0.3 + 50*0.25},
		{Rate{{Upto: 1, Price: 0}, {Price: 0.1}}, 5, 0.4}, // a free allowance
	} {
		if got := tc.r.of(tc.q); !near(got, tc.want) {
			t.Errorf("%v.of(%v) = %v, want %v", tc.r, tc.q, got, tc.want)
		}
	}
}

// TestSettleByHand checks every component against a total worked out by hand:
// 1 TB a month at $0.30/GB ingest = $300; kept 30 days (720 of 730 hours) at
// $0.03/GB-month = 986.30137 GB-month = $29.589041; 200 GB on the wire at
// $0.09 = $18; 1M requests at $0.005/1k = $5; 5k series, the first 1k free,
// then $0.10/1k = $0.40. Total $352.989041.
func TestSettleByHand(t *testing.T) {
	s := Side{usage: []usage{{
		exporter: "otlp_grpc/vendor",
		price: Price{
			Ingest: Flat(0.30), Storage: Flat(0.03), Retention: 720, Egress: Flat(0.09),
			Requests: Flat(0.005), Series: Rate{{Upto: 1, Price: 0}, {Price: 0.10}},
		},
		bytes: 1e12, wire: 2e11, requests: 1e6, series: 5000,
	}}}
	settle([]*Side{&s})
	want := map[string]float64{"ingest": 300, "storage": 29.589041, "egress": 18, "requests": 5, "series": 0.4}
	units := map[string]string{"ingest": "GB", "storage": "GB-month", "egress": "GB", "requests": "1k requests", "series": "1k series"}
	if len(s.Components) != len(want) || !near(s.Cost, 352.989041) {
		t.Fatalf("cost %v, components %+v", s.Cost, s.Components)
	}
	for _, c := range s.Components {
		if !near(c.Monthly, want[c.Name]) || c.Unit != units[c.Name] || c.Exporter != "otlp_grpc/vendor" {
			t.Errorf("%+v", c)
		}
	}
	// GiB prices: the same bytes are fewer units.
	g := Side{usage: []usage{{price: Price{Ingest: Flat(1), GiB: true}, bytes: 1 << 30}}}
	settle([]*Side{&g})
	if g.Cost != 1 || g.Components[0].Unit != "GiB" {
		t.Errorf("GiB: %+v", g.Components)
	}
}

// Tiers apply to an exporter's quantity over every pipeline: two pipelines of
// 8 GB each are 16 GB, 10 at $0.50 and 6 at $0.25, $6.50, half each.
func TestSettleBlendsTiers(t *testing.T) {
	p := Price{Ingest: Rate{{Upto: 10, Price: 0.5}, {Price: 0.25}}}
	a := Side{usage: []usage{{exporter: "x", price: p, bytes: 8e9}}}
	b := Side{usage: []usage{{exporter: "x", price: p, bytes: 8e9}, {exporter: "y", price: p}}}
	settle([]*Side{&a, &b})
	if !near(a.Cost, 3.25) || !near(b.Cost, 3.25) || len(b.Components) != 2 || b.Components[1].Monthly != 0 {
		t.Errorf("a %+v, b %+v", a, b)
	}
}

func TestCompression(t *testing.T) {
	for _, tc := range []struct {
		id   string
		cfg  map[string]any
		want string
	}{
		{"otlp_grpc/x", nil, "gzip"},
		{"otlp", nil, "gzip"},
		{"otlp_http", nil, "gzip"},
		{"otlphttp", map[string]any{"compression": "zstd"}, "zstd"},
		{"kafka", nil, "none"},
		{"kafka", map[string]any{"compression": "lz4"}, "lz4"},
	} {
		if got := compression(component.MustNewIDWithName(strings.Split(tc.id+"/", "/")[0], strings.Split(tc.id+"/", "/")[1]), tc.cfg); got != tc.want {
			t.Errorf("%s %v: %q, want %q", tc.id, tc.cfg, got, tc.want)
		}
	}
}

func TestBatch(t *testing.T) {
	q := func(batch map[string]any, sizer string) map[string]any {
		m := map[string]any{"batch": batch}
		if sizer != "" {
			m["sizer"] = sizer
		}
		return map[string]any{"sending_queue": m}
	}
	for _, tc := range []struct {
		cfg     map[string]any
		size    float64
		byBytes bool
	}{
		{nil, DefaultBatch, false},
		{q(map[string]any{"min_size": 500}, ""), 500, false},
		{q(map[string]any{"min_size": int64(600)}, ""), 600, false},
		{q(map[string]any{"min_size": uint64(700)}, ""), 700, false},
		{q(map[string]any{"min_size": 1e6, "sizer": "bytes"}, ""), 1e6, true},
		{q(map[string]any{"min_size": 2e6}, "bytes"), 2e6, true},
		{q(map[string]any{"min_size": 0}, ""), DefaultBatch, false},
	} {
		if size, b := batch(tc.cfg); size != tc.size || b != tc.byBytes {
			t.Errorf("%v: %v %v", tc.cfg, size, b)
		}
	}
}

func TestComponentsInReports(t *testing.T) {
	ctx := t.Context()
	base := load(t, `
exporters: {otlp_grpc: {}}
service: {pipelines: {logs: {exporters: [otlp_grpc]}}}
`)
	head := load(t, `
exporters:
  otlp_grpc: {}
  kafka: {compression: lz4}
  awss3: {sending_queue: {batch: {min_size: 100, sizer: bytes}}}
service: {pipelines: {logs: {exporters: [otlp_grpc, kafka, awss3]}}}
`)
	fx := []fixture.Named{named(t, "a.json", logRecords(4, 4, ""))}
	price := map[string]Price{
		"otlp_grpc": {Ingest: Flat(0.3), Egress: Flat(0.09)},
		"kafka":     {Egress: Flat(0.01)},
		"awss3":     {Storage: Flat(0.023), Retention: 2190, Requests: Flat(0.005)},
	}
	rep, err := Compare(ctx, base, head, fx, Options{Registry: engine.Default(), Cost: Cost{VolumeFactor: 1e6, Exporters: price}})
	if err != nil {
		t.Fatal(err)
	}
	p := rep.Pipelines[0]
	if len(p.Base.Components) != 2 || len(p.Head.Components) != 5 {
		t.Fatalf("components: base %+v head %+v", p.Base.Components, p.Head.Components)
	}
	byName := map[string]Component{}
	for _, c := range p.Head.Components {
		byName[c.Exporter+" "+c.Name] = c
	}
	bytes := p.Head.MonthlyBytes
	if gz := byName["otlp_grpc egress"]; gz.Quantity <= 0 || gz.Quantity >= bytes/1e9 {
		t.Errorf("gzip egress is under the OTLP bytes: %+v of %v", gz, bytes)
	}
	if k := byName["kafka egress"]; !near(k.Quantity, bytes/1e9) {
		t.Errorf("lz4 is priced on uncompressed bytes: %+v", k)
	}
	if r := byName["awss3 requests"]; !near(r.Quantity, bytes/100/1000) {
		t.Errorf("a bytes batch: %+v", r)
	}
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], `exporter kafka: compression "lz4" is not measured`) {
		t.Errorf("notes: %v", rep.Notes)
	}
	md, txt := rep.Markdown(), rep.Text()
	for _, want := range []string{"- **Cost by part:**\n  - ingest (`otlp_grpc`): ", "  - storage (`awss3`): none → ", "Monthly cost at the exporters' own prices and"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if !strings.Contains(txt, "  cost part      egress (kafka): none -> ") {
		t.Errorf("text:\n%s", txt)
	}
}

func TestSeriesAndPartialConfig(t *testing.T) {
	cfg := load(t, "service: {pipelines: {metrics: {}}}")
	fx := []fixture.Named{named(t, "m.json", `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[{"name":"m","gauge":{"dataPoints":[{"asDouble":1,"attributes":[{"key":"k","value":{"stringValue":"a"}}]},{"asDouble":2,"attributes":[{"key":"k","value":{"stringValue":"b"}}]}]}}]}]}]}`)}
	rep, err := Compare(t.Context(), cfg, cfg, fx, Options{Registry: engine.Default(), Cost: Cost{PerGB: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if h := rep.Pipelines[0].Head; len(h.Components) != 1 || h.Components[0].Exporter != "" || h.Series != 2 {
		t.Errorf("a pipeline without exporters counts once at PerGB: %+v", h)
	}
	u := &usage{exporter: "prw", price: Price{Series: Flat(0.1)}, series: 2}
	if q := u.quantities(); len(q) != 1 || q[0].Quantity != 0.002 {
		t.Errorf("series: %+v", q)
	}
}

func TestAmount(t *testing.T) {
	for _, tc := range []struct {
		c    *Component
		want string
	}{
		{nil, "none"},
		{&Component{Quantity: 27900.4, Unit: "GB", Monthly: 8370}, "27,900 GB, $8,370"},
		{&Component{Quantity: 1.5, Unit: "GB-month", Monthly: 0.05}, "1.50 GB-month, $0.05"},
		{&Component{Quantity: 0.001, Unit: "GB"}, "<0.01 GB, $0.00"},
		{&Component{Unit: "GB"}, "0 GB, $0.00"},
		{&Component{Quantity: 12.5, Unit: "1k requests", Monthly: 0.06}, "12,500 requests, $0.06"},
	} {
		if got := amount(tc.c); got != tc.want {
			t.Errorf("amount(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
	one := Component{Name: "ingest", Exporter: "a", Quantity: 1, Unit: "GB", Monthly: 1}
	if parts := (Pipeline{Head: Side{Components: []Component{one}}}).parts(); parts != nil {
		t.Errorf("one ingest price needs no breakdown: %+v", parts)
	}
	x := part{name: "ingest", base: &one, head: &one}
	if partChange(x, "->") != "1.00 GB, $1.00" || x.label("`") != "ingest" {
		t.Errorf("%q %q", partChange(x, "->"), x.label("`"))
	}
}
