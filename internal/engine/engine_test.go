package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/processor"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
)

const (
	logsJSON    = `{"resourceLogs":[{"resource":{"attributes":[{"key":"k8s.namespace.name","value":{"stringValue":"payments"}}]},"scopeLogs":[{"scope":{},"logRecords":[{"timeUnixNano":"1","body":{"stringValue":"GET /healthz"},"attributes":[{"key":"url.path","value":{"stringValue":"/healthz"}}]},{"timeUnixNano":"2","body":{"stringValue":"order placed"},"severityNumber":9}]}]}]}`
	tracesJSON  = `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"GET","startTimeUnixNano":"1","endTimeUnixNano":"2","attributes":[{"key":"http.response.status_code","value":{"intValue":"503"}}]}]}]}]}`
	metricsJSON = `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[{"name":"m","sum":{"aggregationTemporality":2,"isMonotonic":true,"dataPoints":[{"asInt":"5","startTimeUnixNano":"1","timeUnixNano":"2"}]}}]}]}]}`
)

func load(t *testing.T, yaml string) *config.Collector {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(t.Context(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func data(t *testing.T, sig fixture.Signal, js string) []fixture.Data {
	t.Helper()
	d, err := fixture.Decode(sig, []byte(js))
	if err != nil {
		t.Fatal(err)
	}
	return []fixture.Data{d}
}

func errContains(err error, want string) bool {
	if want == "" {
		return err == nil
	}
	return err != nil && strings.Contains(err.Error(), want)
}

func run(t *testing.T, yaml, entry string, sig fixture.Signal, js string, reg Registry) Output {
	t.Helper()
	g, err := Build(t.Context(), load(t, yaml), entry, reg)
	if err != nil {
		t.Fatal(err)
	}
	out, err := g.Run(t.Context(), data(t, sig, js), fixture.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRegistry(t *testing.T) {
	r := Default()
	procs, conns := r.Names()
	for _, want := range []string{"transform", "filter", "attributes", "resource", "redaction", "probabilistic_sampler", "groupbyattrs", "logdedup", "cumulative_to_delta", "cumulativetodelta", "delta_to_cumulative", "deltatocumulative", "metrics_transform", "metricstransform", "interval", "span", "tail_sampling", "batch", "memory_limiter"} {
		if !contains(procs, want) {
			t.Errorf("processor %s missing from %v", want, procs)
		}
	}
	for _, want := range []string{"count", "routing", "forward", "spanmetrics", "signal_to_metrics", "signaltometrics"} {
		if !contains(conns, want) {
			t.Errorf("connector %s missing from %v", want, conns)
		}
	}
	if alias(struct{}{}).String() != "" {
		t.Error("alias of a factory without one")
	}
	e := &UnsupportedError{Kind: "processor", ID: component.MustNewID("spanmetrics")}
	if !strings.Contains(e.Error(), `processor "spanmetrics" (type spanmetrics) is not supported`) || !strings.Contains(e.Error(), DocsURL) {
		t.Error(e.Error())
	}
}

func contains(l []string, s string) bool {
	return slices.Contains(l, s)
}

const basic = `
processors:
  batch: {}
  memory_limiter: {check_interval: 1s, limit_mib: 100}
  filter/health:
    logs:
      log_record: ['attributes["url.path"] == "/healthz"']
  transform/status:
    trace_statements:
      - context: span
        statements: ['set(status.code, STATUS_CODE_ERROR) where attributes["http.response.status_code"] >= 500']
  cumulativetodelta: {}
  logdedup: {}
service:
  pipelines:
    logs:
      processors: [memory_limiter, filter/health, batch]
    logs/dedup:
      processors: [logdedup]
    traces:
      processors: [batch, transform/status]
    metrics:
      processors: [cumulativetodelta, batch]
`

func TestRunSignals(t *testing.T) {
	g, err := Build(t.Context(), load(t, basic), "logs", Default())
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Notes) != 2 || !strings.Contains(strings.Join(g.Notes, "\n"), "processor memory_limiter replaced by a passthrough") {
		t.Errorf("notes = %v", g.Notes)
	}
	if strings.Join(g.Simulated, ",") != "batch passed through,memory_limiter passed through" {
		t.Errorf("simulated = %v", g.Simulated)
	}
	out, err := g.Run(t.Context(), data(t, fixture.Logs, logsJSON), fixture.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(out["logs"].Records()); n != 1 {
		t.Errorf("logs out = %d, want 1", n)
	}
	tr := run(t, basic, "traces", fixture.Traces, tracesJSON, Default())
	if !strings.Contains(string(tr["traces"].Compact()), `"code":2`) {
		t.Errorf("span status not set: %s", tr["traces"].Compact())
	}
	m := run(t, basic, "metrics", fixture.Metrics, metricsJSON, Default())
	if m["metrics"].Signal != fixture.Metrics {
		t.Error("metrics output")
	}
	d := run(t, basic, "logs/dedup", fixture.Logs, logsJSON, Default())
	if s := string(d["logs/dedup"].Compact()); strings.Contains(s, "timeUnixNano") || !strings.Contains(s, fixture.Masked) {
		t.Errorf("logdedup output not masked: %s", s)
	}
}

func TestBuildErrors(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct{ name, yaml, entry, err string }{
		{"missing pipeline", basic, "logs/nope", `pipeline "logs/nope" is not in service::pipelines`},
		{"profiles", "service:\n  pipelines:\n    profiles: {}\n", "profiles", "signal profiles is not supported"},
		{"undefined processor", "service:\n  pipelines:\n    logs:\n      processors: [filter]\n", "logs", `processor "filter" is not defined`},
		{"unsupported processor", "processors:\n  spanmetrics: {}\nservice:\n  pipelines:\n    logs:\n      processors: [spanmetrics]\n", "logs", `processor "spanmetrics" (type spanmetrics) is not supported`},
		{"unknown key", "processors:\n  filter:\n    bogus: 1\nservice:\n  pipelines:\n    logs:\n      processors: [filter]\n", "logs", "processor filter:"},
		{"invalid config", "processors:\n  memory_limiter: {}\nservice:\n  pipelines:\n    logs:\n      processors: [memory_limiter]\n", "logs", "processor memory_limiter:"},
		{"signal not supported", "processors:\n  cumulativetodelta: {}\nservice:\n  pipelines:\n    logs:\n      processors: [cumulativetodelta]\n", "logs", "processor cumulativetodelta in pipeline logs"},
		{"unsupported connector", "connectors:\n  servicegraph: {}\nservice:\n  pipelines:\n    traces:\n      exporters: [servicegraph]\n    metrics:\n      receivers: [servicegraph]\n", "traces", `connector "servicegraph" (type servicegraph) is not supported`},
		{"connector unknown key", "connectors:\n  forward: {bogus: 1}\nservice:\n  pipelines:\n    logs:\n      exporters: [forward]\n    logs/b:\n      receivers: [forward]\n", "logs", "connector forward:"},
		{"no downstream", "connectors:\n  forward: {}\nservice:\n  pipelines:\n    logs:\n      exporters: [forward]\n", "logs", "no pipeline lists it as a receiver"},
		{"downstream profiles", "connectors:\n  forward: {}\nservice:\n  pipelines:\n    logs:\n      exporters: [forward]\n    profiles:\n      receivers: [forward]\n", "logs", "signal profiles is not supported"},
		{"downstream error", "connectors:\n  forward: {}\nservice:\n  pipelines:\n    logs:\n      exporters: [forward]\n    logs/b:\n      receivers: [forward]\n      processors: [nope]\n", "logs", `processor "nope" is not defined`},
		{"cycle", "connectors:\n  forward: {}\n  forward/back: {}\nservice:\n  pipelines:\n    logs:\n      receivers: [forward/back]\n      exporters: [forward]\n    logs/b:\n      receivers: [forward]\n      exporters: [forward/back]\n", "logs", "connectors form a cycle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Build(ctx, load(t, tc.yaml), tc.entry, Default()); !errContains(err, tc.err) {
				t.Errorf("Build = %v, want %q", err, tc.err)
			}
		})
	}
}

func TestConnectorSignals(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct{ in, out, conn, err string }{
		{"logs", "logs", "forward", ""},
		{"traces", "traces", "forward", ""},
		{"metrics", "metrics", "forward", ""},
		{"logs", "metrics", "count", ""},
		{"traces", "metrics", "count", ""},
		{"logs", "traces", "forward", "connector forward from logs to traces"},
		{"traces", "logs", "forward", "connector forward from traces to logs"},
		{"metrics", "logs", "forward", "connector forward from metrics to logs"},
		{"metrics", "traces", "forward", "connector forward from metrics to traces"},
	} {
		yaml := "connectors:\n  " + tc.conn + ": {}\nservice:\n  pipelines:\n    " + tc.in + ":\n      exporters: [" + tc.conn + "]\n    " + tc.out + "/b:\n      receivers: [" + tc.conn + "]\n"
		_, err := Build(ctx, load(t, yaml), tc.in, Default())
		if !errContains(err, tc.err) {
			t.Errorf("%s to %s: %v, want %q", tc.in, tc.out, err, tc.err)
		}
	}
}

const routed = `
connectors:
  routing:
    default_pipelines: [logs/default]
    table:
      - context: resource
        condition: 'attributes["k8s.namespace.name"] == "payments"'
        pipelines: [logs/payments]
  forward: {}
  forward/2: {}
  count: {}
processors:
  batch: {}
exporters:
  otlp: {}
service:
  pipelines:
    logs/in:
      exporters: [routing, count, forward/2, otlp]
    logs/payments:
      receivers: [routing]
      processors: [batch]
      exporters: [forward]
    logs/default:
      receivers: [routing]
      processors: [batch]
      exporters: [forward]
    logs/all:
      receivers: [forward, forward/2]
    metrics/counts:
      receivers: [count]
`

func TestConnectors(t *testing.T) {
	out := run(t, routed, "logs/in", fixture.Logs, logsJSON, Default())
	for name, want := range map[string]int{"logs/in": 2, "logs/payments": 2, "logs/default": 0, "logs/all": 4, "metrics/counts": 1} {
		if got := len(out[name].Records()); got != want {
			t.Errorf("%s: %d records, want %d", name, got, want)
		}
	}
}

func TestRunSignalMismatch(t *testing.T) {
	g, err := Build(t.Context(), load(t, basic), "logs", Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Run(t.Context(), data(t, fixture.Traces, tracesJSON), fixture.Options{}); !errContains(err, "fixture object 1 is traces but pipeline logs takes logs") {
		t.Errorf("Run = %v", err)
	}
}

// fake is a processor whose Start, Consume and Shutdown fail on demand.
type fakeConfig struct {
	StartErr    bool `mapstructure:"start_err"`
	ConsumeErr  bool `mapstructure:"consume_err"`
	ShutdownErr bool `mapstructure:"shutdown_err"`
}

type fake struct {
	cfg  *fakeConfig
	next any
}

func fail(b bool, what string) error {
	if b {
		return errors.New(what + " failed")
	}
	return nil
}

func (f *fake) Start(context.Context, component.Host) error { return fail(f.cfg.StartErr, "start") }
func (f *fake) Shutdown(context.Context) error              { return fail(f.cfg.ShutdownErr, "shutdown") }
func (*fake) Capabilities() consumer.Capabilities           { return consumer.Capabilities{} }
func (f *fake) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	if f.cfg.ConsumeErr {
		return fail(true, "consume")
	}
	return f.next.(consumer.Logs).ConsumeLogs(ctx, ld)
}

func (f *fake) ConsumeTraces(context.Context, ptrace.Traces) error {
	return fail(f.cfg.ConsumeErr, "consume")
}

func (f *fake) ConsumeMetrics(context.Context, pmetric.Metrics) error {
	return fail(f.cfg.ConsumeErr, "consume")
}

func fakeRegistry() Registry {
	r := Default()
	typ := component.MustNewType("fake")
	r.Processors[typ] = processor.NewFactory(typ, func() component.Config { return &fakeConfig{} },
		processor.WithLogs(func(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Logs) (processor.Logs, error) {
			return &fake{cfg: cfg.(*fakeConfig), next: next}, nil
		}, component.StabilityLevelStable),
		processor.WithTraces(func(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Traces) (processor.Traces, error) {
			return &fake{cfg: cfg.(*fakeConfig), next: next}, nil
		}, component.StabilityLevelStable),
		processor.WithMetrics(func(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Metrics) (processor.Metrics, error) {
			return &fake{cfg: cfg.(*fakeConfig), next: next}, nil
		}, component.StabilityLevelStable))
	return r
}

func TestRunErrors(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct{ name, cfg, err string }{
		{"start", "start_err: true", "start: start failed"},
		{"start then shutdown", "start_err: true", "shutdown: shutdown failed"},
		{"consume", "consume_err: true", "fixture object 1: consume failed"},
		{"shutdown", "shutdown_err: true", "shutdown: shutdown failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yaml := "processors:\n  fake: {shutdown_err: true}\n  fake/2: {" + tc.cfg + "}\nservice:\n  pipelines:\n    logs:\n      processors: [fake/2, fake]\n"
			if tc.name != "start then shutdown" {
				yaml = "processors:\n  fake: {" + tc.cfg + "}\nservice:\n  pipelines:\n    logs:\n      processors: [fake]\n"
			}
			g, err := Build(ctx, load(t, yaml), "logs", fakeRegistry())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.Run(ctx, data(t, fixture.Logs, logsJSON), fixture.Options{}); !errContains(err, tc.err) {
				t.Errorf("Run = %v, want %q", err, tc.err)
			}
		})
	}
	for _, tc := range []struct {
		sig fixture.Signal
		js  string
	}{{fixture.Traces, tracesJSON}, {fixture.Metrics, metricsJSON}} {
		yaml := "processors:\n  fake: {consume_err: true}\nservice:\n  pipelines:\n    " + string(tc.sig) + ":\n      processors: [fake]\n"
		g, err := Build(ctx, load(t, yaml), string(tc.sig), fakeRegistry())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.Run(ctx, data(t, tc.sig, tc.js), fixture.Options{}); !errContains(err, "consume failed") {
			t.Errorf("%s: %v", tc.sig, err)
		}
	}
}

func TestFanoutErrors(t *testing.T) {
	ctx := t.Context()
	bad := &fake{cfg: &fakeConfig{ConsumeErr: true}}
	f := &fanout{next: []any{bad, bad}}
	if f.Capabilities().MutatesData {
		t.Error("fanout mutates")
	}
	if err := f.ConsumeLogs(ctx, plog.NewLogs()); !errContains(err, "consume failed") {
		t.Error(err)
	}
	if err := f.ConsumeTraces(ctx, ptrace.NewTraces()); !errContains(err, "consume failed") {
		t.Error(err)
	}
	if err := f.ConsumeMetrics(ctx, pmetric.NewMetrics()); !errContains(err, "consume failed") {
		t.Error(err)
	}
}

func TestProbabilisticSamplerIsDeterministic(t *testing.T) {
	yaml := "processors:\n  probabilistic_sampler: {sampling_percentage: 50}\nservice:\n  pipelines:\n    traces:\n      processors: [probabilistic_sampler]\n"
	var first string
	for i := range 5 {
		got := string(run(t, yaml, "traces", fixture.Traces, tracesJSON, Default())["traces"].Compact())
		if i > 0 && got != first {
			t.Fatalf("run %d differs:\n%s\n%s", i, got, first)
		}
		first = got
	}
}

// One connector between pipelines of several signals: like the Collector,
// each pipeline gets the pairs the connector supports, and only an exporter
// with no supported receiver fails.
func TestConnectorSharedAcrossSignals(t *testing.T) {
	ctx := t.Context()
	yaml := `
connectors:
  forward: {}
  count: {}
service:
  pipelines:
    traces/a:
      exporters: [forward, count]
    logs/a:
      exporters: [forward, count]
    traces/b:
      receivers: [forward]
    logs/b:
      receivers: [forward, count]
    metrics/b:
      receivers: [count]
`
	cfg := load(t, yaml)
	for _, tc := range []struct {
		entry string
		sinks []string
	}{
		{"traces/a", []string{"metrics/b", "traces/a", "traces/b"}},
		{"logs/a", []string{"logs/a", "logs/b", "metrics/b"}},
	} {
		g, err := Build(ctx, cfg, tc.entry, Default())
		if err != nil {
			t.Fatalf("%s: %v", tc.entry, err)
		}
		var got []string
		for id := range g.sinks {
			got = append(got, id.String())
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.sinks) {
			t.Errorf("%s: pipelines %v, want %v", tc.entry, got, tc.sinks)
		}
	}
}
