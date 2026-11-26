// Package runner executes the tests of a test file: fixture through the
// pipeline, then expectations and snapshots.
package runner

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/paulojmdias/pipetest/internal/assert"
	"github.com/paulojmdias/pipetest/internal/config"
	"github.com/paulojmdias/pipetest/internal/engine"
	"github.com/paulojmdias/pipetest/internal/fixture"
	"github.com/paulojmdias/pipetest/internal/snapshot"
)

// Status is the outcome of a test.
type Status string

// The test outcomes.
const (
	Pass  Status = "pass"
	Fail  Status = "fail"
	Error Status = "error" // the test could not run: config, fixture or condition errors
)

// Options control a run.
type Options struct {
	Update   bool           // rewrite golden files
	Filter   *regexp.Regexp // run only tests whose name matches
	Fixture  fixture.Options
	Registry engine.Registry
	Note     func(string) // receives each info line once
}

// Result is the outcome of one test.
type Result struct {
	Name     string
	Pipeline string
	Status   Status
	Duration time.Duration
	Failures []assert.Failure
	Snapshot *snapshot.Result
	Err      error
	Output   fixture.Doc
}

// now is the clock for durations.
var now = time.Now

// Run executes every test of f, in file order. The error is for the file
// itself, such as a Collector config that does not load.
func Run(ctx context.Context, f *config.File, opts Options) ([]Result, error) {
	cfg, err := config.Load(ctx, f.Path(f.Config), f.Set)
	if err != nil {
		return nil, err
	}
	noted := map[string]bool{}
	note := func(s string) {
		if !noted[s] && opts.Note != nil {
			noted[s] = true
			opts.Note(s)
		}
	}
	if cfg.Source != "" {
		note("config from " + cfg.Source)
	}
	var out []Result
	for _, t := range f.Tests {
		if opts.Filter != nil && !opts.Filter.MatchString(t.Name) {
			continue
		}
		start := now()
		r := runOne(ctx, cfg, f, t, opts, note)
		r.Duration = now().Sub(start)
		out = append(out, r)
	}
	return out, nil
}

func runOne(ctx context.Context, cfg *config.Collector, f *config.File, t config.Test, opts Options, note func(string)) Result {
	r := Result{Name: t.Name, Pipeline: t.Pipeline}
	doc, _, err := Output(ctx, cfg, f, t, opts, note)
	if err != nil {
		r.Status, r.Err = Error, fmt.Errorf("test %q: %w", t.Name, err)
		return r
	}
	r.Output = doc
	if t.Expect != nil {
		set, err := assert.CompileExpect(doc.Signal, t.Expect)
		if err != nil {
			r.Status, r.Err = Error, fmt.Errorf("test %q: %w", t.Name, err)
			return r
		}
		if r.Failures, err = set.Check(ctx, doc); err != nil {
			r.Status, r.Err = Error, fmt.Errorf("test %q: %w", t.Name, err)
			return r
		}
	}
	if t.Snapshot != "" {
		s, err := snapshot.Check(f.Path(t.Snapshot), t.Snapshot, doc.Pretty(), opts.Update)
		if err != nil {
			r.Status, r.Err = Error, fmt.Errorf("test %q: %w", t.Name, err)
			return r
		}
		r.Snapshot = &s
	}
	r.Status = Pass
	if len(r.Failures) > 0 || (r.Snapshot != nil && !r.Snapshot.OK()) {
		r.Status = Fail
	}
	return r
}

// Output runs a test's fixture through its pipeline and returns the
// normalized output of the test's output pipeline (default: its pipeline)
// and the number of input records.
func Output(ctx context.Context, cfg *config.Collector, f *config.File, t config.Test, opts Options, note func(string)) (fixture.Doc, int, error) {
	g, err := engine.Build(ctx, cfg, t.Pipeline, opts.Registry)
	if err != nil {
		return fixture.Doc{}, 0, err
	}
	for _, n := range g.Notes {
		note(n)
	}
	data, label, err := input(f, t)
	if err != nil {
		return fixture.Doc{}, 0, err
	}
	if data[0].Signal != g.Signal {
		return fixture.Doc{}, 0, fmt.Errorf("fixture %s is %s but pipeline %s takes %s", label, data[0].Signal, t.Pipeline, g.Signal)
	}
	in := 0
	for _, d := range data {
		in += d.Count()
	}
	out, err := g.Run(ctx, data, opts.Fixture)
	if err != nil {
		return fixture.Doc{}, 0, err
	}
	name := t.Pipeline
	if t.Output != "" {
		name = t.Output
	}
	doc, ok := out[name]
	if !ok {
		return fixture.Doc{}, 0, fmt.Errorf("output pipeline %q is not reachable from pipeline %s through connectors", name, t.Pipeline)
	}
	return doc, in, nil
}

// input reads a test's fixture: the inline data, or the input file.
func input(f *config.File, t config.Test) ([]fixture.Data, string, error) {
	if t.Data != nil {
		d, err := t.Data.Data()
		if err != nil {
			return nil, "", fmt.Errorf("data: %w", err)
		}
		return []fixture.Data{d}, "data", nil
	}
	ps, err := fixture.ReadFile(f.Path(t.Input))
	if err != nil {
		return nil, "", err
	}
	data, err := fixture.DecodeAll(ps)
	if err != nil {
		return nil, "", fmt.Errorf("fixture %s: %w", t.Input, err)
	}
	return data, t.Input, nil
}
