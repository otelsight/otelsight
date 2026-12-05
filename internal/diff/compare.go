// Package diff runs the same fixtures through a base and a head Collector
// config and reports how each pipeline's output changed.
package diff

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/otelsight/otelsight/internal/capture"
	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

// Cardinality warning thresholds: a key whose distinct value count grew more
// than GrowthFactor times and is above MinDistinct.
const (
	GrowthFactor = 2
	MinDistinct  = 50
)

// MaxExamples is how many changed records a report shows per pipeline.
const MaxExamples = 3

// Pipeline statuses.
const (
	StatusChanged   = "changed"
	StatusUnchanged = "unchanged"
	StatusAdded     = "added"
	StatusRemoved   = "removed"
	StatusSkipped   = "skipped" // no fixture of the pipeline's signal
)

// Options control a comparison.
type Options struct {
	Pipelines []string // empty: every logs, traces and metrics pipeline
	Fixture   fixture.Options
	Registry  engine.Registry
	Cost      Cost
	// PII are the redaction rules each side's output is scanned with: a value
	// that leaves a pipeline in head and not in base is exposed. Nil: no scan.
	PII []capture.Rule
	// Today dates recorded and captured fixtures ("4 days old"). Zero: no age.
	Today time.Time
}

// Side is one config's output for a pipeline.
type Side struct {
	Records int     `json:"records"`
	Bytes   int     `json:"bytes"`
	Cost    float64 `json:"cost_per_month,omitempty"`
	// MonthlyBytes is the output a month: Bytes scaled by the volume.
	MonthlyBytes float64 `json:"monthly_bytes,omitempty"`
	// Errors are the error records out: spans with an error status, logs of
	// severity ERROR or worse, data points of failed spans (span metrics'
	// status.code or otel.status_code). Losing them is the drop a review must
	// not miss.
	Errors int `json:"errors,omitempty"`
	// Series is the number of distinct metric series out (metrics only): what a
	// metrics backend stores and stateful components hold in memory.
	Series int `json:"series,omitempty"`
	// Exporters are the exporters that ship the output; each copy is priced.
	// Connectors are left out: what they pass on is priced downstream.
	Exporters []string `json:"exporters,omitempty"`
	// Components break Cost down by exporter and what it bills.
	Components []Component `json:"cost_components,omitempty"`
	// Sampled are the sampling processors (probabilistic_sampler,
	// tail_sampling) in the pipeline or upstream of it: its error counts
	// depend on which traces they keep, so the errors rules leave it alone.
	Sampled []string `json:"sampled,omitempty"`

	usage     []usage  // what each exporter ships a month, priced by settle
	notes     []string // for Report.Notes
	simulated []string // for Report.Simulated
}

// KeyCount is the distinct value count of one attribute key in base and head.
type KeyCount struct {
	Level string `json:"level"`
	Key   string `json:"key"`
	Base  int    `json:"base"`
	Head  int    `json:"head"`
	Warn  bool   `json:"warning"`
}

// Change is one record whose content differs between base and head.
type Change struct {
	Base string `json:"base"`
	Head string `json:"head"`
}

// Pipeline is the report for one pipeline (or, for upgrade, one test).
type Pipeline struct {
	Name         string              `json:"pipeline"`
	Signal       string              `json:"signal,omitempty"`
	Status       string              `json:"status"`
	RecordsIn    int                 `json:"records_in"`
	Base         Side                `json:"base"`
	Head         Side                `json:"head"`
	AttrsAdded   map[string][]string `json:"attrs_added,omitempty"`
	AttrsRemoved map[string][]string `json:"attrs_removed,omitempty"`
	Cardinality  []KeyCount          `json:"cardinality,omitempty"`
	Changed      int                 `json:"changed"`
	Dropped      int                 `json:"dropped"` // records only in base
	New          int                 `json:"new"`     // records only in head
	Examples     []Change            `json:"examples,omitempty"`
	// PII lists the redaction rules that catch more output values in head
	// than in base: personal or secret data the change exposes.
	PII []Exposure `json:"pii,omitempty"`
	// Metrics are metric names that disappeared, were renamed or changed unit.
	Metrics []MetricChange `json:"metrics,omitempty"`
	// Unmatched are conditions new in head that no fixture record matches:
	// the change is not exercised by the fixtures.
	Unmatched []Unmatched `json:"unmatched_conditions,omitempty"`
}

