package diff

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/lint"
)

// Finding severities: an observed regression is in the fixtures' output; a
// risk is what the fixtures cannot show or a change worth a second look.
const (
	Observed = "observed"
	Risk     = "risk"
)

// Finding is one item of the review or risk callout.
type Finding struct {
	Severity string `json:"severity"`
	Kind     string `json:"kind"`
	Pipeline string `json:"pipeline,omitempty"`
	Text     string `json:"text"`
}

// duplicates maps a finding kind to the fail-on rule that already says it:
// a pipeline failing that rule does not repeat it in the review callout.
var duplicates = map[string]string{
	"errors-lost":   "errors-down",
	"removed":       "removed",
	"cardinality":   "cardinality",
	"attrs-removed": "attrs-removed",
}

// samplers are the processors whose output depends on which traces they keep.
var samplers = []string{"probabilistic_sampler", "tail_sampling"}

// errorKind names a signal's error records.
func errorKind(sig string) string {
	switch fixture.Signal(sig) {
	case fixture.Traces:
		return "error spans"
	case fixture.Metrics:
		return "error data points"
	case fixture.Logs:
	}
	return "error logs"
}

// sampled reports whether either side samples.
func (p Pipeline) sampled() bool {
	return len(p.Base.Sampled)+len(p.Head.Sampled) > 0
}

// errorsRule is the errors rule the report was checked with, if any.
func (r *Report) errorsRule() string {
	for _, rule := range r.rules {
		if rule.Name == "errors-down" || rule.Name == "errors-up" {
			return rule.Name
		}
	}
	return ""
}

// split separates observed regressions from risks, keeping their order.
func split(fs []Finding) (observed, risks []Finding) {
	for _, f := range fs {
		if f.Severity == Observed {
			observed = append(observed, f)
		} else {
			risks = append(risks, f)
		}
	}
	return observed, risks
}

// review lists what a reviewer must look at, most harmful first. Observed:
// error records lost, a pipeline removed, personal data newly exposed,
// metrics renamed, removed or re-united, cardinality warnings, attributes
// removed. Risks: errors rules a sampler exempts, pipelines with no error to
// test, exporters changed, conditions no fixture matches, synthetic
// fixtures. Changes within bounds (fewer records, more series) are left to
// the table and the --fail-on rules, and an item a failed rule already says
// is not repeated. quote and bold mark up names and headings, arrow joins
// base to head.
func (r *Report) review(quote, bold, arrow string) []Finding {
	var loss, pii, metrics, card, attrs, risks []Finding
	b := func(s string) string { return bold + s + bold }
	q := func(s string) string { return quote + s + quote }
	add := func(to *[]Finding, sev, kind string, p *Pipeline, format string, args ...any) {
		if rule, ok := duplicates[kind]; ok && r.failed[p.Name+"\x00"+rule] {
			return
		}
		*to = append(*to, Finding{Severity: sev, Kind: kind, Pipeline: p.Name, Text: fmt.Sprintf(format, args...)})
	}
	errorsRule := r.errorsRule()
	for i := range r.Pipelines {
		p := &r.Pipelines[i]
		name := q(p.Name)
		for _, u := range p.Unmatched {
			add(&risks, Risk, "unmatched", p, "%s in %s: %s %s matches none of %s", b("Condition not exercised"), name, q(u.Component), q(u.Condition), plural(u.Of, "record", "records"))
		}
		// A new pipeline has no base: a key with many values is still a risk.
		for _, k := range p.Cardinality {
			if k.Warn {
				add(&card, Observed, "cardinality", p, "%s in %s: %s (%s) went from %d to %d distinct values", b("High cardinality"), name, q(k.Key), k.Level, k.Base, k.Head)
			}
		}
		switch p.Status {
		case StatusRemoved:
			add(&loss, Observed, "removed", p, "%s: %s no longer exports its %s", b("Pipeline removed"), name, plural(p.Base.Records, "record", "records"))
			continue
		case StatusChanged:
		default:
			continue
		}
		kind := errorKind(p.Signal)
		switch {
		case p.sampled() && (errorsRule != "" || p.Head.Errors < p.Base.Errors):
			ids := make([]string, 0, len(p.Base.Sampled)+len(p.Head.Sampled))
			for _, id := range slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(p.Base.Sampled), p.Head.Sampled...)))) {
				ids = append(ids, q(id))
			}
			counts := ""
			if p.Head.Errors != p.Base.Errors {
				counts = fmt.Sprintf(" (%s %d %s %d)", kind, p.Base.Errors, arrow, p.Head.Errors)
			}
			add(&risks, Risk, "sampled", p, "%s in %s: it samples (%s), so which errors survive depends on the sampler%s", b("Errors not checked"), name, strings.Join(ids, ", "), counts)
		case p.Head.Errors < p.Base.Errors:
			add(&loss, Observed, "errors-lost", p, "%s in %s: %s %d %s %d", b("Errors lost"), name, kind, p.Base.Errors, arrow, p.Head.Errors)
		case errorsRule != "" && p.Base.Errors == 0 && p.Head.Errors == 0 && p.Signal != string(fixture.Metrics):
			add(&risks, Risk, "no-errors", p, "%s in %s: its fixtures give it no %s, so %s cannot catch a change", b("No errors to test"), name, kind, errorsRule)
		}
		for _, e := range p.PII {
			add(&pii, Observed, "pii", p, "%s in %s: %s values out %d %s %d", b("Personal data exposed"), name, q(strings.TrimPrefix(e.Rule, "default:")), e.Base, arrow, e.Head)
		}
		for _, m := range p.Metrics {
			switch m.Kind {
			case "renamed":
				add(&metrics, Observed, "metric-renamed", p, "%s in %s: %s %s %s", b("Metric renamed"), name, q(m.Name), arrow, q(m.To))
			case "unit":
				add(&metrics, Observed, "metric-unit", p, "%s in %s: %s from %s to %s", b("Unit changed"), name, q(m.Name), q(m.Base), q(m.Head))
			default:
				add(&metrics, Observed, "metric-removed", p, "%s in %s: %s", b("Metric removed"), name, q(m.Name))
			}
		}
		if len(p.AttrsRemoved) > 0 {
			var parts []string
			for _, l := range levels {
				if v := p.AttrsRemoved[string(l)]; len(v) > 0 {
					parts = append(parts, string(l)+" "+quote+strings.Join(v, quote+", "+quote)+quote)
				}
			}
			add(&attrs, Observed, "attrs-removed", p, "%s in %s: %s", b("Attributes removed"), name, strings.Join(parts, "; "))
		}
		if bx, hx := strings.Join(p.Base.Exporters, ", "), strings.Join(p.Head.Exporters, ", "); bx != hx && bx != "" && hx != "" {
			add(&risks, Risk, "exporters", p, "%s in %s: %s %s %s", b("Exporters changed"), name, quoted(p.Base.Exporters, quote), arrow, quoted(p.Head.Exporters, quote))
		}
	}
	if s := r.synthetic(); len(s) > 0 {
		label := "Synthetic fixtures"
		if len(s) == len(r.Fixtures) {
			label = "Only synthetic fixtures"
		}
		names := make([]string, len(s))
		for i, f := range s {
			names[i] = q(filepath.Base(f.Name))
		}
		risks = append(risks, Finding{Severity: Risk, Kind: "synthetic", Text: fmt.Sprintf(
			"%s: %s %s from otelsight init; replace %s with %s or %s before you trust this diff",
			b(label), strings.Join(names, ", "), isAre(len(s)), itThem(len(s)), q("otelsight record"), q("otelsight capture"),
		)})
	}
	return slices.Concat(loss, pii, metrics, card, attrs, risks)
}

