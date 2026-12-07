package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/confmap"
)

const collectorYAML = `
receivers:
  otlp: {}
processors:
  batch: {}
  filter/health:
    error_mode: ${env:OTELSIGHT_MODE}
connectors:
  forward: {}
exporters:
  debug: {}
service:
  pipelines:
    logs/app:
      receivers: [otlp]
      processors: [filter/health, batch]
      exporters: [debug, forward]
    logs/out:
      receivers: [forward]
      exporters: [debug]
`

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func errContains(err error, want string) bool {
	if want == "" {
		return err == nil
	}
	return err != nil && strings.Contains(err.Error(), want)
}

func TestSetURI(t *testing.T) {
	got, err := SetURI("processors.batch.timeout = 2s")
	if err != nil || got != "yaml:processors::batch::timeout: 2s" {
		t.Errorf("SetURI = %q, %v", got, err)
	}
	if _, err := SetURI("nope"); !errContains(err, "missing equal sign") {
		t.Errorf("SetURI(nope) = %v", err)
	}
}

func TestLoad(t *testing.T) {
	t.Setenv("OTELSIGHT_MODE", "ignore")
	p := writeFile(t, t.TempDir(), "c.yaml", collectorYAML)
	c, err := Load(t.Context(), p, []string{"processors::filter/health::error_mode=silent", "processors.batch.timeout=2s"})
	if err != nil {
		t.Fatal(err)
	}
	pl, err := c.Pipeline("logs/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Processors) != 2 || pl.Processors[0].String() != "filter/health" || len(pl.Exporters) != 2 || len(pl.Receivers) != 1 {
		t.Errorf("pipeline = %+v", pl)
	}
	for id, cfg := range c.Processors {
		if id.String() == "filter/health" && cfg["error_mode"] != "silent" {
			t.Errorf("--set not applied: %v", cfg)
		}
		if id.String() == "batch" && cfg["timeout"] != "2s" {
			t.Errorf("dotted --set not applied: %v", cfg)
		}
	}
	if len(c.Connectors) != 1 {
		t.Errorf("connectors = %v", c.Connectors)
	}
	if got := strings.Join(c.PipelineNames(), ","); got != "logs/app,logs/out" {
		t.Errorf("PipelineNames = %s", got)
	}
	if _, err := c.Pipeline("traces"); !errContains(err, `pipeline "traces" is not in service::pipelines (have logs/app, logs/out)`) {
		t.Errorf("missing pipeline: %v", err)
	}
	if _, err := c.Pipeline("bogus"); !errContains(err, `pipeline "bogus"`) {
		t.Errorf("bad pipeline id: %v", err)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	ok := writeFile(t, dir, "ok.yaml", collectorYAML)
	for _, tc := range []struct {
		name, content, err string
		sets               []string
	}{
		{"missing file", "", "config", nil},
		{"bad set", collectorYAML, "missing equal sign", []string{"x"}},
		{"no pipelines", "receivers: {}\n", "service::pipelines is missing", nil},
		{"bad processor id", "processors:\n  'bad type': {}\nservice: {pipelines: {}}\n", `processors "bad type"`, nil},
		{"bad connector id", "connectors:\n  'bad type': {}\nservice: {pipelines: {}}\n", `connectors "bad type"`, nil},
		{"bad exporter id", "exporters:\n  'bad type': {}\nservice: {pipelines: {}}\n", `exporters "bad type"`, nil},
		{"bad pipeline id", "service:\n  pipelines:\n    nosignal: {}\n", `pipeline "nosignal"`, nil},
		{"bad processor ref", "service:\n  pipelines:\n    logs:\n      processors: ['bad type']\n", "pipeline logs processors", nil},
		{"pipeline list is a string", "service:\n  pipelines:\n    logs:\n      processors: batch\n", "pipeline logs processors: want a list", nil},
		{"pipeline is a list", "service:\n  pipelines:\n    logs: [batch]\n", "pipeline logs: want a map", nil},
		{"section is a list", "processors: [batch]\nservice: {pipelines: {}}\n", "processors: want a map", nil},
		{"component is a scalar", "processors:\n  batch: 5\nservice: {pipelines: {}}\n", "processors batch: want a map", nil},
		{"undefined exporter", "service:\n  pipelines:\n    logs:\n      exporters: [otlp]\n", `pipeline logs: references exporter "otlp" which is not configured`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, "missing.yaml")
			if tc.content != "" {
				p = writeFile(t, dir, "c.yaml", tc.content)
			}
			if _, err := Load(ctx, p, tc.sets); !errContains(err, tc.err) {
				t.Errorf("Load = %v, want %q", err, tc.err)
			}
		})
	}
	t.Run("abs", func(t *testing.T) {
		defer func(f func(string) (string, error)) { absPath = f }(absPath)
		absPath = func(string) (string, error) { return "", errors.New("no cwd") }
		if _, err := Load(ctx, ok, nil); !errContains(err, "no cwd") {
			t.Errorf("Load = %v", err)
		}
		if _, err := ReadTestFile(writeFile(t, dir, "t.yaml", testFileYAML)); !errContains(err, "no cwd") {
			t.Errorf("ReadTestFile = %v", err)
		}
	})
	t.Run("resolver", func(t *testing.T) {
		defer func(f func(confmap.ResolverSettings) (*confmap.Resolver, error)) { newResolver = f }(newResolver)
		newResolver = func(confmap.ResolverSettings) (*confmap.Resolver, error) { return nil, errors.New("no resolver") }
		if _, err := Load(ctx, ok, nil); !errContains(err, "no resolver") {
			t.Errorf("Load = %v", err)
		}
	})
}

