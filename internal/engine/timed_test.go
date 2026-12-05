package engine

import (
	"context"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jonboulle/clockwork"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/otelsight/otelsight/internal/fixture"
)

var spansJSON = strings.Replace(tracesJSON, `"resource":{}`, `"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]}`, 1)

const spanmetricsYAML = `
connectors:
  spanmetrics: {%s}
service:
  pipelines:
    traces:
      exporters: [spanmetrics]
    metrics/red:
      receivers: [spanmetrics]
`

type point struct {
	name  string
	value string
	at    string
}

func points(d fixture.Doc) []point {
	var out []point
	for _, r := range d.Records() {
		v := r.Item["asInt"]
		if v == nil {
			v = r.Item["count"]
		}
		out = append(out, point{name: r.Metric["name"].(string), value: strings.Trim(fixture.Canonical(v), `"`), at: r.Item["timeUnixNano"].(string)})
	}
	return out
}

func TestSpanmetrics(t *testing.T) {
	epoch := FlushEpoch.UnixNano()
	at := func(d time.Duration) string { return fixture.Canonical(epoch + d.Nanoseconds()) }
	for _, tc := range []struct {
		name, cfg string
		want      []point
	}{
		{"cumulative: zero start point, then counts", "", []point{
			{"traces.span.metrics.duration", "null", at(time.Minute)},
			{"traces.span.metrics.duration", "1", at(2 * time.Minute)},
			{"traces.span.metrics.calls", "0", at(time.Minute)},
			{"traces.span.metrics.calls", "1", at(2 * time.Minute)},
		}},
		{"delta and a custom interval: one flush", "aggregation_temporality: AGGREGATION_TEMPORALITY_DELTA, metrics_flush_interval: 15s", []point{
			{"traces.span.metrics.duration", "1", at(15 * time.Second)},
			{"traces.span.metrics.calls", "1", at(15 * time.Second)},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yaml := strings.Replace(spanmetricsYAML, "%s", tc.cfg, 1)
			var first string
			for i := range 5 {
				out := run(t, yaml, "traces", fixture.Traces, spansJSON, Default())
				got := points(out["metrics/red"])
				if len(got) != len(tc.want) {
					t.Fatalf("points %+v, want %+v", got, tc.want)
				}
				for j := range got {
					if got[j] != tc.want[j] {
						t.Errorf("point %d = %+v, want %+v", j, got[j], tc.want[j])
					}
				}
				b := string(out["metrics/red"].Pretty())
				if !strings.Contains(b, `"stringValue": "`+InstanceID+`"`) {
					t.Error("collector.instance.id is not the fixed one")
				}
				if i > 0 && b != first {
					t.Fatalf("run %d differs", i+1)
				}
				first = b
			}
		})
	}
}

// tickerConfig configures the fake timed connector: a traces to traces
// connector that holds spans until its clock ticks.
type tickerConfig struct {
	NoTicker bool `mapstructure:"no_ticker"` // never registers a ticker
	Silent   bool `mapstructure:"silent"`    // ticks but never exports
}

type ticker struct {
	id     component.ID
	cfg    *tickerConfig
	clock  clockwork.Clock
	tick   clockwork.Ticker
	next   consumer.Traces
	mu     sync.Mutex
	held   []ptrace.Traces
	done   chan struct{}
	order  *[]string
	orderM *sync.Mutex
}

func (k *ticker) Start(context.Context, component.Host) error {
	if k.tick == nil {
		return nil
	}
	go func() {
		for {
			select {
			case <-k.done:
				return
			case <-k.tick.Chan():
				if k.cfg.Silent {
					continue
				}
				k.orderM.Lock()
				*k.order = append(*k.order, k.id.String())
				k.orderM.Unlock()
				k.mu.Lock()
				held := k.held
				k.held = nil
				k.mu.Unlock()
				td := ptrace.NewTraces()
				for _, h := range held {
					h.ResourceSpans().MoveAndAppendTo(td.ResourceSpans())
				}
				// Component code, not test code: like spanmetrics' own flush, it has no caller's context.
				_ = k.next.ConsumeTraces(context.Background(), td)
			}
		}
	}()
	return nil
}

func (k *ticker) Shutdown(context.Context) error {
	if k.tick != nil {
		k.tick.Stop()
		close(k.done)
	}
	return nil
}

func (*ticker) Capabilities() consumer.Capabilities { return consumer.Capabilities{} }

func (k *ticker) ConsumeTraces(_ context.Context, td ptrace.Traces) error {
	cp := ptrace.NewTraces()
	td.CopyTo(cp)
	k.mu.Lock()
	k.held = append(k.held, cp)
	k.mu.Unlock()
	return nil
}

func tickerRegistry(order *[]string, mu *sync.Mutex) Registry {
	r := Default()
	typ := component.MustNewType("ticker")
	r.Connectors[typ] = connector.NewFactory(typ, func() component.Config { return &tickerConfig{} },
		connector.WithTracesToTraces(func(ctx context.Context, set connector.Settings, c component.Config, next consumer.Traces) (connector.Traces, error) {
			cfg := c.(*tickerConfig)
			k := &ticker{id: set.ID, cfg: cfg, clock: clockwork.FromContext(ctx), next: next, done: make(chan struct{}), order: order, orderM: mu}
			if !cfg.NoTicker {
				k.tick = k.clock.NewTicker(time.Minute)
			}
			return k, nil
		}, component.StabilityLevelStable))
	return r
}