// isAre agrees "is a made-up sample" with n samples.
func isAre(n int) string {
	if n == 1 {
		return "is a made-up sample"
	}
	return "are made-up samples"
}

func itThem(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func quoted(ss []string, quote string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = quote + s + quote
	}
	return strings.Join(out, ", ")
}

// synthetic lists the fixtures init wrote.
func (r *Report) synthetic() []Source {
	var out []Source
	for _, f := range r.Fixtures {
		if f.Provenance == "synthetic" {
			out = append(out, f)
		}
	}
	return out
}

// provenance is the line that says what the fixtures hold and where they
// came from: records per signal, then the fixtures grouped by provenance in
// first-seen order (at most maxNames names a group), with the age of recorded
// ones, and how many new conditions no record matches.
func (r *Report) provenance(quote string) string {
	const maxNames = 4
	var order []string
	names := map[string][]string{}
	age := map[string]*int{}
	records := map[fixture.Signal]int{}
	for _, f := range r.Fixtures {
		if _, ok := names[f.Provenance]; !ok {
			order = append(order, f.Provenance)
			age[f.Provenance] = f.Age
		}
		names[f.Provenance] = append(names[f.Provenance], quote+filepath.Base(f.Name)+quote)
		records[f.Signal] += f.Records
	}
	if len(order) == 0 {
		return ""
	}
	var counts []string
	for _, s := range []struct {
		sig       fixture.Signal
		one, many string
	}{{fixture.Logs, "log", "logs"}, {fixture.Traces, "span", "spans"}, {fixture.Metrics, "data point", "data points"}} {
		if n := records[s.sig]; n > 0 {
			counts = append(counts, plural(n, s.one, s.many))
		}
	}
	parts := make([]string, len(order))
	for i, p := range order {
		n := names[p]
		if len(n) > maxNames {
			n = append(n[:maxNames], fmt.Sprintf("%d more", len(n)-maxNames))
		}
		parts[i] = p + " " + strings.Join(n, ", ")
		if d := age[p]; d != nil {
			parts[i] += " (" + days(*d) + ")"
		}
	}
	line := "Fixtures: " + strings.Join(parts, "; ") + "."
	if len(counts) > 0 {
		line = "Fixtures: " + strings.Join(counts, ", ") + " from " + strings.Join(parts, "; ") + "."
	}
	unmatched := 0
	for i := range r.Pipelines {
		unmatched += len(r.Pipelines[i].Unmatched)
	}
	if unmatched > 0 {
		line += " " + plural(unmatched, "new condition matches", "new conditions match") + " no record."
	}
	return line
}