// MetricChange is a metric that left the output, was renamed (same type and
// data point keys under a new name) or changed unit.
type MetricChange struct {
	Kind string `json:"kind"` // removed, renamed or unit
	Name string `json:"name"`
	To   string `json:"to,omitempty"`   // renamed: the new name
	Base string `json:"base,omitempty"` // unit: the unit in base
	Head string `json:"head,omitempty"` // unit: the unit in head
}

// Unmatched is a condition of a processor that no fixture record matches.
type Unmatched struct {
	Component string `json:"component"`
	Condition string `json:"condition"`
	Of        int    `json:"of"`
}

// Exposure is how many output values one redaction rule catches per side.
type Exposure struct {
	Rule string `json:"rule"`
	Base int    `json:"base"`
	Head int    `json:"head"`
}

// Report is the result of a comparison.
type Report struct {
	Title     string     `json:"title"`
	Pipelines []Pipeline `json:"pipelines"`
	Cost      Cost       `json:"cost"`
	Failed    []string   `json:"failed_rules,omitempty"` // set by Apply
	Notes     []string   `json:"notes,omitempty"`        // for the reader, like a Collector version drift
	// Simulated lists where the replay differs from a running Collector
	// (passthrough processors, fake clocks); receivers and exporters never run.
	Simulated []string `json:"simulated,omitempty"`
	// Fixtures say where each fixture's data came from: what the report's
	// numbers rest on.
	Fixtures []Source `json:"fixtures,omitempty"`
	// Findings are what the review and risk callouts list, set for JSON.
	Findings []Finding `json:"findings,omitempty"`

	rules  []Rule          // set by Apply: the errors rules and risks depend on them
	failed map[string]bool // set by Apply: pipeline + "\x00" + rule name
}

// Source is one fixture and its provenance (fixture.Named.Provenance).
type Source struct {
	Name       string         `json:"name"`
	Provenance string         `json:"provenance"`
	Signal     fixture.Signal `json:"signal"`
	Records    int            `json:"records"`
	// Age is how many days before the report a recorded or captured fixture
	// was taken; nil when unknown.
	Age *int `json:"age_days,omitempty"`
}

// Warnings lists the cardinality warnings of a pipeline, as keys.
func (p Pipeline) Warnings() []string {
	var out []string
	for _, k := range p.Cardinality {
		if k.Warn {
			out = append(out, k.Key)
		}
	}
	return out
}

// Compare runs every fixture through both configs.
func Compare(ctx context.Context, base, head *config.Collector, fixtures []fixture.Named, opts Options) (*Report, error) {
	names, err := pipelines(base, head, opts.Pipelines)
	if err != nil {
		return nil, err
	}
	opts.Cost = opts.Cost.withBasis(fixtures)
	rep := &Report{Title: "otelsight diff", Cost: opts.Cost}
	for _, f := range fixtures {
		src := Source{Name: f.Name, Provenance: f.Provenance(), Signal: f.Signal, Records: count(f)}
		if days, ok := f.Age(opts.Today); ok && !opts.Today.IsZero() {
			src.Age = &days
		}
		rep.Fixtures = append(rep.Fixtures, src)
	}
	var notes, simulated []string
	for _, name := range names {
		var sig fixture.Signal
		for _, c := range []*config.Collector{base, head} {
			if p, err := c.Pipeline(name); err == nil {
				sig = fixture.Signal(p.ID.Signal().String())
			}
		}
		// The fixtures of its signal, else those of the pipelines that feed
		// it through connectors (spanmetrics, count, routing...).
		recordsIn, entries := 0, map[fixture.Signal]bool{}
		for _, c := range []*config.Collector{base, head} {
			for _, e := range sources(c, name, fixtures) {
				entries[e.signal] = true
			}
		}
		for _, f := range fixtures {
			if entries[f.Signal] {
				recordsIn += count(f)
			}
		}
		if len(entries) == 0 {
			rep.Pipelines = append(rep.Pipelines, Pipeline{Name: name, Status: StatusSkipped})
			continue
		}
		in := fixtures
		bd, bs, err := side(ctx, base, name, sig, in, opts)
		if err != nil {
			return nil, fmt.Errorf("base: %w", err)
		}
		hd, hs, err := side(ctx, head, name, sig, in, opts)
		if err != nil {
			return nil, fmt.Errorf("head: %w", err)
		}
		p := Docs(name, recordsIn, bd, hd, opts.Cost)
		if opts.PII != nil { // more values caught means the output differs: already changed
			p.PII = exposed(bd, hd, opts.PII)
		}
		// Per fixture, with each fixture's volume and the exporters' prices.
		p.Base.MonthlyBytes, p.Head.MonthlyBytes = bs.MonthlyBytes, hs.MonthlyBytes
		p.Base.Exporters, p.Head.Exporters = bs.Exporters, hs.Exporters
		p.Base.Sampled, p.Head.Sampled = sampled(base, name), sampled(head, name)
		p.Base.usage, p.Head.usage = bs.usage, hs.usage
		notes = append(append(notes, bs.notes...), hs.notes...)
		simulated = append(append(simulated, bs.simulated...), hs.simulated...)
		if p.Status == StatusUnchanged && strings.Join(bs.Exporters, ",") != strings.Join(hs.Exporters, ",") {
			p.Status = StatusChanged
		}
		if p.Status == StatusChanged || p.Status == StatusUnchanged {
			// An unchanged output can be the sign: a new condition that matches nothing.
			p.Unmatched = unmatched(ctx, base, head, name, fixtures, opts)
		}
		rep.Pipelines = append(rep.Pipelines, p)
	}
	if opts.Cost.Enabled() {
		var base, head []*Side
		for i := range rep.Pipelines {
			base = append(base, &rep.Pipelines[i].Base)
			head = append(head, &rep.Pipelines[i].Head)
		}
		settle(base)
		settle(head)
	}
	sort.Strings(notes)
	rep.Notes = append(rep.Notes, slices.Compact(notes)...)
	sort.Strings(simulated)
	rep.Simulated = slices.Compact(simulated)
	return rep, nil
}

