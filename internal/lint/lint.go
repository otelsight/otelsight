// Package lint checks a Collector config against fixtures: OTTL conditions
// that never or always match, attributes that do not exist in the data, high
// cardinality output and unsupported processors.
package lint

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pipeline"

	"github.com/otelsight/otelsight/internal/assert"
	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

// Severities.
const (
	Error   = "error"
	Warning = "warning"
)

// DefaultMaxDistinct is the distinct value count above which an output
// attribute is reported as high cardinality.
const DefaultMaxDistinct = 100

// Finding is one lint result.
type Finding struct {
	Rule      string `json:"rule"`
	Severity  string `json:"severity"`
	Pipeline  string `json:"pipeline,omitempty"`
	Component string `json:"component,omitempty"`
	Message   string `json:"message"`
}

func (f Finding) String() string {
	where := strings.TrimSpace(f.Pipeline + " " + f.Component)
	return fmt.Sprintf("%s %s [%s]: %s", strings.ToUpper(f.Severity), where, f.Rule, f.Message)
}

// Options control a lint run.
type Options struct {
	Pipelines   []string // empty: every pipeline that has fixtures of its signal
	MaxDistinct int
	Registry    engine.Registry
	Fixture     fixture.Options
}

// Run lints the selected pipelines.
func Run(ctx context.Context, cfg *config.Collector, fixtures []fixture.Named, opts Options) ([]Finding, error) {
	names := opts.Pipelines
	if len(names) == 0 {
		names = cfg.PipelineNames()
	}
	var out []Finding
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
		fs, err := lintPipeline(ctx, cfg, p, sig, in, opts)
		if err != nil {
			return nil, fmt.Errorf("pipeline %s: %w", name, err)
		}
		out = append(out, fs...)
	}
	return out, nil
}

func lintPipeline(ctx context.Context, cfg *config.Collector, p config.Pipeline, sig fixture.Signal, in []fixture.Named, opts Options) ([]Finding, error) {
	name := p.ID.String()
	var out []Finding
	for _, id := range p.Processors {
		if _, ok := opts.Registry.Processors[id.Type()]; !ok {
			out = append(out, Finding{
				Rule: "unsupported-processor", Severity: Error, Pipeline: name, Component: id.String(),
				Message: fmt.Sprintf("type %s is not in the otelsight registry; see %s", id.Type(), engine.DocsURL),
			})
		}
	}
	if len(out) > 0 {
		return out, nil // nothing else can run
	}
	raw, err := run(ctx, cfg, p, nil, sig, in, opts)
	if err != nil {
		return nil, err
	}
	out = append(out, processedFixtures(name, cfg, p, sig, raw)...)
	for i, id := range p.Processors {
		conds := conditions(id, cfg.Processors[id], sig)
		if len(conds) == 0 {
			continue
		}
		// The data as it reaches this processor: the pipeline cut before it.
		doc, cutErr := run(ctx, cfg, p, p.Processors[:i], sig, in, opts)
		if cutErr != nil {
			return nil, cutErr
		}
		total := len(doc.Records())
		present := presentKeys(doc)
		// A transform runs its statements in order: a condition may read what
		// an earlier one set, so its output counts too. A filter drops what
		// its conditions match, so only its input does.
		var after *fixture.Doc
		if slices.ContainsFunc(conds, func(c condition) bool { return !c.filter }) {
			a, afterErr := run(ctx, cfg, p, p.Processors[:i+1], sig, in, opts)
			if afterErr != nil {
				return nil, afterErr
			}
			after = &a
		}
		for _, c := range conds {
			known := present
			var then *fixture.Doc
			if !c.filter && after != nil {
				known, then = mergeKeys(present, presentKeys(*after)), after
			}
			out = append(out, checkCondition(ctx, name, id, c, doc, then, total)...)
			out = append(out, unknownAttributes(name, id, c.text, known)...)
		}
	}
	doc, err := run(ctx, cfg, p, p.Processors, sig, in, opts)
	if err != nil {
		return nil, err
	}
	out = append(out, cardinality(name, doc, opts.MaxDistinct)...)
	return out, nil
}

