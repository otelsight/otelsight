// Package differential checks otelsight against the real Collector: the same
// fixtures through the same processors and connectors, in otelcol-contrib at
// the release otelsight is built with and in otelsight's engine, must give
// the same output. scripts/differential.sh runs it in three steps (prepare,
// run the Collector, compare); without OTELSIGHT_DIFFERENTIAL it is skipped.
package differential

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

// cases are example configs and their fixtures, relative to the repository.
var cases = []struct {
	name, config string
	fixtures     []string
}{
	{"basic", "examples/basic/collector.yaml", []string{"examples/basic/fixtures/mixed.otlp.json", "examples/basic/fixtures/spans.yaml"}},
	{"basic-filter-broad", "examples/basic/collector.filter-broad.yaml", []string{"examples/basic/fixtures/mixed.otlp.json"}},
	{"connectors", "examples/connectors/collector.yaml", []string{"examples/connectors/fixtures/logs.otlp.json", "examples/connectors/fixtures/metrics.otlp.json", "examples/connectors/fixtures/spans.otlp.json"}},
	{"regressions-base", "examples/regressions/base.yaml", []string{"examples/regressions/fixtures/checkout.otlp.json"}},
	{"regressions-error-drop", "examples/regressions/error-drop/collector.yaml", []string{"examples/regressions/fixtures/checkout.otlp.json"}},
}

// excluded are component types whose output depends on time or chance, not
// only on the input: they are removed from both sides and named in the log.
var excluded = []string{"spanmetrics", "probabilistic_sampler", "tail_sampling", "logdedup", "interval"}

var root = filepath.Join("..", "..")

func TestDifferential(t *testing.T) {
	mode, dir := os.Getenv("OTELSIGHT_DIFFERENTIAL"), os.Getenv("OTELSIGHT_DIFFERENTIAL_DIR")
	if mode == "" || dir == "" {
		t.Skip("set OTELSIGHT_DIFFERENTIAL=prepare|compare and OTELSIGHT_DIFFERENTIAL_DIR, or run scripts/differential.sh")
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			work := filepath.Join(dir, c.name)
			switch mode {
			case "prepare":
				prepare(t, work, c.config, c.fixtures)
			case "compare":
				compare(t, work)
			default:
				t.Fatalf("OTELSIGHT_DIFFERENTIAL=%q: want prepare or compare", mode)
			}
		})
	}
}