func withTicker(t *testing.T) {
	t.Helper()
	timed["ticker"] = func(component.Config) schedule { return schedule{interval: time.Minute, flushes: 1} }
	t.Cleanup(func() { delete(timed, "ticker") })
}

// TestFlushOrder chains two timed connectors: the upstream one must flush
// first, or the downstream one would flush before it holds anything.
func TestFlushOrder(t *testing.T) {
	withTicker(t)
	var order []string
	var mu sync.Mutex
	yaml := `
connectors:
  ticker/a: {}
  ticker/b: {}
service:
  pipelines:
    traces:
      exporters: [ticker/a]
    traces/mid:
      receivers: [ticker/a]
      exporters: [ticker/b]
    traces/out:
      receivers: [ticker/b]
`
	out := run(t, yaml, "traces", fixture.Traces, tracesJSON, tickerRegistry(&order, &mu))
	if got := strings.Join(order, ","); got != "ticker/a,ticker/b" {
		t.Errorf("flush order %s", got)
	}
	if n := len(out["traces/out"].Records()); n != 1 {
		t.Errorf("traces/out has %d spans, want 1", n)
	}
}

func TestFlushErrors(t *testing.T) {
	withTicker(t)
	defer func(d time.Duration) { flushTimeout = d }(flushTimeout)
	flushTimeout = 20 * time.Millisecond
	var order []string
	var mu sync.Mutex
	for _, tc := range []struct{ cfg, err string }{
		{"no_ticker: true", "connector ticker: its ticker is not running"},
		{"silent: true", "connector ticker did not flush within 20ms"},
	} {
		yaml := "connectors:\n  ticker: {" + tc.cfg + "}\nservice:\n  pipelines:\n    traces:\n      exporters: [ticker]\n    traces/out:\n      receivers: [ticker]\n"
		g, err := Build(t.Context(), load(t, yaml), "traces", tickerRegistry(&order, &mu))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.Run(t.Context(), data(t, fixture.Traces, tracesJSON), fixture.Options{}); !errContains(err, tc.err) {
			t.Errorf("%s: %v, want %q", tc.cfg, err, tc.err)
		}
	}
}

func TestNotifier(t *testing.T) {
	ctx := t.Context()
	done := make(chan error, 1)
	bad := &fake{cfg: &fakeConfig{ConsumeErr: true}}
	n := &notifier{next: bad, done: done}
	if n.Capabilities().MutatesData {
		t.Error("notifier mutates")
	}
	for _, err := range []error{
		n.ConsumeLogs(ctx, plog.NewLogs()),
		n.ConsumeTraces(ctx, ptrace.NewTraces()),
		n.ConsumeMetrics(ctx, pmetric.NewMetrics()),
	} {
		if !errContains(err, "consume failed") {
			t.Errorf("error not passed on: %v", err)
		}
	}
	if len(done) != 1 {
		t.Errorf("signals queued %d, want 1 (extra ones are dropped)", len(done))
	}
	if err := <-done; !errContains(err, "consume failed") {
		t.Errorf("signal carries %v, want the consume error", err)
	}
}

// TestFlushDownstreamError: the ticker drops its consumer's error, like
// spanmetrics; the run still fails.
func TestFlushDownstreamError(t *testing.T) {
	withTicker(t)
	var order []string
	var mu sync.Mutex
	r := tickerRegistry(&order, &mu)
	maps.Copy(r.Processors, fakeRegistry().Processors)
	yaml := "processors:\n  fake: {consume_err: true}\nconnectors:\n  ticker: {}\nservice:\n  pipelines:\n    traces:\n      exporters: [ticker]\n" +
		"    traces/out:\n      receivers: [ticker]\n      processors: [fake]\n"
	g, err := Build(t.Context(), load(t, yaml), "traces", r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Run(t.Context(), data(t, fixture.Traces, tracesJSON), fixture.Options{}); !errContains(err, "connector ticker: its flush failed downstream: consume failed") {
		t.Errorf("run: %v", err)
	}
}

// TestFlushAfterUpstreamShutdown: tail_sampling holds traces until its
// shutdown decides them; spanmetrics after it must flush only then, or the
// sampled spans never become metrics.
func TestFlushAfterUpstreamShutdown(t *testing.T) {
	yaml := `
processors:
  tail_sampling:
    decision_wait: 30s
    policies: [{name: all, type: always_sample}]
connectors:
  spanmetrics: {aggregation_temporality: AGGREGATION_TEMPORALITY_DELTA}
service:
  pipelines:
    traces:
      processors: [tail_sampling]
      exporters: [spanmetrics]
    metrics/red:
      receivers: [spanmetrics]
`
	out := run(t, yaml, "traces", fixture.Traces, spansJSON, Default())
	var calls []point
	for _, p := range points(out["metrics/red"]) {
		if p.name == "traces.span.metrics.calls" {
			calls = append(calls, p)
		}
	}
	if len(calls) != 1 || calls[0].value != "1" {
		t.Errorf("calls from the sampled span: %+v (all: %+v)", calls, points(out["metrics/red"]))
	}
}