// run feeds every fixture through the pipeline with only the given
// processors and no connectors, and merges the outputs.
func run(ctx context.Context, cfg *config.Collector, p config.Pipeline, procs []component.ID, sig fixture.Signal, in []fixture.Named, opts Options) (fixture.Doc, error) {
	cut := *cfg
	cut.Pipelines = map[pipeline.ID]config.Pipeline{}
	cutP := p
	cutP.Processors = procs
	cutP.Exporters = nil
	cut.Pipelines[p.ID] = cutP
	var docs []fixture.Doc
	for _, f := range in {
		g, err := engine.Build(ctx, &cut, p.ID.String(), opts.Registry)
		if err != nil {
			return fixture.Doc{}, err
		}
		ds, _ := fixture.DecodeAll(f.Payloads) // fixtures come from ReadFile, which decoded them
		o, err := g.Run(ctx, ds, opts.Fixture)
		if err != nil {
			return fixture.Doc{}, fmt.Errorf("fixture %s: %w", f.Name, err)
		}
		docs = append(docs, o[p.ID.String()])
	}
	return fixture.Concat(sig, docs...).Normalize(opts.Fixture), nil
}

type condition struct {
	text   string
	filter bool // a filter condition: matching drops the record
}

// recordContexts are the OTTL contexts otelsight evaluates per record.
var recordContexts = map[fixture.Signal]string{fixture.Logs: "log", fixture.Traces: "span", fixture.Metrics: "datapoint"}

// conditions extracts the record level OTTL conditions of a filter or
// transform processor config.
func conditions(id component.ID, raw map[string]any, sig fixture.Signal) []condition {
	var out []condition
	switch id.Type().String() {
	case "filter":
		legacy := map[fixture.Signal][2]string{fixture.Logs: {"logs", "log_record"}, fixture.Traces: {"traces", "span"}, fixture.Metrics: {"metrics", "datapoint"}}[sig]
		sec, _ := raw[legacy[0]].(map[string]any)
		for _, c := range stringList(sec[legacy[1]]) {
			out = append(out, condition{text: c, filter: true})
		}
		for _, c := range contextual(raw[string(sig)[:len(sig)-1]+"_conditions"], recordContexts[sig], "conditions") {
			out = append(out, condition{text: c, filter: true})
		}
	case "transform":
		key := map[fixture.Signal]string{fixture.Logs: "log_statements", fixture.Traces: "trace_statements", fixture.Metrics: "metric_statements"}[sig]
		for _, c := range contextual(raw[key], recordContexts[sig], "conditions") {
			out = append(out, condition{text: c})
		}
		for _, st := range contextual(raw[key], recordContexts[sig], "statements") {
			if w := whereClause(st); w != "" {
				out = append(out, condition{text: w})
			}
		}
	}
	return out
}

// contextual collects field from the entries of a [{context, field: [...]}]
// list whose context is ctx.
func contextual(v any, ctx, field string) []string {
	l, _ := v.([]any)
	var out []string
	for _, e := range l {
		m, ok := e.(map[string]any)
		if !ok || m["context"] != ctx {
			continue
		}
		out = append(out, stringList(m[field])...)
	}
	return out
}