// exposed lists the rules that catch more values in head's output than in
// base's. A missing side counts as none.
func exposed(base, head *fixture.Doc, rules []capture.Rule) []Exposure {
	scan := func(d *fixture.Doc) map[string]int {
		n := map[string]int{}
		if d != nil {
			for _, c := range capture.Scan(*d, rules) {
				n[c.Rule] = c.N
			}
		}
		return n
	}
	b, h := scan(base), scan(head)
	var out []Exposure
	for _, r := range rules {
		if h[r.Name] > b[r.Name] {
			out = append(out, Exposure{Rule: r.Name, Base: b[r.Name], Head: h[r.Name]})
		}
	}
	return out
}

func count(f fixture.Named) int {
	ds, _ := fixture.DecodeAll(f.Payloads) // payloads came from Parse, so they decode
	n := 0
	for _, d := range ds {
		n += d.Count()
	}
	return n
}

// pipelines lists the pipelines to compare: the selection, or every logs,
// traces and metrics pipeline of either config.
func pipelines(base, head *config.Collector, sel []string) ([]string, error) {
	all := map[string]bool{}
	for _, c := range []*config.Collector{base, head} {
		for _, n := range c.PipelineNames() {
			all[n] = true
		}
	}
	if len(sel) > 0 {
		for _, s := range sel {
			if !all[s] {
				return nil, fmt.Errorf("pipeline %q is in neither config", s)
			}
		}
		return sel, nil
	}
	var out []string
	for n := range all {
		if s, _, _ := strings.Cut(n, "/"); s == "logs" || s == "traces" || s == "metrics" {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// entry is a pipeline the fixtures of its signal enter.
type entry struct {
	name   string
	signal fixture.Signal
}

// sources are the pipelines of c whose fixtures reach name: name itself when
// there are fixtures of its signal, else the pipelines that export to a
// connector name receives from, followed upstream to those with fixtures.
func sources(c *config.Collector, name string, fixtures []fixture.Named) []entry {
	has := map[fixture.Signal]bool{}
	for _, f := range fixtures {
		has[f.Signal] = true
	}
	var out []entry
	seen := map[string]bool{}
	var walk func(n string)
	walk = func(n string) {
		p, err := c.Pipeline(n)
		if err != nil || seen[n] {
			return
		}
		seen[n] = true
		if sig := fixture.Signal(p.ID.Signal().String()); has[sig] {
			out = append(out, entry{name: n, signal: sig})
			return
		}
		for _, r := range p.Receivers {
			if _, ok := c.Connectors[r]; !ok {
				continue
			}
			for _, q := range c.PipelineNames() {
				up, _ := c.Pipeline(q) // a listed name resolves
				if slices.Contains(up.Exporters, r) {
					walk(q)
				}
			}
		}
	}
	walk(name)
	return out
}

// side runs the fixtures through one config, merges the outputs and sums
// what each exporter ships a month: the merged output at the fixtures'
// volume (weighted by each one's output), as OTLP bytes, compressed bytes,
// export requests and series. The Side holds MonthlyBytes, Exporters and the
// usage settle prices. A pipeline missing from the config yields nil.
func side(ctx context.Context, c *config.Collector, name string, sig fixture.Signal, in []fixture.Named, opts Options) (*fixture.Doc, Side, error) {
	var s Side
	p, err := c.Pipeline(name)
	if err != nil {
		return nil, s, nil
	}
	ids := shippers(c, p)
	for _, id := range ids {
		s.Exporters = append(s.Exporters, id.String())
	}
	var docs []fixture.Doc
	raw, scaled := 0, 0.0 // each fixture's output bytes, and at its volume
	for _, e := range sources(c, name, in) {
		for _, f := range in {
			if f.Signal != e.signal {
				continue
			}
			g, err := engine.Build(ctx, c, e.name, opts.Registry) // a graph runs once
			if err != nil {
				return nil, s, err
			}
			s.simulated = append(s.simulated, g.Simulated...)
			ds, _ := fixture.DecodeAll(f.Payloads) // fixtures come from ReadFile, which decoded them
			out, err := g.Run(ctx, ds, opts.Fixture)
			if err != nil {
				return nil, s, fmt.Errorf("pipeline %s, fixture %s: %w", e.name, f.Name, err)
			}
			docs = append(docs, out[name])
			bytes := measure(out[name], Cost{}).Bytes
			raw += bytes
			scaled += opts.Cost.monthlyBytes(bytes, f.Signal, f.Volume)
		}
	}
	d := fixture.Concat(sig, docs...).Normalize(opts.Fixture)
	// The merged output is what the report shows (and what a batch ships):
	// scale it by the fixtures' volume factor, weighted by their output.
	scale := 0.0
	if raw > 0 {
		scale = scaled / float64(raw)
	}
	m := measure(d, Cost{})
	s.MonthlyBytes = float64(m.Bytes) * scale
	if !opts.Cost.Enabled() {
		return &d, s, nil
	}
	data, _ := d.Data() // a normalized doc always converts
	proto := data.Proto()
	if len(p.Exporters) == 0 { // a partial config: the output counts once, at PerGB
		s.usage = []usage{{price: Price{Ingest: Flat(opts.Cost.PerGB)}, bytes: s.MonthlyBytes}}
		return &d, s, nil
	}
	for _, id := range ids {
		cfg := c.Exporters[id]
		codec := compression(id, cfg)
		wire, ok := fixture.WireSize(proto, codec)
		if !ok {
			s.notes = append(s.notes, unmeasured(id, codec))
		}
		size, byBytes := batch(cfg)
		requests := float64(m.Records) * scale / size
		if byBytes {
			requests = s.MonthlyBytes / size
		}
		s.usage = append(s.usage, usage{
			exporter: id.String(), price: opts.Cost.price(id),
			bytes: s.MonthlyBytes, wire: float64(wire) * scale, requests: requests, series: m.Series,
		})
	}
	return &d, s, nil
}

// Docs compares two outputs. A nil side is a pipeline that does not exist there.
func Docs(name string, recordsIn int, base, head *fixture.Doc, cost Cost) Pipeline {
	p := Pipeline{Name: name, RecordsIn: recordsIn, Status: StatusUnchanged}
	switch {
	case base == nil:
		p.Status = StatusAdded
	case head == nil:
		p.Status = StatusRemoved
	}
	var br, hr []fixture.Record
	if base != nil {
		br = base.Records()
		p.Base = measure(*base, cost)
	}
	if head != nil {
		hr = head.Records()
		p.Head = measure(*head, cost)
	}
	for _, d := range []*fixture.Doc{base, head} {
		if d != nil {
			p.Signal = string(d.Signal)
		}
	}
	if base != nil && head != nil {
		p.Metrics = metricChanges(br, hr)
	}
	p.AttrsAdded, p.AttrsRemoved, p.Cardinality = attrs(br, hr)
	bk, hk := identities(br), identities(hr)
	for _, k := range bk.order {
		h, ok := hk.json[k]
		switch {
		case !ok:
			p.Dropped++
		case h != bk.json[k]:
			p.Changed++
			if len(p.Examples) < MaxExamples {
				p.Examples = append(p.Examples, Change{Base: bk.json[k], Head: h})
			}
		}
	}
	for _, k := range hk.order {
		if _, ok := bk.json[k]; !ok {
			p.New++
		}
	}
	if p.Status == StatusUnchanged && (p.Changed+p.Dropped+p.New > 0 || p.Base.Bytes != p.Head.Bytes) {
		p.Status = StatusChanged
	}
	return p
}

func measure(d fixture.Doc, cost Cost) Side {
	data, _ := d.Data() // a normalized doc always converts
	s := Side{Records: data.Count(), Bytes: data.ProtoSize()}
	s.Cost = cost.Monthly(s.Bytes)
	for _, r := range d.Records() {
		if isError(d.Signal, r.Item) {
			s.Errors++
		}
	}
	if d.Signal == fixture.Metrics {
		series := map[string]bool{}
		for _, r := range d.Records() {
			series[r.Series()] = true
		}
		s.Series = len(series)
	}
	return s
}

var levels = []fixture.Level{fixture.ResourceLevel, fixture.ScopeLevel, fixture.RecordLevel}

func attrs(base, head []fixture.Record) (added, removed map[string][]string, card []KeyCount) {
	bv, hv := values(base), values(head)
	added, removed = map[string][]string{}, map[string][]string{}
	for _, l := range levels {
		ls := string(l)
		for k := range hv[ls] {
			if _, ok := bv[ls][k]; !ok {
				added[ls] = append(added[ls], k)
			}
		}
		for k := range bv[ls] {
			if _, ok := hv[ls][k]; !ok {
				removed[ls] = append(removed[ls], k)
			}
		}
		sort.Strings(added[ls])
		sort.Strings(removed[ls])
		keys := map[string]bool{}
		for k := range bv[ls] {
			keys[k] = true
		}
		for k := range hv[ls] {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			b, h := len(bv[ls][k]), len(hv[ls][k])
			warn := h > GrowthFactor*b && h > MinDistinct
			// Keys that appear or vanish are already in added and removed.
			if b == h || ((b == 0 || h == 0) && !warn) {
				continue
			}
			card = append(card, KeyCount{Level: ls, Key: k, Base: b, Head: h, Warn: warn})
		}
	}
	return added, removed, card
}

// values maps level to key to the set of distinct values.
func values(rs []fixture.Record) map[string]map[string]map[string]bool {
	out := map[string]map[string]map[string]bool{}
	for _, l := range levels {
		out[string(l)] = map[string]map[string]bool{}
	}
	for _, r := range rs {
		for _, l := range levels {
			for k, v := range r.Attrs(l) {
				m := out[string(l)]
				if m[k] == nil {
					m[k] = map[string]bool{}
				}
				m[k][v] = true
			}
		}
	}
	return out
}

type keyed struct {
	order []string
	json  map[string]string
}

// identities keys each record by what processors rarely change: trace and
// span IDs and timestamps, plus the metric name, then an occurrence number.
func identities(rs []fixture.Record) keyed {
	k := keyed{json: map[string]string{}}
	seen := map[string]int{}
	for _, r := range rs {
		id := fmt.Sprint(r.Item["traceId"], "|", r.Item["spanId"], "|", r.Item["timeUnixNano"], "|", r.Item["startTimeUnixNano"])
		if r.Metric != nil {
			id += "|" + fmt.Sprint(r.Metric["name"])
		}
		seen[id]++
		id += fmt.Sprintf("#%d", seen[id])
		k.order = append(k.order, id)
		k.json[id] = r.JSON()
	}
	return k
}

// Pct is the percentage change from base to head. From zero it is +Inf
// (or 0 when both are zero).
func Pct(base, head float64) float64 {
	if base == 0 {
		if head == 0 {
			return 0
		}
		return math.Inf(1)
	}
	return (head - base) / base * 100
}

// isError reports whether a record is an error: a span whose status is
// STATUS_CODE_ERROR, or a log record of severity ERROR (17) or worse.
func isError(sig fixture.Signal, item map[string]any) bool {
	switch sig {
	case fixture.Traces:
		st, _ := item["status"].(map[string]any)
		n, ok := number(st["code"])
		return (ok && n == 2) || st["code"] == "STATUS_CODE_ERROR"
	case fixture.Logs:
		n, ok := number(item["severityNumber"])
		return ok && n >= 17
	case fixture.Metrics: // span metrics of failed spans: status.code (spanmetrics) or otel.status_code
		attrs, _ := item["attributes"].([]any)
		for _, a := range attrs {
			kv, _ := a.(map[string]any)
			v, _ := kv["value"].(map[string]any)
			switch kv["key"] {
			case "status.code":
				return v["stringValue"] == "STATUS_CODE_ERROR"
			case "otel.status_code":
				return v["stringValue"] == "ERROR"
			}
		}
	}
	return false
}

// number reads a JSON number of a normalized doc.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	}
	return 0, false
}
