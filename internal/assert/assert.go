// Package assert evaluates a test's expectations (OTTL conditions and record
// counts) against a pipeline's normalized output.
package assert

import (
	"context"
	"fmt"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottldatapoint"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottllog"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottlspan"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/ottlfuncs"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
)

// MaxExamples is how many offending records a failure shows.
const MaxExamples = 3

// Condition is one parsed OTTL boolean condition for a signal: evaluated per
// log record (ottllog), span (ottlspan) or data point (ottldatapoint).
type Condition struct {
	Text   string
	signal fixture.Signal
	eval   func(context.Context, any) (bool, error)
}

// parse parses text with p, then, if that fails, with p2: the same parser
// with path context names enabled, so both attributes["k"] and
// log.attributes["k"] work.
func parse[K any](p, p2 ottl.Parser[K], text string) (func(context.Context, any) (bool, error), error) {
	c, err := p.ParseCondition(text)
	if err != nil {
		var err2 error
		if c, err2 = p2.ParseCondition(text); err2 != nil {
			return nil, err
		}
	}
	return func(ctx context.Context, tc any) (bool, error) { return c.Eval(ctx, tc.(K)) }, nil
}

// Compile parses an OTTL condition with the standard converters.
func Compile(sig fixture.Signal, text string) (*Condition, error) {
	set := componenttest.NewNopTelemetrySettings()
	var eval func(context.Context, any) (bool, error)
	var err error
	// The parsers only fail on bad options, and otelsight passes none.
	switch sig {
	case fixture.Logs:
		f := ottlfuncs.StandardConverters[*ottllog.TransformContext]()
		p, _ := ottllog.NewParser(f, set)
		p2, _ := ottllog.NewParser(f, set, ottllog.EnablePathContextNames())
		eval, err = parse(p, p2, text)
	case fixture.Traces:
		f := ottlfuncs.StandardConverters[*ottlspan.TransformContext]()
		p, _ := ottlspan.NewParser(f, set)
		p2, _ := ottlspan.NewParser(f, set, ottlspan.EnablePathContextNames())
		eval, err = parse(p, p2, text)
	default:
		f := ottlfuncs.StandardConverters[*ottldatapoint.TransformContext]()
		p, _ := ottldatapoint.NewParser(f, set)
		p2, _ := ottldatapoint.NewParser(f, set, ottldatapoint.EnablePathContextNames())
		eval, err = parse(p, p2, text)
	}
	if err != nil {
		return nil, fmt.Errorf("condition %q: %w", text, err)
	}
	return &Condition{Text: text, signal: sig, eval: eval}, nil
}

// Matches evaluates the condition on every record of doc, in Records order.
func (c *Condition) Matches(ctx context.Context, doc fixture.Doc) ([]bool, error) {
	d, err := doc.Data()
	if err != nil {
		return nil, err
	}
	var out []bool
	err = walk(d, func(tc any) error {
		ok, evalErr := c.eval(ctx, tc)
		if evalErr != nil {
			return fmt.Errorf("condition %q on record %d: %w", c.Text, len(out)+1, evalErr)
		}
		out = append(out, ok)
		return nil
	})
	return out, err
}