func stringList(v any) []string {
	l, _ := v.([]any)
	var out []string
	for _, e := range l {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// whereClause returns the condition after the first " where " outside
// string literals, or "".
func whereClause(st string) string {
	inStr := false
	for i := 0; i < len(st); i++ {
		switch {
		case st[i] == '\\' && inStr:
			i++
		case st[i] == '"':
			inStr = !inStr
		case !inStr && i+7 <= len(st) && st[i:i+7] == " where ":
			return st[i+7:]
		}
	}
	return ""
}

// checkCondition evaluates c on the records that reach the processor and,
// when then is set, on what the processor outputs: a condition that matches
// in either is alive.
func checkCondition(ctx context.Context, pipe string, id component.ID, c condition, doc fixture.Doc, then *fixture.Doc, total int) []Finding {
	if total == 0 {
		return nil
	}
	comp, err := assert.Compile(doc.Signal, c.text)
	if err != nil {
		return []Finding{{Rule: "ottl-unparsed", Severity: Warning, Pipeline: pipe, Component: id.String(), Message: fmt.Sprintf("otelsight could not evaluate %q: %v", c.text, errors.Unwrap(err))}}
	}
	count := func(d fixture.Doc) (int, error) {
		m, matchErr := comp.Matches(ctx, d)
		n := 0
		for _, ok := range m {
			if ok {
				n++
			}
		}
		return n, matchErr
	}
	n, err := count(doc)
	if err == nil && n == 0 && then != nil {
		n, err = count(*then)
	}
	if err != nil {
		return []Finding{{Rule: "ottl-unparsed", Severity: Warning, Pipeline: pipe, Component: id.String(), Message: err.Error()}}
	}
	switch {
	case n == 0:
		return []Finding{{Rule: "ottl-never-matches", Severity: Warning, Pipeline: pipe, Component: id.String(), Message: fmt.Sprintf("%q matches none of the %d records that reach it", c.text, total)}}
	case n == total && c.filter:
		return []Finding{{Rule: "ottl-always-matches", Severity: Warning, Pipeline: pipe, Component: id.String(), Message: fmt.Sprintf("%q matches all %d records that reach it: the filter drops everything", c.text, total)}}
	}
	return nil
}

var attrRef = regexp.MustCompile(`(?:\b(resource|scope|log|span|datapoint)\.)?\battributes\["([^"]+)"\]`)

// renames maps deprecated semantic convention attribute names to their
// current names (the HTTP, network and database migrations).
var renames = map[string]string{
	"http.method":          "http.request.method",
	"http.status_code":     "http.response.status_code",
	"http.url":             "url.full",
	"http.target":          "url.path",
	"http.scheme":          "url.scheme",
	"http.user_agent":      "user_agent.original",
	"http.client_ip":       "client.address",
	"http.flavor":          "network.protocol.version",
	"net.peer.name":        "server.address",
	"net.peer.port":        "server.port",
	"net.host.name":        "server.address",
	"net.host.port":        "server.port",
	"net.sock.peer.addr":   "network.peer.address",
	"net.sock.peer.port":   "network.peer.port",
	"net.protocol.name":    "network.protocol.name",
	"net.protocol.version": "network.protocol.version",
	"db.statement":         "db.query.text",
	"db.system":            "db.system.name",
	"db.name":              "db.namespace",
	"db.operation":         "db.operation.name",
}

// renamedFrom maps a current name back to the deprecated names it replaced.
var renamedFrom = func() map[string][]string {
	out := map[string][]string{}
	for old, cur := range renames {
		out[cur] = append(out[cur], old)
	}
	for _, olds := range out {
		sort.Strings(olds)
	}
	return out
}()

// renameHint points at the other name of a renamed semantic convention
// attribute: as a fix when the fixtures carry it, as a note otherwise.
func renameHint(key string, present map[string]bool) string {
	if cur := renames[key]; cur != "" {
		if present[cur] {
			return fmt.Sprintf("; the fixtures carry %q, its current semantic convention name: use that", cur)
		}
		return fmt.Sprintf("; it was renamed to %q in the semantic conventions", cur)
	}
	for _, old := range renamedFrom[key] {
		if present[old] {
			return fmt.Sprintf("; the fixtures carry %q, its older semantic convention name: the services still send that one", old)
		}
	}
	return ""
}

func presentKeys(doc fixture.Doc) map[fixture.Level]map[string]bool {
	out := map[fixture.Level]map[string]bool{fixture.ResourceLevel: {}, fixture.ScopeLevel: {}, fixture.RecordLevel: {}}
	for _, r := range doc.Records() {
		for l, m := range out {
			for k := range r.Attrs(l) {
				m[k] = true
			}
		}
	}
	return out
}

// mergeKeys returns the keys present in a or b, level by level.
func mergeKeys(a, b map[fixture.Level]map[string]bool) map[fixture.Level]map[string]bool {
	out := map[fixture.Level]map[string]bool{}
	for _, m := range []map[fixture.Level]map[string]bool{a, b} {
		for l, keys := range m {
			if out[l] == nil {
				out[l] = map[string]bool{}
			}
			maps.Copy(out[l], keys)
		}
	}
	return out
}

func unknownAttributes(pipe string, id component.ID, text string, present map[fixture.Level]map[string]bool) []Finding {
	var out []Finding
	for _, m := range attrRef.FindAllStringSubmatch(text, -1) {
		level := fixture.RecordLevel
		switch m[1] {
		case "resource":
			level = fixture.ResourceLevel
		case "scope":
			level = fixture.ScopeLevel
		}
		key := m[2]
		if present[level][key] {
			continue
		}
		msg := fmt.Sprintf("%s attribute %q is in no fixture record", level, key) + renameHint(key, present[level])
		out = append(out, Finding{Rule: "unknown-attribute", Severity: Warning, Pipeline: pipe, Component: id.String(), Message: msg})
	}
	return out
}

func cardinality(pipe string, doc fixture.Doc, maxDistinct int) []Finding {
	distinct := map[string]map[string]bool{}
	for _, r := range doc.Records() {
		for _, l := range []fixture.Level{fixture.ResourceLevel, fixture.ScopeLevel, fixture.RecordLevel} {
			for k, v := range r.Attrs(l) {
				key := string(l) + " " + k
				if distinct[key] == nil {
					distinct[key] = map[string]bool{}
				}
				distinct[key][v] = true
			}
		}
	}
	var keys []string
	for k, vs := range distinct {
		if len(vs) > maxDistinct {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []Finding
	for _, k := range keys {
		out = append(out, Finding{
			Rule: "high-cardinality", Severity: Warning, Pipeline: pipe,
			Message: fmt.Sprintf("%s attribute has %d distinct values in the output (more than %d)", k, len(distinct[k]), maxDistinct),
		})
	}
	return out
}

// Failed reports whether findings should fail the run: any error, or with
// strict any warning.
func Failed(fs []Finding, strict bool) bool {
	for _, f := range fs {
		if f.Severity == Error || strict {
			return true
		}
	}
	return false
}

// write is an attribute value a processor writes, as configured.
type write struct {
	level fixture.Level
	key   string
	value string
}

var setLiteral = regexp.MustCompile(`^\s*set\(\s*(resource\.)?attributes\["([^"]+)"\]\s*,\s*"((?:[^"\\]|\\.)*)"\s*\)`)

// writes lists the literal string values a processor sets: attributes and
// resource insert or upsert actions, and transform set() statements.
func writes(id component.ID, raw map[string]any, sig fixture.Signal) []write {
	var out []write
	switch id.Type().String() {
	case "attributes", "resource":
		level := fixture.RecordLevel
		if id.Type().String() == "resource" {
			level = fixture.ResourceLevel
		}
		actions, _ := raw["attributes"].([]any)
		if level == fixture.RecordLevel {
			actions, _ = raw["actions"].([]any)
		}
		for _, a := range actions {
			m, _ := a.(map[string]any)
			key, _ := m["key"].(string)
			value, ok := m["value"].(string)
			if act := m["action"]; ok && key != "" && (act == "insert" || act == "upsert") {
				out = append(out, write{level, key, value})
			}
		}
	case "transform":
		stmtKey := map[fixture.Signal]string{fixture.Logs: "log_statements", fixture.Traces: "trace_statements", fixture.Metrics: "metric_statements"}[sig]
		for _, ctxName := range []string{recordContexts[sig], "resource"} {
			for _, st := range contextual(raw[stmtKey], ctxName, "statements") {
				m := setLiteral.FindStringSubmatch(st)
				if m == nil {
					continue
				}
				level := fixture.RecordLevel
				if m[1] != "" || ctxName == "resource" {
					level = fixture.ResourceLevel
				}
				out = append(out, write{level, m[2], strings.ReplaceAll(m[3], `\"`, `"`)})
			}
		}
	}
	return out
}

// processedFixtures warns when every fixture record already holds a value a
// processor of the pipeline writes: the fixtures were likely recorded after
// the processors (the pipeline's output), so the tests would not see what
// the processors do.
func processedFixtures(pipe string, cfg *config.Collector, p config.Pipeline, sig fixture.Signal, in fixture.Doc) []Finding {
	recs := in.Records()
	if len(recs) == 0 {
		return nil
	}
	var out []Finding
	for _, id := range p.Processors {
		for _, w := range writes(id, cfg.Processors[id], sig) {
			all := true
			for _, r := range recs {
				if v, ok := r.Attrs(w.level)[w.key]; !ok || v != w.value {
					all = false
					break
				}
			}
			if all {
				out = append(out, Finding{
					Rule: "fixture-processed", Severity: Warning, Pipeline: pipe, Component: id.String(),
					Message: fmt.Sprintf("every fixture record already has %s attribute %s=%q, the value %s writes: the fixtures look like this pipeline's output, not its input; record what enters the processors (docs/getting-real-telemetry.md)", w.level, w.key, w.value, id),
				})
			}
		}
	}
	return out
}
