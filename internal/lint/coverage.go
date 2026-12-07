package lint

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/otelsight/otelsight/internal/assert"
	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

// Coverage is what the fixtures exercise in one pipeline.
type Coverage struct {
	Pipeline  string   `json:"pipeline"`
	Fixtures  int      `json:"fixtures"`
	RecordsIn int      `json:"records_in"`
	Steps     []Step   `json:"processors"`
	Routes    []Route  `json:"routes,omitempty"`
	Gaps      []string `json:"gaps,omitempty"` // what no fixture record reaches
}

// Step is one processor: the records that reach it and leave it, and how
// many records each of its conditions matches.
type Step struct {
	Component  string      `json:"component"`
	In         int         `json:"records_in"`
	Out        int         `json:"records_out"`
	Conditions []Condition `json:"conditions,omitempty"`
}

// Condition is one filter or transform condition and the records it matches.
type Condition struct {
	Text    string `json:"condition"`
	Matched int    `json:"matched"`
	Of      int    `json:"of"`
	Error   string `json:"error,omitempty"` // otelsight could not evaluate it
}

// Route is a pipeline a connector of this one feeds, and the records it got.
type Route struct {
	Pipeline string `json:"pipeline"`
	Records  int    `json:"records"`
}

// Covers runs the fixtures through each selected pipeline and reports what
// they exercise: records in and out of every processor, matches of every
// record level condition, and records per downstream pipeline.
func Covers(ctx context.Context, cfg *config.Collector, fixtures []fixture.Named, opts Options) ([]Coverage, error) {
	names := opts.Pipelines
	if len(names) == 0 {
		names = cfg.PipelineNames()
	}
	var out []Coverage
	for _, name := range names {
		p, err := cfg.Pipeline(name)
		if err != nil {
			return nil, err
		}
		sig := fixture.Signal(p.ID.Signal().String())
		var in []fixture.Named
		for _, f := range fixtures {
			if f.Signal == sig {
				in = append(in, f)
			}
		}
		if len(in) == 0 {
			continue
		}
		c, err := cover(ctx, cfg, p, sig, in, opts)
		if err != nil {
			return nil, fmt.Errorf("pipeline %s: %w", name, err)
		}
		out = append(out, c)
	}
	return out, nil
}

// ConditionTexts lists the record level OTTL conditions coverage evaluates
// in pipeline name, as {component, condition} pairs in processor order,
// without running anything. Nil when cfg lacks the pipeline.
func ConditionTexts(cfg *config.Collector, name string) [][2]string {
	p, err := cfg.Pipeline(name)
	if err != nil {
		return nil
	}
	sig := fixture.Signal(p.ID.Signal().String())
	var out [][2]string
	for _, id := range p.Processors {
		for _, c := range conditions(id, cfg.Processors[id], sig) {
			out = append(out, [2]string{id.String(), c.text})
		}
	}
	return out
}

func cover(ctx context.Context, cfg *config.Collector, p config.Pipeline, sig fixture.Signal, in []fixture.Named, opts Options) (Coverage, error) {
	name := p.ID.String()
	c := Coverage{Pipeline: name, Fixtures: len(in)}
	// docs[i] is the data as it reaches processor i; docs[len] leaves the last.
	docs := make([]fixture.Doc, len(p.Processors)+1)
	for i := range docs {
		d, err := run(ctx, cfg, p, p.Processors[:i], sig, in, opts)
		if err != nil {
			return c, err
		}
		docs[i] = d
	}
	c.RecordsIn = len(docs[0].Records())
	for i, id := range p.Processors {
		st := Step{Component: id.String(), In: len(docs[i].Records()), Out: len(docs[i+1].Records())}
		for _, cond := range conditions(id, cfg.Processors[id], sig) {
			cc := match(ctx, cond.text, docs[i])
			st.Conditions = append(st.Conditions, cc)
			if cc.Error == "" && cc.Matched == 0 && cc.Of > 0 {
				c.Gaps = append(c.Gaps, fmt.Sprintf("%s: no record matches %q", id, cond.text))
			}
		}
		c.Steps = append(c.Steps, st)
	}
	// Connectors: the whole graph, to count what reaches each pipeline they feed.
	feeds := false
	for _, id := range p.Exporters {
		if _, ok := cfg.Connectors[id]; ok {
			feeds = true
		}
	}
	if feeds {
		routes := map[string]int{}
		for _, f := range in {
			g, err := engine.Build(ctx, cfg, name, opts.Registry)
			if err != nil {
				return c, err
			}
			ds, _ := fixture.DecodeAll(f.Payloads) // run above decoded them already
			o, err := g.Run(ctx, ds, opts.Fixture)
			if err != nil {
				return c, fmt.Errorf("fixture %s: %w", f.Name, err)
			}
			for pipe, d := range o {
				if pipe != name {
					routes[pipe] += len(d.Records())
				}
			}
		}
		for pipe, n := range routes {
			c.Routes = append(c.Routes, Route{Pipeline: pipe, Records: n})
		}
		sort.Slice(c.Routes, func(i, j int) bool { return c.Routes[i].Pipeline < c.Routes[j].Pipeline })
		for _, r := range c.Routes {
			if r.Records == 0 {
				c.Gaps = append(c.Gaps, fmt.Sprintf("no record reaches %s", r.Pipeline))
			}
		}
	}
	return c, nil
}

// match counts the records of doc a condition matches.
func match(ctx context.Context, text string, doc fixture.Doc) Condition {
	total := len(doc.Records())
	c := Condition{Text: text, Of: total}
	comp, err := assert.Compile(doc.Signal, text)
	if err != nil {
		c.Error = errors.Unwrap(err).Error()
		return c
	}
	m, err := comp.Matches(ctx, doc)
	if err != nil {
		c.Error = err.Error()
		return c
	}
	for _, ok := range m {
		if ok {
			c.Matched++
		}
	}
	return c
}