const testFileYAML = `config: collector.yaml
set: ["processors.batch.timeout=1s"]
tests:
  - name: one
    pipeline: logs/app
    input: fixtures/a.json
    expect:
      count: 0
      all: 'attributes["a"] == nil'
      any: ['true', 'false']
  - name: two
    pipeline: logs/app
    input: /abs/b.json
    snapshot: golden/two.json
`

func TestReadTestFile(t *testing.T) {
	dir := t.TempDir()
	f, err := ReadTestFile(writeFile(t, dir, "otelsight.yaml", testFileYAML))
	if err != nil {
		t.Fatal(err)
	}
	if f.Dir != dir || f.Path("collector.yaml") != filepath.Join(dir, "collector.yaml") || f.Path("/abs/b.json") != "/abs/b.json" {
		t.Errorf("paths: %s %s", f.Dir, f.Path("collector.yaml"))
	}
	e := f.Tests[0].Expect
	if *e.Count.Min != 0 || *e.Count.Max != 0 || len(e.All) != 1 || len(e.Any) != 2 || len(f.Set) != 1 {
		t.Errorf("expect = %+v", e)
	}
	if _, err := ReadTestFile(filepath.Join(dir, "missing.yaml")); !errContains(err, "test file:") {
		t.Errorf("missing: %v", err)
	}
	if _, err := ReadTestFile(writeFile(t, dir, "bad.yaml", "tests: [")); !errContains(err, "test file "+dir) {
		t.Errorf("bad: %v", err)
	}
}