// days renders an age: today, 1 day old, 4 days old.
func days(n int) string {
	if n == 0 {
		return "today"
	}
	return plural(n, "day", "days") + " old"
}

// sampled lists the sampling processors of a pipeline and of the pipelines
// upstream of it through connectors, sorted; nil when c lacks the pipeline.
func sampled(c *config.Collector, name string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(n string)
	walk = func(n string) {
		p, err := c.Pipeline(n)
		if err != nil || seen[n] {
			return
		}
		seen[n] = true
		for _, id := range p.Processors {
			if slices.Contains(samplers, id.Type().String()) && !slices.Contains(out, id.String()) {
				out = append(out, id.String())
			}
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
	sort.Strings(out)
	return out
}

// condition is one processor condition and how many records it matched.
type condition struct {
	component, text string
	matched, of     int
}

// conditions runs the coverage of one pipeline: every record level
// condition of its processors and its matches. Nil when c lacks the
// pipeline or it has no fixture of its own signal (fed by a connector).
func conditions(ctx context.Context, c *config.Collector, name string, fixtures []fixture.Named, opts Options) []condition {
	if _, err := c.Pipeline(name); err != nil {
		return nil
	}
	// Both sides already ran in full: a coverage error only leaves the hint out.
	covs, _ := lint.Covers(ctx, c, fixtures, lint.Options{Pipelines: []string{name}, Registry: opts.Registry, Fixture: opts.Fixture})
	var out []condition
	for _, cv := range covs {
		for _, s := range cv.Steps {
			for _, k := range s.Conditions {
				if k.Error == "" {
					out = append(out, condition{s.Component, k.Text, k.Matched, k.Of})
				}
			}
		}
	}
	return out
}

// unmatched lists head's conditions that base lacks (by processor and text)
// and no fixture record matches: the change the fixtures do not exercise.
// Which conditions are new is read from the configs; only head runs, and
// only when it has one, to count what the new conditions match.
func unmatched(ctx context.Context, base, head *config.Collector, name string, fixtures []fixture.Named, opts Options) []Unmatched {
	had := map[string]bool{}
	for _, k := range lint.ConditionTexts(base, name) {
		had[k[0]+"\x00"+k[1]] = true
	}
	if !slices.ContainsFunc(lint.ConditionTexts(head, name), func(k [2]string) bool { return !had[k[0]+"\x00"+k[1]] }) {
		return nil
	}
	var out []Unmatched
	for _, k := range conditions(ctx, head, name, fixtures, opts) {
		if k.matched == 0 && !had[k.component+"\x00"+k.text] {
			out = append(out, Unmatched{Component: k.component, Condition: k.text, Of: k.of})
		}
	}
	return out
}

// metricShape is what pairs a renamed metric: its type and data point keys.
type metricShape struct {
	unit, shape string
}

// metricChanges lists the metric names of base that head lacks, as renamed
// (head has a new name of the same type and data point keys) or removed, and
// the names in both whose unit changed. Names new in head are left to the
// series count.
func metricChanges(base, head []fixture.Record) []MetricChange {
	shapes := func(rs []fixture.Record) map[string]metricShape {
		keys := map[string]map[string]bool{}
		out := map[string]metricShape{}
		for _, r := range rs {
			if r.Metric == nil {
				continue
			}
			name := fmt.Sprint(r.Metric["name"])
			if keys[name] == nil {
				keys[name] = map[string]bool{}
			}
			for k := range r.Attrs(fixture.RecordLevel) {
				keys[name][k] = true
			}
			unit, _ := r.Metric["unit"].(string)
			out[name] = metricShape{unit: unit, shape: r.MetricType()}
		}
		for name, s := range out {
			s.shape += "|" + strings.Join(slices.Sorted(maps.Keys(keys[name])), ",")
			out[name] = s
		}
		return out
	}
	bs, hs := shapes(base), shapes(head)
	var out, gone []MetricChange
	var added []string
	for _, name := range slices.Sorted(maps.Keys(bs)) {
		h, ok := hs[name]
		switch {
		case !ok:
			gone = append(gone, MetricChange{Kind: "removed", Name: name})
		case h.unit != bs[name].unit:
			out = append(out, MetricChange{Kind: "unit", Name: name, Base: bs[name].unit, Head: h.unit})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(hs)) {
		if _, ok := bs[name]; !ok {
			added = append(added, name)
		}
	}
	for i, g := range gone {
		for j, a := range added {
			if a != "" && hs[a].shape == bs[g.Name].shape {
				gone[i] = MetricChange{Kind: "renamed", Name: g.Name, To: a}
				added[j] = ""
				break
			}
		}
	}
	return append(gone, out...)
}
