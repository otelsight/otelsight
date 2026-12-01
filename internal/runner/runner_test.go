package runner

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

const collector = `
processors:
  batch: {}
  filter:
    logs:
      log_record: ['attributes["url.path"] == "/healthz"']
connectors:
  forward: {}
service:
  pipelines:
    logs:
      processors: [filter, batch]
      exporters: [forward]
    logs/out:
      receivers: [forward]
    traces: {}
`

const logs = `{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{},"logRecords":[{"timeUnixNano":"1","attributes":[{"key":"url.path","value":{"stringValue":"/healthz"}}]},{"timeUnixNano":"2","body":{"stringValue":"ok"}}]}]}]}`

func setup(t *testing.T, tests string) *config.File {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"collector.yaml": collector,
		"logs.json":      logs,
		"bad.json":       "{",
		"bad-pdata.json": `{"resourceLogs":[{"resource":{"attributes":"x"}}]}`,
		"otelsight.yaml": "config: collector.yaml\ntests:\n" + tests,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := config.ReadTestFile(filepath.Join(dir, "otelsight.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func opts() Options {
	return Options{Registry: engine.Default(), Fixture: fixture.Options{IgnoreObservedTime: true}}
}

func TestRun(t *testing.T) {
	f := setup(t, `
  - name: pass
    pipeline: logs
    input: logs.json
    expect: {count: 1, all: 'body == "ok"'}
  - name: fail
    pipeline: logs
    input: logs.json
    expect: {count: 2}
  - name: connector output
    pipeline: logs
    input: logs.json
    output: logs/out
    expect: {count: 1}
  - name: snapshot
    pipeline: logs
    input: logs.json
    snapshot: golden/s.json
  - name: skipped by filter
    pipeline: logs
    input: logs.json
    expect: {count: 0}
`)
	var notes []string
	o := opts()
	o.Note = func(s string) { notes = append(notes, s) }
	o.Filter = regexp.MustCompile(`^(pass|fail|connector output|snapshot)$`)
	rs, err := Run(context.Background(), f, o)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, r := range rs {
		got += r.Name + "=" + string(r.Status) + ";"
	}
	if got != "pass=pass;fail=fail;connector output=pass;snapshot=fail;" {
		t.Errorf("results: %s", got)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "batch") {
		t.Errorf("notes = %v", notes)
	}
	if rs[3].Snapshot.Path != "golden/s.json" || !rs[3].Snapshot.Missing {
		t.Errorf("snapshot = %+v", rs[3].Snapshot)
	}
	o.Update = true
	o.Note = nil
	rs, _ = Run(context.Background(), f, o)
	if rs[3].Status != Pass || !rs[3].Snapshot.Updated {
		t.Errorf("update: %+v", rs[3])
	}
}

func TestRunDuration(t *testing.T) {
	defer func() { now = time.Now }()
	tick := time.Unix(0, 0)
	now = func() time.Time { tick = tick.Add(time.Second); return tick }
	f := setup(t, "  - {name: t, pipeline: logs, input: logs.json, expect: {count: 1}}\n")
	rs, err := Run(context.Background(), f, opts())
	if err != nil || rs[0].Duration != time.Second {
		t.Errorf("duration = %v, %v", rs[0].Duration, err)
	}
}

func TestRunData(t *testing.T) {
	f := setup(t, "  - {name: t, pipeline: logs, data: {logs: [{body: ok}, {attributes: {url.path: /healthz}}]}, expect: {count: 1, all: 'body == \"ok\"'}}\n")
	rs, err := Run(context.Background(), f, opts())
	if err != nil || rs[0].Status != Pass {
		t.Errorf("data: %+v, %v", rs, err)
	}
}

func TestRunErrors(t *testing.T) {
	for _, tc := range []struct{ name, test, err string }{
		{"pipeline", "{name: t, pipeline: logs/none, input: logs.json, expect: {count: 0}}", `pipeline "logs/none"`},
		{"fixture missing", "{name: t, pipeline: logs, input: nope.json, expect: {count: 0}}", "fixture:"},
		{"signal mismatch", "{name: t, pipeline: traces, input: logs.json, expect: {count: 0}}", "fixture logs.json is logs but pipeline traces takes traces"},
		{"pdata", "{name: t, pipeline: logs, input: bad-pdata.json, expect: {count: 0}}", "bad-pdata.json: object 1: decode logs"},
		{"data", "{name: t, pipeline: logs, data: {logs: [{severity: loud}]}, expect: {count: 0}}", `data: logs[0]: severity "loud"`},
		{"data signal", "{name: t, pipeline: logs, data: {spans: [{name: x}]}, expect: {count: 0}}", "fixture data is traces but pipeline logs takes logs"},
		{"output", "{name: t, pipeline: logs, input: logs.json, output: traces, expect: {count: 0}}", `output pipeline "traces" is not reachable`},
		{"condition", "{name: t, pipeline: logs, input: logs.json, expect: {all: '=='}}", `test "t": condition "=="`},
		{"eval", `{name: t, pipeline: logs, input: logs.json, expect: {all: 'ParseJSON(body)["a"] == 1'}}`, `test "t": condition`},
		{"snapshot", "{name: t, pipeline: logs, input: logs.json, snapshot: .}", `test "t": snapshot`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, err := Run(context.Background(), setup(t, "  - "+tc.test+"\n"), opts())
			if err != nil {
				t.Fatal(err)
			}
			if rs[0].Status != Error || rs[0].Err == nil || !strings.Contains(rs[0].Err.Error(), tc.err) {
				t.Errorf("result = %+v, want %q", rs[0], tc.err)
			}
		})
	}
	t.Run("engine", func(t *testing.T) {
		f := setup(t, "  - {name: t, pipeline: logs, input: logs.json, expect: {count: 0}}\n")
		o := opts()
		o.Registry = engine.Registry{} // nothing is supported
		rs, _ := Run(context.Background(), f, o)
		if rs[0].Status != Error || !strings.Contains(rs[0].Err.Error(), "not supported") {
			t.Errorf("result = %+v", rs[0])
		}
	})
	t.Run("config", func(t *testing.T) {
		f := setup(t, "  - {name: t, pipeline: logs, input: logs.json, expect: {count: 0}}\n")
		f.Config = "missing.yaml"
		if _, err := Run(context.Background(), f, opts()); err == nil {
			t.Error("missing config accepted")
		}
	})
	t.Run("run fails", func(t *testing.T) {
		f := setup(t, "  - {name: t, pipeline: logs, input: logs.json, expect: {count: 0}}\n")
		f.Set = []string{"processors::filter::logs::log_record=['ParseJSON(body)[\"a\"] == 1']", "processors::filter::error_mode=propagate"}
		rs, err := Run(context.Background(), f, opts())
		if err != nil || rs[0].Status != Error {
			t.Errorf("result = %+v, %v", rs, err)
		}
	})
}