func TestParseTestFileErrors(t *testing.T) {
	test := func(extra string) string {
		return "config: c.yaml\ntests:\n  - name: t\n    pipeline: logs\n    input: f.json\n" + extra
	}
	for _, tc := range []struct{ name, in, err string }{
		{"unknown top key", "config: c\nbogus: 1\ntests: []\n", `line 2: unknown key "bogus" in file (allowed: config, set, collector_version, tests)`},
		{"unknown test key", test("    inptu: x\n    snapshot: s\n"), `unknown key "inptu" in test (allowed: name, pipeline, input, data, output, expect, snapshot)`},
		{"unknown expect key", test("    expect:\n      alll: x\n"), `unknown key "alll" in expect (allowed: count, all, any, none)`},
		{"other type error", "config: [1]\ntests: []\n", "cannot construct !!seq into string"},
		{"syntax", "config: [", "yaml"},
		{"no config", "tests: []\n", "config is required"},
		{"no tests", "config: c\n", "tests is empty"},
		{"no name", "config: c\ntests:\n  - pipeline: logs\n", "tests[0]: name is required"},
		{"duplicate", test("    snapshot: s\n  - name: t\n    pipeline: logs\n    input: f\n    snapshot: s\n"), `test "t": name is used twice`},
		{"no pipeline", "config: c\ntests:\n  - name: t\n", `test "t": pipeline is required`},
		{"no input", "config: c\ntests:\n  - name: t\n    pipeline: logs\n", `test "t": input or data is required`},
		{"input and data", "config: c\ntests:\n  - name: t\n    pipeline: logs\n    input: f\n    data: {logs: [{}]}\n    snapshot: s\n", `test "t": set input or data, not both`},
		{"unknown data key", "config: c\ntests:\n  - name: t\n    pipeline: logs\n    data: {logs: [{bdy: x}]}\n    snapshot: s\n", `line 5: unknown key "bdy" in data log (allowed: body, severity, severity_number, severity_text, attributes, time, trace_id, span_id, resource)`},
		{"unknown data root key", "config: c\ntests:\n  - name: t\n    pipeline: logs\n    data: {log: []}\n    snapshot: s\n", `unknown key "log" in data (allowed: resource, scope, logs, spans, metrics)`},
		{"no checks", test(""), `test "t": needs expect and/or snapshot`},
		{"condition map", test("    expect:\n      all: {a: 1}\n"), "a condition is a string or a list of strings"},
		{"count string", test("    expect:\n      count: many\n"), "count is an int or {min, max}"},
		{"count list", test("    expect:\n      count: [1]\n"), "count is an int or {min, max}"},
		{"count bad min", test("    expect:\n      count: {min: x}\n"), "count.min must be an int"},
		{"count unknown", test("    expect:\n      count: {least: 1}\n"), `unknown key "least" in count (allowed: min, max)`},
		{"count empty", test("    expect:\n      count: {}\n"), "count needs min and/or max"},
		{"expect empty", test("    expect: {}\n"), `test "t": expect checks nothing: set count, all, any or none`},
		{"expect empty lists", test("    expect: {all: [], none: []}\n"), `test "t": expect checks nothing`},
		{"expect empty with snapshot", test("    snapshot: s\n    expect: {}\n"), `test "t": expect checks nothing`},
		{"count negative", test("    expect:\n      count: -1\n"), "line 7: count must be 0 or more"},
		{"count max negative", test("    expect:\n      count: {max: -2}\n"), "count.max must be 0 or more"},
		{"count min over max", test("    expect:\n      count: {min: 5, max: 2}\n"), "count min 5 is more than max 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseTestFile([]byte(tc.in)); !errContains(err, tc.err) {
				t.Errorf("ParseTestFile = %v, want %q", err, tc.err)
			}
		})
	}
}

func TestCount(t *testing.T) {
	one, two := 1, 2
	for _, tc := range []struct {
		c     Count
		s     string
		allow []int
		deny  []int
	}{
		{Count{Min: &one, Max: &one}, "1", []int{1}, []int{0, 2}},
		{Count{Min: &one, Max: &two}, "between 1 and 2", []int{1, 2}, []int{0, 3}},
		{Count{Min: &one}, "at least 1", []int{1, 9}, []int{0}},
		{Count{Max: &one}, "at most 1", []int{0, 1}, []int{2}},
	} {
		if tc.c.String() != tc.s {
			t.Errorf("String = %q, want %q", tc.c.String(), tc.s)
		}
		for _, n := range tc.allow {
			if !tc.c.Allows(n) {
				t.Errorf("%s denies %d", tc.s, n)
			}
		}
		for _, n := range tc.deny {
			if tc.c.Allows(n) {
				t.Errorf("%s allows %d", tc.s, n)
			}
		}
	}
	f, err := ParseTestFile([]byte("config: c\ntests:\n  - name: t\n    pipeline: logs\n    input: f\n    expect:\n      count: {min: 1, max: 2}\n"))
	if err != nil || f.Tests[0].Expect.Count.String() != "between 1 and 2" {
		t.Errorf("count {min, max}: %v", err)
	}
}

func TestEmpty(t *testing.T) {
	if c := Empty(); len(c.PipelineNames()) != 0 || c.Processors == nil {
		t.Errorf("Empty = %+v", c)
	}
}