// prepare writes work/config.yaml (the example with an otlpjsonfile
// receiver per signal, a file exporter per pipeline and the excluded
// components removed) and work/in/<signal>.jsonl.
func prepare(t *testing.T, work, cfgPath string, fixtures []string) {
	if err := os.MkdirAll(filepath.Join(work, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	lines := map[string]*bytes.Buffer{}
	for _, f := range fixtures {
		ps, err := fixture.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			b := lines[string(p.Signal)]
			if b == nil {
				b = &bytes.Buffer{}
				lines[string(p.Signal)] = b
			}
			if err := json.Compact(b, p.JSON); err != nil {
				t.Fatal(err)
			}
			b.WriteByte('\n')
		}
	}
	for sig, b := range lines {
		write(t, filepath.Join(work, "in", sig+".jsonl"), b.Bytes())
	}
	raw, err := os.ReadFile(filepath.Join(root, cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err = yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	connectors := mapOf(cfg["connectors"])
	processors := mapOf(cfg["processors"])
	wasConnector := map[string]bool{}
	for id := range connectors {
		wasConnector[id] = true
	}
	var removed []string
	isExcluded := func(id string) bool {
		typ, _, _ := strings.Cut(id, "/")
		return slices.Contains(excluded, typ)
	}
	for id := range connectors {
		if isExcluded(id) {
			delete(connectors, id)
			removed = append(removed, "connector "+id)
		}
	}
	for id := range processors {
		if isExcluded(id) {
			delete(processors, id)
			removed = append(removed, "processor "+id)
		}
	}
	keep := func(ids []any, ok func(string) bool) []any {
		var out []any
		for _, id := range ids {
			if ok(fmt.Sprint(id)) {
				out = append(out, id)
			}
		}
		return out
	}
	isConnector := func(id string) bool { _, ok := connectors[id]; return ok }
	service := mapOf(cfg["service"])
	pipelines := mapOf(service["pipelines"])
	receivers := map[string]any{}
	exporters := map[string]any{}
	for name, v := range pipelines {
		p := mapOf(v)
		sig, _, _ := strings.Cut(name, "/")
		recv := keep(list(p["receivers"]), isConnector)
		if len(keep(list(p["receivers"]), func(id string) bool { return !wasConnector[id] })) > 0 { // a receiver of its own
			if lines[sig] == nil {
				delete(pipelines, name)
				removed = append(removed, "pipeline "+name+" (no fixture of its signal)")
				continue
			}
			id := "otlpjsonfile/" + sig
			receivers[id] = map[string]any{"include": []any{filepath.Join(work, "in", sig+".jsonl")}, "start_at": "beginning", "include_file_name": false}
			recv = append(recv, id)
		}
		if len(recv) == 0 {
			delete(pipelines, name)
			removed = append(removed, "pipeline "+name+" (only fed by excluded connectors)")
			continue
		}
		p["receivers"] = recv
		p["processors"] = keep(list(p["processors"]), func(id string) bool { return !isExcluded(id) })
		file := "file/" + strings.ReplaceAll(name, "/", "_")
		exporters[file] = map[string]any{"path": filepath.Join(work, "out", strings.ReplaceAll(name, "/", "_")+".json"), "format": "json"}
		p["exporters"] = append(keep(list(p["exporters"]), isConnector), file)
	}
	cfg["receivers"], cfg["exporters"] = receivers, exporters
	delete(cfg, "extensions")
	delete(service, "extensions")
	service["telemetry"] = map[string]any{"logs": map[string]any{"level": "warn"}, "metrics": map[string]any{"level": "none"}}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(work, "config.yaml"), out)
	sort.Strings(removed)
	write(t, filepath.Join(work, "excluded.txt"), []byte(strings.Join(removed, "\n")))
}

// compare runs work/config.yaml in otelsight's engine on work/in and checks
// each pipeline's output against what the Collector wrote to work/out.
func compare(t *testing.T, work string) {
	if ex, _ := os.ReadFile(filepath.Join(work, "excluded.txt")); len(ex) > 0 {
		t.Logf("excluded: %s", strings.ReplaceAll(string(ex), "\n", "; "))
	}
	cfg, err := config.Load(t.Context(), filepath.Join(work, "config.yaml"), nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := fixture.Options{IgnoreObservedTime: true}
	got := map[string][]fixture.Doc{}
	for _, name := range cfg.PipelineNames() {
		p, _ := cfg.Pipeline(name)
		var own bool
		for _, r := range p.Receivers {
			if _, ok := cfg.Connectors[r]; !ok {
				own = true
			}
		}
		if !own {
			continue
		}
		sig := fixture.Signal(p.ID.Signal().String())
		ps, err := fixture.ReadFile(filepath.Join(work, "in", string(sig)+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		in, _ := fixture.DecodeAll(ps)
		g, err := engine.Build(t.Context(), cfg, name, engine.Default())
		if err != nil {
			t.Fatal(err)
		}
		out, err := g.Run(t.Context(), in, opts)
		if err != nil {
			t.Fatal(err)
		}
		for pipe, d := range out {
			got[pipe] = append(got[pipe], d)
		}
	}
	for _, name := range cfg.PipelineNames() {
		p, _ := cfg.Pipeline(name)
		sig := fixture.Signal(p.ID.Signal().String())
		connectorFed := true
		for _, r := range p.Receivers {
			if _, ok := cfg.Connectors[r]; !ok {
				connectorFed = false
			}
		}
		var payloads [][]byte
		if b, err := os.ReadFile(filepath.Join(work, "out", strings.ReplaceAll(name, "/", "_")+".json")); err == nil {
			for l := range bytes.SplitSeq(bytes.TrimSpace(b), []byte("\n")) {
				if len(l) > 0 {
					payloads = append(payloads, l)
				}
			}
		}
		want, err := fixture.NewDoc(sig, payloads...)
		if err != nil {
			t.Fatalf("%s: collector output: %v", name, err)
		}
		a := records(fixture.Concat(sig, got[name]...).Normalize(opts), connectorFed)
		b := records(want.Normalize(opts), connectorFed)
		if strings.Join(a, "\n") != strings.Join(b, "\n") {
			t.Errorf("%s: otelsight and otelcol-contrib differ\notelsight (%d records):\n%s\notelcol-contrib (%d records):\n%s",
				name, len(a), strings.Join(a, "\n"), len(b), strings.Join(b, "\n"))
		} else {
			t.Logf("%s: %d records, identical", name, len(a))
		}
	}
}

// records renders each record canonically, sorted. Connectors stamp their
// metrics with the wall clock: their timestamps are masked.
func records(d fixture.Doc, connectorFed bool) []string {
	var out []string
	for _, r := range d.Records() {
		item := map[string]any{}
		for k, v := range r.Item {
			if k == "observedTimeUnixNano" || (connectorFed && strings.HasSuffix(k, "TimeUnixNano")) {
				continue
			}
			item[k] = v
		}
		metric := map[string]any{}
		for k, v := range r.Metric {
			switch k {
			case "gauge", "sum", "histogram", "exponentialHistogram", "summary":
				m := map[string]any{}
				for kk, vv := range mapOf(v) {
					if kk != "dataPoints" {
						m[kk] = vv
					}
				}
				metric[k] = m
			default:
				metric[k] = v
			}
		}
		out = append(out, fixture.Canonical(map[string]any{"resource": r.Resource, "scope": r.Scope, "metric": metric, "item": item}))
	}
	sort.Strings(out)
	return out
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