// walk calls fn with an OTTL transform context for each record, in tree order.
func walk(d fixture.Data, fn func(any) error) error {
	switch d.Signal {
	case fixture.Logs:
		for _, rl := range d.Logs.ResourceLogs().All() {
			for _, sl := range rl.ScopeLogs().All() {
				for _, lr := range sl.LogRecords().All() {
					tc := ottllog.NewTransformContext(rl, sl, lr)
					err := fn(tc)
					tc.Close()
					if err != nil {
						return err
					}
				}
			}
		}
	case fixture.Traces:
		for _, rs := range d.Traces.ResourceSpans().All() {
			for _, ss := range rs.ScopeSpans().All() {
				for _, sp := range ss.Spans().All() {
					tc := ottlspan.NewTransformContext(rs, ss, sp)
					err := fn(tc)
					tc.Close()
					if err != nil {
						return err
					}
				}
			}
		}
	default:
		for _, rm := range d.Metrics.ResourceMetrics().All() {
			for _, sm := range rm.ScopeMetrics().All() {
				for _, m := range sm.Metrics().All() {
					for _, dp := range dataPoints(m) {
						tc := ottldatapoint.NewTransformContext(rm, sm, m, dp)
						err := fn(tc)
						tc.Close()
						if err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

func dataPoints(m pmetric.Metric) []any {
	var out []any
	switch m.Type() {
	case pmetric.MetricTypeGauge:
		for _, dp := range m.Gauge().DataPoints().All() {
			out = append(out, dp)
		}
	case pmetric.MetricTypeSum:
		for _, dp := range m.Sum().DataPoints().All() {
			out = append(out, dp)
		}
	case pmetric.MetricTypeHistogram:
		for _, dp := range m.Histogram().DataPoints().All() {
			out = append(out, dp)
		}
	case pmetric.MetricTypeExponentialHistogram:
		for _, dp := range m.ExponentialHistogram().DataPoints().All() {
			out = append(out, dp)
		}
	case pmetric.MetricTypeSummary:
		for _, dp := range m.Summary().DataPoints().All() {
			out = append(out, dp)
		}
	case pmetric.MetricTypeEmpty: // no data points
	}
	return out
}

// Set is the compiled expect block of a test.
type Set struct {
	Count *config.Count
	All   []*Condition
	Any   []*Condition
	None  []*Condition
}

// Failure is one unmet expectation.
type Failure struct {
	Kind      string   `json:"kind"` // count, all, any, none
	Condition string   `json:"condition,omitempty"`
	Message   string   `json:"message"`
	Examples  []string `json:"examples,omitempty"`
}

// CompileExpect parses every condition of an expect block.
func CompileExpect(sig fixture.Signal, e *config.Expect) (*Set, error) {
	s := &Set{Count: e.Count}
	for _, part := range []struct {
		texts config.Conditions
		dst   *[]*Condition
	}{{e.All, &s.All}, {e.Any, &s.Any}, {e.None, &s.None}} {
		for _, t := range part.texts {
			c, err := Compile(sig, t)
			if err != nil {
				return nil, err
			}
			*part.dst = append(*part.dst, c)
		}
	}
	return s, nil
}

// Check evaluates the set against doc and returns every unmet expectation.
func (s *Set) Check(ctx context.Context, doc fixture.Doc) ([]Failure, error) {
	records := doc.Records()
	n := len(records)
	var out []Failure
	if s.Count != nil && !s.Count.Allows(n) {
		out = append(out, Failure{Kind: "count", Message: fmt.Sprintf("got %d records, want %s", n, s.Count)})
	}
	type rule struct {
		kind  string
		conds []*Condition
		fails func(matched bool) bool // a record that fails the rule
	}
	for _, r := range []rule{
		{"all", s.All, func(m bool) bool { return !m }},
		{"none", s.None, func(m bool) bool { return m }},
	} {
		for _, c := range r.conds {
			m, err := c.Matches(ctx, doc)
			if err != nil {
				return nil, err
			}
			var bad []string
			for i, ok := range m {
				if r.fails(ok) {
					bad = append(bad, records[i].JSON())
				}
			}
			if len(bad) == 0 {
				continue
			}
			verb := "do not match"
			if r.kind == "none" {
				verb = "match"
			}
			out = append(out, Failure{Kind: r.kind, Condition: c.Text, Message: fmt.Sprintf("%d of %d records %s", len(bad), n, verb), Examples: first(bad)})
		}
	}
	for _, c := range s.Any {
		m, err := c.Matches(ctx, doc)
		if err != nil {
			return nil, err
		}
		hit := false
		for _, ok := range m {
			hit = hit || ok
		}
		if !hit {
			ex := make([]string, 0, MaxExamples)
			for _, r := range records {
				ex = append(ex, r.JSON())
			}
			out = append(out, Failure{Kind: "any", Condition: c.Text, Message: fmt.Sprintf("none of %d records match", n), Examples: first(ex)})
		}
	}
	return out, nil
}

func first(l []string) []string {
	if len(l) > MaxExamples {
		return l[:MaxExamples]
	}
	return l
}
